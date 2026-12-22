package manager

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
)

func TestIsRunning(t *testing.T) {
	running := make(chan struct{})
	exited := make(chan struct{})
	close(exited)
	for _, tc := range []struct {
		name    string
		entries map[string]*process
		want    bool
	}{
		{name: "nil map"},
		{name: "empty map", entries: map[string]*process{}},
		{name: "missing entry", entries: map[string]*process{"other": {done: running}}},
		{name: "nil entry", entries: map[string]*process{"vm": nil, "other": {done: running}}},
		{name: "running process", entries: map[string]*process{"vm": {done: running}, "other": {done: exited}}, want: true},
		{name: "exited process", entries: map[string]*process{"vm": {done: exited}, "other": {done: running}}},
		// A nil completion channel cannot report an exit; document the current behavior.
		{name: "nil completion channel", entries: map[string]*process{"vm": {}}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := server{running: tc.entries}
			if got := s.isRunning("vm"); got != tc.want {
				t.Fatalf("isRunning(vm) = %t; want %t", got, tc.want)
			}
		})
	}
}

func TestIsRunningTracksProcessExit(t *testing.T) {
	done := make(chan struct{})
	s := server{running: map[string]*process{
		"vm":    {done: done},
		"other": {done: make(chan struct{})},
	}}
	if !s.isRunning("vm") {
		t.Fatal("process reported stopped before its completion channel closed")
	}
	close(done)
	if s.isRunning("vm") {
		t.Fatal("process reported running after its completion channel closed")
	}
	if !s.isRunning("other") {
		t.Fatal("one process exiting changed another process's running status")
	}
}

func TestFirecrackerAPIOverUnixSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "fc.sock")
	l, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skipf("Unix sockets unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	s := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != "PUT" || r.URL.Path != "/actions" || body["action_type"] != "InstanceStart" {
			http.Error(w, "bad request", 400)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	defer s.Close()
	go s.Serve(l)
	if err := api(context.Background(), socket, http.MethodPut, "/actions", map[string]string{"action_type": "InstanceStart"}); err != nil {
		t.Fatal(err)
	}
}

func TestCopyBootAssetCopiesContentAndSetsPermissions(t *testing.T) {
	for _, name := range []string{"kernel", "seed.iso", "initrd"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			const content = "boot asset\x00\n"
			if err := copyBootAsset(path, strings.NewReader(content)); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != content {
				t.Fatalf("copied content = %q; want %q", data, content)
			}
			st, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := st.Mode().Perm(); got != 0444 {
				t.Fatalf("permissions = %04o; want 0444", got)
			}
		})
	}
}

func TestCopyBootAssetContentSizeBounds(t *testing.T) {
	const limit int64 = 512 << 20
	for _, tc := range []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{name: "empty", size: 0, wantErr: true},
		{name: "minimum", size: 1},
		{name: "above minimum", size: 2},
		{name: "below maximum", size: limit - 1},
		{name: "maximum", size: limit},
		{name: "above maximum", size: limit + 1, wantErr: true},
		{name: "far above maximum", size: 2 * limit, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := &bootAssetZeroReader{remaining: tc.size}
			err := copyBootAssetContent("/fixture/kernel", io.Discard, src)
			if tc.wantErr {
				if err == nil || err.Error() != "invalid boot asset size for kernel" {
					t.Fatalf("error = %v; want invalid boot asset size for kernel", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if want := min(tc.size, limit+1); src.read != want {
				t.Fatalf("consumed %d bytes; want %d", src.read, want)
			}
		})
	}
}

func TestCopyBootAssetRejectsExistingDestination(t *testing.T) {
	for _, name := range []string{"file", "symlink"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "kernel")
			target := path
			if name == "symlink" {
				target = filepath.Join(dir, "target")
			}
			const original = "existing asset"
			if err := os.WriteFile(target, []byte(original), 0640); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if name == "symlink" {
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			}
			src := strings.NewReader("replacement")
			if err := copyBootAsset(path, src); !errors.Is(err, os.ErrExist) {
				t.Fatalf("error = %v; want destination already exists", err)
			}
			if src.Len() != len("replacement") {
				t.Fatal("source consumed despite an existing destination")
			}
			data, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != original {
				t.Fatalf("existing content changed to %q", data)
			}
			after, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if after.Mode().Perm() != before.Mode().Perm() {
				t.Fatal("existing permissions changed")
			}
			if name == "symlink" {
				if got, err := os.Readlink(path); err != nil || got != target {
					t.Fatalf("symlink target = %q, %v; want %q", got, err, target)
				}
			}
		})
	}
}

func TestCopyBootAssetContentWriteFailure(t *testing.T) {
	reader, writer := io.Pipe()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	err := copyBootAssetContent("kernel", writer, strings.NewReader("boot asset"))
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("error = %v; want closed destination pipe", err)
	}
}

func TestCopyBootAssetMissingParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "kernel")
	src := strings.NewReader("boot asset")
	if err := copyBootAsset(path, src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("error = %v; want missing parent directory", err)
	}
	if src.Len() != len("boot asset") {
		t.Fatal("source consumed despite file creation failure")
	}
}

func TestCopyBootAssetReadFailures(t *testing.T) {
	wantErr := errors.New("fixture read failure")
	for _, tc := range []struct {
		name, prefix string
	}{
		{name: "before output"},
		{name: "after partial output", prefix: "partial asset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "kernel")
			src := io.MultiReader(strings.NewReader(tc.prefix), iotest.ErrReader(wantErr))
			if err := copyBootAsset(path, src); !errors.Is(err, wantErr) {
				t.Fatalf("error = %v; want %v", err, wantErr)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.prefix {
				t.Fatalf("partial content = %q; want %q", data, tc.prefix)
			}
			st, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode().Perm()&0077 != 0 {
				t.Fatalf("failed copy is accessible outside its owner: %04o", st.Mode().Perm())
			}
		})
	}
}

func TestCopyBootAssetRejectsEmptyInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kernel")
	if err := copyBootAsset(path, strings.NewReader("")); err == nil || err.Error() != "invalid boot asset size for kernel" {
		t.Fatalf("error = %v; want invalid boot asset size for kernel", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 0 || st.Mode().Perm()&0077 != 0 {
		t.Fatalf("failed copy size = %d, permissions = %04o; want empty owner-only file", st.Size(), st.Mode().Perm())
	}
}

// bootAssetZeroReader generates and counts input using only the caller's buffer,
// allowing production size boundaries to be tested without allocating an asset.
type bootAssetZeroReader struct {
	remaining int64
	read      int64
}

func (r *bootAssetZeroReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), r.remaining))
	clear(p[:n])
	r.remaining -= int64(n)
	r.read += int64(n)
	return n, nil
}

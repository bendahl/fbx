package localstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestDurableFileLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	for _, value := range []string{"initial", "updated"} {
		if err := Write(path, []byte(value)); err != nil {
			t.Fatal(err)
		}
		data, err := Read(path)
		if err != nil || string(data) != value {
			t.Fatal("state not published")
		}
		st, _ := os.Stat(path)
		if st.Mode().Perm() != 0600 {
			t.Fatal("state is not private")
		}
	}
	for range 2 {
		if err := Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Read(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("state survived deletion")
	}
}

func TestLockCancellationAndRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	unlock, err := Lock(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if next, err := Lock(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		if next != nil {
			next()
		}
		t.Fatalf("lock did not cancel: %v", err)
	}
	unlock()
	unlocked, err := Lock(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	unlocked()
}

func TestUnsafeFilesAreRejected(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "directory", "fifo", "writable"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state")
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, []byte("safe"), 0600); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "symlink":
				os.Symlink(target, path)
			case "hardlink":
				os.Link(target, path)
			case "directory":
				os.Mkdir(path, 0700)
			case "fifo":
				if err := syscall.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "writable":
				os.WriteFile(path, nil, 0600)
				os.Chmod(path, 0666)
			}
			if _, err := Read(path); err == nil {
				t.Fatal("unsafe read")
			}
			if err := Write(path, []byte("unsafe")); err == nil {
				t.Fatal("unsafe replacement")
			}
			if unlock, err := Lock(t.Context(), path); err == nil {
				unlock()
				t.Fatal("unsafe lock")
			}
			data, _ := os.ReadFile(target)
			if string(data) != "safe" {
				t.Fatal("unrelated file modified")
			}
		})
	}
}

func TestFileFailurePaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "state")
	if err := Write(path, nil); err == nil {
		t.Fatal("missing parent accepted")
	}
	if _, err := Lock(t.Context(), path); err == nil {
		t.Fatal("missing lock parent accepted")
	}
	if err := SyncDir(path); err == nil {
		t.Fatal("missing directory accepted")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "child"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Remove(dir); err == nil {
		t.Fatal("nonempty directory removed")
	}
	path = filepath.Join(t.TempDir(), "large")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	file.Truncate((8 << 20) + 1)
	file.Close()
	if _, err := Read(path); err == nil {
		t.Fatal("oversized state accepted")
	}
}

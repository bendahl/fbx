package manager

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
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

func TestCopyBootAssetIsReadableByJailIdentity(t *testing.T) {
	for _, name := range []string{"kernel", "seed.iso", "initrd"} {
		path := filepath.Join(t.TempDir(), name)
		if err := copyBootAsset(path, strings.NewReader("boot asset")); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Mode().Perm(); got != 0444 {
			t.Fatalf("%s permissions = %04o; want 0444", name, got)
		}
	}
}

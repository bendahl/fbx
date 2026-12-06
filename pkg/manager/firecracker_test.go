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

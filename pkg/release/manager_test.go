package release

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestReplaceManager(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fbx")
	if err := replaceManager(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing manager: %v", err)
	}
	if err := replaceManager(dir); err == nil {
		t.Fatal("accepted directory")
	}
	if err := os.WriteFile(path, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(os.Getpid())
	if required, err := needsRestart(pid, path); err != nil || !required {
		t.Fatalf("different binary: %v, %v", required, err)
	}
	previous, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceManager(path); err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(previous, current) || current.Mode().Perm() != 0755 {
		t.Fatal("expected a new executable with mode 0755")
	}
	if required, err := needsRestart(pid, path); err != nil || required {
		t.Fatalf("matching binary: %v, %v", required, err)
	}
}

func TestManagerPID(t *testing.T) {
	if required, err := needsRestart("0", ""); required || err != nil {
		t.Fatalf("stopped manager: %v, %v", required, err)
	}
	if _, err := needsRestart("", ""); err == nil {
		t.Fatal("accepted empty PID")
	}
}

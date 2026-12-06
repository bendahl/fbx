package release

import (
	"os"
	"path/filepath"
	"testing"
)

func TestActivateReleaseKeepsStagedExecutables(t *testing.T) {
	dir := t.TempDir()
	var previous string
	for _, version := range []string{"v1.18.0-", "v1.19.0-"} {
		stage, err := os.MkdirTemp(dir, version)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"jailer", "firecracker"} {
			if err := os.WriteFile(filepath.Join(stage, name), []byte(version), 0700); err != nil {
				t.Fatal(err)
			}
		}
		got, err := activateRelease(stage)
		if err != nil || got != previous {
			t.Fatalf("previous release: %q, %v; want %q", got, err, previous)
		}
		for _, name := range []string{"jailer", "firecracker"} {
			data, err := os.ReadFile(filepath.Join(dir, "current", name))
			if err != nil || string(data) != version {
				t.Fatalf("current %s: %q, %v", name, data, err)
			}
		}
		previous = filepath.Base(stage)
	}
}

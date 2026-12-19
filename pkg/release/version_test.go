package release

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

func TestBinaryVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fbx")
	if got := binaryVersion(path); got != "not installed" {
		t.Fatalf("missing manager: %q", got)
	}
	if err := os.WriteFile(path, []byte("invalid executable"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := binaryVersion(path); got != "unknown" {
		t.Fatalf("invalid manager: %q", got)
	}
	if got := binaryVersion("/proc/self/exe"); got != CLIVersion() {
		t.Fatalf("installed %q, running %q", got, CLIVersion())
	}
}

func TestFormatVersion(t *testing.T) {
	for _, tc := range []struct {
		version, stamp, modified, want string
	}{
		{"v1.2.3", "", "false", "v1.2.3 abc123"},
		{"v1.2.3+dirty", "", "true", "(dev) v1.2.3"},
		{"v0.0.0-20260101120000-abcdef123456", "", "false", "(dev) abc123"},
		{"v1.2.4-0.20260101120000-abcdef123456", "(dev) v1.2.3", "false", "(dev) v1.2.3"},
		{"(devel)", "release-1 abc123", "false", "release-1 abc123"},
		{"(devel)", "bad\nline", "false", "(dev) abc123"},
	} {
		info := &debug.BuildInfo{
			Main: debug.Module{Version: tc.version},
			Settings: []debug.BuildSetting{
				{Key: "vcs.revision", Value: "abc123"},
				{Key: "vcs.modified", Value: tc.modified},
				{Key: "-tags", Value: "other,fbx_version_" + hex.EncodeToString([]byte(tc.stamp))},
			},
		}
		if got := formatVersion(info); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.version, got, tc.want)
		}
	}
}

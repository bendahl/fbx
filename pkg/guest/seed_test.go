package guest

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fbx/pkg/config"
	"go.yaml.in/yaml/v4"
)

func TestSeedPreservesInjectedHostKeyWithoutContainingIt(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "xorriso")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nwhile [ \"$#\" -gt 0 ]; do\nif [ \"$1\" = -o ]; then shift; : > \"$1\"; exit; fi\nshift\ndone\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "seed.iso")
	cfg := config.VM{User: "sandbox", SSHKey: "login-public-key-placeholder"}
	if err := WriteSeed(t.Context(), tool, dir, output, "fbx-instance", "02:00:00:00:00:01", cfg, netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.1"), netip.MustParsePrefix("192.0.2.0/24")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "user-data"))
	if err != nil {
		t.Fatal(err)
	}
	var cloud map[string]any
	if err := yaml.Unmarshal(data, &cloud); err != nil {
		t.Fatal(err)
	}
	if cloud["ssh_deletekeys"] != false {
		t.Fatal("cloud-init would delete the injected key")
	}
	types, ok := cloud["ssh_genkeytypes"].([]any)
	if !ok || len(types) != 0 {
		t.Fatal("cloud-init would generate additional host keys")
	}
	for _, forbidden := range []string{"PRIVATE KEY", "ssh_keys:", "fbx-host-key.service", "fbx-publish-host-key", "cloud-init.disabled"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatal("seed contains a host key or obsolete enrollment configuration")
		}
	}
	if !strings.Contains(string(data), "HostKey /etc/ssh/ssh_host_ed25519_key") || !strings.Contains(string(data), "HostKeyAlgorithms ssh-ed25519") || !strings.Contains(string(data), cfg.SSHKey) {
		t.Fatal("missing injected-key configuration or login identity")
	}
	st, err := os.Stat(output)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("seed permissions are not private")
	}
}

func TestSeedReportsFilesystemAndToolFailures(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ tool, staging string }{
		{"/missing/xorriso", dir},
		{"/bin/true", filepath.Join(dir, "missing")},
		{"/bin/false", dir},
		{"/bin/true", dir}, // Successful tool without an ISO must fail chmod.
	} {
		if err := WriteSeed(context.Background(), tc.tool, tc.staging, filepath.Join(dir, "output"), "fbx-instance", "mac", config.VM{}, netip.Addr{}, netip.Addr{}, netip.Prefix{}); err == nil {
			t.Fatal("seed creation ignored a failure")
		}
	}
}

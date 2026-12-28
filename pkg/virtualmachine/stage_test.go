package virtualmachine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/config"
	"fbx/pkg/host"
	"fbx/pkg/manager"
	"fbx/pkg/sshclient"
)

func TestStagingPublishesDiskAndPublicIdentityTogether(t *testing.T) {
	for _, point := range []string{"", "import", "key", "invalid-key", "kernel", "initrd", "seed", "publish"} {
		t.Run(point, func(t *testing.T) {
			base := t.TempDir()
			target := filepath.Join(base, "instance")
			v := manager.Instance{Name: "dev", ID: "instance", IP: "192.0.2.2", Spec: config.VM{Image: "base:1"}}
			v.Spec.Defaults()
			public := vmPublicKey(t)
			failure := errors.New("staging failure")
			var events []string
			s := vmStaging{
				importDisk: func(_ context.Context, _, dst string, _ int64) (bool, error) {
					events = append(events, "import")
					if point == "import" {
						return false, failure
					}
					return false, os.WriteFile(dst, []byte("offline disk"), 0600)
				},
				injectKey: func(_ context.Context, disk string) (string, error) {
					events = append(events, "key")
					if filepath.Base(disk) != "rootfs.ext4" || !strings.HasPrefix(filepath.Base(filepath.Dir(disk)), ".vm-") {
						t.Fatal("key injection escaped unpublished disk")
					}
					if point == "key" {
						return "", failure
					}
					if point == "invalid-key" {
						return "invalid", nil
					}
					return public, nil
				},
				copyAsset: func(_ context.Context, src, dst string, _ os.FileMode) error {
					asset := filepath.Base(src)
					events = append(events, asset)
					if point == asset {
						return failure
					}
					return os.WriteFile(dst, nil, 0600)
				},
				writeSeed: func(_ context.Context, _, out string, _ manager.Instance) error {
					events = append(events, "seed")
					if _, err := os.Stat(target); point != "publish" && !errors.Is(err, os.ErrNotExist) {
						t.Fatal("VM published before seed completed")
					}
					if point == "seed" {
						return failure
					}
					return os.WriteFile(out, []byte("seed without host keys"), 0600)
				},
			}
			if point == "publish" {
				if err := os.WriteFile(target, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			password, err := s.stage(t.Context(), base, target, v)
			if point == "" {
				if err != nil || password == "" {
					t.Fatalf("stage: %v", err)
				}
				if !reflect.DeepEqual(events, []string{"import", "key", "kernel", "initrd", "seed"}) {
					t.Fatal("incorrect staging order")
				}
				data, err := os.ReadFile(filepath.Join(target, "host.json"))
				if err != nil || !strings.Contains(string(data), public) || strings.Contains(string(data), password) || strings.Contains(string(data), "PRIVATE KEY") {
					t.Fatal("published metadata was missing or secret-bearing")
				}
			} else if err == nil || password != "" {
				t.Fatal("failed staging returned success or a password")
			}
			entries, err := os.ReadDir(base)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".") {
					t.Fatal("staging files survived completion or failure")
				}
			}
			if point != "" && point != "publish" {
				if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("failed staging published a VM")
				}
			}
		})
	}
}

func TestStagingRejectsInvalidSpecAndMissingParent(t *testing.T) {
	v := manager.Instance{Spec: config.VM{Image: "base:1"}}
	v.Spec.Defaults()
	v.Spec.CPU = -1
	if _, err := stage(t.Context(), t.TempDir(), "unused", v); err == nil {
		t.Fatal("invalid specification accepted")
	}
	v.Spec.CPU = 2
	if _, err := (vmStaging{}).stage(t.Context(), filepath.Join(t.TempDir(), "missing"), "unused", v); err == nil {
		t.Fatal("missing staging parent accepted")
	}
}

func TestNativeStagingRemovesPrivateCopiesBeforeSeedCreation(t *testing.T) {
	mkfs, err := host.Tool("mke2fs")
	if err != nil {
		t.Skip("mke2fs unavailable; simulated staging tests still run")
	}
	debugfs, err := host.Tool("debugfs")
	if err != nil {
		t.Skip("debugfs unavailable; simulated staging tests still run")
	}
	f := testLifecycle(t)
	image := filepath.Join(f.homePath, "images", "base:1")
	if err := os.MkdirAll(image, 0700); err != nil {
		t.Fatal(err)
	}
	rootfs := filepath.Join(image, "rootfs.ext4")
	file, err := os.Create(rootfs)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(file.Truncate(16<<20), file.Close()); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(mkfs, "-q", "-t", "ext4", "-F", rootfs).CombinedOutput(); err != nil {
		t.Fatalf("format disposable image: %v: %s", err, out)
	}
	for _, asset := range []string{"kernel", "initrd"} {
		if err := os.WriteFile(filepath.Join(image, asset), []byte("boot asset placeholder"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := localStaging()
	var expected sshclient.HostRecord
	s.writeSeed = func(ctx context.Context, _, output string, v manager.Instance) error {
		dir := filepath.Dir(output)
		data, err := os.ReadFile(filepath.Join(dir, "host.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &expected); err != nil {
			t.Fatal(err)
		}
		if err := expected.Validate(); err != nil {
			t.Fatal(err)
		}
		if expected.ID != v.ID || expected.Name != v.Name || expected.IP != v.IP {
			t.Fatal("public metadata is not instance-bound")
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".host-key-") {
				t.Fatal("private-key copies survived until seed creation")
			}
		}
		public, err := exec.CommandContext(ctx, debugfs, "-R", "cat /etc/ssh/ssh_host_ed25519_key.pub", filepath.Join(dir, "rootfs.ext4")).Output()
		if err != nil || strings.TrimSpace(string(public)) != expected.PublicKey {
			t.Fatal("public metadata does not match guest disk")
		}
		return os.WriteFile(output, []byte("seed placeholder without host keys"), 0600)
	}
	f.stage = s.stage
	v, err := f.create(t.Context(), "dev", config.VM{Image: "base:1"})
	if err != nil {
		t.Fatal(err)
	}
	path, _ := sshclient.KnownHostsPath()
	if err := sshclient.CheckHost(path, expected); err != nil {
		t.Fatal(err)
	}
	if _, err := publicHost(f.homePath, v); err != nil {
		t.Fatal(err)
	}
	// Disk injection must never modify the reusable template.
	out, err := exec.Command(debugfs, "-R", "stat /etc/ssh/ssh_host_ed25519_key", rootfs).Output()
	if err != nil || strings.Contains(string(out), "Inode:") {
		t.Fatal("key injection modified the template")
	}
}

func TestSeedWrapperRejectsInvalidNetworkMetadata(t *testing.T) {
	for _, v := range []manager.Instance{{CIDR: "bad", IP: "192.0.2.2"}, {CIDR: "192.0.2.0/24", IP: "bad"}} {
		if err := writeVMSeed(t.Context(), t.TempDir(), "unused", v); err == nil {
			t.Fatal("invalid network metadata accepted")
		}
	}
	if err := writeVMSeed(t.Context(), filepath.Join(t.TempDir(), "missing"), "unused", manager.Instance{CIDR: "192.0.2.0/24", IP: "192.0.2.2"}); err == nil {
		t.Fatal("missing tool or seed directory ignored")
	}
}

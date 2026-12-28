package virtualmachine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/config"
	"fbx/pkg/manager"
	"fbx/pkg/sshclient"
)

type lifecycleTest struct {
	vmLifecycle
	homePath string
	events   []string
	saved    manager.Instance
	reserved config.VM
	staged   manager.Instance
	fail     map[string]error
	output   bytes.Buffer
}

func testLifecycle(t *testing.T) *lifecycleTest {
	t.Helper()
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	f := &lifecycleTest{homePath: filepath.Join(userHome, ".local", "share", "fcimages"), fail: make(map[string]error)}
	f.vmLifecycle = vmLifecycle{
		uid:    func() int { return 1000 },
		home:   func() (string, error) { return f.homePath, f.fail["home"] },
		stderr: &f.output,
		call: func(_ context.Context, r manager.Request) (manager.Response, error) {
			f.events = append(f.events, r.Action)
			if err := f.fail[r.Action]; err != nil {
				return manager.Response{}, err
			}
			switch r.Action {
			case "vm-get":
				if f.saved.ID == "" {
					return manager.Response{}, os.ErrNotExist
				}
				if f.saved.Name == "" {
					f.saved.Name = r.Name
				}
				if f.saved.IP == "" {
					f.saved.IP = "192.0.2.2"
				}
				return manager.Response{VM: f.saved}, nil
			case "vm-reserve":
				f.reserved = r.Spec
				f.saved = manager.Instance{Name: r.Name, ID: "instance", IP: "192.0.2.2", Spec: r.Spec}
				return manager.Response{VM: f.saved}, nil
			case "vm-start":
				return manager.Response{}, nil
			default:
				t.Fatalf("unexpected manager action %q", r.Action)
				return manager.Response{}, nil
			}
		},
		validateKey: func(_ string) error {
			f.events = append(f.events, "validate-key")
			return f.fail["validate-key"]
		},
		stage: func(_ context.Context, _, target string, v manager.Instance) (string, error) {
			f.events = append(f.events, "stage")
			f.staged = v
			if err := f.fail["stage"]; err != nil {
				return "", err
			}
			if err := os.Mkdir(target, 0700); err != nil {
				return "", err
			}
			return "", writeJSON(filepath.Join(target, "host.json"), sshclient.HostRecord{ID: v.ID, Name: v.Name, IP: v.IP, PublicKey: vmPublicKey(t)})
		},
	}
	return f
}

func (f *lifecycleTest) image(t *testing.T) {
	t.Helper()
	path := filepath.Join(f.homePath, "images", "base:1", "rootfs.ext4")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCreatePreparesWithoutStarting(t *testing.T) {
	f := testLifecycle(t)
	f.image(t)
	v, err := f.create(context.Background(), "dev", config.VM{Image: "base:1", SSHKey: "public-key-placeholder"})
	want := []string{"vm-get", "validate-key", "vm-reserve", "stage"}
	if err != nil || v.ID != "instance" || !reflect.DeepEqual(f.events, want) {
		t.Fatalf("events = %v, error = %v", f.events, err)
	}
	if f.reserved.CPU != 2 || f.reserved.Mem != 512 || f.reserved.Network != "default" || f.staged.Spec.User != "sandbox" {
		t.Fatal("creation did not apply defaults or pass the reserved definition to staging")
	}
	f.events = nil
	v, err = f.create(context.Background(), "dev", config.VM{Image: "changed:1", CPU: 8})
	if err != nil || !reflect.DeepEqual(f.events, []string{"vm-get"}) || v.Spec.CPU != 2 || v.Spec.Image != "base:1" {
		t.Fatal("repeated creation changed the instance or staged it again")
	}
}

func TestCreateRetriesIncompleteReservation(t *testing.T) {
	f := testLifecycle(t)
	f.image(t)
	f.fail["stage"] = errors.New("staging failed")
	if _, err := f.create(context.Background(), "dev", config.VM{Image: "base:1"}); !errors.Is(err, f.fail["stage"]) {
		t.Fatalf("creation error = %v", err)
	}
	delete(f.fail, "stage")
	f.events = nil
	if _, err := f.create(context.Background(), "dev", config.VM{Image: "changed:1"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.events, []string{"vm-get", "stage"}) || f.staged.Spec.Image != "base:1" {
		t.Fatal("retry did not complete staging from the saved definition")
	}
}

func TestCreateFailurePaths(t *testing.T) {
	for _, point := range []string{"home", "vm-get", "validate-key", "vm-reserve", "stage"} {
		t.Run(point, func(t *testing.T) {
			f := testLifecycle(t)
			f.image(t)
			failure := errors.New("operation failed")
			f.fail[point] = failure
			if _, err := f.create(context.Background(), "dev", config.VM{Image: "base:1"}); !errors.Is(err, failure) {
				t.Fatalf("error = %v, want injected failure", err)
			}
			for _, event := range f.events {
				if event == "vm-start" {
					t.Fatal("creation started a VM")
				}
			}
		})
	}
}

func TestCreateRejectsInvalidInputs(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec config.VM
		hint string
	}{
		{"../bad", config.VM{Image: "base:1"}, "invalid VM name"},
		{"dev", config.VM{}, "image name:tag"},
		{"dev", config.VM{Image: "base:1", CPU: -1}, "resources"},
		{"dev", config.VM{Image: "base:1"}, "registered image"},
	} {
		f := testLifecycle(t)
		_, err := f.create(context.Background(), tc.name, tc.spec)
		if err == nil || !strings.Contains(err.Error(), tc.hint) {
			t.Fatalf("error = %v, want %s", err, tc.hint)
		}
	}
}

func TestCreateFilesystemFailures(t *testing.T) {
	for _, point := range []string{"base", "lock", "target"} {
		t.Run(point, func(t *testing.T) {
			f := testLifecycle(t)
			path := filepath.Join(f.homePath, "vms")
			if err := os.MkdirAll(f.homePath, 0700); err != nil {
				t.Fatal(err)
			}
			if point != "base" {
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
				if point == "lock" {
					path = filepath.Join(path, ".lifecycle.lock")
				} else {
					path = filepath.Join(path, "instance")
					f.saved = manager.Instance{Name: "dev", ID: "instance"}
				}
			}
			if point == "lock" {
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := f.create(context.Background(), "dev", config.VM{Image: "base:1"}); err == nil {
				t.Fatal("creation ignored an obstructing path")
			}
		})
	}
}

func TestStartUsesPreparedIdentityWithoutStaging(t *testing.T) {
	f := testLifecycle(t)
	f.saved = manager.Instance{Name: "dev", ID: "instance", Spec: config.VM{CPU: 4}}
	// Only public identity exists. Start must not prepare or replace disk assets.
	saveTestHost(t, f, &f.saved)
	v, err := f.start(context.Background(), "dev")
	if err != nil || v.ID != "instance" || v.Spec.CPU != 4 || !reflect.DeepEqual(f.events, []string{"vm-get", "vm-start"}) {
		t.Fatalf("events = %v, error = %v", f.events, err)
	}
	if _, err := os.Stat(filepath.Join(f.homePath, "vms", f.saved.ID, "rootfs.ext4")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("start prepared disk assets")
	}
}

func TestStartMissingAndFailurePaths(t *testing.T) {
	f := testLifecycle(t)
	_, err := f.start(context.Background(), "dev")
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "fbx vm create or fbx stack create") || !reflect.DeepEqual(f.events, []string{"vm-get"}) {
		t.Fatalf("missing VM: events = %v, error = %v", f.events, err)
	}
	for _, point := range []string{"vm-get", "vm-start"} {
		f := testLifecycle(t)
		f.saved = manager.Instance{Name: "dev", ID: "instance"}
		saveTestHost(t, f, &f.saved)
		failure := errors.New("operation failed")
		f.fail[point] = failure
		if _, err := f.start(context.Background(), "dev"); !errors.Is(err, failure) {
			t.Fatalf("error = %v", err)
		}
	}
	f = testLifecycle(t)
	if _, err := f.start(context.Background(), "../bad"); err == nil || len(f.events) != 0 {
		t.Fatal("invalid name accepted")
	}
}

func TestLifecycleRejectsRoot(t *testing.T) {
	f := testLifecycle(t)
	f.uid = func() int { return 0 }
	if _, err := f.create(context.Background(), "dev", config.VM{}); err == nil {
		t.Fatal("root creation accepted")
	}
	if _, err := f.start(context.Background(), "dev"); err == nil {
		t.Fatal("root startup accepted")
	}
	if len(f.events) != 0 {
		t.Fatal("root request reached manager")
	}
}

func TestCreateReportsGeneratedPasswordOnce(t *testing.T) {
	f := testLifecycle(t)
	f.saved = manager.Instance{Name: "dev", ID: "instance"}
	prepare := f.stage
	f.stage = func(ctx context.Context, base, target string, v manager.Instance) (string, error) {
		_, err := prepare(ctx, base, target, v)
		return "generated-value-placeholder", err
	}
	if _, err := f.create(context.Background(), "dev", config.VM{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.create(context.Background(), "dev", config.VM{}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(f.output.String(), "Guest sudo password for dev:") != 1 {
		t.Fatal("generated password was not reported exactly once")
	}
}

func TestCreateUsesSuppliedPasswordOnlyWhenStaging(t *testing.T) {
	f := testLifecycle(t)
	f.saved = manager.Instance{Name: "dev", ID: "instance"}
	if _, err := f.create(context.Background(), "dev", config.VM{Password: "value-placeholder"}); err != nil {
		t.Fatal(err)
	}
	if f.staged.Spec.Password != "value-placeholder" {
		t.Fatal("staging lost supplied password")
	}
}

func TestCreatePreservesStatErrors(t *testing.T) {
	f := testLifecycle(t)
	f.saved = manager.Instance{Name: "dev", ID: "instance"}
	base := filepath.Join(f.homePath, "vms")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("instance", filepath.Join(base, "instance")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.create(context.Background(), "dev", config.VM{}); err == nil {
		t.Fatal("creation ignored stat failure")
	}
}

func TestValidateKeyRejectsMalformedInput(t *testing.T) {
	for _, key := range []string{"", "ssh-ed25519", "unsupported data", "ssh-ed25519 data\nsecond", "ssh-ed25519 data\r"} {
		if err := validateKey(key); err == nil {
			t.Fatal("malformed public key accepted")
		}
	}
}

func TestPublicLifecycleRejectsInvalidRequests(t *testing.T) {
	if _, err := Create(context.Background(), "../bad", config.VM{}); err == nil {
		t.Fatal("public creation accepted an invalid request")
	}
	if _, err := Start(context.Background(), "../bad"); err == nil {
		t.Fatal("public startup accepted an invalid request")
	}
}

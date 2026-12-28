package virtualmachine

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/config"
	"fbx/pkg/images"
	"fbx/pkg/manager"
	"fbx/pkg/sshclient"
	"golang.org/x/crypto/ssh"
)

func vmPublicKey(t *testing.T) string {
	t.Helper()
	key, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
}

func saveTestHost(t *testing.T, f *lifecycleTest, v *manager.Instance) sshclient.HostRecord {
	t.Helper()
	if v.Name == "" {
		v.Name = "dev"
	}
	if v.IP == "" {
		v.IP = "192.0.2.2"
	}
	r := sshclient.HostRecord{ID: v.ID, Name: v.Name, IP: v.IP, PublicKey: vmPublicKey(t)}
	dir := filepath.Join(f.homePath, "vms", v.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "host.json"), r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCreationRegistersPublicIdentityAndRetriesWithoutChangingDisk(t *testing.T) {
	f := testLifecycle(t)
	f.image(t)
	path, _ := sshclient.KnownHostsPath()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.create(t.Context(), "dev", config.VM{Image: "base:1"}); err == nil {
		t.Fatal("ignored trust registration failure")
	}
	metadata := filepath.Join(f.homePath, "vms", "instance", "host.json")
	before, err := os.ReadFile(metadata)
	if err != nil {
		t.Fatal("failed registration lost prepared public identity")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	f.events = nil
	if _, err := f.create(t.Context(), "dev", config.VM{}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(metadata)
	if string(before) != string(after) || !reflect.DeepEqual(f.events, []string{"vm-get"}) {
		t.Fatal("retry replaced the prepared identity")
	}
	r, err := publicHost(f.homePath, f.saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := sshclient.CheckHost(path, r); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "PRIVATE KEY") {
		t.Fatal("metadata contains a private key")
	}
}

func TestStartRequiresSavedIdentityAndRestoresMissingTrust(t *testing.T) {
	f := testLifecycle(t)
	f.saved = manager.Instance{Name: "dev", ID: "instance", IP: "192.0.2.2"}
	if _, err := f.start(t.Context(), "dev"); err == nil || !strings.Contains(err.Error(), "host.json") {
		t.Fatal("legacy VM started without trusted identity")
	}
	if !reflect.DeepEqual(f.events, []string{"vm-get"}) {
		t.Fatal("untrusted start reached the manager")
	}
	r := saveTestHost(t, f, &f.saved)
	f.events = nil
	if _, err := f.start(t.Context(), "dev"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.events, []string{"vm-get", "vm-start"}) {
		t.Fatal("startup used an enrollment action")
	}
	path, _ := sshclient.KnownHostsPath()
	if err := sshclient.CheckHost(path, r); err != nil {
		t.Fatal(err)
	}
}

func TestSavedIdentityValidation(t *testing.T) {
	for _, point := range []string{"id", "name", "ip", "key", "json", "unsafe-id"} {
		t.Run(point, func(t *testing.T) {
			f := testLifecycle(t)
			v := manager.Instance{Name: "dev", ID: "instance", IP: "192.0.2.2"}
			r := saveTestHost(t, f, &v)
			switch point {
			case "id":
				r.ID = "other"
			case "name":
				r.Name = "other"
			case "ip":
				r.IP = "192.0.2.3"
			case "key":
				r.PublicKey = "invalid"
			case "unsafe-id":
				v.ID = "../outside"
			}
			path := filepath.Join(f.homePath, "vms", "instance", "host.json")
			if err := writeJSON(path, r); err != nil {
				t.Fatal(err)
			}
			if point == "json" {
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := publicHost(f.homePath, v); err == nil {
				t.Fatal("invalid local identity accepted")
			}
		})
	}
}

func TestProvisioningChecksTrustWithoutModifyingIt(t *testing.T) {
	f := testLifecycle(t)
	home, err := images.Home()
	if err != nil || home != f.homePath {
		t.Fatal("fixture uses the wrong image home")
	}
	v := manager.Instance{Name: "dev", ID: "instance", IP: "192.0.2.2", Spec: config.VM{User: "sandbox"}}
	r := saveTestHost(t, f, &v)
	if err := registerHost(t.Context(), home, v); err != nil {
		t.Fatal(err)
	}
	path, _ := sshclient.KnownHostsPath()
	before, _ := os.ReadFile(path)
	c, err := SSHClient(t.Context(), v, "identity-path")
	if err != nil || c.HostAlias != "fbx-instance" || c.Identity != "identity-path" || c.User != "sandbox" {
		t.Fatalf("SSH client configuration: %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("provisioning modified known_hosts")
	}
	if err := sshclient.RemoveHost(t.Context(), path, r); err != nil {
		t.Fatal(err)
	}
	if _, err := SSHClient(t.Context(), v, ""); err == nil {
		t.Fatal("provisioning accepted missing trust")
	}
	if err := sshclient.CheckHost(path, r); err == nil {
		t.Fatal("provisioning repaired missing trust")
	}
}

func TestPendingDeletionBlocksCreateStartAndProvisioning(t *testing.T) {
	f := testLifecycle(t)
	f.saved = manager.Instance{Name: "dev", ID: "instance", IP: "192.0.2.2"}
	saveTestHost(t, f, &f.saved)
	dir := filepath.Join(f.homePath, "deletions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dev.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.create(t.Context(), "dev", config.VM{}); err == nil {
		t.Fatal("create ignored pending deletion")
	}
	if _, err := f.start(t.Context(), "dev"); err == nil {
		t.Fatal("start ignored pending deletion")
	}
	if _, err := SSHClient(t.Context(), f.saved, ""); err == nil {
		t.Fatal("provisioning ignored pending deletion")
	}
	if len(f.events) != 0 {
		t.Fatal("blocked lifecycle reached manager")
	}
}

func TestPublicLoginKeyValidation(t *testing.T) {
	public := vmPublicKey(t)
	if err := validateKey(public + " user@example.invalid"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{public + "\n" + public, "no-pty " + public, public + "\r"} {
		if err := validateKey(key); err == nil {
			t.Fatal("invalid login public key accepted")
		}
	}
}

func TestStartHonorsCancellation(t *testing.T) {
	f := testLifecycle(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.start(ctx, "dev"); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled start ignored")
	}
}

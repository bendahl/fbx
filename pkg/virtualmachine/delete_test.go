package virtualmachine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fbx/pkg/config"
	"fbx/pkg/manager"
	"fbx/pkg/sshclient"
)

func deletionFixture(t *testing.T) (*lifecycleTest, *map[string]manager.Instance) {
	t.Helper()
	f := testLifecycle(t)
	t.Setenv("HOME", t.TempDir())
	live := map[string]manager.Instance{}
	f.call = func(_ context.Context, r manager.Request) (manager.Response, error) {
		f.events = append(f.events, r.Action+"/"+r.Name)
		if err := f.fail[r.Action+"/"+r.Name]; err != nil {
			return manager.Response{}, err
		}
		switch r.Action {
		case "vm-list":
			var all []manager.Instance
			for _, v := range live {
				all = append(all, v)
			}
			return manager.Response{VMs: all}, nil
		case "vm-get":
			v, ok := live[r.Name]
			if !ok {
				return manager.Response{}, os.ErrNotExist
			}
			return manager.Response{VM: v}, nil
		case "vm-delete":
			v, ok := live[r.Name]
			if !ok {
				return manager.Response{}, os.ErrNotExist
			}
			if r.ID != v.ID {
				t.Fatal("deletion lost immutable identity")
			}
			if _, err := os.Stat(filepath.Join(f.homePath, "deletions", v.Name+".json")); err != nil {
				t.Fatal("reservation released before journal was written")
			}
			delete(live, r.Name)
			return manager.Response{VMs: []manager.Instance{v}}, nil
		default:
			t.Fatalf("unexpected action %s", r.Action)
			return manager.Response{}, nil
		}
	}
	return f, &live
}

func enrollVM(t *testing.T, f *lifecycleTest, live map[string]manager.Instance, name, id, ip string) sshclient.HostRecord {
	t.Helper()
	v := manager.Instance{Name: name, ID: id, IP: ip, Spec: config.VM{User: "sandbox"}}
	live[name] = v
	dir := filepath.Join(f.homePath, "vms", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rootfs.ext4"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	r := sshclient.HostRecord{ID: id, Name: name, IP: ip, PublicKey: vmPublicKey(t)}
	if err := writeJSON(filepath.Join(dir, "host.json"), r); err != nil {
		t.Fatal(err)
	}
	path, _ := sshclient.KnownHostsPath()
	if err := sshclient.EnsureHost(t.Context(), path, r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestDeletionKeepsJournalUntilTrustAndDiskCleanupFinish(t *testing.T) {
	f, live := deletionFixture(t)
	r := enrollVM(t, f, *live, "dev", "instance", "192.0.2.2")
	path, _ := sshclient.KnownHostsPath()
	original, _ := os.ReadFile(path)
	os.Remove(path)
	os.Mkdir(path, 0700)
	request := manager.Request{Action: "vm-delete", Name: r.Name}
	if err := f.delete(t.Context(), request); err == nil {
		t.Fatal("cleanup failure ignored")
	}
	if len(*live) != 0 {
		t.Fatal("VM reservation not released")
	}
	journal := filepath.Join(f.homePath, "deletions", "dev.json")
	data, err := os.ReadFile(journal)
	if err != nil || !strings.Contains(string(data), r.PublicKey) || strings.Contains(string(data), "PRIVATE KEY") {
		t.Fatal("recovery metadata missing or secret-bearing")
	}
	if _, err := os.Stat(filepath.Join(f.homePath, "vms", r.ID)); err != nil {
		t.Fatal("disk removed before trust cleanup")
	}
	os.Remove(path)
	os.WriteFile(path, original, 0600)
	if err := f.delete(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	for _, deleted := range []string{journal, filepath.Join(f.homePath, "vms", r.ID)} {
		if _, err := os.Stat(deleted); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("retry retained cleanup state")
		}
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(string(data), "fbx:"+r.ID) {
		t.Fatal("retry retained managed trust")
	}
	if err := f.delete(t.Context(), request); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("absent named VM not reported")
	}
}

func TestPartialDeletionPreservesFailedVMAndRetries(t *testing.T) {
	f, live := deletionFixture(t)
	a := enrollVM(t, f, *live, "alpha", "a", "192.0.2.2")
	b := enrollVM(t, f, *live, "bravo", "b", "192.0.2.3")
	f.fail["vm-delete/alpha"] = errors.New("could not stop VM")
	if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", All: true}); err == nil {
		t.Fatal("partial failure ignored")
	}
	if len(*live) != 1 || (*live)["alpha"].ID != a.ID {
		t.Fatal("wrong reservations released")
	}
	path, _ := sshclient.KnownHostsPath()
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "fbx:"+a.ID) || strings.Contains(string(data), "fbx:"+b.ID) {
		t.Fatal("partial deletion cleaned the wrong trust")
	}
	delete(f.fail, "vm-delete/alpha")
	if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", All: true}); err != nil {
		t.Fatal(err)
	}
	if len(*live) != 0 {
		t.Fatal("retry failed")
	}
}

func TestLostDeletionResponseIsReconciled(t *testing.T) {
	f, live := deletionFixture(t)
	enrollVM(t, f, *live, "dev", "instance", "192.0.2.2")
	call := f.call
	f.call = func(ctx context.Context, r manager.Request) (manager.Response, error) {
		res, err := call(ctx, r)
		if r.Action == "vm-delete" && err == nil {
			return manager.Response{}, errors.New("response lost")
		}
		return res, err
	}
	if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", Name: "dev"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.homePath, "deletions", "dev.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reconciled deletion retained journal")
	}
}

func TestPendingCleanupNeverDeletesReplacementReservation(t *testing.T) {
	f, live := deletionFixture(t)
	old := enrollVM(t, f, *live, "dev", "old", "192.0.2.2")
	dir := filepath.Join(f.homePath, "deletions")
	os.MkdirAll(dir, 0700)
	if err := writeJSON(filepath.Join(dir, "dev.json"), old); err != nil {
		t.Fatal(err)
	}
	(*live)["dev"] = manager.Instance{Name: "dev", ID: "new", IP: "192.0.2.3"}
	if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", Name: "dev"}); err == nil {
		t.Fatal("replacement selection not reported")
	}
	if (*live)["dev"].ID != "new" {
		t.Fatal("replacement VM was deleted by old cleanup")
	}
	if _, err := os.Stat(filepath.Join(dir, "dev.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old cleanup did not finish")
	}
}

func TestDeletionValidationAndLegacyCleanup(t *testing.T) {
	f, live := deletionFixture(t)
	for _, r := range []manager.Request{{Action: "vm-delete", Name: "../x"}, {Action: "vm-stop", All: true}} {
		if err := f.delete(t.Context(), r); err == nil {
			t.Fatal("invalid deletion accepted")
		}
	}
	f.uid = func() int { return 0 }
	if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", All: true}); err == nil {
		t.Fatal("root deletion accepted")
	}
	f.uid = func() int { return 1000 }
	(*live)["legacy"] = manager.Instance{Name: "legacy", ID: "old", IP: "192.0.2.2"}
	dir := filepath.Join(f.homePath, "vms", "old")
	os.MkdirAll(dir, 0700)
	os.WriteFile(filepath.Join(dir, "seed.iso"), nil, 0600)
	if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", Name: "legacy"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("legacy VM files retained")
	}
	journalDir := filepath.Join(f.homePath, "deletions")
	os.WriteFile(filepath.Join(journalDir, "bad.json"), []byte(`{"Name":"bad","ID":"../outside","IP":"192.0.2.2"}`), 0600)
	if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", All: true}); err == nil {
		t.Fatal("unsafe journal accepted")
	}
}

func TestNamedDeletionPreservesUnselectedVMAndJournal(t *testing.T) {
	f, live := deletionFixture(t)
	enrollVM(t, f, *live, "delete-me", "old", "192.0.2.2")
	keep := enrollVM(t, f, *live, "keep-me", "keep", "192.0.2.3")
	dir := filepath.Join(f.homePath, "deletions")
	os.MkdirAll(dir, 0700)
	journal := filepath.Join(dir, "keep-me.json")
	os.WriteFile(journal, []byte("unrelated invalid journal"), 0600)
	if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", Name: "delete-me"}); err != nil {
		t.Fatal(err)
	}
	if len(*live) != 1 || (*live)["keep-me"].ID != keep.ID {
		t.Fatal("unselected VM deleted")
	}
	if _, err := os.Stat(filepath.Join(f.homePath, "vms", keep.ID, "rootfs.ext4")); err != nil {
		t.Fatal("unselected VM files deleted")
	}
	data, _ := os.ReadFile(journal)
	if string(data) != "unrelated invalid journal" {
		t.Fatal("unselected journal modified")
	}
	path, _ := sshclient.KnownHostsPath()
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), "fbx:"+keep.ID) {
		t.Fatal("unselected VM trust deleted")
	}
}

func TestDeletionRequiresMetadataWhenManagedTrustRemains(t *testing.T) {
	f, live := deletionFixture(t)
	r := enrollVM(t, f, *live, "dev", "instance", "192.0.2.2")
	metadata := filepath.Join(f.homePath, "vms", r.ID, "host.json")
	if err := os.Remove(metadata); err != nil {
		t.Fatal(err)
	}
	request := manager.Request{Action: "vm-delete", Name: r.Name}
	if err := f.delete(t.Context(), request); err == nil || !strings.Contains(err.Error(), "managed trust remains") {
		t.Fatal("deletion silently orphaned managed trust")
	}
	if len(*live) != 1 {
		t.Fatal("missing metadata released the reservation")
	}
	if err := writeJSON(metadata, r); err != nil {
		t.Fatal(err)
	}
	if err := f.delete(t.Context(), request); err != nil {
		t.Fatal(err)
	}
}

func TestDeletionRejectsCorruptMetadataAndUnreadableTrust(t *testing.T) {
	for _, point := range []string{"metadata", "known-hosts"} {
		t.Run(point, func(t *testing.T) {
			f, live := deletionFixture(t)
			r := enrollVM(t, f, *live, "dev", "instance", "192.0.2.2")
			metadata := filepath.Join(f.homePath, "vms", r.ID, "host.json")
			if point == "metadata" {
				if err := os.WriteFile(metadata, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(metadata); err != nil {
					t.Fatal(err)
				}
				path, _ := sshclient.KnownHostsPath()
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.delete(t.Context(), manager.Request{Action: "vm-delete", Name: r.Name}); err == nil {
				t.Fatal("unsafe cleanup accepted")
			}
			if len(*live) != 1 {
				t.Fatal("unsafe cleanup released VM")
			}
		})
	}
}

func TestPublicDeleteRejectsInvalidRequest(t *testing.T) {
	if err := Delete(t.Context(), manager.Request{Action: "vm-stop"}); err == nil {
		t.Fatal("public deletion accepted a stop request")
	}
}

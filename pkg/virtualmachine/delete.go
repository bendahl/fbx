package virtualmachine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fbx/pkg/config"
	"fbx/pkg/localstate"
	"fbx/pkg/manager"
	"fbx/pkg/sshclient"
)

// Delete keeps public cleanup metadata until both trust and VM files are gone.
func Delete(ctx context.Context, r manager.Request) error { return localLifecycle().delete(ctx, r) }

func validateDeletion(r sshclient.HostRecord) error {
	if !config.Name(r.ID) || !config.Name(r.Name) {
		return errors.New("invalid deletion identity")
	}
	if ip, err := netip.ParseAddr(r.IP); err != nil || !ip.Is4() {
		return errors.New("invalid deletion address")
	}
	if r.PublicKey != "" {
		return r.Validate()
	}
	return nil
}

func (l vmLifecycle) delete(ctx context.Context, r manager.Request) error {
	if l.uid() == 0 {
		return errors.New("delete VMs as your regular account")
	}
	if r.Action != "vm-delete" || (!r.All && !config.Name(r.Name)) {
		return errors.New("invalid VM deletion selector")
	}
	home, err := l.home()
	if err != nil {
		return err
	}
	unlock, err := lockLifecycle(ctx, home)
	if err != nil {
		return err
	}
	defer unlock()
	res, err := l.call(ctx, manager.Request{Action: "vm-list"})
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "deletions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	pending := map[string]sshclient.HostRecord{}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" || (!r.All && entry.Name() != r.Name+".json") {
			continue
		}
		data, err := localstate.Read(filepath.Join(dir, entry.Name()))
		if err != nil {
			return err
		}
		var d sshclient.HostRecord
		if err := json.Unmarshal(data, &d); err != nil {
			return err
		}
		if err := validateDeletion(d); err != nil {
			return err
		}
		if entry.Name() != d.Name+".json" {
			return errors.New("deletion journal name mismatch")
		}
		pending[d.Name] = d
	}
	for _, v := range res.VMs {
		if !r.All && v.Name != r.Name {
			continue
		}
		if old, ok := pending[v.Name]; ok {
			if old.ID != v.ID {
				if err := l.deleteOne(ctx, home, old, res.VMs); err != nil {
					return err
				}
				return fmt.Errorf("finished earlier cleanup for %s; retry deletion to select its replacement", v.Name)
			}
			continue
		}
		d, err := publicHost(home, v)
		if errors.Is(err, os.ErrNotExist) {
			// Unstaged reservations and legacy VMs have no managed identity.
			// Never discard an existing managed entry without its expected key.
			d = sshclient.HostRecord{ID: v.ID, Name: v.Name, IP: v.IP}
			err = checkMissingHostMetadata(v.ID)
		}
		if err != nil {
			return err
		}
		if err := validateDeletion(d); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(dir, v.Name+".json"), d); err != nil {
			return err
		}
		pending[v.Name] = d
	}
	if len(pending) == 0 && !r.All {
		return os.ErrNotExist
	}
	var result error
	for _, name := range slices.Sorted(maps.Keys(pending)) {
		if err := l.deleteOne(ctx, home, pending[name], res.VMs); err != nil {
			result = errors.Join(result, fmt.Errorf("delete %s: %w", name, err))
		}
	}
	return result
}

func checkMissingHostMetadata(id string) error {
	path, err := sshclient.KnownHostsPath()
	if err != nil {
		return err
	}
	data, err := localstate.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, field := range strings.Fields(string(data)) {
		if field == "fbx:"+id {
			return errors.New("public host metadata is missing but managed trust remains; restore host.json or resolve the known_hosts entry before deletion")
		}
	}
	return nil
}

func (l vmLifecycle) deleteOne(ctx context.Context, home string, d sshclient.HostRecord, live []manager.Instance) error {
	for _, v := range live {
		if v.ID != d.ID || v.Name != d.Name {
			continue
		}
		if _, err := l.call(ctx, manager.Request{Action: "vm-delete", Name: d.Name, ID: d.ID}); err != nil {
			res, queryErr := l.call(ctx, manager.Request{Action: "vm-get", Name: d.Name})
			if !errors.Is(queryErr, os.ErrNotExist) && (queryErr != nil || res.VM.ID == d.ID) {
				return errors.Join(err, queryErr)
			}
		}
		break
	}
	if d.PublicKey != "" {
		path, err := sshclient.KnownHostsPath()
		if err != nil {
			return err
		}
		if err := sshclient.RemoveHost(ctx, path, d); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(home, "vms", d.ID)); err != nil {
		return err
	}
	if err := localstate.SyncDir(filepath.Join(home, "vms")); err != nil {
		return err
	}
	return localstate.Remove(filepath.Join(home, "deletions", d.Name+".json"))
}

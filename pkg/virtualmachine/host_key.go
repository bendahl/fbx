package virtualmachine

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"fbx/pkg/config"
	"fbx/pkg/localstate"
	"fbx/pkg/manager"
	"fbx/pkg/sshclient"
)

func publicHost(home string, v manager.Instance) (sshclient.HostRecord, error) {
	var r sshclient.HostRecord
	if !config.Name(v.ID) {
		return r, fmt.Errorf("invalid VM identity in manager response")
	}
	data, err := localstate.Read(filepath.Join(home, "vms", v.ID, "host.json"))
	if err != nil {
		return r, fmt.Errorf("read public host identity for VM %s: %w; restore its host.json or recreate legacy VMs after backing up data", v.Name, err)
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, fmt.Errorf("decode public host identity for VM %s: %w", v.Name, err)
	}
	if err := r.Validate(); err != nil {
		return r, err
	}
	if r.ID != v.ID || r.Name != v.Name || r.IP != v.IP {
		return r, fmt.Errorf("saved public host identity does not match VM %s", v.Name)
	}
	return r, nil
}

func registerHost(ctx context.Context, home string, v manager.Instance) error {
	r, err := publicHost(home, v)
	if err != nil {
		return err
	}
	path, err := sshclient.KnownHostsPath()
	if err != nil {
		return err
	}
	return sshclient.EnsureHost(ctx, path, r)
}

// SSHClient checks saved trust without changing it during provisioning.
func SSHClient(ctx context.Context, v manager.Instance, identity string) (sshclient.Client, error) {
	home, err := localLifecycle().home()
	if err != nil {
		return sshclient.Client{}, err
	}
	unlock, err := lockLifecycle(ctx, home)
	if err != nil {
		return sshclient.Client{}, err
	}
	defer unlock()
	if err := checkPendingDeletion(home, v.Name); err != nil {
		return sshclient.Client{}, err
	}
	r, err := publicHost(home, v)
	if err != nil {
		return sshclient.Client{}, err
	}
	path, err := sshclient.KnownHostsPath()
	if err != nil {
		return sshclient.Client{}, err
	}
	if err := sshclient.CheckHost(path, r); err != nil {
		return sshclient.Client{}, err
	}
	return sshclient.Client{User: v.Spec.User, IP: v.IP, Identity: identity, HostAlias: "fbx-" + v.ID, KnownHosts: path}, nil
}

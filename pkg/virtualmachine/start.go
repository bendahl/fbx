package virtualmachine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"fbx/pkg/config"
	"fbx/pkg/images"
	"fbx/pkg/manager"

	"golang.org/x/crypto/ssh"
)

// vmLifecycle keeps host operations explicit so orchestration can be tested without KVM.
type vmLifecycle struct {
	call        func(context.Context, manager.Request) (manager.Response, error)
	home        func() (string, error)
	uid         func() int
	validateKey func(string) error
	stage       func(context.Context, string, string, manager.Instance) (string, error)
	stderr      io.Writer
}

func localLifecycle() vmLifecycle {
	return vmLifecycle{
		call: manager.Call, home: images.Home, uid: os.Geteuid,
		validateKey: validateKey, stage: stage, stderr: os.Stderr,
	}
}

// Create reserves a VM and prepares its disk and seed without starting it.
// Retrying creation preserves an existing definition and completes missing staging.
func Create(ctx context.Context, name string, spec config.VM) (manager.Instance, error) {
	return localLifecycle().create(ctx, name, spec)
}

// Start starts an existing VM using its saved definition and prepared assets.
func Start(ctx context.Context, name string) (manager.Instance, error) {
	return localLifecycle().start(ctx, name)
}

func (lifecycle vmLifecycle) create(ctx context.Context, name string, spec config.VM) (manager.Instance, error) {
	if lifecycle.uid() == 0 {
		return manager.Instance{}, errors.New("create VMs as your regular account")
	}
	if !config.Name(name) {
		return manager.Instance{}, fmt.Errorf("invalid VM name %q", name)
	}
	home, err := lifecycle.home()
	if err != nil {
		return manager.Instance{}, err
	}
	base := filepath.Join(home, "vms")
	if err = os.MkdirAll(base, 0700); err != nil {
		return manager.Instance{}, err
	}
	unlock, err := lockLifecycle(ctx, home)
	if err != nil {
		return manager.Instance{}, err
	}
	defer unlock()
	if err := checkPendingDeletion(home, name); err != nil {
		return manager.Instance{}, err
	}
	found, err := lifecycle.call(ctx, manager.Request{Action: "vm-get", Name: name})
	v := found.VM
	if errors.Is(err, os.ErrNotExist) {
		spec.Defaults()
		if err = spec.Validate(); err != nil {
			return manager.Instance{}, err
		}
		if _, err = os.Stat(filepath.Join(home, "images", spec.Image, "rootfs.ext4")); err != nil {
			return manager.Instance{}, fmt.Errorf("registered image %s: %w", spec.Image, err)
		}
		if err = lifecycle.validateKey(spec.SSHKey); err != nil {
			return manager.Instance{}, err
		}
		res, err := lifecycle.call(ctx, manager.Request{Action: "vm-reserve", Name: name, Spec: spec})
		if err != nil {
			return manager.Instance{}, err
		}
		v = res.VM
	} else if err != nil {
		return manager.Instance{}, err
	}
	if !config.Name(v.ID) {
		return manager.Instance{}, errors.New("invalid VM identity in manager response")
	}
	target := filepath.Join(base, v.ID)
	if st, err := os.Lstat(target); os.IsNotExist(err) {
		if v.Running {
			return manager.Instance{}, errors.New("running VM assets are missing; stop and restore or recreate it")
		}
		if spec.Password != "" {
			v.Spec.Password = spec.Password
		}
		password, err := lifecycle.stage(ctx, base, target, v)
		if err != nil {
			return manager.Instance{}, err
		}
		if password != "" {
			fmt.Fprintf(lifecycle.stderr, "Guest sudo password for %s: %s\n", name, password)
		}
	} else if err != nil {
		return manager.Instance{}, err
	} else if !st.IsDir() {
		return manager.Instance{}, errors.New("VM path is not a directory")
	}
	if err := registerHost(ctx, home, v); err != nil {
		return manager.Instance{}, err
	}
	return v, nil
}

func (lifecycle vmLifecycle) start(ctx context.Context, name string) (manager.Instance, error) {
	if lifecycle.uid() == 0 {
		return manager.Instance{}, errors.New("start VMs as your regular account")
	}
	if !config.Name(name) {
		return manager.Instance{}, fmt.Errorf("invalid VM name %q", name)
	}
	home, err := lifecycle.home()
	if err != nil {
		return manager.Instance{}, err
	}
	unlock, err := lockLifecycle(ctx, home)
	if err != nil {
		return manager.Instance{}, err
	}
	defer unlock()
	if err := checkPendingDeletion(home, name); err != nil {
		return manager.Instance{}, err
	}
	res, err := lifecycle.call(ctx, manager.Request{Action: "vm-get", Name: name})
	if errors.Is(err, os.ErrNotExist) {
		return manager.Instance{}, fmt.Errorf("VM %s does not exist; create it with fbx vm create or fbx stack create: %w", name, err)
	}
	if err != nil {
		return manager.Instance{}, err
	}
	if err := registerHost(ctx, home, res.VM); err != nil {
		return manager.Instance{}, err
	}
	if _, err := lifecycle.call(ctx, manager.Request{Action: "vm-start", Name: name, ID: res.VM.ID}); err != nil {
		return manager.Instance{}, err
	}
	return res.VM, nil
}

func validateKey(key string) error {
	_, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return err
	}
	if len(options) > 0 || len(rest) > 0 || strings.ContainsAny(key, "\r\n") {
		return errors.New("supply one unadorned OpenSSH public key")
	}
	return nil
}

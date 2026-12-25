package virtualmachine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"fbx/pkg/config"
	"fbx/pkg/disk"
	"fbx/pkg/guest"
	"fbx/pkg/host"
	"fbx/pkg/images"
	"fbx/pkg/manager"
)

// vmLifecycle keeps host operations explicit so orchestration can be tested without KVM.
type vmLifecycle struct {
	call        func(context.Context, manager.Request) (manager.Response, error)
	home        func() (string, error)
	uid         func() int
	validateKey func(context.Context, string) error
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
	lock, err := os.OpenFile(filepath.Join(base, "."+name+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return manager.Instance{}, err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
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
		if err = lifecycle.validateKey(ctx, spec.SSHKey); err != nil {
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
	target := filepath.Join(base, v.ID)
	if st, err := os.Stat(target); os.IsNotExist(err) {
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
	return v, nil
}

func (lifecycle vmLifecycle) start(ctx context.Context, name string) (manager.Instance, error) {
	if lifecycle.uid() == 0 {
		return manager.Instance{}, errors.New("start VMs as your regular account")
	}
	if !config.Name(name) {
		return manager.Instance{}, fmt.Errorf("invalid VM name %q", name)
	}
	res, err := lifecycle.call(ctx, manager.Request{Action: "vm-get", Name: name})
	if errors.Is(err, os.ErrNotExist) {
		return manager.Instance{}, fmt.Errorf("VM %s does not exist; create it with fbx vm create or fbx stack create: %w", name, err)
	}
	if err != nil {
		return manager.Instance{}, err
	}
	if _, err := lifecycle.call(ctx, manager.Request{Action: "vm-start", Name: name}); err != nil {
		return manager.Instance{}, err
	}
	return res.VM, nil
}
func validateKey(ctx context.Context, key string) error {
	fields := strings.Fields(key)
	if len(fields) < 2 || strings.ContainsAny(key, "\r\n") || (!strings.HasPrefix(fields[0], "ssh-") && !strings.HasPrefix(fields[0], "ecdsa-") && !strings.HasPrefix(fields[0], "sk-")) {
		return errors.New("supply one OpenSSH public key with --ssh-pubkey or ssh_pubkey")
	}
	c := exec.CommandContext(ctx, "ssh-keygen", "-l", "-f", "/dev/stdin")
	c.Stdin = strings.NewReader(key + "\n")
	if err := c.Run(); err != nil {
		return fmt.Errorf("invalid SSH public key: %w", err)
	}
	return nil
}
func stage(ctx context.Context, base, target string, v manager.Instance) (string, error) {
	var password string
	var err error
	if v.Spec.Password == "" {
		password, v.Spec.Password, err = guest.Password()
		if err != nil {
			return "", err
		}
	}
	if err = v.Spec.Validate(); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(base, ".vm-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	image := filepath.Join(filepath.Dir(base), "images", v.Spec.Image)
	if _, err = disk.Import(ctx, filepath.Join(image, "rootfs.ext4"), filepath.Join(stage, "rootfs.ext4"), v.Spec.Disk); err != nil {
		return "", err
	}
	for _, asset := range []string{"kernel", "initrd"} {
		if err = disk.CopyAsset(ctx, filepath.Join(image, asset), filepath.Join(stage, asset), 0600); err != nil {
			return "", err
		}
	}
	private, err := os.MkdirTemp(base, ".seed-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(private)
	xorriso, err := host.Tool("xorriso")
	if err != nil {
		return "", err
	}
	prefix := netip.MustParsePrefix(v.CIDR)
	if err = guest.WriteSeed(ctx, xorriso, private, filepath.Join(stage, "seed.iso"), "fbx-"+v.ID, v.MAC, v.Spec, netip.MustParseAddr(v.IP), prefix.Addr().Next(), prefix); err != nil {
		return "", err
	}
	return password, os.Rename(stage, target)
}

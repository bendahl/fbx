package virtualmachine

import (
	"context"
	"errors"
	"fmt"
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

func Start(ctx context.Context, name string, spec config.VM, cfg config.File) error {
	if os.Geteuid() == 0 {
		return errors.New("start VMs as your regular account")
	}
	home, err := images.Home()
	if err != nil {
		return err
	}
	base := filepath.Join(home, "vms")
	if err = os.MkdirAll(base, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(base, "."+name+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	found, err := manager.Call(ctx, manager.Request{Action: "vm-get", Name: name})
	v := found.VM
	if errors.Is(err, os.ErrNotExist) {
		spec.Defaults()
		if err = spec.Validate(); err != nil {
			return err
		}
		if configImage, ok := cfg.Image[spec.Image]; ok {
			if err = images.Create(ctx, spec.Image, configImage); err != nil {
				return err
			}
		}
		if _, err = os.Stat(filepath.Join(home, "images", spec.Image, "rootfs.ext4")); err != nil {
			return fmt.Errorf("registered image %s: %w", spec.Image, err)
		}
		if network, ok := cfg.Network[spec.Network]; ok {
			if _, err = manager.Call(ctx, manager.Request{Action: "network-create", Name: spec.Network, CIDR: network.CIDR}); err != nil {
				return err
			}
		}
		if err = validateKey(ctx, spec.SSHKey); err != nil {
			return err
		}
		res, err := manager.Call(ctx, manager.Request{Action: "vm-reserve", Name: name, Spec: spec})
		if err != nil {
			return err
		}
		v = res.VM
	} else if err != nil {
		return err
	}
	target := filepath.Join(base, v.ID)
	if _, err = os.Stat(target); os.IsNotExist(err) {
		if spec.Password != "" {
			v.Spec.Password = spec.Password
		}
		password, err := stage(ctx, base, target, v)
		if err != nil {
			return err
		}
		if password != "" {
			fmt.Fprintf(os.Stderr, "Guest sudo password for %s: %s\n", name, password)
		}
	} else if err != nil {
		return err
	}
	_, err = manager.Call(ctx, manager.Request{Action: "vm-start", Name: name})
	if err == nil {
		fmt.Printf("%s\t%s\t%s\n", v.Name, v.ID, v.IP)
	}
	return err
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

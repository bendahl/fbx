package virtualmachine

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"

	"fbx/pkg/disk"
	"fbx/pkg/guest"
	"fbx/pkg/host"
	"fbx/pkg/localstate"
	"fbx/pkg/manager"
	"fbx/pkg/sshclient"
)

type vmStaging struct {
	importDisk func(context.Context, string, string, int64) (bool, error)
	copyAsset  func(context.Context, string, string, os.FileMode) error
	injectKey  func(context.Context, string) (string, error)
	writeSeed  func(context.Context, string, string, manager.Instance) error
}

func localStaging() vmStaging {
	return vmStaging{importDisk: disk.Import, copyAsset: disk.CopyAsset, injectKey: disk.InjectHostKey, writeSeed: writeVMSeed}
}

func stage(ctx context.Context, base, target string, v manager.Instance) (string, error) {
	return localStaging().stage(ctx, base, target, v)
}

func (s vmStaging) stage(ctx context.Context, base, target string, v manager.Instance) (string, error) {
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
	staging, err := os.MkdirTemp(base, ".vm-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	image := filepath.Join(filepath.Dir(base), "images", v.Spec.Image)
	rootfs := filepath.Join(staging, "rootfs.ext4")
	if _, err = s.importDisk(ctx, filepath.Join(image, "rootfs.ext4"), rootfs, v.Spec.Disk); err != nil {
		return "", err
	}
	public, err := s.injectKey(ctx, rootfs)
	if err != nil {
		return "", err
	}
	// injectKey has already removed all temporary private-key files. Only this
	// public identity is published with the disk; the seed never contains host keys.
	r := sshclient.HostRecord{ID: v.ID, Name: v.Name, IP: v.IP, PublicKey: public}
	if err := r.Validate(); err != nil {
		return "", err
	}
	if err := writeJSON(filepath.Join(staging, "host.json"), r); err != nil {
		return "", err
	}
	for _, asset := range []string{"kernel", "initrd"} {
		if err = s.copyAsset(ctx, filepath.Join(image, asset), filepath.Join(staging, asset), 0600); err != nil {
			return "", err
		}
	}
	private, err := os.MkdirTemp(base, ".seed-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(private)
	if err := s.writeSeed(ctx, private, filepath.Join(staging, "seed.iso"), v); err != nil {
		return "", err
	}
	if err := os.Rename(staging, target); err != nil {
		return "", err
	}
	return password, localstate.SyncDir(base)
}

func writeVMSeed(ctx context.Context, staging, output string, v manager.Instance) error {
	prefix, prefixErr := netip.ParsePrefix(v.CIDR)
	ip, ipErr := netip.ParseAddr(v.IP)
	if err := errors.Join(prefixErr, ipErr); err != nil {
		return err
	}
	xorriso, err := host.Tool("xorriso")
	if err != nil {
		return err
	}
	return guest.WriteSeed(ctx, xorriso, staging, output, "fbx-"+v.ID, v.MAC, v.Spec, ip, prefix.Addr().Next(), prefix)
}

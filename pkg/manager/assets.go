package manager

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

// openVMAssetRoot confines subsequent asset access to the owner's home. The
// caller closes the root; account lookup is injected without changing file access.
func openVMAssetRoot(ownerUID int, lookupAccount func(string) (*user.User, error)) (*os.Root, error) {
	account, err := lookupAccount(strconv.Itoa(ownerUID))
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(account.HomeDir)
}

// copyVMBootAssets validates and copies each boot asset in startup order, closing
// each source before opening the next and preserving both copy and close errors.
func copyVMBootAssets(ownerHome *os.Root, assetDir, jailRootDir string, ownerUID int) error {
	for _, name := range []string{"kernel", "seed.iso", "initrd"} {
		source, err := openVMAsset(ownerHome, assetDir, name, os.O_RDONLY, ownerUID)
		if err != nil {
			return err
		}
		err = copyBootAsset(filepath.Join(jailRootDir, name), source)
		if err = errors.Join(err, source.Close()); err != nil {
			return err
		}
	}
	return nil
}

// openVMAsset keeps asset access confined to the user's home and rejects
// nonregular files without blocking on FIFOs. Root.OpenFile follows symlinks
// within that root even with O_NOFOLLOW; descriptor validation checks the target.
func openVMAsset(root *os.Root, assets, name string, flags, uid int) (*os.File, error) {
	f, err := root.OpenFile(filepath.Join(assets, name), flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if err := validateVMAsset(f, name, uid); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// validateVMAsset also accepts already-open descriptors so tests can cover a
// file unlinked after opening and stat failures without race-prone path tricks.
func validateVMAsset(f *os.File, name string, uid int) error {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || int(st.Sys().(*syscall.Stat_t).Uid) != uid || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return fmt.Errorf("unsafe VM asset %s", name)
	}
	return nil
}

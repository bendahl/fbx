package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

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

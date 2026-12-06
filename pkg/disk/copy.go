package disk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

type checkedReader struct {
	context.Context
	io.Reader
}

func (r checkedReader) Read(p []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func CopyAsset(ctx context.Context, source, dest string, mode os.FileMode) (err error) {
	in, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("%s must be a nonempty regular file", source)
	}
	if filepath.Base(dest) == "rootfs.ext4" && info.Size()%512 != 0 {
		return fmt.Errorf("%s size must be a multiple of 512 bytes", source)
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if err := out.Chmod(mode); err != nil {
		return err
	}
	_, err = io.Copy(out, checkedReader{Context: ctx, Reader: in})
	return err
}

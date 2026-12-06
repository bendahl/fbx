package sshclient

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

func (c Client) Transfer(ctx context.Context, from, to string, recursive, download bool) error {
	if download {
		return c.download(ctx, from, to, recursive)
	}
	return c.upload(ctx, from, to, recursive)
}

func (c Client) upload(ctx context.Context, from, to string, recursive bool) error {
	st, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if st.IsDir() && !recursive {
		return errors.New("directory transfer requires recursive: true")
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		return errors.New("unsupported upload source")
	}
	base := filepath.Base(filepath.Clean(from))
	if base == "." || base == "/" {
		absolute, err := filepath.Abs(from)
		if err != nil {
			return err
		}
		base = filepath.Base(absolute)
		if base == "/" {
			return errors.New("cannot upload the filesystem root")
		}
	}
	command := `set -eu
 umask 077
 tmp=$(mktemp -d)
 trap 'rm -rf -- "$tmp"' EXIT
 tar -xf - -C "$tmp"
 cp -a -- "$tmp"/` + Quote(base) + " " + Quote(to)
	reader, writer := io.Pipe()
	defer reader.Close()
	result := make(chan error, 1)
	go func() {
		err := pack(ctx, writer, from, base)
		_ = writer.CloseWithError(err)
		result <- err
	}()
	remoteErr := c.Run(ctx, command, reader, io.Discard, os.Stderr)
	_ = reader.Close()
	return errors.Join(remoteErr, <-result)
}
func pack(ctx context.Context, output io.Writer, source, base string) error {
	archive := tar.NewWriter(output)
	err := filepath.WalkDir(source, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil
		}
		relative, err := filepath.Rel(source, p)
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(filepath.Join(base, relative))
		if err = archive.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		file, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer file.Close()
		st, err := file.Stat()
		if err != nil {
			return err
		}
		if !os.SameFile(info, st) {
			return fmt.Errorf("upload source changed during transfer: %s", p)
		}
		_, err = io.CopyN(archive, file, header.Size)
		return err
	})
	return errors.Join(err, archive.Close())
}

func (c Client) download(ctx context.Context, from, to string, recursive bool) error {
	from = path.Clean(from)
	if from == "/" || from == "." || from == ".." {
		return errors.New("download requires a named file or directory")
	}
	base := path.Base(from)
	check := ""
	if !recursive {
		check = `if test -d "$item"; then echo 'directory transfer requires recursive: true' >&2; exit 1; fi;`
	}
	command := `set -eu; cd -- ` + Quote(path.Dir(from)) + `; item=` + Quote(base) + `; ` +
		`if ! test -e "$item" && ! test -L "$item"; then exit 1; fi; if test -L "$item"; then tar -cf - --files-from /dev/null; exit; fi; ` + check + `
  find "./$item" \( -type f -o -type d \) -print0 | tar -cf - --no-recursion --null -T -`
	// Stage before writing to the destination so remote failure leaves it intact.
	stage, err := os.MkdirTemp("", "fbx-download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	result := make(chan error, 1)
	go func() {
		err := c.Run(ctx, command, nil, writer, os.Stderr)
		_ = writer.CloseWithError(err)
		result <- err
	}()
	extractErr := unpack(reader, root, base)
	if extractErr != nil {
		_ = reader.Close()
	}
	if err = errors.Join(extractErr, <-result); err != nil {
		return err
	}
	source := filepath.Join(stage, base)
	if _, err = os.Stat(source); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if st, err := os.Stat(to); err == nil && st.IsDir() {
		to = filepath.Join(to, base)
	}
	return merge(source, to)
}
func unpack(reader io.Reader, root *os.Root, base string) error {
	archive := tar.NewReader(reader)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			_, err = io.Copy(io.Discard, reader)
			return err
		}
		if err != nil {
			return err
		}
		name := path.Clean(header.Name)
		if name != base && !strings.HasPrefix(name, base+"/") {
			return fmt.Errorf("unexpected download archive path %q", header.Name)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err = root.MkdirAll(name, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			if parent := path.Dir(name); parent != "." {
				if err = root.MkdirAll(parent, 0700); err != nil {
					return err
				}
			}
			file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(header.Mode)&0777)
			if err != nil {
				return err
			}
			_, err = io.Copy(file, archive)
			if err = errors.Join(err, file.Close()); err != nil {
				return err
			}
		}
	}
}
func merge(source, dest string) error {
	return filepath.WalkDir(source, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, name)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if st, err := os.Lstat(target); err == nil {
			if d.IsDir() != st.IsDir() || (!st.IsDir() && !st.Mode().IsRegular()) {
				return fmt.Errorf("cannot overwrite %s", target)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if d.IsDir() {
			if err := os.Mkdir(target, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			return nil
		}
		src, err := os.Open(name)
		if err != nil {
			return err
		}
		defer src.Close()
		st, err := src.Stat()
		if err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(target), ".fbx-copy-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = io.Copy(f, src)
		if err = errors.Join(err, f.Chmod(st.Mode().Perm()), f.Close()); err != nil {
			return err
		}
		return os.Rename(f.Name(), target)
	})
}

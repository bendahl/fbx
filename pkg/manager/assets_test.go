package manager

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestOpenVMAssetRejectsUnsafeFiles(t *testing.T) {
	for _, name := range []string{"missing", "directory", "FIFO", "hard link", "wrong owner", "root escape"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			assets := filepath.Join(dir, "assets")
			if err := os.Mkdir(assets, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(assets, "kernel")
			if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			uid := os.Getuid()
			switch name {
			case "missing", "directory", "FIFO":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "directory":
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "FIFO":
				if err := syscall.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "hard link":
				if err := os.Link(path, filepath.Join(assets, "extra")); err != nil {
					t.Fatal(err)
				}
			case "wrong owner":
				uid++
			case "root escape":
				outside := t.TempDir()
				if err := os.WriteFile(filepath.Join(outside, "kernel"), []byte("outside"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(assets); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, assets); err != nil {
					t.Fatal(err)
				}
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			f, err := openVMAsset(root, "assets", "kernel", os.O_RDONLY, uid)
			if f != nil {
				f.Close()
				t.Fatal("unsafe asset returned an open file")
			}
			if err == nil {
				t.Fatal("unsafe asset accepted")
			}
		})
	}
}

func TestOpenVMAssetFollowsInRootSymlink(t *testing.T) {
	// Characterize the existing os.Root behavior, including target validation.
	// O_NOFOLLOW does not prevent Root.OpenFile from resolving in-root symlinks.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "target"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", filepath.Join(dir, "kernel")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := openVMAsset(root, ".", "kernel", os.O_RDONLY, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := io.ReadAll(f)
	if err != nil || string(got) != "fixture" {
		t.Fatalf("symlink target = %q, %v", got, err)
	}
	if f, err := openVMAsset(root, ".", "kernel", os.O_RDONLY, os.Getuid()+1); err == nil {
		f.Close()
		t.Fatal("symlink bypassed target ownership validation")
	}
}

func TestOpenVMAssetAccessModes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		flags    int
		writable bool
	}{
		{name: "boot asset", flags: os.O_RDONLY},
		{name: "root disk", flags: os.O_RDWR, writable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "asset"), []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			f, err := openVMAsset(root, ".", "asset", tc.flags, os.Getuid())
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			data := make([]byte, len("fixture"))
			if _, err := f.ReadAt(data, 0); err != nil || string(data) != "fixture" {
				t.Fatalf("asset read = %q, %v", data, err)
			}
			_, err = f.WriteAt([]byte("changed"), 0)
			if tc.writable {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, syscall.EBADF) {
				t.Fatalf("read-only write = %v; want bad descriptor", err)
			}
		})
	}
}

func TestValidateVMAssetDescriptorBoundaries(t *testing.T) {
	for _, name := range []string{"one link", "zero links", "two links", "closed descriptor"} {
		t.Run(name, func(t *testing.T) {
			f := aclTestDisk(t)
			switch name {
			case "zero links":
				if err := os.Remove(f.Name()); err != nil {
					t.Fatal(err)
				}
			case "two links":
				if err := os.Link(f.Name(), f.Name()+"-extra"); err != nil {
					t.Fatal(err)
				}
			case "closed descriptor":
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			err := validateVMAsset(f, "kernel", os.Getuid())
			if name == "one link" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "unsafe VM asset kernel") {
				t.Fatalf("validation = %v; want unsafe asset", err)
			}
		})
	}
}

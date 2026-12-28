package disk

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fbx/pkg/host"
	"golang.org/x/crypto/ssh"
)

func TestHostKeyInjectionAndPrivateFileCleanup(t *testing.T) {
	for _, point := range []string{"", "write", "missing", "private-content", "public-content", "private-stat", "public-stat", "owner", "mode", "type", "sync"} {
		t.Run(point, func(t *testing.T) {
			dir := t.TempDir()
			image := filepath.Join(dir, "rootfs.ext4")
			if err := os.WriteFile(image, nil, 0600); err != nil {
				t.Fatal(err)
			}
			failure := errors.New("injected disk failure")
			var privateData, publicData []byte
			var scratch string
			d := diskOperations{run: func(_ context.Context, c diskCommand) ([]byte, error) {
				if c.tool != "debugfs" {
					t.Fatal("unexpected tool")
				}
				if c.args[0] == "-w" {
					scratch = c.dir
					st, err := os.Stat(c.dir)
					if err != nil || st.Mode().Perm() != 0700 {
						t.Fatal("unprotected key staging directory")
					}
					privateData, err = os.ReadFile(filepath.Join(c.dir, "host-key"))
					if err != nil {
						t.Fatal(err)
					}
					publicData, err = os.ReadFile(filepath.Join(c.dir, "host-key.pub"))
					if err != nil {
						t.Fatal(err)
					}
					for _, name := range []string{"host-key", "host-key.pub", "commands"} {
						st, err := os.Stat(filepath.Join(c.dir, name))
						if err != nil || st.Mode().Perm() != 0600 {
							t.Fatal("unprotected staging file")
						}
					}
					commands, _ := os.ReadFile(filepath.Join(c.dir, "commands"))
					if bytes.Contains(commands, privateData) || strings.Contains(string(commands), "cat ") {
						t.Fatal("private key could reach command output")
					}
					for _, expected := range []string{"uid 0", "gid 0", "mode 0100600", "mode 0100644", "write host-key " + guestHostKey} {
						if !strings.Contains(string(commands), expected) {
							t.Fatal("missing guest ownership or installation command")
						}
					}
					if point == "write" {
						return nil, failure
					}
					if point == "missing" {
						return nil, nil
					} // debugfs can fail with status zero.
					for name, data := range map[string][]byte{"host-key": privateData, "host-key.pub": publicData} {
						if point == "private-content" && name == "host-key" || point == "public-content" && name == "host-key.pub" {
							data = []byte("incorrect data")
						}
						if err := os.WriteFile(filepath.Join(c.dir, "installed-"+name), data, 0600); err != nil {
							t.Fatal(err)
						}
					}
					if point == "sync" {
						if err := os.Remove(image); err != nil {
							t.Fatal(err)
						}
					}
					return nil, nil
				}
				isPublic := strings.HasSuffix(c.args[1], ".pub")
				if point == "private-stat" && !isPublic || point == "public-stat" && isPublic {
					return nil, failure
				}
				mode := "0600"
				if isPublic {
					mode = "0644"
				}
				stat := "Inode: 12 Type: regular Mode: " + mode + " Flags: 0\nUser: 0 Group: 0 Project: 0\n"
				if point == "owner" {
					stat = strings.ReplaceAll(stat, "User: 0", "User: 1000")
				}
				if point == "mode" {
					stat = strings.ReplaceAll(stat, mode, "0777")
				}
				if point == "type" {
					stat = strings.ReplaceAll(stat, "regular", "symlink")
				}
				return []byte(stat), nil
			}}
			public, err := d.injectHostKey(t.Context(), image)
			if point != "" {
				if err == nil || public != "" {
					t.Fatal("failed injection returned a usable identity")
				}
				if strings.Contains(err.Error(), "PRIVATE KEY") {
					t.Fatal("error disclosed private key")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				key, err := ssh.ParsePrivateKey(privateData)
				if err != nil || !bytes.Equal(ssh.MarshalAuthorizedKey(key.PublicKey()), publicData) || public != strings.TrimSpace(string(publicData)) {
					t.Fatal("public identity does not match injected private key")
				}
			}
			if _, err := os.Stat(scratch); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("temporary private-key files survived injection")
			}
			leftovers, _ := filepath.Glob(filepath.Join(dir, ".host-key-*"))
			if len(leftovers) != 0 {
				t.Fatal("private-key staging directory retained")
			}
		})
	}
}

func TestHostKeyInjectionRequiresStagingDirectory(t *testing.T) {
	if _, err := (diskOperations{}).injectHostKey(t.Context(), filepath.Join(t.TempDir(), "missing", "disk")); err == nil {
		t.Fatal("accepted missing disk staging directory")
	}
}

func TestInjectHostKeyIntoRealOfflineExt4(t *testing.T) {
	mkfs, err := host.Tool("mke2fs")
	if err != nil {
		t.Skip("mke2fs unavailable; simulated injection tests still run")
	}
	if _, err := host.Tool("debugfs"); err != nil {
		t.Skip("debugfs unavailable; simulated injection tests still run")
	}
	dir := t.TempDir()
	image := filepath.Join(dir, "disk with spaces.ext4")
	f, err := os.Create(image)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(f.Truncate(16<<20), f.Close()); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(mkfs, "-q", "-t", "ext4", "-F", image).CombinedOutput(); err != nil {
		t.Fatalf("format disposable ext4 image: %v: %s", err, out)
	}
	var previous string
	for range 2 {
		public, err := InjectHostKey(t.Context(), image)
		if err != nil {
			t.Fatal(err)
		}
		if public == previous {
			t.Fatal("new offline disk injection reused a key")
		}
		previous = public
		out, err := runDiskCommand(t.Context(), diskCommand{tool: "debugfs", args: []string{"-R", "cat " + guestHostKey + ".pub", image}})
		if err != nil || strings.TrimSpace(string(out)) != public {
			t.Fatal("real guest public key does not match saved identity")
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(image) {
			t.Fatal("private key or staging artifacts survived real injection")
		}
	}
}

package disk

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

const guestHostKey = "/etc/ssh/ssh_host_ed25519_key"

// InjectHostKey installs a fresh SSH server identity in an unpublished, offline
// VM disk. Callers must never use it on an existing or running VM. Temporary
// private-key files are removed before it returns, including on failure.
func InjectHostKey(ctx context.Context, image string) (string, error) {
	return (diskOperations{run: runDiskCommand}).injectHostKey(ctx, image)
}

func (d diskOperations) injectHostKey(ctx context.Context, image string) (public string, err error) {
	image, err = filepath.Abs(image)
	if err != nil {
		return "", err
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return "", err
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return "", err
	}
	privateData := pem.EncodeToMemory(block)
	publicData := ssh.MarshalAuthorizedKey(signer.PublicKey())
	tmp, err := os.MkdirTemp(filepath.Dir(image), ".host-key-")
	if err != nil {
		return "", err
	}
	defer func() {
		// A cleanup failure must prevent publication of the staged VM.
		err = errors.Join(err, os.RemoveAll(tmp))
		if err != nil {
			public = ""
		}
	}()
	for name, data := range map[string][]byte{"host-key": privateData, "host-key.pub": publicData} {
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0600); err != nil {
			return "", err
		}
	}
	// debugfs may report an individual command failure with exit status zero.
	// Read back both files and their metadata before accepting the injection.
	commands := "mkdir /etc\nmkdir /etc/ssh\nset_inode_field /etc/ssh uid 0\nset_inode_field /etc/ssh gid 0\nset_inode_field /etc/ssh mode 040755\n"
	for _, file := range []struct{ source, target, mode string }{
		{"host-key", guestHostKey, "0100600"},
		{"host-key.pub", guestHostKey + ".pub", "0100644"},
	} {
		commands += fmt.Sprintf("rm %s\nwrite %s %s\nset_inode_field %s uid 0\nset_inode_field %s gid 0\nset_inode_field %s mode %s\ndump %s installed-%s\n",
			file.target, file.source, file.target, file.target, file.target, file.target, file.mode, file.target, file.source)
	}
	if err := os.WriteFile(filepath.Join(tmp, "commands"), []byte(commands), 0600); err != nil {
		return "", err
	}
	if _, err := d.run(ctx, diskCommand{tool: "debugfs", args: []string{"-w", "-f", "commands", image}, dir: tmp}); err != nil {
		return "", fmt.Errorf("install guest SSH host key: %w", err)
	}
	for _, file := range []struct {
		name, mode string
		data       []byte
	}{
		{"host-key", "0600", privateData},
		{"host-key.pub", "0644", publicData},
	} {
		actual, err := os.ReadFile(filepath.Join(tmp, "installed-"+file.name))
		if err != nil {
			return "", fmt.Errorf("verify installed guest SSH host key: %w", err)
		}
		if !bytes.Equal(actual, file.data) {
			return "", errors.New("guest SSH host key was not written correctly")
		}
		target := guestHostKey
		if strings.HasSuffix(file.name, ".pub") {
			target += ".pub"
		}
		stat, err := d.tool(ctx, "debugfs", []string{"-R", "stat " + target, image})
		if err != nil {
			return "", fmt.Errorf("verify guest SSH host-key permissions: %w", err)
		}
		if !hostKeyStatOK(stat, file.mode) {
			return "", errors.New("guest SSH host key has incorrect type, ownership or permissions")
		}
	}
	f, err := os.OpenFile(image, os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(publicData)), nil
}

var hostKeyOwner = regexp.MustCompile(`(?m)^User:\s+0\s+Group:\s+0\s`)

func hostKeyStatOK(stat []byte, mode string) bool {
	return regexp.MustCompile(`Type:\s+regular\s+Mode:\s+`+mode+`\s`).Match(stat) && hostKeyOwner.Match(stat)
}

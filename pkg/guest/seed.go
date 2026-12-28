package guest

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"

	"fbx/pkg/config"
	"go.yaml.in/yaml/v4"
)

type cloudUser struct {
	PasswordHash   string   `yaml:"hashed_passwd,omitempty"`
	Sudo           string   `yaml:"sudo,omitempty"`
	Name           string   `yaml:"name"`
	Groups         []string `yaml:"groups,omitempty"`
	Shell          string   `yaml:"shell"`
	LockPassword   bool     `yaml:"lock_passwd"`
	AuthorizedKeys []string `yaml:"ssh_authorized_keys,omitempty"`
}

func WriteSeed(ctx context.Context, xorriso, staging, output, id, mac string, cfg config.VM, ip, gateway netip.Addr, subnet netip.Prefix) error {
	account := cloudUser{Name: cfg.User, Shell: "/bin/bash", Groups: []string{"sudo"}, PasswordHash: cfg.Password, LockPassword: cfg.Password == "", Sudo: "ALL=(ALL:ALL) ALL"}
	if cfg.SSHKey != "" {
		account.AuthorizedKeys = []string{cfg.SSHKey}
	}
	files := []struct {
		name   string
		header string
		value  any
	}{
		{"meta-data", "", map[string]string{"instance-id": id, "local-hostname": id}},
		{"user-data", "#cloud-config\n", map[string]any{
			"disable_root":    true,
			"ssh_pwauth":      false,
			"ssh_deletekeys":  false,
			"ssh_genkeytypes": []string{},
			"write_files": []map[string]string{{
				"path":        "/etc/ssh/sshd_config.d/00-firecracker-sandbox.conf",
				"permissions": "0644",
				"content":     "HostKey /etc/ssh/ssh_host_ed25519_key\nHostKeyAlgorithms ssh-ed25519\nAuthenticationMethods publickey\nPasswordAuthentication no\nKbdInteractiveAuthentication no\n",
			}},
			"users":  []cloudUser{account},
			"runcmd": [][]string{{"systemctl", "enable", "--now", "ssh.service"}},
		}},
		{"network-config", "", map[string]any{
			"version": 2,
			"ethernets": map[string]any{"sandbox": map[string]any{
				"match":       map[string]string{"macaddress": mac},
				"dhcp4":       false,
				"dhcp6":       false,
				"accept-ra":   false,
				"addresses":   []string{fmt.Sprintf("%s/%d", ip, subnet.Bits())},
				"routes":      []map[string]string{{"to": "0.0.0.0/0", "via": gateway.String()}},
				"nameservers": map[string][]string{"addresses": []string{"1.1.1.1", "9.9.9.9"}},
			}},
		}},
	}
	for _, file := range files {
		data, err := yaml.Marshal(file.value)
		if err != nil {
			return fmt.Errorf("marshal cloud-init %s: %w", file.name, err)
		}
		if err := os.WriteFile(filepath.Join(staging, file.name), append([]byte(file.header), data...), 0600); err != nil {
			return err
		}
	}
	// Rock Ridge preserves the exact filenames cloud-init looks for.
	cmd := exec.CommandContext(ctx, xorriso, "-no_rc", "-as", "mkisofs", "-quiet", "-R", "-V", "CIDATA", "-o", output, staging)
	cmd.Env = []string{"LANG=C"}
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("create NoCloud seed: %w: %s", err, output)
	}
	return os.Chmod(output, 0600)
}

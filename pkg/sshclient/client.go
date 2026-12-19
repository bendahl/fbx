package sshclient

import (
	"context"
	"io"
	"os/exec"
	"strings"
)

type Client struct{ User, IP, Identity string }

func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func (c Client) options() []string {
	a := []string{"-F", "/dev/null", "-q", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "GlobalKnownHostsFile=/dev/null", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ForwardAgent=no"}
	if c.Identity != "" {
		a = append(a, "-i", c.Identity)
	}
	return a
}
func (c Client) Run(ctx context.Context, command string, stdin io.Reader, stdout, stderr io.Writer) error {
	args := append(c.options(), "--", c.User+"@"+c.IP, command)
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return cmd.Run()
}

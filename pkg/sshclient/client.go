package sshclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

type Client struct{ User, IP, Identity, HostAlias, KnownHosts string }

func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func (c Client) options() []string {
	knownHosts := "~/.ssh/known_hosts"
	if c.KnownHosts != "" {
		knownHosts = "\"" + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(c.KnownHosts) + "\""
	}
	a := []string{"-F", "/dev/null", "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + knownHosts, "-o", "GlobalKnownHostsFile=/dev/null", "-o", "UpdateHostKeys=no", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ForwardAgent=no"}
	if c.Identity != "" {
		a = append(a, "-i", c.Identity)
	}
	if c.HostAlias != "" {
		a = append(a, "-o", "HostKeyAlias="+c.HostAlias)
	}
	return a
}
func (c Client) Run(ctx context.Context, command string, stdin io.Reader, stdout, stderr io.Writer) error {
	args := append(c.options(), "--", c.User+"@"+c.IP, command)
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return cmd.Run()
}

// Wait retries boot-time connection failures while preserving SSH diagnostics.
// Authentication and host-key failures require intervention, not another retry.
func (c Client) Wait(ctx context.Context, command string) error {
	var last error
	for {
		var diagnostics bytes.Buffer
		err := c.Run(ctx, command, nil, io.Discard, &diagnostics)
		if err == nil {
			return nil
		}
		message := strings.TrimSpace(diagnostics.String())
		last = fmt.Errorf("SSH: %w: %s", err, message)
		for _, fatal := range []string{"Host key verification failed", "REMOTE HOST IDENTIFICATION HAS CHANGED", "Permission denied", "UNPROTECTED PRIVATE KEY FILE", "Bad configuration option", "no matching host key type"} {
			if strings.Contains(message, fatal) {
				return last
			}
		}
		if exit, ok := err.(*exec.ExitError); !ok || (exit.ExitCode() != 1 && exit.ExitCode() != 255) {
			return last
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for guest: %w (%v)", ctx.Err(), last)
		case <-time.After(time.Second):
		}
	}
}

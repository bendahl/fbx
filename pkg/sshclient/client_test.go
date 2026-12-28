package sshclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeSSH(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+body), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir
}

func TestSSHUsesStrictVerificationAndImmutableAlias(t *testing.T) {
	dir := fakeSSH(t, "printf '%s\\n' \"$@\" > \"$FBX_TEST_ARGS\"\ncat\n")
	argsPath := filepath.Join(dir, "args")
	t.Setenv("FBX_TEST_ARGS", argsPath)
	knownPath := filepath.Join(dir, "known hosts")
	c := Client{User: "sandbox", IP: "192.0.2.2", Identity: "/identity with spaces", HostAlias: "fbx-instance", KnownHosts: knownPath}
	var output strings.Builder
	if err := c.Run(t.Context(), "remote command", strings.NewReader("input"), &output, &output); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(argsPath)
	args := string(data)
	for _, option := range []string{"StrictHostKeyChecking=yes", "UserKnownHostsFile=\"" + knownPath + "\"", "GlobalKnownHostsFile=/dev/null", "UpdateHostKeys=no", "BatchMode=yes", "ForwardAgent=no", "HostKeyAlias=fbx-instance", "-i\n/identity with spaces\n", "--\nsandbox@192.0.2.2\nremote command\n"} {
		if !strings.Contains(args, option) {
			t.Fatalf("missing SSH option %s", option)
		}
	}
	if strings.Contains(args, "StrictHostKeyChecking=no") || output.String() != "input" {
		t.Fatal("unexpected SSH invocation or streams")
	}
}

func TestWaitReportsAuthenticationFailureImmediately(t *testing.T) {
	for _, message := range []string{"Host key verification failed.", "REMOTE HOST IDENTIFICATION HAS CHANGED!", "Permission denied (publickey)."} {
		t.Run(message, func(t *testing.T) {
			fakeSSH(t, "printf '%s\\n' '"+message+"' >&2\nexit 255\n")
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			err := (Client{}).Wait(ctx, "true")
			if err == nil || !strings.Contains(err.Error(), message) || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("missing immediate diagnostic: %v", err)
			}
		})
	}
}

func TestWaitRetriesConnectionAndRetainsLastDiagnostic(t *testing.T) {
	dir := fakeSSH(t, "if test -f \"$FBX_TEST_READY\"; then exit 0; fi\ntouch \"$FBX_TEST_READY\"\necho 'Connection refused' >&2\nexit 255\n")
	t.Setenv("FBX_TEST_READY", filepath.Join(dir, "ready"))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := (Client{}).Wait(ctx, "true"); err != nil {
		t.Fatal(err)
	}
	fakeSSH(t, "echo 'Connection refused' >&2\nexit 255\n")
	ctx, cancel = context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	err := (Client{}).Wait(ctx, "true")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "Connection refused") {
		t.Fatalf("lost wait failure: %v", err)
	}
}

func TestWaitMissingSSHAndQuote(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := (Client{}).Wait(t.Context(), "true"); err == nil {
		t.Fatal("missing SSH accepted")
	}
	if Quote("a'b") != "'a'\\''b'" {
		t.Fatal("unsafe quoting")
	}
}

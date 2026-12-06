package bash

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"fbx/pkg/provisioner"
)

type recordingRemote struct {
	calls []string
	input []string
}

func (r *recordingRemote) Run(_ context.Context, command string, input io.Reader, stdout, stderr io.Writer) error {
	r.calls = append(r.calls, command)
	if input != nil {
		data, err := io.ReadAll(input)
		if err != nil {
			return err
		}
		r.input = append(r.input, string(data))
	}
	switch {
	case strings.Contains(command, "mktemp"):
		_, err := io.WriteString(stdout, "/tmp/firecracker-provision.fixture\n")
		return err
	case strings.HasPrefix(command, "sudo "):
		io.WriteString(stdout, "first block stdout\n")
		io.WriteString(stderr, "first block stderr\n")
		return errors.New("fixture failure")
	}
	return nil
}

func TestApplyStopsAndCleansUpAfterFailedBlock(t *testing.T) {
	remote := &recordingRemote{}
	step, err := New(Config{Commands: []string{"echo first\necho second", "echo skipped"}}, provisioner.Options{
		Remote: remote, Become: true, Password: []byte("fixture-password\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err = step.Apply(t.Context(), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "Bash block 1: fixture failure") {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(remote.calls) != 4 || !strings.HasPrefix(remote.calls[3], "rm -rf -- ") {
		t.Fatalf("expected stage, upload, run, cleanup: %q", remote.calls)
	}
	if !strings.HasPrefix(remote.calls[2], "sudo -k -S -- ") || !strings.Contains(remote.calls[2], "exec </dev/null") || strings.Contains(remote.calls[2], "fixture-password") {
		t.Fatalf("incorrect sudo command: %s", remote.calls[2])
	}
	if len(remote.input) != 2 || remote.input[0] != "echo first\necho second\n" || remote.input[1] != "fixture-password\n" {
		t.Fatal("expected script and password to travel in separate stdin streams")
	}
	if stdout.String() != "first block stdout\n" || stderr.String() != "first block stderr\n" {
		t.Fatalf("unexpected streams: stdout=%q stderr=%q", &stdout, &stderr)
	}
}

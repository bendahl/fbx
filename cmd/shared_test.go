package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRootCommand()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	root.SetIn(strings.NewReader("n\n"))
	root.SetArgs(args)
	err := root.Execute()
	return output.String(), err
}

func TestFlagsAfterVMName(t *testing.T) {
	root := NewRootCommand()
	root.SetArgs([]string{"vm", "create", "dev", "--cpu", "4", "--image=debian:13", "--help"})
	root.SetOut(new(bytes.Buffer))
	cmd, err := root.ExecuteC()
	if err != nil {
		t.Fatal(err)
	}
	fs := cmd.Flags()
	cpu, err := fs.GetInt("cpu")
	if err != nil {
		t.Fatal(err)
	}
	image, err := fs.GetString("image")
	if err != nil {
		t.Fatal(err)
	}
	if fs.Arg(0) != "dev" || cpu != 4 || image != "debian:13" {
		t.Fatalf("got %v, %d, %s", fs.Args(), cpu, image)
	}
}

func TestGeneratedHelpAndCompletion(t *testing.T) {
	for _, test := range []struct {
		args string
		want string
	}{
		{"--help", "Available Commands:"},
		{"version --help", "installed manager versions"},
		{"help vm create", "--ssh-pubkey"},
		{"help vm start", "--all"},
		{"vm start --help", "-f, --file"},
		{"vm stop --help", "-f, --file"},
		{"apply --help", "-f, --file"},
		{"delete --help", "-f, --file"},
		{"vm list -av --help", "-a, --all"},
		{"vm list --a --v --help", "-v, --verbose"},
		{"vm provision -K --help", "-K, --ask-become-pass"},
		{"firecracker --help", "upgrade"},
		{"manager upgrade --help", "Replace the installed manager"},
		{"image create --help", "--digest"},
		{"network delete --help", "--all"},
		{"completion bash", "__start_fbx"},
		{"__complete vm create --c", "--cpu"},
		{"__complete apply --f", "--file"},
		{"__complete vm start --f", "--file"},
		{"__complete vm stop --f", "--file"},
	} {
		t.Run(test.args, func(t *testing.T) {
			output, err := execute(t, strings.Fields(test.args)...)
			if err != nil || !strings.Contains(output, test.want) || strings.Contains(output, "__serve") {
				t.Fatalf("unexpected result %v: %s", err, output)
			}
		})
	}
}

func TestInvalidCommands(t *testing.T) {
	for _, args := range []string{
		"version extra",
		"manager upgrade extra", "vm unknown", "image list extra", "network create missing", "firecracker start extra",
		"vm start", "vm create", "vm create dev --config missing",
		"vm create dev --all", "vm start dev --image image:1", "vm start --all --config missing --cpu 2",
		"apply", "delete", "apply extra -f missing", "delete extra -f missing",
		"vm stop dev --all", "vm delete dev --all", "vm delete -f missing.yaml", "vm provision dev", "vm list --cpu 2",
		"image delete", "network delete dev --all",
	} {
		t.Run(args, func(t *testing.T) {
			output, err := execute(t, strings.Fields(args)...)
			if err == nil || !strings.Contains(output, "Usage:") {
				t.Fatalf("expected usage error, got %v: %s", err, output)
			}
		})
	}
}

func TestBulkDeleteConfirmation(t *testing.T) {
	for _, group := range []string{"image", "network"} {
		output, err := execute(t, group, "delete", "--all")
		if err == nil || err.Error() != "cancelled" || !strings.Contains(output, "Delete all") {
			t.Fatalf("expected cancellation for %s, got %v: %s", group, err, output)
		}
	}
}

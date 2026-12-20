package disk

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandExitStatus(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, scenario string
		allowed        []int
		wantErr        bool
	}{
		{"success", "success", nil, false},
		{"accepted check correction", "corrected", []int{1}, false},
		{"unaccepted correction", "corrected", nil, true},
		{"failure", "failure", []int{1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := diskCommand{tool: "fixture-tool", args: []string{"-test.run=^TestCommandProcess$", "--", "disk-command-fixture", tc.scenario}, successCodes: tc.allowed}
			out, err := runExecutable(t.Context(), executable, request)
			if (err != nil) != tc.wantErr {
				t.Fatalf("command error = %v, want error=%t", err, tc.wantErr)
			}
			if tc.wantErr {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || !strings.Contains(err.Error(), "fixture-tool") || !strings.Contains(err.Error(), "fixture stdout") || !strings.Contains(err.Error(), "fixture stderr") {
					t.Fatalf("missing exit status or diagnostics: %v", err)
				}
			} else if string(out) != "fixture stdout\n" {
				t.Errorf("stdout = %q", out)
			}
		})
	}
}

func TestCommandEnvironmentAndDirectory(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FBX_TEST_UNRELATED", "placeholder")
	dir := t.TempDir()
	_, err = runExecutable(t.Context(), executable, diskCommand{tool: "fixture-tool", dir: dir, args: []string{"-test.run=^TestCommandProcess$", "--", "disk-command-fixture", "environment", dir}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCommandStartFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := runExecutable(ctx, "/fixture/unused", diskCommand{tool: "fixture-tool"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled command error = %v", err)
	}
	if _, err := runExecutable(t.Context(), filepath.Join(t.TempDir(), "missing"), diskCommand{tool: "fixture-tool"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing executable error = %v", err)
	}
	if _, err := runDiskCommand(t.Context(), diskCommand{tool: "fbx-nonexistent-fixture-tool"}); err == nil {
		t.Fatal("accepted missing system tool")
	}
}

// Reexecute this test binary to exercise the real process adapter without host tools.
func TestCommandProcess(t *testing.T) {
	marker := -1
	for i, arg := range os.Args {
		if arg == "disk-command-fixture" {
			marker = i
			break
		}
	}
	if marker < 0 {
		return
	}
	switch os.Args[marker+1] {
	case "environment":
		cwd, err := os.Getwd()
		if err != nil || cwd != os.Args[marker+2] || os.Getenv("LANG") != "C" || os.Getenv("LC_ALL") != "C" || os.Getenv("FBX_TEST_UNRELATED") != "" {
			os.Exit(3)
		}
		os.Exit(0)
	case "success", "corrected", "failure":
		fmt.Fprintln(os.Stdout, "fixture stdout")
		fmt.Fprintln(os.Stderr, "fixture stderr")
		if os.Args[marker+1] == "corrected" {
			os.Exit(1)
		}
		if os.Args[marker+1] == "failure" {
			os.Exit(4)
		}
		os.Exit(0)
	default:
		os.Exit(3)
	}
}

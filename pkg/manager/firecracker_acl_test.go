package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProcessACLArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{name: "grant first identity", args: []string{"-m", "u:60000:rw"}, want: []string{"-m", "u:60000:rw", "/proc/self/fd/3"}},
		{name: "grant last identity", args: []string{"-m", "u:64999:rw"}, want: []string{"-m", "u:64999:rw", "/proc/self/fd/3"}},
		{name: "remove first identity", args: []string{"-x", "u:60000"}, want: []string{"-x", "u:60000", "/proc/self/fd/3"}},
		{name: "remove last identity", args: []string{"-x", "u:64999"}, want: []string{"-x", "u:64999", "/proc/self/fd/3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disk := aclTestDisk(t)
			resolved, executed := 0, 0
			p := process{disk: disk, commands: processCommands{
				resolve: func(name string) (string, error) {
					resolved++
					if name != "setfacl" {
						t.Fatalf("tool = %q; want setfacl", name)
					}
					return "/fixture/setfacl", nil
				},
				run: func(ctx context.Context, executable string, args []string, files []*os.File) ([]byte, error) {
					executed++
					if executable != "/fixture/setfacl" || !slices.Equal(args, tc.want) {
						t.Fatalf("command = %q %q; want resolved setfacl with %q", executable, args, tc.want)
					}
					if len(files) != 1 || files[0] != disk {
						t.Fatal("command did not receive exactly the open disk as its inherited file")
					}
					return []byte("fixture successful output"), nil
				},
			}}
			if err := p.acl(tc.args...); err != nil {
				t.Fatal(err)
			}
			if resolved != 1 || executed != 1 {
				t.Fatalf("resolve/run calls = %d/%d; want one of each", resolved, executed)
			}
		})
	}
}

func TestProcessACLMissingTool(t *testing.T) {
	wantErr := errors.New("fixture missing setfacl")
	resolved, executed := 0, 0
	p := process{disk: aclTestDisk(t), commands: processCommands{
		resolve: func(name string) (string, error) {
			resolved++
			if name != "setfacl" {
				t.Fatalf("tool = %q; want setfacl", name)
			}
			return "", wantErr
		},
		run: func(context.Context, string, []string, []*os.File) ([]byte, error) {
			executed++
			return nil, nil
		},
	}}
	if err := p.acl("-m", "u:60000:rw"); err != wantErr {
		t.Fatalf("error = %v; want unchanged tool-resolution error", err)
	}
	if resolved != 1 || executed != 0 {
		t.Fatalf("resolve/run calls = %d/%d; want 1/0", resolved, executed)
	}
}

func TestProcessACLCommandError(t *testing.T) {
	wantErr := errors.New("fixture command failure")
	executed := 0
	p := process{disk: aclTestDisk(t), commands: processCommands{
		resolve: func(string) (string, error) { return "/fixture/setfacl", nil },
		run: func(context.Context, string, []string, []*os.File) ([]byte, error) {
			executed++
			return []byte("fixture diagnostics"), wantErr
		},
	}}
	err := p.acl("-x", "u:60000")
	if !errors.Is(err, wantErr) || !strings.HasPrefix(err.Error(), "VM disk ACL: ") || !strings.Contains(err.Error(), "fixture diagnostics") {
		t.Fatalf("error = %v; want wrapped command error and diagnostics", err)
	}
	if executed != 1 {
		t.Fatalf("command ran %d times; want once", executed)
	}
}

func TestProcessACLInheritedDescriptor(t *testing.T) {
	for _, tc := range []struct {
		name, scenario string
		args           []string
		closed         bool
	}{
		{name: "grant", scenario: "grant", args: []string{"-m", "u:60000:rw"}},
		{name: "remove", scenario: "remove", args: []string{"-x", "u:60000"}},
		{name: "nonzero exit", scenario: "failure", args: []string{"-m", "u:60000:rw"}},
		{name: "closed disk", scenario: "grant", args: []string{"-m", "u:60000:rw"}, closed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disk := aclTestDisk(t)
			if tc.closed {
				if err := disk.Close(); err != nil {
					t.Fatal(err)
				}
			}
			p := process{disk: disk, commands: aclHelperCommands(t, tc.scenario)}
			err := p.acl(tc.args...)
			switch {
			case tc.closed:
				if err == nil {
					t.Fatal("closed disk returned success")
				}
			case tc.scenario == "failure":
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 7 || !strings.HasPrefix(err.Error(), "VM disk ACL: ") || !strings.Contains(err.Error(), "fixture stdout") || !strings.Contains(err.Error(), "fixture stderr") {
					t.Fatalf("error = %v; want exit 7 and combined diagnostics", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				if _, err := disk.Stat(); err != nil {
					t.Fatalf("ACL command closed the parent's disk: %v", err)
				}
			}
		})
	}
}

func TestProcessCommandsDefaults(t *testing.T) {
	commands := (processCommands{}).withDefaults()
	if _, err := commands.resolve("fbx-nonexistent-fixture-tool"); err == nil {
		t.Fatal("native resolver accepted a missing system tool")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := commands.run(ctx, "/fixture/unused", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v; want canceled native command", err)
	}
	executable := filepath.Join(t.TempDir(), "missing")
	if _, err := commands.run(t.Context(), executable, nil, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("error = %v; want missing executable", err)
	}
}

// aclTestDisk creates a real writable fixture that the child must access through
// descriptor 3, without creating a VM disk or modifying any host ACL.
func aclTestDisk(t *testing.T) *os.File {
	t.Helper()
	disk, err := os.CreateTemp(t.TempDir(), "disk-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = disk.Close() })
	if _, err := disk.WriteString("fixture disk"); err != nil {
		t.Fatal(err)
	}
	return disk
}

// aclHelperCommands redirects only the executable and helper-test arguments.
// The native runner still inherits real descriptors and collects process errors;
// a test-only deadline prevents a broken child fixture from hanging the suite.
func aclHelperCommands(t *testing.T, scenario string) processCommands {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return processCommands{
		resolve: func(name string) (string, error) {
			if name != "setfacl" {
				t.Fatalf("tool = %q; want setfacl", name)
			}
			return executable, nil
		},
		run: func(_ context.Context, path string, args []string, files []*os.File) ([]byte, error) {
			prefix := []string{"-test.run=^TestACLCommandHelper$", "--", "acl-command-fixture", scenario}
			return runProcessCommand(ctx, path, append(prefix, args...), files)
		},
	}
}

// TestACLCommandHelper reexecutes inside a child process to verify the real
// /proc/self/fd/3 target and command arguments, without invoking setfacl.
func TestACLCommandHelper(t *testing.T) {
	marker := slices.Index(os.Args, "acl-command-fixture")
	if marker < 0 {
		return
	}
	args := os.Args[marker+1:]
	if len(args) != 4 {
		fmt.Fprintln(os.Stderr, "unexpected fixture argument count")
		os.Exit(2)
	}
	want := []string{"-m", "u:60000:rw", "/proc/self/fd/3"}
	if args[0] == "remove" {
		want = []string{"-x", "u:60000", "/proc/self/fd/3"}
	}
	if !slices.Equal(args[1:], want) {
		fmt.Fprintln(os.Stderr, "incorrect ACL command arguments")
		os.Exit(2)
	}
	data, err := os.ReadFile(args[3])
	if err != nil || string(data) != "fixture disk" {
		fmt.Fprintln(os.Stderr, "missing inherited fixture disk")
		os.Exit(3)
	}
	fmt.Fprintln(os.Stdout, "fixture stdout")
	fmt.Fprintln(os.Stderr, "fixture stderr")
	if args[0] == "failure" {
		os.Exit(7)
	}
	os.Exit(0)
}

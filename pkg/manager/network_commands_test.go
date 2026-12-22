package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNetworkCommandExecution(t *testing.T) {
	lookupErr := errors.New("fixture missing tool")
	commands := networkCommands{
		resolve: func(name string) (string, error) {
			if name != "ip" {
				t.Fatalf("tool name = %s", name)
			}
			return "", lookupErr
		},
		run: func(context.Context, string, []string, io.Reader) ([]byte, error) {
			t.Fatal("ran unresolved command")
			return nil, nil
		},
	}
	if output, err := commands.tool(t.Context(), "ip", "route"); !errors.Is(err, lookupErr) || output != nil {
		t.Fatalf("lookup failure = %q, %v", output, err)
	}
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%t", fail), func(t *testing.T) {
			executionErr := errors.New("fixture execution failure")
			ctx := t.Context()
			commands := networkCommands{
				resolve: func(name string) (string, error) {
					if name != "ip" {
						t.Fatal("incorrect lookup")
					}
					return "/fixture/ip", nil
				},
				run: func(got context.Context, path string, args []string, input io.Reader) ([]byte, error) {
					if got != ctx || path != "/fixture/ip" || !slices.Equal(args, []string{"link", "show", "argument with spaces"}) || input != nil {
						t.Fatal("command forwarding changed")
					}
					if fail {
						return []byte("fixture stdout and stderr"), executionErr
					}
					return []byte("fixture output"), nil
				},
			}
			output, err := commands.tool(ctx, "ip", "link", "show", "argument with spaces")
			if fail {
				if output != nil || !errors.Is(err, executionErr) || !strings.Contains(err.Error(), "ip link show argument with spaces") || !strings.Contains(err.Error(), "fixture stdout and stderr") {
					t.Fatalf("diagnostics lost: %q, %v", output, err)
				}
			} else if err != nil || string(output) != "fixture output" {
				t.Fatalf("successful command = %q, %v", output, err)
			}
		})
	}
}

func TestRunNetworkCommand(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{0, 1, 7, 255} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			args := []string{"-test.run=^TestNetworkCommandHelper$", "--", "network-command-fixture", strconv.Itoa(code), "argument with spaces"}
			output, err := runNetworkCommand(ctx, executable, args, strings.NewReader("fixture stdin"))
			if !strings.Contains(string(output), "stdout: fixture stdin; argument with spaces") || !strings.Contains(string(output), "fixture stderr") {
				t.Fatalf("combined output missing: %q, %v", output, err)
			}
			if code == 0 {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != code {
					t.Fatalf("exit = %v; want %d", err, code)
				}
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := runNetworkCommand(ctx, executable, []string{"-test.run=^TestNetworkCommandHelper$"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled command = %v", err)
	}
	if _, err := runNetworkCommand(t.Context(), filepath.Join(t.TempDir(), "missing"), nil, nil); err == nil {
		t.Fatal("missing executable succeeded")
	}
	// Copying stdin synchronizes with native command startup. Closing both pipe
	// ends after cancellation also releases os/exec's input-copy goroutine.
	t.Run("cancel running command", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		reader, writer := io.Pipe()
		result := make(chan error, 1)
		finished := false
		t.Cleanup(func() {
			cancel()
			_ = reader.Close()
			_ = writer.Close()
			if !finished {
				select {
				case <-result:
				case <-time.After(5 * time.Second):
					t.Error("owned command did not finish during cleanup")
				}
			}
		})
		go func() {
			_, err := runNetworkCommand(ctx, executable, []string{"-test.run=^TestNetworkCommandHelper$", "--", "network-command-fixture", "0", "argument with spaces"}, reader)
			_ = reader.CloseWithError(err)
			result <- err
		}()
		if _, err := writer.Write([]byte("fixture input")); err != nil {
			t.Fatal(err)
		}
		cancel()
		_ = writer.Close()
		select {
		case err := <-result:
			finished = true
			if err == nil {
				t.Fatal("canceled command succeeded")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("command did not finish after cancellation")
		}
	})
}

// TestNetworkCommandHelper is reexecuted only with an explicit fixture marker.
// It supplies real exit status, stdin and separate stdout/stderr without a shell.
func TestNetworkCommandHelper(t *testing.T) {
	if len(os.Args) < 4 || os.Args[len(os.Args)-3] != "network-command-fixture" {
		return
	}
	code, err := strconv.Atoi(os.Args[len(os.Args)-2])
	if err != nil {
		os.Exit(254)
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(253)
	}
	fmt.Fprintf(os.Stdout, "stdout: %s; %s\n", data, os.Args[len(os.Args)-1])
	fmt.Fprintln(os.Stderr, "fixture stderr")
	os.Exit(code)
}

func TestNetworkOperationDefaults(t *testing.T) {
	operations := networkOperations{}
	resolved := operations.withDefaults()
	if resolved.sysfsRoot != "/sys/class/net" || resolved.forwardingPath != "/proc/sys/net/ipv4/ip_forward" || operations.sysfsRoot != "" || operations.commands.resolve != nil {
		t.Fatal("defaults changed paths or mutated input")
	}
	if _, err := resolved.commands.resolve("fbx-nonexistent-fixture-tool"); err == nil {
		t.Fatal("native lookup accepted a missing tool")
	}
	// Pre-cancellation prevents executing the test binary, while exercising the
	// native command default without depending on an installed system utility.
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := resolved.commands.run(ctx, executable, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("native runner = %v", err)
	}
	if _, err := tool(t.Context(), "fbx-nonexistent-fixture-tool"); err == nil {
		t.Fatal("native tool wrapper accepted a missing executable")
	}
	custom := newNetworkFixture(t).operations
	copy := custom.withDefaults()
	if copy.sysfsRoot != custom.sysfsRoot || copy.forwardingPath != custom.forwardingPath || reflect.ValueOf(copy.commands.run).Pointer() != reflect.ValueOf(custom.commands.run).Pointer() {
		t.Fatal("defaults replaced configured operations")
	}
	// Keep registration default selection separate from invoking host effects.
	save := func() error { return errors.New("fixture persistence") }
	registration := networkRegistration{}.withDefaults(save)
	if reflect.ValueOf(registration.routesOverlap).Pointer() != reflect.ValueOf(routesOverlap).Pointer() || reflect.ValueOf(registration.newID).Pointer() != reflect.ValueOf(token).Pointer() || reflect.ValueOf(registration.save).Pointer() != reflect.ValueOf(save).Pointer() {
		t.Fatal("registration defaults changed")
	}
	injected := networkRegistration{routesOverlap: func(context.Context, netip.Prefix, string) error { return nil }, newID: func() (string, error) { return "fixture", nil }, save: save}
	defaults := injected.withDefaults(func() error { t.Fatal("replaced persistence"); return nil })
	if id, err := defaults.newID(); err != nil || id != "fixture" {
		t.Fatal("replaced identity generator")
	}
	if err := defaults.routesOverlap(t.Context(), netip.Prefix{}, ""); err != nil {
		t.Fatal(err)
	}
	if err := defaults.save(); err == nil || err.Error() != "fixture persistence" {
		t.Fatal("replaced persistence")
	}
}

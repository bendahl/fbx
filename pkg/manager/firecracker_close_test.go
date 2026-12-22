package manager

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestProcessCloseCleansOwnedResources(t *testing.T) {
	f := newCloseFixture(t, true)
	unrelated := filepath.Join(f.root, "other-vm")
	shared := filepath.Join(f.root, "shared-network")
	for _, path := range []string{unrelated, shared} {
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.p.close(); err != nil {
		t.Fatal(err)
	}
	want := []string{"check tap", "delete tap", "unmount", "remove acl", "remove jail"}
	if got := f.takeEvents(); !slices.Equal(got, want) {
		t.Fatalf("cleanup = %v; want %v", got, want)
	}
	if _, err := os.Stat(f.p.stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("jail still exists: %v", err)
	}
	if _, err := f.p.disk.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("disk status = %v; want closed descriptor", err)
	}
	data, err := os.ReadFile(f.p.disk.Name())
	if err != nil || string(data) != "fixture disk" {
		t.Fatalf("persistent disk content = %q, %v; want retained fixture disk", data, err)
	}
	for _, path := range []string{unrelated, shared} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
			t.Fatalf("unrelated resource changed: %q, %v", data, err)
		}
	}
	if !errors.Is(f.tapContext.Err(), context.Canceled) {
		t.Fatalf("TAP context = %v; want canceled after command completion", f.tapContext.Err())
	}
}

func TestProcessClosePartialResources(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		disk, owned, exists, exited, absent bool
		want                                []string
	}{
		{name: "no acquired resources", absent: true, want: []string{"unmount", "remove jail"}},
		{name: "disk only", disk: true, want: []string{"unmount", "remove acl", "remove jail"}},
		{name: "TAP without disk", owned: true, exists: true, want: []string{"check tap", "delete tap", "unmount", "remove jail"}},
		{name: "unowned TAP", disk: true, exists: true, want: []string{"unmount", "remove acl", "remove jail"}},
		{name: "missing owned TAP", disk: true, owned: true, want: []string{"check tap", "unmount", "remove acl", "remove jail"}},
		{name: "already exited", disk: true, owned: true, exists: true, exited: true, want: []string{"check tap", "delete tap", "unmount", "remove acl", "remove jail"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCloseFixture(t, tc.disk)
			f.p.tapOwned = tc.owned
			check := f.p.cleanup.linkExists
			f.p.cleanup.linkExists = func(name string) bool { check(name); return tc.exists }
			if tc.exited {
				f.p.done = make(chan struct{})
				close(f.p.done)
			}
			if tc.absent {
				if err := os.RemoveAll(f.p.stage); err != nil {
					t.Fatal(err)
				}
				unmount := f.p.cleanup.unmount
				f.p.cleanup.unmount = func(path string, flags int) error { unmount(path, flags); return syscall.ENOENT }
			}
			if err := f.p.close(); err != nil {
				t.Fatal(err)
			}
			if got := f.takeEvents(); !slices.Equal(got, tc.want) {
				t.Fatalf("cleanup = %v; want %v", got, tc.want)
			}
			if _, err := os.Stat(f.p.stage); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("jail still exists: %v", err)
			}
		})
	}
}

func TestProcessCloseUnmountErrors(t *testing.T) {
	for _, tc := range []struct {
		name            string
		err             error
		continueCleanup bool
	}{
		{name: "success", continueCleanup: true},
		{name: "not mounted", err: syscall.EINVAL, continueCleanup: true},
		{name: "missing target", err: syscall.ENOENT, continueCleanup: true},
		{name: "wrapped not mounted", err: fmt.Errorf("fixture: %w", syscall.EINVAL), continueCleanup: true},
		{name: "wrapped missing target", err: fmt.Errorf("fixture: %w", syscall.ENOENT), continueCleanup: true},
		{name: "busy mount", err: syscall.EBUSY},
		{name: "permission denied", err: syscall.EPERM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCloseFixture(t, true)
			unmount := f.p.cleanup.unmount
			f.p.cleanup.unmount = func(path string, flags int) error { unmount(path, flags); return tc.err }
			err := f.p.close()
			want := []string{"check tap", "delete tap", "unmount"}
			if tc.continueCleanup {
				if err != nil {
					t.Fatal(err)
				}
				want = append(want, "remove acl", "remove jail")
				if _, err := os.Stat(f.p.stage); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("jail still exists: %v", err)
				}
			} else {
				if !errors.Is(err, tc.err) {
					t.Fatalf("error = %v; want %v", err, tc.err)
				}
				if _, err := f.p.disk.Stat(); err != nil {
					t.Fatalf("disk closed after unexpected unmount error: %v", err)
				}
				if _, err := os.Stat(f.p.stage); err != nil {
					t.Fatalf("jail removed after unexpected unmount error: %v", err)
				}
			}
			if got := f.takeEvents(); !slices.Equal(got, want) {
				t.Fatalf("cleanup = %v; want %v", got, want)
			}
		})
	}
}

func TestProcessCloseCollectsCleanupErrors(t *testing.T) {
	f := newCloseFixture(t, true)
	tapErr := errors.New("fixture TAP failure")
	aclErr := errors.New("fixture ACL failure")
	jailErr := errors.New("fixture jail removal failure")
	deleteTAP := f.p.cleanup.tool
	f.p.cleanup.tool = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		deleteTAP(ctx, name, args...)
		return nil, tapErr
	}
	removeACL := f.p.commands.run
	f.p.commands.run = func(ctx context.Context, path string, args []string, files []*os.File) ([]byte, error) {
		removeACL(ctx, path, args, files)
		return nil, aclErr
	}
	if err := f.p.disk.Close(); err != nil {
		t.Fatal(err)
	}
	f.p.cleanup.removeAll = func(path string) error {
		f.events <- "remove jail"
		return jailErr
	}
	err := f.p.close()
	for _, want := range []error{tapErr, aclErr, os.ErrClosed, jailErr} {
		if !errors.Is(err, want) {
			t.Errorf("combined error %v lost %v", err, want)
		}
	}
	want := []string{"check tap", "delete tap", "unmount", "remove acl", "remove jail"}
	if got := f.takeEvents(); !slices.Equal(got, want) {
		t.Fatalf("cleanup = %v; want all cleanup steps %v", got, want)
	}
}

func TestProcessCloseCombinesTAPAndUnmountErrors(t *testing.T) {
	f := newCloseFixture(t, true)
	tapErr := errors.New("fixture TAP failure")
	deleteTAP := f.p.cleanup.tool
	f.p.cleanup.tool = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		deleteTAP(ctx, name, args...)
		return nil, tapErr
	}
	unmount := f.p.cleanup.unmount
	f.p.cleanup.unmount = func(path string, flags int) error { unmount(path, flags); return syscall.EBUSY }
	err := f.p.close()
	if !errors.Is(err, tapErr) || !errors.Is(err, syscall.EBUSY) {
		t.Fatalf("error = %v; want both TAP and unmount failures", err)
	}
	want := []string{"check tap", "delete tap", "unmount"}
	if got := f.takeEvents(); !slices.Equal(got, want) {
		t.Fatalf("cleanup = %v; want early return after %v", got, want)
	}
}

func TestProcessCloseTAPDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCloseFixture(t, false)
		deleteTAP := f.p.cleanup.tool
		f.p.cleanup.tool = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			deleteTAP(ctx, name, args...)
			deadline, ok := ctx.Deadline()
			if !ok || !deadline.Equal(time.Now().Add(5*time.Second)) {
				t.Fatalf("TAP deadline = %v; want exactly five seconds", deadline)
			}
			// These sleeps advance synctest's clock, not wall-clock time.
			time.Sleep(5*time.Second - time.Nanosecond)
			synctest.Wait()
			if ctx.Err() != nil {
				t.Fatalf("context expired before the boundary: %v", ctx.Err())
			}
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatalf("context at deadline = %v; want deadline exceeded", ctx.Err())
			}
			return nil, ctx.Err()
		}
		if err := f.p.close(); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v; want TAP command timeout", err)
		}
		want := []string{"check tap", "delete tap", "unmount", "remove jail"}
		if got := f.takeEvents(); !slices.Equal(got, want) {
			t.Fatalf("cleanup = %v; want cleanup after timeout %v", got, want)
		}
	})
}

func TestProcessCleanupDefaults(t *testing.T) {
	cleanup := (processCleanup{}).withDefaults()
	if cleanup.linkExists("fbx-impossible-fixture-interface") {
		t.Fatal("native lookup found an impossible interface name")
	}
	if _, err := cleanup.tool(t.Context(), "fbx-nonexistent-fixture-tool"); err == nil {
		t.Fatal("native command lookup accepted a missing tool")
	}
	path := filepath.Join(t.TempDir(), "jail")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cleanup.removeAll(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("native cleanup did not remove the fixture: %v", err)
	}
}

func TestProcessCloseKillsAndWaitsForExit(t *testing.T) {
	f := newCloseFixture(t, true)
	f.p.tapOwned = false
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	guard, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(guard, executable, "-test.run=^TestCloseProcessHelper$", "--", "close-process-fixture")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	f.p.cmd = cmd
	f.p.done = make(chan struct{})
	publish := make(chan struct{})
	exited := make(chan error, 1)
	ready := make(chan error, 1)
	finished := make(chan struct{})
	started := false
	go func() {
		line, err := bufio.NewReader(output).ReadString('\n')
		if err == nil && line != "ready\n" {
			err = fmt.Errorf("unexpected child readiness: %q", line)
		}
		ready <- err
	}()
	go func() {
		exited <- cmd.Wait()
		<-publish
		close(f.p.done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-publish:
		default:
			close(publish)
		}
		select {
		case <-f.p.done:
		case <-time.After(5 * time.Second):
			t.Error("fixture process did not finish")
		}
		if started {
			select {
			case <-finished:
			case <-time.After(5 * time.Second):
				t.Error("cleanup goroutine did not finish")
			}
		}
	})
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-guard.Done():
		t.Fatal("fixture child did not become ready")
	}
	result := make(chan error, 1)
	started = true
	go func() {
		defer close(finished)
		result <- f.p.close()
	}()
	select {
	case err := <-exited:
		var exit *exec.ExitError
		if guard.Err() != nil || !errors.As(err, &exit) {
			t.Fatalf("child exit = %v, guard = %v; want cleanup to kill it", err, guard.Err())
		}
		status, ok := exit.Sys().(syscall.WaitStatus)
		if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Fatalf("child status = %v; want SIGKILL", exit.Sys())
		}
	case <-guard.Done():
		t.Fatal("cleanup did not kill the fixture child")
	}
	select {
	case event := <-f.events:
		t.Fatalf("cleanup %q ran before process completion was published", event)
	case err := <-result:
		t.Fatalf("cleanup returned before process completion was published: %v", err)
	default:
	}
	close(publish)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-guard.Done():
		t.Fatal("cleanup did not finish after process completion")
	}
	want := []string{"unmount", "remove acl", "remove jail"}
	if got := f.takeEvents(); !slices.Equal(got, want) {
		t.Fatalf("cleanup = %v; want %v after process completion", got, want)
	}
}

// closeFixture records resource operations through a buffered channel, keeping
// process-wait assertions race-free while files and descriptor closure stay real.
type closeFixture struct {
	p          *process
	root       string
	events     chan string
	tapContext context.Context
}

// newCloseFixture prepares only temporary resources. Privileged effects are
// replaced; ordinary jail deletion and closing the user disk use native files.
func newCloseFixture(t *testing.T, disk bool) *closeFixture {
	t.Helper()
	f := &closeFixture{root: t.TempDir(), events: make(chan string, 16)}
	f.p = &process{stage: filepath.Join(f.root, "vm"), tap: "tap-fixture", tapOwned: true, identity: "60000"}
	target := filepath.Join(f.p.stage, "firecracker", "vm", "root", "rootfs.ext4")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("mount placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	if disk {
		f.p.disk = aclTestDisk(t)
	}
	f.p.commands = processCommands{
		resolve: func(name string) (string, error) {
			if name != "setfacl" {
				t.Errorf("unexpected cleanup tool %q", name)
			}
			return "/fixture/setfacl", nil
		},
		run: func(ctx context.Context, path string, args []string, files []*os.File) ([]byte, error) {
			f.events <- "remove acl"
			if path != "/fixture/setfacl" || !slices.Equal(args, []string{"-x", "u:60000", "/proc/self/fd/3"}) || len(files) != 1 || files[0] != f.p.disk {
				t.Error("incorrect cleanup ACL command or inherited disk")
			}
			return nil, nil
		},
	}
	f.p.cleanup = processCleanup{
		linkExists: func(name string) bool {
			f.events <- "check tap"
			if name != f.p.tap {
				t.Errorf("unexpected TAP lookup %q", name)
			}
			return true
		},
		tool: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			f.events <- "delete tap"
			f.tapContext = ctx
			if name != "ip" || !slices.Equal(args, []string{"link", "del", f.p.tap}) {
				t.Error("cleanup must delete only its own TAP")
			}
			return nil, nil
		},
		unmount: func(path string, flags int) error {
			f.events <- "unmount"
			if path != target || flags != syscall.MNT_DETACH {
				t.Errorf("unmount target/flags = %q/%d; want VM disk with MNT_DETACH", path, flags)
			}
			return nil
		},
		removeAll: func(path string) error {
			f.events <- "remove jail"
			if path != f.p.stage {
				return errors.New("unexpected jail removal target")
			}
			if f.p.disk != nil {
				if _, err := f.p.disk.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Errorf("jail removed before disk descriptor closure: %v", err)
				}
			}
			return os.RemoveAll(path)
		},
	}
	return f
}

// takeEvents drains recorded effects after cleanup has completed. Before process
// completion, tests use a nonblocking channel receive to detect premature work.
func (f *closeFixture) takeEvents() []string {
	var events []string
	for {
		select {
		case event := <-f.events:
			events = append(events, event)
		default:
			return events
		}
	}
}

// TestCloseProcessHelper stays alive on its parent's stdin pipe until cleanup
// kills this owned child. Readiness is explicit; no guest or polling sleep is used.
func TestCloseProcessHelper(t *testing.T) {
	if !slices.Contains(os.Args, "close-process-fixture") {
		return
	}
	fmt.Fprintln(os.Stdout, "ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

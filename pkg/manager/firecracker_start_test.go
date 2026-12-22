package manager

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"fbx/pkg/config"
)

// startFixture keeps file preparation and asset checks real. Only account
// queries, privileged host effects, launching and API calls are substituted.
// Completion channels live in the caller's synctest bubble; finish drains the
// startup watcher before that bubble ends, including after assertion failures.
type startFixture struct {
	t                         *testing.T
	s                         *server
	v                         Instance
	key, root, home, assets   string
	stage, jailed, releaseDir string
	p                         *process
	consoleLog                *os.File
	events, paths             []string
	ctx                       context.Context
	failAt                    string
	failure, cleanupErr       error
	ready, exited             bool
	cleanupCalls              int
	cleanedOwned              bool
}

func newStartFixture(t *testing.T) *startFixture {
	t.Helper()
	f := &startFixture{t: t, root: t.TempDir(), ready: true, failure: errors.New("fixture startup failure")}
	f.v = Instance{Name: "vm", ID: "fixture", UID: os.Getuid(), MAC: "02:00:00:00:00:01", Spec: config.VM{Network: "test", CPU: 2, Mem: 512}}
	f.key = ownKey(f.v.UID, f.v.Name)
	f.home = filepath.Join(f.root, "home")
	f.assets = filepath.Join(f.home, ".local/share/fcimages/vms", f.v.ID)
	f.stage = filepath.Join(f.root, "jails", f.v.ID)
	f.jailed = filepath.Join(f.stage, "firecracker", f.v.ID, "root")
	f.releaseDir = filepath.Join(f.root, "release")
	for _, dir := range []string{f.assets, f.releaseDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"kernel", "seed.iso", "initrd", "rootfs.ext4"} {
		if err := os.WriteFile(filepath.Join(f.assets, name), []byte("fixture "+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	current := filepath.Join(f.root, "current")
	if err := os.Symlink(f.releaseDir, current); err != nil {
		t.Fatal(err)
	}
	n := Subnet{Name: "test", UID: f.v.UID, Bridge: "fixture-br", CIDR: "192.0.2.0/24"}
	f.s = &server{
		state:   state{VMs: map[string]Instance{f.key: f.v}, Networks: map[string]Subnet{ownKey(f.v.UID, "test"): n}},
		running: map[string]*process{},
		identities: identityLookups{
			user: func(id string) (*user.User, error) {
				f.events = append(f.events, "identity-user")
				if id != "60000" {
					t.Errorf("identity lookup = %s; want 60000", id)
				}
				return nil, user.UnknownUserIdError(60000)
			},
			group: func(id string) (*user.Group, error) {
				f.events = append(f.events, "identity-group")
				if id != "60000" {
					t.Errorf("group lookup = %s; want 60000", id)
				}
				return nil, user.UnknownGroupIdError(id)
			},
		},
	}
	f.s.stopping = stopOperations{
		sysfsRoot: filepath.Join(f.root, "sysfs"), jailBase: filepath.Join(f.root, "jails"),
		close: f.close,
		removeAll: func(path string) error {
			if path != f.stage {
				t.Errorf("stale cleanup path = %s", path)
			}
			if err := f.step("stale-cleanup"); err != nil {
				return err
			}
			return os.RemoveAll(path)
		},
	}
	f.s.starting = startOperations{
		jailBase: filepath.Join(f.root, "jails"), releaseCurrent: current,
		ensureBridge: func(ctx context.Context, got Subnet) error {
			f.ctx = ctx
			if got != n {
				t.Errorf("bridge subnet = %+v; want %+v", got, n)
			}
			if err := f.step("bridge"); err != nil {
				return err
			}
			return ctx.Err()
		},
		lookupUser: func(uid string) (*user.User, error) {
			if uid != strconv.Itoa(f.v.UID) {
				t.Errorf("account lookup = %s", uid)
			}
			if err := f.step("user"); err != nil {
				return nil, err
			}
			return &user.User{HomeDir: f.home}, nil
		},
		commands: processCommands{
			resolve: func(name string) (string, error) {
				if name != "setfacl" {
					t.Errorf("ACL tool = %s", name)
				}
				return "/fixture/setfacl", nil
			},
			run: func(_ context.Context, path string, args []string, files []*os.File) ([]byte, error) {
				if path != "/fixture/setfacl" || !slices.Equal(args, []string{"-m", "u:60000:rw", "/proc/self/fd/3"}) || len(files) != 1 || files[0].Name() != filepath.Join(f.assets, "rootfs.ext4") {
					t.Errorf("unexpected startup ACL command: %s %v, files %v", path, args, files)
				}
				return nil, f.step("acl")
			},
		},
		mount: func(src, target, fs string, flags uintptr, data string) error {
			fd, err := strconv.Atoi(strings.TrimPrefix(src, "/proc/self/fd/"))
			var st syscall.Stat_t
			if err != nil || syscall.Fstat(fd, &st) != nil || st.Size != int64(len("fixture rootfs.ext4")) || target != filepath.Join(f.jailed, "rootfs.ext4") || fs != "" || flags != syscall.MS_BIND || data != "" {
				t.Errorf("incorrect bind mount: %s %s %s %d %s", src, target, fs, flags, data)
			}
			return f.step("mount")
		},
		linkExists: func(name string) bool {
			if name != "tapfixture" {
				t.Errorf("TAP lookup = %s", name)
			}
			f.events = append(f.events, "tap-lookup")
			return f.failAt == "tap-collision"
		},
		tool: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if ctx != f.ctx || name != "ip" {
				t.Errorf("incorrect network command context/tool")
			}
			var event string
			switch {
			case slices.Equal(args, []string{"tuntap", "add", "dev", "tapfixture", "mode", "tap", "user", "60000", "group", "60000", "vnet_hdr"}):
				event = "tap-create"
			case slices.Equal(args, []string{"link", "set", "dev", "tapfixture", "alias", "fbx:fixture"}):
				event = "tap-alias"
			case slices.Equal(args, []string{"link", "set", "tapfixture", "master", "fixture-br", "up"}):
				event = "tap-attach"
			default:
				t.Fatalf("unexpected network command: %s %v", name, args)
			}
			return nil, f.step(event)
		},
		launch: func(p *process, cmd *exec.Cmd, log *os.File) error {
			f.p = p
			f.consoleLog = log
			if cmd.Path != filepath.Join(f.releaseDir, "jailer") || log.Name() != filepath.Join(f.stage, "console.log") {
				t.Error("startup did not use resolved release and private console")
			}
			if err := f.step("launch"); err != nil {
				return err
			}
			p.cmd, p.done = cmd, make(chan struct{})
			if f.exited {
				if _, err := log.WriteString("fixture early exit"); err != nil {
					t.Fatal(err)
				}
				close(p.done)
			} else if f.ready {
				// Stat-based readiness is independent of the separately tested
				// real Unix-socket API transport, so no VM/socket server is needed.
				if err := os.WriteFile(p.socket, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		},
		api: func(ctx context.Context, socket, method, path string, _ any) error {
			if _, err := f.consoleLog.Stat(); err != nil {
				t.Errorf("console closed before configuration completed: %v", err)
			}
			if ctx != f.ctx || socket != filepath.Join(f.jailed, "api.sock") || method != http.MethodPut {
				t.Error("incorrect startup API context, socket or method")
			}
			if f.s.running[f.key] != nil {
				t.Error("process published before startup was accepted")
			}
			f.paths = append(f.paths, path)
			if err := f.step(path); err != nil {
				return err
			}
			return ctx.Err()
		},
		close: f.close,
	}
	return f
}

func (f *startFixture) step(name string) error {
	f.events = append(f.events, name)
	if f.failAt == name {
		return f.failure
	}
	return nil
}

// close substitutes privileged rollback only. Real descriptors and jail files
// are released, while the observed ownership flag verifies startup's handoff.
func (f *startFixture) close(p *process) error {
	f.events = append(f.events, "cleanup")
	f.cleanupCalls++
	f.cleanedOwned = p.tapOwned
	f.p = p
	if p.done != nil {
		select {
		case <-p.done:
		default:
			close(p.done)
		}
	}
	var err error
	if p.disk != nil {
		err = p.disk.Close()
	}
	return errors.Join(f.cleanupErr, err, os.RemoveAll(p.stage))
}

func (f *startFixture) finish() {
	if f.p != nil && f.p.done != nil {
		select {
		case <-f.p.done:
		default:
			close(f.p.done)
		}
	}
	synctest.Wait()
}

func TestStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newStartFixture(t)
		defer f.finish()
		other := &process{identity: "64999", done: make(chan struct{})}
		f.s.running["other"] = other
		before := state{VMs: map[string]Instance{f.key: f.v}, Networks: map[string]Subnet{ownKey(f.v.UID, "test"): f.s.Networks[ownKey(f.v.UID, "test")]}}
		if err := f.s.start(t.Context(), f.key, f.v); err != nil {
			t.Fatal(err)
		}
		want := append([]string{"stale-cleanup", "bridge", "user", "identity-user", "identity-group", "acl", "mount", "tap-lookup", "tap-create", "tap-alias", "tap-attach", "launch"}, expectedFirecrackerPaths()...)
		if !slices.Equal(f.events, want) {
			t.Fatalf("startup events = %v; want %v", f.events, want)
		}
		if f.s.running[f.key] != f.p || !f.p.tapOwned || f.p.identity != "60000" || f.cleanupCalls != 0 {
			t.Fatal("accepted startup did not register the owned process")
		}
		if !reflect.DeepEqual(f.s.state, before) || f.s.running["other"] != other {
			t.Fatal("startup changed definitions, networks or another process")
		}
		for _, name := range []string{"kernel", "seed.iso", "initrd"} {
			path := filepath.Join(f.jailed, name)
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "fixture "+name {
				t.Fatalf("copied %s = %q, %v", name, data, err)
			}
			st, err := os.Stat(path)
			if err != nil || st.Mode().Perm() != 0444 {
				t.Fatalf("copied %s mode = %v, %v", name, st, err)
			}
		}
		if _, err := f.p.disk.WriteAt([]byte("F"), 0); err != nil {
			t.Fatalf("source disk is not writable: %v", err)
		}
		if f.ctx.Err() != context.Canceled {
			t.Fatal("startup context was not canceled after return")
		}
		if _, err := f.consoleLog.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("startup retained console descriptor after return: %v", err)
		}
		close(f.p.done)
		synctest.Wait()
		if f.s.running[f.key] != nil || f.cleanupCalls != 1 || !f.cleanedOwned {
			t.Fatal("process exit did not clean its owned resources")
		}
		if f.s.running["other"] != other {
			t.Fatal("process exit affected another VM")
		}
		if data, err := os.ReadFile(filepath.Join(f.assets, "rootfs.ext4")); err != nil || string(data) != "Fixture rootfs.ext4" {
			t.Fatalf("persistent disk = %q, %v", data, err)
		}
	})
}

func TestStartAlreadyRunning(t *testing.T) {
	// An otherwise zero-value server would fail immediately if startup continued.
	p := &process{done: make(chan struct{})}
	s := &server{running: map[string]*process{"vm": p}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.start(ctx, "vm", Instance{}); err != nil || s.running["vm"] != p {
		t.Fatalf("already-running start = %v", err)
	}
}

func TestStartPreviousProcessCleanup(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newStartFixture(t)
				defer f.finish()
				old := &process{done: make(chan struct{})}
				close(old.done)
				f.s.running[f.key] = old
				calls := 0
				f.s.stopping.close = func(p *process) error {
					calls++
					if p != old || f.s.running[f.key] != nil {
						t.Error("old process was not removed before cleanup")
					}
					if fail {
						return f.failure
					}
					return nil
				}
				err := f.s.start(t.Context(), f.key, f.v)
				if calls != 1 {
					t.Fatalf("previous-process cleanup calls = %d", calls)
				}
				if fail {
					if !errors.Is(err, f.failure) || len(f.events) != 0 || f.s.running[f.key] != nil {
						t.Fatalf("previous cleanup failure continued startup: %v, %v", err, f.events)
					}
				} else if err != nil || f.s.running[f.key] != f.p || f.p == old {
					t.Fatalf("restart did not replace the exited process: %v", err)
				}
				// finish wakes the new watcher; use its regular fixture cleanup.
				f.s.stopping.close = f.close
			})
		})
	}
}

func TestStartOperationFailures(t *testing.T) {
	sequence := append([]string{"stale-cleanup", "bridge", "user", "identity-user", "identity-group", "acl", "mount", "tap-lookup", "tap-create", "tap-alias", "tap-attach", "launch"}, expectedFirecrackerPaths()...)
	for _, failAt := range append([]string{"stale-cleanup", "bridge", "user", "acl", "mount", "tap-create", "tap-alias", "tap-attach", "launch"}, expectedFirecrackerPaths()...) {
		t.Run(failAt, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newStartFixture(t)
				defer f.finish()
				f.failAt = failAt
				f.cleanupErr = errors.New("fixture rollback failure")
				err := f.s.start(t.Context(), f.key, f.v)
				if !errors.Is(err, f.failure) {
					t.Fatalf("startup error = %v; want original failure", err)
				}
				index := slices.Index(sequence, failAt)
				want := slices.Clone(sequence[:index+1])
				cleanup := index >= slices.Index(sequence, "acl")
				if cleanup {
					want = append(want, "cleanup")
				}
				if !slices.Equal(f.events, want) {
					t.Fatalf("events = %v; want %v", f.events, want)
				}
				if errors.Is(err, f.cleanupErr) != cleanup {
					t.Fatalf("rollback error preservation = %v", err)
				}
				if f.cleanedOwned != (index >= slices.Index(sequence, "tap-alias")) {
					t.Fatal("incorrect TAP ownership on rollback")
				}
				f.checkFailed(cleanup)
			})
		})
	}
}

// checkFailed checks rollback independently of the recording callbacks: no live
// registration, closed disk, removed jail and unchanged persistent source files.
func (f *startFixture) checkFailed(cleanup bool) {
	f.t.Helper()
	if f.consoleLog != nil {
		if _, err := f.consoleLog.Stat(); !errors.Is(err, os.ErrClosed) {
			f.t.Fatalf("failed startup retained console descriptor: %v", err)
		}
	}
	wantCalls := 0
	if cleanup {
		wantCalls = 1
	}
	if f.s.running[f.key] != nil || f.cleanupCalls != wantCalls {
		f.t.Fatal("failed startup remained registered or skipped rollback")
	}
	if cleanup {
		if _, err := os.Stat(f.stage); !errors.Is(err, os.ErrNotExist) {
			f.t.Fatalf("failed jail remains: %v", err)
		}
		if f.p.disk != nil {
			if _, err := f.p.disk.Stat(); !errors.Is(err, os.ErrClosed) {
				f.t.Fatalf("failed startup disk still open: %v", err)
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(f.assets, "rootfs.ext4")); err != nil || string(data) != "fixture rootfs.ext4" {
		f.t.Fatalf("source disk changed: %q, %v", data, err)
	}
	if _, ok := f.s.VMs[f.key]; !ok || len(f.s.Networks) != 1 {
		f.t.Fatal("failed startup removed persistent definitions")
	}
}

func TestStartFilesystemFailures(t *testing.T) {
	for _, tc := range []struct {
		name           string
		cleanup, owned bool
		want           string
	}{
		{"missing home", false, false, "no such file"},
		{"identities exhausted", false, false, "no available jail UID/GID"},
		{"jail parent is file", false, false, "not a directory"},
		{"existing jail", false, false, "file exists"},
		{"missing kernel", true, false, "no such file"},
		{"empty kernel", true, false, "invalid boot asset size"},
		{"missing disk", true, false, "no such file"},
		{"disk target is directory", true, false, "is a directory"},
		{"tap collision", true, false, "TAP name already exists"},
		{"console is directory", true, true, "is a directory"},
		{"missing release", true, true, "no such file"},
		{"early process exit", true, true, "fixture early exit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newStartFixture(t)
				defer f.finish()
				var setupErr error
				switch tc.name {
				case "missing home":
					f.home = filepath.Join(f.root, "missing-home")
				case "identities exhausted":
					f.s.identities = identityLookups{
						user:  func(string) (*user.User, error) { return &user.User{}, nil },
						group: func(string) (*user.Group, error) { return &user.Group{}, nil },
					}
				case "jail parent is file":
					f.s.starting.jailBase = filepath.Join(f.root, "jail-file")
					setupErr = os.WriteFile(f.s.starting.jailBase, nil, 0600)
				case "existing jail":
					lookup := f.s.starting.lookupUser
					f.s.starting.lookupUser = func(uid string) (*user.User, error) {
						if err := os.MkdirAll(f.stage, 0700); err != nil {
							return nil, err
						}
						if err := os.WriteFile(filepath.Join(f.stage, "keep"), []byte("existing"), 0600); err != nil {
							return nil, err
						}
						return lookup(uid)
					}
				case "missing kernel":
					setupErr = os.Remove(filepath.Join(f.assets, "kernel"))
				case "empty kernel":
					setupErr = os.Truncate(filepath.Join(f.assets, "kernel"), 0)
				case "missing disk":
					setupErr = os.Remove(filepath.Join(f.assets, "rootfs.ext4"))
				case "disk target is directory":
					run := f.s.starting.commands.run
					f.s.starting.commands.run = func(ctx context.Context, path string, args []string, files []*os.File) ([]byte, error) {
						if err := os.Mkdir(filepath.Join(f.jailed, "rootfs.ext4"), 0700); err != nil {
							return nil, err
						}
						return run(ctx, path, args, files)
					}
				case "tap collision":
					f.failAt = "tap-collision"
				case "console is directory":
					tool := f.s.starting.tool
					f.s.starting.tool = func(ctx context.Context, name string, args ...string) ([]byte, error) {
						out, err := tool(ctx, name, args...)
						if len(args) == 6 && args[3] == "master" {
							err = errors.Join(err, os.Mkdir(filepath.Join(f.stage, "console.log"), 0700))
						}
						return out, err
					}
				case "missing release":
					setupErr = os.Remove(f.s.starting.releaseCurrent)
				case "early process exit":
					f.exited = true
				}
				if setupErr != nil {
					t.Fatal(setupErr)
				}
				// Snapshot actual fixture files after arranging the failure; rollback
				// must preserve even empty boot files and a deliberately absent disk.
				source := map[string][]byte{}
				for _, name := range []string{"kernel", "seed.iso", "initrd", "rootfs.ext4"} {
					data, err := os.ReadFile(filepath.Join(f.assets, name))
					if err == nil {
						source[name] = data
					} else if !errors.Is(err, os.ErrNotExist) {
						t.Fatal(err)
					}
				}
				err := f.s.start(t.Context(), f.key, f.v)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("startup = %v; want %q", err, tc.want)
				}
				wantCalls := 0
				if tc.cleanup {
					wantCalls = 1
				}
				if f.s.running[f.key] != nil || f.cleanupCalls != wantCalls || f.cleanedOwned != tc.owned {
					t.Fatalf("failed startup: registered=%t, cleanup=%d, owned=%t", f.s.running[f.key] != nil, f.cleanupCalls, f.cleanedOwned)
				}
				if tc.cleanup {
					if _, err := os.Stat(f.stage); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("jail was not removed: %v", err)
					}
					if f.p.disk != nil {
						if _, err := f.p.disk.Stat(); !errors.Is(err, os.ErrClosed) {
							t.Fatalf("disk was not closed: %v", err)
						}
					}
				}
				for _, name := range []string{"kernel", "seed.iso", "initrd", "rootfs.ext4"} {
					got, err := os.ReadFile(filepath.Join(f.assets, name))
					want, exists := source[name]
					if exists && (err != nil || !slices.Equal(got, want)) || !exists && !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("source %s changed: %q, %v", name, got, err)
					}
				}
				if tc.name == "existing jail" {
					if got, err := os.ReadFile(filepath.Join(f.stage, "keep")); err != nil || string(got) != "existing" {
						t.Fatalf("pre-existing jail changed: %q, %v", got, err)
					}
				}
				if len(f.paths) != 0 {
					t.Fatal("API configuration started after preparation failure")
				}
			})
		})
	}
}

func TestStartContextBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		parentBudget, cancelAt, wantElapsed time.Duration
		preCanceled, simultaneousExit       bool
		want                                error
	}{
		{name: "startup budget", wantElapsed: 25 * time.Second, want: context.DeadlineExceeded},
		{name: "shorter parent", parentBudget: time.Second, wantElapsed: time.Second, want: context.DeadlineExceeded},
		{name: "pre-canceled", preCanceled: true, want: context.Canceled},
		{name: "canceled while waiting", cancelAt: 75 * time.Millisecond, wantElapsed: 75 * time.Millisecond, want: context.Canceled},
		{name: "exit and cancellation", cancelAt: 75 * time.Millisecond, wantElapsed: 75 * time.Millisecond, simultaneousExit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newStartFixture(t)
				defer f.finish()
				f.ready = false
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.parentBudget > 0 {
					var deadlineCancel context.CancelFunc
					ctx, deadlineCancel = context.WithTimeout(ctx, tc.parentBudget)
					defer deadlineCancel()
				}
				if tc.preCanceled {
					cancel()
				}
				bridge := f.s.starting.ensureBridge
				f.s.starting.ensureBridge = func(ctx context.Context, n Subnet) error {
					deadline, ok := ctx.Deadline()
					wantBudget := 25 * time.Second
					if tc.parentBudget > 0 {
						wantBudget = tc.parentBudget
					}
					if !ok || time.Until(deadline) != wantBudget {
						t.Errorf("startup deadline budget = %v; want %v", time.Until(deadline), wantBudget)
					}
					return bridge(ctx, n)
				}
				if tc.simultaneousExit {
					launch := f.s.starting.launch
					f.s.starting.launch = func(p *process, cmd *exec.Cmd, log *os.File) error {
						if err := launch(p, cmd, log); err != nil {
							return err
						}
						done := p.done
						go func() {
							time.Sleep(tc.cancelAt)
							close(done)
							cancel()
						}()
						return nil
					}
				} else if tc.cancelAt > 0 {
					go func() {
						time.Sleep(tc.cancelAt)
						cancel()
					}()
				}
				started := time.Now()
				err := f.s.start(ctx, f.key, f.v)
				if tc.simultaneousExit {
					if !errors.Is(err, context.Canceled) && (err == nil || !strings.Contains(err.Error(), "jailer exited")) {
						t.Fatalf("simultaneous events = %v", err)
					}
				} else if !errors.Is(err, tc.want) {
					t.Fatalf("startup = %v; want %v", err, tc.want)
				}
				if elapsed := time.Since(started); elapsed != tc.wantElapsed {
					t.Fatalf("startup elapsed = %v; want %v", elapsed, tc.wantElapsed)
				}
				f.checkFailed(!tc.preCanceled)
				if len(f.paths) != 0 {
					t.Fatal("configured API after startup cancellation")
				}
			})
		})
	}
}

func TestStartDeadlineDuringConfiguration(t *testing.T) {
	for _, path := range []string{"/machine-config", "/actions"} {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newStartFixture(t)
				defer f.finish()
				request := f.s.starting.api
				f.s.starting.api = func(ctx context.Context, socket, method, gotPath string, body any) error {
					if err := request(ctx, socket, method, gotPath, body); err != nil {
						return err
					}
					if gotPath == path {
						time.Sleep(25*time.Second - time.Nanosecond)
						if ctx.Err() != nil {
							t.Error("startup context expired before its deadline")
						}
						<-ctx.Done()
						return ctx.Err()
					}
					return nil
				}
				started := time.Now()
				err := f.s.start(t.Context(), f.key, f.v)
				if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) != 25*time.Second {
					t.Fatalf("configuration timeout = %v at %v", err, time.Since(started))
				}
				want := expectedFirecrackerPaths()[:slices.Index(expectedFirecrackerPaths(), path)+1]
				if !slices.Equal(f.paths, want) {
					t.Fatalf("requests after expiration = %v; want %v", f.paths, want)
				}
				f.checkFailed(true)
			})
		})
	}
}

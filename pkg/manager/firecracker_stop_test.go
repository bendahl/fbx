package manager

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestStopShutdownPhases(t *testing.T) {
	requestErr := errors.New("fixture API rejection")
	for _, tc := range []struct {
		name          string
		exitAfter     time.Duration
		apiErr        error
		timeout       bool
		wantCleanupAt time.Duration
	}{
		{name: "immediate exit"},
		{name: "exit before grace expires", exitAfter: 5*time.Second - time.Nanosecond, wantCleanupAt: 5*time.Second - time.Nanosecond},
		{name: "grace expires", exitAfter: -1, wantCleanupAt: 5 * time.Second},
		{name: "exit at grace boundary", exitAfter: 5 * time.Second, wantCleanupAt: 5 * time.Second},
		{name: "API rejection", exitAfter: -1, apiErr: requestErr, wantCleanupAt: 5 * time.Second},
		{name: "API rejection after exit", apiErr: requestErr},
		{name: "API timeout then grace", exitAfter: -1, timeout: true, wantCleanupAt: 7 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newStopFixture(t)
				p := &process{socket: "/fixture/fc.sock", done: make(chan struct{})}
				f.s.running[f.key] = p
				started := time.Now()
				requests, cleanups := 0, 0
				var requestContext context.Context
				f.s.stopping.api = func(ctx context.Context, socket, method, path string, body any) error {
					requests++
					requestContext = ctx
					f.events = append(f.events, "shutdown request")
					action, ok := body.(map[string]string)
					if socket != p.socket || method != http.MethodPut || path != "/actions" || !ok || len(action) != 1 || action["action_type"] != "SendCtrlAltDel" {
						t.Fatal("incorrect graceful shutdown request")
					}
					if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(started.Add(2*time.Second)) {
						t.Fatalf("API deadline = %v; want two seconds", deadline)
					}
					if tc.timeout {
						time.Sleep(2*time.Second - time.Nanosecond)
						synctest.Wait()
						if ctx.Err() != nil {
							t.Fatalf("API context expired before its boundary: %v", ctx.Err())
						}
						time.Sleep(time.Nanosecond)
						synctest.Wait()
						if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
							t.Fatalf("API context at deadline = %v", ctx.Err())
						}
						return ctx.Err()
					}
					if tc.exitAfter == 0 {
						close(p.done)
					} else if tc.exitAfter > 0 {
						go func() { time.Sleep(tc.exitAfter); close(p.done) }()
					}
					return tc.apiErr
				}
				f.s.stopping.close = func(got *process) error {
					cleanups++
					f.events = append(f.events, "close process")
					_, retained := f.s.running[f.key]
					if got != p || retained {
						t.Fatal("running entry was not removed before cleanup")
					}
					if elapsed := time.Since(started); elapsed != tc.wantCleanupAt {
						t.Fatalf("cleanup started at %v; want %v", elapsed, tc.wantCleanupAt)
					}
					return nil
				}
				if err := f.s.stop(f.key); err != nil {
					t.Fatal(err)
				}
				// At the exact grace boundary either select case may win. Let any
				// scheduled exit finish, then check the common safe outcome.
				synctest.Wait()
				if requests != 1 || cleanups != 1 {
					t.Fatalf("API/cleanup calls = %d/%d; want one of each", requests, cleanups)
				}
				wantContextErr := context.Canceled
				if tc.timeout {
					wantContextErr = context.DeadlineExceeded
				}
				if !errors.Is(requestContext.Err(), wantContextErr) {
					t.Fatalf("API context = %v; want %v", requestContext.Err(), wantContextErr)
				}
				if !slices.Equal(f.events, []string{"shutdown request", "close process"}) {
					t.Fatalf("shutdown operations = %v", f.events)
				}
				f.assertPreserved(t)
			})
		})
	}
}

func TestStopExitedProcessAndCleanupFailure(t *testing.T) {
	wantErr := errors.New("fixture cleanup failure")
	for _, failure := range []bool{false, true} {
		name := "success"
		if failure {
			name = "cleanup failure"
		}
		t.Run(name, func(t *testing.T) {
			f := newStopFixture(t)
			p := &process{done: make(chan struct{})}
			close(p.done)
			f.s.running[f.key] = p
			cleanups := 0
			f.s.stopping.close = func(got *process) error {
				cleanups++
				if got != p {
					t.Fatal("cleanup received another process")
				}
				if _, ok := f.s.running[f.key]; ok {
					t.Fatal("running entry retained until after cleanup")
				}
				if failure {
					return wantErr
				}
				return nil
			}
			err := f.s.stop(f.key)
			if failure {
				if !errors.Is(err, wantErr) {
					t.Fatalf("error = %v; want cleanup failure", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if _, ok := f.s.running[f.key]; ok || cleanups != 1 {
				t.Fatalf("running entry retained = %t, cleanup calls = %d", ok, cleanups)
			}
			if len(f.events) != 0 {
				t.Fatalf("exited process triggered extra operations: %v", f.events)
			}
			f.assertPreserved(t)
		})
	}
}

func TestStopUnknownVM(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries map[string]*process
	}{
		{name: "nil process map"},
		{name: "empty process map", entries: map[string]*process{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := server{running: tc.entries, stopping: stopOperations{
				api:       func(context.Context, string, string, string, any) error { calls++; return nil },
				close:     func(*process) error { calls++; return nil },
				tool:      func(context.Context, string, ...string) ([]byte, error) { calls++; return nil, nil },
				removeAll: func(string) error { calls++; return nil },
			}}
			if err := s.stop("1000:missing"); err != nil || calls != 0 {
				t.Fatalf("error = %v, operations = %d; want no-op", err, calls)
			}
		})
	}
}

func TestStopStaleResources(t *testing.T) {
	tapErr := errors.New("fixture TAP deletion failure")
	jailErr := errors.New("fixture jail deletion failure")
	const owner = "fbx:012345abcdef"
	for _, tc := range []struct {
		name, alias                    string
		tap, noAlias, aliasDir, noJail bool
		toolErr, removeErr             error
		wantUnmanaged                  bool
		wantEvents                     []string
	}{
		{name: "missing TAP", wantEvents: []string{"remove jail"}},
		{name: "matching owner", tap: true, alias: owner, wantEvents: []string{"delete tap", "remove jail"}},
		{name: "owner with whitespace", tap: true, alias: " \t" + owner + "\n", wantEvents: []string{"delete tap", "remove jail"}},
		{name: "empty owner", tap: true, wantUnmanaged: true},
		{name: "foreign owner", tap: true, alias: "foreign", wantUnmanaged: true},
		{name: "different VM owner", tap: true, alias: owner + "-other", wantUnmanaged: true},
		{name: "missing alias", tap: true, noAlias: true, wantUnmanaged: true},
		{name: "unreadable alias type", tap: true, aliasDir: true, wantUnmanaged: true},
		{name: "TAP deletion failure", tap: true, alias: owner, toolErr: tapErr, wantEvents: []string{"delete tap"}},
		{name: "jail deletion failure", removeErr: jailErr, wantEvents: []string{"remove jail"}},
		{name: "already absent resources", noJail: true, wantEvents: []string{"remove jail"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStopFixture(t)
			if tc.tap {
				f.createAlias(t, tc.alias, tc.noAlias, tc.aliasDir)
			}
			if tc.noJail {
				if err := os.RemoveAll(f.jail()); err != nil {
					t.Fatal(err)
				}
			}
			deleteTAP := f.s.stopping.tool
			f.s.stopping.tool = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				deleteTAP(ctx, name, args...)
				return nil, tc.toolErr
			}
			if tc.removeErr != nil {
				f.s.stopping.removeAll = func(path string) error {
					f.events = append(f.events, "remove jail")
					if path != f.jail() {
						t.Fatal("unexpected jail removal target")
					}
					return tc.removeErr
				}
			}
			err := f.s.stop(f.key)
			switch {
			case tc.wantUnmanaged:
				if err == nil || err.Error() != "TAP name belongs to an unmanaged interface" {
					t.Fatalf("error = %v; want unmanaged-interface rejection", err)
				}
			case tc.toolErr != nil:
				if !errors.Is(err, tc.toolErr) {
					t.Fatalf("error = %v; want TAP deletion failure", err)
				}
			case tc.removeErr != nil:
				if !errors.Is(err, tc.removeErr) {
					t.Fatalf("error = %v; want jail deletion failure", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(f.events, tc.wantEvents) {
				t.Fatalf("operations = %v; want %v", f.events, tc.wantEvents)
			}
			_, jailStatus := os.Stat(f.jail())
			if tc.wantUnmanaged || tc.toolErr != nil || tc.removeErr != nil {
				if jailStatus != nil {
					t.Fatalf("jail removed after failed cleanup: %v", jailStatus)
				}
			} else if !errors.Is(jailStatus, os.ErrNotExist) {
				t.Fatalf("jail still exists: %v", jailStatus)
			}
			if f.tapContext != nil && !errors.Is(f.tapContext.Err(), context.Canceled) {
				t.Fatalf("TAP context = %v; want cancellation on return", f.tapContext.Err())
			}
			f.assertPreserved(t)
		})
	}
}

func TestStopStaleTAPDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newStopFixture(t)
		f.createAlias(t, "fbx:"+f.vm.ID, false, false)
		deleteTAP := f.s.stopping.tool
		f.s.stopping.tool = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			deleteTAP(ctx, name, args...)
			if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(time.Now().Add(5*time.Second)) {
				t.Fatalf("stale TAP deadline = %v; want five seconds", deadline)
			}
			time.Sleep(5*time.Second - time.Nanosecond)
			synctest.Wait()
			if ctx.Err() != nil {
				t.Fatalf("TAP context expired before its boundary: %v", ctx.Err())
			}
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatalf("TAP context at deadline = %v", ctx.Err())
			}
			return nil, ctx.Err()
		}
		if err := f.s.stop(f.key); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v; want TAP timeout", err)
		}
		if !slices.Equal(f.events, []string{"delete tap"}) {
			t.Fatalf("operations after TAP timeout = %v; want no jail removal", f.events)
		}
		if _, err := os.Stat(f.jail()); err != nil {
			t.Fatalf("jail removed after TAP timeout: %v", err)
		}
		f.assertPreserved(t)
	})
}

func TestStopRetriesStaleResources(t *testing.T) {
	f := newStopFixture(t)
	f.createAlias(t, "fbx:"+f.vm.ID, false, false)
	wantErr := errors.New("fixture temporary TAP failure")
	deleteTAP := f.s.stopping.tool
	attempts := 0
	f.s.stopping.tool = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		deleteTAP(ctx, name, args...)
		attempts++
		if attempts == 1 {
			return nil, wantErr
		}
		return nil, os.RemoveAll(filepath.Join(f.s.stopping.sysfsRoot, "tap"+f.vm.ID))
	}
	if err := f.s.stop(f.key); !errors.Is(err, wantErr) {
		t.Fatalf("first stop = %v; want temporary failure", err)
	}
	for i := 0; i < 2; i++ {
		if err := f.s.stop(f.key); err != nil {
			t.Fatalf("retry %d: %v", i+1, err)
		}
	}
	want := []string{"delete tap", "delete tap", "remove jail", "remove jail"}
	if attempts != 2 || !slices.Equal(f.events, want) {
		t.Fatalf("TAP attempts = %d, operations = %v; want recoverable, repeatable cleanup", attempts, f.events)
	}
	f.assertPreserved(t)
}

func TestStopNativeAPIAndCleanup(t *testing.T) {
	f := newStopFixture(t)
	runtime := newCloseFixture(t, true)
	runtime.p.done = make(chan struct{})
	type request struct {
		method, path string
		body         map[string]string
		err          error
	}
	received := make(chan request, 1)
	socket, calls := serveFirecrackerAPI(t, func(w http.ResponseWriter, r *http.Request) {
		got := request{method: r.Method, path: r.URL.Path}
		got.err = json.NewDecoder(r.Body).Decode(&got.body)
		received <- got
		close(runtime.p.done)
		w.WriteHeader(http.StatusNoContent)
	})
	runtime.p.socket = socket
	f.s.running[f.key] = runtime.p
	f.s.stopping.api = nil
	f.s.stopping.close = nil
	f.s.stopping.tool = nil
	f.s.stopping.removeAll = nil
	if err := f.s.stop(f.key); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("received %d shutdown requests; want exactly one", got)
	}
	select {
	case got := <-received:
		if got.method != http.MethodPut || got.path != "/actions" || got.err != nil || len(got.body) != 1 || got.body["action_type"] != "SendCtrlAltDel" {
			t.Fatalf("incorrect native shutdown request: %+v", got)
		}
	default:
		t.Fatal("shutdown request was not delivered")
	}
	if _, ok := f.s.running[f.key]; ok {
		t.Fatal("selected running entry retained")
	}
	if _, err := runtime.p.disk.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("native cleanup did not close the disk: %v", err)
	}
	if _, err := os.Stat(runtime.p.stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("native cleanup did not remove the jail: %v", err)
	}
	f.assertPreserved(t)
}

// stopFixture uses real temporary sysfs-style alias files and jail directories.
// Only external requests/commands and error injection are replaced; registry and
// unrelated-resource snapshots make accidental deletion or mutation observable.
type stopFixture struct {
	s          *server
	root, key  string
	otherKey   string
	vm         Instance
	original   state
	other      *process
	events     []string
	tapContext context.Context
}

// newStopFixture prepares isolated paths and independent registry snapshots for
// shutdown, stale-resource ownership and retry tests.
func newStopFixture(t *testing.T) *stopFixture {
	t.Helper()
	f := &stopFixture{root: t.TempDir(), key: ownKey(1000, "vm"), otherKey: ownKey(1001, "vm")}
	f.vm = Instance{Name: "vm", ID: "012345abcdef", UID: 1000, IP: "172.30.240.2"}
	f.other = &process{done: make(chan struct{})}
	f.s = &server{
		state: state{
			VMs:      map[string]Instance{f.key: f.vm, f.otherKey: {Name: "vm", ID: "fedcba543210", UID: 1001}},
			Networks: map[string]Subnet{ownKey(1000, "dev"): {Name: "dev", CIDR: "172.30.240.0/29", UID: 1000}},
		},
		running: map[string]*process{f.otherKey: f.other},
	}
	f.original = state{VMs: maps.Clone(f.s.VMs), Networks: maps.Clone(f.s.Networks)}
	f.s.stopping = stopOperations{
		sysfsRoot: filepath.Join(f.root, "sys-class-net"),
		jailBase:  filepath.Join(f.root, "jails"),
		api: func(context.Context, string, string, string, any) error {
			t.Error("unexpected shutdown API request")
			return errors.New("unexpected API request")
		},
		close: func(*process) error {
			t.Error("unexpected process cleanup")
			return errors.New("unexpected process cleanup")
		},
		tool: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			f.events = append(f.events, "delete tap")
			f.tapContext = ctx
			if name != "ip" || !slices.Equal(args, []string{"link", "del", "tap" + f.vm.ID}) {
				t.Fatal("stale cleanup targeted an unexpected interface")
			}
			return nil, nil
		},
		removeAll: func(path string) error {
			f.events = append(f.events, "remove jail")
			if path != f.jail() {
				return errors.New("unexpected stale jail removal target")
			}
			return os.RemoveAll(path)
		},
	}
	if err := os.MkdirAll(f.s.stopping.sysfsRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.jail(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(f.root, "user-disk"), filepath.Join(f.root, "shared-network"), filepath.Join(f.s.stopping.jailBase, "other-vm")} {
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// jail returns the selected VM's temporary jail, independently of running state.
func (f *stopFixture) jail() string { return filepath.Join(f.s.stopping.jailBase, f.vm.ID) }

// createAlias builds real files for ownership and read-failure cases, avoiding
// permission-dependent fixtures that behave differently when tests run as root.
func (f *stopFixture) createAlias(t *testing.T, alias string, missing, directory bool) {
	t.Helper()
	path := filepath.Join(f.s.stopping.sysfsRoot, "tap"+f.vm.ID, "ifalias")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if directory {
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
	} else if !missing {
		if err := os.WriteFile(path, []byte(alias), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// assertPreserved checks independent snapshots and real marker files after each
// stop, so retained definitions and protection of other VMs are explicit.
func (f *stopFixture) assertPreserved(t *testing.T) {
	t.Helper()
	if !reflect.DeepEqual(f.s.state, f.original) {
		t.Error("stop changed VM or network registrations")
	}
	if f.s.running[f.otherKey] != f.other {
		t.Error("stop removed another user's running VM")
	}
	for _, path := range []string{filepath.Join(f.root, "user-disk"), filepath.Join(f.root, "shared-network"), filepath.Join(f.s.stopping.jailBase, "other-vm")} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
			t.Errorf("persistent or unrelated resource changed: %q, %v", data, err)
		}
	}
}

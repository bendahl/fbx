package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"fbx/pkg/config"
	"fbx/pkg/release"
)

func TestConfigureAndStartFirecracker(t *testing.T) {
	for _, arm := range []bool{false, true} {
		for _, limits := range []struct {
			name     string
			cpu, mem int
		}{{"normal", 2, 512}, {"minimum", 1, 128}, {"maximum", 32, 1048576}} {
			t.Run(fmt.Sprintf("arm=%t/%s", arm, limits.name), func(t *testing.T) {
				p := &process{socket: "/fixture/api.sock", tap: "tap-fixture"}
				v := Instance{MAC: "02:00:00:00:00:01", Spec: config.VM{CPU: limits.cpu, Mem: limits.mem}}
				console := "ttyS0"
				if arm {
					console = "ttyAMA0"
				}
				wantBodies := []string{
					fmt.Sprintf(`{"vcpu_count":%d,"mem_size_mib":%d}`, limits.cpu, limits.mem),
					fmt.Sprintf(`{"kernel_image_path":"/kernel","initrd_path":"/initrd","boot_args":"console=%s reboot=k panic=1 rootfstype=ext4 rootwait"}`, console),
					`{"drive_id":"rootfs","path_on_host":"/rootfs.ext4","is_root_device":true,"is_read_only":false}`,
					`{"drive_id":"seed","path_on_host":"/seed.iso","is_root_device":false,"is_read_only":true}`,
					`{"iface_id":"eth0","host_dev_name":"tap-fixture","guest_mac":"02:00:00:00:00:01"}`,
					`{"action_type":"InstanceStart"}`,
				}
				paths := expectedFirecrackerPaths()
				calls := 0
				ctx := t.Context()
				err := p.configureAndStartFirecracker(ctx, v, arm, func(gotCtx context.Context, socket, method, path string, body any) error {
					if calls >= len(paths) {
						t.Fatal("extra configuration request")
					}
					if gotCtx != ctx || socket != p.socket || method != http.MethodPut || path != paths[calls] {
						t.Fatalf("incorrect request %d: %s %s", calls, method, path)
					}
					data, err := json.Marshal(body)
					if err != nil {
						t.Fatal(err)
					}
					var got, want any
					if err := json.Unmarshal(data, &got); err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal([]byte(wantBodies[calls]), &want); err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("request %s = %s; want %s", path, data, wantBodies[calls])
					}
					calls++
					return nil
				})
				if err != nil || calls != 6 {
					t.Fatalf("configuration error = %v, calls = %d; want six accepted requests", err, calls)
				}
			})
		}
	}
}

func TestConfigureAndStartFirecrackerStopsAfterFailure(t *testing.T) {
	wantErr := errors.New("fixture API failure")
	for failAt, path := range expectedFirecrackerPaths() {
		t.Run(path, func(t *testing.T) {
			var got []string
			p := &process{}
			err := p.configureAndStartFirecracker(t.Context(), Instance{}, false, func(_ context.Context, _, _, path string, _ any) error {
				got = append(got, path)
				if len(got)-1 == failAt {
					return wantErr
				}
				return nil
			})
			if !errors.Is(err, wantErr) || !slices.Equal(got, expectedFirecrackerPaths()[:failAt+1]) {
				t.Fatalf("requests = %v, error = %v; want stop at %s", got, err, path)
			}
		})
	}
}

func TestLaunchJailedFirecrackerLogOwnership(t *testing.T) {
	for _, failLaunch := range []bool{false, true} {
		t.Run(fmt.Sprintf("launchFailure=%t", failLaunch), func(t *testing.T) {
			stageDir := t.TempDir()
			releaseDir := t.TempDir()
			releaseCurrentPath := filepath.Join(t.TempDir(), "current")
			if err := os.Symlink(releaseDir, releaseCurrentPath); err != nil {
				t.Fatal(err)
			}
			p := &process{stage: stageDir, identity: "60000"}
			launchErr := errors.New("fixture launch failure")
			var launchedLog *os.File
			consoleLog, err := p.launchJailedFirecracker("fixture", releaseCurrentPath, func(gotProcess *process, command *exec.Cmd, log *os.File) error {
				launchedLog = log
				if gotProcess != p || command.Path != filepath.Join(releaseDir, "jailer") {
					t.Fatal("launch did not receive the process and resolved jailer")
				}
				if _, err := log.WriteString("fixture console\n"); err != nil {
					t.Fatalf("console was not writable during launch: %v", err)
				}
				if failLaunch {
					return launchErr
				}
				return nil
			})
			if launchedLog == nil {
				t.Fatal("launch was not called")
			}
			t.Cleanup(func() { _ = launchedLog.Close() })
			if failLaunch {
				if !errors.Is(err, launchErr) || consoleLog != nil {
					t.Fatalf("failed launch = %v, %v; want nil log and original error", consoleLog, err)
				}
				if _, err := launchedLog.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("failed launch retained console descriptor: %v", err)
				}
			} else {
				if err != nil || consoleLog != launchedLog {
					t.Fatalf("successful launch = %v, %v; want the launched log", consoleLog, err)
				}
				if _, err := consoleLog.WriteString("caller owns console\n"); err != nil {
					t.Fatalf("returned console was closed before caller finished: %v", err)
				}
			}
			data, err := os.ReadFile(filepath.Join(stageDir, "console.log"))
			if err != nil || !strings.HasPrefix(string(data), "fixture console\n") {
				t.Fatalf("console diagnostics were lost: %q, %v", data, err)
			}
		})
	}
}

func TestJailerCommand(t *testing.T) {
	for _, id := range []string{"60000", "64999"} {
		t.Run(id, func(t *testing.T) {
			p := &process{identity: id, stage: "/fixture/jails/vm"}
			cmd := jailerCommand("/fixture/release", "vm", p)
			want := []string{"/fixture/release/jailer", "--id", "vm", "--exec-file", "/fixture/release/firecracker", "--uid", id, "--gid", id, "--chroot-base-dir", "/fixture/jails/vm", "--cgroup-version", "2", "--", "--api-sock", "/api.sock", "--enable-pci"}
			if cmd.Path != want[0] || !slices.Equal(cmd.Args, want) {
				t.Fatalf("jailer command = %v; want %v", cmd.Args, want)
			}
		})
	}
}

func TestStartProcess(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	input, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = output.Close() })
	log, err := os.CreateTemp(t.TempDir(), "console-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestCloseProcessHelper$", "--", "close-process-fixture")
	cmd.Stdin = input
	p := &process{}
	if err := startProcess(p, cmd, log); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = output.Close()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			t.Error("launch fixture did not finish")
		}
	})
	if p.cmd != cmd || p.done == nil || cmd.Stdout != log || cmd.Stderr != log {
		t.Fatal("native launch did not publish command, completion and console streams")
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
	case <-ctx.Done():
		t.Fatal("native launch did not publish process completion")
	}
	data, err := os.ReadFile(log.Name())
	if err != nil || !strings.Contains(string(data), "ready\n") {
		t.Fatalf("console = %q, %v; want child output", data, err)
	}
}

func TestStartProcessLaunchFailure(t *testing.T) {
	p := &process{}
	cmd := exec.Command(filepath.Join(t.TempDir(), "missing"))
	if err := startProcess(p, cmd, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("launch = %v; want missing executable", err)
	}
	if p.done != nil {
		t.Fatal("failed launch published a completion channel")
	}
}

func TestWaitForAPISocket(t *testing.T) {
	for _, tc := range []struct {
		name                                   string
		readyAt, budget, cancelAt, wantElapsed time.Duration
		exited                                 bool
		wantErr                                error
	}{
		{name: "already present", budget: 25 * time.Second},
		{name: "before poll", readyAt: 49 * time.Millisecond, budget: 25 * time.Second, wantElapsed: 50 * time.Millisecond},
		{name: "after poll", readyAt: 51 * time.Millisecond, budget: 25 * time.Second, wantElapsed: 100 * time.Millisecond},
		{name: "last poll before deadline", readyAt: 24949 * time.Millisecond, budget: 25 * time.Second, wantElapsed: 24950 * time.Millisecond},
		{name: "startup deadline", readyAt: -1, budget: 25 * time.Second, wantElapsed: 25 * time.Second, wantErr: context.DeadlineExceeded},
		{name: "shorter deadline", readyAt: -1, budget: time.Second, wantElapsed: time.Second, wantErr: context.DeadlineExceeded},
		{name: "cancellation while waiting", readyAt: -1, budget: 25 * time.Second, cancelAt: 75 * time.Millisecond, wantElapsed: 75 * time.Millisecond, wantErr: context.Canceled},
		{name: "early process exit", readyAt: -1, budget: 25 * time.Second, exited: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				p := &process{socket: filepath.Join(dir, "api.sock"), done: make(chan struct{})}
				log := filepath.Join(dir, "console.log")
				if err := os.WriteFile(log, []byte("fixture boot failure"), 0600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), tc.budget)
				defer cancel()
				// Readiness checks path presence; protocol tests separately use real sockets.
				create := func() {
					if err := os.WriteFile(p.socket, nil, 0600); err != nil {
						t.Error(err)
					}
				}
				if tc.readyAt == 0 {
					create()
				} else if tc.readyAt > 0 {
					go func() { time.Sleep(tc.readyAt); create() }()
				}
				if tc.cancelAt > 0 {
					go func() { time.Sleep(tc.cancelAt); cancel() }()
				}
				if tc.exited {
					close(p.done)
				}
				started := time.Now()
				err := waitForAPISocket(ctx, p, log)
				if tc.exited {
					if err == nil || !strings.Contains(err.Error(), "fixture boot failure") {
						t.Fatalf("early exit = %v; want console diagnostics", err)
					}
				} else if !errors.Is(err, tc.wantErr) {
					t.Fatalf("readiness = %v; want %v", err, tc.wantErr)
				}
				if elapsed := time.Since(started); elapsed != tc.wantElapsed {
					t.Fatalf("readiness returned at %v; want %v", elapsed, tc.wantElapsed)
				}
				synctest.Wait()
			})
		})
	}
}

func TestWatchProcess(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		t.Run(fmt.Sprintf("replaced=%t", replaced), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				old := &process{done: make(chan struct{})}
				current := old
				if replaced {
					current = &process{done: make(chan struct{})}
				}
				calls := 0
				s := &server{running: map[string]*process{"vm": current}, stopping: stopOperations{close: func(p *process) error {
					calls++
					if p != old {
						t.Error("old exit cleaned another process")
					}
					return nil
				}}}
				go s.watchProcess("vm", old)
				synctest.Wait()
				if calls != 0 {
					t.Fatal("watcher cleaned a running process")
				}
				close(old.done)
				synctest.Wait()
				if replaced {
					if calls != 0 || s.running["vm"] != current {
						t.Fatal("old process exit affected replacement")
					}
				} else if calls != 1 || s.running["vm"] != nil {
					t.Fatal("exited process was not cleaned")
				}
			})
		})
	}
}

func TestStartOperationDefaults(t *testing.T) {
	o := (startOperations{}).withDefaults()
	if o.jailBase != "/var/lib/fbx/jails" || o.releaseCurrent != filepath.Join(release.InstallDir, "current") {
		t.Fatal("native startup roots changed")
	}
	if o.linkExists("fbx-impossible-fixture-interface") {
		t.Fatal("native lookup found an impossible interface")
	}
	if _, err := o.tool(t.Context(), "fbx-nonexistent-fixture-tool"); err == nil {
		t.Fatal("native tool lookup accepted a missing executable")
	}
	if err := o.api(t.Context(), "/fixture/unused", http.MethodPut, "/actions", make(chan int)); err == nil {
		t.Fatal("native API accepted unsupported JSON")
	}
}

// expectedFirecrackerPaths is an independent protocol fixture shared by startup
// assertions; production configuration never reads this list.
func expectedFirecrackerPaths() []string {
	return []string{"/machine-config", "/boot-source", "/drives/rootfs", "/drives/seed", "/network-interfaces/eth0", "/actions"}
}

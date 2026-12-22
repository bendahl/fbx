package manager

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"syscall"
	"time"

	"fbx/pkg/release"
)

// startOperations isolates account lookup, privileged effects and launching per
// server. Asset access, jail preparation and readiness checks stay native; tests
// supply temporary roots and replace only effects requiring host VM facilities.
type startOperations struct {
	ensureBridge   func(context.Context, Subnet) error
	lookupUser     func(string) (*user.User, error)
	mount          func(string, string, string, uintptr, string) error
	linkExists     func(string) bool
	tool           func(context.Context, string, ...string) ([]byte, error)
	launch         func(*process, *exec.Cmd, *os.File) error
	close          func(*process) error
	api            func(context.Context, string, string, string, any) error
	commands       processCommands
	jailBase       string
	releaseCurrent string
}

// withDefaults keeps native startup available to zero-value servers without
// changing their injected operations, trusted host paths or production timers.
func (o startOperations) withDefaults() startOperations {
	if o.ensureBridge == nil {
		o.ensureBridge = ensureBridge
	}
	if o.lookupUser == nil {
		o.lookupUser = user.LookupId
	}
	if o.mount == nil {
		o.mount = syscall.Mount
	}
	if o.linkExists == nil {
		o.linkExists = linkExists
	}
	if o.tool == nil {
		o.tool = tool
	}
	if o.launch == nil {
		o.launch = startProcess
	}
	if o.close == nil {
		o.close = (*process).close
	}
	if o.api == nil {
		o.api = api
	}
	if o.jailBase == "" {
		o.jailBase = "/var/lib/fbx/jails"
	}
	if o.releaseCurrent == "" {
		o.releaseCurrent = filepath.Join(release.InstallDir, "current")
	}
	return o
}

// jailerCommand separates FBX's isolation flags from process execution, allowing
// exact command assertions without launching a jailer or requiring KVM.
func jailerCommand(releaseDir, id string, p *process) *exec.Cmd {
	return exec.Command(filepath.Join(releaseDir, "jailer"), "--id", id, "--exec-file", filepath.Join(releaseDir, "firecracker"), "--uid", p.identity, "--gid", p.identity, "--chroot-base-dir", p.stage, "--cgroup-version", "2", "--", "--api-sock", "/api.sock", "--enable-pci")
}

// startProcess is the native launch adapter. Its completion channel follows Wait,
// so cleanup and supervision can wait for the real process rather than its PID.
func startProcess(p *process, cmd *exec.Cmd, log *os.File) error {
	p.cmd = cmd
	p.cmd.Stdout, p.cmd.Stderr = log, log
	if err := p.cmd.Start(); err != nil {
		return err
	}
	p.done = make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(p.done) }()
	return nil
}

// waitForAPISocket preserves the 50 ms readiness polling and startup context.
// Keeping it separate permits virtual-time boundary tests without a VM process.
func waitForAPISocket(ctx context.Context, p *process, logPath string) error {
	for {
		if _, err := os.Stat(p.socket); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			b, _ := os.ReadFile(logPath)
			return fmt.Errorf("jailer exited before creating Firecracker API socket: %s", b)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// configureFirecracker owns the ordered API sequence independently of host
// preparation. A failed request stops later configuration and the boot action.
func (p *process) configureFirecracker(ctx context.Context, v Instance, arm bool, request func(context.Context, string, string, string, any) error) error {
	console := "ttyS0"
	if arm {
		console = "ttyAMA0"
	}
	steps := []struct {
		path string
		body any
	}{
		{"/machine-config", map[string]int{"vcpu_count": v.Spec.CPU, "mem_size_mib": v.Spec.Mem}},
		{"/boot-source", map[string]string{"kernel_image_path": "/kernel", "initrd_path": "/initrd", "boot_args": "console=" + console + " reboot=k panic=1 rootfstype=ext4 rootwait"}},
		{"/drives/rootfs", map[string]any{"drive_id": "rootfs", "path_on_host": "/rootfs.ext4", "is_root_device": true, "is_read_only": false}},
		{"/drives/seed", map[string]any{"drive_id": "seed", "path_on_host": "/seed.iso", "is_root_device": false, "is_read_only": true}},
		{"/network-interfaces/eth0", map[string]string{"iface_id": "eth0", "host_dev_name": p.tap, "guest_mac": v.MAC}},
		{"/actions", map[string]string{"action_type": "InstanceStart"}},
	}
	for _, step := range steps {
		if err := request(ctx, p.socket, http.MethodPut, step.path, step.body); err != nil {
			return err
		}
	}
	return nil
}

// watchProcess checks identity under the manager lock so an old process exiting
// cannot stop a replacement registered under the same VM key.
func (s *server) watchProcess(key string, p *process) {
	<-p.done
	s.Lock()
	defer s.Unlock()
	if s.running[key] == p {
		_ = s.stop(key)
	}
}

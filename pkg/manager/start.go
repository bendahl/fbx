package manager

import (
	"context"
	"errors"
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

// createJailStage exclusively acquires a launch's staging directory. Only a
// successful return permits the caller to roll back that directory on failure.
func createJailStage(stageDir string) error {
	if err := os.MkdirAll(filepath.Dir(stageDir), 0700); err != nil {
		return err
	}
	return os.Mkdir(stageDir, 0700)
}

// mountRootDisk records the opened disk before granting access or mounting it,
// so the caller's rollback can release it after any later failure.
func (p *process) mountRootDisk(ownerHome *os.Root, assetDir, jailRootDir string, ownerUID int, mountDisk func(string, string, string, uintptr, string) error) error {
	var err error
	p.disk, err = openVMAsset(ownerHome, assetDir, "rootfs.ext4", os.O_RDWR, ownerUID)
	if err != nil {
		return err
	}
	if err := p.acl("-m", "u:"+p.identity+":rw"); err != nil {
		return err
	}
	mountTarget := filepath.Join(jailRootDir, "rootfs.ext4")
	if err := os.WriteFile(mountTarget, nil, 0600); err != nil {
		return err
	}
	return mountDisk(fmt.Sprintf("/proc/self/fd/%d", p.disk.Fd()), mountTarget, "", syscall.MS_BIND, "")
}

// createAndAttachTAP records ownership immediately after creation, so rollback
// removes a partially configured TAP but leaves a pre-existing interface alone.
func (p *process) createAndAttachTAP(ctx context.Context, vmID, bridgeName string, linkExists func(string) bool, runCommand func(context.Context, string, ...string) ([]byte, error)) error {
	if linkExists(p.tap) {
		return errors.New("TAP name already exists")
	}
	if _, err := runCommand(ctx, "ip", "tuntap", "add", "dev", p.tap, "mode", "tap", "user", p.identity, "group", p.identity, "vnet_hdr"); err != nil {
		return err
	}
	p.tapOwned = true
	if _, err := runCommand(ctx, "ip", "link", "set", "dev", p.tap, "alias", "fbx:"+vmID); err != nil {
		return err
	}
	_, err := runCommand(ctx, "ip", "link", "set", p.tap, "master", bridgeName, "up")
	return err
}

// launchJailedFirecracker resolves the installed release and launches with a
// private console. On success the caller owns the log through readiness and API
// configuration; on failure this helper closes it before returning.
func (p *process) launchJailedFirecracker(vmID, releaseCurrentPath string, launch func(*process, *exec.Cmd, *os.File) error) (*os.File, error) {
	consoleLog, err := os.OpenFile(filepath.Join(p.stage, "console.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	releaseDir, err := filepath.EvalSymlinks(releaseCurrentPath)
	if err != nil {
		consoleLog.Close()
		return nil, err
	}
	if err := launch(p, jailerCommand(releaseDir, vmID, p), consoleLog); err != nil {
		consoleLog.Close()
		return nil, err
	}
	return consoleLog, nil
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

// configureAndStartFirecracker owns the ordered configuration and boot requests.
// A failed request stops later configuration and the boot action.
func (p *process) configureAndStartFirecracker(ctx context.Context, instance Instance, isARM bool, request func(context.Context, string, string, string, any) error) error {
	console := "ttyS0"
	if isARM {
		console = "ttyAMA0"
	}
	steps := []struct {
		path string
		body any
	}{
		{"/machine-config", map[string]int{"vcpu_count": instance.Spec.CPU, "mem_size_mib": instance.Spec.Mem}},
		{"/boot-source", map[string]string{"kernel_image_path": "/kernel", "initrd_path": "/initrd", "boot_args": "console=" + console + " reboot=k panic=1 rootfstype=ext4 rootwait"}},
		{"/drives/rootfs", map[string]any{"drive_id": "rootfs", "path_on_host": "/rootfs.ext4", "is_root_device": true, "is_read_only": false}},
		{"/drives/seed", map[string]any{"drive_id": "seed", "path_on_host": "/seed.iso", "is_root_device": false, "is_read_only": true}},
		{"/network-interfaces/eth0", map[string]string{"iface_id": "eth0", "host_dev_name": p.tap, "guest_mac": instance.MAC}},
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

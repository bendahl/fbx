package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fbx/pkg/release"
)

type process struct {
	cmd                *exec.Cmd
	done               chan struct{}
	socket, stage, tap string
	disk               *os.File
	tapOwned           bool
	identity           string
	commands           processCommands
	cleanup            processCleanup
}

// identityLookups keeps account queries local to each server so allocation tests
// need no host accounts or mutable global hooks. Nil functions default to os/user.
type identityLookups struct {
	user  func(string) (*user.User, error)
	group func(string) (*user.Group, error)
}

func (s *server) isRunning(key string) bool {
	p := s.running[key]
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}
func api(ctx context.Context, socket, method, path string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	h := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer h.CloseIdleConnections()
	res, err := h.RoundTrip(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	return fmt.Errorf("Firecracker %s: HTTP %d: %s", path, res.StatusCode, msg)
}
func (s *server) start(ctx context.Context, key string, v Instance) (err error) {
	if s.isRunning(key) {
		return nil
	}
	if err := s.stop(key); err != nil {
		return err
	}
	n := s.Networks[ownKey(v.UID, v.Spec.Network)]
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := ensureBridge(ctx, n); err != nil {
		return err
	}
	account, err := user.LookupId(strconv.Itoa(v.UID))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(account.HomeDir)
	if err != nil {
		return err
	}
	defer root.Close()
	assets := filepath.Join(".local/share/fcimages/vms", v.ID)
	open := func(name string, flags int) (*os.File, error) {
		f, err := root.OpenFile(filepath.Join(assets, name), flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, err
		}
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() || int(st.Sys().(*syscall.Stat_t).Uid) != v.UID || st.Sys().(*syscall.Stat_t).Nlink != 1 {
			f.Close()
			return nil, fmt.Errorf("unsafe VM asset %s", name)
		}
		return f, nil
	}
	identity, err := s.freeIdentity()
	if err != nil {
		return err
	}
	p := &process{stage: filepath.Join("/var/lib/fbx/jails", v.ID), tap: "tap" + v.ID, identity: identity}
	if err = os.MkdirAll(filepath.Dir(p.stage), 0700); err != nil {
		return err
	}
	if err = os.Mkdir(p.stage, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, p.close())
		}
	}()
	jailed := filepath.Join(p.stage, "firecracker", v.ID, "root")
	if err = os.MkdirAll(jailed, 0755); err != nil {
		return err
	}
	p.socket = filepath.Join(jailed, "api.sock")
	for _, name := range []string{"kernel", "seed.iso", "initrd"} {
		src, err := open(name, os.O_RDONLY)
		if err != nil {
			return err
		}
		err = copyBootAsset(filepath.Join(jailed, name), src)
		if err = errors.Join(err, src.Close()); err != nil {
			return err
		}
	}
	p.disk, err = open("rootfs.ext4", os.O_RDWR)
	if err != nil {
		return err
	}
	if err = p.acl("-m", "u:"+identity+":rw"); err != nil {
		return err
	}
	target := filepath.Join(jailed, "rootfs.ext4")
	if err = os.WriteFile(target, nil, 0600); err != nil {
		return err
	}
	if err = syscall.Mount(fmt.Sprintf("/proc/self/fd/%d", p.disk.Fd()), target, "", syscall.MS_BIND, ""); err != nil {
		return err
	}
	if linkExists(p.tap) {
		return errors.New("TAP name already exists")
	}
	if _, err = tool(ctx, "ip", "tuntap", "add", "dev", p.tap, "mode", "tap", "user", identity, "group", identity, "vnet_hdr"); err != nil {
		return err
	}
	p.tapOwned = true
	if _, err = tool(ctx, "ip", "link", "set", "dev", p.tap, "alias", "fbx:"+v.ID); err != nil {
		return err
	}
	if _, err = tool(ctx, "ip", "link", "set", p.tap, "master", n.Bridge, "up"); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(p.stage, "console.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	releaseDir, err := filepath.EvalSymlinks(filepath.Join(release.InstallDir, "current"))
	if err != nil {
		return err
	}
	p.cmd = exec.Command(filepath.Join(releaseDir, "jailer"), "--id", v.ID, "--exec-file", filepath.Join(releaseDir, "firecracker"), "--uid", identity, "--gid", identity, "--chroot-base-dir", p.stage, "--cgroup-version", "2", "--", "--api-sock", "/api.sock", "--enable-pci")
	p.cmd.Stdout, p.cmd.Stderr = log, log
	if err = p.cmd.Start(); err != nil {
		return err
	}
	p.done = make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(p.done) }()
	for {
		if _, err = os.Stat(p.socket); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			b, _ := os.ReadFile(log.Name())
			return fmt.Errorf("jailer exited before creating Firecracker API socket: %s", b)
		case <-time.After(50 * time.Millisecond):
		}
	}
	console := "ttyS0"
	if release.IsARM() {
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
		if err = api(ctx, p.socket, http.MethodPut, step.path, step.body); err != nil {
			return err
		}
	}
	s.running[key] = p
	go func() {
		<-p.done
		s.Lock()
		defer s.Unlock()
		if s.running[key] == p {
			_ = s.stop(key)
		}
	}()
	return nil
}

// The private jail tree limits host access. Inside it, the dropped jail
// identity needs read access regardless of the systemd service umask.
func copyBootAsset(path string, src io.Reader) (err error) {
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dst.Close()) }()
	if err := copyBootAssetContent(path, dst, src); err != nil {
		return err
	}
	return dst.Chmod(0444)
}

// copyBootAssetContent separates the bounded stream copy from file creation so
// tests can exercise the real 512 MiB limit without large allocations or files.
func copyBootAssetContent(path string, dst io.Writer, src io.Reader) error {
	const limit = 512 << 20
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if n == 0 || n > limit {
		return fmt.Errorf("invalid boot asset size for %s", filepath.Base(path))
	}
	return nil
}

func (p *process) acl(args ...string) error {
	commands := p.commands.withDefaults()
	path, err := commands.resolve("setfacl")
	if err != nil {
		return err
	}
	b, err := commands.run(context.Background(), path, append(args, "/proc/self/fd/3"), []*os.File{p.disk})
	if err != nil {
		return fmt.Errorf("VM disk ACL: %w: %s", err, b)
	}
	return nil
}
func (p *process) close() error {
	cleanup := p.cleanup.withDefaults()
	if p.done != nil {
		select {
		case <-p.done:
		default:
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	}
	var result error
	if p.tapOwned {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if cleanup.linkExists(p.tap) {
			_, result = cleanup.tool(ctx, "ip", "link", "del", p.tap)
		}
		cancel()
	}
	target := filepath.Join(p.stage, "firecracker", filepath.Base(p.stage), "root", "rootfs.ext4")
	if err := cleanup.unmount(target, syscall.MNT_DETACH); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOENT) {
		return errors.Join(result, err)
	}
	if p.disk != nil {
		result = errors.Join(result, p.acl("-x", "u:"+p.identity), p.disk.Close())
	}
	return errors.Join(result, cleanup.removeAll(p.stage))
}
func (s *server) stop(key string) error {
	operations := s.stopping.withDefaults()
	p := s.running[key]
	if p == nil {
		if v, ok := s.VMs[key]; ok {
			tap := "tap" + v.ID
			if _, err := os.Stat(filepath.Join(operations.sysfsRoot, tap)); err == nil {
				b, err := os.ReadFile(filepath.Join(operations.sysfsRoot, tap, "ifalias"))
				if err != nil || strings.TrimSpace(string(b)) != "fbx:"+v.ID {
					return errors.New("TAP name belongs to an unmanaged interface")
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if _, err = operations.tool(ctx, "ip", "link", "del", tap); err != nil {
					return err
				}
			}
			return operations.removeAll(filepath.Join(operations.jailBase, v.ID))
		}
		return nil
	}
	if s.isRunning(key) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = operations.api(ctx, p.socket, http.MethodPut, "/actions", map[string]string{"action_type": "SendCtrlAltDel"})
		cancel()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
		}
	}
	delete(s.running, key)
	return operations.close(p)
}
func (s *server) freeIdentity() (string, error) {
	lookups := s.identities
	if lookups.user == nil {
		lookups.user = user.LookupId
	}
	if lookups.group == nil {
		lookups.group = user.LookupGroupId
	}
	for i := 60000; i < 65000; i++ {
		id := strconv.Itoa(i)
		busy := false
		for _, p := range s.running {
			if p.identity == id {
				busy = true
				break
			}
		}
		if busy {
			continue
		}
		_, uerr := lookups.user(id)
		_, gerr := lookups.group(id)
		var u user.UnknownUserIdError
		var g user.UnknownGroupIdError
		if errors.As(uerr, &u) && errors.As(gerr, &g) {
			return id, nil
		}
	}
	return "", errors.New("no available jail UID/GID")
}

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
func (s *server) start(ctx context.Context, vmKey string, instance Instance) (err error) {
	if s.isRunning(vmKey) {
		return nil
	}
	if err := s.stop(vmKey); err != nil {
		return err
	}
	operations := s.starting.withDefaults()
	subnet := s.Networks[ownKey(instance.UID, instance.Spec.Network)]
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if err := operations.ensureBridge(ctx, subnet); err != nil {
		return err
	}
	ownerHome, err := openVMAssetRoot(instance.UID, operations.lookupUser)
	if err != nil {
		return err
	}
	defer ownerHome.Close()
	assetDir := filepath.Join(".local/share/fcimages/vms", instance.ID)
	jailIdentity, err := s.freeIdentity()
	if err != nil {
		return err
	}
	vmProcess := &process{
		stage:    filepath.Join(operations.jailBase, instance.ID),
		tap:      "tap" + instance.ID,
		identity: jailIdentity,
		commands: operations.commands,
	}
	if err = createJailStage(vmProcess.stage); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, operations.close(vmProcess))
		}
	}()
	jailRootDir := filepath.Join(vmProcess.stage, "firecracker", instance.ID, "root")
	if err = os.MkdirAll(jailRootDir, 0755); err != nil {
		return err
	}
	vmProcess.socket = filepath.Join(jailRootDir, "api.sock")
	if err = copyVMBootAssets(ownerHome, assetDir, jailRootDir, instance.UID); err != nil {
		return err
	}
	if err = vmProcess.mountRootDisk(ownerHome, assetDir, jailRootDir, instance.UID, operations.mount); err != nil {
		return err
	}
	if err = vmProcess.createAndAttachTAP(ctx, instance.ID, subnet.Bridge, operations.linkExists, operations.tool); err != nil {
		return err
	}
	consoleLog, err := vmProcess.launchJailedFirecracker(instance.ID, operations.releaseCurrent, operations.launch)
	if err != nil {
		return err
	}
	defer consoleLog.Close()
	if err = waitForAPISocket(ctx, vmProcess, consoleLog.Name()); err != nil {
		return err
	}
	if err = vmProcess.configureAndStartFirecracker(ctx, instance, release.IsARM(), operations.api); err != nil {
		return err
	}
	s.running[vmKey] = vmProcess
	go s.watchProcess(vmKey, vmProcess)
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

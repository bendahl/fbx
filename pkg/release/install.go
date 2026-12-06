package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"fbx/pkg/host"
)

const InstallDir = "/opt/fbx/firecracker"
const Service = "fbx.service"
const unitPath = "/etc/systemd/system/fbx.service"
const managerPath = "/usr/local/libexec/fbx"
const repository = "firecracker-microvm/firecracker"

var versionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

func IsARM() bool { return runtime.GOARCH == "arm64" }
func Systemctl(ctx context.Context, args ...string) (string, error) {
	path, err := host.Tool("systemctl")
	if err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
func Status(ctx context.Context) (string, error) {
	if _, err := os.Stat(unitPath); os.IsNotExist(err) {
		return "absent", nil
	} else if err != nil {
		return "", err
	}
	out, err := Systemctl(ctx, "show", "-p", "ActiveState", "--value", Service)
	if err != nil {
		return "", fmt.Errorf("systemctl: %w: %s", err, out)
	}
	if out == "active" || out == "activating" || out == "deactivating" || out == "reloading" {
		return "started", nil
	}
	return "stopped", nil
}

const unit = `[Unit]
Description=FBX Firecracker manager
After=network.target

[Service]
Type=exec
ExecStart=/usr/local/libexec/fbx __serve
Group=fbx
RuntimeDirectory=fbx
RuntimeDirectoryMode=0750
StateDirectory=fbx
StateDirectoryMode=0700
UMask=0027
PrivateMounts=yes
KillMode=mixed
TimeoutStopSec=90
`

type asset struct{ Name, Digest string }

func Install(ctx context.Context, upgrade bool) error {
	if os.Geteuid() != 0 {
		return errors.New("sudo is required to install or upgrade Firecracker")
	}
	status, err := Status(ctx)
	if err != nil {
		return err
	}
	if status == "started" {
		return errors.New("stop the Firecracker service before installing or upgrading")
	}
	if upgrade && status == "absent" {
		return errors.New("Firecracker service is absent; run install")
	}
	if !upgrade && status != "absent" {
		return errors.New("Firecracker service is already installed; run upgrade")
	}
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	if arch == "" {
		return errors.New("unsupported host architecture")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	c := &http.Client{Transport: transport, CheckRedirect: func(r *http.Request, prior []*http.Request) error {
		switch r.URL.Hostname() {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		default:
			return errors.New("unexpected release redirect")
		}
		if r.URL.Scheme != "https" || r.URL.User != nil || len(prior) > 8 {
			return errors.New("unsafe release redirect")
		}
		return nil
	}}
	const api = "https://api.github.com/repos/" + repository + "/releases/latest"
	res, err := get(ctx, c, api)
	if err != nil {
		return err
	}
	var meta struct {
		Tag    string `json:"tag_name"`
		Assets []asset
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&meta)
	res.Body.Close()
	if err != nil {
		return err
	}
	if !versionPattern.MatchString(meta.Tag) {
		return errors.New("GitHub did not return a stable release tag")
	}
	name := "firecracker-" + meta.Tag + "-" + arch + ".tgz"
	var want string
	for _, a := range meta.Assets {
		if a.Name == name {
			want = strings.TrimPrefix(a.Digest, "sha256:")
			if want == a.Digest {
				want = ""
			}
			break
		}
	}
	decoded, err := hex.DecodeString(want)
	if err != nil || len(decoded) != sha256.Size {
		return errors.New("official archive has no published SHA-256 digest")
	}
	for _, dir := range []string{"/opt", filepath.Dir(InstallDir), InstallDir} {
		if err = secureDirectory(dir, 0755); err != nil {
			return err
		}
	}
	stage, err := os.MkdirTemp(InstallDir, meta.Tag+"-")
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stage)
		}
	}()
	archive := filepath.Join(stage, "release.tgz")
	f, err := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	url := "https://github.com/" + repository + "/releases/download/" + meta.Tag + "/" + name
	res, err = get(ctx, c, url)
	if err != nil {
		f.Close()
		return err
	}
	h := sha256.New()
	const cap = 128 << 20
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, cap+1))
	res.Body.Close()
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if n == 0 || n > cap || hex.EncodeToString(h.Sum(nil)) != strings.ToLower(want) {
		return errors.New("official archive failed SHA-256 verification")
	}
	if _, err = extractRelease(ctx, archive, stage, meta.Tag); err != nil {
		return err
	}
	if err = os.Remove(archive); err != nil {
		return err
	}
	for _, binary := range []string{"jailer", "firecracker"} {
		if err = os.Chmod(filepath.Join(stage, binary), 0755); err != nil {
			return err
		}
	}
	if err = os.Chmod(stage, 0755); err != nil {
		return err
	}
	if !upgrade {
		if _, err := os.Stat("/etc/group"); err != nil {
			return err
		}
		path, err := host.Tool("getent")
		if err != nil {
			return err
		}
		if err = exec.CommandContext(ctx, path, "group", "fbx").Run(); err != nil {
			path, err = host.Tool("groupadd")
			if err != nil {
				return err
			}
			if buf, err := exec.CommandContext(ctx, path, "--system", "fbx").CombinedOutput(); err != nil {
				return fmt.Errorf("create fbx group: %w: %s", err, buf)
			}
		}
		if err = secureDirectory("/var/tmp/fcrawimg", 0755); err != nil {
			return err
		}
		if err = os.Chmod("/var/tmp/fcrawimg", os.ModeSticky|0777); err != nil {
			return err
		}
		self, err := os.Executable()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(self)
		if err != nil {
			return err
		}
		if err = installFile(managerPath, data, 0755); err != nil {
			return err
		}
		if err = installFile(unitPath, []byte(unit), 0644); err != nil {
			return err
		}
		if msg, err := Systemctl(ctx, "daemon-reload"); err != nil {
			return fmt.Errorf("reload systemd: %w: %s", err, msg)
		}
	}
	previous, err := activateRelease(stage)
	if err != nil {
		return err
	}
	committed = true
	if previous != "" && filepath.Base(previous) == previous && previous != "." && previous != ".." && previous != "current" && previous != filepath.Base(stage) {
		return os.RemoveAll(filepath.Join(InstallDir, previous))
	}
	return nil
}

// Publish the verified directory by switching current within its parent.
func activateRelease(stage string) (string, error) {
	dir, name := filepath.Dir(stage), filepath.Base(stage)
	current := filepath.Join(dir, "current")
	previous, err := os.Readlink(current)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	link := filepath.Join(dir, ".switch-"+name)
	if err := os.Symlink(name, link); err != nil {
		return "", err
	}
	defer os.Remove(link)
	if err := os.Rename(link, current); err != nil {
		return "", err
	}
	return previous, nil
}

func secureDirectory(dir string, mode os.FileMode) error {
	if err := os.Mkdir(dir, mode); err != nil && !os.IsExist(err) {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != 0 || (st.Mode().Perm()&0022 != 0 && !(dir == "/var/tmp/fcrawimg" && st.Mode()&os.ModeSticky != 0)) {
		return fmt.Errorf("unsafe system directory %s", dir)
	}
	return nil
}

func installFile(path string, contents []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".fbx-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(contents)
	if err = errors.Join(err, f.Chmod(mode), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func get(ctx context.Context, c *http.Client, url string) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Accept", "application/vnd.github+json")
	res, err := c.Do(r)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("official release download HTTP %d", res.StatusCode)
	}
	return res, nil
}

package images

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"fbx/pkg/config"
	"fbx/pkg/digest"
	"fbx/pkg/disk"
)

const Cache = "/var/tmp/fcrawimg"

func Home() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local/share/fcimages"), err
}
func List() ([]string, error) {
	dir, err := Home()
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(filepath.Join(dir, "images"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, item := range items {
		if item.IsDir() && config.ImageName(item.Name()) {
			names = append(names, item.Name())
		}
	}
	return names, nil
}
func Create(ctx context.Context, name string, spec config.Image) error {
	if !config.ImageName(name) {
		return errors.New("expected image name:tag")
	}
	u, err := url.Parse(spec.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return errors.New("image source must be HTTPS")
	}
	home, err := Home()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "images")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	target := filepath.Join(dir, name)
	if data, err := os.ReadFile(filepath.Join(target, "source.json")); err == nil {
		var saved config.Image
		if json.Unmarshal(data, &saved) == nil && saved == spec {
			return nil
		}
		return fmt.Errorf("image %s already exists with another source", name)
	}
	source, err := download(ctx, spec)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".image-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	root := filepath.Join(stage, "rootfs.ext4")
	partitioned, err := disk.Import(ctx, source, root, 0)
	if err != nil {
		return err
	}
	if partitioned {
		if err := disk.AdaptFstab(ctx, root); err != nil {
			return err
		}
	}
	if err := disk.ExtractBoot(ctx, root, stage); err != nil {
		return err
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "source.json"), b, 0600); err != nil {
		return err
	}
	return os.Rename(stage, target)
}
func Delete(name string) error {
	if !config.ImageName(name) {
		return errors.New("expected image name:tag")
	}
	home, err := Home()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "images", name)
	if _, err = os.Stat(dir); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}
func download(ctx context.Context, spec config.Image) (string, error) {
	cache := filepath.Join(Cache, strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(cache, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(cache)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode().Perm() != 0700 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return "", errors.New("raw image cache must be private and user-owned")
	}
	key := sha256.Sum256([]byte(spec.URL + "\n" + spec.Digest))
	target := filepath.Join(cache, hex.EncodeToString(key[:])+".raw")
	var writer io.Writer = io.Discard
	var valid func() bool = func() bool { return true }
	if spec.Digest != "" {
		hash, normalized, err := digest.Parse(spec.Digest)
		if err != nil {
			return "", err
		}
		_, want, _ := strings.Cut(normalized, ":")
		writer = hash
		valid = func() bool { return hex.EncodeToString(hash.Sum(nil)) == want }
	}
	if f, err := os.Open(target); err == nil {
		_, err = io.Copy(writer, f)
		f.Close()
		if err != nil {
			return "", err
		}
		if !valid() {
			return "", errors.New("cached image digest mismatch")
		}
		return target, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
	if err != nil {
		return "", err
	}
	client := http.Client{CheckRedirect: func(r *http.Request, prev []*http.Request) error {
		if r.URL.Scheme != "https" || r.URL.User != nil || len(prev) >= 10 {
			return errors.New("invalid image redirect")
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("image download: HTTP %d", res.StatusCode)
	}
	temp, err := os.CreateTemp(cache, ".raw-")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	const limit = 32 << 30
	n, err := io.Copy(io.MultiWriter(temp, writer), io.LimitReader(res.Body, limit+1))
	if err = errors.Join(err, temp.Close()); err != nil {
		return "", err
	}
	if n == 0 || n > limit || !valid() {
		return "", errors.New("image download empty, oversized, or digest mismatch")
	}
	return target, os.Rename(temp.Name(), target)
}

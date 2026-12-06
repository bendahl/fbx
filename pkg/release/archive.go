package release

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

func extractRelease(ctx context.Context, archive, dir, version string) (string, error) {
	file, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	reader := tar.NewReader(io.LimitReader(contextReader{ctx, gz}, 256<<20))
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	required := map[string]bool{"firecracker": true, "jailer": true}
	namePattern := regexp.MustCompile(`^(firecracker|jailer)-(v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)-` + arch + `$`)
	for {
		entry, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read Firecracker archive %s: %w", archive, err)
		}
		match := namePattern.FindStringSubmatch(path.Base(entry.Name))
		if match == nil || !required[match[1]] {
			continue
		}
		if version == "" {
			version = match[2]
		}
		if version != match[2] {
			continue
		}
		name := match[1]
		if entry.Typeflag != tar.TypeReg || entry.Size <= 0 || entry.Size > 64<<20 {
			return "", fmt.Errorf("invalid archive entry %q", entry.Name)
		}
		dest := filepath.Join(dir, name)
		output, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(output, reader)
		if err = errors.Join(err, output.Close()); err != nil {
			return "", err
		}
		if err := os.Chmod(dest, 0700); err != nil {
			return "", err
		}
		delete(required, name)
	}
	if len(required) != 0 {
		missing := slices.Sorted(maps.Keys(required))
		return "", fmt.Errorf("Firecracker archive missing required files: %s", strings.Join(missing, ", "))
	}
	return version, nil
}

type contextReader struct {
	context.Context
	io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

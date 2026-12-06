package disk

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"fbx/pkg/host"
)

const sectorSize = 512

type diskRegion struct {
	offset, size int64
}

func ext4At(r io.ReaderAt, region diskRegion) bool {
	var magic [2]byte
	if region.size < 2048 {
		return false
	}
	_, err := r.ReadAt(magic[:], region.offset+1024+56)
	return err == nil && binary.LittleEndian.Uint16(magic[:]) == 0xef53
}

// rootRegion accepts standalone ext4 and standard raw disks with 512-byte sectors.
func rootRegion(r io.ReaderAt, size int64) (diskRegion, error) {
	raw := diskRegion{size: size}
	if ext4At(r, raw) {
		return raw, nil
	}
	var header [1024]byte
	if _, err := r.ReadAt(header[:], 0); err != nil {
		return diskRegion{}, fmt.Errorf("read disk header: %w", err)
	}
	if header[510] != 0x55 || header[511] != 0xaa {
		return diskRegion{}, errors.New("expected standalone ext4 or a raw GPT/MBR disk")
	}

	var best diskRegion
	consider := func(start, count uint64) {
		sectors := uint64(size / sectorSize)
		if start == 0 || start >= sectors || count == 0 || count > sectors-start {
			return
		}
		candidate := diskRegion{int64(start) * sectorSize, int64(count) * sectorSize}
		if candidate.size > best.size && ext4At(r, candidate) {
			best = candidate
		}
	}
	le := binary.LittleEndian
	if string(header[512:520]) == "EFI PART" {
		gpt := header[512:]
		table := le.Uint64(gpt[72:80])
		entries, width := le.Uint32(gpt[80:84]), le.Uint32(gpt[84:88])
		tableSize := uint64(entries) * uint64(width)
		if table < 2 || table >= uint64(size/sectorSize) || entries == 0 || width < 128 ||
			width%8 != 0 || tableSize > 4<<20 || tableSize > uint64(size-int64(table)*sectorSize) {
			return diskRegion{}, errors.New("invalid GPT partition table")
		}
		data := make([]byte, tableSize)
		if _, err := r.ReadAt(data, int64(table)*sectorSize); err != nil {
			return diskRegion{}, err
		}
		var emptyType [16]byte
		for i := uint32(0); i < entries; i++ {
			p := data[i*width:][:width]
			if slices.Equal(p[:16], emptyType[:]) {
				continue
			}
			start, end := le.Uint64(p[32:40]), le.Uint64(p[40:48])
			if end >= start && end < uint64(size/sectorSize) {
				consider(start, end-start+1)
			}
		}
	} else {
		for i := 0; i < 4; i++ {
			p := header[446+i*16:][:16]
			if p[4] != 0 && p[4] != 0xee {
				consider(uint64(le.Uint32(p[8:12])), uint64(le.Uint32(p[12:16])))
			}
		}
	}
	if best.size == 0 {
		return diskRegion{}, errors.New("raw disk has no supported ext4 root partition")
	}
	return best, nil
}

func Import(ctx context.Context, source, dest string, sizeGB int64) (bool, error) {
	input, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() < 2048 || info.Size()%sectorSize != 0 {
		return false, errors.New("OS image must be a nonempty regular raw disk with a size divisible by 512")
	}
	region, err := rootRegion(input, info.Size())
	if err != nil {
		return false, fmt.Errorf("identify root filesystem: %w", err)
	}
	if region.offset == 0 {
		err = CopyAsset(ctx, source, dest, 0600)
	} else {
		output, openErr := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if openErr != nil {
			return false, openErr
		}
		_, err = io.CopyN(output, checkedReader{Context: ctx, Reader: io.NewSectionReader(input, region.offset, region.size)}, region.size)
		err = errors.Join(err, output.Close())
	}
	if err != nil {
		return false, err
	}
	if sizeGB != 0 {
		if err := resizeDisk(ctx, dest, region.size, sizeGB*1_000_000_000); err != nil {
			return false, err
		}
	}
	return region.offset != 0, nil
}

func resizeDisk(ctx context.Context, disk string, current, target int64) error {
	if target == current {
		return nil
	}
	if _, err := diskTool(ctx, "e2fsck", []string{"-f", "-p", disk}, 1); err != nil {
		return err
	}
	if target > current {
		if err := os.Truncate(disk, target); err != nil {
			return err
		}
	}
	args := []string{disk}
	if target < current {
		args = append(args, fmt.Sprintf("%dK", target/1024))
	}
	if _, err := diskTool(ctx, "resize2fs", args); err != nil {
		return err
	}
	return os.Truncate(disk, target)
}

func diskTool(ctx context.Context, name string, args []string, successCodes ...int) ([]byte, error) {
	path, err := host.Tool(name)
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, path, args...)
	command.Env = []string{"LANG=C", "LC_ALL=C"}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && slices.Contains(successCodes, exit.ExitCode())) {
		return nil, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()+"\n"+string(out)))
	}
	return out, nil
}

var kernelName = regexp.MustCompile(`^vmlinuz-([0-9][A-Za-z0-9.+_~-]*)$`)

func ExtractBoot(ctx context.Context, disk, dir string) error {
	names, err := diskTool(ctx, "debugfs", []string{"-R", "ls -p /boot", disk})
	if err != nil {
		return err
	}
	entries := map[string]bool{}
	var versions []string
	for _, line := range strings.Split(string(names), "\n") {
		fields := strings.Split(line, "/")
		if len(fields) < 7 || !strings.HasPrefix(fields[2], "100") {
			continue
		}
		entries[fields[5]] = true
		if match := kernelName.FindStringSubmatch(fields[5]); match != nil {
			versions = append(versions, match[1])
		}
	}
	// Debian's image normally contains one pair. Prefer its selected /vmlinuz
	// when available and otherwise reject ambiguity rather than boot an arbitrary pair.
	link, _ := diskTool(ctx, "debugfs", []string{"-R", "stat /vmlinuz", disk})
	for _, version := range versions {
		if strings.Contains(string(link), `"boot/vmlinuz-`+version+`"`) {
			versions = []string{version}
			break
		}
	}
	if len(versions) != 1 || !entries["initrd.img-"+versions[0]] {
		return errors.New("expected a selected /boot/vmlinuz-* and matching initrd.img-* in the OS image; alternatively configure vm.kernel")
	}
	stage, err := os.MkdirTemp(dir, ".boot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, asset := range []struct{ source, dest string }{
		{"vmlinuz-" + versions[0], "kernel"},
		{"initrd.img-" + versions[0], "initrd"},
	} {
		path, err := filepath.Abs(disk)
		if err != nil {
			return err
		}
		debugfs, err := host.Tool("debugfs")
		if err != nil {
			return err
		}
		command := exec.CommandContext(ctx, debugfs, "-R", "dump /boot/"+asset.source+" "+asset.dest, path)
		command.Dir = stage
		command.Env = []string{"LANG=C", "LC_ALL=C"}
		if out, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("extract %s: %w: %s", asset.source, err, out)
		}
		extracted := filepath.Join(stage, asset.dest)
		if asset.dest == "kernel" {
			if err := checkGuestKernel(extracted); err != nil {
				return err
			}
		}
		if err := CopyAsset(ctx, extracted, filepath.Join(dir, asset.dest), 0444); err != nil {
			return fmt.Errorf("stage %s: %w", asset.source, err)
		}
	}
	return nil
}

func checkGuestKernel(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var header [0x206]byte
	if _, err := io.ReadFull(file, header[:]); err != nil {
		return err
	}
	if runtime.GOARCH == "amd64" && string(header[0x202:]) == "HdrS" ||
		runtime.GOARCH == "arm64" && string(header[0x38:0x3c]) == "ARM\x64" && string(header[:2]) == "MZ" {
		return nil
	}
	return fmt.Errorf("extracted kernel is not a supported boot image for %s; configure vm.kernel with a Firecracker-compatible kernel", runtime.GOARCH)
}

// The extracted filesystem keeps its UUID but has no original EFI or swap partitions.
func AdaptFstab(ctx context.Context, disk string) error {
	content, err := diskTool(ctx, "debugfs", []string{"-R", "cat /etc/fstab", disk})
	if err != nil {
		return err
	}
	var lines []string
	changed := false
	for _, line := range strings.Split(string(content), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 && !strings.HasPrefix(fields[0], "#") {
			switch {
			case fields[1] == "/":
				fields[0] = "/dev/vda"
				line = strings.Join(fields, "\t")
				changed = true
			case fields[1] == "/boot/efi", fields[1] == "/efi":
				changed = true
				continue
			case fields[2] == "swap" && !strings.HasPrefix(fields[0], "/swap"):
				changed = true
				continue
			}
		}
		lines = append(lines, line)
	}
	if !changed {
		return nil
	}

	stage, err := os.MkdirTemp(filepath.Dir(disk), ".fstab-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := os.WriteFile(filepath.Join(stage, "fstab"), []byte(strings.Join(lines, "\n")), 0644); err != nil {
		return err
	}
	batch := "rm /etc/fstab\nwrite fstab /etc/fstab\nset_inode_field /etc/fstab mode 0100644\n"
	if err := os.WriteFile(filepath.Join(stage, "commands"), []byte(batch), 0600); err != nil {
		return err
	}
	tool, err := host.Tool("debugfs")
	if err != nil {
		return err
	}
	disk, err = filepath.Abs(disk)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, tool, "-w", "-f", "commands", disk)
	cmd.Dir = stage
	cmd.Env = []string{"LANG=C", "LC_ALL=C"}
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("update guest fstab: %w: %s", err, output)
	}
	actual, err := diskTool(ctx, "debugfs", []string{"-R", "cat /etc/fstab", disk})
	if err != nil {
		return err
	}
	if string(actual) != strings.Join(lines, "\n") {
		return errors.New("debugfs did not persist updated guest fstab")
	}
	return nil
}

package disk

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestRootRegion(t *testing.T) {
	const sectors = 64
	const start = 8
	const end = 47
	le := binary.LittleEndian
	for _, label := range []string{"ext4", "mbr", "gpt", "invalid gpt"} {
		t.Run(label, func(t *testing.T) {
			data := make([]byte, sectors*sectorSize)
			want := diskRegion{size: int64(len(data))}
			if label != "ext4" {
				data[510], data[511] = 0x55, 0xaa
				want = diskRegion{offset: start * sectorSize, size: (end - start + 1) * sectorSize}
			}
			switch label {
			case "mbr":
				data[450] = 0x83
				le.PutUint32(data[454:], start)
				le.PutUint32(data[458:], end-start+1)
			case "gpt", "invalid gpt":
				copy(data[512:], "EFI PART")
				le.PutUint64(data[512+72:], 2)
				le.PutUint32(data[512+80:], 4)
				le.PutUint32(data[512+84:], 128)
				data[1024] = 1
				le.PutUint64(data[1024+32:], start)
				le.PutUint64(data[1024+40:], end)
				if label == "invalid gpt" {
					le.PutUint32(data[512+80:], ^uint32(0))
					le.PutUint32(data[512+84:], ^uint32(7))
				}
			}
			le.PutUint16(data[want.offset+1080:], 0xef53)
			got, err := rootRegion(bytes.NewReader(data), int64(len(data)))
			if label == "invalid gpt" {
				if err == nil {
					t.Fatal("accepted an oversized partition table")
				}
				return
			}
			if err != nil || got != want {
				t.Fatalf("rootRegion = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestExt4DetectionFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		size int64
	}{
		{"small region", make([]byte, 2048), 2047},
		{"wrong signature", make([]byte, 2048), 2048},
		{"short signature read", make([]byte, 1081), 2048},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ext4At(bytes.NewReader(tc.data), diskRegion{size: tc.size}) {
				t.Fatal("accepted an invalid filesystem signature")
			}
		})
	}
	if ext4At(failingReaderAt{err: errors.New("fixture read failure")}, diskRegion{size: 2048}) {
		t.Fatal("accepted a failed signature read")
	}
}

func TestRootRegionSelection(t *testing.T) {
	for _, gpt := range []bool{false, true} {
		t.Run(fmt.Sprintf("gpt=%t", gpt), func(t *testing.T) {
			data := partitionDisk(gpt)
			putPartition(data, gpt, 0, 8, 8, true)
			putPartition(data, gpt, 1, 24, 16, true)
			putPartition(data, gpt, 2, 40, 24, false)
			want := diskRegion{offset: 24 * 512, size: 16 * 512}
			got, err := rootRegion(bytes.NewReader(data), int64(len(data)))
			if err != nil || got != want {
				t.Fatalf("rootRegion = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestRootRegionPartitionBounds(t *testing.T) {
	for _, gpt := range []bool{false, true} {
		for _, tc := range []struct {
			name         string
			start, count uint64
			valid        bool
		}{
			{"zero start", 0, 8, false},
			{"zero count", 8, 0, false},
			{"start at end", 64, 8, false},
			{"beyond end", 60, 8, false},
			{"exact end", 48, 16, true},
		} {
			t.Run(fmt.Sprintf("gpt=%t/%s", gpt, tc.name), func(t *testing.T) {
				data := partitionDisk(gpt)
				putPartition(data, gpt, 0, tc.start, tc.count, true)
				got, err := rootRegion(bytes.NewReader(data), int64(len(data)))
				if tc.valid {
					want := diskRegion{offset: 48 * 512, size: 16 * 512}
					if err != nil || got != want {
						t.Fatalf("rootRegion = %+v, %v; want %+v", got, err, want)
					}
				} else if err == nil {
					t.Fatal("accepted an out-of-bounds partition")
				}
			})
		}
	}
}

func TestRootRegionIgnoresUnusedPartitions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		gpt      bool
		typeByte byte
	}{
		{"unused MBR", false, 0},
		{"protective MBR", false, 0xee},
		{"unused GPT", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := partitionDisk(tc.gpt)
			putPartition(data, tc.gpt, 0, 8, 40, true)
			if tc.gpt {
				data[1024] = tc.typeByte
			} else {
				data[450] = tc.typeByte
			}
			if _, err := rootRegion(bytes.NewReader(data), int64(len(data))); err == nil {
				t.Fatal("selected an unused or protective partition")
			}
		})
	}
}

func TestRootRegionInvalidGPT(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func([]byte)
	}{
		{"table before sector two", func(b []byte) { binary.LittleEndian.PutUint64(b[584:], 1) }},
		{"table outside disk", func(b []byte) { binary.LittleEndian.PutUint64(b[584:], 64) }},
		{"zero entries", func(b []byte) { binary.LittleEndian.PutUint32(b[592:], 0) }},
		{"small entry", func(b []byte) { binary.LittleEndian.PutUint32(b[596:], 120) }},
		{"unaligned entry", func(b []byte) { binary.LittleEndian.PutUint32(b[596:], 129) }},
		{"table beyond disk", func(b []byte) { binary.LittleEndian.PutUint32(b[592:], 256) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := partitionDisk(true)
			tc.mutate(data)
			if _, err := rootRegion(bytes.NewReader(data), int64(len(data))); err == nil || !strings.Contains(err.Error(), "GPT") {
				t.Fatalf("rootRegion error = %v, want invalid GPT", err)
			}
		})
	}
	t.Run("reversed partition bounds", func(t *testing.T) {
		data := partitionDisk(true)
		putPartition(data, true, 0, 8, 40, true)
		binary.LittleEndian.PutUint64(data[1024+40:], 7)
		if _, err := rootRegion(bytes.NewReader(data), int64(len(data))); err == nil {
			t.Fatal("accepted reversed GPT partition bounds")
		}
	})
}

func TestRootRegionReadErrors(t *testing.T) {
	sentinel := errors.New("fixture read failure")
	if _, err := rootRegion(failingReaderAt{err: sentinel}, 32768); !errors.Is(err, sentinel) {
		t.Fatalf("header read error = %v, want sentinel", err)
	}
	data := partitionDisk(true)
	if _, err := rootRegion(bytes.NewReader(data[:1024]), int64(len(data))); !errors.Is(err, io.EOF) {
		t.Fatalf("table read error = %v, want EOF", err)
	}
	if _, err := rootRegion(bytes.NewReader(make([]byte, 2048)), 2048); err == nil {
		t.Fatal("accepted a disk without an MBR or ext4 signature")
	}
}

func TestImportContents(t *testing.T) {
	for _, format := range []string{"ext4", "mbr", "gpt"} {
		t.Run(format, func(t *testing.T) {
			data := make([]byte, 4096)
			want := data
			partitioned := format != "ext4"
			if partitioned {
				data = partitionDisk(format == "gpt")
				putPartition(data, format == "gpt", 0, 8, 16, true)
				want = data[4096:12288]
			} else {
				binary.LittleEndian.PutUint16(data[1080:], 0xef53)
			}
			want[0], want[len(want)-1] = 17, 29
			source := writeDiskFixture(t, "source.raw", data)
			dest := filepath.Join(t.TempDir(), "rootfs.ext4")
			got, err := Import(t.Context(), source, dest, 0)
			if err != nil || got != partitioned {
				t.Fatalf("Import = %t, %v; want partitioned=%t", got, err, partitioned)
			}
			if actual, err := os.ReadFile(dest); err != nil || !bytes.Equal(actual, want) {
				t.Fatalf("imported content differs: %v", err)
			}
			if actual, err := os.ReadFile(source); err != nil || !bytes.Equal(actual, data) {
				t.Fatalf("Import changed the source: %v", err)
			}
			info, err := os.Stat(dest)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("destination permissions: %v, %v", info, err)
			}
			if _, err := Import(t.Context(), source, dest, 0); !errors.Is(err, os.ErrExist) {
				t.Fatalf("existing destination error = %v, want ErrExist", err)
			}
			if actual, err := os.ReadFile(dest); err != nil || !bytes.Equal(actual, want) {
				t.Fatal("retry changed the existing destination")
			}
		})
	}
}

func TestImportRejectsInvalidSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"empty", 0}, {"too small", 1024}, {"unaligned", 2049}, {"not a filesystem", 2048},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := writeDiskFixture(t, "source.raw", make([]byte, tc.size))
			dest := filepath.Join(t.TempDir(), "out")
			if _, err := Import(t.Context(), source, dest, 0); err == nil {
				t.Fatal("accepted invalid source")
			}
			if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid source created a destination")
			}
		})
	}
	for _, source := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		if _, err := Import(t.Context(), source, filepath.Join(t.TempDir(), "out"), 0); err == nil {
			t.Fatal("accepted a directory or missing source")
		}
	}
}

func TestImportCopyFailures(t *testing.T) {
	for _, partitioned := range []bool{false, true} {
		t.Run(fmt.Sprint(partitioned), func(t *testing.T) {
			data := partitionDisk(false)
			if partitioned {
				putPartition(data, false, 0, 8, 16, true)
			} else {
				binary.LittleEndian.PutUint16(data[1080:], 0xef53)
			}
			source := writeDiskFixture(t, "source.raw", data)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := Import(ctx, source, filepath.Join(t.TempDir(), "out"), 0); !errors.Is(err, context.Canceled) {
				t.Fatalf("copy error = %v, want cancellation", err)
			}
			if _, err := Import(t.Context(), source, filepath.Join(t.TempDir(), "missing", "out"), 0); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("destination error = %v, want ErrNotExist", err)
			}
		})
	}
}

func TestResizeOrdering(t *testing.T) {
	for _, target := range []int64{4096, 8192, 16384} {
		t.Run(fmt.Sprint(target), func(t *testing.T) {
			disk := writeDiskFixture(t, "disk", make([]byte, 8192))
			var calls []diskCommand
			d := diskOperations{run: func(_ context.Context, cmd diskCommand) ([]byte, error) {
				calls = append(calls, cmd)
				info, err := os.Stat(disk)
				if err != nil {
					t.Fatal(err)
				}
				want := int64(8192)
				if cmd.tool == "resize2fs" && target > want {
					want = target
				}
				if info.Size() != want {
					t.Errorf("size at %s = %d, want %d", cmd.tool, info.Size(), want)
				}
				return nil, nil
			}}
			if err := d.resizeDisk(t.Context(), disk, 8192, target); err != nil {
				t.Fatal(err)
			}
			var want []diskCommand
			if target != 8192 {
				args := []string{disk}
				if target < 8192 {
					args = append(args, "4K")
				}
				want = []diskCommand{
					{tool: "e2fsck", args: []string{"-f", "-p", disk}, successCodes: []int{1}},
					{tool: "resize2fs", args: args},
				}
			}
			if !reflect.DeepEqual(calls, want) {
				t.Errorf("commands = %+v, want %+v", calls, want)
			}
			if info, err := os.Stat(disk); err != nil || info.Size() != target {
				t.Fatalf("final size: %v, %v", info, err)
			}
		})
	}
}

func TestResizeFailures(t *testing.T) {
	for _, failTool := range []string{"e2fsck", "resize2fs"} {
		t.Run(failTool, func(t *testing.T) {
			disk := writeDiskFixture(t, "disk", make([]byte, 8192))
			sentinel := errors.New("fixture failure")
			calls := 0
			d := diskOperations{run: func(_ context.Context, cmd diskCommand) ([]byte, error) {
				calls++
				if cmd.tool == failTool {
					return nil, sentinel
				}
				return nil, nil
			}}
			if err := d.resizeDisk(t.Context(), disk, 8192, 4096); !errors.Is(err, sentinel) {
				t.Fatalf("resize error = %v", err)
			}
			wantCalls := 1
			if failTool == "resize2fs" {
				wantCalls = 2
			}
			if calls != wantCalls {
				t.Fatalf("calls = %d, want %d", calls, wantCalls)
			}
			if info, err := os.Stat(disk); err != nil || info.Size() != 8192 {
				t.Fatal("failed shrink truncated the disk")
			}
		})
	}
	for _, target := range []int64{4096, 16384} {
		t.Run(fmt.Sprintf("truncate failure/%d", target), func(t *testing.T) {
			d := diskOperations{run: func(context.Context, diskCommand) ([]byte, error) { return nil, nil }}
			if err := d.resizeDisk(t.Context(), filepath.Join(t.TempDir(), "missing"), 8192, target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("truncate error = %v", err)
			}
		})
	}
}

func TestImportResizeFailure(t *testing.T) {
	data := make([]byte, 4096)
	binary.LittleEndian.PutUint16(data[1080:], 0xef53)
	source := writeDiskFixture(t, "source.raw", data)
	dest := filepath.Join(t.TempDir(), "out")
	sentinel := errors.New("fixture check failure")
	d := diskOperations{run: func(_ context.Context, cmd diskCommand) ([]byte, error) {
		if cmd.tool != "e2fsck" {
			t.Fatalf("unexpected command %+v", cmd)
		}
		return nil, sentinel
	}}
	if _, err := d.importDisk(t.Context(), source, dest, 1); !errors.Is(err, sentinel) {
		t.Fatalf("Import resize error = %v", err)
	}
	// Imports use caller-owned staging directories; failure does not imply rollback.
	if actual, err := os.ReadFile(dest); err != nil || !bytes.Equal(actual, data) {
		t.Fatal("failed pre-resize check changed the copied data")
	}
}

func TestImportResizeSizeUnits(t *testing.T) {
	data := make([]byte, 4096)
	binary.LittleEndian.PutUint16(data[1080:], 0xef53)
	source := writeDiskFixture(t, "source.raw", data)
	dest := filepath.Join(t.TempDir(), "out")
	var calls []string
	d := diskOperations{run: func(_ context.Context, cmd diskCommand) ([]byte, error) {
		calls = append(calls, cmd.tool)
		if cmd.tool == "resize2fs" {
			info, err := os.Stat(dest)
			if err != nil || info.Size() != 1_000_000_000 {
				t.Fatalf("resize target size: %v, %v", info, err)
			}
		}
		return nil, nil
	}}
	// Growth uses a sparse file: the test writes only the small source fixture.
	if partitioned, err := d.importDisk(t.Context(), source, dest, 1); err != nil || partitioned {
		t.Fatalf("Import = %t, %v", partitioned, err)
	}
	if !reflect.DeepEqual(calls, []string{"e2fsck", "resize2fs"}) {
		t.Fatalf("resize calls = %v", calls)
	}
	if info, err := os.Stat(dest); err != nil || info.Size() != 1_000_000_000 {
		t.Fatalf("final imported size: %v, %v", info, err)
	}
}

func TestCheckGuestKernel(t *testing.T) {
	missingMZ := guestKernelHeader("arm64")
	copy(missingMZ[:2], "xx")
	missingARM := make([]byte, 0x206)
	copy(missingARM[:2], "MZ")
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"amd64", guestKernelHeader("amd64"), runtime.GOARCH == "amd64"},
		{"arm64", guestKernelHeader("arm64"), runtime.GOARCH == "arm64"},
		{"arm64 missing MZ", missingMZ, false},
		{"arm64 missing ARM marker", missingARM, false},
		{"wrong magic", make([]byte, 0x206), false},
		{"truncated", make([]byte, 0x205), false},
		{"empty", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeDiskFixture(t, "kernel", tc.data)
			if err := checkGuestKernel(path); (err == nil) != tc.valid {
				t.Fatalf("kernel valid=%t, want %t: %v", err == nil, tc.valid, err)
			}
		})
	}
	if err := checkGuestKernel(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("kernel open error = %v", err)
	}
}

func TestExtractBootSelection(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("no supported kernel format for this architecture")
	}
	pair := bootListing("vmlinuz-6.1", "initrd.img-6.1")
	for _, tc := range []struct {
		name, listing, link, version string
		statErr                      error
	}{
		{"single pair", pair, "", "6.1", nil},
		{"stat failure falls back", pair, "", "6.1", errors.New("fixture missing link")},
		{"selected pair", pair + bootListing("vmlinuz-6.2", "initrd.img-6.2"), `Fast link dest: "boot/vmlinuz-6.2"`, "6.2", nil},
		{"ignore nonregular and invalid names", pair + "malformed\n/1/120777/0/0/vmlinuz-9.9/1/\n" + bootListing("vmlinuz-invalid"), "", "6.1", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			sim := &bootSimulator{t: t, listing: tc.listing, link: tc.link, statErr: tc.statErr, kernel: guestKernelHeader(runtime.GOARCH)}
			d := diskOperations{run: sim.run}
			if err := d.extractBoot(t.Context(), "/fixture/os.raw", out); err != nil {
				t.Fatal(err)
			}
			for _, asset := range []struct {
				name, source string
				content      []byte
			}{
				{"kernel", "vmlinuz-" + tc.version, sim.kernel}, {"initrd", "initrd.img-" + tc.version, []byte("fixture initramfs")},
			} {
				if data, err := os.ReadFile(filepath.Join(out, asset.name)); err != nil || !bytes.Equal(data, asset.content) {
					t.Fatalf("%s content: %v", asset.name, err)
				}
				info, err := os.Stat(filepath.Join(out, asset.name))
				if err != nil || info.Mode().Perm() != 0444 {
					t.Fatalf("%s permissions: %v, %v", asset.name, info, err)
				}
				found := false
				for _, cmd := range sim.calls {
					if cmd.args[1] == "dump /boot/"+asset.source+" "+asset.name {
						found = true
					}
				}
				if !found {
					t.Errorf("did not extract selected asset %s", asset.source)
				}
			}
			assertNoStages(t, out, ".boot-")
		})
	}
}

func TestExtractBootRejectsMissingOrAmbiguousPairs(t *testing.T) {
	for _, tc := range []struct{ name, listing string }{
		{"empty", ""},
		{"missing initrd", bootListing("vmlinuz-6.1")},
		{"mismatched initrd", bootListing("vmlinuz-6.1", "initrd.img-6.2")},
		{"ambiguous kernels", bootListing("vmlinuz-6.1", "initrd.img-6.1", "vmlinuz-6.2", "initrd.img-6.2")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			sim := &bootSimulator{t: t, listing: tc.listing}
			err := (diskOperations{run: sim.run}).extractBoot(t.Context(), "/fixture/os.raw", out)
			if err == nil || !strings.Contains(err.Error(), "matching initrd") {
				t.Fatalf("selection error = %v", err)
			}
			if len(sim.calls) != 2 {
				t.Fatalf("selection failure issued %d commands, want two reads", len(sim.calls))
			}
			assertNoStages(t, out, ".boot-")
		})
	}
}

func TestExtractBootFailures(t *testing.T) {
	for _, failure := range []string{"listing", "kernel dump", "initrd dump", "invalid kernel", "missing initrd output", "existing kernel", "missing destination", "canceled"} {
		t.Run(failure, func(t *testing.T) {
			out := t.TempDir()
			sim := &bootSimulator{t: t, listing: bootListing("vmlinuz-6.1", "initrd.img-6.1"), kernel: guestKernelHeader(runtime.GOARCH)}
			sentinel := errors.New("fixture command failure")
			var failCommand string
			switch failure {
			case "listing":
				failCommand = "ls -p /boot"
			case "kernel dump":
				failCommand = "dump /boot/vmlinuz-6.1 kernel"
			case "initrd dump":
				failCommand = "dump /boot/initrd.img-6.1 initrd"
			case "invalid kernel":
				sim.kernel = make([]byte, 0x206)
			case "missing initrd output":
				sim.omitInitrd = true
			case "existing kernel":
				if err := os.WriteFile(filepath.Join(out, "kernel"), []byte("existing fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing destination":
				out = filepath.Join(out, "missing")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if failure == "canceled" {
				cancel()
			}
			d := diskOperations{run: func(ctx context.Context, cmd diskCommand) ([]byte, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if cmd.args[1] == failCommand {
					return nil, sentinel
				}
				return sim.run(ctx, cmd)
			}}
			err := d.extractBoot(ctx, "/fixture/os.raw", out)
			if err == nil {
				t.Fatal("accepted failed boot extraction")
			}
			if failCommand != "" && !errors.Is(err, sentinel) {
				t.Fatalf("lost command failure: %v", err)
			}
			if failure == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation: %v", err)
			}
			if failure == "existing kernel" {
				if data, err := os.ReadFile(filepath.Join(out, "kernel")); err != nil || string(data) != "existing fixture" {
					t.Fatal("changed existing kernel")
				}
			}
			if failure != "missing destination" {
				assertNoStages(t, out, ".boot-")
			}
		})
	}
}

func TestAdaptFstab(t *testing.T) {
	const input = "# fixture comment\n\nmalformed\nUUID=fixture / ext4 defaults 0 1\nUUID=efi /boot/efi vfat defaults 0 2\nUUID=efi2 /efi vfat defaults 0 2\nUUID=swap none swap sw 0 0\n/swapfile none swap sw 0 0\nUUID=data /data ext4 defaults 0 2\n"
	const want = "# fixture comment\n\nmalformed\n/dev/vda\t/\text4\tdefaults\t0\t1\n/swapfile none swap sw 0 0\nUUID=data /data ext4 defaults 0 2\n"
	disk := filepath.Join(t.TempDir(), "os.raw")
	sim := &fstabSimulator{t: t, content: input}
	if err := (diskOperations{run: sim.run}).adaptFstab(t.Context(), disk); err != nil {
		t.Fatal(err)
	}
	if sim.content != want {
		t.Errorf("fstab = %q, want %q", sim.content, want)
	}
	if sim.calls != 3 {
		t.Fatalf("calls = %d, want read/write/verify", sim.calls)
	}
	assertNoStages(t, filepath.Dir(disk), ".fstab-")
}

func TestAdaptFstabUnchanged(t *testing.T) {
	content := "# fixture comment\n\nmalformed\n/swapfile none swap sw 0 0\nUUID=data /data ext4 defaults 0 2\n"
	sim := &fstabSimulator{t: t, content: content}
	disk := filepath.Join(t.TempDir(), "os.raw")
	if err := (diskOperations{run: sim.run}).adaptFstab(t.Context(), disk); err != nil {
		t.Fatal(err)
	}
	if sim.calls != 1 || sim.content != content {
		t.Fatal("unchanged fstab was rewritten")
	}
	assertNoStages(t, filepath.Dir(disk), ".fstab-")
}

func TestAdaptFstabFailures(t *testing.T) {
	for _, failure := range []string{"initial read", "write", "verification read", "verification mismatch", "missing parent"} {
		t.Run(failure, func(t *testing.T) {
			disk := filepath.Join(t.TempDir(), "os.raw")
			sim := &fstabSimulator{t: t, content: "UUID=fixture / ext4 defaults 0 1\n"}
			sentinel := errors.New("fixture command failure")
			failAt := map[string]int{"initial read": 1, "write": 2, "verification read": 3}[failure]
			if failure == "missing parent" {
				disk = filepath.Join(t.TempDir(), "missing", "os.raw")
			}
			calls := 0
			d := diskOperations{run: func(ctx context.Context, cmd diskCommand) ([]byte, error) {
				calls++
				if calls == failAt {
					return nil, sentinel
				}
				if calls == 3 && failure == "verification mismatch" {
					return []byte("stale fixture"), nil
				}
				return sim.run(ctx, cmd)
			}}
			err := d.adaptFstab(t.Context(), disk)
			if err == nil {
				t.Fatal("accepted failed fstab adaptation")
			}
			if failAt != 0 && (!errors.Is(err, sentinel) || calls != failAt) {
				t.Fatalf("did not stop at failing command: %d calls, %v", calls, err)
			}
			if failure == "verification mismatch" && !strings.Contains(err.Error(), "persist") {
				t.Fatalf("verification error = %v", err)
			}
			if failure != "missing parent" {
				assertNoStages(t, filepath.Dir(disk), ".fstab-")
			}
		})
	}
}

type bootSimulator struct {
	t             *testing.T
	listing, link string
	statErr       error
	kernel        []byte
	omitInitrd    bool
	calls         []diskCommand
}

func (s *bootSimulator) run(_ context.Context, cmd diskCommand) ([]byte, error) {
	s.t.Helper()
	s.calls = append(s.calls, cmd)
	if cmd.tool != "debugfs" || len(cmd.args) != 3 || cmd.args[0] != "-R" {
		s.t.Fatalf("unexpected boot command %+v", cmd)
	}
	switch cmd.args[1] {
	case "ls -p /boot":
		return []byte(s.listing), nil
	case "stat /vmlinuz":
		return []byte(s.link), s.statErr
	}
	fields := strings.Fields(cmd.args[1])
	if len(fields) != 3 || fields[0] != "dump" || !filepath.IsAbs(cmd.args[2]) || !strings.HasPrefix(filepath.Base(cmd.dir), ".boot-") {
		s.t.Fatalf("unexpected dump command %+v", cmd)
	}
	var data []byte
	switch fields[2] {
	case "kernel":
		data = s.kernel
	case "initrd":
		if s.omitInitrd {
			return nil, nil
		}
		data = []byte("fixture initramfs")
	default:
		s.t.Fatalf("unexpected dump destination %q", fields[2])
	}
	return nil, os.WriteFile(filepath.Join(cmd.dir, fields[2]), data, 0600)
}

type fstabSimulator struct {
	t       *testing.T
	content string
	calls   int
}

func (s *fstabSimulator) run(_ context.Context, cmd diskCommand) ([]byte, error) {
	s.t.Helper()
	s.calls++
	if cmd.tool != "debugfs" {
		s.t.Fatalf("unexpected fstab tool %+v", cmd)
	}
	if len(cmd.args) == 3 && cmd.args[0] == "-R" && cmd.args[1] == "cat /etc/fstab" {
		return []byte(s.content), nil
	}
	if len(cmd.args) != 4 || !reflect.DeepEqual(cmd.args[:3], []string{"-w", "-f", "commands"}) || !filepath.IsAbs(cmd.args[3]) || !strings.HasPrefix(filepath.Base(cmd.dir), ".fstab-") {
		s.t.Fatalf("unexpected fstab update %+v", cmd)
	}
	batch, err := os.ReadFile(filepath.Join(cmd.dir, "commands"))
	if err != nil {
		s.t.Fatal(err)
	}
	for _, instruction := range []string{"rm /etc/fstab", "write fstab /etc/fstab", "set_inode_field /etc/fstab mode 0100644"} {
		if !strings.Contains(string(batch), instruction) {
			s.t.Errorf("batch lacks %q", instruction)
		}
	}
	content, err := os.ReadFile(filepath.Join(cmd.dir, "fstab"))
	if err != nil {
		s.t.Fatal(err)
	}
	s.content = string(content)
	return nil, nil
}

func bootListing(names ...string) string {
	var out strings.Builder
	for _, name := range names {
		fmt.Fprintf(&out, "/12/100644/0/0/%s/1/\n", name)
	}
	return out.String()
}

func assertNoStages(t *testing.T, dir, prefix string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			t.Errorf("temporary staging directory remains: %s", entry.Name())
		}
	}
}

type failingReaderAt struct{ err error }

func (r failingReaderAt) ReadAt([]byte, int64) (int, error) { return 0, r.err }

func partitionDisk(gpt bool) []byte {
	data := make([]byte, 64*512)
	data[510], data[511] = 0x55, 0xaa
	if gpt {
		copy(data[512:], "EFI PART")
		binary.LittleEndian.PutUint64(data[584:], 2)
		binary.LittleEndian.PutUint32(data[592:], 4)
		binary.LittleEndian.PutUint32(data[596:], 128)
	}
	return data
}

func putPartition(data []byte, gpt bool, index int, start, count uint64, ext4 bool) {
	if gpt {
		entry := data[1024+index*128:]
		entry[0] = 1
		binary.LittleEndian.PutUint64(entry[32:], start)
		binary.LittleEndian.PutUint64(entry[40:], start+count-1)
	} else {
		entry := data[446+index*16:]
		entry[4] = 0x83
		binary.LittleEndian.PutUint32(entry[8:], uint32(start))
		binary.LittleEndian.PutUint32(entry[12:], uint32(count))
	}
	if ext4 && start > 0 && start*512+1082 <= uint64(len(data)) {
		binary.LittleEndian.PutUint16(data[start*512+1080:], 0xef53)
	}
}

func writeDiskFixture(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func guestKernelHeader(arch string) []byte {
	header := make([]byte, 0x206)
	if arch == "amd64" {
		copy(header[0x202:], "HdrS")
	}
	if arch == "arm64" {
		copy(header[:2], "MZ")
		copy(header[0x38:], "ARM\x64")
	}
	return header
}

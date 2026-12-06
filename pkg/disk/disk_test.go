package disk

import (
	"bytes"
	"encoding/binary"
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

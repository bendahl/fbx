package config_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/config"
)

func TestName(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		{"one character", "a", true},
		{"leading digit", "1vm", true},
		{"internal punctuation", "dev_vm-1", true},
		{"maximum length", strings.Repeat("a", 48), true},
		{"empty", "", false},
		{"too long", strings.Repeat("a", 49), false},
		{"leading hyphen", "-vm", false},
		{"leading underscore", "_vm", false},
		{"uppercase", "VM", false},
		{"leading space", " vm", false},
		{"internal space", "my vm", false},
		{"trailing newline", "vm\n", false},
		{"dot", "vm.one", false},
		{"path separator", "vm/one", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := config.Name(tc.value); got != tc.want {
				t.Errorf("Name(%q) = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}

func TestImageName(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		{"minimal", "a:1", true},
		{"tag punctuation", "dev_image-1:v1.2_rc-3", true},
		{"maximum name", strings.Repeat("a", 48) + ":tag", true},
		{"maximum tag", "image:" + strings.Repeat("a", 48), true},
		{"empty", "", false},
		{"missing tag", "image", false},
		{"empty name", ":tag", false},
		{"empty tag", "image:", false},
		{"extra colon", "image:tag:extra", false},
		{"long name", strings.Repeat("a", 49) + ":tag", false},
		{"long tag", "image:" + strings.Repeat("a", 49), false},
		{"dot in name", "my.image:tag", false},
		{"leading name punctuation", "_image:tag", false},
		{"leading tag dot", "image:.tag", false},
		{"leading tag hyphen", "image:-tag", false},
		{"leading tag underscore", "image:_tag", false},
		{"uppercase name", "Image:tag", false},
		{"uppercase tag", "image:Tag", false},
		{"whitespace", "image:ta g", false},
		{"trailing newline", "image:tag\n", false},
		{"path separator", "image:tag/one", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := config.ImageName(tc.value); got != tc.want {
				t.Errorf("ImageName(%q) = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}

func TestVMDefaults(t *testing.T) {
	for _, tc := range []struct {
		name        string
		input, want config.VM
	}{
		{
			name: "empty",
			want: config.VM{CPU: 2, Mem: 512, Network: "default", User: "sandbox"},
		},
		{
			name:  "missing CPU and user",
			input: config.VM{Mem: 1024, Network: "dev"},
			want:  config.VM{CPU: 2, Mem: 1024, Network: "dev", User: "sandbox"},
		},
		{
			name:  "missing memory and network",
			input: config.VM{CPU: 4, User: "guest"},
			want:  config.VM{CPU: 4, Mem: 512, Network: "default", User: "guest"},
		},
		{
			name:  "ordered taskfiles",
			input: config.VM{TaskFiles: []string{"z.yaml", "a.yaml", "z.yaml"}},
			want:  config.VM{CPU: 2, Mem: 512, Network: "default", User: "sandbox", TaskFiles: []string{"z.yaml", "a.yaml", "z.yaml"}},
		},
		{
			name:  "explicit values and unrelated fields",
			input: config.VM{Image: "image:1", Network: "dev", IP: "192.0.2.2", CPU: 4, Mem: 1024, Disk: 8, User: "guest", Password: "password-placeholder", SSHKey: "public-key-placeholder"},
			want:  config.VM{Image: "image:1", Network: "dev", IP: "192.0.2.2", CPU: 4, Mem: 1024, Disk: 8, User: "guest", Password: "password-placeholder", SSHKey: "public-key-placeholder"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.input
			got.Defaults()
			if !reflect.DeepEqual(got, tc.want) {
				t.Error("Defaults did not produce the expected VM fields")
			}
			got.Defaults()
			if !reflect.DeepEqual(got, tc.want) {
				t.Error("applying Defaults again changed the VM")
			}
		})
	}
}

func TestVMDefaultsPreservesInvalidResources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*config.VM)
	}{
		{"CPU", func(v *config.VM) { v.CPU = -1 }},
		{"memory", func(v *config.VM) { v.Mem = -1 }},
		{"disk", func(v *config.VM) { v.Disk = -1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := validVM()
			tc.change(&v)
			before := v
			v.Defaults()
			if !reflect.DeepEqual(v, before) {
				t.Error("Defaults replaced an explicit invalid resource value")
			}
			checkVMValidation(t, v, "resources")
		})
	}
}

func TestVMValidateResources(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cpu, mem int
		disk     int64
		invalid  bool
	}{
		{"minimum CPU", 1, 512, 8, false},
		{"maximum CPU", 32, 512, 8, false},
		{"CPU below minimum", 0, 512, 8, true},
		{"CPU above maximum", 33, 512, 8, true},
		{"minimum memory", 2, 128, 8, false},
		{"maximum memory", 2, 1048576, 8, false},
		{"memory below minimum", 2, 127, 8, true},
		{"memory above maximum", 2, 1048577, 8, true},
		{"minimum disk", 2, 512, 0, false},
		{"maximum disk", 2, 512, 16384, false},
		{"disk below minimum", 2, 512, -1, true},
		{"disk above maximum", 2, 512, 16385, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := validVM()
			v.CPU, v.Mem, v.Disk = tc.cpu, tc.mem, tc.disk
			var hint string
			if tc.invalid {
				hint = "resources"
			}
			checkVMValidation(t, v, hint)
		})
	}
}

func TestVMValidateReferences(t *testing.T) {
	for _, tc := range []struct {
		name           string
		image, network string
	}{
		{"missing image", "", "dev"},
		{"invalid image", "untagged", "dev"},
		{"missing network", "image:1", ""},
		{"invalid network", "image:1", "../dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := validVM()
			v.Image, v.Network = tc.image, tc.network
			checkVMValidation(t, v, "name")
		})
	}
}

func TestVMValidateUsername(t *testing.T) {
	for _, tc := range []struct {
		name, user string
		invalid    bool
	}{
		{"one character", "a", false},
		{"leading underscore", "_guest", false},
		{"internal punctuation and digits", "guest_1-dev", false},
		{"maximum length", strings.Repeat("a", 32), false},
		{"root prefix", "rootless", false},
		{"empty", "", true},
		{"too long", strings.Repeat("a", 33), true},
		{"leading digit", "1guest", true},
		{"leading hyphen", "-guest", true},
		{"uppercase", "Guest", true},
		{"whitespace", "guest user", true},
		{"trailing newline", "guest\n", true},
		{"punctuation", "guest.name", true},
		{"root", "root", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := validVM()
			v.User = tc.user
			var hint string
			if tc.invalid {
				hint = "username"
			}
			checkVMValidation(t, v, hint)
		})
	}
}

func TestVMValidatePassword(t *testing.T) {
	// Construct format-only inputs at runtime; these are not account credentials.
	payload := "./Az09" + strings.Repeat("a", 47)
	shape := func(version, cost, body string) string {
		return fmt.Sprintf("$%s$%s$%s", version, cost, body)
	}
	type testCase struct {
		name, value string
		invalid     bool
	}
	cases := []testCase{
		{"empty", "", false},
		{"prefix 2a", shape("2a", "04", payload), false},
		{"prefix 2y", shape("2y", "31", payload), false},
		{"cost too low", shape("2b", "03", payload), true},
		{"cost too high", shape("2b", "32", payload), true},
		{"cost unpadded", shape("2b", "4", payload), true},
		{"cost not numeric", shape("2b", "xx", payload), true},
		{"unsupported prefix", shape("2x", "10", payload), true},
		{"short payload", shape("2b", "10", payload[:52]), true},
		{"long payload", shape("2b", "10", payload+"a"), true},
		{"invalid payload character", shape("2b", "10", payload[:52]+"!"), true},
		{"trailing newline", shape("2b", "10", payload) + "\n", true},
		{"placeholder text", "password-placeholder", true},
	}
	for _, cost := range []string{"04", "09", "10", "19", "20", "29", "30", "31"} {
		cases = append(cases, testCase{"cost " + cost, shape("2b", cost, payload), false})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := validVM()
			v.Password = tc.value
			var hint string
			if tc.invalid {
				hint = "bcrypt"
			}
			checkVMValidation(t, v, hint)
		})
	}
}

func TestVMJSONExcludesClientSettings(t *testing.T) {
	v := validVM()
	v.Password = "password-placeholder"
	v.TaskFiles = []string{"/example/tasks.yaml", "/example/next.yaml"}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		if strings.EqualFold(name, "password") || strings.EqualFold(name, "taskfiles") {
			t.Error("JSON contains a client-only field")
		}
	}
	if strings.Contains(string(data), v.Password) {
		t.Error("JSON contains the password value")
	}
	for _, file := range v.TaskFiles {
		if strings.Contains(string(data), file) {
			t.Error("JSON contains a taskfile path")
		}
	}
	if fields["Image"] != v.Image || fields["CPU"] != float64(v.CPU) {
		t.Error("JSON lost ordinary VM fields")
	}
}

func TestLoadFile(t *testing.T) {
	path := writeYAML(t, `network:
  dev:
    cidr: 192.0.2.0/24
image:
  image:1:
    url: https://example.invalid/image.raw
    digest: digest-placeholder
vm:
  demo:
    image: image:1
    taskfiles:
      - ../tasks/z-setup.yaml
      - /example/a-next.yaml
    network: dev
    ip: 192.0.2.2
    cpu: 4
    mem: 1024
    disk: 8
    user: guest
    password: password-placeholder
    ssh_pubkey: public-key-placeholder
`)
	var got config.File
	if err := config.Load(path, &got); err != nil {
		t.Fatal(err)
	}
	want := config.File{
		Network: map[string]config.Network{"dev": {CIDR: "192.0.2.0/24"}},
		Image: map[string]config.Image{"image:1": {
			URL: "https://example.invalid/image.raw", Digest: "digest-placeholder",
		}},
		VM: map[string]config.VM{"demo": {
			Image: "image:1", TaskFiles: []string{"../tasks/z-setup.yaml", "/example/a-next.yaml"}, Network: "dev", IP: "192.0.2.2", CPU: 4, Mem: 1024,
			Disk: 8, User: "guest", Password: "password-placeholder", SSHKey: "public-key-placeholder",
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("Load did not decode the expected configuration fields")
	}
}

func TestLoadSequence(t *testing.T) {
	path := writeYAML(t, "- name: first\n- name: second\n")
	var got []config.ProvisionerStep
	if err := config.Load(path, &got); err != nil {
		t.Fatal(err)
	}
	want := []config.ProvisionerStep{{Name: "first"}, {Name: "second"}}
	if !reflect.DeepEqual(got, want) {
		t.Error("Load did not preserve the sequence entries and their order")
	}
}

func TestLoadDoesNotDefaultOrValidate(t *testing.T) {
	path := writeYAML(t, "vm:\n  demo:\n    image: untagged\n")
	var got config.File
	if err := config.Load(path, &got); err != nil {
		t.Fatal(err)
	}
	if want := (config.VM{Image: "untagged"}); !reflect.DeepEqual(got.VM["demo"], want) {
		t.Error("Load changed fields beyond YAML decoding")
	}
}

func TestLoadRejectsInvalidYAML(t *testing.T) {
	for _, tc := range []struct {
		name, content, hint string
	}{
		{"empty file", "", "EOF"},
		{"malformed YAML", "vm: [\n", "yaml"},
		{"wrong field type", "vm:\n  demo:\n    cpu: many\n", "int"},
		{"unknown top level field", "networks: {}\n", "networks"},
		{"unknown network field", "network:\n  dev:\n    subnet: 192.0.2.0/24\n", "subnet"},
		{"unknown image field", "image:\n  image:1:\n    uri: https://example.invalid/image.raw\n", "uri"},
		{"unknown VM field", "vm:\n  demo:\n    memory: 512\n", "memory"},
		{"second document", "vm: {}\n---\nvm: {}\n", "one YAML document"},
		{"malformed second document", "vm: {}\n---\n[\n", "one YAML document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeYAML(t, tc.content)
			var out config.File
			err := config.Load(path, &out)
			if err == nil {
				t.Fatal("Load accepted invalid YAML")
			}
			if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), tc.hint) {
				t.Errorf("error %q lacks the file path or expected guidance %q", err, tc.hint)
			}
			if tc.name == "empty file" && !errors.Is(err, io.EOF) {
				t.Error("Load did not preserve the EOF error")
			}
		})
	}
}

func TestLoadMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yaml")
	var out config.File
	err := config.Load(path, &out)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load error = %v, want a file-not-found error", err)
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != path {
		t.Error("Load did not preserve the failing file path")
	}
}

func validVM() config.VM {
	return config.VM{Image: "image:1", Network: "dev", CPU: 2, Mem: 512, Disk: 8, User: "guest"}
}

func checkVMValidation(t *testing.T, v config.VM, errorHint string) {
	t.Helper()
	before := v
	err := v.Validate()
	if !reflect.DeepEqual(v, before) {
		t.Error("Validate changed the VM")
	}
	if errorHint == "" {
		if err != nil {
			t.Errorf("valid VM rejected: %v", err)
		}
	} else if err == nil {
		t.Error("invalid VM accepted")
	} else if !strings.Contains(err.Error(), errorHint) {
		t.Errorf("validation error %q lacks guidance %q", err, errorHint)
	}
}

func writeYAML(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

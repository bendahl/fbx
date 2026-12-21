package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/config"
	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

type operationLog struct {
	events        []string
	fail          map[string]error
	vms           []manager.Instance
	specs         map[string]config.VM
	taskfiles     map[string][]string
	provisionOpts map[string]provisionOptions
}

func (l *operationLog) record(event string) error {
	l.events = append(l.events, event)
	return l.fail[event]
}

func (l *operationLog) operations() operations {
	return operations{
		call: func(_ context.Context, r manager.Request) (manager.Response, error) {
			event := r.Action
			if r.Name != "" {
				event += "/" + r.Name
			}
			err := l.record(event)
			if r.Action == "vm-list" {
				return manager.Response{VMs: l.vms}, err
			}
			if r.Action == "vm-delete" && err == nil {
				vms := l.vms
				if !r.All {
					vms = nil
					for _, v := range l.vms {
						if v.Name == r.Name {
							vms = append(vms, v)
						}
					}
				}
				return manager.Response{VMs: vms}, nil
			}
			return manager.Response{}, err
		},
		createVM: func(_ context.Context, name string, spec config.VM) (manager.Instance, error) {
			if l.specs == nil {
				l.specs = make(map[string]config.VM)
			}
			l.specs[name] = spec
			return manager.Instance{Name: name, ID: "instance", IP: "192.0.2.2"}, l.record("vm-create/" + name)
		},
		startVM: func(_ context.Context, name string) (manager.Instance, error) {
			return manager.Instance{Name: name}, l.record("vm-start/" + name)
		},
		provisionVM: func(_ *cobra.Command, args []string, ask, plan bool, identity string) error {
			if l.taskfiles == nil {
				l.taskfiles = make(map[string][]string)
				l.provisionOpts = make(map[string]provisionOptions)
			}
			l.taskfiles[args[0]] = append(l.taskfiles[args[0]], args[1])
			l.provisionOpts[args[0]] = provisionOptions{ask: ask, plan: plan, identity: identity}
			return l.record("vm-provision/" + args[0])
		},
		createImage: func(_ context.Context, name string, _ config.Image) error {
			return l.record("image-create/" + name)
		},
		deleteImage: func(name string) error { return l.record("image-delete/" + name) },
		removeVMDisks: func(vms []manager.Instance) error {
			var result error
			for _, v := range vms {
				result = errors.Join(result, l.record("disk-delete/"+v.ID))
			}
			return result
		},
	}
}

func runWithOperations(ops operations, args ...string) (string, error) {
	root := newRootCommand(ops)
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	root.SetArgs(args)
	err := root.Execute()
	return output.String(), err
}

func infrastructureFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "infrastructure.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

const infrastructureYAML = `network:
  spare: {cidr: 192.168.11.0/24}
  dev: {cidr: 192.168.10.0/24}
image:
  spare:1: {url: https://example.invalid/spare.raw}
  base:1: {url: https://example.invalid/base.raw}
vm:
  second: {image: base:1, network: dev, ssh_pubkey: public-key-placeholder}
  first: {image: base:1, network: dev, ssh_pubkey: public-key-placeholder}
`

func TestStackCreateDependencyOrder(t *testing.T) {
	file := infrastructureFile(t, infrastructureYAML)
	for _, flag := range []string{"-f", "--file"} {
		t.Run(flag, func(t *testing.T) {
			log := new(operationLog)
			output, err := runWithOperations(log.operations(), "stack", "create", flag, file)
			want := []string{"network-create/dev", "network-create/spare", "image-create/base:1", "image-create/spare:1", "vm-create/first", "vm-create/second"}
			if err != nil || !reflect.DeepEqual(log.events, want) {
				t.Fatalf("events = %v, error = %v", log.events, err)
			}
			if log.specs["first"].SSHKey != "public-key-placeholder" {
				t.Fatal("VM definition lost")
			}
			wantOutput := "network/dev created\nnetwork/spare created\nimage/base:1 created\nimage/spare:1 created\nvm/first created\nvm/second created\n"
			if output != wantOutput {
				t.Fatalf("output = %q, want %q", output, wantOutput)
			}
		})
	}
}

func TestStackCreateStopsAtFirstFailure(t *testing.T) {
	file := infrastructureFile(t, infrastructureYAML)
	want := []string{"network-create/dev", "network-create/spare", "image-create/base:1", "image-create/spare:1", "vm-create/first", "vm-create/second"}
	for _, action := range []string{"create", "start"} {
		for i, event := range want {
			t.Run(action+"/"+event, func(t *testing.T) {
				failure := errors.New("operation failed")
				log := &operationLog{fail: map[string]error{event: failure}}
				_, err := runWithOperations(log.operations(), "stack", action, "-f", file)
				if !errors.Is(err, failure) || !reflect.DeepEqual(log.events, want[:i+1]) {
					t.Fatalf("events = %v, error = %v", log.events, err)
				}
				if !strings.HasPrefix(err.Error(), "create ") {
					t.Fatalf("error lacks creation context: %v", err)
				}
			})
		}
	}
}

func TestStackCreateIndependentResourceFiles(t *testing.T) {
	for _, tc := range []struct{ content, event string }{
		{"network: {dev: {cidr: 192.168.10.0/24}}", "network-create/dev"},
		{"image: {base:1: {url: https://example.invalid/base.raw}}", "image-create/base:1"},
		{"vm: {first: {image: base:1}}", "vm-create/first"},
	} {
		t.Run(tc.event, func(t *testing.T) {
			log := new(operationLog)
			_, err := runWithOperations(log.operations(), "stack", "create", "-f", infrastructureFile(t, tc.content))
			if err != nil || !reflect.DeepEqual(log.events, []string{tc.event}) {
				t.Fatalf("events = %v, error = %v", log.events, err)
			}
		})
	}
}

func TestDeleteFileOrderAndMissingResources(t *testing.T) {
	file := infrastructureFile(t, infrastructureYAML)
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "present", true: "already deleted"}[missing], func(t *testing.T) {
			log := &operationLog{vms: []manager.Instance{{Name: "first", ID: "one"}, {Name: "second", ID: "two"}, {Name: "unlisted", ID: "keep"}}}
			want := []string{"vm-delete/first", "disk-delete/one", "vm-delete/second", "disk-delete/two", "network-delete/dev", "network-delete/spare", "image-delete/base:1", "image-delete/spare:1"}
			if missing {
				log.fail = map[string]error{"vm-delete/first": os.ErrNotExist, "network-delete/dev": os.ErrNotExist, "image-delete/base:1": os.ErrNotExist}
				want = []string{"vm-delete/first", "vm-delete/second", "disk-delete/two", "network-delete/dev", "network-delete/spare", "image-delete/base:1", "image-delete/spare:1"}
			}
			output, err := runWithOperations(log.operations(), "stack", "delete", "--file", file)
			if err != nil || !reflect.DeepEqual(log.events, want) {
				t.Fatalf("events = %v, error = %v", log.events, err)
			}
			if missing && !strings.Contains(output, "vm/first already absent") {
				t.Fatal("missing-resource status not reported")
			}
		})
	}
}

func TestDeleteFileContinuesAndReportsFailures(t *testing.T) {
	failure := errors.New("operation failed")
	log := &operationLog{
		vms:  []manager.Instance{{Name: "first", ID: "one"}},
		fail: map[string]error{"disk-delete/one": failure, "vm-delete/second": failure, "network-delete/dev": failure, "image-delete/base:1": failure},
	}
	_, err := runWithOperations(log.operations(), "stack", "delete", "-f", infrastructureFile(t, infrastructureYAML))
	for _, text := range []string{"delete vm first", "delete vm second", "delete network dev", "delete image base:1"} {
		if err == nil || !strings.Contains(err.Error(), text) {
			t.Fatalf("error %v lacks %q", err, text)
		}
	}
	if !errors.Is(err, failure) || log.events[len(log.events)-1] != "image-delete/spare:1" {
		t.Fatal("deletion did not continue after errors")
	}
}

func TestFileCommandsValidateBeforeMutating(t *testing.T) {
	for _, action := range []string{"create", "start", "delete"} {
		for _, content := range []string{"", "{}", "vm: [", "unknown: {}", "vm: {first: {}}\n---\nvm: {}", "network: {'../bad': {}}", "image: {untagged: {}}", "vm: {'../bad': {}}"} {
			t.Run(action+"/"+content, func(t *testing.T) {
				log := new(operationLog)
				_, err := runWithOperations(log.operations(), "stack", action, "-f", infrastructureFile(t, content))
				if err == nil || len(log.events) != 0 {
					t.Fatalf("events = %v, error = %v", log.events, err)
				}
			})
		}
		for _, args := range [][]string{{"stack", action}, {"stack", action, "-f", ""}, {"stack", action, "-f", filepath.Join(t.TempDir(), "missing")}, {"stack", action, "--config", "unused"}} {
			log := new(operationLog)
			if _, err := runWithOperations(log.operations(), args...); err == nil || len(log.events) != 0 {
				t.Fatalf("accepted invalid command %v", args)
			}
		}
	}
}

func TestCreateFlagsAndSeparateStart(t *testing.T) {
	log := new(operationLog)
	output, err := runWithOperations(log.operations(), "vm", "create", "dev", "--image", "base:1", "--network", "dev", "--ip", "192.0.2.2", "--cpu", "4", "--mem", "1024", "--disk", "8", "--user", "guest", "--ssh-pubkey", "public-key-placeholder")
	want := config.VM{Image: "base:1", Network: "dev", IP: "192.0.2.2", CPU: 4, Mem: 1024, Disk: 8, User: "guest", SSHKey: "public-key-placeholder"}
	if err != nil || !reflect.DeepEqual(log.specs["dev"], want) || !reflect.DeepEqual(log.events, []string{"vm-create/dev"}) || !strings.Contains(output, "dev\tinstance\t192.0.2.2") {
		t.Fatalf("create did not pass settings or started a VM: %v", err)
	}
	log.events = nil
	if _, err := runWithOperations(log.operations(), "vm", "start", "dev"); err != nil || !reflect.DeepEqual(log.events, []string{"vm-start/dev"}) {
		t.Fatalf("start events = %v, error = %v", log.events, err)
	}
}

func TestStartAllUsesRegisteredInstances(t *testing.T) {
	for _, failing := range []string{"", "vm-list", "vm-start/first"} {
		t.Run(failing, func(t *testing.T) {
			log := &operationLog{vms: []manager.Instance{{Name: "second"}, {Name: "first", Running: true}}}
			want := []string{"vm-list", "vm-start/first", "vm-start/second"}
			if failing != "" {
				log.fail = map[string]error{failing: errors.New("operation failed")}
				if failing == "vm-list" {
					want = want[:1]
				} else {
					want = want[:2]
				}
			}
			_, err := runWithOperations(log.operations(), "vm", "start", "--all")
			if (err != nil) != (failing != "") || !reflect.DeepEqual(log.events, want) {
				t.Fatalf("events = %v, error = %v", log.events, err)
			}
		})
	}
	log := new(operationLog)
	if _, err := runWithOperations(log.operations(), "vm", "start", "--all"); err != nil || !reflect.DeepEqual(log.events, []string{"vm-list"}) {
		t.Fatalf("empty registry: events = %v, error = %v", log.events, err)
	}
}

func TestVMSelectionPreservesIndividualCommands(t *testing.T) {
	for _, action := range []string{"stop", "delete"} {
		for _, selector := range []string{"first", "--all"} {
			log := &operationLog{vms: []manager.Instance{{Name: "first", ID: "one"}}}
			want := []string{"vm-" + action}
			if selector != "--all" {
				want[0] += "/first"
			}
			if action == "delete" {
				want = append(want, "disk-delete/one")
			}
			_, err := runWithOperations(log.operations(), "vm", action, selector)
			if err != nil || !reflect.DeepEqual(log.events, want) {
				t.Fatalf("events = %v, error = %v", log.events, err)
			}
		}
	}
}

func TestRemoveVMDisks(t *testing.T) {
	base := t.TempDir()
	for _, id := range []string{"remove", "keep"} {
		path := filepath.Join(base, "vms", id)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "rootfs.ext4"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	home := func() (string, error) { return base, nil }
	for range 2 {
		if err := removeVMDisks([]manager.Instance{{ID: "remove"}}, home); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(base, "vms", "remove")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("VM disk was retained")
	}
	if _, err := os.Stat(filepath.Join(base, "vms", "keep", "rootfs.ext4")); err != nil {
		t.Fatal("unselected VM disk was removed")
	}
	failure := errors.New("home unavailable")
	badHome := func() (string, error) { return "", failure }
	if err := removeVMDisks(nil, badHome); err != nil {
		t.Fatal("empty cleanup requires a home directory")
	}
	if err := removeVMDisks([]manager.Instance{{ID: "remove"}}, badHome); !errors.Is(err, failure) {
		t.Fatal("home lookup failure lost")
	}
}

func TestDeleteCleansReleasedDisksOnPartialManagerFailure(t *testing.T) {
	managerFailure := errors.New("another VM could not stop")
	cleanupFailure := errors.New("disk could not be removed")
	var cleaned []manager.Instance
	vms := []manager.Instance{{Name: "first", ID: "one"}}
	ops := operations{
		call: func(context.Context, manager.Request) (manager.Response, error) {
			return manager.Response{VMs: vms}, managerFailure
		},
		removeVMDisks: func(v []manager.Instance) error { cleaned = v; return cleanupFailure },
	}
	err := ops.deleteVMs(context.Background(), manager.Request{Action: "vm-delete", All: true})
	if !errors.Is(err, managerFailure) || !errors.Is(err, cleanupFailure) || !reflect.DeepEqual(cleaned, vms) {
		t.Fatal("partial deletion lost released disks or failures")
	}
}

func TestDeleteIgnoresObsoleteCreationSettings(t *testing.T) {
	file := infrastructureFile(t, `vm: {first: {cpu: -1, image: untagged, ssh_pubkey: ''}}`)
	log := new(operationLog)
	if _, err := runWithOperations(log.operations(), "stack", "delete", "-f", file); err != nil || !reflect.DeepEqual(log.events, []string{"vm-delete/first"}) {
		t.Fatalf("events = %v, error = %v", log.events, err)
	}
}

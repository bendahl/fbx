package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStackProvisionSelectsTaskfilesAndResolvesPaths(t *testing.T) {
	absTaskfile := filepath.Join(t.TempDir(), "absolute.yaml")
	file := infrastructureFile(t, fmt.Sprintf(`network:
  invalid.name: {cidr: invalid-cidr}
image:
  untagged: {url: invalid-url}
vm:
  third: {}
  second: {taskfile: %q, cpu: -1}
  first: {taskfile: ../tasks/setup.yaml}
`, absTaskfile))
	workdir := t.TempDir()
	relFile, err := filepath.Rel(workdir, file)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(workdir)
	for _, stackfile := range []string{file, relFile} {
		for _, flag := range []string{"-f", "--file"} {
			log := new(operationLog)
			_, err := runWithOperations(log.operations(), "stack", "provision", flag, stackfile, "--plan", "-K", "--identity", "identity-placeholder")
			want := map[string]string{
				"first":  filepath.Clean(filepath.Join(filepath.Dir(file), "../tasks/setup.yaml")),
				"second": absTaskfile,
			}
			if err != nil || !reflect.DeepEqual(log.events, []string{"vm-provision/first", "vm-provision/second"}) || !reflect.DeepEqual(log.taskfiles, want) {
				t.Fatalf("events = %v, taskfiles = %v, error = %v", log.events, log.taskfiles, err)
			}
			for name, opts := range log.provisionOpts {
				if opts != (provisionOptions{ask: true, plan: true, identity: "identity-placeholder"}) {
					t.Errorf("provisioning options for %s = %+v", name, opts)
				}
			}
		}
	}
}

func TestStackProvisionCollectsFailures(t *testing.T) {
	file := infrastructureFile(t, "vm: {third: {taskfile: third.yaml}, second: {taskfile: second.yaml}, first: {taskfile: first.yaml}}")
	failure := errors.New("task failed")
	for _, command := range [][]string{{"stack", "provision"}, {"stack", "start", "--provision"}} {
		log := &operationLog{fail: map[string]error{"vm-provision/first": os.ErrNotExist, "vm-provision/second": failure}}
		_, err := runWithOperations(log.operations(), append(command, "-f", file)...)
		want := []string{"vm-provision/first", "vm-provision/second", "vm-provision/third"}
		if command[1] == "start" {
			want = append([]string{"vm-create/first", "vm-create/second", "vm-create/third", "vm-start/first", "vm-start/second", "vm-start/third"}, want...)
		}
		if !errors.Is(err, os.ErrNotExist) || !errors.Is(err, failure) || !reflect.DeepEqual(log.events, want) {
			t.Fatalf("events = %v, error = %v", log.events, err)
		}
		if !strings.Contains(err.Error(), "provision first:") || !strings.Contains(err.Error(), "provision second:") {
			t.Fatalf("failures lack VM context: %v", err)
		}
	}
}

func TestStackStartProvisionPhases(t *testing.T) {
	file := infrastructureFile(t, strings.ReplaceAll(infrastructureYAML, "ssh_pubkey: public-key-placeholder", "ssh_pubkey: public-key-placeholder, taskfile: tasks.yaml"))
	for _, flag := range []string{"", "--provision=false", "--provision"} {
		log := new(operationLog)
		args := []string{"stack", "start", "-f", file}
		want := []string{
			"network-create/dev", "network-create/spare", "image-create/base:1", "image-create/spare:1",
			"vm-create/first", "vm-create/second", "vm-start/first", "vm-start/second",
		}
		if flag != "" {
			args = append(args, flag)
		}
		if flag == "--provision" {
			args = append(args, "--ask-become-pass", "--identity", "identity-placeholder")
			want = append(want, "vm-provision/first", "vm-provision/second")
		}
		_, err := runWithOperations(log.operations(), args...)
		if err != nil || !reflect.DeepEqual(log.events, want) {
			t.Fatalf("flag %q: events = %v, error = %v", flag, log.events, err)
		}
		if flag == "--provision" {
			for _, name := range []string{"first", "second"} {
				if log.taskfiles[name] != filepath.Join(filepath.Dir(file), "tasks.yaml") || log.provisionOpts[name] != (provisionOptions{ask: true, identity: "identity-placeholder"}) {
					t.Fatalf("provisioning lost taskfile or options for %s", name)
				}
			}
		}
	}
}

func TestStackStartProvisionSkipsPhaseAfterCreationOrStartupFailure(t *testing.T) {
	file := infrastructureFile(t, strings.ReplaceAll(infrastructureYAML, "ssh_pubkey: public-key-placeholder", "ssh_pubkey: public-key-placeholder, taskfile: tasks.yaml"))
	for _, event := range []string{"network-create/dev", "image-create/base:1", "vm-create/first", "vm-start/first"} {
		failure := errors.New("operation failed")
		log := &operationLog{fail: map[string]error{event: failure}}
		_, err := runWithOperations(log.operations(), "stack", "start", "-f", file, "--provision")
		if !errors.Is(err, failure) {
			t.Fatalf("%s: expected failure, got %v", event, err)
		}
		for _, actual := range log.events {
			if strings.HasPrefix(actual, "vm-provision/") {
				t.Fatalf("%s: provisioned after earlier failure: %v", event, log.events)
			}
		}
	}
}

func TestStackProvisionSkipsVMsWithoutTaskfiles(t *testing.T) {
	for _, args := range [][]string{{"stack", "provision"}, {"stack", "start", "--provision"}} {
		file := infrastructureFile(t, "vm: {dev: {}}")
		log := new(operationLog)
		_, err := runWithOperations(log.operations(), append(args, "-f", file)...)
		if err != nil || len(log.taskfiles) != 0 {
			t.Fatalf("unexpected provisioning: events = %v, error = %v", log.events, err)
		}
	}
	file := infrastructureFile(t, "network: {dev: {cidr: 192.168.10.0/24}}")
	log := new(operationLog)
	_, err := runWithOperations(log.operations(), "stack", "start", "--provision", "-f", file)
	if err != nil || !reflect.DeepEqual(log.events, []string{"network-create/dev"}) {
		t.Fatalf("network-only stack: events = %v, error = %v", log.events, err)
	}
}

func TestStackProvisionRejectsInapplicableFlags(t *testing.T) {
	for _, args := range [][]string{
		{"stack", "start", "-K"}, {"stack", "start", "--K"},
		{"stack", "start", "--identity", "identity-placeholder"},
		{"stack", "start", "--provision", "--plan"},
		{"stack", "provision", "--provision"}, {"stack", "create", "--provision"},
	} {
		log := new(operationLog)
		_, err := runWithOperations(log.operations(), append(args, "-f", "missing.yaml")...)
		if err == nil || len(log.events) != 0 {
			t.Fatalf("accepted %v: events = %v, error = %v", args, log.events, err)
		}
		if args[1] == "start" && args[2] != "--provision" && !strings.Contains(err.Error(), "require --provision") {
			t.Fatalf("provisioning options were not validated before loading: %v", err)
		}
	}
}

func TestStackProvisionPlanUsesReferencedTaskfile(t *testing.T) {
	dir := t.TempDir()
	taskdir := filepath.Join(dir, "tasks")
	if err := os.Mkdir(taskdir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taskdir, "setup.yaml"), []byte("tasks: [{name: setup, script: {scripts: [setup.sh]}}]"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "stack.yaml")
	if err := os.WriteFile(file, []byte("vm: {dev: {taskfile: tasks/setup.yaml}, second: {taskfile: tasks/setup.yaml}, skip: {}}"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	output, err := execute(t, "stack", "provision", "-f", file, "--plan")
	if err != nil || !strings.Contains(output, "vm/dev provisioning") || !strings.Contains(output, "vm/second provisioning") || strings.Count(output, filepath.Join(taskdir, "setup.sh")) != 2 || strings.Contains(output, "vm/skip provisioning") {
		t.Fatalf("taskfile plan failed: %v: %s", err, output)
	}
}

func TestStackProvisionExamplePlans(t *testing.T) {
	output, err := execute(t, "stack", "provision", "-f", "../examples/dev-sandbox/dev-vm.yaml", "--plan")
	if err != nil || !strings.Contains(output, "vm/dev-one provisioning") || !strings.Contains(output, "vm-setup.sh") {
		t.Fatalf("example does not plan: %v: %s", err, output)
	}
}

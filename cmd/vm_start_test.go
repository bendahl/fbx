package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/manager"
)

func TestStartFileSelectsOnlyListedVMs(t *testing.T) {
	file := infrastructureFile(t, infrastructureYAML)
	for _, flag := range []string{"-f", "--file"} {
		t.Run(flag, func(t *testing.T) {
			log := &operationLog{vms: []manager.Instance{{Name: "first", Running: true}, {Name: "unlisted"}}}
			output, err := runWithOperations(log.operations(), "vm", "start", flag, file)
			want := []string{"vm-start/first", "vm-start/second"}
			if err != nil || !reflect.DeepEqual(log.events, want) {
				t.Fatalf("events = %v, error = %v", log.events, err)
			}
			if output != "first\t\t\nsecond\t\t\n" {
				t.Fatalf("unexpected startup output %q", output)
			}
		})
	}
}

func TestStartFileIgnoresCreationSettings(t *testing.T) {
	file := infrastructureFile(t, `network:
  invalid.name: {cidr: invalid-cidr}
image:
  untagged: {url: invalid-url, digest: invalid-digest}
vm:
  dev: {image: untagged, network: invalid.name, cpu: -1, mem: -1, disk: -1, user: root, ssh_pubkey: ''}
`)
	log := new(operationLog)
	_, err := runWithOperations(log.operations(), "vm", "start", "--file="+file)
	if err != nil || !reflect.DeepEqual(log.events, []string{"vm-start/dev"}) {
		t.Fatalf("events = %v, error = %v", log.events, err)
	}
}

func TestStartFileCollectsMissingAndFailedVMs(t *testing.T) {
	file := infrastructureFile(t, "vm: {echo: {}, delta: {}, charlie: {}, bravo: {}, alpha: {}}")
	bootFailure := errors.New("guest could not start")
	log := &operationLog{fail: map[string]error{
		"vm-start/alpha":   fmt.Errorf("VM alpha does not exist: %w", os.ErrNotExist),
		"vm-start/charlie": bootFailure,
		"vm-start/echo":    fmt.Errorf("VM echo does not exist: %w", os.ErrNotExist),
	}}
	output, err := runWithOperations(log.operations(), "vm", "start", "-f", file)
	want := []string{"vm-start/alpha", "vm-start/bravo", "vm-start/charlie", "vm-start/delta", "vm-start/echo"}
	if !reflect.DeepEqual(log.events, want) || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, bootFailure) {
		t.Fatalf("events = %v, error = %v", log.events, err)
	}
	for _, name := range []string{"alpha", "charlie", "echo"} {
		if !strings.Contains(err.Error(), "start "+name+":") {
			t.Fatalf("failure for %s not recorded: %v", name, err)
		}
	}
	if !strings.HasPrefix(output, "bravo\t\t\ndelta\t\t\n") {
		t.Fatalf("successful starts were not reported: %q", output)
	}
}

func TestStartFileAllMissingDoesNotCreate(t *testing.T) {
	file := infrastructureFile(t, "vm: {first: {}, second: {}}")
	log := &operationLog{fail: map[string]error{"vm-start/first": os.ErrNotExist, "vm-start/second": os.ErrNotExist}}
	_, err := runWithOperations(log.operations(), "vm", "start", "-f", file)
	if !errors.Is(err, os.ErrNotExist) || !reflect.DeepEqual(log.events, []string{"vm-start/first", "vm-start/second"}) {
		t.Fatalf("missing VMs triggered unexpected operations: %v, error = %v", log.events, err)
	}
	for _, name := range []string{"first", "second"} {
		if !strings.Contains(err.Error(), "start "+name+":") {
			t.Fatalf("missing VM %s not recorded: %v", name, err)
		}
	}
}

func TestStartRequiresExactlyOneSelector(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"first", "second"},
		{"dev", "--all"},
		{"--all", "dev"},
		{"dev", "--all=false"},
		{"--all=false"},
		{"dev", "-f", "unused.yaml"},
		{"--file", "unused.yaml", "dev"},
		{"--all", "-f", "unused.yaml"},
		{"--file", "unused.yaml", "--all"},
		{"--all=false", "-f", "unused.yaml"},
		{"dev", "--all", "--file", "unused.yaml"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			log := new(operationLog)
			_, err := runWithOperations(log.operations(), append([]string{"vm", "start"}, args...)...)
			if err == nil || !strings.Contains(err.Error(), "exactly one") || len(log.events) != 0 {
				t.Fatalf("selector validation: events = %v, error = %v", log.events, err)
			}
		})
	}
	for _, args := range [][]string{{"-f", ""}, {"--file="}, {"-f"}} {
		log := new(operationLog)
		_, err := runWithOperations(log.operations(), append([]string{"vm", "start"}, args...)...)
		if err == nil || len(log.events) != 0 {
			t.Fatalf("empty file selector accepted: events = %v, error = %v", log.events, err)
		}
	}
}

func TestStartFileValidatesBeforeStarting(t *testing.T) {
	for _, tc := range []struct{ name, content, hint string }{
		{"empty", "", "EOF"},
		{"empty object", "{}", "no VMs"},
		{"null", "null", "no VMs"},
		{"empty VM map", "vm: {}", "no VMs"},
		{"networks only", "network: {dev: {cidr: 192.168.10.0/24}}", "no VMs"},
		{"images only", "image: {base:1: {url: https://example.invalid/base.raw}}", "no VMs"},
		{"malformed YAML", "vm: [", "yaml"},
		{"unknown field", "vm: {dev: {unknown: value}}", "unknown"},
		{"wrong field type", "vm: {dev: {cpu: many}}", "int"},
		{"multiple documents", "vm: {first: {}}\n---\nvm: {second: {}}", "one YAML document"},
		{"invalid VM name after valid entry", "vm: {first: {}, z.invalid: {}}", "invalid VM name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := new(operationLog)
			_, err := runWithOperations(log.operations(), "vm", "start", "-f", infrastructureFile(t, tc.content))
			if err == nil || !strings.Contains(err.Error(), tc.hint) || len(log.events) != 0 {
				t.Fatalf("file validation: events = %v, error = %v", log.events, err)
			}
		})
	}
	for _, file := range []string{filepath.Join(t.TempDir(), "missing.yaml"), t.TempDir()} {
		log := new(operationLog)
		if _, err := runWithOperations(log.operations(), "vm", "start", "-f", file); err == nil || len(log.events) != 0 {
			t.Fatalf("file read failure ignored: events = %v, error = %v", log.events, err)
		}
	}
}

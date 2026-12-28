package cmd

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/manager"
)

func TestStackStartCreatesBeforeStartingListedVMs(t *testing.T) {
	file := infrastructureFile(t, infrastructureYAML)
	for _, flag := range []string{"-f", "--file"} {
		t.Run(flag, func(t *testing.T) {
			log := &operationLog{vms: []manager.Instance{{Name: "first", Running: true}, {Name: "unlisted", Running: true}}}
			output, err := runWithOperations(log.operations(), "stack", "start", flag, file)
			want := []string{
				"network-create/dev", "network-create/spare", "image-create/base:1", "image-create/spare:1",
				"vm-create/first", "vm-create/second", "vm-start/first", "vm-start/second",
			}
			if err != nil || !reflect.DeepEqual(log.events, want) {
				t.Fatalf("events = %v, error = %v", log.events, err)
			}
			if log.specs["first"].SSHKey != "public-key-placeholder" || !strings.HasSuffix(output, "first\t\t\nsecond\t\t\n") {
				t.Fatalf("creation settings or successful starts lost: %q", output)
			}
		})
	}
}

func TestStackStartCollectsStartupFailures(t *testing.T) {
	file := infrastructureFile(t, "vm: {third: {}, second: {}, first: {}}")
	failure := errors.New("guest could not start")
	log := &operationLog{fail: map[string]error{"vm-start/first": failure, "vm-start/third": os.ErrNotExist}}
	output, err := runWithOperations(log.operations(), "stack", "start", "-f", file)
	want := []string{"vm-create/first", "vm-create/second", "vm-create/third", "vm-start/first", "vm-start/second", "vm-start/third"}
	if !errors.Is(err, failure) || !errors.Is(err, os.ErrNotExist) || !reflect.DeepEqual(log.events, want) {
		t.Fatalf("events = %v, error = %v", log.events, err)
	}
	if !strings.Contains(err.Error(), "start first:") || !strings.Contains(err.Error(), "start third:") || !strings.Contains(output, "second\t\t\n") {
		t.Fatalf("missing startup results: error = %v, output = %q", err, output)
	}
}

func TestStackStartWithoutVMsCreatesInfrastructure(t *testing.T) {
	file := infrastructureFile(t, "network: {dev: {cidr: 192.168.10.0/24}}\nimage: {base:1: {url: https://example.invalid/base.raw}}")
	log := new(operationLog)
	_, err := runWithOperations(log.operations(), "stack", "start", "-f", file)
	if err != nil || !reflect.DeepEqual(log.events, []string{"network-create/dev", "image-create/base:1"}) {
		t.Fatalf("events = %v, error = %v", log.events, err)
	}
}

func TestStackStopPreservesResourcesAndSkipsMissingVMs(t *testing.T) {
	file := infrastructureFile(t, infrastructureYAML)
	for _, flag := range []string{"-f", "--file"} {
		t.Run(flag, func(t *testing.T) {
			for _, tc := range []struct {
				vms  []manager.Instance
				want []string
			}{
				{
					vms:  []manager.Instance{{Name: "second", Running: true}, {Name: "first", Running: true}, {Name: "unlisted", Running: true}},
					want: []string{"vm-list", "vm-stop/first", "vm-stop/second"},
				},
				{vms: []manager.Instance{{Name: "first"}, {Name: "unlisted", Running: true}}, want: []string{"vm-list"}},
				{want: []string{"vm-list"}},
			} {
				log := &operationLog{vms: tc.vms}
				ops := log.operations()
				ops.deleteVM = func(context.Context, manager.Request) error {
					t.Fatal("stack stop must not remove VM disks")
					return nil
				}
				call := ops.call
				ops.call = func(ctx context.Context, request manager.Request) (manager.Response, error) {
					if request.All {
						t.Fatal("stack stop must not select all registered VMs")
					}
					return call(ctx, request)
				}
				output, err := runWithOperations(ops, "stack", "stop", flag, file)
				if err != nil || !reflect.DeepEqual(log.events, tc.want) || output != "" {
					t.Fatalf("events = %v, error = %v, output = %q", log.events, err, output)
				}
			}
		})
	}
}

func TestStackStopIgnoresCreationSettingsAndContinuesAfterErrors(t *testing.T) {
	file := infrastructureFile(t, `network:
  invalid.name: {cidr: invalid-cidr}
image:
  untagged: {url: invalid-url}
vm:
  third: {cpu: -1}
  second: {image: untagged}
  first: {ssh_pubkey: ''}
`)
	failure := errors.New("guest could not stop")
	log := &operationLog{
		vms:  []manager.Instance{{Name: "third", Running: true}, {Name: "second", Running: true}, {Name: "first", Running: true}},
		fail: map[string]error{"vm-stop/first": failure, "vm-stop/second": os.ErrNotExist},
	}
	_, err := runWithOperations(log.operations(), "stack", "stop", "-f", file)
	if !errors.Is(err, failure) || errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "stop first:") || !reflect.DeepEqual(log.events, []string{"vm-list", "vm-stop/first", "vm-stop/second", "vm-stop/third"}) {
		t.Fatalf("events = %v, error = %v", log.events, err)
	}
}

func TestStackStopReportsListFailures(t *testing.T) {
	file := infrastructureFile(t, "vm: {dev: {}}")
	failure := errors.New("manager unavailable")
	log := &operationLog{fail: map[string]error{"vm-list": failure}}
	_, err := runWithOperations(log.operations(), "stack", "stop", "-f", file)
	if !errors.Is(err, failure) || !reflect.DeepEqual(log.events, []string{"vm-list"}) {
		t.Fatalf("events = %v, error = %v", log.events, err)
	}
}

func TestStackLifecycleRequiresFile(t *testing.T) {
	for _, action := range []string{"start", "stop", "provision"} {
		for _, args := range [][]string{
			{}, {"dev"}, {"--all"}, {"-f"}, {"-f", ""}, {"--file="},
			{"dev", "-f", "unused.yaml"}, {"--config", "unused.yaml"},
		} {
			t.Run(action+"/"+strings.Join(args, " "), func(t *testing.T) {
				log := new(operationLog)
				_, err := runWithOperations(log.operations(), append([]string{"stack", action}, args...)...)
				if err == nil || len(log.events) != 0 {
					t.Fatalf("events = %v, error = %v", log.events, err)
				}
			})
		}
	}
}

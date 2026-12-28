package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/manager"
)

func TestStopFileStopsOnlyListedRunningVMs(t *testing.T) {
	file := infrastructureFile(t, "vm: {third: {}, second: {}, missing: {}, first: {}}")
	for _, flag := range []string{"-f", "--file"} {
		t.Run(flag, func(t *testing.T) {
			log := &operationLog{vms: []manager.Instance{
				{Name: "third", Running: true},
				{Name: "second", Running: false},
				{Name: "unlisted", Running: true},
				{Name: "first", Running: true},
			}}
			ops := log.operations()
			ops.deleteVM = func(context.Context, manager.Request) error {
				t.Fatal("stop must not invoke VM disk cleanup")
				return nil
			}
			call := ops.call
			ops.call = func(ctx context.Context, request manager.Request) (manager.Response, error) {
				if request.All {
					t.Fatal("file-selected stop must never send an all-VM request")
				}
				return call(ctx, request)
			}
			output, err := runWithOperations(ops, "vm", "stop", flag, file)
			want := []string{"vm-list", "vm-stop/first", "vm-stop/third"}
			if err != nil || !reflect.DeepEqual(log.events, want) || output != "" {
				t.Fatalf("unexpected operations or failure: events = %v, error = %v, output = %q", log.events, err, output)
			}
		})
	}
}

func TestStopFileSkipsMissingAndStoppedVMs(t *testing.T) {
	file := infrastructureFile(t, "vm: {first: {}, second: {}}")
	for _, vms := range [][]manager.Instance{
		nil,
		{{Name: "first"}, {Name: "second"}, {Name: "unlisted", Running: true}},
	} {
		log := &operationLog{vms: vms}
		_, err := runWithOperations(log.operations(), "vm", "stop", "-f", file)
		if err != nil || !reflect.DeepEqual(log.events, []string{"vm-list"}) {
			t.Fatalf("events = %v, error = %v", log.events, err)
		}
	}
}

func TestStopFileIgnoresCreationSettings(t *testing.T) {
	file := infrastructureFile(t, `network:
  invalid.name: {cidr: invalid-cidr}
image:
  untagged: {url: invalid-url, digest: invalid-digest}
vm:
  dev: {image: untagged, network: invalid.name, cpu: -1, user: root, ssh_pubkey: ''}
`)
	log := &operationLog{vms: []manager.Instance{{Name: "dev", Running: true}}}
	_, err := runWithOperations(log.operations(), "vm", "stop", "--file="+file)
	if err != nil || !reflect.DeepEqual(log.events, []string{"vm-list", "vm-stop/dev"}) {
		t.Fatalf("events = %v, error = %v", log.events, err)
	}
}

func TestStopFileReportsFailuresAndContinues(t *testing.T) {
	file := infrastructureFile(t, "vm: {third: {}, second: {}, first: {}}")
	firstFailure := errors.New("guest could not stop")
	secondFailure := errors.New("shutdown cleanup failed")
	log := &operationLog{
		vms:  []manager.Instance{{Name: "first", Running: true}, {Name: "second", Running: true}, {Name: "third", Running: true}},
		fail: map[string]error{"vm-stop/first": firstFailure, "vm-stop/second": secondFailure},
	}
	_, err := runWithOperations(log.operations(), "vm", "stop", "-f", file)
	if !errors.Is(err, firstFailure) || !errors.Is(err, secondFailure) || !strings.Contains(err.Error(), "stop first:") || !strings.Contains(err.Error(), "stop second:") {
		t.Fatalf("stop failures not preserved: %v", err)
	}
	if !reflect.DeepEqual(log.events, []string{"vm-list", "vm-stop/first", "vm-stop/second", "vm-stop/third"}) {
		t.Fatalf("did not continue after failure: %v", log.events)
	}
}

func TestStopFileIgnoresVMsDeletedAfterListing(t *testing.T) {
	file := infrastructureFile(t, "vm: {first: {}, second: {}}")
	for _, allMissing := range []bool{false, true} {
		log := &operationLog{
			vms:  []manager.Instance{{Name: "first", Running: true}, {Name: "second", Running: true}},
			fail: map[string]error{"vm-stop/first": fmt.Errorf("VM disappeared: %w", os.ErrNotExist)},
		}
		if allMissing {
			log.fail["vm-stop/second"] = os.ErrNotExist
		}
		_, err := runWithOperations(log.operations(), "vm", "stop", "-f", file)
		if err != nil || !reflect.DeepEqual(log.events, []string{"vm-list", "vm-stop/first", "vm-stop/second"}) {
			t.Fatalf("concurrent deletion was not ignored: events = %v, error = %v", log.events, err)
		}
	}
}

func TestStopFileDoesNotIgnoreListErrors(t *testing.T) {
	file := infrastructureFile(t, "vm: {dev: {}}")
	for _, failure := range []error{errors.New("manager unavailable"), os.ErrNotExist} {
		log := &operationLog{fail: map[string]error{"vm-list": failure}}
		_, err := runWithOperations(log.operations(), "vm", "stop", "-f", file)
		if !errors.Is(err, failure) || !reflect.DeepEqual(log.events, []string{"vm-list"}) {
			t.Fatalf("manager failure was ignored: events = %v, error = %v", log.events, err)
		}
	}
}

func TestStopPreservesNamedAndAllFailureBehavior(t *testing.T) {
	for _, selector := range []string{"dev", "--all"} {
		event := "vm-stop"
		if selector == "dev" {
			event += "/dev"
		}
		for _, failure := range []error{errors.New("stop failed"), os.ErrNotExist} {
			log := &operationLog{fail: map[string]error{event: failure}}
			_, err := runWithOperations(log.operations(), "vm", "stop", selector)
			if !errors.Is(err, failure) || !reflect.DeepEqual(log.events, []string{event}) {
				t.Fatalf("non-file failure behavior changed: events = %v, error = %v", log.events, err)
			}
		}
	}
}

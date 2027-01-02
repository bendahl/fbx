package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

func runVMCompletion(t *testing.T, ops operations, args ...string) string {
	t.Helper()
	root := newRootCommand(ops)
	var output, diagnostics bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&diagnostics)
	root.SetArgs(append([]string{"__complete", "vm"}, args...))
	if err := root.Execute(); err != nil {
		t.Fatalf("completion failed: %v: %s", err, diagnostics.String())
	}
	// Cobra emits one diagnostic line; the callback should not print errors or VM details.
	if !strings.HasPrefix(diagnostics.String(), "Completion ended with directive: ") || strings.Count(diagnostics.String(), "\n") != 1 {
		t.Fatalf("unexpected completion diagnostics: %q", diagnostics.String())
	}
	return output.String()
}

func TestVMNameCompletion(t *testing.T) {
	for _, test := range []struct {
		action, prefix, want string
	}{
		{"start", "", "alpha\ndev-z\nzeta\n"},
		{"stop", "", "beta\ndev-a\n"},
		{"delete", "", "alpha\nbeta\ndev-a\ndev-z\nzeta\n"},
		{"start", "dev", "dev-z\n"},
		{"stop", "dev", "dev-a\n"},
		{"delete", "dev", "dev-a\ndev-z\n"},
		{"start", "missing", ""},
		{"stop", "missing", ""},
		{"delete", "missing", ""},
		{"start", "Dev", ""},
		{"stop", "Dev", ""},
		{"delete", "Dev", ""},
	} {
		t.Run(test.action+"/"+test.prefix, func(t *testing.T) {
			log := &operationLog{vms: []manager.Instance{
				{Name: "zeta"},
				{Name: "beta", Running: true},
				{Name: "dev-z"},
				{Name: "alpha"},
				{Name: "dev-a", Running: true},
			}}
			output := runVMCompletion(t, log.operations(), test.action, test.prefix)
			want := test.want + fmt.Sprintf(":%d\n", cobra.ShellCompDirectiveNoFileComp)
			if output != want || !reflect.DeepEqual(log.events, []string{"vm-list"}) {
				t.Fatalf("output = %q, want %q; events = %v", output, want, log.events)
			}
		})
	}
}

func TestVMNameCompletionEmptyStates(t *testing.T) {
	for _, test := range []struct {
		action string
		vms    []manager.Instance
	}{
		{action: "start"},
		{action: "stop"},
		{action: "delete"},
		{action: "start", vms: []manager.Instance{{Name: "dev", Running: true}}},
		{action: "stop", vms: []manager.Instance{{Name: "dev"}}},
	} {
		log := &operationLog{vms: test.vms}
		want := fmt.Sprintf(":%d\n", cobra.ShellCompDirectiveNoFileComp)
		if output := runVMCompletion(t, log.operations(), test.action, ""); output != want {
			t.Fatalf("%s with %v: output = %q, want %q", test.action, test.vms, output, want)
		}
	}
}

func TestVMNameCompletionSkipsSelectedVMs(t *testing.T) {
	for _, action := range []string{"start", "stop", "delete"} {
		selectors := [][]string{{"dev"}, {"--all"}, {"--all=false"}}
		if action != "delete" {
			selectors = append(selectors, []string{"--file", "missing.yaml"}, []string{"-f", "missing.yaml"}, []string{"--file="})
		}
		for _, selector := range selectors {
			t.Run(action+"/"+strings.Join(selector, " "), func(t *testing.T) {
				log := &operationLog{vms: []manager.Instance{{Name: "other"}}}
				args := append([]string{action}, selector...)
				output := runVMCompletion(t, log.operations(), append(args, "")...)
				want := fmt.Sprintf(":%d\n", cobra.ShellCompDirectiveNoFileComp)
				if output != want || len(log.events) != 0 {
					t.Fatalf("output = %q, want %q; events = %v", output, want, log.events)
				}
			})
		}
	}
}

func TestVMNameCompletionPreservesFlagCompletion(t *testing.T) {
	for _, action := range []string{"start", "stop"} {
		for _, flag := range []string{"--file", "-f"} {
			log := new(operationLog)
			output := runVMCompletion(t, log.operations(), action, flag, "")
			want := fmt.Sprintf("yaml\nyml\n:%d\n", cobra.ShellCompDirectiveFilterFileExt)
			if output != want || len(log.events) != 0 {
				t.Fatalf("%s %s: output = %q, want %q; events = %v", action, flag, output, want, log.events)
			}
		}
	}

	for _, action := range []string{"start", "stop", "delete"} {
		log := new(operationLog)
		output := runVMCompletion(t, log.operations(), action, "--a")
		if !strings.Contains(output, "--all\t") || len(log.events) != 0 {
			t.Fatalf("%s: flag completion changed: output = %q; events = %v", action, output, log.events)
		}
	}
}

func TestVMNameCompletionManagerFailure(t *testing.T) {
	for _, action := range []string{"start", "stop", "delete"} {
		log := &operationLog{
			vms:  []manager.Instance{{Name: "dev"}},
			fail: map[string]error{"vm-list": errors.New("manager unavailable")},
		}
		output := runVMCompletion(t, log.operations(), action, "")
		want := fmt.Sprintf(":%d\n", cobra.ShellCompDirectiveError|cobra.ShellCompDirectiveNoFileComp)
		if output != want || !reflect.DeepEqual(log.events, []string{"vm-list"}) {
			t.Fatalf("%s: output = %q, want %q; events = %v", action, output, want, log.events)
		}
	}
}

func TestVMNameCompletionDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, parentTimeout := range []time.Duration{time.Minute, 100 * time.Millisecond} {
			ctx, cancel := context.WithTimeout(context.Background(), parentTimeout)
			command := newStartCommand(operations{
				call: func(ctx context.Context, request manager.Request) (manager.Response, error) {
					if !reflect.DeepEqual(request, manager.Request{Action: "vm-list"}) {
						t.Fatalf("unexpected request: %v", request)
					}
					<-ctx.Done()
					return manager.Response{}, ctx.Err()
				},
			})
			command.SetContext(ctx)
			start := time.Now()
			names, directive := command.ValidArgsFunction(command, nil, "")
			cancel()
			if elapsed := time.Since(start); elapsed != min(time.Second, parentTimeout) {
				t.Fatalf("completion took %v", elapsed)
			}
			if len(names) != 0 || directive != cobra.ShellCompDirectiveError|cobra.ShellCompDirectiveNoFileComp {
				t.Fatalf("names = %v, directive = %v", names, directive)
			}
		}
	})
}

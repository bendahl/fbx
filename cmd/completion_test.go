package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

func runCompletion(t *testing.T, ops operations, args ...string) string {
	t.Helper()
	root := newRootCommand(ops)
	var output, diagnostics bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&diagnostics)
	root.SetArgs(append([]string{"__complete"}, args...))
	if err := root.Execute(); err != nil {
		t.Fatalf("completion failed: %v: %s", err, diagnostics.String())
	}
	// Cobra emits one diagnostic line; callbacks should not print source errors or details.
	if !strings.HasPrefix(diagnostics.String(), "Completion ended with directive: ") || strings.Count(diagnostics.String(), "\n") != 1 {
		t.Fatalf("unexpected completion diagnostics: %q", diagnostics.String())
	}
	return output.String()
}

func TestNetworkDeleteCompletion(t *testing.T) {
	for _, test := range []struct {
		name, prefix, want string
		empty, failure     bool
	}{
		{name: "all names", want: "alpha\ndev-a\ndev-z\nzeta\n"},
		{name: "prefix", prefix: "dev", want: "dev-a\ndev-z\n"},
		{name: "no match", prefix: "missing"},
		{name: "case sensitive", prefix: "Dev"},
		{name: "empty registry", empty: true},
		{name: "manager failure", failure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			ops := operations{call: func(_ context.Context, request manager.Request) (manager.Response, error) {
				calls++
				if !reflect.DeepEqual(request, manager.Request{Action: "network-list"}) {
					t.Fatalf("unexpected request: %v", request)
				}
				res := manager.Response{Networks: []manager.Subnet{
					{Name: "zeta"}, {Name: "dev-z"}, {Name: "alpha"}, {Name: "dev-a"},
				}}
				if test.empty {
					res.Networks = nil
				}
				if test.failure {
					return res, errors.New("manager unavailable")
				}
				return res, nil
			}}
			directive := cobra.ShellCompDirectiveNoFileComp
			if test.failure {
				directive |= cobra.ShellCompDirectiveError
			}
			want := test.want + fmt.Sprintf(":%d\n", directive)
			output := runCompletion(t, ops, "network", "delete", test.prefix)
			if output != want || calls != 1 {
				t.Fatalf("output = %q, want %q; calls = %d", output, want, calls)
			}
		})
	}
}

func TestImageDeleteCompletion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".local", "share", "fcimages", "images")
	for _, name := range []string{"ubuntu:24", "debian:13", "debian:12", "untagged", ".image-stage"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "file:1"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "debian:13"), filepath.Join(dir, "alias:1")); err != nil {
		t.Fatal(err)
	}
	ops := operations{call: func(context.Context, manager.Request) (manager.Response, error) {
		t.Fatal("image completion must not query the manager")
		return manager.Response{}, nil
	}}
	for _, test := range []struct{ prefix, want string }{
		{"", "debian:12\ndebian:13\nubuntu:24\n"},
		{"deb", "debian:12\ndebian:13\n"},
		{"debian:", "debian:12\ndebian:13\n"},
		{"debian:1", "debian:12\ndebian:13\n"},
		{"debian:13", "debian:13\n"},
		{"missing", ""},
		{"Debian", ""},
	} {
		output := runCompletion(t, ops, "image", "delete", test.prefix)
		want := test.want + fmt.Sprintf(":%d\n", cobra.ShellCompDirectiveNoFileComp)
		if output != want {
			t.Fatalf("prefix %q: output = %q, want %q", test.prefix, output, want)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 7 {
		t.Fatalf("completion changed the image registry: entries = %v, error = %v", entries, err)
	}
}

func TestImageDeleteCompletionRegistryErrors(t *testing.T) {
	for _, state := range []string{"missing", "empty", "unreadable", "missing home"} {
		t.Run(state, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			dir := filepath.Join(home, ".local", "share", "fcimages", "images")
			if state == "empty" {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if state == "unreadable" {
				// A regular file gives a deterministic ReadDir error even when run as root.
				if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dir, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if state == "missing home" {
				t.Setenv("HOME", "")
			}
			directive := cobra.ShellCompDirectiveNoFileComp
			if state == "unreadable" || state == "missing home" {
				directive |= cobra.ShellCompDirectiveError
			}
			output := runCompletion(t, operations{}, "image", "delete", "")
			if want := fmt.Sprintf(":%d\n", directive); output != want {
				t.Fatalf("output = %q, want %q", output, want)
			}
		})
	}
}

func TestResourceDeleteCompletionSelectors(t *testing.T) {
	// A broken registry ensures image selectors and flag completion bypass listing.
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".local"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ops := operations{call: func(context.Context, manager.Request) (manager.Response, error) {
		t.Fatal("selected resource or flag completion must not query the manager")
		return manager.Response{}, nil
	}}
	for _, group := range []string{"network", "image"} {
		for _, selector := range []string{"dev", "--all", "--all=false"} {
			output := runCompletion(t, ops, group, "delete", selector, "")
			if want := fmt.Sprintf(":%d\n", cobra.ShellCompDirectiveNoFileComp); output != want {
				t.Fatalf("%s %s: output = %q, want %q", group, selector, output, want)
			}
		}
		if output := runCompletion(t, ops, group, "delete", "--a"); !strings.Contains(output, "--all\t") {
			t.Fatalf("%s: --all flag completion missing: %q", group, output)
		}
	}
}

func TestNetworkDeleteCompletionDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, parentTimeout := range []time.Duration{time.Minute, 100 * time.Millisecond} {
			ctx, cancel := context.WithTimeout(context.Background(), parentTimeout)
			root := newRootCommand(operations{
				call: func(ctx context.Context, request manager.Request) (manager.Response, error) {
					if !reflect.DeepEqual(request, manager.Request{Action: "network-list"}) {
						t.Fatalf("unexpected request: %v", request)
					}
					<-ctx.Done()
					return manager.Response{}, ctx.Err()
				},
			})
			command, _, err := root.Find([]string{"network", "delete"})
			if err != nil {
				t.Fatal(err)
			}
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

package config_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fbx/pkg/config"
	"fbx/pkg/provisioner"
	"fbx/pkg/provisioner/bash"
	"fbx/pkg/provisioner/script"
	"fbx/pkg/provisioner/transfer"
)

func TestProvisionerStepValidateName(t *testing.T) {
	for _, tc := range []struct {
		name, value, errorHint string
	}{
		{"empty", "", "name"},
		{"whitespace only", " \t\n", "name"},
		{"descriptive label", " Install tools (step 1)! ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := provisionerCases("setup.sh")[0].step
			step.Name = tc.value
			checkStepValidation(t, step, tc.errorHint)
		})
	}
}

func TestProvisionerStepValidateTypeAndBecome(t *testing.T) {
	for _, tc := range provisionerCases("setup.sh") {
		for _, become := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/become=%t", tc.step.Name, become), func(t *testing.T) {
				step := tc.step
				step.Become = become
				var hint string
				if become && (step.Cp != nil || step.Download != nil) {
					hint = "become"
				}
				checkStepValidation(t, step, hint)
			})
		}
	}
}

func TestProvisionerStepValidateRejectsAmbiguousTypes(t *testing.T) {
	for _, tc := range []struct {
		name string
		step config.ProvisionerStep
	}{
		{"no type", config.ProvisionerStep{}},
		{"two command types", config.ProvisionerStep{Bash: &bash.Config{}, Script: &script.Config{}}},
		{"command and transfer", config.ProvisionerStep{Bash: &bash.Config{}, Cp: &transfer.Config{}}},
		{"two transfer types", config.ProvisionerStep{Cp: &transfer.Config{}, Download: &transfer.Config{}}},
		{"all types", config.ProvisionerStep{Bash: &bash.Config{}, Script: &script.Config{}, Cp: &transfer.Config{}, Download: &transfer.Config{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.step.Name = "fixture"
			checkStepValidation(t, tc.step, "exactly one")
		})
	}
}

func TestProvisionerStepValidateDelegates(t *testing.T) {
	for _, tc := range []struct {
		name, errorHint string
		step            config.ProvisionerStep
	}{
		{"bash", "bash.commands", config.ProvisionerStep{Bash: &bash.Config{}}},
		{"script", "script.scripts", config.ProvisionerStep{Script: &script.Config{}}},
		{"cp", "from and to", config.ProvisionerStep{Cp: &transfer.Config{To: "/guest/output"}}},
		{"download", "from and to", config.ProvisionerStep{Download: &transfer.Config{From: "/guest/input"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.step.Name = "fixture"
			checkStepValidation(t, tc.step, tc.errorHint)
		})
	}
}

func TestProvisionerStepNewPlansOffline(t *testing.T) {
	// This file deliberately does not exist: preview must not require local scripts.
	missingScript := filepath.Join(t.TempDir(), "missing.sh")
	for _, tc := range provisionerCases(missingScript) {
		t.Run(tc.step.Name, func(t *testing.T) {
			task, err := tc.step.New(provisioner.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if task == nil {
				t.Fatal("New returned a nil provisioner on success")
			}
			var plan bytes.Buffer
			if err := task.Plan(t.Context(), &plan); err != nil {
				t.Fatal(err)
			}
			for _, hint := range tc.planHints {
				if !strings.Contains(plan.String(), hint) {
					t.Errorf("plan %q lacks expected content %q", plan.String(), hint)
				}
			}
		})
	}
}

func TestProvisionerStepNewRejectsInvalidSteps(t *testing.T) {
	for _, tc := range []struct {
		name, errorHint string
		step            config.ProvisionerStep
	}{
		{"missing name", "name", config.ProvisionerStep{Bash: &bash.Config{Commands: []string{"echo fixture"}}}},
		{"no type", "exactly one", config.ProvisionerStep{Name: "fixture"}},
		{"conflicting types", "exactly one", config.ProvisionerStep{Name: "fixture", Bash: &bash.Config{Commands: []string{"echo fixture"}}, Script: &script.Config{Scripts: []string{"setup.sh"}}}},
		{"invalid child", "bash.commands", config.ProvisionerStep{Name: "fixture", Bash: &bash.Config{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote := &provisionerRemote{}
			task, err := tc.step.New(provisioner.Options{Remote: remote})
			if err == nil || !strings.Contains(err.Error(), tc.errorHint) {
				t.Errorf("New error = %v, want guidance %q", err, tc.errorHint)
			}
			if task != nil {
				t.Error("New returned a provisioner for an invalid step")
			}
			if len(remote.commands) != 0 {
				t.Error("New performed remote work for an invalid step")
			}
		})
	}
}

func TestProvisionerStepNewPropagatesConstructorErrors(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name, errorHint string
		step            config.ProvisionerStep
		wantMissing     bool
	}{
		{"missing script", "", config.ProvisionerStep{Script: &script.Config{Scripts: []string{filepath.Join(dir, "missing.sh")}}}, true},
		{"script is a directory", "regular file", config.ProvisionerStep{Script: &script.Config{Scripts: []string{dir}}}, false},
		{"cp without transport", "file transfer", config.ProvisionerStep{Cp: &transfer.Config{From: "input", To: "/guest/output"}}, false},
		{"download without transport", "file transfer", config.ProvisionerStep{Download: &transfer.Config{From: "/guest/input", To: "output"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.step.Name = "fixture"
			checkStepValidation(t, tc.step, "")
			remote := &provisionerRemote{} // Implements Run, but not transfer.Transport.
			task, err := tc.step.New(provisioner.Options{Remote: remote})
			if err == nil {
				t.Fatal("New accepted an unsupported construction")
			}
			if tc.wantMissing && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("New error = %v, want a file-not-found error", err)
			}
			if tc.errorHint != "" && !strings.Contains(err.Error(), tc.errorHint) {
				t.Errorf("New error %q lacks guidance %q", err, tc.errorHint)
			}
			if task != nil {
				t.Error("New returned a provisioner after a constructor error")
			}
			if len(remote.commands) != 0 {
				t.Error("New performed remote work during construction")
			}
		})
	}
}

func TestProvisionerStepNewUsesStepBecome(t *testing.T) {
	scriptPath := filepath.Join(t.TempDir(), "setup.sh")
	if err := os.WriteFile(scriptPath, []byte("echo fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range provisionerCases(scriptPath) {
		if tc.step.Bash == nil && tc.step.Script == nil {
			continue
		}
		for _, become := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/become=%t", tc.step.Name, become), func(t *testing.T) {
				step := tc.step
				step.Become = become
				remote := &provisionerRemote{}
				opts := provisioner.Options{Remote: remote, Become: !become}
				task, err := step.New(opts)
				if err != nil {
					t.Fatal(err)
				}
				if len(remote.commands) != 0 {
					t.Error("New performed remote work during construction")
				}
				if err := task.Apply(t.Context(), io.Discard, io.Discard); err != nil {
					t.Fatal(err)
				}
				if len(remote.executions) != 1 {
					t.Fatalf("recorded %d executions, want one", len(remote.executions))
				}
				if elevated := strings.HasPrefix(remote.executions[0], "sudo "); elevated != become {
					t.Errorf("execution elevation = %t, want step become=%t", elevated, become)
				}
				if opts.Become != !become || opts.Remote != remote {
					t.Error("New changed the caller's options")
				}
			})
		}
	}
}

func TestProvisionerStepNewForwardsTransferOptions(t *testing.T) {
	for _, tc := range provisionerCases("setup.sh") {
		if tc.step.Cp == nil && tc.step.Download == nil {
			continue
		}
		t.Run(tc.step.Name, func(t *testing.T) {
			remote := &provisionerTransferRemote{}
			// The step's default false must override the caller's true, also for transfers.
			opts := provisioner.Options{Remote: remote, Become: true}
			task, err := tc.step.New(opts)
			if err != nil {
				t.Fatal(err)
			}
			if len(remote.commands) != 0 || len(remote.transfers) != 0 {
				t.Error("New performed remote work during construction")
			}
			if err := task.Apply(t.Context(), io.Discard, io.Discard); err != nil {
				t.Fatal(err)
			}
			want := transferCall{from: "host-input", to: "/guest/output", recursive: true}
			if tc.step.Download != nil {
				want = transferCall{from: "/guest/input", to: "host-output", download: true}
			}
			if !reflect.DeepEqual(remote.transfers, []transferCall{want}) {
				t.Errorf("transfers = %+v, want %+v", remote.transfers, want)
			}
			if !opts.Become {
				t.Error("New changed the caller's become option")
			}
		})
	}
}

func TestProvisionerStepYAMLFields(t *testing.T) {
	path := writeYAML(t, `provisioner:
  - name: bash
    become: true
    bash:
      commands: [echo provisioner-marker]
  - name: script
    script:
      scripts: [setup.sh]
      target_dir: /opt/staging
      cleanup: false
  - name: cp
    cp:
      from: host-input
      to: /guest/output
      recursive: true
  - name: download
    download:
      from: /guest/input
      to: host-output
`)
	var got struct {
		Provisioner []config.ProvisionerStep `yaml:"provisioner"`
	}
	if err := config.Load(path, &got); err != nil {
		t.Fatal(err)
	}
	var want []config.ProvisionerStep
	for _, tc := range provisionerCases("setup.sh") {
		want = append(want, tc.step)
	}
	want[0].Become = true
	want[1].Script.TargetDir = "/opt/staging"
	cleanup := false
	want[1].Script.Cleanup = &cleanup
	if !reflect.DeepEqual(got.Provisioner, want) {
		t.Errorf("decoded steps = %+v, want %+v", got.Provisioner, want)
	}
}

type provisionerCase struct {
	step      config.ProvisionerStep
	planHints []string
}

func provisionerCases(scriptPath string) []provisionerCase {
	return []provisionerCase{
		{
			step:      config.ProvisionerStep{Name: "bash", Bash: &bash.Config{Commands: []string{"echo provisioner-marker"}}},
			planHints: []string{"echo provisioner-marker"},
		},
		{
			step:      config.ProvisionerStep{Name: "script", Script: &script.Config{Scripts: []string{scriptPath}}},
			planHints: []string{"Upload", scriptPath, "execute"},
		},
		{
			step:      config.ProvisionerStep{Name: "cp", Cp: &transfer.Config{From: "host-input", To: "/guest/output", Recursive: true}},
			planHints: []string{"Copy host", "host-input", "to guest", "/guest/output"},
		},
		{
			step:      config.ProvisionerStep{Name: "download", Download: &transfer.Config{From: "/guest/input", To: "host-output"}},
			planHints: []string{"Download guest", "/guest/input", "to host", "host-output"},
		},
	}
}

func checkStepValidation(t *testing.T, step config.ProvisionerStep, errorHint string) {
	t.Helper()
	err := step.Validate()
	if errorHint == "" {
		if err != nil {
			t.Errorf("valid step rejected: %v", err)
		}
	} else if err == nil || !strings.Contains(err.Error(), errorHint) {
		t.Errorf("Validate error = %v, want guidance %q", err, errorHint)
	}
}

// These fakes only record requests; they never execute commands or copy files.
type provisionerRemote struct {
	commands   []string
	executions []string
}

func (r *provisionerRemote) Run(_ context.Context, command string, _ io.Reader, stdout, _ io.Writer) error {
	r.commands = append(r.commands, command)
	switch {
	case strings.Contains(command, "mktemp -d -- "):
		_, err := io.WriteString(stdout, "/tmp/firecracker-provision.fixture\n")
		return err
	case strings.HasPrefix(command, "umask 077; cat > "), strings.HasPrefix(command, "rm -rf -- "):
		return nil
	default:
		r.executions = append(r.executions, command)
		return nil
	}
}

type transferCall struct {
	from, to            string
	recursive, download bool
}

type provisionerTransferRemote struct {
	provisionerRemote
	transfers []transferCall
}

func (r *provisionerTransferRemote) Transfer(_ context.Context, from, to string, recursive, download bool) error {
	r.transfers = append(r.transfers, transferCall{from, to, recursive, download})
	return nil
}

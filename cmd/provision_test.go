package cmd

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestProvisionPlansTasksInOrder(t *testing.T) {
	file := infrastructureFile(t, `tasks:
  - name: Run commands
    become: true
    bash:
      commands: [echo task-marker]
  - name: Run script
    script:
      scripts: [setup.sh]
  - name: Upload file
    cp:
      from: host-input
      to: /guest/output
  - name: Download file
    download:
      from: /guest/input
      to: host-output
`)
	output, err := execute(t, "vm", "provision", "dev", file, "--plan", "--ask-become-pass")
	if err != nil {
		t.Fatalf("plan failed: %v: %s", err, output)
	}
	var names []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "> ") {
			names = append(names, line)
		}
	}
	want := "> \"Run commands\" (become=true)\n> \"Run script\" (become=false)\n> \"Upload file\" (become=false)\n> \"Download file\" (become=false)"
	if strings.Join(names, "\n") != want {
		t.Fatalf("unexpected task order or become flags: %s", output)
	}
	for _, hint := range []string{
		"echo task-marker", filepath.Join(filepath.Dir(file), "setup.sh"),
		filepath.Join(filepath.Dir(file), "host-input"), "/guest/output",
		"/guest/input", filepath.Join(filepath.Dir(file), "host-output"),
	} {
		if !strings.Contains(output, hint) {
			t.Errorf("plan lacks %q: %s", hint, output)
		}
	}
}

func TestProvisionRejectsInvalidTaskfiles(t *testing.T) {
	for _, tc := range []struct{ name, content, hint string }{
		{"missing tasks", "{}", "no tasks configured"},
		{"empty tasks", "tasks: []", "no tasks configured"},
		{"null tasks", "tasks: null", "no tasks configured"},
		{"old key", "provisioner: []", "field provisioner"},
		{"singular key", "task: []", "field task"},
		{"unknown field", "tasks: [{name: demo, unknown: value}]", "field unknown"},
		{"wrong type", "tasks: {}", "into []config.ProvisionerStep"},
		{"multiple documents", "tasks: []\n---\ntasks: []", "one YAML document"},
		{"invalid task", "tasks: [{name: demo}]", "exactly one"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := infrastructureFile(t, tc.content)
			output, err := execute(t, "vm", "provision", "dev", file, "--plan")
			if err == nil || !strings.Contains(err.Error(), tc.hint) {
				t.Fatalf("expected %q, got %v: %s", tc.hint, err, output)
			}
			if strings.HasPrefix(output, "> ") || strings.Contains(output, "\n> ") {
				t.Fatalf("invalid taskfile produced a task plan: %s", output)
			}
		})
	}
}

func TestProvisionExampleTaskfilesPlan(t *testing.T) {
	for _, file := range []string{
		"../examples/tasks/tasks.example.yaml",
		"../examples/dev-sandbox/provisioner.yaml",
		"../examples/dev-sandbox/provisioner-cp.yaml",
	} {
		t.Run(file, func(t *testing.T) {
			output, err := execute(t, "vm", "provision", "dev", file, "--plan")
			if err != nil || !strings.Contains(output, "> ") {
				t.Fatalf("example does not plan: %v: %s", err, output)
			}
		})
	}
}

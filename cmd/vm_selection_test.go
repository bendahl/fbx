package cmd

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestVMLifecycleRequiresExactlyOneSelector(t *testing.T) {
	for _, action := range []string{"start", "stop"} {
		t.Run(action, func(t *testing.T) {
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
					_, err := runWithOperations(log.operations(), append([]string{"vm", action}, args...)...)
					if err == nil || !strings.Contains(err.Error(), "exactly one") || len(log.events) != 0 {
						t.Fatalf("selector validation: events = %v, error = %v", log.events, err)
					}
				})
			}
			for _, args := range [][]string{{"-f", ""}, {"--file="}, {"-f"}} {
				log := new(operationLog)
				_, err := runWithOperations(log.operations(), append([]string{"vm", action}, args...)...)
				if err == nil || len(log.events) != 0 {
					t.Fatalf("empty file selector accepted: events = %v, error = %v", log.events, err)
				}
			}
		})
	}
}

func TestVMFileSelectionValidatesBeforeManagerOperations(t *testing.T) {
	for _, command := range [][]string{{"vm", "start"}, {"vm", "stop"}, {"stack", "stop"}, {"stack", "provision"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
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
				{"scalar taskfiles", "vm: {dev: {taskfiles: tasks.yaml}}", "[]string"},
				{"singular taskfile key", "vm: {dev: {taskfile: tasks.yaml}}", "field taskfile"},
				{"invalid taskfile entry type", "vm: {dev: {taskfiles: [{file: tasks.yaml}]}}", "string"},
				{"multiple documents", "vm: {first: {}}\n---\nvm: {second: {}}", "one YAML document"},
				{"invalid VM name after valid entry", "vm: {first: {}, z.invalid: {}}", "invalid VM name"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					log := new(operationLog)
					_, err := runWithOperations(log.operations(), command[0], command[1], "-f", infrastructureFile(t, tc.content))
					if err == nil || !strings.Contains(err.Error(), tc.hint) || len(log.events) != 0 {
						t.Fatalf("file validation: events = %v, error = %v", log.events, err)
					}
				})
			}
			for _, file := range []string{filepath.Join(t.TempDir(), "missing.yaml"), t.TempDir()} {
				log := new(operationLog)
				if _, err := runWithOperations(log.operations(), command[0], command[1], "-f", file); err == nil || len(log.events) != 0 {
					t.Fatalf("file read failure ignored: events = %v, error = %v", log.events, err)
				}
			}
		})
	}
}

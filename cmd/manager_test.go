package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestUpgradeManager(t *testing.T) {
	failure := errors.New("operation failed")
	for _, tc := range []struct {
		name, input            string
		required               bool
		failAt, calls, message string
		wantErr                bool
	}{
		{"default no", "\n", true, "", "", "Replace", true},
		{"EOF", "", true, "", "", "Replace", true},
		{"replace failed", "y\n", false, "replace", "replace", "Replace", true},
		{"no restart", "y\n", false, "", "replace check", "binary replaced", false},
		{"check failed", "y\n", false, "check", "replace check", "binary replaced", true},
		{"defer", "y\nn\n", true, "", "replace check", "Restart deferred", false},
		{"default defer", "y\n", true, "", "replace check", "Restart deferred", false},
		{"restart", "Y\ny\n", true, "", "replace check restart", "restart request completed", false},
		{"restart failed", "y\ny\n", true, "restart", "replace check restart", "binary replaced", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetIn(strings.NewReader(tc.input))
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			var calls []string
			record := func(operation string) error {
				calls = append(calls, operation)
				if operation == tc.failAt {
					return failure
				}
				return nil
			}
			err := upgradeManager(cmd,
				func(context.Context) error { return record("replace") },
				func(context.Context) (bool, error) { return tc.required, record("check") },
				func(context.Context) error { return record("restart") },
			)
			if (err != nil) != tc.wantErr || strings.Join(calls, " ") != tc.calls || !strings.Contains(output.String(), tc.message) {
				t.Fatalf("calls %v, error %v, output %q", calls, err, output.String())
			}
			if tc.failAt != "" && !errors.Is(err, failure) {
				t.Fatalf("lost failure: %v", err)
			}
		})
	}
}

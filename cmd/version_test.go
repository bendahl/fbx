package cmd

import (
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	output, err := execute(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "FBX CLI: ") || !strings.HasPrefix(lines[1], "FBX manager: ") {
		t.Fatalf("unexpected version output %q", output)
	}
}

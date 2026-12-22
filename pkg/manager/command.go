package manager

import (
	"context"
	"os"
	"os/exec"

	"fbx/pkg/host"
)

// processCommands isolates privileged command lookup and execution per process.
// Tests can replace these effects without installed host tools or global hooks;
// inherited files stay explicit so the disk's child descriptor can be verified.
type processCommands struct {
	resolve func(string) (string, error)
	run     func(context.Context, string, []string, []*os.File) ([]byte, error)
}

// withDefaults resolves native behavior on a copy, preserving zero-value use and
// leaving each process's injected operations unchanged.
func (c processCommands) withDefaults() processCommands {
	if c.resolve == nil {
		c.resolve = host.Tool
	}
	if c.run == nil {
		c.run = runProcessCommand
	}
	return c
}

// runProcessCommand is the native adapter. ExtraFiles become child descriptors
// starting at 3; callers choose the context and receive combined diagnostics.
func runProcessCommand(ctx context.Context, executable string, args []string, files []*os.File) ([]byte, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.ExtraFiles = files
	return cmd.CombinedOutput()
}

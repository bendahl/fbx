package manager

import (
	"context"
	"os"
	"syscall"
)

// processCleanup isolates per-VM resource effects so tests need no mounts or
// network privileges. File descriptors and process termination remain real;
// removeAll is replaceable only to exercise deletion failures deterministically.
type processCleanup struct {
	linkExists func(string) bool
	tool       func(context.Context, string, ...string) ([]byte, error)
	unmount    func(string, int) error
	removeAll  func(string) error
}

// withDefaults keeps native cleanup available to zero-value processes without
// mutating their injected operations or introducing package-level test hooks.
func (c processCleanup) withDefaults() processCleanup {
	if c.linkExists == nil {
		c.linkExists = linkExists
	}
	if c.tool == nil {
		c.tool = tool
	}
	if c.unmount == nil {
		c.unmount = syscall.Unmount
	}
	if c.removeAll == nil {
		c.removeAll = os.RemoveAll
	}
	return c
}

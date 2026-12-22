package manager

import (
	"context"
	"os"
)

// stopOperations isolates shutdown requests and privileged cleanup per server.
// Internal filesystem roots let tests use real alias files and jails in temporary
// directories; production keeps the existing host paths and native operations.
type stopOperations struct {
	api       func(context.Context, string, string, string, any) error
	close     func(*process) error
	tool      func(context.Context, string, ...string) ([]byte, error)
	removeAll func(string) error
	sysfsRoot string
	jailBase  string
}

// withDefaults supplies native shutdown behavior on a copy, preserving zero-value
// servers and avoiding mutable global hooks or production timer substitutions.
func (o stopOperations) withDefaults() stopOperations {
	if o.api == nil {
		o.api = api
	}
	if o.close == nil {
		o.close = (*process).close
	}
	if o.tool == nil {
		o.tool = tool
	}
	if o.removeAll == nil {
		o.removeAll = os.RemoveAll
	}
	if o.sysfsRoot == "" {
		o.sysfsRoot = "/sys/class/net"
	}
	if o.jailBase == "" {
		o.jailBase = "/var/lib/fbx/jails"
	}
	return o
}

package manager

import (
	"context"
	"io"
	"net/netip"
	"os/exec"

	"fbx/pkg/host"
)

// networkCommands keeps trusted executable lookup and command execution local to
// an operation. Tests can record arguments and nftables input without host tools.
type networkCommands struct {
	resolve func(string) (string, error)
	run     func(context.Context, string, []string, io.Reader) ([]byte, error)
}

func (c networkCommands) withDefaults() networkCommands {
	if c.resolve == nil {
		c.resolve = host.Tool
	}
	if c.run == nil {
		c.run = runNetworkCommand
	}
	return c
}

// runNetworkCommand retains native context cancellation, combined diagnostics
// and optional stdin. An owned test subprocess exercises it without ip or nft.
func runNetworkCommand(ctx context.Context, executable string, args []string, input io.Reader) ([]byte, error) {
	command := exec.CommandContext(ctx, executable, args...)
	command.Stdin = input
	return command.CombinedOutput()
}

// networkOperations replaces privileged commands and internal filesystem paths
// per operation. Alias and forwarding reads stay real against temporary fixtures.
type networkOperations struct {
	commands       networkCommands
	sysfsRoot      string
	forwardingPath string
}

func (o networkOperations) withDefaults() networkOperations {
	o.commands = o.commands.withDefaults()
	if o.sysfsRoot == "" {
		o.sysfsRoot = "/sys/class/net"
	}
	if o.forwardingPath == "" {
		o.forwardingPath = "/proc/sys/net/ipv4/ip_forward"
	}
	return o
}

// networkRegistration isolates route checks, identity generation and persistence
// per server. Defaults retain the same host checks, token and atomic state save.
type networkRegistration struct {
	routesOverlap func(context.Context, netip.Prefix, string) error
	newID         func() (string, error)
	save          func() error
}

func (o networkRegistration) withDefaults(saveState func() error) networkRegistration {
	if o.routesOverlap == nil {
		o.routesOverlap = routesOverlap
	}
	if o.newID == nil {
		o.newID = token
	}
	if o.save == nil {
		o.save = saveState
	}
	return o
}

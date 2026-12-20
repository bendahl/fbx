package cmd

import (
	"errors"

	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

// NewRootCommand constructs the FBX CLI and its internal service entry point.
func NewRootCommand() *cobra.Command {
	return newRootCommand(localOperations())
}

func newRootCommand(ops operations) *cobra.Command {
	root := commandGroup("fbx", "Manage local Firecracker microVMs")
	serve := &cobra.Command{
		Use:          "__serve",
		Hidden:       true,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return manager.Serve(cmd.Context())
		},
	}
	root.AddCommand(newFirecrackerCommand(), newManagerCommand(), newVMCommand(ops), newImageCommand(), newNetworkCommand(), newVersionCommand(), newFileCommand("apply", ops), newFileCommand("delete", ops), serve)
	return root
}

func commandGroup(name, description string) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: description,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return errors.New("a subcommand is required")
		},
	}
}

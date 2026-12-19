package cmd

import (
	"fmt"

	"fbx/pkg/release"

	"github.com/spf13/cobra"
)

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the FBX CLI and installed manager versions",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "FBX CLI: %s\nFBX manager: %s\n", release.CLIVersion(), release.ManagerVersion())
		},
	}
}

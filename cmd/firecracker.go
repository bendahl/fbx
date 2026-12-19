package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"fbx/pkg/host"
	"fbx/pkg/release"

	"github.com/spf13/cobra"
)

func newFirecrackerCommand() *cobra.Command {
	group := commandGroup("firecracker", "Manage Firecracker and the FBX service")
	group.AddCommand(
		&cobra.Command{
			Use: "status", Short: "Show the FBX service status", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				status, err := release.Status(cmd.Context())
				if err == nil {
					fmt.Fprintln(cmd.OutOrStdout(), status)
				}
				return err
			},
		},
		&cobra.Command{
			Use: "version", Short: "Show the installed Firecracker version", Args: cobra.NoArgs,
			Run: func(cmd *cobra.Command, _ []string) {
				fmt.Fprintln(cmd.OutOrStdout(), getFirecrackerVersion())
			},
		},
		&cobra.Command{
			Use: "install", Short: "Install Firecracker and the FBX service", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return release.Install(cmd.Context(), false)
			},
		},
		&cobra.Command{
			Use: "upgrade", Short: "Upgrade Firecracker and the jailer", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return release.Install(cmd.Context(), true)
			},
		},
		&cobra.Command{Use: "start", Short: "Start the FBX service", Args: cobra.NoArgs, RunE: runService},
		&cobra.Command{Use: "stop", Short: "Stop the FBX service", Args: cobra.NoArgs, RunE: runService},
	)
	return group
}

func runService(cmd *cobra.Command, _ []string) error {
	path, err := host.Tool("systemctl")
	if err != nil {
		return err
	}
	process := exec.CommandContext(cmd.Context(), path, cmd.Name(), release.Service)
	process.Stdin, process.Stdout, process.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	return process.Run()
}

func getFirecrackerVersion() string {
	ln, err := os.Readlink(filepath.Join(release.InstallDir, "current"))
	if err == nil {
		return ln
	}
	return "UNKNOWN"
}

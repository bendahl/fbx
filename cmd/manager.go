package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"

	"fbx/pkg/release"

	"github.com/spf13/cobra"
)

func newManagerCommand() *cobra.Command {
	group := commandGroup("manager", "Manage the FBX manager service")
	group.AddCommand(&cobra.Command{
		Use:   "upgrade",
		Short: "Replace the installed manager with this FBX executable",
		Long:  "Replace the installed manager with this FBX executable as root. If a different build is running, FBX asks before restarting the service and stopping its VMs.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			return upgradeManager(cmd, release.UpgradeManager, release.ManagerNeedsRestart, release.RestartManager)
		},
	})
	return group
}

func upgradeManager(
	cmd *cobra.Command,
	replace func(context.Context) error,
	needsRestart func(context.Context) (bool, error),
	restart func(context.Context) error,
) error {
	input := bufio.NewReader(cmd.InOrStdin())
	if !ask(cmd, input, "Replace the installed manager with this FBX executable?") {
		return errors.New("cancelled")
	}
	ctx := cmd.Context()
	if err := replace(ctx); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), "FBX manager binary replaced.")
	required, err := needsRestart(ctx)
	if err != nil {
		return fmt.Errorf("could not determine whether the manager needs a restart: %w", err)
	}
	if !required {
		return nil
	}
	if !ask(cmd, input, "Restarting stops all VMs managed by FBX. Restart fbx.service now?") {
		fmt.Fprintln(cmd.OutOrStdout(), "Restart deferred. The new manager will run on the next service start.")
		return nil
	}
	if err := restart(ctx); err != nil {
		return fmt.Errorf("manager binary replaced, but service restart failed: %w", err)
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Manager restart request completed.")
	return nil
}

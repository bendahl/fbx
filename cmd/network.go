package cmd

import (
	"fmt"

	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

func newNetworkCommand(ops operations) *cobra.Command {
	group := commandGroup("network", "Manage VM networks")
	list := &cobra.Command{
		Use:   "list",
		Short: "List registered networks",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			result, err := ops.call(cmd.Context(), manager.Request{Action: "network-list"})
			if err != nil {
				return err
			}
			for _, network := range result.Networks {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", network.Name, network.CIDR)
			}
			return nil
		},
	}
	create := &cobra.Command{
		Use:   "create <name> <CIDR>",
		Short: "Register a network",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := ops.call(cmd.Context(), manager.Request{
				Action: "network-create", Name: args[0], CIDR: args[1],
			})
			return err
		},
	}

	var all bool
	remove := &cobra.Command{
		Use:               "delete [name]",
		Short:             "Delete unused networks",
		Args:              nameOrAll(&all),
		ValidArgsFunction: ops.completeNetworkNames(),
		RunE: func(cmd *cobra.Command, args []string) error {
			request := manager.Request{Action: "network-delete", All: all}
			if all {
				if err := confirm(cmd, "networks"); err != nil {
					return err
				}
			} else {
				request.Name = args[0]
			}
			_, err := ops.call(cmd.Context(), request)
			return err
		},
	}
	remove.Flags().BoolVar(&all, "all", false, "delete every unused network")
	group.AddCommand(list, create, remove)
	return group
}

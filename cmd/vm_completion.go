package cmd

import (
	"context"
	"slices"
	"strings"
	"time"

	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

func (ops operations) completeVMNames(action string) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 || cmd.Flags().Changed("all") || cmd.Flags().Changed("file") {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		// Manager requests are serialized; a busy manager must not stall the shell.
		ctx, cancel := context.WithTimeout(cmd.Context(), time.Second)
		defer cancel()
		res, err := ops.call(ctx, manager.Request{Action: "vm-list"})
		if err != nil {
			return nil, cobra.ShellCompDirectiveError | cobra.ShellCompDirectiveNoFileComp
		}
		var names []string
		for _, v := range res.VMs {
			if action == "start" && v.Running || action == "stop" && !v.Running {
				continue
			}
			if strings.HasPrefix(v.Name, toComplete) {
				names = append(names, v.Name)
			}
		}
		slices.Sort(names)
		return names, cobra.ShellCompDirectiveNoFileComp
	}
}

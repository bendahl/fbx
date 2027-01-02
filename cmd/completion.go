package cmd

import (
	"context"
	"slices"
	"strings"
	"time"

	"fbx/pkg/images"
	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

func completeNames(list func(context.Context) ([]string, error)) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 || cmd.Flags().Changed("all") || cmd.Flags().Changed("file") {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		// Manager requests are serialized; a busy manager must not stall the shell.
		ctx, cancel := context.WithTimeout(cmd.Context(), time.Second)
		defer cancel()
		names, err := list(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveError | cobra.ShellCompDirectiveNoFileComp
		}
		var matches []string
		for _, name := range names {
			if strings.HasPrefix(name, toComplete) {
				matches = append(matches, name)
			}
		}
		slices.Sort(matches)
		return matches, cobra.ShellCompDirectiveNoFileComp
	}
}

func (ops operations) completeNetworkNames() cobra.CompletionFunc {
	return completeNames(func(ctx context.Context) ([]string, error) {
		res, err := ops.call(ctx, manager.Request{Action: "network-list"})
		if err != nil {
			return nil, err
		}
		var names []string
		for _, network := range res.Networks {
			names = append(names, network.Name)
		}
		return names, nil
	})
}

func completeImageNames() cobra.CompletionFunc {
	return completeNames(func(context.Context) ([]string, error) {
		return images.List()
	})
}

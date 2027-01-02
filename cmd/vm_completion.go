package cmd

import (
	"context"

	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

func (ops operations) completeVMNames(action string) cobra.CompletionFunc {
	return completeNames(func(ctx context.Context) ([]string, error) {
		res, err := ops.call(ctx, manager.Request{Action: "vm-list"})
		if err != nil {
			return nil, err
		}
		var names []string
		for _, v := range res.VMs {
			if action == "start" && v.Running || action == "stop" && !v.Running {
				continue
			}
			names = append(names, v.Name)
		}
		return names, nil
	})
}

package cmd

import (
	"errors"
	"fmt"
	"path/filepath"

	"fbx/pkg/config"
	"fbx/pkg/images"

	"github.com/spf13/cobra"
)

func newImageCommand() *cobra.Command {
	group := commandGroup("image", "Manage VM image templates")
	list := &cobra.Command{
		Use:   "list",
		Short: "List registered image templates",
		Args:  cobra.NoArgs,
		RunE:  listImages,
	}

	var digest string
	create := &cobra.Command{
		Use:   "create <source-url> <name>:<tag>",
		Short: "Register an image template",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return images.Create(cmd.Context(), args[1], config.Image{URL: args[0], Digest: digest})
		},
	}
	create.Flags().StringVar(&digest, "digest", "", "expected image digest (sha256:, sha512:, md5:)")

	var all bool
	remove := &cobra.Command{
		Use:               "delete [name:tag]",
		Short:             "Delete registered image templates",
		Args:              nameOrAll(&all),
		ValidArgsFunction: completeImageNames(),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all {
				return deleteAllImages(cmd)
			}
			return images.Delete(args[0])
		},
	}
	remove.Flags().BoolVar(&all, "all", false, "delete every registered image")
	group.AddCommand(list, create, remove)
	return group
}

func listImages(cmd *cobra.Command, _ []string) error {
	names, err := images.List()
	if err != nil {
		return err
	}
	home, err := images.Home()
	if err != nil {
		return err
	}
	for _, name := range names {
		fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", name, filepath.Join(home, "images", name, "kernel"))
	}
	return nil
}

func deleteAllImages(cmd *cobra.Command) error {
	if err := confirm(cmd, "images"); err != nil {
		return err
	}
	names, err := images.List()
	if err != nil {
		return err
	}
	var result error
	for _, name := range names {
		result = errors.Join(result, images.Delete(name))
	}
	return result
}

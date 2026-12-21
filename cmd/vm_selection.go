package cmd

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"fbx/pkg/config"

	"github.com/spf13/cobra"
)

// vmSelection selects a named VM, all registered VMs, or VM names from a file.
type vmSelection struct {
	all  bool
	file string
}

func (s *vmSelection) addFlags(cmd *cobra.Command, action string) {
	cmd.Flags().BoolVar(&s.all, "all", false, action+" all registered VMs")
	cmd.Flags().StringVarP(&s.file, "file", "f", "", action+" VM names listed in a YAML configuration")
	cmd.MarkFlagsMutuallyExclusive("all", "file")
	_ = cmd.MarkFlagFilename("file", "yaml", "yml")
}

func (s *vmSelection) validate(cmd *cobra.Command, args []string) error {
	selectors := len(args)
	for _, flag := range []string{"all", "file"} {
		if cmd.Flags().Changed(flag) {
			selectors++
		}
	}
	if selectors != 1 || (cmd.Flags().Changed("all") && !s.all) {
		return errors.New("specify exactly one VM name, --all, or --file")
	}
	if cmd.Flags().Changed("file") && s.file == "" {
		return errors.New("--file must name a YAML configuration")
	}
	return nil
}

func vmNamesFromFile(file string) ([]string, error) {
	var cfg config.File
	if err := config.Load(file, &cfg); err != nil {
		return nil, err
	}
	return vmNames(cfg)
}

func vmNames(cfg config.File) ([]string, error) {
	names := slices.Sorted(maps.Keys(cfg.VM))
	if len(names) == 0 {
		return nil, errors.New("file contains no VMs")
	}
	for _, name := range names {
		if !config.Name(name) {
			return nil, fmt.Errorf("invalid VM name %q", name)
		}
	}
	return names, nil
}

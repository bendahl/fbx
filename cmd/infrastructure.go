package cmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fbx/pkg/config"
	"fbx/pkg/images"
	"fbx/pkg/manager"
	"fbx/pkg/virtualmachine"

	"github.com/spf13/cobra"
)

// operations connects CLI orchestration to the manager and user-owned assets.
type operations struct {
	call          func(context.Context, manager.Request) (manager.Response, error)
	createVM      func(context.Context, string, config.VM) (manager.Instance, error)
	startVM       func(context.Context, string) (manager.Instance, error)
	provisionVM   func(*cobra.Command, []string, bool, bool, string) error
	createImage   func(context.Context, string, config.Image) error
	deleteImage   func(string) error
	removeVMDisks func([]manager.Instance) error
}

func localOperations() operations {
	return operations{
		call: manager.Call, createVM: virtualmachine.Create, startVM: virtualmachine.Start,
		provisionVM: provisionVM,
		createImage: images.Create, deleteImage: images.Delete,
		removeVMDisks: func(vms []manager.Instance) error { return removeVMDisks(vms, images.Home) },
	}
}

func removeVMDisks(vms []manager.Instance, home func() (string, error)) error {
	if len(vms) == 0 {
		return nil
	}
	base, err := home()
	if err != nil {
		return err
	}
	var result error
	for _, v := range vms {
		result = errors.Join(result, os.RemoveAll(filepath.Join(base, "vms", v.ID)))
	}
	return result
}

func (ops operations) deleteVMs(ctx context.Context, request manager.Request) error {
	res, err := ops.call(ctx, request)
	return errors.Join(err, ops.removeVMDisks(res.VMs))
}

func newStackCommand(ops operations) *cobra.Command {
	group := commandGroup("stack", "Manage infrastructure described in a YAML file")
	group.AddCommand(
		newStackFileCommand("create", ops), newStackFileCommand("start", ops),
		newStackFileCommand("stop", ops), newStackFileCommand("delete", ops),
		newStackFileCommand("provision", ops),
	)
	return group
}

func newStackFileCommand(action string, ops operations) *cobra.Command {
	var file string
	var provision bool
	var options provisionOptions
	short := "Create infrastructure from a YAML file without starting VMs"
	long := "Create all named networks, images and VMs in a YAML file. Existing VMs retain their saved settings; matching networks and images are reused. New VMs remain stopped until explicitly started."
	switch action {
	case "start":
		short = "Create infrastructure from a YAML file and start its VMs"
		long = "Create all named networks, images and VMs in a YAML file, then start the listed VMs in alphabetical order using their saved settings. Creation stops at the first failure without starting any VMs. After creation succeeds, startup attempts every listed VM and returns all failures. With --provision, run each VM's taskfiles in their listed order after all VMs start successfully."
	case "provision":
		short = "Provision VMs using taskfiles referenced in a YAML stack"
		long = "Run each VM's taskfiles in their listed order, in alphabetical VM-name order. Relative taskfile paths resolve from the stack file directory. VMs with no taskfiles are skipped. A failed taskfile stops that VM's remaining files; other VMs are still attempted and failures are collected. Existing VMs must be running; resources are not created or started."
	case "stop":
		short = "Stop VMs listed in a YAML file without deleting resources"
		long = "Stop running VMs named in a YAML file in alphabetical order. Missing and already stopped VMs are skipped; other stop failures are collected while remaining VMs are attempted. Creation settings are ignored. VM definitions, disks, IP reservations, images and networks are retained."
	case "delete":
		short = "Delete infrastructure listed in a YAML file"
		long = "Delete listed VMs and their disks, then listed networks and images. Missing resources are ignored. Resources omitted from the file are retained, and networks still referenced by other VMs cannot be deleted."
	}
	command := &cobra.Command{
		Use:     action,
		Short:   short,
		Long:    long,
		Example: "  fbx stack " + action + " -f machines.yaml",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if action == "start" && !provision && (cmd.Flags().Changed("ask-become-pass") || cmd.Flags().Changed("K") || cmd.Flags().Changed("identity")) {
				return errors.New("provisioning options require --provision")
			}
			if file == "" {
				return errors.New("--file must name a YAML configuration")
			}
			var cfg config.File
			if err := config.Load(file, &cfg); err != nil {
				return err
			}
			if action == "stop" || action == "provision" {
				names, err := vmNames(cfg)
				if err != nil {
					return err
				}
				if action == "stop" {
					return ops.stopVMs(cmd, names)
				}
				return ops.provisionFile(cmd, file, cfg, options)
			}
			if err := validateResourceNames(cfg); err != nil {
				return err
			}
			if action == "delete" {
				return ops.deleteFile(cmd, cfg)
			}
			if err := ops.createFile(cmd, cfg); err != nil {
				return err
			}
			if action == "start" {
				if err := ops.startVMs(cmd, slices.Sorted(maps.Keys(cfg.VM)), true); err != nil {
					return err
				}
				if provision {
					return ops.provisionFile(cmd, file, cfg, options)
				}
			}
			return nil
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "YAML infrastructure configuration")
	_ = command.MarkFlagRequired("file")
	_ = command.MarkFlagFilename("file", "yaml", "yml")
	if action == "start" {
		command.Flags().BoolVar(&provision, "provision", false, "run referenced taskfiles after all VMs start successfully")
	}
	if action == "start" || action == "provision" {
		options.addFlags(command, action == "provision")
	}
	return command
}

func (ops operations) provisionFile(cmd *cobra.Command, file string, cfg config.File, options provisionOptions) error {
	abs, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	var result error
	for _, name := range slices.Sorted(maps.Keys(cfg.VM)) {
		taskfiles := cfg.VM[name].TaskFiles
		if len(taskfiles) == 0 {
			continue
		}
		fmt.Fprintf(cmd.OutOrStdout(), "vm/%s provisioning\n", name)
		for i, taskfile := range taskfiles {
			if strings.TrimSpace(taskfile) == "" {
				result = errors.Join(result, fmt.Errorf("provision %s: taskfiles entry %d must name a YAML file", name, i+1))
				break
			}
			if !filepath.IsAbs(taskfile) {
				taskfile = filepath.Join(filepath.Dir(abs), taskfile)
			}
			if err := ops.provisionVM(cmd, []string{name, taskfile}, options.ask, options.plan, options.identity); err != nil {
				result = errors.Join(result, fmt.Errorf("provision %s: taskfile %q: %w", name, taskfile, err))
				break
			}
		}
	}
	return result
}

// Validate every name before making changes, including names used only by delete.
func validateResourceNames(cfg config.File) error {
	if len(cfg.Network)+len(cfg.Image)+len(cfg.VM) == 0 {
		return errors.New("file contains no infrastructure")
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Network)) {
		if !config.Name(name) {
			return fmt.Errorf("invalid network name %q", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Image)) {
		if !config.ImageName(name) {
			return fmt.Errorf("invalid image name %q: expected name:tag", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.VM)) {
		if !config.Name(name) {
			return fmt.Errorf("invalid VM name %q", name)
		}
	}
	return nil
}

func (ops operations) createFile(cmd *cobra.Command, cfg config.File) error {
	ctx := cmd.Context()
	for _, name := range slices.Sorted(maps.Keys(cfg.Network)) {
		_, err := ops.call(ctx, manager.Request{Action: "network-create", Name: name, CIDR: cfg.Network[name].CIDR})
		if err != nil {
			return fmt.Errorf("create network %s: %w", name, err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "network/%s created\n", name)
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Image)) {
		if err := ops.createImage(ctx, name, cfg.Image[name]); err != nil {
			return fmt.Errorf("create image %s: %w", name, err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "image/%s created\n", name)
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.VM)) {
		if _, err := ops.createVM(ctx, name, cfg.VM[name]); err != nil {
			return fmt.Errorf("create VM %s: %w", name, err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "vm/%s created\n", name)
	}
	return nil
}

func (ops operations) deleteFile(cmd *cobra.Command, cfg config.File) error {
	ctx := cmd.Context()
	var result error
	record := func(kind, name string, err error) {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(cmd.OutOrStdout(), "%s/%s already absent\n", kind, name)
		} else if err != nil {
			result = errors.Join(result, fmt.Errorf("delete %s %s: %w", kind, name, err))
		} else {
			fmt.Fprintf(cmd.OutOrStdout(), "%s/%s deleted\n", kind, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.VM)) {
		record("vm", name, ops.deleteVMs(ctx, manager.Request{Action: "vm-delete", Name: name}))
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Network)) {
		_, err := ops.call(ctx, manager.Request{Action: "network-delete", Name: name})
		record("network", name, err)
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Image)) {
		record("image", name, ops.deleteImage(name))
	}
	return result
}

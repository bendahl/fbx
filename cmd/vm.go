package cmd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"fbx/pkg/config"
	"fbx/pkg/images"
	"fbx/pkg/manager"

	"github.com/spf13/cobra"
)

func newVMCommand(ops operations) *cobra.Command {
	group := commandGroup("vm", "Manage and provision virtual machines")
	list := &cobra.Command{
		Use:   "list",
		Short: "List virtual machines",
		Args:  cobra.NoArgs,
	}
	verbose := list.Flags().BoolP("verbose", "v", false, "include resource details")
	all := list.Flags().BoolP("all", "a", false, "include stopped VMs")
	hiddenBoolAlias(list, "a", all)
	hiddenBoolAlias(list, "v", verbose)
	list.RunE = func(cmd *cobra.Command, _ []string) error {
		return listVMs(cmd, *all, *verbose)
	}
	group.AddCommand(
		list, newCreateCommand(ops), newStartCommand(ops), newProvisionCommand(),
		newVMSelectionCommand("stop", "Stop virtual machines", ops),
		newVMSelectionCommand("delete", "Delete virtual machines and their disks", ops),
	)
	return group
}

func listVMs(cmd *cobra.Command, all, verbose bool) error {
	res, err := manager.Call(cmd.Context(), manager.Request{Action: "vm-list"})
	if err != nil {
		return err
	}
	for _, v := range res.VMs {
		if !all && !v.Running {
			continue
		}
		state := "stopped"
		if v.Running {
			state = "running"
		}
		if verbose {
			fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\t%s\t%d CPU\t%d MiB\t%.3f GB\n", v.Name, v.ID, state, v.IP, v.Spec.CPU, v.Spec.Mem, diskSize(v.ID))
		} else {
			fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", v.Name, v.ID, state)
		}
	}
	return nil
}

func newVMSelectionCommand(action, description string, ops operations) *cobra.Command {
	var all bool
	command := &cobra.Command{
		Use:   action + " [name]",
		Short: description,
		Args:  nameOrAll(&all),
		RunE: func(cmd *cobra.Command, args []string) error {
			request := manager.Request{Action: "vm-" + action, All: all}
			if !all {
				request.Name = args[0]
			}
			if action == "delete" {
				return ops.deleteVMs(cmd.Context(), request)
			}
			_, err := ops.call(cmd.Context(), request)
			return err
		},
	}
	command.Flags().BoolVar(&all, "all", false, "select all VMs")
	return command
}

func diskSize(id string) float64 {
	home, err := images.Home()
	if err != nil {
		return 0
	}
	st, err := os.Stat(filepath.Join(home, "vms", id, "rootfs.ext4"))
	if err != nil {
		return 0
	}
	return float64(st.Size()) / 1e9
}

func newCreateCommand(ops operations) *cobra.Command {
	var spec config.VM
	command := &cobra.Command{
		Use:     "create <name>",
		Short:   "Create a stopped virtual machine from command-line settings",
		Long:    "Reserve a VM and prepare its disk and seed without starting it. Images and named networks must already be registered. Existing VMs retain their saved settings.",
		Example: "  fbx vm create dev --image debian:13 --ssh-pubkey \"$(cat ~/.ssh/id_ed25519.pub)\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := ops.createVM(cmd.Context(), args[0], spec)
			if err == nil {
				printVM(cmd, v)
			}
			return err
		},
	}
	fs := command.Flags()
	fs.StringVar(&spec.Image, "image", "", "registered image name:tag")
	fs.StringVar(&spec.Network, "network", "", "registered network")
	fs.StringVar(&spec.IP, "ip", "", "guest IPv4 address")
	fs.IntVar(&spec.CPU, "cpu", 0, "number of vCPUs")
	fs.IntVar(&spec.Mem, "mem", 0, "guest RAM in MiB")
	fs.Int64Var(&spec.Disk, "disk", 0, "root disk capacity in GB")
	fs.StringVar(&spec.User, "user", "", "guest SSH user")
	fs.StringVar(&spec.Password, "password", "", "guest bcrypt password hash")
	fs.StringVar(&spec.SSHKey, "ssh-pubkey", "", "authorized OpenSSH public key")
	return command
}

func newStartCommand(ops operations) *cobra.Command {
	var all bool
	var file string
	command := &cobra.Command{
		Use:     "start [name]",
		Short:   "Start existing virtual machines",
		Long:    "Start existing VMs using exactly one selector: a name, --all for every registered VM, or --file for VM names listed in YAML. File settings never create or reconfigure resources. File-based startup attempts every listed VM and returns all failures. Create VMs first with fbx vm create or fbx apply.",
		Example: "  fbx vm start dev\n  fbx vm start --all\n  fbx vm start -f machines.yaml",
		Args: func(cmd *cobra.Command, args []string) error {
			selectors := len(args)
			for _, flag := range []string{"all", "file"} {
				if cmd.Flags().Changed(flag) {
					selectors++
				}
			}
			if selectors != 1 || (cmd.Flags().Changed("all") && !all) {
				return errors.New("specify exactly one VM name, --all, or --file")
			}
			if cmd.Flags().Changed("file") && file == "" {
				return errors.New("--file must name a YAML configuration")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			names := args
			fromFile := cmd.Flags().Changed("file")
			if fromFile {
				var cfg config.File
				if err := config.Load(file, &cfg); err != nil {
					return err
				}
				names = slices.Sorted(maps.Keys(cfg.VM))
				if len(names) == 0 {
					return errors.New("file contains no VMs")
				}
				for _, name := range names {
					if !config.Name(name) {
						return fmt.Errorf("invalid VM name %q", name)
					}
				}
			} else if all {
				res, err := ops.call(cmd.Context(), manager.Request{Action: "vm-list"})
				if err != nil {
					return err
				}
				for _, v := range res.VMs {
					names = append(names, v.Name)
				}
				slices.Sort(names)
			}
			var result error
			for _, name := range names {
				v, err := ops.startVM(cmd.Context(), name)
				if err != nil {
					err = fmt.Errorf("start %s: %w", name, err)
					if !fromFile {
						return err
					}
					result = errors.Join(result, err)
					continue
				}
				printVM(cmd, v)
			}
			return result
		},
	}
	command.Flags().BoolVar(&all, "all", false, "start all registered VMs")
	command.Flags().StringVarP(&file, "file", "f", "", "start VM names listed in a YAML configuration")
	command.MarkFlagsMutuallyExclusive("all", "file")
	_ = command.MarkFlagFilename("file", "yaml", "yml")
	return command
}

func printVM(cmd *cobra.Command, v manager.Instance) {
	fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", v.Name, v.ID, v.IP)
}

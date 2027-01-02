package cmd

import (
	"errors"
	"fmt"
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
		newStopCommand(ops),
		newVMDeleteCommand(ops),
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

func newVMDeleteCommand(ops operations) *cobra.Command {
	var all bool
	command := &cobra.Command{
		Use:               "delete [name]",
		Short:             "Delete virtual machines and their disks",
		Args:              nameOrAll(&all),
		ValidArgsFunction: ops.completeVMNames("delete"),
		RunE: func(cmd *cobra.Command, args []string) error {
			request := manager.Request{Action: "vm-delete", All: all}
			if !all {
				request.Name = args[0]
			}
			return ops.deleteVMs(cmd.Context(), request)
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
	var selection vmSelection
	command := &cobra.Command{
		Use:               "start [name]",
		Short:             "Start existing virtual machines",
		Long:              "Start existing VMs using exactly one selector: a name, --all for every registered VM, or --file for VM names listed in YAML. Saved public host identity is required; missing known_hosts registration is restored before startup. File settings never create or reconfigure resources. File-based startup attempts every listed VM and returns all failures. Create VMs first with fbx vm create or fbx stack create.",
		Example:           "  fbx vm start dev\n  fbx vm start --all\n  fbx vm start -f machines.yaml",
		Args:              selection.validate,
		ValidArgsFunction: ops.completeVMNames("start"),
		RunE: func(cmd *cobra.Command, args []string) error {
			names := args
			fromFile := cmd.Flags().Changed("file")
			if fromFile {
				var err error
				names, err = vmNamesFromFile(selection.file)
				if err != nil {
					return err
				}
			} else if selection.all {
				res, err := ops.call(cmd.Context(), manager.Request{Action: "vm-list"})
				if err != nil {
					return err
				}
				for _, v := range res.VMs {
					names = append(names, v.Name)
				}
				slices.Sort(names)
			}
			return ops.startVMs(cmd, names, fromFile)
		},
	}
	selection.addFlags(command, "start")
	return command
}

func newStopCommand(ops operations) *cobra.Command {
	var selection vmSelection
	command := &cobra.Command{
		Use:               "stop [name]",
		Short:             "Stop virtual machines",
		Long:              "Stop VMs using exactly one selector: a name, --all for every registered VM, or --file for running VMs named in YAML. File-based stop ignores missing and already stopped VMs, attempts every selected running VM and returns all other failures. VM definitions, disks and IP reservations are retained.",
		Example:           "  fbx vm stop dev\n  fbx vm stop --all\n  fbx vm stop -f machines.yaml",
		Args:              selection.validate,
		ValidArgsFunction: ops.completeVMNames("stop"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("file") {
				request := manager.Request{Action: "vm-stop", All: selection.all}
				if !selection.all {
					request.Name = args[0]
				}
				_, err := ops.call(cmd.Context(), request)
				return err
			}
			names, err := vmNamesFromFile(selection.file)
			if err != nil {
				return err
			}
			return ops.stopVMs(cmd, names)
		},
	}
	selection.addFlags(command, "stop")
	return command
}

func (ops operations) startVMs(cmd *cobra.Command, names []string, collectErrors bool) error {
	var result error
	for _, name := range names {
		v, err := ops.startVM(cmd.Context(), name)
		if err != nil {
			err = fmt.Errorf("start %s: %w", name, err)
			if !collectErrors {
				return err
			}
			result = errors.Join(result, err)
			continue
		}
		printVM(cmd, v)
	}
	return result
}

func (ops operations) stopVMs(cmd *cobra.Command, names []string) error {
	res, err := ops.call(cmd.Context(), manager.Request{Action: "vm-list"})
	if err != nil {
		return err
	}
	running := make(map[string]bool)
	for _, v := range res.VMs {
		if v.Running {
			running[v.Name] = true
		}
	}
	var result error
	for _, name := range names {
		if !running[name] {
			continue
		}
		_, err := ops.call(cmd.Context(), manager.Request{Action: "vm-stop", Name: name})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, fmt.Errorf("stop %s: %w", name, err))
		}
	}
	return result
}

func printVM(cmd *cobra.Command, v manager.Instance) {
	fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", v.Name, v.ID, v.IP)
}

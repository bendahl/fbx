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
	"fbx/pkg/virtualmachine"

	"github.com/spf13/cobra"
)

func newVMCommand() *cobra.Command {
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
		list, newStartCommand(), newProvisionCommand(),
		newVMSelectionCommand("stop", "Stop virtual machines"),
		newVMSelectionCommand("delete", "Delete virtual machines and their disks"),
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

func newVMSelectionCommand(action, description string) *cobra.Command {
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
			res, err := manager.Call(cmd.Context(), request)
			for _, v := range res.VMs {
				base, e := images.Home()
				if e == nil {
					e = os.RemoveAll(filepath.Join(base, "vms", v.ID))
				}
				err = errors.Join(err, e)
			}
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

func newStartCommand() *cobra.Command {
	command := &cobra.Command{
		Use:     "start [name]",
		Short:   "Start virtual machines",
		Long:    "Start one VM by name or use --all with --config to start every VM in a YAML file. Per-VM flags override YAML settings for a new VM.",
		Example: "  fbx vm start dev --config machines.yaml\n  fbx vm start --all --config machines.yaml",
	}
	fs := command.Flags()
	var overrides config.VM
	all := fs.Bool("all", false, "start all VMs in the config")
	file := fs.String("config", "", "YAML configuration")
	fs.StringVar(&overrides.Image, "image", "", "registered image name:tag")
	fs.StringVar(&overrides.Network, "network", "", "registered network")
	fs.StringVar(&overrides.IP, "ip", "", "guest IPv4 address")
	fs.IntVar(&overrides.CPU, "cpu", 0, "number of vCPUs")
	fs.IntVar(&overrides.Mem, "mem", 0, "guest RAM in MiB")
	fs.Int64Var(&overrides.Disk, "disk", 0, "root disk capacity in GB")
	fs.StringVar(&overrides.User, "user", "", "guest SSH user")
	fs.StringVar(&overrides.Password, "password", "", "guest bcrypt password hash")
	fs.StringVar(&overrides.SSHKey, "ssh-pubkey", "", "authorized OpenSSH public key")
	command.Args = nameOrAll(all)
	command.RunE = func(cmd *cobra.Command, args []string) error {
		return startVM(cmd, args, *all, *file, overrides)
	}
	return command
}

func startVM(cmd *cobra.Command, names []string, all bool, file string, overrides config.VM) error {
	fs := cmd.Flags()
	if all && file == "" {
		return errors.New("--all requires --config")
	}
	if all {
		for _, name := range []string{"image", "network", "ip", "cpu", "mem", "disk", "user", "password", "ssh-pubkey"} {
			if fs.Changed(name) {
				return errors.New("per-VM flags cannot be combined with --all")
			}
		}
	}
	var cfg config.File
	if file != "" {
		if err := config.Load(file, &cfg); err != nil {
			return err
		}
	}
	if all && len(cfg.VM) == 0 {
		return errors.New("config contains no VMs")
	}
	if all {
		names = slices.Sorted(maps.Keys(cfg.VM))
	}
	for _, name := range names {
		if !config.Name(name) {
			return fmt.Errorf("invalid VM name %q", name)
		}
		spec := cfg.VM[name]
		if fs.Changed("image") {
			spec.Image = overrides.Image
		}
		if fs.Changed("network") {
			spec.Network = overrides.Network
		}
		if fs.Changed("ip") {
			spec.IP = overrides.IP
		}
		if fs.Changed("cpu") {
			spec.CPU = overrides.CPU
		}
		if fs.Changed("mem") {
			spec.Mem = overrides.Mem
		}
		if fs.Changed("disk") {
			spec.Disk = overrides.Disk
		}
		if fs.Changed("user") {
			spec.User = overrides.User
		}
		if fs.Changed("password") {
			spec.Password = overrides.Password
		}
		if fs.Changed("ssh-pubkey") {
			spec.SSHKey = overrides.SSHKey
		}
		if err := virtualmachine.Start(cmd.Context(), name, spec, cfg); err != nil {
			return fmt.Errorf("start %s: %w", name, err)
		}
	}
	return nil
}

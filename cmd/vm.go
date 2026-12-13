package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"fbx/pkg/config"
	"fbx/pkg/images"
	"fbx/pkg/manager"
	"fbx/pkg/virtualmachine"
)

func VM(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: fbx vm <list|start|stop|delete|provision>")
	}
	switch args[0] {
	case "start":
		return startVM(ctx, args[1:])
	case "provision":
		return provisionVM(ctx, args[1:])
	case "list":
		fs := flags("vm list")
		verbose := fs.Bool("v", false, "include resource details")
		all := fs.Bool("a", false, "list all VMs (including stopped VMs)")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("usage: fbx vm list [-a] [-v]")
		}
		res, err := manager.Call(ctx, manager.Request{Action: "vm-list"})
		if err != nil {
			return err
		}
		for _, v := range res.VMs {
			if !*all && !v.Running {
				continue
			}
			state := "stopped"
			if v.Running {
				state = "running"
			}
			switch {
			case *verbose:
				fmt.Printf("%s\t%s\t%s\t%s\t%d CPU\t%d MiB\t%.3f GB\n", v.Name, v.ID, state, v.IP, v.Spec.CPU, v.Spec.Mem, diskSize(v.ID))
			default:
				fmt.Printf("%s\t%s\t%s\n", v.Name, v.ID, state)
			}
		}
		return nil
	case "stop", "delete":
		fs := flags("vm " + args[0])
		r := manager.Request{Action: "vm-" + args[0]}
		fs.BoolVar(&r.All, "all", false, "select all VMs")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		if !r.All && fs.NArg() == 1 {
			r.Name = fs.Arg(0)
		} else if !r.All || fs.NArg() != 0 {
			return fmt.Errorf("usage: fbx vm %s <name> | --all", args[0])
		}
		res, err := manager.Call(ctx, r)
		for _, v := range res.VMs {
			base, e := images.Home()
			if e == nil {
				e = os.RemoveAll(filepath.Join(base, "vms", v.ID))
			}
			err = errors.Join(err, e)
		}
		return err
	}
	return errors.New("unknown vm subcommand")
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

func startVM(ctx context.Context, args []string) error {
	fs := flags("vm start")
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
	if err := parse(fs, args); err != nil {
		return err
	}
	if (!*all && fs.NArg() != 1) || (*all && (fs.NArg() != 0 || *file == "")) {
		return errors.New("usage: fbx vm start <name> [flags] | --all --config <file>")
	}
	var cfg config.File
	if *file != "" {
		if err := config.Load(*file, &cfg); err != nil {
			return err
		}
	}
	if *all && len(cfg.VM) == 0 {
		return errors.New("config contains no VMs")
	}
	if *all {
		var override bool
		fs.Visit(func(f *flag.Flag) {
			if f.Name != "all" && f.Name != "config" {
				override = true
			}
		})
		if override {
			return errors.New("per-VM flags cannot be combined with --all")
		}
	}
	names := []string{fs.Arg(0)}
	if *all {
		names = slices.Sorted(maps.Keys(cfg.VM))
	}
	for _, name := range names {
		if !config.Name(name) {
			return fmt.Errorf("invalid VM name %q", name)
		}
		spec := cfg.VM[name]
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "image":
				spec.Image = overrides.Image
			case "network":
				spec.Network = overrides.Network
			case "ip":
				spec.IP = overrides.IP
			case "cpu":
				spec.CPU = overrides.CPU
			case "mem":
				spec.Mem = overrides.Mem
			case "disk":
				spec.Disk = overrides.Disk
			case "user":
				spec.User = overrides.User
			case "password":
				spec.Password = overrides.Password
			case "ssh-pubkey":
				spec.SSHKey = overrides.SSHKey
			}
		})
		if err := virtualmachine.Start(ctx, name, spec, cfg); err != nil {
			return fmt.Errorf("start %s: %w", name, err)
		}
	}
	return nil
}

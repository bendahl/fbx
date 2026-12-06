package cmd

import (
	"context"
	"errors"
	"fmt"

	"fbx/pkg/manager"
)

func Network(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: fbx network <list|create|delete>")
	}
	fs := flags("network " + args[0])
	r := manager.Request{Action: "network-" + args[0]}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return errors.New("usage: fbx network list")
		}
	case "create":
		if len(args) != 3 {
			return errors.New("usage: fbx network create <name> <CIDR>")
		}
		r.Name, r.CIDR = args[1], args[2]
	case "delete":
		fs.BoolVar(&r.All, "all", false, "delete every unused network")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		if r.All && fs.NArg() == 0 {
			if err := confirm("networks"); err != nil {
				return err
			}
		} else if !r.All && fs.NArg() == 1 {
			r.Name = fs.Arg(0)
		} else {
			return errors.New("usage: fbx network delete <name> | --all")
		}
	default:
		return errors.New("unknown network subcommand")
	}
	result, err := manager.Call(ctx, r)
	if err != nil {
		return err
	}
	for _, n := range result.Networks {
		fmt.Printf("%s\t%s\n", n.Name, n.CIDR)
	}
	return nil
}

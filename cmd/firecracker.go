package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"fbx/pkg/host"
	"fbx/pkg/release"
)

func Firecracker(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: fbx firecracker <status|install|upgrade|start|stop>")
	}
	switch args[0] {
	case "status":
		status, err := release.Status(ctx)
		if err == nil {
			fmt.Println(status)
		}
		return err
	case "install", "upgrade":
		return release.Install(ctx, args[0] == "upgrade")
	case "start", "stop":
		path, err := host.Tool("systemctl")
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, path, args[0], release.Service)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	default:
		return errors.New("unknown firecracker subcommand")
	}
}

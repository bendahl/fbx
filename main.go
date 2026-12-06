package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"fbx/cmd"
	"fbx/pkg/manager"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "fbx:", err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: fbx <firecracker|vm|image|network> <subcommand>")
	}
	switch args[0] {
	case "firecracker":
		return cmd.Firecracker(ctx, args[1:])
	case "vm":
		return cmd.VM(ctx, args[1:])
	case "image":
		return cmd.Image(ctx, args[1:])
	case "network":
		return cmd.Network(ctx, args[1:])
	case "__serve":
		return manager.Serve(ctx)
	case "-h", "--help", "help":
		fmt.Println("usage: fbx <firecracker|vm|image|network> <subcommand>")
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}

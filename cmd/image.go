package cmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"fbx/pkg/config"
	"fbx/pkg/images"
)

func Image(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: fbx image <list|create|delete>")
	}
	fs := flags("image " + args[0])
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return errors.New("usage: fbx image list")
		}
		names, err := images.List()
		if err != nil {
			return err
		}
		home, err := images.Home()
		if err != nil {
			return err
		}
		for _, n := range names {
			fmt.Printf("%s\t%s\n", n, filepath.Join(home, "images", n, "kernel"))
		}
		return nil
	case "create":
		digest := fs.String("digest", "", "expected image digest (sha256:, sha512:, md5:)")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: fbx image create <source-url> <name>:<tag> [--digest digest]")
		}
		return images.Create(ctx, fs.Arg(1), config.Image{URL: fs.Arg(0), Digest: *digest})
	case "delete":
		all := fs.Bool("all", false, "delete every registered image")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		if *all && fs.NArg() == 0 {
			if err := confirm("images"); err != nil {
				return err
			}
			names, err := images.List()
			if err != nil {
				return err
			}
			var result error
			for _, n := range names {
				result = errors.Join(result, images.Delete(n))
			}
			return result
		}
		if !*all && fs.NArg() == 1 {
			return images.Delete(fs.Arg(0))
		}
		return errors.New("usage: fbx image delete <name>:<tag> | --all")
	}
	return errors.New("unknown image subcommand")
}

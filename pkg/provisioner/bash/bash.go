package bash

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"fbx/pkg/provisioner"
	"fbx/pkg/sshclient"
)

type step struct {
	config  Config
	options provisioner.Options
}

func (cfg Config) Validate() error {
	if len(cfg.Commands) == 0 {
		return errors.New("bash.commands must contain at least one command")
	}
	for i, command := range cfg.Commands {
		if strings.TrimSpace(command) == "" {
			return fmt.Errorf("bash.commands item %d is blank", i+1)
		}
	}
	return nil
}

func New(cfg Config, opts provisioner.Options) (provisioner.Provisioner, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &step{config: cfg, options: opts}, nil
}

func (s *step) Plan(ctx context.Context, out io.Writer) error {
	for _, command := range s.config.Commands {
		if err := ctx.Err(); err != nil {
			return err
		}
		block := strings.ReplaceAll(strings.TrimSuffix(command, "\n"), "\n", "\n     ")
		if _, err := fmt.Fprintf(out, "   + %s\n", block); err != nil {
			return err
		}
	}
	return nil
}

func (s *step) Apply(ctx context.Context, stdout, stderr io.Writer) error {
	return s.options.Stage(ctx, "/tmp", true, stdout, stderr, func(dir string) error {
		for i, block := range s.config.Commands {
			file := path.Join(dir, fmt.Sprintf("block-%d.sh", i+1))
			if err := s.options.Upload(ctx, file, strings.NewReader(block+"\n"), stderr); err != nil {
				return fmt.Errorf("upload Bash block %d: %w", i+1, err)
			}
			if err := s.options.Execute(ctx, "bash -e -- "+sshclient.Quote(file), stdout, stderr); err != nil {
				return fmt.Errorf("Bash block %d: %w", i+1, err)
			}
		}
		return nil
	})
}

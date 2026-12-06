package script

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"fbx/pkg/provisioner"
	"fbx/pkg/sshclient"
)

type step struct {
	config  Config
	cleanup bool
	options provisioner.Options
}

func (cfg Config) Validate() error {

	if cfg.TargetDir != "" && !path.IsAbs(cfg.TargetDir) || strings.ContainsAny(cfg.TargetDir, "\x00\r\n") {
		return errors.New("script.target_dir must be an absolute guest directory")
	}
	if len(cfg.Scripts) == 0 {
		return errors.New("script.scripts must contain at least one file")
	}
	for i, file := range cfg.Scripts {
		if strings.TrimSpace(file) == "" {
			return fmt.Errorf("script.scripts item %d is blank", i+1)
		}
	}
	return nil
}

func New(cfg Config, opts provisioner.Options) (provisioner.Provisioner, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.TargetDir == "" {
		cfg.TargetDir = "/tmp"
	}
	for _, file := range cfg.Scripts {
		if opts.Remote != nil {
			info, err := os.Stat(file)
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("%s must be a regular file", file)
			}
		}
	}
	return &step{config: cfg, cleanup: cfg.Cleanup == nil || *cfg.Cleanup, options: opts}, nil
}

func (s *step) Plan(ctx context.Context, out io.Writer) error {
	for _, file := range s.config.Scripts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "  Upload %s to a staging directory under %s and execute it\n", file, s.config.TargetDir); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "  Remove staged files: %t\n", s.cleanup)
	return err
}

func (s *step) Apply(ctx context.Context, stdout, stderr io.Writer) error {
	return s.options.Stage(ctx, s.config.TargetDir, s.cleanup, stdout, stderr, func(dir string) error {
		for i, file := range s.config.Scripts {
			dest := path.Join(dir, fmt.Sprintf("%d-%s", i+1, filepath.Base(file)))
			if err := s.upload(ctx, file, dest, stderr); err != nil {
				return fmt.Errorf("upload %s: %w", file, err)
			}
			if err := s.options.Execute(ctx, sshclient.Quote(dest), stdout, stderr); err != nil {
				return fmt.Errorf("execute %s: %w", file, err)
			}
		}
		return nil
	})
}

func (s *step) upload(ctx context.Context, file, dest string, stderr io.Writer) error {
	source, err := os.Open(file)
	if err != nil {
		return err
	}
	defer source.Close()
	return s.options.Upload(ctx, dest, source, stderr)
}

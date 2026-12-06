package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"fbx/pkg/provisioner"
)

type Config struct {
	From      string `yaml:"from"`
	To        string `yaml:"to"`
	Recursive bool   `yaml:"recursive,omitempty"`
}

type Transport interface {
	Transfer(ctx context.Context, from, to string, recursive, download bool) error
}

type step struct {
	config   Config
	client   Transport
	download bool
}

func (cfg Config) Validate() error {
	if strings.TrimSpace(cfg.From) == "" || strings.TrimSpace(cfg.To) == "" || strings.ContainsRune(cfg.From, 0) || strings.ContainsRune(cfg.To, 0) {
		return errors.New("from and to must be valid nonblank paths")
	}
	return nil
}

func New(cfg Config, opts provisioner.Options, download bool) (provisioner.Provisioner, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if opts.Become {
		return nil, errors.New("file transfer runs as the SSH user and does not support become")
	}
	client, ok := opts.Remote.(Transport)
	if opts.Remote != nil && !ok {
		return nil, errors.New("SSH connection does not support file transfer")
	}
	return &step{config: cfg, client: client, download: download}, nil
}

func (s *step) Plan(ctx context.Context, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	direction := "Copy host"
	destination := "guest"
	if s.download {
		direction, destination = "Download guest", "host"
	}
	_, err := fmt.Fprintf(out, "   + %s %q to %s %q (recursive=%t)\n", direction, s.config.From, destination, s.config.To, s.config.Recursive)
	return err
}

func (s *step) Apply(ctx context.Context, stdout, stderr io.Writer) error {
	if err := s.Plan(ctx, stdout); err != nil {
		return err
	}
	return s.client.Transfer(ctx, s.config.From, s.config.To, s.config.Recursive, s.download)
}

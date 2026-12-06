package provisioner

import (
	"context"
	"io"
)

type Provisioner interface {
	Plan(ctx context.Context, out io.Writer) error
	Apply(ctx context.Context, stdout, stderr io.Writer) error
}

type Remote interface {
	Run(ctx context.Context, command string, stdin io.Reader, stdout, stderr io.Writer) error
}

type Options struct {
	Remote Remote
	Become bool
	// Password includes the terminating newline when set.
	Password []byte
}

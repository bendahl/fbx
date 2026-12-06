package provisioner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"fbx/pkg/sshclient"
)

func (o Options) Stage(ctx context.Context, target string, cleanup bool, stdout, stderr io.Writer, work func(string) error) (err error) {
	var result bytes.Buffer
	pattern := path.Join(target, "firecracker-provision.XXXXXXXXXX")
	if err := o.Remote.Run(ctx, "umask 077; mktemp -d -- "+sshclient.Quote(pattern), nil, &result, stderr); err != nil {
		return fmt.Errorf("create staging directory: %w", err)
	}
	dir := strings.TrimSuffix(result.String(), "\n")
	if path.Dir(dir) != path.Clean(target) || !strings.HasPrefix(path.Base(dir), "firecracker-provision.") || strings.ContainsAny(dir, "\r\n") {
		return fmt.Errorf("unexpected staging directory %q", dir)
	}
	if cleanup {
		defer func() {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if cleanupErr := o.Remote.Run(cleanupCtx, "rm -rf -- "+sshclient.Quote(dir), nil, stdout, stderr); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("remove staging directory %s: %w", dir, cleanupErr))
			}
		}()
	} else if _, err := fmt.Fprintf(stdout, "Staging directory: %s\n", dir); err != nil {
		return err
	}
	return work(dir)
}

func (o Options) Upload(ctx context.Context, dest string, source io.Reader, stderr io.Writer) error {
	quoted := sshclient.Quote(dest)
	return o.Remote.Run(ctx, "umask 077; cat > "+quoted+" && chmod 700 -- "+quoted, source, io.Discard, stderr)
}

func (o Options) Execute(ctx context.Context, command string, stdout, stderr io.Writer) error {
	if !o.Become {
		return o.Remote.Run(ctx, command, nil, stdout, stderr)
	}
	sudo := "sudo -n -- "
	var input io.Reader
	if len(o.Password) != 0 {
		sudo = "sudo -k -S -- "
		input = bytes.NewReader(o.Password)
	}
	// Close the script's stdin even if sudo did not consume the supplied password.
	return o.Remote.Run(ctx, sudo+"sh -c "+sshclient.Quote("exec </dev/null; exec "+command), input, stdout, stderr)
}

package disk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"fbx/pkg/host"
)

type diskCommand struct {
	tool         string
	args         []string
	dir          string
	successCodes []int
}

type commandRunner func(context.Context, diskCommand) ([]byte, error)

// Each operation owns its runner; tests need no mutable package-level hooks.
type diskOperations struct {
	run commandRunner
}

func (d diskOperations) tool(ctx context.Context, name string, args []string, successCodes ...int) ([]byte, error) {
	return d.run(ctx, diskCommand{tool: name, args: args, successCodes: successCodes})
}

func runDiskCommand(ctx context.Context, request diskCommand) ([]byte, error) {
	tool, err := host.Tool(request.tool)
	if err != nil {
		return nil, err
	}
	return runExecutable(ctx, tool, request)
}

func runExecutable(ctx context.Context, executable string, request diskCommand) ([]byte, error) {
	cmd := exec.CommandContext(ctx, executable, request.args...)
	cmd.Dir = request.dir
	cmd.Env = []string{"LANG=C", "LC_ALL=C"}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && slices.Contains(request.successCodes, exit.ExitCode())) {
		return nil, fmt.Errorf("%s: %w: %s", request.tool, err, strings.TrimSpace(stderr.String()+"\n"+string(out)))
	}
	return out, nil
}

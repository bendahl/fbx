package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"fbx/pkg/config"
	"fbx/pkg/manager"
	"fbx/pkg/provisioner"
	"fbx/pkg/sshclient"

	"github.com/spf13/cobra"
)

type provisionOptions struct {
	ask      bool
	plan     bool
	identity string
}

func (o *provisionOptions) addFlags(cmd *cobra.Command, allowPlan bool) {
	fs := cmd.Flags()
	fs.BoolVarP(&o.ask, "ask-become-pass", "K", false, "prompt for the guest sudo password")
	hiddenBoolAlias(cmd, "K", &o.ask)
	fs.StringVar(&o.identity, "identity", "", "SSH private key")
	if allowPlan {
		fs.BoolVar(&o.plan, "plan", false, "print tasks without executing")
	}
}

func newProvisionCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "provision <name> <taskfile>",
		Short: "Apply or preview provisioning tasks",
		Args:  cobra.ExactArgs(2),
	}
	var options provisionOptions
	options.addFlags(cmd, true)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return provisionVM(cmd, args, options.ask, options.plan, options.identity)
	}
	return cmd
}

func provisionVM(cmd *cobra.Command, args []string, ask, plan bool, identity string) error {
	ctx := cmd.Context()
	file := args[1]
	var cfg struct {
		Tasks []config.ProvisionerStep `yaml:"tasks"`
	}
	if err := config.Load(file, &cfg); err != nil {
		return err
	}
	if len(cfg.Tasks) == 0 {
		return errors.New("no tasks configured")
	}
	var opts provisioner.Options
	if !plan {
		res, err := manager.Call(ctx, manager.Request{Action: "vm-get", Name: args[0]})
		if err != nil {
			return err
		}
		if !res.VM.Running {
			return errors.New("VM is stopped")
		}
		opts.Remote = sshclient.Client{User: res.VM.Spec.User, IP: res.VM.IP, Identity: identity}
		for _, step := range cfg.Tasks {
			if ask && step.Become {
				opts.Password, err = readPassword()
				if err != nil {
					return err
				}
				defer clear(opts.Password)
				break
			}
		}
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	dir := filepath.Dir(abs)
	resolve := func(p string) string {
		if p != "" && !filepath.IsAbs(p) {
			return filepath.Join(dir, p)
		}
		return p
	}
	var tasks []provisioner.Provisioner
	for _, step := range cfg.Tasks {
		if step.Script != nil {
			for i, p := range step.Script.Scripts {
				step.Script.Scripts[i] = resolve(p)
			}
		}
		if step.Cp != nil {
			step.Cp.From = resolve(step.Cp.From)
		}
		if step.Download != nil {
			step.Download.To = resolve(step.Download.To)
		}
		task, err := step.New(opts)
		if err != nil {
			return fmt.Errorf("%s: %w", step.Name, err)
		}
		tasks = append(tasks, task)
	}
	if !plan {
		wait, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		for {
			if err := opts.Remote.Run(wait, "true", nil, nil, nil); err == nil {
				break
			}
			select {
			case <-wait.Done():
				return fmt.Errorf("wait for guest SSH: %w", wait.Err())
			case <-time.After(time.Second):
			}
		}
	}
	for i, task := range tasks {
		step := cfg.Tasks[i]
		fmt.Fprintf(cmd.OutOrStdout(), "> %q (become=%t)\n", step.Name, step.Become)
		if plan {
			err = task.Plan(ctx, cmd.OutOrStdout())
		} else {
			err = task.Apply(ctx, cmd.OutOrStdout(), cmd.ErrOrStderr())
		}
		if err != nil {
			return fmt.Errorf("%s: %w", step.Name, err)
		}
	}
	return nil
}
func readPassword() ([]byte, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	stty := func(arg string) ([]byte, error) { c := exec.Command("stty", arg); c.Stdin = tty; return c.Output() }
	saved, err := stty("-g")
	if err != nil {
		return nil, err
	}
	if _, err = stty("-echo"); err != nil {
		return nil, err
	}
	defer stty(strings.TrimSpace(string(saved)))
	fmt.Fprint(tty, "Guest sudo password: ")
	defer fmt.Fprintln(tty)
	password := make([]byte, 0, 64)
	var b [1]byte
	for len(password) < 4096 {
		if _, err = tty.Read(b[:]); err != nil {
			clear(password)
			return nil, err
		}
		password = append(password, b[0])
		if b[0] == '\n' {
			return password, nil
		}
	}
	clear(password)
	return nil, errors.New("password exceeds maximum length")
}

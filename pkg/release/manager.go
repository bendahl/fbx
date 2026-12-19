package release

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
)

// Read the executing image even if the CLI path was replaced during the prompt.
func installManager(path string) error {
	data, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return err
	}
	return installFile(path, data, 0755)
}

// UpgradeManager replaces the installed executable without stopping the service.
func UpgradeManager(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("sudo is required to upgrade the FBX manager")
	}
	if _, err := os.Stat(unitPath); err != nil {
		return fmt.Errorf("check installed FBX service: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return replaceManager(managerPath)
}

func replaceManager(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("check installed manager: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular manager executable at %s", path)
	}
	return installManager(path)
}

// ManagerNeedsRestart checks the live process, including after a deferred restart.
func ManagerNeedsRestart(ctx context.Context) (bool, error) {
	out, err := Systemctl(ctx, "show", "-p", "MainPID", "--value", Service)
	if err != nil {
		return false, fmt.Errorf("systemctl: %w: %s", err, out)
	}
	return needsRestart(out, managerPath)
}

func needsRestart(pid, installed string) (bool, error) {
	id, err := strconv.ParseUint(pid, 10, 32)
	if err != nil {
		return false, fmt.Errorf("invalid manager PID: %w", err)
	}
	if id == 0 {
		return false, nil
	}
	running, err := os.ReadFile(fmt.Sprintf("/proc/%d/exe", id))
	if err != nil {
		return false, err
	}
	current, err := os.ReadFile(installed)
	if err != nil {
		return false, err
	}
	return !bytes.Equal(running, current), nil
}

func RestartManager(ctx context.Context) error {
	// Leave the service stopped if it was shut down during confirmation.
	out, err := Systemctl(ctx, "try-restart", Service)
	if err != nil {
		return fmt.Errorf("systemctl: %w: %s", err, out)
	}
	return nil
}

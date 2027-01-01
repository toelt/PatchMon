package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// rebootCommandRunner executes one command with a fixed executable and argument
// list. It is injectable so reboot behavior can be tested without restarting a host.
type rebootCommandRunner func(ctx context.Context, name string, args ...string) error

var (
	systemdRunDir = "/run/systemd/system"
	openrcRunDir  = "/run/openrc"
)

var errUnknownInit = errors.New("neither systemd nor OpenRC is running on this host")

func rebootCommand() []string {
	if !isDir(systemdRunDir) && isDir(openrcRunDir) {
		return []string{"reboot"}
	}
	return []string{"systemctl", "reboot"}
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func checkRebootCommand() error {
	if !isDir(systemdRunDir) && !isDir(openrcRunDir) {
		return errUnknownInit
	}
	name := rebootCommand()[0]
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("%s not found: %w", name, err)
	}
	return nil
}

// rebootHost requests a host reboot through systemd or OpenRC. A nil runner uses
// os/exec directly. Command success only means the request was accepted; it does
// not prove that the host subsequently restarted.
func rebootHost(ctx context.Context, runner rebootCommandRunner) error {
	if runner == nil {
		runner = func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run()
		}
	}
	command := rebootCommand()
	if err := runner(ctx, command[0], command[1:]...); err != nil {
		return fmt.Errorf("%s failed: %w", strings.Join(command, " "), err)
	}
	return nil
}

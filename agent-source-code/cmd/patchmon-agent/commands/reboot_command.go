package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// rebootCommandRunner executes one command with a fixed executable and argument
// list. It is injectable so reboot behavior can be tested without restarting a host.
type rebootCommandRunner func(ctx context.Context, name string, args ...string) error

var (
	systemdRunDir = "/run/systemd/system"
	openrcRunDir  = "/run/openrc"

	runRebootCommand rebootCommandRunner = execRebootCommand
)

const (
	windowsRebootDelaySeconds = 60
	windowsRebootMessage      = "PatchMon is restarting this computer in 60 seconds. Save your work now."
	windowsRebootReason       = "p:2:17"
)

var errUnknownInit = errors.New("neither systemd nor OpenRC is running on this host")

func execRebootCommand(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if detail := strings.TrimSpace(string(out)); err != nil && detail != "" {
		return fmt.Errorf("%w: %s", err, detail)
	}
	return err
}

func windowsShutdownPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "shutdown.exe")
}

func rebootCommand() []string {
	if hostOS == "windows" {
		return []string{windowsShutdownPath(), "/r", "/t", strconv.Itoa(windowsRebootDelaySeconds), "/d", windowsRebootReason, "/c", windowsRebootMessage}
	}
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
	if hostOS != "windows" && !isDir(systemdRunDir) && !isDir(openrcRunDir) {
		return errUnknownInit
	}
	name := rebootCommand()[0]
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("%s not found: %w", name, err)
	}
	return nil
}

// rebootHost requests a host reboot through systemd, OpenRC or Windows' shutdown.exe.
// A nil runner uses runRebootCommand. Command success only means the request was accepted; it does
// not prove that the host subsequently restarted.
func rebootHost(ctx context.Context, runner rebootCommandRunner) error {
	if runner == nil {
		runner = runRebootCommand
	}
	command := rebootCommand()
	if err := runner(ctx, command[0], command[1:]...); err != nil {
		return fmt.Errorf("%s failed: %w", strings.Join(command, " "), err)
	}
	return nil
}

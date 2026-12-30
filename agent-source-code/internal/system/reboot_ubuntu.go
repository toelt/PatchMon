package system

import (
	"context"
	"fmt"
	"os/exec"
)

// RebootCommandRunner executes one command with a fixed executable and argument
// list. It is injectable so reboot behavior can be tested without restarting a host.
type RebootCommandRunner func(ctx context.Context, name string, args ...string) error

// RebootUbuntu requests an Ubuntu host reboot through systemd. A nil runner uses
// os/exec directly. Command success only means the request was accepted; it does
// not prove that the host subsequently restarted.
func RebootUbuntu(ctx context.Context, runner RebootCommandRunner) error {
	if runner == nil {
		runner = func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run()
		}
	}
	if err := runner(ctx, "systemctl", "reboot"); err != nil {
		return fmt.Errorf("systemctl reboot failed: %w", err)
	}
	return nil
}

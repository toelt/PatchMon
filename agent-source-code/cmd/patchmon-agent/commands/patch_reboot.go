package commands

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/system"
)

func ubuntuRebootPreflightError(osType, packageManager string) error {
	normalizedOS := strings.ToLower(strings.TrimSpace(osType))
	isUbuntu := normalizedOS == "ubuntu" || strings.HasPrefix(normalizedOS, "ubuntu ")
	if !isUbuntu || !strings.EqualFold(strings.TrimSpace(packageManager), "apt") {
		return fmt.Errorf("reboot after patching is only supported on Ubuntu hosts using APT")
	}
	return nil
}

func ubuntuRebootRuntimePreflight(packageManager string) func() error {
	return func() error {
		osType, _, err := system.New(logger).DetectOS()
		if err != nil {
			return err
		}
		if err := ubuntuRebootPreflightError(osType, packageManager); err != nil {
			return err
		}
		if _, err := exec.LookPath("systemctl"); err != nil {
			return fmt.Errorf("systemctl not found: %w", err)
		}
		return nil
	}
}

// maybeRebootAfterPatch runs only after a successful real patch report has been
// confirmed by the server. Preflight and reboot command failures are logged
// without changing the already-successful patch outcome.
func maybeRebootAfterPatch(
	ctx context.Context,
	patchRunID string,
	dryRun bool,
	wasStopped bool,
	stepErr error,
	rebootAfterPatch bool,
	ack client.PatchCompletionAck,
	preflight func() error,
	runner system.RebootCommandRunner,
) error {
	if wasStopped {
		return errPatchRunStopped
	}
	if stepErr != nil {
		return stepErr
	}
	if _, stopped := patchRunStopped.LoadAndDelete(patchRunID); stopped {
		return errPatchRunStopped
	}
	if dryRun || !rebootAfterPatch || !ack.Completed || !ack.RebootAfterPatch {
		return nil
	}
	if preflight != nil {
		if err := preflight(); err != nil {
			logger.WithError(err).WithField("patch_run_id", logutil.Sanitize(patchRunID)).Error("Patch run completed but reboot preflight failed")
			return nil
		}
	}
	if err := system.RebootUbuntu(ctx, runner); err != nil {
		logger.WithError(err).WithField("patch_run_id", logutil.Sanitize(patchRunID)).Error("Patch run completed but reboot failed")
	}
	return nil
}

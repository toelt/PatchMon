package commands

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/system"
)

const (
	rebootCommandTimeout  = 30 * time.Second
	rebootCommandAttempts = 3
	stageRebootBlocked    = "reboot_blocked"
)

var (
	packageLockNotice   = 5 * time.Minute
	rebootRetryInterval = time.Minute
	acquirePackageLock  = acquireDpkgLock
	reportRebootBlocked = sendRebootBlocked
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
	if dryRun || !rebootAfterPatch {
		return nil
	}
	log := logger.WithField("patch_run_id", logutil.Sanitize(patchRunID))
	if !ack.Completed || !ack.RebootAfterPatch {
		log.WithField("completed", ack.Completed).WithField("reboot_after_patch", ack.RebootAfterPatch).Warn("Reboot after patching skipped: the server did not confirm it")
		return nil
	}
	reboot := func() bool { return rebootAfterPatchRun(ctx, patchRunID, preflight, runner) }
	switch err := claimReboot(patchRunID, reboot); {
	case errors.Is(err, errRebootDeferred):
		log.WithError(err).Info("Reboot after patching deferred until the host is idle")
		return nil
	case err != nil:
		log.WithError(err).Warn("Reboot after patching skipped")
		reportRebootBlocked(patchRunID, "the reboot was cancelled because "+err.Error())
		return nil
	}
	if !reboot() {
		releaseReboot()
	}
	return nil
}

func rebootAfterPatchRun(ctx context.Context, patchRunID string, preflight func() error, runner system.RebootCommandRunner) bool {
	log := logger.WithField("patch_run_id", logutil.Sanitize(patchRunID))
	if preflight != nil {
		if err := preflight(); err != nil {
			log.WithError(err).Error("Patch run completed but reboot preflight failed")
			reportRebootBlocked(patchRunID, "the reboot is not possible: "+err.Error())
			return false
		}
	}
	releaseLock, err := waitForPackageLock(ctx, patchRunID)
	if err != nil {
		log.WithError(err).Error("Patch run completed but the package manager lock could not be taken")
		reportRebootBlocked(patchRunID, "the package manager lock could not be taken: "+err.Error())
		return false
	}
	for attempt := 1; ; attempt++ {
		rebootCtx, cancel := context.WithTimeout(ctx, rebootCommandTimeout)
		err := system.RebootUbuntu(rebootCtx, runner)
		cancel()
		if err == nil {
			log.Info("Reboot requested after patch run")
			return true
		}
		log.WithError(err).WithField("attempt", attempt).Error("Patch run completed but reboot failed")
		if attempt == rebootCommandAttempts {
			releaseLock()
			reportRebootBlocked(patchRunID, "the reboot command failed: "+err.Error())
			return false
		}
		time.Sleep(rebootRetryInterval)
	}
}

func waitForPackageLock(ctx context.Context, patchRunID string) (release func(), err error) {
	noticeCtx, cancel := context.WithTimeout(ctx, packageLockNotice)
	release, err = acquirePackageLock(noticeCtx)
	cancel()
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		return release, err
	}
	logger.WithError(err).WithField("patch_run_id", logutil.Sanitize(patchRunID)).Warn("Reboot after patching is waiting for the package manager to finish")
	reportRebootBlocked(patchRunID, "another package manager process is running, the host reboots as soon as it finishes")
	return acquirePackageLock(ctx)
}

func sendRebootBlocked(patchRunID, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := client.New(cfgManager, logger).SendPatchOutput(ctx, patchRunID, stageRebootBlocked, "", reason); err != nil {
		logger.WithError(err).Warn("Failed to report the blocked reboot to server")
	}
}

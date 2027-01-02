package commands

import (
	"context"
	"errors"
	"sync"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/logutil"
)

var (
	patchUpdateMu       sync.Mutex
	activePatchRuns     int
	agentUpdateDeferred bool
	agentUpdating       bool
	hostRebooting       bool
	deferredReboot      func() bool
	deferredRebootRunID string
	otherPatchRunFailed bool
	agentUpdater        = updateAgent
)

var (
	errRebootDeferred  = errors.New("another patch run is active")
	errRebootWithdrawn = errors.New("another patch run on this host failed or was stopped")
	errPatchRunActive  = errors.New("a patch run is active on this host")
	errAgentUpdating   = errors.New("the agent is updating itself, retry shortly")
	errAlreadyReboots  = errors.New("the host is already about to reboot")
)

const (
	msgAgentUpdating = "Agent update in progress, retry shortly"
	msgHostRebooting = "The host is about to reboot, retry once it is back"
)

// beginPatchRun marks a patch run active, or refuses it while an agent update is running,
// since the update ends the process. The returned func ends the run and applies any agent
// update that arrived meanwhile, after the run's post-patch report.
func beginPatchRun() (end func(), ok bool) {
	patchUpdateMu.Lock()
	if agentUpdating || hostRebooting {
		patchUpdateMu.Unlock()
		return nil, false
	}
	activePatchRuns++
	patchUpdateMu.Unlock()
	return func() {
		patchUpdateMu.Lock()
		activePatchRuns--
		if activePatchRuns == 0 {
			otherPatchRunFailed = false
		}
		var reboot func() bool
		if activePatchRuns == 0 && !hostRebooting && deferredReboot != nil {
			reboot, deferredReboot = deferredReboot, nil
			hostRebooting = true
		}
		patchUpdateMu.Unlock()
		if reboot != nil {
			logger.Info("Last active patch run finished, applying the deferred reboot")
			if reboot() {
				return
			}
			releaseReboot()
		}
		applyDeferredAgentUpdate()
	}, true
}

func applyDeferredAgentUpdate() {
	patchUpdateMu.Lock()
	apply := activePatchRuns == 0 && !hostRebooting && agentUpdateDeferred
	if apply {
		agentUpdateDeferred = false
		agentUpdating = true
	}
	patchUpdateMu.Unlock()
	if apply {
		logger.Info("The host is idle, applying the deferred agent update")
		if err := runAgentUpdate(); err != nil {
			logger.WithError(err).Warn("Deferred agent update failed")
		}
	}
}

// updateAgentUnlessPatching updates the agent now, or defers it while a patch run is active.
func updateAgentUnlessPatching() (deferred bool, err error) {
	patchUpdateMu.Lock()
	if activePatchRuns > 0 || hostRebooting {
		agentUpdateDeferred = true
		patchUpdateMu.Unlock()
		logger.Info("Deferring agent update until the host is idle")
		return true, nil
	}
	agentUpdating = true
	patchUpdateMu.Unlock()
	return false, runAgentUpdate()
}

// runAgentUpdate expects agentUpdating to be set. A successful update exits the process;
// any return means it did not happen, so patch runs are allowed again.
func runAgentUpdate() error {
	err := agentUpdater()
	patchUpdateMu.Lock()
	agentUpdating = false
	patchUpdateMu.Unlock()
	return err
}

func claimReboot(patchRunID string, reboot func() bool) error {
	patchUpdateMu.Lock()
	defer patchUpdateMu.Unlock()
	if otherPatchRunFailed {
		return errRebootWithdrawn
	}
	if activePatchRuns > 1 {
		deferredReboot, deferredRebootRunID = reboot, patchRunID
		return errRebootDeferred
	}
	deferredReboot = nil
	hostRebooting = true
	return nil
}

func claimRebootNow() error {
	patchUpdateMu.Lock()
	defer patchUpdateMu.Unlock()
	switch {
	case hostRebooting:
		return errAlreadyReboots
	case activePatchRuns > 0:
		return errPatchRunActive
	case agentUpdating:
		return errAgentUpdating
	}
	hostRebooting = true
	return nil
}

func releaseReboot() {
	patchUpdateMu.Lock()
	hostRebooting = false
	patchUpdateMu.Unlock()
}

func withdrawRebootAfterFailedRun() {
	patchUpdateMu.Lock()
	dropped, runID := deferredReboot != nil, deferredRebootRunID
	deferredReboot, deferredRebootRunID = nil, ""
	otherPatchRunFailed = activePatchRuns > 1
	patchUpdateMu.Unlock()
	if dropped {
		logger.WithError(errRebootWithdrawn).Warn("Deferred reboot after patching skipped")
		reportRebootBlocked(runID, "the reboot was cancelled because "+errRebootWithdrawn.Error())
	}
}

func patchRunRefusal() string {
	patchUpdateMu.Lock()
	defer patchUpdateMu.Unlock()
	if hostRebooting {
		return msgHostRebooting
	}
	return msgAgentUpdating
}

func rejectPatchRun(patchRunID, reason string) {
	logger.WithField("patch_run_id", logutil.Sanitize(patchRunID)).Warn("Patch run refused: " + reason)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := client.New(cfgManager, logger).SendPatchOutput(ctx, patchRunID, "failed", "", reason); err != nil {
		logger.WithError(err).Warn("Failed to send patch failed output to server")
	}
}

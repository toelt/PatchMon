package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/pkgmgr"
)

const (
	rebootResultType    = "reboot_result"
	rebootResultStarted = "started"
	rebootResultRefused = "refused"
)

var (
	rebootNowStartLimit  = 20 * time.Second
	rebootNowLockLimit   = 15 * time.Second
	detectPackageManager = pkgmgr.Detect
)

type rebootResult struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
}

func handleRebootNow(requestID string, send func([]byte) error) {
	log := logger.WithField("request_id", logutil.Sanitize(requestID))
	ctx, cancel := context.WithTimeout(context.Background(), rebootNowStartLimit)
	defer cancel()
	result := rebootResult{Type: rebootResultType, RequestID: requestID, Status: rebootResultStarted}
	claimErr := claimRebootNow()
	err := claimErr
	if err == nil {
		err = rebootNow(ctx)
	}
	if err != nil {
		result.Status, result.Reason = rebootResultRefused, err.Error()
		log.WithError(err).Warn("Reboot request refused")
	} else {
		log.Info("Reboot requested by the server")
		watchAcceptedReboot(func() {
			log.Warn("The host has not rebooted after the reboot request, accepting patch runs again")
		})
	}
	if msg, marshalErr := json.Marshal(result); marshalErr != nil {
		log.WithError(marshalErr).Error("Failed to encode the reboot result")
	} else if sendErr := send(msg); sendErr != nil {
		log.WithError(sendErr).Warn("Failed to send the reboot result")
	}
	if claimErr == nil && err != nil {
		releaseReboot()
		applyDeferredAgentUpdate()
	}
}

func rebootNow(ctx context.Context) error {
	packageManager := detectPackageManager()
	if !supportsRebootAfterPatch(packageManager) {
		return fmt.Errorf("rebooting is not supported with package manager %q", packageManager)
	}
	if err := checkRebootCommand(); err != nil {
		return err
	}
	lockCtx, cancelLock := context.WithTimeout(ctx, rebootNowLockLimit)
	releaseLock, err := acquirePackageLock(lockCtx, packageManager)
	cancelLock()
	var held *heldError
	if errors.As(err, &held) {
		return fmt.Errorf("the package manager is busy: %s is held by another process", held.holder)
	}
	if err != nil {
		return fmt.Errorf("could not check whether the package manager is busy: %w", err)
	}
	if ctx.Err() != nil {
		releaseLock()
		return errors.New("the checks took too long, nothing was rebooted")
	}
	rebootCtx, cancelReboot := context.WithTimeout(context.Background(), rebootCommandTimeout)
	defer cancelReboot()
	if err := rebootHost(rebootCtx, nil); err != nil {
		releaseLock()
		return err
	}
	return nil
}

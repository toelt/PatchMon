package commands

import (
	"context"
	"errors"
	"io"
	"testing"

	"patchmon-agent/internal/client"

	"github.com/sirupsen/logrus"
)

func TestUbuntuRebootPreflightError(t *testing.T) {
	tests := []struct {
		name           string
		osType         string
		packageManager string
		wantError      bool
	}{
		{name: "Ubuntu APT", osType: "Ubuntu", packageManager: "apt"},
		{name: "Ubuntu version and APT case", osType: "Ubuntu 24.04", packageManager: "APT"},
		{name: "Debian", osType: "Debian GNU/Linux", packageManager: "apt", wantError: true},
		{name: "Ubuntu derivative", osType: "Pop!_OS", packageManager: "apt", wantError: true},
		{name: "non APT", osType: "ubuntu", packageManager: "dnf", wantError: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ubuntuRebootPreflightError(tc.osType, tc.packageManager)
			if (err != nil) != tc.wantError {
				t.Fatalf("error = %v, wantError %t", err, tc.wantError)
			}
		})
	}
}

func TestMaybeRebootAfterPatchGuards(t *testing.T) {
	patchErr := errors.New("apt failed")
	confirmed := client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}
	tests := []struct {
		name      string
		dryRun    bool
		stopped   bool
		stepErr   error
		requested bool
		ack       client.PatchCompletionAck
		wantErr   error
		wantCalls int
	}{
		{name: "dry run never reboots", dryRun: true, requested: true, ack: confirmed},
		{name: "failed run never reboots", stepErr: patchErr, requested: true, ack: confirmed, wantErr: patchErr},
		{name: "stopped run never reboots", stopped: true, requested: true, ack: confirmed, wantErr: errPatchRunStopped},
		{name: "unconfirmed completion never reboots", requested: true, ack: client.PatchCompletionAck{RebootAfterPatch: true}},
		{name: "server opt out never reboots", requested: true, ack: client.PatchCompletionAck{Completed: true}},
		{name: "request opt out never reboots", requested: false, ack: confirmed},
		{name: "confirmed real success reboots", requested: true, ack: confirmed, wantCalls: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			runner := func(context.Context, string, ...string) error {
				calls++
				return nil
			}
			err := maybeRebootAfterPatch(context.Background(), "run-"+tc.name, tc.dryRun, tc.stopped, tc.stepErr, tc.requested, tc.ack, nil, runner)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if calls != tc.wantCalls {
				t.Fatalf("runner calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}

func TestMaybeRebootAfterPatchHonorsLateStop(t *testing.T) {
	const runID = "late-stop-run"
	patchRunStopped.Store(runID, true)
	t.Cleanup(func() { patchRunStopped.Delete(runID) })
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		return nil
	}
	err := maybeRebootAfterPatch(context.Background(), runID, false, false, nil, true, client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}, nil, runner)
	if !errors.Is(err, errPatchRunStopped) {
		t.Fatalf("error = %v, want errPatchRunStopped", err)
	}
	if calls != 0 {
		t.Fatalf("runner calls = %d, want 0", calls)
	}
}

func TestMaybeRebootAfterPatchPreservesSuccessWhenRebootFails(t *testing.T) {
	previousLogger := logger
	logger = logrus.New()
	logger.SetOutput(io.Discard)
	t.Cleanup(func() { logger = previousLogger })
	rebootErr := errors.New("systemctl unavailable")
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		return rebootErr
	}
	err := maybeRebootAfterPatch(context.Background(), "reboot-failure-run", false, false, nil, true, client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}, nil, runner)
	if err != nil {
		t.Fatalf("reboot failure changed patch outcome: %v", err)
	}
	if calls != 1 {
		t.Fatalf("runner calls = %d, want 1", calls)
	}
}

func TestMaybeRebootAfterPatchPreservesSuccessWhenPreflightFails(t *testing.T) {
	previousLogger := logger
	logger = logrus.New()
	logger.SetOutput(io.Discard)
	t.Cleanup(func() { logger = previousLogger })
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		return nil
	}
	preflight := func() error { return errors.New("systemctl not found") }
	err := maybeRebootAfterPatch(context.Background(), "preflight-failure-run", false, false, nil, true, client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}, preflight, runner)
	if err != nil {
		t.Fatalf("preflight failure changed patch outcome: %v", err)
	}
	if calls != 0 {
		t.Fatalf("runner calls = %d, want 0", calls)
	}
}

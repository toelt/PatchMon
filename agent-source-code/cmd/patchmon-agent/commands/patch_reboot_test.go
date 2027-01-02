package commands

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/client"

	"github.com/sirupsen/logrus"
)

func stubReboot(t *testing.T) {
	t.Helper()
	stubAgentUpdater(t)
	previousLogger, previousLock, previousReport := logger, acquirePackageLock, reportRebootBlocked
	previousNotice, previousRetry, previousStillUp := packageLockNotice, rebootRetryInterval, rebootStillUpAfter
	previousRun, previousOS := runRebootCommand, hostOS
	runRebootCommand = func(_ context.Context, name string, _ ...string) error {
		t.Errorf("the test tried to run %s", name)
		return errors.New("not in tests")
	}
	packageLockNotice, rebootRetryInterval = 10*time.Millisecond, time.Millisecond
	reportRebootBlocked = func(string, string) {}
	logger = logrus.New()
	logger.SetOutput(io.Discard)
	acquirePackageLock = func(context.Context, string) (func(), error) { return func() {}, nil }
	t.Cleanup(func() {
		logger, acquirePackageLock, reportRebootBlocked = previousLogger, previousLock, previousReport
		packageLockNotice, rebootRetryInterval, rebootStillUpAfter = previousNotice, previousRetry, previousStillUp
		runRebootCommand, hostOS = previousRun, previousOS
	})
}

func requestReboot(runID string, runner rebootCommandRunner) error {
	ack := client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}
	return maybeRebootAfterPatch(context.Background(), runID, "apt", false, false, nil, true, ack, nil, runner)
}

func recordBlockedReports(reports *[]string) {
	reportRebootBlocked = func(runID, reason string) { *reports = append(*reports, runID+": "+reason) }
}

func countingRunner(calls *int, err error) rebootCommandRunner {
	return func(context.Context, string, ...string) error {
		*calls++
		return err
	}
}

func TestRebootRefusesNewPatchRunsAndAgentUpdates(t *testing.T) {
	stubReboot(t)
	updates := 0
	agentUpdater = func() error { updates++; return nil }
	end, _ := beginPatchRun()
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		if _, ok := beginPatchRun(); ok {
			t.Error("a patch run started after the reboot was decided")
		}
		if reason := patchRunRefusal(); reason != msgHostRebooting {
			t.Errorf("refusal = %q, want %q", reason, msgHostRebooting)
		}
		return nil
	}
	if err := requestReboot("run-a", runner); err != nil {
		t.Fatal(err)
	}
	if deferred, err := updateAgentUnlessPatching(); err != nil || !deferred {
		t.Fatalf("agent update while rebooting: deferred=%v err=%v", deferred, err)
	}
	end()
	if calls != 1 || updates != 0 {
		t.Fatalf("reboots = %d, updates = %d, want 1 and 0", calls, updates)
	}
	if _, ok := beginPatchRun(); ok {
		t.Fatal("a patch run started while the host was going down")
	}
}

func TestRebootDeferredWhileAnotherPatchRunIsActive(t *testing.T) {
	stubReboot(t)
	endA, _ := beginPatchRun()
	endB, _ := beginPatchRun()
	calls := 0
	if err := requestReboot("run-a", countingRunner(&calls, nil)); err != nil {
		t.Fatal(err)
	}
	endA()
	if calls != 0 {
		t.Fatal("rebooted while another patch run was active")
	}
	endB()
	if calls != 1 {
		t.Fatalf("reboots after the last run = %d, want 1", calls)
	}
}

func TestDeferredRebootFailureStillAppliesAgentUpdate(t *testing.T) {
	stubReboot(t)
	updates := 0
	agentUpdater = func() error { updates++; return nil }
	endA, _ := beginPatchRun()
	endB, _ := beginPatchRun()
	calls := 0
	_ = requestReboot("run-a", countingRunner(&calls, errors.New("refused")))
	if deferred, _ := updateAgentUnlessPatching(); !deferred {
		t.Fatal("update not deferred")
	}
	endA()
	endB()
	if calls != rebootCommandAttempts || updates != 1 {
		t.Fatalf("reboots = %d, updates = %d, want %d and 1", calls, updates, rebootCommandAttempts)
	}
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("patch runs must be allowed again after a failed reboot")
	}
	end()
}

func TestRebootWithdrawnWhenAnotherPatchRunFails(t *testing.T) {
	for _, failsFirst := range []bool{true, false} {
		stubReboot(t)
		var reports []string
		recordBlockedReports(&reports)
		endA, _ := beginPatchRun()
		endB, _ := beginPatchRun()
		calls := 0
		runner := countingRunner(&calls, nil)
		if failsFirst {
			withdrawRebootAfterFailedRun()
			endB()
			_ = requestReboot("run-a", runner)
			endA()
		} else {
			_ = requestReboot("run-a", runner)
			endA()
			withdrawRebootAfterFailedRun()
			endB()
		}
		if calls != 0 {
			t.Fatalf("failsFirst=%t: rebooted after another run failed", failsFirst)
		}
		if len(reports) != 1 || !strings.HasPrefix(reports[0], "run-a: ") {
			t.Fatalf("failsFirst=%t: reports = %q, want one for run-a", failsFirst, reports)
		}
		end, _ := beginPatchRun()
		_ = requestReboot("run-c", runner)
		end()
		if calls != 1 {
			t.Fatalf("failsFirst=%t: a later clean run rebooted %d times, want 1", failsFirst, calls)
		}
		releaseReboot()
	}
}

func TestRebootHoldsPackageLockUntilRebootFails(t *testing.T) {
	stubReboot(t)
	held := false
	var reports []string
	recordBlockedReports(&reports)
	acquirePackageLock = func(context.Context, string) (func(), error) {
		held = true
		return func() { held = false }, nil
	}
	runner := func(context.Context, string, ...string) error {
		if !held {
			t.Error("reboot requested without the package lock")
		}
		return errors.New("refused")
	}
	_ = requestReboot("run-a", runner)
	if held {
		t.Fatal("package lock still held after the reboot failed")
	}
	if len(reports) != 1 || !strings.Contains(reports[0], "refused") {
		t.Fatalf("reports = %q, want one with the command error", reports)
	}
}

func TestRebootWaitsUntilPackageManagerIsDone(t *testing.T) {
	stubReboot(t)
	var reports []string
	recordBlockedReports(&reports)
	attempts := 0
	acquirePackageLock = func(ctx context.Context, _ string) (func(), error) {
		attempts++
		if attempts == 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if _, limited := ctx.Deadline(); limited {
			t.Error("the wait after the notice must not have a time limit")
		}
		if len(reports) != 1 {
			t.Errorf("reports before the long wait = %q, want one", reports)
		}
		return func() {}, nil
	}
	calls := 0
	if err := requestReboot("run-a", countingRunner(&calls, nil)); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(reports) != 1 {
		t.Fatalf("reboots = %d, reports = %q, want one of each", calls, reports)
	}
}

func TestRebootCommandIsRetried(t *testing.T) {
	stubReboot(t)
	var reports []string
	recordBlockedReports(&reports)
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		if calls < rebootCommandAttempts {
			return errors.New("inhibited")
		}
		return nil
	}
	if err := requestReboot("run-a", runner); err != nil {
		t.Fatal(err)
	}
	if calls != rebootCommandAttempts || len(reports) != 0 {
		t.Fatalf("reboots = %d, reports = %q, want %d and none", calls, reports, rebootCommandAttempts)
	}
}

func TestSupportsRebootAfterPatch(t *testing.T) {
	for _, packageManager := range []string{"apt", "dnf", "yum", "zypper", "apk", "pacman", "windows"} {
		if !supportsRebootAfterPatch(packageManager) {
			t.Errorf("%s is not supported", packageManager)
		}
	}
	for _, packageManager := range []string{"", "pkg", "unknown"} {
		if supportsRebootAfterPatch(packageManager) {
			t.Errorf("%q is supported", packageManager)
		}
		if err := rebootRuntimePreflight(packageManager)(); err == nil {
			t.Errorf("%q passed the preflight", packageManager)
		}
	}
}

func TestRebootLocksTheHostsPackageManager(t *testing.T) {
	stubReboot(t)
	var got string
	acquirePackageLock = func(_ context.Context, packageManager string) (func(), error) {
		got = packageManager
		return func() {}, nil
	}
	calls := 0
	ack := client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}
	if err := maybeRebootAfterPatch(context.Background(), "run-a", "zypper", false, false, nil, true, ack, nil, countingRunner(&calls, nil)); err != nil {
		t.Fatal(err)
	}
	if got != "zypper" || calls != 1 {
		t.Fatalf("locked %q and rebooted %d times, want zypper and 1", got, calls)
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
			stubReboot(t)
			calls := 0
			runner := func(context.Context, string, ...string) error {
				calls++
				return nil
			}
			err := maybeRebootAfterPatch(context.Background(), "run-"+tc.name, "apt", tc.dryRun, tc.stopped, tc.stepErr, tc.requested, tc.ack, nil, runner)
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
	err := maybeRebootAfterPatch(context.Background(), runID, "apt", false, false, nil, true, client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}, nil, runner)
	if !errors.Is(err, errPatchRunStopped) {
		t.Fatalf("error = %v, want errPatchRunStopped", err)
	}
	if calls != 0 {
		t.Fatalf("runner calls = %d, want 0", calls)
	}
}

func TestMaybeRebootAfterPatchPreservesSuccessWhenRebootFails(t *testing.T) {
	stubReboot(t)
	rebootErr := errors.New("systemctl unavailable")
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		return rebootErr
	}
	err := maybeRebootAfterPatch(context.Background(), "reboot-failure-run", "apt", false, false, nil, true, client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}, nil, runner)
	if err != nil {
		t.Fatalf("reboot failure changed patch outcome: %v", err)
	}
	if calls != rebootCommandAttempts {
		t.Fatalf("runner calls = %d, want %d", calls, rebootCommandAttempts)
	}
}

func TestMaybeRebootAfterPatchPreservesSuccessWhenPreflightFails(t *testing.T) {
	stubReboot(t)
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		return nil
	}
	preflight := func() error { return errors.New("systemctl not found") }
	err := maybeRebootAfterPatch(context.Background(), "preflight-failure-run", "apt", false, false, nil, true, client.PatchCompletionAck{Completed: true, RebootAfterPatch: true}, preflight, runner)
	if err != nil {
		t.Fatalf("preflight failure changed patch outcome: %v", err)
	}
	if calls != 0 {
		t.Fatalf("runner calls = %d, want 0", calls)
	}
}

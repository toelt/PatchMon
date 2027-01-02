package commands

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func stubRebootNow(t *testing.T) *int {
	t.Helper()
	stubWindowsHost(t)
	previousDetect, previousStart, previousLockLimit := detectPackageManager, rebootNowStartLimit, rebootNowLockLimit
	t.Cleanup(func() {
		detectPackageManager, rebootNowStartLimit, rebootNowLockLimit = previousDetect, previousStart, previousLockLimit
	})
	detectPackageManager = func() string { return windowsPackageManager }
	reboots := 0
	runRebootCommand = countingRunner(&reboots, nil)
	return &reboots
}

func sendRebootNow(t *testing.T) rebootResult {
	t.Helper()
	var results []rebootResult
	handleRebootNow("req-1", func(msg []byte) error {
		var result rebootResult
		if err := json.Unmarshal(msg, &result); err != nil {
			t.Fatal(err)
		}
		results = append(results, result)
		return nil
	})
	if len(results) != 1 || results[0].Type != "reboot_result" || results[0].RequestID != "req-1" {
		t.Fatalf("results = %+v, want one reboot_result for req-1", results)
	}
	return results[0]
}

func requirePatchRunsAllowed(t *testing.T, want bool) {
	t.Helper()
	end, ok := beginPatchRun()
	if ok != want {
		t.Fatalf("patch runs allowed = %v, want %v", ok, want)
	}
	if ok {
		end()
	}
}

func TestRebootNowStarts(t *testing.T) {
	reboots := stubRebootNow(t)
	released := false
	acquirePackageLock = func(context.Context, string) (func(), error) { return func() { released = true }, nil }
	if got := sendRebootNow(t); got.Status != "started" || got.Reason != "" {
		t.Fatalf("result = %+v, want started", got)
	}
	if *reboots != 1 || released {
		t.Fatalf("reboots = %d, lock released = %v, want 1 and a held lock", *reboots, released)
	}
	requirePatchRunsAllowed(t, false)
	if got := sendRebootNow(t); got.Status != "refused" || got.Reason != errAlreadyReboots.Error() {
		t.Fatalf("second request = %+v, want a refusal", got)
	}
	requirePatchRunsAllowed(t, false)
	if *reboots != 1 {
		t.Fatalf("reboots = %d, want 1", *reboots)
	}
}

func TestRebootNowStartsWhenTheAnswerCannotBeSent(t *testing.T) {
	reboots := stubRebootNow(t)
	handleRebootNow("req-1", func([]byte) error { return errors.New("connection closed") })
	if *reboots != 1 {
		t.Fatalf("reboots = %d, want 1", *reboots)
	}
	requirePatchRunsAllowed(t, false)
}

func TestRebootNowRefusals(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T)
		want    string
		reboots int
	}{
		{name: "unsupported package manager", want: "not supported", setup: func(*testing.T) {
			detectPackageManager = func() string { return "pkg" }
		}},
		{name: "no reboot command", want: "not found", setup: func(t *testing.T) { t.Setenv("SystemRoot", t.TempDir()) }},
		{name: "package manager busy", want: "the package manager is busy: Windows Update is held by another process", setup: func(*testing.T) {
			rebootNowLockLimit = 20 * time.Millisecond
			acquirePackageLock = func(ctx context.Context, _ string) (func(), error) {
				return waitUntilIdle(ctx, time.Millisecond, func(context.Context) (string, error) { return "Windows Update", nil })
			}
		}},
		{name: "busy check too slow", want: "could not check whether the package manager is busy", setup: func(*testing.T) {
			rebootNowLockLimit = 20 * time.Millisecond
			acquirePackageLock = func(ctx context.Context, _ string) (func(), error) {
				return waitUntilIdle(ctx, time.Millisecond, func(ctx context.Context) (string, error) {
					<-ctx.Done()
					return "", ctx.Err()
				})
			}
		}},
		{name: "start limit passed", want: "took too long", setup: func(*testing.T) { rebootNowStartLimit = 0 }},
		{name: "reboot command fails", want: "access denied", reboots: 1, setup: func(*testing.T) {
			run := runRebootCommand
			runRebootCommand = func(ctx context.Context, name string, args ...string) error {
				_ = run(ctx, name, args...)
				return errors.New("access denied")
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reboots := stubRebootNow(t)
			held := 0
			acquirePackageLock = func(context.Context, string) (func(), error) {
				held++
				return func() { held-- }, nil
			}
			tc.setup(t)
			got := sendRebootNow(t)
			if got.Status != "refused" || !strings.Contains(got.Reason, tc.want) {
				t.Fatalf("result = %+v, want a refusal containing %q", got, tc.want)
			}
			if *reboots != tc.reboots || held != 0 {
				t.Fatalf("reboots = %d, locks still held = %d, want %d and 0", *reboots, held, tc.reboots)
			}
			requirePatchRunsAllowed(t, true)
		})
	}
}

func TestRebootNowRefusedWhileTheAgentIsBusy(t *testing.T) {
	reboots := stubRebootNow(t)
	end, _ := beginPatchRun()
	if got := sendRebootNow(t); got.Reason != errPatchRunActive.Error() {
		t.Fatalf("during a patch run: %+v", got)
	}
	end()
	var during rebootResult
	agentUpdater = func() error {
		during = sendRebootNow(t)
		return nil
	}
	if _, err := updateAgentUnlessPatching(); err != nil {
		t.Fatal(err)
	}
	if during.Reason != errAgentUpdating.Error() {
		t.Fatalf("during an agent update: %+v", during)
	}
	if *reboots != 0 {
		t.Fatalf("reboots = %d, want 0", *reboots)
	}
}

func TestAgentUpdateRunsAfterARefusedReboot(t *testing.T) {
	stubRebootNow(t)
	updates, answered := 0, false
	agentUpdater = func() error {
		if !answered {
			t.Error("the update ran before the refusal was sent")
		}
		updates++
		return nil
	}
	acquirePackageLock = func(context.Context, string) (func(), error) {
		if deferred, err := updateAgentUnlessPatching(); err != nil || !deferred {
			t.Errorf("update during the checks: deferred=%v err=%v", deferred, err)
		}
		return nil, errors.New("COM failed")
	}
	handleRebootNow("req-1", func([]byte) error { answered = true; return nil })
	if updates != 1 {
		t.Fatalf("updates = %d, want 1", updates)
	}
}

func TestAbortedRebootNowAllowsPatchRunsAgain(t *testing.T) {
	stubRebootNow(t)
	rebootStillUpAfter = 300 * time.Millisecond
	updated := make(chan struct{})
	agentUpdater = func() error { close(updated); return nil }
	if got := sendRebootNow(t); got.Status != "started" {
		t.Fatalf("result = %+v", got)
	}
	if deferred, _ := updateAgentUnlessPatching(); !deferred {
		t.Fatal("the agent update was not deferred while the restart was pending")
	}
	select {
	case <-updated:
	case <-time.After(5 * time.Second):
		t.Fatal("the deferred agent update did not run after the restart was aborted")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if end, ok := beginPatchRun(); ok {
			end()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("patch runs are still refused after the restart was aborted")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWaitUntilIdleNamesTheHolderWhenTheLastCheckIsCutOff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	checks := 0
	_, err := waitUntilIdle(ctx, time.Millisecond, func(ctx context.Context) (string, error) {
		checks++
		if checks == 1 {
			return "Windows Installer", nil
		}
		<-ctx.Done()
		return "", ctx.Err()
	})
	var held *heldError
	if !errors.As(err, &held) || held.holder != "Windows Installer" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the holder and the deadline", err)
	}
}

func TestRebootRequestOverTheServerConnection(t *testing.T) {
	stubRebootNow(t)
	fakeOutputServer(t)
	answers := make(chan rebootResult, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.WriteJSON(map[string]string{"type": "reboot_host"})
		_ = conn.WriteJSON(map[string]string{"type": "reboot_host", "request_id": "req-1"})
		var answer rebootResult
		if err := conn.ReadJSON(&answer); err == nil {
			answers <- answer
		}
	}))
	t.Cleanup(srv.Close)
	cfgManager.GetConfig().PatchmonServer = srv.URL
	backoff := time.Second
	if connected, _ := connectOnce(make(chan wsMsg), &backoff); !connected {
		t.Fatal("the agent did not connect")
	}
	select {
	case answer := <-answers:
		if answer != (rebootResult{Type: "reboot_result", RequestID: "req-1", Status: "started"}) {
			t.Fatalf("answer = %+v", answer)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server got no answer")
	}
}

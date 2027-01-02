package commands

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/packages"
	"patchmon-agent/pkg/models"
)

func stubWindowsHost(t *testing.T) {
	t.Helper()
	stubReboot(t)
	hostOS = "windows"
	root := t.TempDir()
	t.Setenv("SystemRoot", root)
	shutdown := windowsShutdownPath()
	if err := os.MkdirAll(filepath.Dir(shutdown), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shutdown, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func confirmingServer(t *testing.T, reboot bool) {
	t.Helper()
	fakeOutputServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body outputPost
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]bool{"completed": body.Stage == "completed", "reboot_after_patch": reboot})
	}))
	t.Cleanup(srv.Close)
	cfgManager.GetConfig().PatchmonServer = srv.URL
}

func TestWindowsRunReboots(t *testing.T) {
	tests := []struct {
		name      string
		result    packages.WindowsPatchResult
		dryRun    bool
		stopped   bool
		requested bool
		confirmed bool
		want      int
	}{
		{name: "completed", result: packages.WindowsPatchResult{Stage: "completed"}, requested: true, confirmed: true, want: 1},
		{name: "completed with skipped items", result: packages.WindowsPatchResult{Stage: "completed", ErrorMessage: "1 skipped"}, requested: true, confirmed: true, want: 1},
		{name: "not requested", result: packages.WindowsPatchResult{Stage: "completed", RebootRequired: true}, confirmed: true},
		{name: "not confirmed by the server", result: packages.WindowsPatchResult{Stage: "completed"}, requested: true},
		{name: "failed", result: packages.WindowsPatchResult{Stage: "failed", ErrorMessage: "1 of 2 failed", RebootRequired: true}, requested: true, confirmed: true},
		{name: "stopped", result: packages.WindowsPatchResult{Stage: "cancelled"}, stopped: true, requested: true, confirmed: true},
		{name: "dry run", result: packages.WindowsPatchResult{Stage: "dry_run_completed"}, dryRun: true, requested: true, confirmed: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubWindowsHost(t)
			confirmingServer(t, tc.confirmed)
			previousReport := sendPostPatchReport
			t.Cleanup(func() { sendPostPatchReport = previousReport })
			reported := false
			sendPostPatchReport = func() { reported = true }
			const runID = "11111111-1111-4111-8111-111111111111"
			runWindowsPatch = func(context.Context, context.Context, packages.WindowsPatchRequest, packages.WindowsPatchHooks, func() []models.Package) packages.WindowsPatchResult {
				if tc.stopped {
					patchRunStopped.Store(runID, true)
				}
				return tc.result
			}
			reboots := 0
			runRebootCommand = func(context.Context, string, ...string) error {
				if !reported {
					t.Error("rebooted before the post-patch report")
				}
				reboots++
				return nil
			}
			end, ok := beginPatchRun()
			if !ok {
				t.Fatal("patch run refused")
			}
			defer end()
			_ = runPatchWindows(runID, packages.WindowsPatchRequest{PatchAll: true, IncludeUpdates: true, DryRun: tc.dryRun, RebootAfterPatch: tc.requested}, "")
			if reboots != tc.want {
				t.Fatalf("reboots = %d, want %d", reboots, tc.want)
			}
		})
	}
}

func TestWindowsRebootCommand(t *testing.T) {
	stubWindowsHost(t)
	var got []string
	runner := func(_ context.Context, name string, args ...string) error {
		got = append([]string{name}, args...)
		return nil
	}
	if err := checkRebootCommand(); err != nil {
		t.Fatal(err)
	}
	if err := rebootHost(context.Background(), runner); err != nil {
		t.Fatal(err)
	}
	want := []string{windowsShutdownPath(), "/r", "/t", "60", "/d", "p:2:17", "/c", windowsRebootMessage}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("command = %q, want %q", got, want)
	}
}

func TestAbortedWindowsRebootAllowsPatchRunsAgain(t *testing.T) {
	stubWindowsHost(t)
	rebootStillUpAfter = 20 * time.Millisecond
	reports := make(chan string, 1)
	reportRebootBlocked = func(runID, reason string) { reports <- runID + ": " + reason }
	end, _ := beginPatchRun()
	calls := 0
	if err := requestReboot("run-a", countingRunner(&calls, nil)); err != nil {
		t.Fatal(err)
	}
	end()
	if _, ok := beginPatchRun(); ok {
		t.Fatal("a patch run started while the restart was pending")
	}
	select {
	case report := <-reports:
		if !strings.HasPrefix(report, "run-a: ") || !strings.Contains(report, "still running") {
			t.Fatalf("report = %q", report)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the aborted restart was not reported")
	}
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("patch runs are still refused after the restart was aborted")
	}
	end()
}

func TestWaitUntilIdle(t *testing.T) {
	answers := []string{"Windows Installer", "Windows Update", ""}
	checks := 0
	release, err := waitUntilIdle(context.Background(), time.Millisecond, func(context.Context) (string, error) {
		checks++
		return answers[checks-1], nil
	})
	if err != nil || checks != 3 {
		t.Fatalf("checks = %d, err = %v, want 3 and none", checks, err)
	}
	release()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := waitUntilIdle(ctx, time.Millisecond, func(context.Context) (string, error) { return "Windows Update", nil }); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "Windows Update") {
		t.Fatalf("error = %v, want a deadline error naming the holder", err)
	}

	broken := errors.New("COM failed")
	if _, err := waitUntilIdle(context.Background(), time.Millisecond, func(context.Context) (string, error) { return "", broken }); !errors.Is(err, broken) {
		t.Fatalf("error = %v, want the check's error", err)
	}
}

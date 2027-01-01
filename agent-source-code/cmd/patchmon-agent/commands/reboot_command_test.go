package commands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRebootHostCommandConstruction(t *testing.T) {
	type contextKey struct{}
	ctx := context.WithValue(context.Background(), contextKey{}, "test-context")
	calls := 0
	runner := func(gotCtx context.Context, name string, args ...string) error {
		calls++
		if gotCtx.Value(contextKey{}) != "test-context" {
			t.Error("runner did not receive the caller's context")
		}
		if name != "systemctl" {
			t.Errorf("executable = %q, want systemctl", name)
		}
		if want := []string{"reboot"}; !reflect.DeepEqual(args, want) {
			t.Errorf("arguments = %q, want %q", args, want)
		}
		return nil
	}
	if err := rebootHost(ctx, runner); err != nil {
		t.Fatalf("rebootHost returned error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("runner calls = %d, want 1", calls)
	}
}

func TestRebootHostWrapsRunnerFailures(t *testing.T) {
	runnerErr := errors.New("permission denied")
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		return runnerErr
	}
	err := rebootHost(context.Background(), runner)
	if !errors.Is(err, runnerErr) {
		t.Fatalf("error = %v, want wrapped runner error", err)
	}
	if !strings.Contains(err.Error(), "systemctl reboot") {
		t.Fatalf("error = %q, want command context", err)
	}
	if calls != 1 {
		t.Fatalf("runner calls = %d, want 1", calls)
	}
}

func TestRebootHostPropagatesContextCancellation(t *testing.T) {
	runner := func(ctx context.Context, name string, args ...string) error {
		if name != "systemctl" || !reflect.DeepEqual(args, []string{"reboot"}) {
			t.Fatalf("command = %q %q, want systemctl reboot", name, args)
		}
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := rebootHost(ctx, runner); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func stubInit(t *testing.T, systemd, openrc bool) {
	t.Helper()
	previousSystemd, previousOpenrc := systemdRunDir, openrcRunDir
	t.Cleanup(func() { systemdRunDir, openrcRunDir = previousSystemd, previousOpenrc })
	dir := t.TempDir()
	systemdRunDir, openrcRunDir = filepath.Join(dir, "systemd"), filepath.Join(dir, "openrc")
	for path, present := range map[string]bool{systemdRunDir: systemd, openrcRunDir: openrc} {
		if present {
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRebootHostUsesTheRunningInitSystem(t *testing.T) {
	tests := []struct {
		name            string
		systemd, openrc bool
		want            []string
	}{
		{name: "systemd", systemd: true, want: []string{"systemctl", "reboot"}},
		{name: "OpenRC", openrc: true, want: []string{"reboot"}},
		{name: "both prefers systemd", systemd: true, openrc: true, want: []string{"systemctl", "reboot"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubInit(t, tc.systemd, tc.openrc)
			var got []string
			runner := func(_ context.Context, name string, args ...string) error {
				got = append([]string{name}, args...)
				return nil
			}
			if err := rebootHost(context.Background(), runner); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("command = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCheckRebootCommand(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	stubInit(t, false, false)
	if err := checkRebootCommand(); !errors.Is(err, errUnknownInit) {
		t.Fatalf("no init: error = %v, want errUnknownInit", err)
	}
	stubInit(t, false, true)
	if err := checkRebootCommand(); err == nil || !strings.Contains(err.Error(), "reboot not found") {
		t.Fatalf("missing command: error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(bin, "reboot"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkRebootCommand(); err != nil {
		t.Fatalf("OpenRC with reboot: %v", err)
	}
}

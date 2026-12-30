package system

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestRebootUbuntuCommandConstruction(t *testing.T) {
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
	if err := RebootUbuntu(ctx, runner); err != nil {
		t.Fatalf("RebootUbuntu returned error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("runner calls = %d, want 1", calls)
	}
}

func TestRebootUbuntuWrapsRunnerFailures(t *testing.T) {
	runnerErr := errors.New("permission denied")
	calls := 0
	runner := func(context.Context, string, ...string) error {
		calls++
		return runnerErr
	}
	err := RebootUbuntu(context.Background(), runner)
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

func TestRebootUbuntuPropagatesContextCancellation(t *testing.T) {
	runner := func(ctx context.Context, name string, args ...string) error {
		if name != "systemctl" || !reflect.DeepEqual(args, []string{"reboot"}) {
			t.Fatalf("command = %q %q, want systemctl reboot", name, args)
		}
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RebootUbuntu(ctx, runner); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

//go:build !windows

package commands

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const lockHelperEnv = "PATCHMON_TEST_LOCK_PATH"

func TestLockHelperProcess(t *testing.T) {
	path := os.Getenv(lockHelperEnv)
	if path == "" {
		t.Skip("helper process only")
	}
	if _, err := acquireFileLock(context.Background(), path, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func holdLockInOtherProcess(t *testing.T, path string) (release func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelperProcess$")
	cmd.Env = append(os.Environ(), lockHelperEnv+"="+path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("helper said %q, err %v", line, err)
	}
	return func() { _ = stdin.Close() }
}

func TestAcquireFileLockTimesOutWhileHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock-frontend")
	holdLockInOtherProcess(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	release, err := acquireFileLock(ctx, path, 5*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) || release != nil {
		t.Fatalf("release set = %t, err = %v, want deadline exceeded", release != nil, err)
	}
}

func TestAcquireFileLockWaitsForRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock-frontend")
	releaseOther := holdLockInOtherProcess(t, path)
	go func() {
		time.Sleep(50 * time.Millisecond)
		releaseOther()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	release, err := acquireFileLock(ctx, path, 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestAcquireFileLockReportsUnusablePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "lock-frontend")
	if _, err := acquireFileLock(context.Background(), path, time.Millisecond); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want not exist", err)
	}
}

func TestAcquireLockWithFlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	release, err := acquireLock(context.Background(), path, time.Millisecond, tryFlock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := acquireLock(ctx, path, time.Millisecond, tryFlock); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second lock: err = %v, want deadline exceeded", err)
	}
	release()
	release, err = acquireLock(context.Background(), path, time.Millisecond, tryFlock)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestAcquireZyppLock(t *testing.T) {
	tests := []struct {
		name     string
		pidFile  string
		cmdline  string
		wantWait bool
	}{
		{name: "no pid file"},
		{name: "empty pid file", pidFile: "\n"},
		{name: "dead process", pidFile: "4242\n"},
		{name: "zombie process", pidFile: "77\n"},
		{name: "running zypper", pidFile: "77\n", cmdline: "zypper\x00patch", wantWait: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			procDir, pidPath := filepath.Join(dir, "proc"), filepath.Join(dir, "zypp.pid")
			if err := os.MkdirAll(filepath.Join(procDir, "77"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(procDir, "77", "cmdline"), []byte(tc.cmdline), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.pidFile != "" {
				if err := os.WriteFile(pidPath, []byte(tc.pidFile), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			release, err := acquireZyppLock(ctx, filepath.Join(dir, "rpm.lock"), pidPath, procDir, time.Millisecond)
			if tc.wantWait {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("err = %v, want deadline exceeded", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			release()
		})
	}
}

func TestWaitForLockFileRemoval(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db.lck")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := waitForLockFileRemoval(ctx, path, time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := waitForLockFileRemoval(context.Background(), path, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("waiting created the lock file, which would outlive the reboot")
	}
}

func TestLookupLockPathRejectsUnusableOutput(t *testing.T) {
	if got, err := lookupLockPath(context.Background(), "echo", "/var/lib/rpm//.rpm.lock"); err != nil || got != "/var/lib/rpm/.rpm.lock" {
		t.Fatalf("path = %q, err = %v", got, err)
	}
	for _, output := range []string{"", "%{_rpmlock_path}", "%{_dbpath}/.rpm.lock", "relative/path"} {
		if got, err := lookupLockPath(context.Background(), "echo", output); err == nil {
			t.Errorf("output %q gave path %q", output, got)
		}
	}
}

func TestAcquireHostPackageLockRejectsUnknownManager(t *testing.T) {
	if _, err := acquireHostPackageLock(context.Background(), "pkg"); err == nil {
		t.Fatal("no error for an unsupported package manager")
	}
}

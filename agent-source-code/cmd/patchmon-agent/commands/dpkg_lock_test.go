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

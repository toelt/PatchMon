//go:build !windows

package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	dpkgFrontendLockPath    = "/var/lib/dpkg/lock-frontend"
	apkLockPath             = "/lib/apk/db/lock"
	zyppPidPath             = "/run/zypp.pid"
	procPath                = "/proc"
	packageLockPollInterval = 2 * time.Second
	lockPathLookupTimeout   = 30 * time.Second
)

type tryLockFunc func(fd int) error

func acquireHostPackageLock(ctx context.Context, packageManager string) (release func(), err error) {
	switch packageManager {
	case "apt":
		return acquireFileLock(ctx, dpkgFrontendLockPath, packageLockPollInterval)
	case "dnf", "yum":
		path, err := rpmLockPath(ctx)
		if err != nil {
			return nil, err
		}
		return acquireFileLock(ctx, path, packageLockPollInterval)
	case "zypper":
		path, err := rpmLockPath(ctx)
		if err != nil {
			return nil, err
		}
		return acquireZyppLock(ctx, path, zyppPidPath, procPath, packageLockPollInterval)
	case "apk":
		return acquireLock(ctx, apkLockPath, packageLockPollInterval, tryFlock)
	case "pacman":
		path, err := pacmanLockPath(ctx)
		if err != nil {
			return nil, err
		}
		return waitForLockFileRemoval(ctx, path, packageLockPollInterval)
	}
	return nil, fmt.Errorf("no package lock is known for %q", packageManager)
}

func acquireFileLock(ctx context.Context, path string, poll time.Duration) (release func(), err error) {
	return acquireLock(ctx, path, poll, tryFcntlLock)
}

func tryFcntlLock(fd int) error {
	lock := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart}
	return syscall.FcntlFlock(uintptr(fd), syscall.F_SETLK, &lock)
}

func tryFlock(fd int) error {
	return syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
}

func acquireLock(ctx context.Context, path string, poll time.Duration, try tryLockFunc) (release func(), err error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC, 0o640)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	for {
		err := try(fd)
		if err == nil {
			return func() { _ = syscall.Close(fd) }, nil
		}
		if !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EINTR) {
			_ = syscall.Close(fd)
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if err := waitForNextPoll(ctx, path, poll); err != nil {
			_ = syscall.Close(fd)
			return nil, err
		}
	}
}

func waitForNextPoll(ctx context.Context, path string, poll time.Duration) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("%s is held by another process: %w", path, ctx.Err())
	case <-time.After(poll):
		return nil
	}
}

func acquireZyppLock(ctx context.Context, rpmLock, pidPath, procDir string, poll time.Duration) (release func(), err error) {
	for {
		release, err := acquireFileLock(ctx, rpmLock, poll)
		if err != nil {
			return nil, err
		}
		running, err := zyppRunning(pidPath, procDir)
		if err != nil {
			release()
			return nil, err
		}
		if !running {
			return release, nil
		}
		release()
		if err := waitForNextPoll(ctx, pidPath, poll); err != nil {
			return nil, err
		}
	}
}

func zyppRunning(pidPath, procDir string) (bool, error) {
	data, err := os.ReadFile(pidPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return false, nil
	}
	cmdline, err := os.ReadFile(filepath.Join(procDir, strconv.Itoa(pid), "cmdline"))
	return err == nil && len(cmdline) > 0, nil
}

func waitForLockFileRemoval(ctx context.Context, path string, poll time.Duration) (release func(), err error) {
	for {
		_, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return func() {}, nil
		}
		if err != nil {
			return nil, err
		}
		if err := waitForNextPoll(ctx, path, poll); err != nil {
			return nil, err
		}
	}
}

func rpmLockPath(ctx context.Context) (string, error) {
	return lookupLockPath(ctx, "rpm", "--eval", "%{_rpmlock_path}")
}

func pacmanLockPath(ctx context.Context) (string, error) {
	dir, err := lookupLockPath(ctx, "pacman-conf", "DBPath")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "db.lck"), nil
}

func lookupLockPath(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, lockPathLookupTimeout)
	defer cancel()
	command := strings.Join(append([]string{name}, args...), " ")
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", fmt.Errorf("%s failed: %w", command, err)
	}
	path := strings.TrimSpace(string(out))
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\n%") {
		return "", fmt.Errorf("%s returned no usable path: %q", command, path)
	}
	return filepath.Clean(path), nil
}

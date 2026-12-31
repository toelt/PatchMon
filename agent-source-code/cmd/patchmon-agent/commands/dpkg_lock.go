//go:build !windows

package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"
)

const (
	dpkgFrontendLockPath = "/var/lib/dpkg/lock-frontend"
	dpkgLockPollInterval = 2 * time.Second
)

func acquireDpkgLock(ctx context.Context) (release func(), err error) {
	return acquireFileLock(ctx, dpkgFrontendLockPath, dpkgLockPollInterval)
}

func acquireFileLock(ctx context.Context, path string, poll time.Duration) (release func(), err error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC, 0o640)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	for {
		lock := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart}
		err := syscall.FcntlFlock(uintptr(fd), syscall.F_SETLK, &lock)
		if err == nil {
			return func() { _ = syscall.Close(fd) }, nil
		}
		if !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EINTR) {
			_ = syscall.Close(fd)
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		select {
		case <-ctx.Done():
			_ = syscall.Close(fd)
			return nil, fmt.Errorf("%s is held by another process: %w", path, ctx.Err())
		case <-time.After(poll):
		}
	}
}

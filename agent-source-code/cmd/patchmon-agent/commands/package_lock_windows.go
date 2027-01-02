//go:build windows

package commands

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"patchmon-agent/internal/winexec"

	"golang.org/x/sys/windows"
)

const (
	windowsBusyPollInterval = 10 * time.Second
	windowsBusyCheckTimeout = time.Minute
	windowsInstallerMutex   = `Global\_MSIExecute`
	windowsUpdateBusyScript = `$ErrorActionPreference = 'Stop'; [bool](New-Object -ComObject Microsoft.Update.Installer).IsBusy`
)

func acquireHostPackageLock(ctx context.Context, _ string) (release func(), err error) {
	return waitUntilIdle(ctx, windowsBusyPollInterval, windowsInstallInProgress)
}

func windowsInstallInProgress(ctx context.Context) (string, error) {
	busy, err := windowsInstallerBusy()
	if err != nil {
		return "", fmt.Errorf("check Windows Installer: %w", err)
	}
	if busy {
		return "Windows Installer", nil
	}
	busy, err = windowsUpdateBusy(ctx)
	if err != nil {
		return "", fmt.Errorf("check Windows Update: %w", err)
	}
	if busy {
		return "Windows Update", nil
	}
	return "", nil
}

func windowsInstallerBusy() (bool, error) {
	name, err := windows.UTF16PtrFromString(windowsInstallerMutex)
	if err != nil {
		return false, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mutex, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = windows.CloseHandle(mutex) }()
	event, err := windows.WaitForSingleObject(mutex, 0)
	switch event {
	case windows.WAIT_OBJECT_0, windows.WAIT_ABANDONED:
		return false, windows.ReleaseMutex(mutex)
	case uint32(windows.WAIT_TIMEOUT):
		return true, nil
	}
	return false, err
}

func windowsUpdateBusy(ctx context.Context) (bool, error) {
	checkCtx, cancel := context.WithTimeout(ctx, windowsBusyCheckTimeout)
	defer cancel()
	out, err := exec.CommandContext(checkCtx, winexec.PowerShellPath(), "-NoProfile", "-NonInteractive", "-Command", winexec.Script(windowsUpdateBusyScript)).Output()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, err
	}
	switch answer := strings.TrimSpace(string(winexec.TrimBOM(out))); answer {
	case "True":
		return true, nil
	case "False":
		return false, nil
	default:
		return false, fmt.Errorf("unexpected answer %q", answer)
	}
}

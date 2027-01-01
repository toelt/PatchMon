//go:build windows

package commands

import (
	"context"
	"errors"
)

func acquireHostPackageLock(context.Context, string) (release func(), err error) {
	return nil, errors.New("package manager locks are not available on Windows")
}

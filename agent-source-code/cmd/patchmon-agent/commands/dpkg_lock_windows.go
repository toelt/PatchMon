//go:build windows

package commands

import (
	"context"
	"errors"
)

func acquireDpkgLock(context.Context) (release func(), err error) {
	return nil, errors.New("dpkg is not available on Windows")
}

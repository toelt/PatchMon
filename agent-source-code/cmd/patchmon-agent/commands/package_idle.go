package commands

import (
	"context"
	"fmt"
	"time"
)

type busyCheck func(ctx context.Context) (holder string, err error)

func waitUntilIdle(ctx context.Context, poll time.Duration, check busyCheck) (release func(), err error) {
	for {
		holder, err := check(ctx)
		if err != nil {
			return nil, err
		}
		if holder == "" {
			return func() {}, nil
		}
		if err := waitForNextPoll(ctx, holder, poll); err != nil {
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

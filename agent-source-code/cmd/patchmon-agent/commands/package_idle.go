package commands

import (
	"context"
	"fmt"
	"time"
)

type heldError struct {
	holder string
	cause  error
}

func (e *heldError) Error() string {
	return fmt.Sprintf("%s is held by another process: %v", e.holder, e.cause)
}

func (e *heldError) Unwrap() error { return e.cause }

type busyCheck func(ctx context.Context) (holder string, err error)

func waitUntilIdle(ctx context.Context, poll time.Duration, check busyCheck) (release func(), err error) {
	lastHolder := ""
	for {
		holder, err := check(ctx)
		if err != nil {
			if lastHolder != "" && ctx.Err() != nil {
				return nil, &heldError{lastHolder, ctx.Err()}
			}
			return nil, err
		}
		if holder == "" {
			return func() {}, nil
		}
		lastHolder = holder
		if err := waitForNextPoll(ctx, holder, poll); err != nil {
			return nil, err
		}
	}
}

func waitForNextPoll(ctx context.Context, path string, poll time.Duration) error {
	select {
	case <-ctx.Done():
		return &heldError{path, ctx.Err()}
	case <-time.After(poll):
		return nil
	}
}

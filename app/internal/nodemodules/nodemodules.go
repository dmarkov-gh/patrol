// Package nodemodules writes a page dir's node_modules, one writer at a time across processes.
package nodemodules

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const pollEvery = 100 * time.Millisecond

// Ensure holds ui's lock while seed, when given, places the modules, and runs install if seed did not finish and they
// are still stale.
func Ensure(ctx context.Context, ui string, stale func(ui string) bool,
	seed func(ctx context.Context) (done bool, err error), install func(ctx context.Context, ui string) error,
) error {
	// The lock is on the dir itself: a lock file would dirty the worktree.
	f, err := os.Open(ui)
	if err != nil {
		return fmt.Errorf("lock node modules: %w", err)
	}

	defer func() { _ = f.Close() }()

	if err = lock(ctx, f); err != nil {
		return fmt.Errorf("lock node modules: %w", err)
	}

	if seed != nil {
		if done, serr := seed(ctx); done || serr != nil {
			return serr
		}
	}

	if !stale(ui) {
		return nil
	}

	return install(ctx, ui)
}

// lock polls: a blocking flock would outlast ctx.
func lock(ctx context.Context, f *os.File) error {
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err //nolint:wrapcheck // Ensure wraps it
		}

		select {
		case <-ctx.Done():
			return ctx.Err() //nolint:wrapcheck // Ensure wraps it
		case <-tick.C:
		}
	}
}

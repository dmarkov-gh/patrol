package patrol

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"
)

// awaitOwn holds the runner's own steps until the open ones end; a stop or an ended ctx releases them.
func (p *Patrol) awaitOwn(ctx context.Context) error {
	p.runner.Hold()

	deadline := time.Now().Add(p.runner.OwnTimeout())
	poll := cmp.Or(p.handPoll, time.Second)

	defer p.reloadWaiting("")

	for {
		if p.stopping.Load() {
			p.runner.Release()

			return ErrStopping
		}

		open, err := p.runner.OwnOpen(ctx)
		if err == nil && len(open) == 0 || !time.Now().Before(deadline) {
			return nil
		}

		if err == nil {
			p.reloadWaiting(strings.Join(open, ", "))
		}

		select {
		case <-ctx.Done():
			p.runner.Release()

			return fmt.Errorf("update wait: %w", ctx.Err())
		case <-time.After(min(poll, time.Until(deadline))):
		}
	}
}

// awaitUserCommands waits, unbounded, for the user's commands in flight; a stop or an ended ctx ends the wait.
func (p *Patrol) awaitUserCommands(ctx context.Context) error {
	poll := cmp.Or(p.handPoll, time.Second)

	defer p.reloadWaiting("")

	for {
		if p.stopping.Load() {
			return ErrStopping
		}

		running := p.userRunning()
		if len(running) == 0 {
			return nil
		}

		p.reloadWaiting(strings.Join(running, ", "))

		select {
		case <-ctx.Done():
			return fmt.Errorf("update wait: %w", ctx.Err())
		case <-time.After(poll):
		}
	}
}

// closeUsersIfSettled closes the user gate once no user command and no run passing the hold is going.
func (p *Patrol) closeUsersIfSettled() bool {
	// Commands first: one that ends between the reads cannot add a run unseen.
	if len(p.closeUsersIfIdle()) > 0 {
		return false
	}

	if len(p.sched.Through()) > 0 {
		p.reopenUsers()

		return false
	}

	return true
}

// awaitThrough waits for the runs passing the hold, bounded by their jobs' timeouts; a stop or an ended ctx ends the wait.
func (p *Patrol) awaitThrough(ctx context.Context) error {
	poll := cmp.Or(p.handPoll, time.Second)

	defer p.reloadWaiting("")

	for {
		if p.stopping.Load() {
			return ErrStopping
		}

		running := p.sched.Through()
		if len(running) == 0 {
			return nil
		}

		p.reloadWaiting(strings.Join(running, ", "))

		select {
		case <-ctx.Done():
			return fmt.Errorf("update wait: %w", ctx.Err())
		case <-time.After(poll):
		}
	}
}

// awaitFlights waits for the drained tasks of the tree up to ShutdownWait; past it the log names those the exec cuts.
func (p *Patrol) awaitFlights(ctx context.Context) error {
	deadline := time.Now().Add(p.cfg.ShutdownWait)
	poll := cmp.Or(p.handPoll, time.Second)

	defer p.reloadWaiting("")

	for {
		if p.stopping.Load() {
			return ErrStopping
		}

		names, changed := p.sup.Draining()
		if len(names) == 0 {
			return nil
		}

		if !time.Now().Before(deadline) {
			p.board.Sayf("reload cuts: %s", strings.Join(names, ", "))

			return nil
		}

		p.reloadWaiting(strings.Join(names, ", "))

		select {
		case <-ctx.Done():
			return fmt.Errorf("update wait: %w", ctx.Err())
		case <-changed:
		case <-time.After(min(poll, time.Until(deadline))):
		}
	}
}

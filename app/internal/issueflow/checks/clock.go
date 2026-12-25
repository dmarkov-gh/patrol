package checks

import (
	"context"
	"sync"
	"time"

	"patrol/internal/engine"
	"patrol/internal/tracker"
)

// Timed runs work under timeout and sets the run's minutes; the timeout stands still while a command of the run waits
// for a place and none runs.
func Timed(ctx context.Context, timeout time.Duration, work func(context.Context) tracker.End) tracker.End {
	start := time.Now()

	clock, stop := newRunClock(ctx, timeout)
	defer stop()

	end := work(clock) //nolint:contextcheck // clock is ctx's child
	end.Minutes = engine.Minutes(time.Since(start), 0)

	return end
}

// runClock is a context whose deadline pauses. It has its own done channel, so its children end with its error.
type runClock struct {
	parent context.Context //nolint:containedctx // the clock is a context
	done   chan struct{}

	mu               sync.Mutex
	err              error
	left             time.Duration // of the timeout at since
	since            time.Time
	timer            *time.Timer
	waiting, running int // the run's commands
}

type clockKey struct{}

// newRunClock is a clock under parent; stop ends it.
func newRunClock(parent context.Context, timeout time.Duration) (c *runClock, stop func()) {
	c = &runClock{parent: parent, done: make(chan struct{}), left: timeout, since: time.Now()}

	c.mu.Lock()
	c.timer = time.AfterFunc(timeout, c.fire)

	if timeout <= 0 {
		c.endLocked(context.DeadlineExceeded)
	}
	c.mu.Unlock()

	unfollow := context.AfterFunc(parent, func() { c.end(parent.Err()) })

	return c, func() {
		unfollow()
		c.end(context.Canceled)
	}
}

// clockOf is the clock of the run ctx belongs to, nil for none.
func clockOf(ctx context.Context) *runClock {
	c, _ := ctx.Value(clockKey{}).(*runClock)

	return c
}

func (c *runClock) Done() <-chan struct{} { return c.done }

func (c *runClock) Err() error {
	// The parent's end reaches done only through a goroutine.
	if err := c.parent.Err(); err != nil {
		c.end(err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return c.err
}

func (c *runClock) Value(key any) any {
	if key == (clockKey{}) {
		return c
	}

	return c.parent.Value(key)
}

func (c *runClock) Deadline() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	left := c.left
	if !c.paused() {
		left -= time.Since(c.since)
	}

	at := time.Now().Add(left)
	if p, ok := c.parent.Deadline(); ok && p.Before(at) {
		return p, true
	}

	return at, true
}

// count adds to the run's waiting and running commands; a nil clock counts nothing.
func (c *runClock) count(waiting, running int) {
	if c == nil {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	was := c.paused()
	c.waiting += waiting
	c.running += running

	switch {
	case c.err != nil || was == c.paused():
	case was:
		c.since = time.Now()
		c.timer.Reset(max(c.left, 0))
	default:
		c.timer.Stop()
		c.left -= time.Since(c.since)
	}
}

// paused is under mu.
func (c *runClock) paused() bool { return c.waiting > 0 && c.running == 0 }

func (c *runClock) fire() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.err != nil || c.paused() {
		return
	}

	// A firing that raced a pause comes early.
	if rest := c.left - time.Since(c.since); rest > 0 {
		c.timer.Reset(rest)

		return
	}

	c.endLocked(context.DeadlineExceeded)
}

func (c *runClock) end(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.endLocked(err)
}

func (c *runClock) endLocked(err error) {
	if c.err != nil {
		return
	}

	c.err = err
	c.timer.Stop()
	close(c.done)
}

package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// HeldWaitDelay is how long an interrupted group has to end before it is killed.
const HeldWaitDelay = 3 * time.Second

// ErrStopped is a held command EndHeld ended or refused.
var ErrStopped = errors.New("patrol is stopping its commands")

type heldRun struct {
	cancel context.CancelCauseFunc
	ended  bool // EndHeld cancelled it
}

// heldRegistry is the commands EndHeld ends.
type heldRegistry struct {
	mu      sync.Mutex
	on      bool
	stopped bool
	running map[*heldRun]bool
	wg      *sync.WaitGroup // of the commands since the last resume
}

// HoldGroups has RunHeld take each command out of the caller's group; release turns that off.
func (h *Host) HoldGroups() (release func()) {
	held := &h.held

	held.mu.Lock()
	defer held.mu.Unlock()

	held.on = true

	return func() {
		held.mu.Lock()
		defer held.mu.Unlock()

		held.on, held.stopped, held.wg = false, false, nil
	}
}

// RunGroup runs cmd, made by exec.CommandContext, as OwnSession does: cancel interrupts the group, and whatever of it
// outlives the return or HeldWaitDelay is killed.
func RunGroup(cmd *exec.Cmd) error { return RunGroupStarted(cmd, nil) }

// RunGroupStarted is RunGroup telling started, when not nil, the pid of the running command.
func RunGroupStarted(cmd *exec.Cmd, started func(pid int)) error {
	OwnSession(cmd)

	kill := cmd.Cancel
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}

		return err //nolint:wrapcheck // exec wraps what Cancel returns
	}
	cmd.WaitDelay = HeldWaitDelay

	err := cmd.Start()
	if err == nil {
		if started != nil {
			started(cmd.Process.Pid)
		}

		err = cmd.Wait()
	}

	if cmd.Process != nil {
		_ = kill()
	}

	return err //nolint:wrapcheck // callers name the command
}

// RunHeld runs the command cmd makes. While groups are held it runs through RunGroup and EndHeld ends it, else it stays
// in the caller's group.
func RunHeld(ctx context.Context, cmd func(ctx context.Context) *exec.Cmd) error {
	held := &From(ctx).held

	held.mu.Lock()

	if !held.on {
		held.mu.Unlock()

		return cmd(ctx).Run() //nolint:wrapcheck // callers name the command
	}

	if held.stopped {
		held.mu.Unlock()

		return fmt.Errorf("not run: %w", ErrStopped)
	}

	cctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	if held.running == nil {
		held.running = map[*heldRun]bool{}
	}

	if held.wg == nil {
		held.wg = new(sync.WaitGroup)
	}

	run, wg := &heldRun{cancel: cancel}, held.wg
	held.running[run] = true

	wg.Add(1)
	held.mu.Unlock()

	defer wg.Done()

	err := RunGroup(cmd(cctx))

	held.mu.Lock()
	delete(held.running, run)
	ended := run.ended
	held.mu.Unlock()

	switch {
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		return nil
	case ended:
		return fmt.Errorf("%w: %w", ErrStopped, err)
	}

	return err
}

// EndHeld ends the held commands, waits a bounded time and refuses new ones until resume.
func (h *Host) EndHeld() (resume func()) {
	held := &h.held

	held.mu.Lock()

	if !held.on {
		held.mu.Unlock()

		return func() {}
	}

	held.stopped = true

	for run := range held.running {
		run.ended = true
		run.cancel(ErrStopped)
	}

	wg := held.wg
	held.mu.Unlock()

	if wg != nil {
		done := make(chan struct{})

		go func() {
			wg.Wait()
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(HeldWaitDelay + 2*time.Second):
		}
	}

	return func() {
		held.mu.Lock()
		defer held.mu.Unlock()

		held.stopped, held.wg = false, nil
	}
}

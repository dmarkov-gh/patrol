package checks

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

const (
	// lintEvery is the least time between the starts of two counted full lints.
	lintEvery      = time.Hour
	fullLintTarget = "app-lint-go"
	lintAllVar     = "PATROL_LINT_ALL=1"
)

// fullLint is the state of main's full lint.
type fullLint struct {
	settled, running bool // settled: main's head needs none until the next queued warm run
	cancel           context.CancelFunc
}

// lintNext starts the owed full lint of main while no issue wants the checks, and cuts a running one once one does.
// Under mu.
func (r *Checks) lintNext(ctx context.Context) {
	r.mu.Lock()
	running, idle := r.lint.running, !r.lint.settled && !r.warmDue && !r.warming
	r.mu.Unlock()

	if running {
		if r.host.Wanted(ctx) {
			r.cutLint()
		}

		return
	}

	if !idle || r.e.FlightsHeld() || r.e.Quieted() || r.e.ChecksStopped() || r.host.ReloadPending() ||
		r.places.busy(r.e.Levels().CommandLimit()) ||
		len(flow.MakefileTargets(r.paths.Root, []string{fullLintTarget})) == 0 || r.host.Wanted(ctx) {
		return
	}

	prev, at, err := r.t.WarmLint(ctx)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)

		return
	}

	if time.Since(time.Unix(at, 0)) < lintEvery {
		return
	}

	// Settled before the head is read, so a warm run queued meanwhile is not lost.
	r.setLintSettled(true)

	head, err := r.host.MainHead(ctx)
	if err != nil {
		r.setLintSettled(false)
		r.e.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)

		return
	}

	if head == prev {
		return
	}

	lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))

	r.mu.Lock()
	r.lint = fullLint{running: true, cancel: cancel}
	r.mu.Unlock()

	r.flights.Go("full lint main", supervise.Cut, func() {
		defer r.lintEnd()

		r.lintMain(lctx, head, prev)
	})
}

func (r *Checks) setLintSettled(settled bool) {
	r.mu.Lock()
	r.lint.settled = settled
	r.mu.Unlock()
}

func (r *Checks) cutLint() {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.lint.cancel != nil {
		r.lint.cancel()
	}
}

func (r *Checks) lintEnd() {
	r.cutLint()

	r.mu.Lock()
	r.lint.running, r.lint.cancel = false, nil
	r.mu.Unlock()

	r.e.Wake()
}

// lintMain lints the whole module on head in main's worktree; prev is the head linted before. A cut run records nothing
// and stays owed.
func (r *Checks) lintMain(ctx context.Context, head, prev string) {
	free := context.WithoutCancel(ctx)
	timeout := cmp.Or(r.e.StepTimeout, r.tun.ShipTimeout)
	rctx, cut := engine.WithCut(withWarmRun(ctx))
	start := time.Now()
	ran := false

	end := Timed(rctx, timeout, func(tctx context.Context) tracker.End {
		r.mainMu.Lock()
		defer r.mainMu.Unlock()

		if ctx.Err() != nil {
			return tracker.End{}
		}

		ran = true

		r.setMainSince(time.Now())
		defer r.setMainSince(time.Time{})
		defer r.countRun()()

		var cmds []Cmd

		dir, err := r.mainTree(tctx, head)
		if err != nil {
			err = fmt.Errorf("main worktree: %w", err)
		} else {
			cmds = []Cmd{makeCheck(dir, lintAllVar, fullLintTarget)}
		}

		return r.runOnMain(tctx, head, dir, cmds, err, timeout)
	})

	verdict := end.Result == tracker.ResPassed || end.Output.MainRed != ""
	if !ran || cut.Load() || ctx.Err() != nil && !verdict {
		r.setLintSettled(false)

		return
	}

	linted := head
	if end.Result == tracker.ResBlocked {
		linted = prev
	}

	if err := r.t.SetWarmLint(free, linted, start.Unix()); err != nil {
		r.e.Errorf(free, "runner-main", err, "steward: main checks: %v", err)
	}

	r.recordMain(free, head, &end)
}

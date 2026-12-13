package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// gateReplayOf sets in.GateReplay to the item's stored gate replay when it judged in.Tree.
func gateReplayOf(in *flow.Input) {
	if g := in.Item.Extra.GateReplay; g != nil && in.Tree != "" && g.Tree == in.Tree {
		in.GateReplay = g
	}
}

// startGateReplay runs the issue's gate replay outside the tick, one build across issues, and wakes the tick when it
// ends; an interrupted replay or a failed store runs again after a growing delay.
func (r *Runner) startGateReplay(ctx context.Context, in *flow.Input) {
	id, task, tree, changed := in.Item.ID, in.Item.Task, in.Tree, slices.Clone(in.Changed)

	if r.flightsHeld() {
		return
	}

	r.toldMu.Lock()
	d, delayed := r.replayDelays[id]
	start := len(r.replaying) == 0 && (!delayed || !time.Now().Before(d.At))

	if start {
		r.replaying[id] = true
	}
	r.toldMu.Unlock()

	if !start {
		return
	}

	run := context.WithoutCancel(ctx)

	r.flights.Go(fmt.Sprintf("gate replay #%d", id), supervise.Cut, func() {
		defer func() {
			r.toldMu.Lock()
			delete(r.replaying, id)
			r.toldMu.Unlock()

			r.wake()
		}()

		if err := r.gateReplay(run, id, tree, changed); err != nil {
			r.toldMu.Lock()
			r.replayDelays[id] = r.replayDelays[id].Next(r.tun.LandRetryFirst, r.tun.LandRetryMax)
			r.toldMu.Unlock()

			if !errors.Is(err, proc.ErrStopped) {
				r.errorfFor(run, "gate-replay", id, task, err, "steward: #%d gate replay: %v", id, err)
			}

			return
		}

		r.toldMu.Lock()
		delete(r.replayDelays, id)
		r.toldMu.Unlock()
	})
}

// gateReplay stores the replay of the lane's tree unless its HEAD or tree changed during the build; an error is an
// interrupted replay or a failed read or store, and stores nothing.
func (r *Runner) gateReplay(ctx context.Context, id int64, tree string, changed []string) error {
	wt := r.Worktree(id)

	head, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return err
	}

	res, err := r.lands.GateReplay(ctx, id, wt, changed)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.endRead(id)

	if r.landing[id] || r.moving[id] {
		r.dropLane(id)

		return nil
	}

	now, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return err
	}

	_, nowTree, err := r.state(ctx, id)
	if err != nil {
		return err
	}

	if now != head || nowTree != tree {
		r.dropLane(id)

		return nil
	}

	res.Tree = tree

	return r.t.SetExtra(ctx, id, tracker.RolePatrol, func(x *tracker.Extra) { x.GateReplay = &res })
}

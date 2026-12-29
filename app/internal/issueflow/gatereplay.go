package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// asides are one kind of build that runs outside the tick, one across issues; under toldMu.
type asides struct {
	running map[int64]bool
	delays  map[int64]landDelay // when an issue's interrupted or unstored build may run again
}

func newAsides() asides { return asides{running: map[int64]bool{}, delays: map[int64]landDelay{}} }

// gateReplayOf sets in.GateReplay to the item's stored gate replay when it judged in.Tree.
func gateReplayOf(in *flow.Input) {
	if g := in.Item.Extra.GateReplay; g != nil && in.Tree != "" && g.Tree == in.Tree {
		in.GateReplay = g
	}
}

// startAsides starts the gate replay and the config check the issue waits for, unless its lane is about to move.
func (r *Runner) startAsides(ctx context.Context, in *flow.Input) {
	if in.Behind || r.moving[in.Item.ID] {
		return
	}

	if flow.ReplayPending(in) {
		r.startGateReplay(ctx, in)
	}

	if in.ConfigPending {
		r.startConfigCard(ctx, in)
	}
}

// waitsAside says next waits for a gate replay or a config check, or could start its checks beside one.
func waitsAside(in *flow.Input, next *flow.Decision) bool {
	return (flow.ReplayPending(in) || in.ConfigPending) && (next.Kind == flow.Launch && next.Step == tracker.StepChecks ||
		next.Kind == flow.Hold && (next.Reason == flow.ReasonReplayRuns || next.Reason == flow.ReasonConfigRuns))
}

// startGateReplay runs the issue's gate replay outside the tick, one build across issues, and wakes the tick when it
// ends; an interrupted replay or a failed store runs again after a growing delay.
func (r *Runner) startGateReplay(ctx context.Context, in *flow.Input) {
	id, tree, changed := in.Item.ID, in.Tree, slices.Clone(in.Changed)

	r.startAside(ctx, &r.replays, "gate replay", in, func(ctx context.Context) error { return r.gateReplay(ctx, id, tree, changed) })
}

// startAside runs a build of the issue in a, unless another issue's runs or the issue's delay has not passed.
func (r *Runner) startAside(ctx context.Context, a *asides, name string, in *flow.Input, build func(context.Context) error) {
	id, task := in.Item.ID, in.Item.Task

	if r.flightsHeld() {
		return
	}

	r.toldMu.Lock()
	d, delayed := a.delays[id]
	start := len(a.running) == 0 && (!delayed || !time.Now().Before(d.At))

	if start {
		a.running[id] = true
	}
	r.toldMu.Unlock()

	if !start {
		return
	}

	run := context.WithoutCancel(ctx)

	r.flights.Go(fmt.Sprintf("%s #%d", name, id), supervise.Cut, func() {
		defer func() {
			r.toldMu.Lock()
			delete(a.running, id)
			r.toldMu.Unlock()

			r.wake()
		}()

		if err := build(run); err != nil {
			r.toldMu.Lock()
			a.delays[id] = a.delays[id].Next(r.tun.LandRetryFirst, r.tun.LandRetryMax)
			r.toldMu.Unlock()

			if !errors.Is(err, proc.ErrStopped) {
				r.errorfFor(run, strings.ReplaceAll(name, " ", "-"), id, task, err, "steward: #%d %s: %v", id, name, err)
			}

			return
		}

		r.toldMu.Lock()
		delete(a.delays, id)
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

	if same, serr := r.laneAsBuilt(ctx, id, head, tree); !same || serr != nil {
		return serr
	}

	res.Tree = tree

	return r.t.SetExtra(ctx, id, tracker.RolePatrol, func(x *tracker.Extra) { x.GateReplay = &res })
}

// laneAsBuilt says the lane still has the HEAD and tree a build outside the tick read, else drops its kept read; the
// caller holds mu.
func (r *Runner) laneAsBuilt(ctx context.Context, id int64, head, tree string) (bool, error) {
	r.endRead(id)

	if r.landing[id] || r.moving[id] {
		r.dropLane(id)

		return false, nil
	}

	now, err := proc.Git(ctx, r.Worktree(id), "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}

	_, nowTree, err := r.state(ctx, id)
	if err != nil {
		return false, err
	}

	if now != head || nowTree != tree {
		r.dropLane(id)

		return false, nil
	}

	return true, nil
}

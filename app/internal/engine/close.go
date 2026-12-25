package engine

import (
	"context"
	"fmt"
	"time"

	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// CloseItem settles an item and removes its checkout.
func (r *Engine) CloseItem(ctx context.Context, i *tracker.Item, state tracker.State, reason string) error {
	id := i.ID

	if reason != "" {
		if _, err := r.t.AddComment(ctx, id, tracker.LeaderOf(i.Kind), reason, 0); err != nil {
			return err
		}
	}

	if err := r.t.SetState(ctx, id, tracker.RolePatrol, state, tracker.Waiting{}); err != nil {
		return err
	}

	r.Forget(ctx, id)

	if err := r.t.DropEarly(ctx, id); err != nil {
		return err
	}

	r.Wake()

	if i.Kind == tracker.KindIssue && r.issues != nil {
		if err := r.issues.Close(ctx, i, state); err != nil {
			return err
		}
	}

	from := time.Now()

	defer r.TickStage("close remove", from)

	if r.Ticking() && !r.FlightsHeld() {
		r.removeAway(ctx, i)

		return nil
	}

	return r.Checkout(i.Kind).Remove(ctx, i)
}

// removeAway removes the item's checkout in a flight outside the lock; a failure is the item's problem.
func (r *Engine) removeAway(ctx context.Context, i *tracker.Item) {
	item := *i
	free := context.WithoutCancel(ctx)

	r.flights.Go(fmt.Sprintf("close #%d", item.ID), supervise.Drain, func() {
		rctx, cancel := r.Bounded(free)
		defer cancel()

		if err := r.Checkout(item.Kind).Remove(rctx, &item); err != nil {
			r.Problem(free, item.ID, "remove checkout: "+err.Error())
			r.WarnfFor("runner-close-remove", item.ID, item.Task, "%s #%d: remove checkout: %v", tracker.LeaderOf(item.Kind), item.ID, err)
		}
	})
}

// StopStep stops the session of an open step, or the commands of patrol's own checks step, and ends the step as end
// says; one whose session would not stop stays open and stopped is false.
func (r *Engine) StopStep(ctx context.Context, st *tracker.Step, end *tracker.End) (stopped bool, err error) {
	name := SessionName(st)

	if serr := r.sessions.Stop(ctx, name); serr != nil {
		return false, fmt.Errorf("stop %s: %w", name, serr)
	}

	if v, ok := r.checkCancels.LoadAndDelete(st.ID); ok {
		if cancel, ok := v.(context.CancelFunc); ok {
			cancel()
		}
	}

	_, err = r.t.EndStep(ctx, st.ID, end)

	return true, err
}

// CheckoutState is the item's checkout tree and its changed files; one that cannot be read is empty.
func (r *Engine) CheckoutState(ctx context.Context, i *tracker.Item) (tree string, changed []string) {
	if c, t, err := r.Checkout(i.Kind).State(ctx, i); err == nil {
		tree, changed = t, c
	}

	return tree, changed
}

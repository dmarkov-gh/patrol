package issueflow

import (
	"context"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// advanceOnce is advance without the hold; again is false for the move that follows an accept.
func (r *Runner) advanceOnce(ctx context.Context, i *tracker.Item, free, again bool) (string, error) {
	if parked, perr := r.stillParked(ctx, i); parked || perr != nil {
		return flow.Hold, perr
	}

	in, f, err := r.decide(ctx, i, free)
	if err != nil || f.Move.Kind == waitRead {
		return f.Move.Kind, err
	}

	delete(r.leadWaits, i.ID)
	delete(r.checksPrep, i.ID)

	err = r.applyDecision(ctx, in, &f)
	if err != nil {
		return "", err
	}

	kind, err := r.move(ctx, in, &f, free, again)
	if err == nil && f.Move.Kind != flow.Accept {
		r.storeDecision(ctx, i, &f)
		r.park(i, &f.Move, f.Reason)
	}

	return kind, err
}

// park remembers a landed issue's Hold unless a problem is flagged on it.
func (r *Runner) park(i *tracker.Item, d *flow.Decision, reason string) {
	if i.State == tracker.StateLanded && d.Kind == flow.Hold && r.flaggedProblem(i.ID) == "" {
		r.parked[i.ID] = reason
	}
}

// stillParked says a parked issue with no flagged problem still holds by its step asks and build state, else it drops
// the entry.
func (r *Runner) stillParked(ctx context.Context, i *tracker.Item) (bool, error) {
	reason, ok := r.parked[i.ID]
	if !ok {
		return false, nil
	}

	if i.State == tracker.StateLanded && r.flaggedProblem(i.ID) == "" {
		in := &flow.Input{Item: *i}

		var err error
		if in.StepAsks, err = r.openStepAsks(ctx, i); err != nil {
			return false, err
		}

		if err := r.buildState(ctx, in); err != nil {
			return false, err
		}

		if d := flow.Next(in); d.Kind == flow.Hold && d.Reason == reason {
			return true, nil
		}
	}

	delete(r.parked, i.ID)

	return false, nil
}

package engine

import (
	"context"
	"errors"
	"os"
	"slices"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// FlowLimits are the flow limits of an item of the kind: a part's own, an issue's for any other.
func (r *Engine) FlowLimits(kind tracker.Kind) flow.Limits {
	if kind == tracker.KindPart {
		return r.partLimits
	}

	return r.flowLimits
}

// ItemInput is a part's or review's flow input; an issue's lane facts come from the issue flow's Input.
func (r *Engine) ItemInput(ctx context.Context, i *tracker.Item) (*flow.Input, error) {
	return r.InputWith(ctx, i, nil, nil)
}

// InputWith reads the item, its checkout once no step is open; extra adds an issue's facts before the open step
// check, tree reads an issue's lane in place of the checkout.
func (r *Engine) InputWith(ctx context.Context, i *tracker.Item,
	extra func(ctx context.Context, in *flow.Input, all []tracker.Step) error, tree func(context.Context, *flow.Input) error,
) (*flow.Input, error) {
	in, all, err := r.stepsInput(ctx, i)
	if err != nil {
		return nil, err
	}

	if rerr := r.restInput(ctx, in, all, extra, tree); rerr != nil {
		return nil, rerr
	}

	return in, nil
}

// stepsInput is the input with the current attempt's steps alone, and the steps of all attempts.
func (r *Engine) stepsInput(ctx context.Context, i *tracker.Item) (*flow.Input, []tracker.Step, error) {
	in := &flow.Input{Item: *i, Limits: r.FlowLimits(i.Kind)}

	all, attempt, err := r.t.ItemSteps(ctx, i.ID)
	if err != nil {
		return nil, nil, err
	}

	in.Steps = slices.DeleteFunc(slices.Clone(all), func(s tracker.Step) bool { return s.Attempt != attempt })

	return in, all, nil
}

// restInput adds to stepsInput what InputWith reads beyond the steps.
func (r *Engine) restInput(ctx context.Context, in *flow.Input, all []tracker.Step,
	extra func(ctx context.Context, in *flow.Input, all []tracker.Step) error, tree func(context.Context, *flow.Input) error,
) (err error) {
	i := &in.Item

	if in.Asks, err = r.t.Asks(ctx, i.ID); err != nil {
		return err
	}

	if rerr := Retries(ctx, r.t, in); rerr != nil {
		return rerr
	}

	if in.AcceptedNotes, err = r.t.AcceptedFindings(ctx, i.ID); err != nil {
		return err
	}

	if i.Kind != tracker.KindPart {
		in.Past = pastChecks(all, i.Attempt)
	}

	in.Groom = GroomOf(all)

	if cerr := r.cardOf(ctx, in); cerr != nil {
		return cerr
	}

	if extra != nil {
		if xerr := extra(ctx, in, all); xerr != nil {
			return xerr
		}
	}

	if slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.Ended == 0 }) {
		return nil
	}

	if _, serr := os.Stat(r.Checkout(i.Kind).Dir(i)); errors.Is(serr, os.ErrNotExist) && mayLackCheckout(in) {
		return nil
	}

	if tree != nil {
		return tree(ctx, in)
	}

	return r.treeOf(ctx, in)
}

// cardOf reads the conversation, a part's own facts, when the newest groom and plan were stored (0 for none) and an
// issue's WorkAt.
func (r *Engine) cardOf(ctx context.Context, in *flow.Input) error {
	var err error

	if in.Comments, err = r.t.Comments(ctx, in.Item.ID); err != nil {
		return err
	}

	in.Unanswered = tracker.Unanswered(in.Comments)

	if in.Item.Kind == tracker.KindPart {
		if perr := r.parts.ReadInput(ctx, in); perr != nil {
			return perr
		}
	}

	for kind, at := range map[string]*int64{tracker.DocGroom: &in.CardAt, tracker.DocPlan: &in.PlanAt} {
		d, derr := r.t.LatestDoc(ctx, in.Item.ID, kind)
		if derr != nil && !errors.Is(derr, tracker.ErrNoDoc) {
			return derr
		}

		*at = d.At
	}

	if in.Item.Kind == tracker.KindIssue {
		in.WorkAt, err = r.t.WorkAt(ctx, in.Item.ID)
	}

	return err
}

// treeOf reads a part's or review's checkout as it stands; a part's read is kept.
func (r *Engine) treeOf(ctx context.Context, in *flow.Input) error {
	if in.Item.State == tracker.StateLanded {
		return nil
	}

	if in.Item.Kind != tracker.KindPart {
		return r.readTree(ctx, in)
	}

	r.awaitTree(in.Item.ID)

	err := r.readTree(ctx, in)
	r.keepTree(in, err)

	return err
}

// readTree sets the checkout's conflict, else its change.
func (r *Engine) readTree(ctx context.Context, in *flow.Input) error {
	i := &in.Item
	in.Conflict, in.Changed, in.Tree = nil, nil, ""

	co := r.Checkout(i.Kind)
	if in.Conflict = r.Unmerged(ctx, co.Dir(i)); len(in.Conflict) > 0 {
		return nil
	}

	var err error

	in.Changed, in.Tree, err = co.State(ctx, i)

	return err
}

// Retries reads who retried the item's steps and since when.
func Retries(ctx context.Context, t *tracker.Store, in *flow.Input) (err error) {
	if in.AcceptRetrySeq, err = t.RetriedByOthers(ctx, in.Item.ID); err != nil {
		return err
	}

	if in.OthersRetriedAfter, err = t.RetriedByOthersAfter(ctx, in.Item.ID); err != nil {
		return err
	}

	if in.UserRetriedAfter, err = t.RetriedByUserAfter(ctx, in.Item.ID); err != nil {
		return err
	}

	in.RetryStep, in.RetriedAfter, in.RetrySeq, err = t.Retried(ctx, in.Item.ID)

	return err
}

// GroomOf is the newest groom of all, the item's steps, that groomed it; nil for none.
func GroomOf(all []tracker.Step) *tracker.Step {
	var g *tracker.Step

	for k := range all {
		if all[k].Step == tracker.StepGroom && all[k].Result == tracker.ResGroomed {
			g = &all[k]
		}
	}

	return g
}

// pastChecks are the ended review and design steps of all below attempt, oldest first.
func pastChecks(all []tracker.Step, attempt int) []tracker.Step {
	var out []tracker.Step

	for k := range all {
		s := &all[k]
		if s.Attempt < attempt && s.Ended != 0 && (s.Step == tracker.StepReview || s.Step == tracker.StepDesign) {
			out = append(out, *s)
		}
	}

	return out
}

// mayLackCheckout is whether the item's checkout may be gone: an issue's, a new or waiting item's, or a merged part's.
func mayLackCheckout(in *flow.Input) bool {
	if in.Item.State == tracker.StateNew || in.Item.State == tracker.StateWaiting {
		return true
	}

	switch in.Item.Kind {
	case tracker.KindIssue:
		return true
	case tracker.KindPart:
		m := flow.LastEnded(in.Steps, tracker.StepMerged)

		return m != nil && m.Result == tracker.ResMerged
	case tracker.KindReview:
		return false
	}

	return false
}

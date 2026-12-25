package issueflow

import (
	"context"
	"fmt"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// PhoneLand is what a phone shows of an issue's open land ask before its Land. Refused is why the phone may not land it.
type PhoneLand struct {
	Refused              error
	Tree                 string
	Files                []string
	Behind               bool          // main moved on: checks run on the new base before the land
	Code, Checks, Review *tracker.Step // Checks: nil while the full checks have not passed
}

// PhoneLand reads the land ask for a phone from the issue's kept lane.
func (r *Runner) PhoneLand(ctx context.Context, ask int64) (PhoneLand, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	in, a, err := r.askInput(ctx, ask, func(int64) error { return nil })
	if err != nil {
		return PhoneLand{}, err
	}

	return PhoneLand{Refused: flow.PhoneLand(in, a), Tree: in.Tree, Files: in.Changed, Behind: in.Behind,
		Code: flow.LastCode(in.Steps), Checks: flow.PassedChecks(in), Review: flow.LastEnded(in.Steps, tracker.StepReview)}, nil
}

// AnswerPhoneLand stores a phone's Land on the ask when tree, the change hash the phone showed, is both the ask's and
// the worktree's own now, else a tracker.PhoneError, and nothing is stored.
func (r *Runner) AnswerPhoneLand(ctx context.Context, ask int64, key, tree string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	in, a, err := r.askInput(ctx, ask, func(id int64) error {
		ferr := r.laneFlight(ctx, id)
		r.dropLane(id)

		return ferr
	})
	if err != nil {
		return err
	}

	if merr := tracker.PhoneMay(in.Item.Kind, "", a.Options, key); merr != nil {
		return merr
	}

	if tree != in.Tree {
		return tracker.ErrPhoneMoved
	}

	if lerr := flow.PhoneLand(in, a); lerr != nil {
		return lerr
	}

	if _, err = r.t.AnswerTree(ctx, ask, key, tree); err != nil {
		return err
	}

	r.wake()

	return nil
}

// askInput is the input of the asking issue the open ask is on and the ask itself, read after ready. Under r.mu.
func (r *Runner) askInput(ctx context.Context, ask int64, ready func(id int64) error) (*flow.Input, *tracker.Ask, error) {
	a, err := r.t.AskByID(ctx, ask)
	if err != nil {
		return nil, nil, err
	}

	i, err := r.issueOf(ctx, a.Item)
	if err != nil {
		return nil, nil, err
	}

	if i.State != tracker.StateAsking || a.Answered != 0 {
		return nil, nil, fmt.Errorf("%w: #%d is %s and ask %d is no open question of it", tracker.ErrState, i.ID, i.State, ask)
	}

	if rerr := ready(i.ID); rerr != nil {
		return nil, nil, rerr
	}

	in, err := r.Input(ctx, &i)

	return in, &a, err
}

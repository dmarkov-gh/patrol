package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

var errNoQuestion = errors.New("no step question waits")

// AskQuestion puts the leader's question on the issue's last step to the user with the leader's picks and Drop; a
// reply reruns that step with the answer in its brief. A text with a command outside a block is refused unless asIs.
func (r *Runner) AskQuestion(ctx context.Context, id int64, text string, options []tracker.Option, asIs bool) error {
	if !asIs {
		if err := contract.CheckQuestion(text); err != nil {
			return err
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	return r.askIssue(ctx, id, text, flow.QuestionOptions(options), false)
}

// AskStuck asks the user on a working issue whose `needs you` the leader left without an action.
func (r *Runner) AskStuck(ctx context.Context, id int64, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.State != tracker.StateWorking {
		return fmt.Errorf("%w: #%d is %s", tracker.ErrState, id, i.State)
	}

	return r.askIssue(ctx, id, text, flow.StuckOptions(), true)
}

// NeedsYouStale is true when a later step of the issue superseded a `needs you` message sent at at.
func (r *Runner) NeedsYouStale(ctx context.Context, id, at int64) (bool, error) {
	return r.t.NeedsYouStale(ctx, id, at)
}

// askIssue asks on the issue's newest ended step; anyResult accepts a step of any result.
func (r *Runner) askIssue(ctx context.Context, id int64, text string, options []tracker.Option, anyResult bool) error {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != tracker.KindIssue {
		return fmt.Errorf("%w: #%d is a %s", tracker.ErrState, id, i.Kind)
	}

	step, err := r.questionStep(ctx, id, anyResult)
	if err != nil {
		return err
	}

	if _, err = r.t.AskUser(ctx, &tracker.Ask{Item: id, Step: step, Question: text, Options: options}); err != nil {
		return err
	}

	r.forget(ctx, id)
	r.wake()

	return nil
}

// questionStep is the issue's newest ended step, a question unless anyResult, that no ask holds yet.
func (r *Runner) questionStep(ctx context.Context, id int64, anyResult bool) (int64, error) {
	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return 0, err
	}

	last, err := newestEnded(id, steps)
	if err != nil {
		return 0, err
	}

	if last == nil || !anyResult && last.Result != tracker.ResQuestion && last.Result != tracker.ResOpen {
		return 0, fmt.Errorf("%w on #%d", errNoQuestion, id)
	}

	asks, err := r.t.Asks(ctx, id)
	if err != nil {
		return 0, err
	}

	if slices.ContainsFunc(asks, func(a tracker.Ask) bool { return a.Step == last.ID }) {
		return 0, fmt.Errorf("%w on #%d: its question is asked", errNoQuestion, id)
	}

	return last.ID, nil
}

// newestEnded is the newest of the steps, refused while one runs.
func newestEnded(id int64, steps []tracker.Step) (*tracker.Step, error) {
	var last *tracker.Step

	for k := range steps {
		switch s := &steps[k]; {
		case s.Ended == 0:
			return nil, fmt.Errorf("%w: #%d runs %s", errStepRunning, id, s.Step)
		case last == nil || s.ID > last.ID:
			last = s
		}
	}

	return last, nil
}

func (r *Runner) ask(ctx context.Context, in *flow.Input, d *flow.Decision) error {
	if d.Ask.Kind == flow.AskPull || d.Ask.Kind == flow.AskPullStuck {
		text, err := r.pullQuestion(ctx, in, d)
		if err != nil {
			return err
		}

		_, err = r.t.AskUser(ctx, &tracker.Ask{Item: in.Item.ID, Step: d.Ask.Step, Question: text, Options: d.Ask.Options})

		return err
	}

	return r.Ask(ctx, in, d, func() string { return r.previews.LivePage(Lane(in.Item.ID)) })
}

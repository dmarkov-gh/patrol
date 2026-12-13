package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

var errNoCodeRound = errors.New("the attempt has no finished code round")

// titleMax caps the one-line title of the child an accept files.
const titleMax = 100

// Accept takes an issue as it stands for actor: its steps stop, the user's comments from before `before` (0: all) are
// answered and the standing findings go to a child issue. Checks still pass on the final tree before the Land question.
func (r *Runner) Accept(ctx context.Context, id int64, actor, text string, before int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.accept(ctx, id, actor, text, before)
}

// accept is Accept under r.mu, which advance already holds. It takes no slot.
func (r *Runner) accept(ctx context.Context, id int64, actor, text string, before int64) error {
	i, err := r.acceptable(ctx, id, actor)
	if err != nil {
		return err
	}

	if serr := r.stopSteps(ctx, id); serr != nil {
		return serr
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return err
	}

	a := tracker.Acceptance{Actor: actor, Text: text, Before: before, Child: acceptChild(&i, flow.StandingChecks(steps))}

	child, err := r.t.Accept(ctx, id, &a)
	if err != nil {
		return err
	}

	r.unstick(ctx, id)
	r.sayf("%s: #%d accepted as it stands%s", tracker.LeaderOf(i.Kind), id, childNote(child))
	r.wake()

	return nil
}

// acceptable is the issue when it holds a finished code round and, for the steward, no running coder.
func (r *Runner) acceptable(ctx context.Context, id int64, actor string) (tracker.Item, error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return i, err
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return i, err
	}

	finished := slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.Result == tracker.ResDone })
	running := slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.Ended == 0 })

	switch {
	case i.Kind != tracker.KindIssue:
		return i, fmt.Errorf("%w: #%d is a %s", tracker.ErrState, id, i.Kind)
	case i.Shape.Pull:
		return i, fmt.Errorf("%w: #%d lands a pull request, which only its own question accepts", tracker.ErrState, id)
	case !finished:
		return i, fmt.Errorf("%w: #%d", errNoCodeRound, id)
	case running && actor != tracker.AuthorUser:
		return i, fmt.Errorf("%w: #%d runs code", errStepRunning, id)
	}

	return i, nil
}

func childNote(child int64) string {
	if child == 0 {
		return ""
	}

	return fmt.Sprintf(", findings in #%d", child)
}

// acceptChild is the issue that holds the accepted findings, nil with none.
func acceptChild(i *tracker.Item, findings []contract.Finding) *tracker.NewItem {
	if len(findings) == 0 {
		return nil
	}

	var b strings.Builder

	fmt.Fprintf(&b, "Findings of #%d left as they stand when it was accepted:\n", i.ID)

	for k := range findings {
		fmt.Fprintf(&b, "\n- %s: %s", findings[k].Severity, contract.Lines(findings[k : k+1])[0])
	}

	title := fmt.Sprintf("Findings left as they stand on #%d: %s", i.ID, strings.Join(strings.Fields(i.Title), " "))
	if r := []rune(title); len(r) > titleMax {
		title = string(r[:titleMax-1]) + "…"
	}

	return &tracker.NewItem{Kind: tracker.KindIssue, Category: i.Category, Origin: tracker.OriginSteward, Parent: i.ID, Title: title,
		Body: b.String()}
}

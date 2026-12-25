package issueflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/tracker"
)

var ErrNoStepRunning = errors.New("no agent step of the item runs")

// ErrNotWaiting refuses a Resume of an item that is not waiting for the user.
var ErrNotWaiting = errors.New("not waiting for the user")

// StopItem stops the item's agent steps and sets its run, a part's task's, to stop; a note goes to its conversation.
// A step patrol runs itself has no session to stop; a stopped answer leaves the review as it stands.
func (r *Runner) StopItem(ctx context.Context, id int64, note string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	running, err := r.agentStep(ctx, id)
	if err != nil {
		return err
	}

	if i.State == tracker.StateLanded || i.State == tracker.StateAsking && i.Kind != tracker.KindReview {
		return fmt.Errorf("%w: #%d is %s", tracker.ErrState, id, i.State)
	}

	if serr := r.stopSteps(ctx, id); serr != nil {
		return serr
	}

	r.noteStop(ctx, id, running, note)

	if tracker.Answering(running) {
		return nil
	}

	r.forget(ctx, id)

	return r.setStop(ctx, &i)
}

// setStop sets the run that governs the item, its task's for a part, to stop.
func (r *Runner) setStop(ctx context.Context, i *tracker.Item) error {
	if i.Kind != tracker.KindPart {
		return r.t.SetRun(ctx, i.ID, tracker.AuthorUser, tracker.RunStop)
	}

	return r.gate.SetTaskRun(ctx, i.Task, tracker.RunStop)
}

// agentStep is the item's open agent step; a step patrol runs itself refuses, no open one is ErrNoStepRunning.
func (r *Runner) agentStep(ctx context.Context, id int64) (string, error) {
	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return "", fmt.Errorf("open steps: %w", err)
	}

	running := ""

	for k := range open {
		switch {
		case open[k].Item != id:
		case open[k].Role == tracker.RolePatrol:
			return "", fmt.Errorf("%w: #%d runs %s", ErrFlight, id, open[k].Step)
		default:
			running = open[k].Step
		}
	}

	if running == "" {
		return "", fmt.Errorf("%w: #%d", ErrNoStepRunning, id)
	}

	return running, nil
}

// Resume is the user's tap on an item waiting for them: an issue goes back to work when a slot is free, else to groomed
// for the intake, a part or review back to work in its checkout, where the flow goes on from its steps; a step the user
// stopped runs again. An issue's wait on a dependency, an overlap or a reload is the user's to lift too.
func (r *Runner) Resume(ctx context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.State != tracker.StateWaiting || !resumable(&i) {
		return fmt.Errorf("%w: #%d is %s, %w", tracker.ErrState, id, i.State, ErrNotWaiting)
	}

	r.note(ctx, id, "The user resumed it from: "+cmp.Or(i.Waiting.Ref, i.Waiting.Reason))

	stopped, err := r.StoppedStep(ctx, id)
	if err != nil {
		return err
	}

	switch {
	case i.Kind == tracker.KindIssue:
		return r.resumeIssue(ctx, id, stopped)
	case i.Kind == tracker.KindPart && stopped != "":
		if serr := r.t.Retry(ctx, id, tracker.AuthorUser, stopped, "", 0); serr != nil {
			return serr
		}
	}

	return r.TakeUser(ctx, &i)
}

// resumable says the user's Resume lifts the item's wait.
func resumable(i *tracker.Item) bool {
	if i.Kind != tracker.KindIssue {
		return i.Waiting.Reason == tracker.WaitUserAction ||
			i.Kind == tracker.KindPart && i.Waiting.Reason == tracker.WaitDeferred
	}

	return slices.Contains([]string{tracker.WaitUserAction, tracker.WaitDep, tracker.WaitOverlap, tracker.WaitReload},
		i.Waiting.Reason)
}

// resumeIssue: an issue with no card returns to new, a stopped triage or groom rerun; a stopped regroom goes to
// groomed with a regroom asked; a groomed one not on hold is taken at once while a slot is free and main is not red.
func (r *Runner) resumeIssue(ctx context.Context, id int64, stopped string) error {
	if perr := r.t.PassWaited(ctx, id); perr != nil {
		return perr
	}

	to, err := r.resumeTo(ctx, id, stopped)
	if err != nil {
		return err
	}

	if stopped == tracker.StepTriage || stopped == tracker.StepGroom {
		if serr := r.t.Retry(ctx, id, tracker.AuthorUser, stopped, "", 0); serr != nil {
			return serr
		}
	}

	if serr := r.t.SetState(ctx, id, tracker.AuthorUser, to, tracker.Waiting{}); serr != nil {
		return serr
	}

	r.wake()

	i, err := r.t.Get(ctx, id)
	if err != nil || !r.intakeMay(&i) || r.freeSlot(ctx) != nil {
		return err
	}

	r.takeOrAway(ctx, &i, r.takeFail(&i))

	return nil
}

// resumeTo is new for an issue with no card or whose stopped triage or groom groomed nothing, else groomed, as for a
// pull request, which has no card.
func (r *Runner) resumeTo(ctx context.Context, id int64, stopped string) (tracker.State, error) {
	if i, err := r.t.Get(ctx, id); err != nil {
		return "", err
	} else if i.Shape.Pull {
		return tracker.StateGroomed, nil
	}

	if _, err := r.t.LatestDoc(ctx, id, tracker.DocGroom); errors.Is(err, tracker.ErrNoDoc) {
		return tracker.StateNew, nil
	} else if err != nil {
		return "", err
	}

	if stopped != tracker.StepTriage && stopped != tracker.StepGroom {
		return tracker.StateGroomed, nil
	}

	card, err := r.groomStep(ctx, id)
	if err != nil || card != nil {
		return tracker.StateGroomed, err
	}

	return tracker.StateNew, nil
}

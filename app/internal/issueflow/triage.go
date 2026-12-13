package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/bus"
	"patrol/internal/engine"
	"patrol/internal/tracker"
)

// queueTriage hands the new issue to its steward as a triage message, ahead of its other messages, unless one waits or
// a run holds it. The intake switch does not hold it; the user's Stop does.
func (r *Runner) queueTriage(ctx context.Context, i *tracker.Item) {
	if r.RunOf(ctx, i) == tracker.RunStop {
		r.freeze(i.ID, tracker.StepTriage)

		return
	}

	pending, err := r.t.TriagePending(ctx, tracker.LeaderOf(i.Kind), i.ID)
	if err != nil {
		r.errorf(ctx, "runner-intake", err, "steward #%d triage: %v", i.ID, err)

		return
	}

	if pending {
		return
	}

	r.unstick(ctx, i.ID)
	r.Tell(ctx, i, bus.TriageBody(i.ID, i.Title))
}

// TriageAnswer is a steward run's answer on the issues handed to it: Decisions on the new ones among Delivered and
// Levels for groomed ones.
type TriageAnswer struct {
	Decisions []tracker.Triaged
	Levels    []tracker.Leveled
	Delivered []int64
}

// ApplyTriage records each decision as its issue's ended triage step and applies it; a delivered issue the answer
// leaves out gets a lost triage, so a second one hands it to the steward. It returns what it did, one line per issue.
func (r *Runner) ApplyTriage(ctx context.Context, a *TriageAnswer) (done []string, err error) {
	var errs []error

	decided := map[int64]bool{}

	for k := range a.Decisions {
		t := &a.Decisions[k]
		if !r.stillNew(ctx, t.Issue) {
			continue
		}

		if !slices.Contains(a.Delivered, t.Issue) || !slices.Contains(engine.Results(tracker.StepTriage), t.Result) {
			r.note(ctx, t.Issue, fmt.Sprintf("Triage of #%d skipped: not an issue handed over, or result %q", t.Issue, t.Result))

			continue
		}

		decided[t.Issue] = true

		errs = append(errs, r.triageOther(ctx, t))
		done = append(done, fmt.Sprintf("#%d triaged %s", t.Issue, t.Result))
	}

	for _, id := range a.Delivered {
		if !decided[id] && r.stillNew(ctx, id) {
			errs = append(errs, r.triageLost(ctx, id))
			done = append(done, fmt.Sprintf("#%d left out of the answer", id))
		}
	}

	for _, l := range a.Levels {
		if !r.lvl().Known(l.Level) {
			continue
		}

		if lerr := r.t.SetLevel(ctx, l.Issue, tracker.RoleSteward, l.Level, l.Why); lerr != nil && !errors.Is(lerr, tracker.ErrUserLevel) {
			errs = append(errs, lerr)
		}
	}

	return done, errors.Join(errs...)
}

// stillNew says the issue is new, so a triage may start: one closed or moved on since its message was sent needs none.
func (r *Runner) stillNew(ctx context.Context, id int64) bool {
	i, err := r.t.Get(ctx, id)

	return err == nil && i.State == tracker.StateNew
}

// triageOther records the decision t as its issue's own ended triage step and applies it.
func (r *Runner) triageOther(ctx context.Context, t *tracker.Triaged) error {
	other, err := r.t.StartStep(ctx, t.Issue, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	if err != nil {
		return fmt.Errorf("triage #%d: %w", t.Issue, err)
	}

	end := tracker.End{Result: t.Result, Output: t.Output()}

	if err = r.applyTriage(ctx, &other, &end); err != nil {
		end.Result, end.Output = tracker.ResLost, tracker.Output{Report: err.Error()}
	}

	if _, err = r.t.EndStep(ctx, other.ID, &end); err != nil {
		return fmt.Errorf("triage #%d: %w", t.Issue, err)
	}

	return nil
}

// triageLost records a triage of the issue that gave no result.
func (r *Runner) triageLost(ctx context.Context, id int64) error {
	st, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	if err != nil {
		return fmt.Errorf("triage #%d: %w", id, err)
	}

	end := tracker.End{Result: tracker.ResLost, Output: tracker.Output{Report: "the run's answer left it out"}}
	if _, err = r.t.EndStep(ctx, st.ID, &end); err != nil {
		return fmt.Errorf("triage #%d: %w", id, err)
	}

	return nil
}

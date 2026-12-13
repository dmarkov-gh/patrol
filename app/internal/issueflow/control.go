package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/queue"
	"patrol/internal/tracker"
)

// ErrSlotsFull says every slot of the kind runs a step.
var ErrSlotsFull = errors.New("no free slot")

// issueOf reads an issue, refusing another kind.
func (r *Runner) issueOf(ctx context.Context, id int64) (tracker.Item, error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return i, err
	}

	if i.Kind != tracker.KindIssue {
		return i, fmt.Errorf("%w: #%d is a %s, not an issue", tracker.ErrState, id, i.Kind)
	}

	return i, nil
}

// freeSlot refuses with the count when every slot of the issue pool is busy.
func (r *Runner) freeSlot(ctx context.Context) error {
	list, err := r.t.List(ctx, openItems())
	if err != nil {
		return err
	}

	if busy, limit := r.issuesInWork(ctx, list), r.limit(tracker.KindIssue); busy >= limit {
		return fmt.Errorf("%w: %d of %d issue slots are busy", ErrSlotsFull, busy, limit)
	}

	return nil
}

// StopIssue is the user's stop of an open issue in any state: its running step stops, its open asks close and its run
// is stop, so no new step starts. A step patrol runs itself, such as a land, is refused. A note goes to its conversation.
func (r *Runner) StopIssue(ctx context.Context, id int64, note string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.issueOf(ctx, id)
	if err != nil {
		return err
	}

	if serr := stoppable(&i); serr != nil {
		return serr
	}

	running, err := r.agentStep(ctx, id)
	if err != nil && !errors.Is(err, ErrNoStepRunning) {
		return err
	}

	if serr := r.stopSteps(ctx, id); serr != nil {
		return serr
	}

	r.noteStop(ctx, id, running, note)

	if i.State == tracker.StateAsking {
		if cerr := r.backToWork(ctx, &i); cerr != nil {
			return cerr
		}
	}

	r.forget(ctx, id)

	return r.setStop(ctx, &i)
}

// stoppable refuses a settled or landed issue and one that already waits for the user.
func stoppable(i *tracker.Item) error {
	switch {
	case !i.Open() || i.State == tracker.StateLanded:
		return fmt.Errorf("%w: #%d is %s", tracker.ErrState, i.ID, i.State)
	case i.State == tracker.StateWaiting && i.Waiting.Reason == tracker.WaitUserAction:
		return fmt.Errorf("%w: #%d already waits for you", tracker.ErrState, i.ID)
	}

	return nil
}

// ErrLevel refuses a level the issues section lacks.
var ErrLevel = errors.New("unknown level")

// LevelIssue sets an open issue's queue level as actor's, why its reason; an agent's change of the user's is refused.
func (r *Runner) LevelIssue(ctx context.Context, id int64, actor, level, why string) error {
	if !r.lvl().Known(level) {
		return fmt.Errorf("%w %q: one of %s", ErrLevel, level, strings.Join(r.lvl().Names(), ", "))
	}

	if _, err := r.issueOf(ctx, id); err != nil {
		return err
	}

	if err := r.t.SetLevel(ctx, id, actor, level, why); err != nil {
		return err
	}

	r.wake()

	return nil
}

func (r *Runner) lvl() *queue.Config { return r.Levels() }

// RetryIssue is the user's rerun of an issue's step, refused where it would not run; the round caps bind sessions only.
func (r *Runner) RetryIssue(ctx context.Context, id int64, step, note string) error {
	return r.retryStep(ctx, id, tracker.KindIssue, step, note)
}

// RetryItem is the user's rerun of a step of an item of kind with a comment: a ship keeps its reviewer.
func (r *Runner) RetryItem(ctx context.Context, id int64, kind tracker.Kind, step, note string) error {
	return r.retryStep(ctx, id, kind, step, note)
}

// ResetStep is the planning step Reset sends an item of kind back to.
func ResetStep(kind tracker.Kind) string {
	switch kind {
	case tracker.KindPart:
		return tracker.StepPlan
	case tracker.KindReview:
		return tracker.StepReview
	case tracker.KindIssue:
	}

	return tracker.StepGroom
}

// ResetItem returns an open item to its planning step with a comment; worktree, branch, MR and earlier steps stay.
func (r *Runner) ResetItem(ctx context.Context, id int64, kind tracker.Kind, note string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if rerr := resettable(&i, kind, note); rerr != nil {
		return rerr
	}

	if _, err = r.agentStep(ctx, id); err != nil && !errors.Is(err, ErrNoStepRunning) {
		return err
	}

	if serr := r.stopSteps(ctx, id); serr != nil {
		return serr
	}

	if i.State == tracker.StateAsking {
		if berr := r.backToWork(ctx, &i); berr != nil {
			return berr
		}
	}

	step := ResetStep(kind)

	if rerr := r.t.Retry(ctx, id, tracker.AuthorUser, step, note, 0); rerr != nil {
		return rerr
	}

	r.note(ctx, id, fmt.Sprintf("The user reset it to the %s step.", flow.StepWords(step)))
	r.forget(ctx, id)
	r.wake()

	return nil
}

// resettable refuses an item of another kind than kind, a settled or landed one and an issue's reset with no comment.
func resettable(i *tracker.Item, kind tracker.Kind, note string) error {
	switch {
	case kind == tracker.KindIssue && strings.TrimSpace(note) == "":
		return fmt.Errorf("%w: a reset to groom needs a comment for the lead", tracker.ErrState)
	case i.Kind != kind:
		return fmt.Errorf("%w: #%d is a %s, not a %s", tracker.ErrState, i.ID, i.Kind, kind)
	case !i.Open() || i.State == tracker.StateLanded:
		return fmt.Errorf("%w: #%d is %s", tracker.ErrState, i.ID, i.State)
	case i.Shape.Pull:
		return fmt.Errorf("%w: #%d lands a pull request, which has no groom", tracker.ErrState, i.ID)
	case i.Kind == tracker.KindPart && i.SHA != "":
		return fmt.Errorf("%w: #%d is merged", tracker.ErrState, i.ID)
	}

	return nil
}

func (r *Runner) noteStop(ctx context.Context, id int64, running, note string) {
	note = strings.TrimSpace(note)
	if note == "" {
		return
	}

	if running == "" {
		r.note(ctx, id, "The user stopped it: "+note)

		return
	}

	r.note(ctx, id, fmt.Sprintf("The user stopped the %s step: %s", flow.StepWords(running), note))
}

func (r *Runner) retryStep(ctx context.Context, id int64, kind tracker.Kind, step, note string) error {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != kind {
		return fmt.Errorf("%w: #%d is a %s, not a %s", tracker.ErrState, id, i.Kind, kind)
	}

	if !slices.Contains(routeSteps(kind), step) {
		return fmt.Errorf("%w: no step %q", tracker.ErrInvalid, step)
	}

	if i.Shape.Pull && step != tracker.StepReview && step != tracker.StepChecks {
		return fmt.Errorf("%w: #%d lands a pull request: only its review and checks rerun", tracker.ErrState, id)
	}

	if rerr := r.t.Retry(ctx, id, tracker.AuthorUser, step, note, 0); rerr != nil {
		return rerr
	}

	r.wake()

	return nil
}

// routeSteps are the steps of an item kind's route a retry may name.
func routeSteps(kind tracker.Kind) []string {
	switch kind {
	case tracker.KindPart:
		return partSteps()
	case tracker.KindReview:
		return reviewSteps()
	case tracker.KindIssue:
	}

	return issueSteps()
}

func issueSteps() []string {
	return []string{tracker.StepTriage, tracker.StepGroom, tracker.StepPlan, tracker.StepMockup, tracker.StepCode,
		tracker.StepChecks, tracker.StepReview, tracker.StepDesign}
}

func partSteps() []string {
	return []string{tracker.StepPlan, tracker.StepCode, tracker.StepChecks, tracker.StepReview, tracker.StepTest,
		tracker.StepMake, tracker.StepDraft, tracker.StepShip, tracker.StepCI, tracker.StepTeamReview, tracker.StepMerged,
		tracker.StepRollout}
}

func reviewSteps() []string {
	return []string{tracker.StepReview, tracker.StepRefute, tracker.StepPost}
}

// IssueSkippable says the user may skip an issue's step.
func IssueSkippable(step string) bool {
	return step == tracker.StepReview || step == tracker.StepDesign
}

// SkipIssueStep is the user's skip of an open issue's review or design check: the step stops if it runs, its shape
// flag goes off and a round of it that already ran counts as clean; an asking issue goes back to work.
func (r *Runner) SkipIssueStep(ctx context.Context, id int64, step, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	reason = strings.TrimSpace(reason)

	i, err := r.issueOf(ctx, id)
	if err != nil {
		return err
	}

	if aerr := issueSkipAllowed(&i, step, reason); aerr != nil {
		return aerr
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return err
	}

	if rerr := r.recordSkip(ctx, &i, step, reason); rerr != nil {
		return rerr
	}

	end := &tracker.End{Result: tracker.ResSkipped, Output: tracker.Output{Report: "Skipped by the user: " + reason}}

	switch open := flow.NewestOpen(steps); {
	case open != nil && open.Step == step:
		err = r.stopOpen(ctx, &i, open, end)
	case i.State == tracker.StateAsking:
		err = r.backToWork(ctx, &i)
	}

	r.wake()

	return err
}

// issueSkipAllowed refuses a skip of a settled or landed issue, of a step but review and design, or with no reason.
func issueSkipAllowed(i *tracker.Item, step, reason string) error {
	switch {
	case !i.Open() || i.State == tracker.StateLanded:
		return fmt.Errorf("%w: #%d is %s", tracker.ErrState, i.ID, i.State)
	case !IssueSkippable(step):
		return fmt.Errorf("%w: the %s step of an issue cannot be skipped", tracker.ErrState, flow.StepWords(step))
	case reason == "":
		return fmt.Errorf("%w: a skip needs a reason", tracker.ErrState)
	}

	return nil
}

// intakeMay says the intake may take the groomed issue: not stopped, one an open breakage admits,
// else the main fix and the deps it waits on.
func (r *Runner) intakeMay(i *tracker.Item) bool {
	if i.State != tracker.StateGroomed || i.Run == tracker.RunStop {
		return false
	}

	if a := i.Approving(tracker.BindAfterGroom); a != nil && a.Open {
		return false
	}

	if len(r.Breakage()) > 0 {
		return r.breakageAdmits(i)
	}

	return !r.mainRed() || len(i.MainRed) > 0 || r.mainDep(i.ID)
}

// mainDep says an open main fix waits on the issue as a dep.
func (r *Runner) mainDep(id int64) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return slices.Contains(r.mainDeps, id)
}

// QueueOrder is the ids of the slot waiters and the issues the intake may take, in aheadOn's order, read from t.
func (r *Runner) QueueOrder(ctx context.Context, t *tracker.Store, list []tracker.Item) []int64 {
	list, _ = r.aheadOn(ctx, t, list)
	ids := make([]int64, 0, len(list))

	for k := range list {
		if i := &list[k]; slotWaiter(i) || i.Kind == tracker.KindIssue && r.intakeMay(i) {
			ids = append(ids, i.ID)
		}
	}

	return ids
}

// LeaderHold says the last tick took no issue as a resumed one waits for the steward.
func (r *Runner) LeaderHold() bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.leaderHeld
}

// waitFor adds dep to the wait of the issue: to the wait of one that waits on deps without a groom, else to its groom.
func (r *Runner) waitFor(ctx context.Context, i *tracker.Item, dep int64, actor, text string) error {
	if err := r.t.RefuseCycle(ctx, i.ID, []int64{dep}); err != nil {
		return err
	}

	if also, err := r.t.WaitAlso(ctx, i.ID, dep); err != nil || also {
		return err
	}

	var was tracker.Groom
	if err := r.t.LatestInto(ctx, i.ID, tracker.DocGroom, &was); err != nil {
		return err
	}

	if err := r.rerunStopped(ctx, i, actor, text); err != nil {
		return err
	}

	_, err := r.t.Amend(ctx, i.ID, actor, &was, []int64{dep})

	return err
}

// AddDep makes the issue wait for dep, an open issue it needs: dep joins its groom, or the wait of an issue waiting on deps
// without one; an issue in work waits until dep lands, and the step that stopped on a question or a block reruns then with
// why. A running step refuses it.
func (r *Runner) AddDep(ctx context.Context, id, dep int64, actor, why string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.issueOf(ctx, id)
	if err != nil {
		return err
	}

	if d, derr := r.issueOf(ctx, dep); derr != nil || !d.Open() || dep == id {
		return errors.Join(derr, fmt.Errorf("%w: #%d is no other open issue", tracker.ErrState, dep))
	}

	if _, serr := r.agentStep(ctx, id); !errors.Is(serr, ErrNoStepRunning) {
		return errors.Join(serr, fmt.Errorf("%w: #%d runs a step", tracker.ErrState, id))
	}

	text := fmt.Sprintf("Waits for #%d: %s", dep, strings.TrimSpace(why))

	if werr := r.waitFor(ctx, &i, dep, actor, text); werr != nil {
		return werr
	}

	r.noteKind(ctx, id, tracker.CmtDep, []int64{dep}, text)
	r.wake()

	return nil
}

// rerunStopped records the rerun of the newest step of the issue's attempt that ended on a question or a block.
func (r *Runner) rerunStopped(ctx context.Context, i *tracker.Item, actor, text string) error {
	if i.State != tracker.StateWorking {
		return nil
	}

	steps, err := r.t.Steps(ctx, i.ID, i.Attempt)
	if err != nil {
		return err
	}

	for k := len(steps) - 1; k >= 0; k-- {
		if s := &steps[k]; s.Result == tracker.ResQuestion || s.Result == tracker.ResBlocked {
			return r.t.Retry(ctx, i.ID, actor, s.Step, text, 0)
		}
	}

	return nil
}

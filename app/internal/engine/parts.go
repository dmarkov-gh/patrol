package engine

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"patrol/internal/features"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// MRMove is a move patrol makes on a part's branch and MR, or on a review's MR, itself; a make runs targets within
// timeout.
func (r *Engine) MRMove(ctx context.Context, in *flow.Input, d *flow.Decision, targets []string, timeout time.Duration) error {
	switch {
	case in.Item.Kind == tracker.KindReview:
		return r.reviews.Move(ctx, in, d)
	case d.Kind == flow.Make:
		return HeldOK(r.MakePart(ctx, in, targets, timeout))
	}

	return HeldOK(r.parts.Move(ctx, in, d))
}

// NeedsDocker says the part's step runs docker; a repo that does not wait for docker never does.
func (r *Engine) NeedsDocker(i *tracker.Item, step string) bool {
	if i.Kind != tracker.KindPart || !r.steps.DockerWaits(i.Repo) {
		return false
	}

	if step == tracker.StepCode || step == tracker.StepChecks {
		return r.steps.UsesDocker(i.Repo, r.Parts().Dir(i))
	}

	return r.Parts().RunsDocker(i, step)
}

// dockerFeatureOf is the feature a move waits for when it runs docker: the runtime for a make, code or checks step, the
// cluster for a test step.
func (r *Engine) dockerFeatureOf(d *flow.Decision) string {
	switch {
	case d.Kind == flow.Make:
		return r.gate.RoleProvider(features.RoleRuntime)
	case d.Kind != flow.Launch:
		return ""
	case d.Step == tracker.StepCode || d.Step == tracker.StepChecks:
		return r.gate.RoleProvider(features.RoleRuntime)
	case d.Step == tracker.StepTest:
		return r.gate.RoleProvider(features.RoleCluster)
	}

	return ""
}

// HoldForFeature is the feature d's step needs and finds not ready: docker, kind for a test step; "" when it runs.
func (r *Engine) HoldForFeature(i *tracker.Item, d *flow.Decision) string {
	feature := r.dockerFeatureOf(d)
	if feature == "" || i.Kind != tracker.KindPart {
		return ""
	}

	if r.gate.FeatureReady(feature) || !r.NeedsDocker(i, d.Step) {
		return ""
	}

	return feature
}

// partSyncDue moves the part's branch onto fresh origin default outside the tick before its plan or code, once per
// origin head, and continues a stopped rebase whose conflicts are staged before any step.
func (r *Engine) partSyncDue(ctx context.Context, i *tracker.Item, step string) bool {
	if !r.partSyncs(ctx, i.ID, r.Parts().Dir(i), step) {
		return false
	}

	item := *i

	r.prepAway(ctx, i.ID, func(pctx context.Context) bool {
		head, err := r.Parts().Sync(pctx, &item)
		if !r.Parts().SyncSettled(err) {
			bctx, cancel := BoundedCtx(pctx)
			defer cancel()

			r.Problem(bctx, item.ID, "sync: "+err.Error())
			r.Notify(bctx, item.ID, "sync: "+err.Error(), "")

			return false
		}

		r.toldMu.Lock()
		r.synced[item.ID] = head
		r.toldMu.Unlock()

		return true
	})

	return true
}

// partSyncs says the worktree wt syncs before step; a launch at the origin head it last synced to uses that sync up.
func (r *Engine) partSyncs(ctx context.Context, id int64, wt, step string) bool {
	if wt == "" {
		return false
	}

	if _, err := os.Stat(wt); err != nil || len(r.Unmerged(ctx, wt)) > 0 {
		return false
	}

	stopped := r.Parts().RebaseStopped(ctx, wt)
	if !stopped && step != tracker.StepPlan && step != tracker.StepCode {
		return false
	}

	head, err := proc.Git(ctx, wt, "rev-parse", "refs/remotes/origin/HEAD")

	r.toldMu.Lock()
	done := err == nil && !stopped && r.synced[id] == head
	delete(r.synced, id)
	r.toldMu.Unlock()

	return !done
}

// ClaimFor takes the devkube lease a part's test step needs before it starts; held: no start.
func (r *Engine) ClaimFor(ctx context.Context, i *tracker.Item, step string) (held bool, err error) {
	if step != tracker.StepTest || i.Kind != tracker.KindPart {
		return false, nil
	}

	return r.parts.ClaimDevkube(ctx, i)
}

// StopOpen stops the item's open step, ends it as end says and puts the item back to work.
type StopOpen func(ctx context.Context, i *tracker.Item, open *tracker.Step, end *tracker.End) error

// SkipStep skips a step of the open part id for the user; the flow goes on as if it passed.
func (r *Engine) SkipStep(ctx context.Context, id int64, step, reason string, stop StopOpen) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	reason = strings.TrimSpace(reason)

	i, steps, status, err := r.skipTarget(ctx, id, step, reason)
	if err != nil {
		return err
	}

	open := flow.NewestOpen(steps)
	at := skipPlace(&i, status, open, step)
	end := &tracker.End{Result: tracker.ResSkipped, Output: tracker.Output{Report: "Skipped by the user: " + reason}}

	if at == skipOpen && !r.parts.Awaits(step) {
		if serr := stop(ctx, &i, open, end); serr != nil {
			return serr
		}
	}

	if rerr := r.RecordSkip(ctx, &i, step, reason); rerr != nil {
		return rerr
	}

	if at == skipOpen && r.parts.Awaits(step) {
		return r.skipAwait(ctx, &i, open, end)
	}

	if at == skipRan {
		if serr := r.skipEnded(ctx, &i, step, end); serr != nil {
			return serr
		}
	}

	r.Again(ctx, id)
	r.Wake()

	return nil
}

// skipAwait puts the part back to work, its asks closed, and ends the open wait as end says.
func (r *Engine) skipAwait(ctx context.Context, i *tracker.Item, open *tracker.Step, end *tracker.End) error {
	if err := flow.BackToWork(ctx, r.t, i); err != nil {
		return err
	}

	return r.parts.EndAwait(ctx, i, open, end)
}

// skipAt is where a skipped step stands: still ahead of the part, open now, or run and ended.
type skipAt int

const (
	skipAhead skipAt = iota
	skipOpen
	skipRan
)

func skipPlace(i *tracker.Item, status string, open *tracker.Step, step string) skipAt {
	switch {
	case status == tracker.RouteTodo || i.State == tracker.StateNew ||
		i.State == tracker.StateWaiting && i.Waiting.Reason == tracker.WaitDep:
		return skipAhead
	case open != nil && open.Step == step:
		return skipOpen
	}

	return skipRan
}

// RecordSkip stores the reason, turns the step's shape flag off and notes the skip in the item's conversation.
func (r *Engine) RecordSkip(ctx context.Context, i *tracker.Item, step, reason string) error {
	err := r.t.SetExtra(ctx, i.ID, tracker.AuthorUser, func(x *tracker.Extra) {
		if x.Skips == nil {
			x.Skips = map[string]string{}
		}

		x.Skips[step] = reason
	})
	if err != nil {
		return err
	}

	tracker.SkipShape(&i.Shape, step)

	if serr := r.t.SetShape(ctx, i.ID, &i.Shape); serr != nil {
		return serr
	}

	r.Note(ctx, i.ID, fmt.Sprintf("The user skipped the %s step: %s", flow.StepWords(step), reason))

	return nil
}

// skipTarget reads the part and refuses a skip the flow does not allow; it returns the step's route status.
func (r *Engine) skipTarget(ctx context.Context, id int64, step, reason string) (tracker.Item, []tracker.Step, string, error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return i, nil, "", err
	}

	if aerr := skipAllowed(&i, step, reason); aerr != nil {
		return i, nil, "", aerr
	}

	if i.Shape == (tracker.Shape{}) {
		if i.Shape, err = r.t.ShapePart(ctx, id); err != nil {
			return i, nil, "", err
		}
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return i, nil, "", err
	}

	asks, err := r.t.Asks(ctx, id)
	if err != nil {
		return i, nil, "", err
	}

	status := ""

	for _, rs := range tracker.RouteOf(tracker.KindPart, &i.Shape, i.State, steps, asks) {
		if rs.Step == step {
			status = rs.Status
		}
	}

	return i, steps, status, skipOnRoute(i.ID, status, flow.NewestOpen(steps), step)
}

// skipAllowed refuses a skip of a settled item, a mandatory step or with no reason.
func skipAllowed(i *tracker.Item, step, reason string) error {
	switch {
	case i.Kind != tracker.KindPart || !slices.Contains(tracker.OpenStates(), i.State):
		return fmt.Errorf("%w: #%d is no open part", tracker.ErrState, i.ID)
	case !tracker.PartSkippable(step):
		return fmt.Errorf("%w: the %s step cannot be skipped", tracker.ErrState, flow.StepWords(step))
	case reason == "":
		return fmt.Errorf("%w: a skip needs a reason", tracker.ErrState)
	}

	return nil
}

// skipOnRoute refuses a step off the route or behind the newest step, a running make and a ci that waits no more.
func skipOnRoute(id int64, status string, open *tracker.Step, step string) error {
	running := open != nil && open.Step == step

	switch {
	case status == "" || status == tracker.RouteSkipped:
		return fmt.Errorf("%w: the %s step is not on the part's route", tracker.ErrState, flow.StepWords(step))
	case status == tracker.RouteDone:
		return fmt.Errorf("%w: the %s step is behind the part's newest step", tracker.ErrState, flow.StepWords(step))
	case step == tracker.StepMake && running:
		return fmt.Errorf("%w: #%d runs %s", flow.ErrFlight, id, step)
	case step == tracker.StepCI && !running:
		return fmt.Errorf("%w: the ci step is not open", tracker.ErrState)
	}

	return nil
}

// skipEnded records the skip of a current step whose run ended, and puts the part back to work.
func (r *Engine) skipEnded(ctx context.Context, i *tracker.Item, step string, end *tracker.End) error {
	if err := flow.BackToWork(ctx, r.t, i); err != nil {
		return err
	}

	st, err := r.t.StartStep(ctx, i.ID, step, tracker.RolePatrol, tracker.Tier{})
	if err != nil {
		return err
	}

	_, err = r.t.EndStep(ctx, st.ID, end)

	return err
}

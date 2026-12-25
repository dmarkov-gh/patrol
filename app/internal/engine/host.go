package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/internal/bus"
	"patrol/internal/devkube"
	"patrol/internal/flow"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// ReportStopped is the report of a step its item's stop ended.
const ReportStopped = "stopped"

// ProposalLister lists the proposals a part's flow reads.
type ProposalLister interface {
	List(ctx context.Context, f proposal.Filter) ([]*proposal.Proposal, error)
}

// SetProposals sets the store the part flow lists proposals from; nil lists none.
func (r *Engine) SetProposals(p ProposalLister) { r.proposals = p }

// StopSteps ends each open step of the item with stop; one whose session would not stop stays open, its error returned.
func (r *Engine) StopSteps(ctx context.Context, id int64,
	stop func(ctx context.Context, st *tracker.Step, end *tracker.End) error,
) error {
	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return fmt.Errorf("open steps: %w", err)
	}

	var errs []error

	for k := range open {
		if open[k].Item != id {
			continue
		}

		end := &tracker.End{Result: tracker.ResStopped, Output: tracker.Output{Report: ReportStopped}}
		errs = append(errs, stop(ctx, &open[k], end))
	}

	return errors.Join(errs...)
}

// flowHost is what the part and review flows share of the engine.
type flowHost struct{ r *Engine }

func (h flowHost) Store() *tracker.Store { return h.r.t }
func (h flowHost) Texts() flow.Texts     { return h.r.WorkTexts() }

func (h flowHost) Fly(ctx context.Context, i *tracker.Item, step string, work func(context.Context, int64) tracker.End,
	after func(context.Context, *tracker.End),
) error {
	return HeldOK(h.r.Fly(ctx, i, step, work, after))
}

func (h flowHost) Problem(ctx context.Context, id int64, text string) bool {
	return h.r.Problem(ctx, id, text)
}
func (h flowHost) Sayf(format string, args ...any) { h.r.Sayf(format, args...) }

func (h flowHost) Errorf(ctx context.Context, key string, err error, format string, args ...any) {
	h.r.Errorf(ctx, key, err, format, args...)
}

//nolint:goprintffuncname // named like Engine.WarnfFor
func (h flowHost) WarnfFor(key string, item int64, task, format string, args ...any) {
	h.r.WarnfFor(key, item, task, format, args...)
}

func (h flowHost) Close(ctx context.Context, i *tracker.Item, state tracker.State, reason string) error {
	return h.r.CloseItem(ctx, i, state, reason)
}

func (h flowHost) TakeOrAway(ctx context.Context, i *tracker.Item, fail func(context.Context, error)) {
	h.r.TakeOrAway(ctx, i, fail)
}

func (h flowHost) TakeFailedf(ctx context.Context, i *tracker.Item, err error, format string, args ...any) {
	h.r.TakeFailedf(ctx, i, err, format, args...)
}

// PartHost is the part flow's view of the engine.
type PartHost struct{ flowHost }

// PartHost is what the part flow is built on.
func (r *Engine) PartHost() PartHost { return PartHost{flowHost{r}} }

func (h PartHost) Paths() *paths.Paths { return h.r.paths }

func (h PartHost) Locked(fn func()) {
	h.r.mu.Lock()
	defer h.r.mu.Unlock()

	fn()
}

// Aside runs work outside the tick, then done under the engine's lock; false while flights are held.
func (h PartHost) Aside(ctx context.Context, name string, work func(context.Context) error,
	done func(context.Context, error),
) bool {
	r := h.r
	if r.FlightsHeld() {
		return false
	}

	free := context.WithoutCancel(ctx)

	r.flights.Go(name, supervise.Drain, func() {
		wctx, cancel := r.Bounded(free)
		err := work(wctx)

		cancel()

		r.mu.Lock()
		defer r.mu.Unlock()

		done(free, err)
	})

	return true
}

func (h PartHost) Started() time.Time                                     { return h.r.Started }
func (h PartHost) Note(ctx context.Context, id int64, text string)        { h.r.Note(ctx, id, text) }
func (h PartHost) Wake()                                                  { h.r.Wake() }
func (h PartHost) Tell(ctx context.Context, i *tracker.Item, text string) { h.r.Tell(ctx, i, text) }

func (h PartHost) TellStep(ctx context.Context, i *tracker.Item, st *tracker.Step, text string) {
	h.r.TellStep(ctx, i, st, text)
}

func (h PartHost) TellLeader(ctx context.Context, leader, text string, about bus.Topic) {
	h.r.board.Tell(ctx, leader, text, about)
}

func (h PartHost) DescribeFailure(ctx context.Context, id int64, text string) bool {
	return h.r.DescribeFailure(ctx, id, text)
}

func (h PartHost) ReadyFailure(ctx context.Context, id int64, text string) bool {
	return h.r.ReadyFailure(ctx, id, text)
}

func (h PartHost) Unmerged(ctx context.Context, wt string) []string { return h.r.Unmerged(ctx, wt) }

func (h PartHost) TreeDiff(ctx context.Context, wt, base string, cached bool) (changed []string, diff string, err error) {
	return h.r.TreeDiff(ctx, wt, base, cached)
}

func (h PartHost) AnchorsText(ctx context.Context, i *tracker.Item, wt string) string {
	return h.r.AnchorsText(ctx, i, wt)
}

func (h PartHost) ItemDir(id int64) string { return h.r.ItemDir(id) }

// TreeAndBase is the part's checkout tree and changed files; a part has no lane base.
func (h PartHost) TreeAndBase(ctx context.Context, i *tracker.Item) (tree, base string, changed []string) {
	tree, changed = h.r.CheckoutState(ctx, i)

	return tree, "", changed
}

func (h PartHost) Stoppable(ctx context.Context, run func(ctx context.Context) error) error {
	return h.r.Stoppable(ctx, run)
}

// Down runs work outside the tick as a flight the checks' stop cuts, then done under the engine's lock.
func (h PartHost) Down(ctx context.Context, name string, work func(context.Context) error,
	done func(ctx context.Context, cut bool, err error),
) {
	r := h.r
	free := context.WithoutCancel(ctx)

	r.flights.Go(name, supervise.Cut, func() {
		dctx, cut := WithCut(free)
		err := work(dctx)

		r.mu.Lock()
		defer r.mu.Unlock()

		done(free, cut.Load(), err)
	})
}

func (h PartHost) ChecksStopped() bool { return h.r.ChecksStopped() }

// CutDown keeps the lease of a cut down for the resume. Under mu.
func (h PartHost) CutDown(l *devkube.Lease) { h.r.CutDown(l) }

func (h PartHost) Again(ctx context.Context, id int64) { h.r.Again(ctx, id) }

func (h PartHost) StopStep(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	_, err := h.r.StopStep(ctx, st, end)

	return err
}

func (h PartHost) Proposals(ctx context.Context, f proposal.Filter) ([]*proposal.Proposal, error) {
	if h.r.proposals == nil {
		return nil, nil
	}

	return h.r.proposals.List(ctx, f)
}

// ReviewHost is the review flow's view of the engine.
type ReviewHost struct{ flowHost }

// ReviewHost is what the review flow is built on.
func (r *Engine) ReviewHost() ReviewHost { return ReviewHost{flowHost{r}} }

func (h ReviewHost) Sessions() flow.ReviewSessions { return h.r.sessions }
func (h ReviewHost) Settings(role string, item int64) (string, error) {
	return h.r.steps.Settings(role, item)
}

func (h ReviewHost) Notify(ctx context.Context, id int64, reason, hint string) {
	h.r.Notify(ctx, id, reason, hint)
}

// Stage records the sub-stage name of the advance under the tick that took SlowMove or more since from.
func (h ReviewHost) Stage(name string, from time.Time) { h.r.TickStage(name, from) }

// Away runs work outside the tick, then done under the lock; a work that answers false wakes no tick. False outside a
// tick or while flights are held: nothing ran.
func (h ReviewHost) Away(ctx context.Context, id int64, work func(context.Context) bool, done func(context.Context, bool)) bool {
	if !h.r.Ticking() {
		return false
	}

	return h.r.prepFlight(ctx, id, h.r.Bounded, work, done, false)
}

func (h ReviewHost) Forget(ctx context.Context, id int64)                { h.r.Forget(ctx, id) }
func (h ReviewHost) TakeUser(ctx context.Context, i *tracker.Item) error { return h.r.TakeUser(ctx, i) }
func (h ReviewHost) Taking(kind tracker.Kind) int                        { return h.r.TakingOf(kind) }
func (h ReviewHost) Taken(id int64) bool                                 { return h.r.Taken(id) }
func (h ReviewHost) Limit(kind tracker.Kind) int                         { return h.r.Limit(kind) }

// StopSteps waits for the review's step end, then stops its open steps.
func (h ReviewHost) StopSteps(ctx context.Context, id int64) error {
	h.r.WaitEnd(id)

	return h.r.StopSteps(ctx, id, func(ctx context.Context, st *tracker.Step, end *tracker.End) error {
		_, err := h.r.StopStep(ctx, st, end)

		return err
	})
}

func (h ReviewHost) AnswerConversation(ctx context.Context, id int64) (string, error) {
	return h.r.AnswerConversation(ctx, id)
}

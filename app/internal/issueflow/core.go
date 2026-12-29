package issueflow

import (
	"cmp"
	"context"
	"sync/atomic"
	"time"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// The issue flow's names for the engine's methods.

var (
	errHeld     = engine.ErrHeld
	errStopping = engine.ErrStopping
)

const (
	noRenames   = engine.NoRenames
	userComment = engine.UserComment
)

// SessionName is a step's session.
func SessionName(st *tracker.Step) string { return engine.SessionName(st) }

func (r *Runner) runDir(st *tracker.Step) string { return r.RunDir(st) }

func (r *Runner) limit(kind tracker.Kind) int { return r.Limit(kind) }

func (r *Runner) freeze(id int64, step string) { r.Freeze(id, step) }

func (r *Runner) stopEffects(ctx context.Context, i *tracker.Item, e *flow.Effects) bool {
	return r.StopEffects(ctx, i, e)
}

func (r *Runner) waitOn(ctx context.Context, in *flow.Input, f *flow.Final) error {
	return r.WaitOn(ctx, in, f)
}

func (r *Runner) recordSkip(ctx context.Context, i *tracker.Item, step, reason string) error {
	return r.RecordSkip(ctx, i, step, reason)
}

func (r *Runner) bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	return r.Bounded(ctx)
}

func runKinds() []tracker.Kind                                     { return engine.RunKinds() }
func openItems() tracker.Filter                                    { return engine.OpenItems() }
func ofKind(list []tracker.Item, kind tracker.Kind) []tracker.Item { return engine.OfKind(list, kind) }
func idsOf(list []tracker.Item) []int64                            { return engine.IDsOf(list) }
func btoi(b bool) int                                              { return engine.Btoi(b) }

func (r *Runner) advances(i *tracker.Item, idle []int64) bool { return r.Advances(i, idle) }

func (r *Runner) now() time.Time                                         { return r.Now() }
func (r *Runner) runOf(ctx context.Context, i *tracker.Item) tracker.Run { return r.RunOf(ctx, i) }
func (r *Runner) holds(ctx context.Context, i *tracker.Item) bool        { return r.Holds(ctx, i) }
func (r *Runner) isReady(kind tracker.Kind) bool                         { return r.IsReady(kind) }
func (r *Runner) flaggedProblem(id int64) string                         { return r.FlaggedProblem(id) }

func (r *Runner) storeDecision(ctx context.Context, i *tracker.Item, f *flow.Final) {
	r.StoreDecision(ctx, i, f)
}

func (r *Runner) storeSkipped(ctx context.Context, i *tracker.Item, reason string) {
	delete(r.parked, i.ID)
	r.StoreSkipped(ctx, i, reason)
}

func rawDiff(ctx context.Context, wt string, revs ...string) (changed []string, diff string, err error) {
	return engine.RawDiff(ctx, wt, revs...)
}

func (r *Runner) treeDiff(ctx context.Context, wt, base string, cached bool) (changed []string, diff string, err error) {
	return r.TreeDiff(ctx, wt, base, cached)
}

func withCut(ctx context.Context) (context.Context, *atomic.Bool) { return engine.WithCut(ctx) }

func (r *Runner) sayf(format string, args ...any) { r.Sayf(format, args...) }

func (r *Runner) errorf(ctx context.Context, key string, err error, format string, args ...any) {
	r.Errorf(ctx, key, err, format, args...)
}

//nolint:goprintffuncname // the engine's ErrorfFor
func (r *Runner) errorfFor(ctx context.Context, key string, item int64, task string, err error, format string, args ...any) {
	r.ErrorfFor(ctx, key, item, task, err, format, args...)
}

func (r *Runner) wake()                                           { r.Wake() }
func (r *Runner) note(ctx context.Context, id int64, text string) { r.Note(ctx, id, text) }

func (r *Runner) noteKind(ctx context.Context, id int64, kind tracker.CommentKind, refs []int64, text string) {
	r.NoteKind(ctx, id, kind, refs, text)
}

func (r *Runner) problem(ctx context.Context, id int64, text string) bool {
	return r.Problem(ctx, id, text)
}

func (r *Runner) handOver(ctx context.Context, id int64, reason, hint string) {
	r.HandOver(ctx, id, reason, hint, false)
}

// unstick, unflag and forget also drop the issue's land delay, which the engine does not hold.
func (r *Runner) unstick(ctx context.Context, id int64) { r.Unstick(ctx, id); r.land.ClearDelay(id) }
func (r *Runner) unflag(ctx context.Context, id int64)  { r.Unflag(ctx, id); r.land.ClearDelay(id) }
func (r *Runner) forget(ctx context.Context, id int64) {
	delete(r.parked, id)
	r.Forget(ctx, id)
	r.land.ClearDelay(id)
}

func (r *Runner) restoreNotices(ctx context.Context) { r.RestoreNotices(ctx) }

func (r *Runner) storeNotice(ctx context.Context, kind tracker.NoticeKind, id int64, text string) {
	r.StoreNotice(ctx, kind, id, text)
}

func (r *Runner) dropNotices(ctx context.Context, id int64, kinds ...tracker.NoticeKind) {
	r.DropNotices(ctx, id, kinds...)
}

func (r *Runner) unmerged(ctx context.Context, wt string) []string { return r.Unmerged(ctx, wt) }

func (r *Runner) keepMove(id int64, d *flow.Decision) { r.KeepMove(id, d) }

func (r *Runner) dropFailure(ctx context.Context, id int64) { r.DropFailure(ctx, id) }

func (r *Runner) heldStep(step string) bool                  { return r.HeldStep(step) }
func (r *Runner) flightsHeld() bool                          { return r.FlightsHeld() }
func (r *Runner) checkout(kind tracker.Kind) engine.Checkout { return r.Checkout(kind) }

func (r *Runner) stoppable(ctx context.Context, run func(ctx context.Context) error) error {
	return r.Stoppable(ctx, run)
}

// OwnTimeout bounds one make or checks step.
func (r *Runner) OwnTimeout() time.Duration {
	return cmp.Or(r.ownTimeout, r.StepTimeout, r.tun.ShipTimeout)
}

// Quiet holds every tick from opening a step until Unquiet, only while no step, warm run or full lint of main is open.
func (r *Runner) Quiet(ctx context.Context) (bool, error) {
	return r.QuietUnless(ctx, r.checks.Busy)
}

func inside(run, base, p string) (string, bool) { return engine.Inside(run, base, p) }
func copyShot(src, dir string) (string, error)  { return engine.CopyShot(src, dir) }

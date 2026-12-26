package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/reviews"
	"patrol/internal/supervise"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// ItemTimeout bounds one item's advance, so a slow start fails that item alone.
const ItemTimeout = time.Minute

// Bounded is a context of the item budget that outlives ctx's cancellation.
func (r *Engine) Bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cmp.Or(r.ItemWait, ItemTimeout))
}

// Limit is how many items of kind may have a step running at once, at least one.
func (r *Engine) Limit(kind tracker.Kind) int { return max(r.Running().Slots[kind], 1) }

// TakingOf counts the items of kind whose checkout is being created.
func (r *Engine) TakingOf(kind tracker.Kind) int {
	n := 0

	for _, k := range r.taking {
		if k == kind {
			n++
		}
	}

	return n
}

// Taken says the item's checkout is being created. Under mu.
func (r *Engine) Taken(id int64) bool { return r.taking[id] != "" }

// TakeOrAway takes a part or review with its checkout created outside mu; fail handles an error.
func (r *Engine) TakeOrAway(ctx context.Context, i *tracker.Item, fail func(context.Context, error)) {
	if r.taking[i.ID] != "" || r.holding {
		return
	}

	if i.Kind == tracker.KindPart {
		if _, err := r.parts.Shape(ctx, i); err != nil {
			fail(ctx, err)

			return
		}
	}

	r.TakeAway(ctx, i, func(ctx context.Context, i *tracker.Item) error {
		return r.t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{})
	}, fail)
}

// TakeAway creates the item's checkout outside mu, then under mu runs move on the item re-read, unless finishTake drops
// it; fail handles an error. Under mu.
func (r *Engine) TakeAway(
	ctx context.Context, i *tracker.Item, move func(context.Context, *tracker.Item) error, fail func(context.Context, error),
) {
	item, id := *i, i.ID
	r.inflight[id], r.taking[id] = true, i.Kind
	free := context.WithoutCancel(ctx)

	r.flights.Go(fmt.Sprintf("take #%d", id), supervise.Drain, func() {
		cctx, cancel := r.Bounded(free)
		err := r.Checkout(item.Kind).Create(cctx, &item)

		cancel()

		r.mu.Lock()
		defer r.mu.Unlock()

		delete(r.inflight, id)
		delete(r.taking, id)

		took := false
		if err == nil {
			took, err = r.finishTake(free, &item, move)
		}

		if err != nil {
			fail(free, err)

			return
		}

		if !took {
			r.Sayf("%s: #%d %s not taken, it left %s", tracker.LeaderOf(item.Kind), id, item.Title, item.State)

			return
		}

		r.Sayf("%s: took #%d %s", tracker.LeaderOf(item.Kind), id, item.Title)
		r.Wake()
	})
}

// TakeUser is a part's or review's take for the user's command: an error before the checkout flight starts is
// returned, a later one is logged.
func (r *Engine) TakeUser(ctx context.Context, i *tracker.Item) error {
	if r.taking[i.ID] != "" {
		return fmt.Errorf("%w: #%d's checkout is being created", flow.ErrFlight, i.ID)
	}

	if r.holding {
		return fmt.Errorf("#%d take: %w", i.ID, ErrHeld)
	}

	var first error

	started := false

	r.TakeOrAway(ctx, i, func(ctx context.Context, err error) {
		if !started {
			first = err

			return
		}

		r.TakeFailedf(ctx, i, err, "%s #%d take: %v", tracker.LeaderOf(i.Kind), i.ID, err)
	})

	started = true

	return first
}

// finishTake runs move on the item whose checkout was created; one that left the state it was taken from, or an issue
// that now waits for another reason, stays as it is, and its checkout goes when it closed.
func (r *Engine) finishTake(
	ctx context.Context, was *tracker.Item, move func(context.Context, *tracker.Item) error,
) (took bool, err error) {
	i, err := r.t.Get(ctx, was.ID)
	if err != nil {
		return false, err
	}

	if i.State != was.State || i.Kind == tracker.KindIssue && i.Waiting.Reason != was.Waiting.Reason {
		if !slices.Contains(tracker.OpenStates(), i.State) {
			err = r.Checkout(i.Kind).Remove(ctx, &i)
		}

		return false, err
	}

	return true, move(ctx, &i)
}

// TakeOne takes the part or review and says whether it went to work.
func (r *Engine) TakeOne(ctx context.Context, i *tracker.Item) bool {
	failed := false

	r.TakeOrAway(ctx, i, func(ctx context.Context, err error) {
		failed = true

		r.TakeFailedf(ctx, i, err, "%s #%d take: %v", tracker.LeaderOf(i.Kind), i.ID, err)
	})

	return !failed
}

// TakeFailedf logs and records a failed take once per distinct error until the item moves on; a missing checkout
// stays out of the journal.
func (r *Engine) TakeFailedf(ctx context.Context, i *tracker.Item, err error, format string, args ...any) {
	if errors.Is(err, proc.ErrStopped) {
		return
	}

	if errors.Is(err, tasks.ErrBranchDiverged) {
		r.HandOver(ctx, i.ID, "take: "+err.Error(), "", false)

		return
	}

	if !r.Problem(context.WithoutCancel(ctx), i.ID, "take: "+err.Error()) {
		return
	}

	if errors.Is(err, reviews.ErrNoRepo) {
		r.Sayf(format, args...)

		return
	}

	r.ErrorfFor(ctx, "runner-take", i.ID, i.Task, err, format, args...)
}

// TakeNext puts the first new part of list to work.
func (r *Engine) TakeNext(ctx context.Context, list []tracker.Item) {
	r.takeFirst(ctx, list, func(*tracker.Item) bool { return true })
}

// TakeStartedPart takes the first new part of a task the user started, which a paused foreman intake leaves alone.
func (r *Engine) TakeStartedPart(ctx context.Context, list []tracker.Item) {
	r.takeFirst(ctx, list, func(i *tracker.Item) bool { return r.RunOf(ctx, i) == tracker.RunStart })
}

func (r *Engine) takeFirst(ctx context.Context, list []tracker.Item, may func(*tracker.Item) bool) {
	for k := range list {
		i := &list[k]
		if i.Kind != tracker.KindPart || i.State != tracker.StateNew || r.taking[i.ID] != "" || !may(i) ||
			!r.partTakeable(ctx, i) {
			continue
		}

		r.TakeOne(ctx, i)

		return
	}
}

// partTakeable says the part's task is not held or stopped and the part has a spec (a bare one waits for the planner's
// design).
func (r *Engine) partTakeable(ctx context.Context, i *tracker.Item) bool {
	if r.gate.Held(ctx, i.Task) || r.gate.TaskRun(ctx, i.Task) == tracker.RunStop {
		return false
	}

	_, ok, err := r.t.Spec(ctx, i.ID)
	if err != nil {
		r.ErrorfFor(ctx, "runner-take", i.ID, i.Task, err, "%s #%d take: %v", tracker.LeaderOf(tracker.KindPart), i.ID, err)
	}

	return ok
}

// takeKind takes the next part or review while its kind has a free slot; a paused intake takes only a part of a task
// the user started.
func (r *Engine) takeKind(ctx context.Context, kind tracker.Kind, list []tracker.Item, busy map[tracker.Kind]int) {
	free := busy[kind]+r.TakingOf(kind) < r.Limit(kind)

	switch {
	case kind == tracker.KindPart && r.parts == nil, kind == tracker.KindReview && r.reviews == nil:
	case r.Paused(ctx, kind):
		if free && kind == tracker.KindPart {
			r.TakeStartedPart(ctx, list)
		}
	case kind == tracker.KindReview:
		r.reviews.TakeNew(ctx, list)
	case free:
		r.TakeNext(ctx, list)
	}
}

// ReleaseDeps releases the items whose deps are met and hands each one stuck on a dep to its leader, naming the deps.
func (r *Engine) ReleaseDeps(ctx context.Context) {
	stuck, err := r.t.ReleaseDeps(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	var ids []int64

	texts := map[int64][]string{}

	for _, b := range stuck {
		if _, ok := texts[b.ID]; !ok {
			ids = append(ids, b.ID)
		}

		text := fmt.Sprintf("waiting on #%d, which is %s", b.Dep, b.State)
		if b.Cycle != "" {
			text = "dep cycle: " + b.Cycle
		}

		texts[b.ID] = append(texts[b.ID], text)
	}

	for _, id := range ids {
		r.HandOver(ctx, id, strings.Join(texts[id], "; "), "", false)
	}
}

// WaitsForFeature is the feature a part waits for, "" when it waits for none.
func WaitsForFeature(i *tracker.Item) string {
	if i.Kind != tracker.KindPart || i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitFeature {
		return ""
	}

	return i.Waiting.Ref
}

// ReleaseFeatures frees each part waiting for a feature once it is ready or its repo stops waiting for docker.
func (r *Engine) ReleaseFeatures(ctx context.Context) {
	if r.parts == nil {
		return
	}

	parts := r.waitingParts(ctx)
	for k := range parts {
		p := &parts[k]

		feature := WaitsForFeature(p)
		if feature == "" || !r.gate.FeatureReady(feature) && r.steps.DockerWaits(p.Repo) {
			continue
		}

		r.takeAgain(ctx, p)
	}
}

// ReleaseProposals puts back to work each part that waited for its proposals once none of them is open.
func (r *Engine) ReleaseProposals(ctx context.Context) {
	if r.proposals == nil || r.parts == nil {
		return
	}

	parts := r.waitingParts(ctx)
	for k := range parts {
		p := &parts[k]
		if p.Waiting.Reason != tracker.WaitUserAction || p.Waiting.Ref != flow.ReasonProposals {
			continue
		}

		in := flow.Input{Item: *p}
		if perr := r.parts.ReadProposals(ctx, &in); perr != nil {
			r.Errorf(ctx, "runner-release", perr, "runner: #%d: %v", p.ID, perr)

			continue
		}

		if in.Proposals == 0 {
			r.takeAgain(ctx, p)
		}
	}
}

// ReleaseDeferred puts back to work each deferred part whose named item or task is closed.
func (r *Engine) ReleaseDeferred(ctx context.Context) {
	if r.parts == nil {
		return
	}

	parts := r.waitingParts(ctx)
	for k := range parts {
		p := &parts[k]
		if p.Waiting.Reason != tracker.WaitDeferred {
			continue
		}

		over, err := r.t.DeferOver(ctx, p.Waiting.Ref)
		if err != nil {
			r.Errorf(ctx, "runner-release", err, "runner: #%d: %v", p.ID, err)

			continue
		}

		if over {
			r.takeAgain(ctx, p)
		}
	}
}

// waitingParts are the parts that wait; a failed read is logged and lists none.
func (r *Engine) waitingParts(ctx context.Context) []tracker.Item {
	parts, err := r.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindPart}, States: []tracker.State{tracker.StateWaiting}})
	if err != nil {
		r.Errorf(ctx, "runner-release", err, "runner: %v", err)
	}

	return parts
}

// takeAgain takes a waiting part back to work.
func (r *Engine) takeAgain(ctx context.Context, p *tracker.Item) {
	r.TakeOrAway(ctx, p, func(ctx context.Context, terr error) {
		r.TakeFailedf(ctx, p, terr, "runner: #%d: %v", p.ID, terr)
	})
}

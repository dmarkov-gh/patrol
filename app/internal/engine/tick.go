package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// ReasonCacheClean is why no tick advances an item while a cache clean runs.
const ReasonCacheClean = flow.ReasonCacheClean

// ReasonStepEnding is why no tick advances an item whose step's end is read outside it.
const ReasonStepEnding = flow.ReasonStepEnding

// Tick settles ended steps, then, for the ready kinds, moves each item in work, grooms, takes the next and warms main.
func (r *Engine) Tick(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()

	t := r.BeginTick()
	defer r.EndTick(t)

	from := time.Now()

	list, hold, held, ok := r.StartTick(ctx)

	t.Phase("start", from)

	if !ok {
		return
	}

	from = time.Now()
	busy, leaderHold := r.AdvanceAll(ctx, list, hold, held)

	t.Phase("advance", from)

	from = time.Now()

	tctx, cancel := r.Bounded(ctx)
	defer cancel()

	r.RetryProblems(tctx)
	r.SettledComments(tctx, list)
	r.TellComments(tctx)

	t.Phase("notes", from)

	from = time.Now()
	issues := r.issues != nil && r.IsReady(tracker.KindIssue)

	if issues {
		r.issues.Intake(tctx, list)
	}

	t.Phase("intake", from)

	from = time.Now()

	for _, kind := range RunKinds() {
		switch {
		case !r.IsReady(kind):
		case kind == tracker.KindIssue:
			if r.issues != nil {
				r.issues.Take(tctx, list, leaderHold)
			}
		default:
			r.takeKind(tctx, kind, list, busy)
		}
	}

	t.Phase("take", from)

	from = time.Now()

	if issues {
		r.issues.Warm(tctx)
	}

	t.Phase("warm", from)

	from = time.Now()

	ictx, icancel := r.Bounded(ctx)
	defer icancel()

	if r.issues != nil {
		r.issues.Idle(ictx, nil)
	}

	t.Phase("idle", from)
}

// Recover settles the steps a patrol restart left: a dead one with no result reruns in its round.
func (r *Engine) Recover(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.Settle(ctx, true, r.StepHooks())
	r.EndCut(ctx)
}

// StartTick settles within one item budget; false skips the rest of the tick, no kind ready, which only frees the slots.
func (r *Engine) StartTick(ctx context.Context) (list []tracker.Item, hold map[tracker.Kind]int, held []int64, ok bool) {
	sctx, cancel := context.WithTimeout(ctx, cmp.Or(r.ItemWait, ItemTimeout))
	defer cancel()

	timed := func(name string, run func()) {
		from := time.Now()

		run()
		r.TickPart(name, from)
	}

	timed("settle", func() { r.Settle(sctx, false, r.StepHooks()) })

	if r.parts != nil {
		timed("settleParts", func() { r.parts.Settle(sctx) })
	}

	if r.reviews != nil {
		timed("settleReviews", func() { r.reviews.Settle(sctx) })
	}

	if r.Quieted() {
		timed("quietTick", func() { r.quietTick(sctx) })

		return nil, nil, nil, false
	}

	if issues, tasks := r.IsReady(tracker.KindIssue), r.IsReady(tracker.KindPart); issues || tasks {
		if r.issues != nil {
			timed("clearBuilt", func() { r.issues.ClearBuilt(sctx) })
		}

		timed("releaseDeps", func() { r.ReleaseDeps(sctx) })
	}

	if r.IsReady(tracker.KindPart) && r.parts != nil {
		timed("releaseFeatures", func() { r.ReleaseFeatures(sctx) })
		timed("releaseDeferred", func() { r.ReleaseDeferred(sctx) })
		timed("releaseParts", func() { r.parts.Release(sctx) })
		timed("releaseProposals", func() { r.ReleaseProposals(sctx) })
	}

	var (
		all []tracker.Item
		err error
	)

	timed("list", func() { all, err = r.t.List(sctx, OpenItems()) })

	if err != nil {
		r.Errorf(sctx, "runner-tick", err, "runner: %v", err)

		return nil, nil, nil, false
	}

	list = slices.DeleteFunc(slices.Clone(all), func(i tracker.Item) bool { return !r.IsReady(i.Kind) })

	timed("storeUnticked", func() { r.StoreUnticked(sctx, all, "") })
	timed("restoreNotices", func() { r.RestoreNotices(ctx) })

	hold, held = r.holdSlots(sctx, all, &list)

	if !slices.ContainsFunc(RunKinds(), r.IsReady) {
		r.toldMu.Lock()
		r.Busy, r.Holders, r.SlotWait, r.NextStep, r.FrozenStep = hold, held, map[tracker.Kind][]int64{}, nil, nil
		r.MacWaits = nil
		r.toldMu.Unlock()
		r.StoreSlotWaits(sctx, nil)

		if r.issues != nil {
			r.issues.Idle(sctx, all)
		}

		return nil, nil, nil, false
	}

	r.FrozenNow = map[int64]string{}

	return list, hold, held, true
}

// holdSlots counts the busy slots of the kinds that are not ready, the issues holding theirs named; they stay taken.
// The issue side's tick start drops from list the issues it took out of the tick.
func (r *Engine) holdSlots(ctx context.Context, all []tracker.Item, list *[]tracker.Item) (busy map[tracker.Kind]int, holders []int64) {
	var (
		skip []int64
		used int
	)

	if r.issues != nil {
		skip, used, holders = r.issues.TickStart(ctx, all)
		*list = slices.DeleteFunc(*list, func(i tracker.Item) bool { return slices.Contains(skip, i.ID) })
	}

	busy = r.running(ctx, all)
	if r.issues != nil {
		busy[tracker.KindIssue] = used
	}

	for _, kind := range RunKinds() {
		if r.IsReady(kind) {
			delete(busy, kind)
		}
	}

	return busy, holders
}

// quietTick is a tick a cache clean holds: it advances nothing.
func (r *Engine) quietTick(ctx context.Context) {
	all, err := r.t.List(ctx, OpenItems())
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	r.StoreUnticked(ctx, all, ReasonCacheClean)

	if r.issues != nil {
		r.issues.Idle(ctx, all)
	}
}

// AdvanceAll moves every item in work in the issue side's order and counts per kind the slots held: the issue pool,
// parts and reviews with an agent on them; hold sets the seats of kinds not in list. A step starts only with a slot.
func (r *Engine) AdvanceAll(
	ctx context.Context, list []tracker.Item, hold map[tracker.Kind]int, held []int64,
) (busy map[tracker.Kind]int, leaderHold bool) {
	seats := r.running(ctx, list)
	waiting := map[tracker.Kind][]int64{}
	r.Waiting, r.LimitWait, r.Slotless = map[int64]string{}, map[int64]bool{}, map[int64]bool{}
	r.MacWait = map[int64]string{}

	idle, err := r.t.IdleUnanswered(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)
	}

	r.t.PruneStepMemo(IDsOf(list))

	r.TickSeats = seats
	defer func() { r.TickSeats = nil }()

	ordered, resumed := list, map[int64]bool(nil)
	if r.issues != nil {
		ordered, resumed = r.issues.AdvanceStart(ctx, list, hold, held)
	}

	for k := range ordered {
		i := &ordered[k]

		var kind string

		if i.Kind == tracker.KindIssue && r.issues != nil {
			var skipped bool
			if kind, skipped = r.issues.Advance(ctx, i, ordered, list, leaderHold); skipped {
				continue
			}
		} else {
			if r.PassedOver(ctx, i, idle, nil) {
				continue
			}

			kind = r.AdvanceOne(ctx, i, seats[i.Kind] < r.Limit(i.Kind))
			seats[i.Kind] += Btoi(kind == flow.Launch)
		}

		switch kind {
		case WaitSlot:
			waiting[i.Kind] = append(waiting[i.Kind], i.ID)
		case flow.Leader:
			leaderHold = leaderHold || r.waitsForLeader(ctx, i, resumed)
		}
	}

	var holders []int64

	if r.issues != nil {
		var issueWaits []int64

		seats[tracker.KindIssue], holders, issueWaits = r.issues.AdvanceEnd(ctx, ordered, leaderHold)
		waiting[tracker.KindIssue] = append(waiting[tracker.KindIssue], issueWaits...)
	}

	r.seatFrozen(ordered, seats)
	maps.Copy(seats, hold)

	r.toldMu.Lock()
	r.Busy, r.Holders, r.SlotWait, r.NextStep, r.FrozenStep = maps.Clone(seats), slices.Clone(holders), waiting, r.Waiting, r.FrozenNow
	r.MacWaits = maps.Clone(r.MacWait)
	r.toldMu.Unlock()
	r.StoreSlotWaits(ctx, r.Waiting)

	return seats, leaderHold
}

// RunKinds are the kinds the engine takes and moves.
func RunKinds() []tracker.Kind {
	return []tracker.Kind{tracker.KindIssue, tracker.KindPart, tracker.KindReview}
}

// OpenItems is the filter of the open items of the kinds the engine moves.
func OpenItems() tracker.Filter {
	return tracker.Filter{Kinds: RunKinds(), States: tracker.OpenStates()}
}

// OfKind are the items of list of kind.
func OfKind(list []tracker.Item, kind tracker.Kind) []tracker.Item {
	return slices.DeleteFunc(slices.Clone(list), func(i tracker.Item) bool { return i.Kind != kind })
}

// IDsOf are the ids of list in its order.
func IDsOf(list []tracker.Item) []int64 {
	ids := make([]int64, len(list))
	for k := range list {
		ids[k] = list[k].ID
	}

	return ids
}

// Btoi is 1 for true, 0 for false.
func Btoi(b bool) int {
	if b {
		return 1
	}

	return 0
}

// running counts per kind the items in work with an agent's step or a part's checks step running; on a failed read
// every slot counts as taken.
func (r *Engine) running(ctx context.Context, list []tracker.Item) map[tracker.Kind]int {
	busy := map[tracker.Kind]int{}

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)

		for _, kind := range RunKinds() {
			busy[kind] = r.Limit(kind)
		}

		return busy
	}

	for k := range list {
		i := &list[k]
		inWork := i.State == tracker.StateWorking || i.State == tracker.StateAsking

		if slices.ContainsFunc(open, func(s tracker.Step) bool {
			return s.Item == i.ID && (s.Role != tracker.RolePatrol || i.Kind == tracker.KindPart && s.Step == tracker.StepChecks) &&
				(inWork || tracker.Answering(s.Step))
		}) {
			busy[i.Kind]++
		}
	}

	return busy
}

// seatFrozen keeps a frozen part's or review's slot taken while its next step waits.
func (r *Engine) seatFrozen(list []tracker.Item, seats map[tracker.Kind]int) {
	for id := range r.FrozenNow {
		if k := slices.IndexFunc(list, func(i tracker.Item) bool { return i.ID == id && i.Kind != tracker.KindIssue }); k >= 0 {
			seats[list[k].Kind]++
		}
	}
}

// waitsForLeader says a resumed item waits for its leader while that leader has a run or a queued message.
func (r *Engine) waitsForLeader(ctx context.Context, i *tracker.Item, resumed map[int64]bool) bool {
	return resumed[i.ID] && r.gate.LeaderBusy(ctx, tracker.LeaderOf(i.Kind))
}

// StoreSlotWaits keeps the tick's slot waits in the database, writing them when they differ from the last stored.
func (r *Engine) StoreSlotWaits(ctx context.Context, waits map[int64]string) {
	if r.waitsWrote && maps.Equal(r.waitsKept, waits) {
		return
	}

	if err := r.t.SetSlotWaits(ctx, waits); err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	// a clone: the issue flow's work outside the tick adds to r.Waiting between ticks
	r.waitsKept, r.waitsWrote = maps.Clone(waits), true
}

// Advances says the item gets a move now: an issue in work or landed, a part or review idle with a comment for its leader.
func (r *Engine) Advances(i *tracker.Item, idle []int64) bool {
	switch i.State { //nolint:exhaustive // the rest are settled
	case tracker.StateWorking, tracker.StateAsking:
		return true
	case tracker.StateLanded:
		return i.Kind == tracker.KindIssue
	case tracker.StateNew, tracker.StateWaiting:
		if i.Kind == tracker.KindIssue {
			return false
		}

		r.toldMu.Lock()
		defer r.toldMu.Unlock()

		return slices.Contains(idle, i.ID) || r.told[i.ID] == UserComment
	}

	return false
}

// PassedOver says the tick does not advance the item, keeping why: the reason why gives, else the engine's own.
func (r *Engine) PassedOver(
	ctx context.Context, i *tracker.Item, idle []int64, why func(context.Context, *tracker.Item) string,
) bool {
	if r.Advances(i, idle) && !r.inflight[i.ID] && !r.EndPending(i.ID) {
		return false
	}

	reason := ""
	if why != nil {
		reason = why(ctx, i)
	}

	switch {
	case reason != "":
	case r.inflight[i.ID]:
		reason = ReasonOutsideTick
	case r.EndPending(i.ID):
		reason = ReasonStepEnding
	}

	if reason != "" {
		r.StoreSkipped(ctx, i, reason)
	}

	return true
}

// slowTickAfter is how long a pass may hold mu before it logs where the time went.
const slowTickAfter = time.Second

// SlowMove is how long a take, an advance or a settle of one item, or a part of the start phase, takes to be named in
// a slow tick line.
const SlowMove = 100 * time.Millisecond

// TickTimer times the phases of a pass and the slow moves in them.
type TickTimer struct {
	began  time.Time
	phases []string
	slow   []string
	staged int // stages recorded since the current part or review advance began
}

// Phase records the time since from as the phase name.
func (t *TickTimer) Phase(name string, from time.Time) {
	t.phases = append(t.phases, fmt.Sprintf("%s %s", name, time.Since(from).Round(time.Millisecond)))
}

// BeginTick times the pass that holds mu until EndTick.
func (r *Engine) BeginTick() *TickTimer {
	r.tick = &TickTimer{began: time.Now()}

	return r.tick
}

// EndTick says where a pass that held mu longer than SlowTick, default slowTickAfter, spent it.
func (r *Engine) EndTick(t *TickTimer) {
	r.tick = nil

	limit := cmp.Or(r.SlowTick, slowTickAfter)
	if total := time.Since(t.began); total >= limit {
		line := fmt.Sprintf("slow tick: %s under the runner lock; %s", total.Round(time.Millisecond), strings.Join(t.phases, ", "))
		if len(t.slow) > 0 {
			line += "; slow: " + strings.Join(t.slow, ", ")
		}

		r.WarnfFor("runner-slow-tick", 0, "", "%s", line)
	}
}

// Ticking says a pass holds mu.
func (r *Engine) Ticking() bool { return r.tick != nil }

// TickMove records in the pass a take, advance or settle of an item that took SlowMove or more; none outside a pass.
func (r *Engine) TickMove(what string, kind tracker.Kind, id int64, from time.Time) {
	if r.tick == nil {
		return
	}

	if d := time.Since(from); d >= SlowMove {
		r.tick.slow = append(r.tick.slow, fmt.Sprintf("%s %s #%d %s", what, kind, id, d.Round(time.Millisecond)))

		if what == "advance" && kind != tracker.KindIssue && d >= slowTickAfter && r.tick.staged == 0 {
			r.tick.slow = append(r.tick.slow, "stage unnamed")
		}
	}
}

// tickStaged restarts the count of stages the current part or review advance records.
func (r *Engine) tickStaged() {
	if r.tick != nil {
		r.tick.staged = 0
	}
}

// TickStage records in the pass a stage of an advance that took SlowMove or more; none outside a pass.
func (r *Engine) TickStage(name string, from time.Time) {
	if r.tick == nil {
		return
	}

	if d := time.Since(from); d >= SlowMove {
		r.tick.staged++
		r.tick.slow = append(r.tick.slow, fmt.Sprintf("stage %s %s", name, d.Round(time.Millisecond)))
	}
}

// TickPart records in the pass a part of the start phase that took SlowMove or more; none outside a pass.
func (r *Engine) TickPart(name string, from time.Time) {
	if r.tick == nil {
		return
	}

	if d := time.Since(from); d >= SlowMove {
		r.tick.slow = append(r.tick.slow, fmt.Sprintf("start %s %s", name, d.Round(time.Millisecond)))
	}
}

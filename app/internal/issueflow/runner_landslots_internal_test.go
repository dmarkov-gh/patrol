package issueflow

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/queue"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// landAskedBesideBusy runs an issue with a protected file to its Land ask, then fills the one issue slot with another
// issue's running coder; it returns the asking issue, the busy one and the ask.
func landAskedBesideBusy(t *testing.T) (r *Runner, root string, id, busy, ask int64) {
	t.Helper()

	r, f, root := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "agent rule"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed(".claude/agents/coder.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Tell the coder its worktree"},
			func() { proposeLane(t, r, id, ".claude/agents/coder.md", "rule\n") }
	}

	ticks(t, r, 8)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 || stateOf(t, r, id) != tracker.StateAsking {
		t.Fatalf("asks %v %v, want the Land ask", asks, err)
	}

	r.Running().Slots[tracker.KindIssue] = 1
	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})

	busy = groomedIssue(t, r)
	b, err := r.t.Get(ctx, busy)
	noErr(t, err)
	noErr(t, r.Take(ctx, &b))
	ticks(t, r, 1)

	if n := strings.Count(strings.Join(f.ran, " "), "coder"); n != 2 {
		t.Fatalf("ran %v, want the busy issue's coder running", f.ran)
	}

	return r, root, id, busy, asks[0].ID
}

func TestLandTakesNoSeat(t *testing.T) {
	t.Parallel()

	r, root, id, busy, ask := landAskedBesideBusy(t)
	ctx := t.Context()

	var seen [][]int64

	stub(r).landCheck = func(cctx context.Context, _ int64, _ string) error {
		list, err := r.t.List(cctx, openItems())
		noErr(t, err)

		seen = append(seen, r.workingIDs(cctx, list))

		return nil
	}

	_, err := r.t.Answer(ctx, ask, "Land", "")
	noErr(t, err)

	if i, gerr := r.t.Get(ctx, id); gerr != nil || i.State != tracker.StateWorking || i.Waiting != (tracker.Waiting{}) {
		t.Fatalf("answered #%d: %+v %v, want working at once", id, i, gerr)
	}

	ticks(t, r, 2)

	if got := git(t, root, "show", "main:.claude/agents/coder.md"); got != "rule" || stateOf(t, r, id) != tracker.StateDone {
		t.Fatalf("main %q, #%d %s; want it landed with the slot full", got, id, stateOf(t, r, id))
	}

	if len(seen) == 0 || slices.ContainsFunc(seen, func(ids []int64) bool { return !slices.Equal(ids, []int64{busy}) }) {
		t.Fatalf("issues holding a slot during the land %v, want only #%d", seen, busy)
	}
}

func TestLandStaleChecksWaitsForSeat(t *testing.T) {
	t.Parallel()

	r, _, id, busy, ask := landAskedBesideBusy(t)
	ctx := t.Context()

	var seen [][]int64

	r.checks.Exec = func(cctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		list, err := r.t.List(cctx, openItems())
		noErr(t, err)

		seen = append(seen, r.workingIDs(cctx, list))

		return 0, nil
	}

	_, err := r.t.Answer(ctx, ask, "Land", "")
	noErr(t, err)
	unqueue(t, r, id) // the land path's checks take no slot

	ticks(t, r, 2)

	wantSlotsWithin(t, r)

	if _, _, waiting := r.Slots(tracker.KindIssue); len(seen) != 0 || r.NextSteps()[id] != tracker.StepChecks ||
		!slices.Contains(waiting, id) {
		t.Fatalf("checks ran %v, next %v, waiting %v; want #%d's rerun waiting with no step open", seen, r.NextSteps(), waiting, id)
	}

	queued := groomedIssue(t, r)

	noErr(t, r.t.SetState(ctx, busy, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	ticks(t, r, 1)

	if len(seen) != 1 || !slices.Contains(seen[0], id) || stateOf(t, r, queued) != tracker.StateGroomed {
		t.Fatalf("holders during the checks %v, #%d %s; want #%d's rerun in the freed slot before the pick",
			seen, queued, stateOf(t, r, queued), id)
	}

	ticks(t, r, 1)

	steps, err := r.t.Steps(ctx, id, 0)
	noErr(t, err)

	checks := slices.DeleteFunc(steps, func(s tracker.Step) bool {
		return s.Step != tracker.StepChecks || s.Result != tracker.ResPassed || s.Output.Quick
	})
	if len(checks) != 1 || stateOf(t, r, id) == tracker.StateDone {
		t.Fatalf("passed checks %d, #%d %s; want one full run and the land held for its approval", len(checks), id, stateOf(t, r, id))
	}
}

// landMovedBesideBusy answers Land on an issue beside another issue's running coder in the one slot, after main moved a
// build file, so the land rebases and its checks rerun.
func landMovedBesideBusy(t *testing.T) (r *Runner, root string, id, busy int64, seen *landSeen) {
	t.Helper()

	r, root, id, busy, ask := landAskedBesideBusy(t)
	ctx := t.Context()

	got := &landSeen{}

	r.checks.Exec = func(cctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		list, err := r.t.List(cctx, openItems())
		noErr(t, err)

		got.holders = append(got.holders, r.workingIDs(cctx, list))

		r.mu.Lock()
		got.inWork = append(got.inWork, r.issuesInWork(cctx, list))
		r.mu.Unlock()

		return 0, nil
	}

	_, err := r.t.Answer(ctx, ask, "Land", "")
	noErr(t, err)

	put(t, filepath.Join(root, "Makefile"), "other:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "user commit")

	return r, root, id, busy, got
}

// landSeen is what each check command of a land's rerun saw: the issues holding a slot and the count of issues in work.
type landSeen struct {
	holders [][]int64
	inWork  []int
}

// wantSlotsWithin fails when the issue pool counts more busy slots or holders than its limit.
func wantSlotsWithin(t *testing.T, r *Runner) {
	t.Helper()

	if limit, busy, _ := r.Slots(tracker.KindIssue); busy > limit || len(r.SlotHolders()) > busy {
		t.Fatalf("issue slots %d/%d, holders %v; want busy within the limit", busy, limit, r.SlotHolders())
	}
}

func TestLandRecheckHoldsSlot(t *testing.T) {
	t.Parallel()

	t.Run("in a slot", landRecheckInSlot)
	t.Run("outside the limits", landRecheckOutside)
}

func landRecheckOutside(t *testing.T) {
	t.Parallel()

	r, root, id, busy, seen := landMovedBesideBusy(t)

	for range 3 {
		ticks(t, r, 1)
		wantSlotsWithin(t, r)
	}

	if len(seen.holders) == 0 || slices.ContainsFunc(seen.holders, func(ids []int64) bool { return !slices.Equal(ids, []int64{busy}) }) {
		t.Fatalf("issues holding a slot during the rerun %v, want only the busy #%d beside #%d", seen.holders, busy, id)
	}

	if !slices.Equal(slices.Compact(seen.inWork), []int{1}) {
		t.Fatalf("issues in work during the rerun of #%d %v, want the busy #%d alone", id, seen.inWork, busy)
	}

	if got := git(t, root, "show", "main:.claude/agents/coder.md"); got != "rule" || stateOf(t, r, id) != tracker.StateDone {
		t.Fatalf("main %q, #%d %s; want it landed after the rerun", got, id, stateOf(t, r, id))
	}

	if stateOf(t, r, busy) != tracker.StateWorking {
		t.Fatalf("busy #%d %s, want it working through the land", busy, stateOf(t, r, busy))
	}
}

// wantRerunSeen fails unless every check of the rerun saw id holding a slot and counted in work.
func wantRerunSeen(t *testing.T, seen *landSeen, id int64) {
	t.Helper()

	if len(seen.holders) == 0 || slices.ContainsFunc(seen.holders, func(ids []int64) bool { return !slices.Contains(ids, id) }) {
		t.Fatalf("issues holding a slot during the rerun %v, want #%d among them", seen.holders, id)
	}

	if !slices.Equal(slices.Compact(seen.inWork), []int{1}) {
		t.Fatalf("issues in work during the rerun %v, want the rerun counted", seen.inWork)
	}
}

func landRecheckInSlot(t *testing.T) {
	t.Parallel()

	r, root, id, busy, seen := landMovedBesideBusy(t)
	ctx := t.Context()
	r.Levels().Steps[queue.StepLand] = queue.Step{}

	for range 3 {
		ticks(t, r, 1)
		wantSlotsWithin(t, r)
	}

	if len(seen.holders) != 0 || r.NextSteps()[id] != tracker.StepChecks || !r.land.OnPath(id) {
		t.Fatalf("checks ran %v, next %v, on the land path %t; want the rerun on the moved main waiting for the busy slot",
			seen.holders, r.NextSteps(), r.land.OnPath(id))
	}

	noErr(t, r.t.SetState(ctx, busy, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	for range 3 {
		ticks(t, r, 1)
		wantSlotsWithin(t, r)
	}

	wantRerunSeen(t, seen, id)

	if got := git(t, root, "show", "main:.claude/agents/coder.md"); got != "rule" || stateOf(t, r, id) != tracker.StateDone {
		t.Fatalf("main %q, #%d %s; want it landed after the rerun", got, id, stateOf(t, r, id))
	}
}

func TestOneLandPathAtATime(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	first, second := takeLane(t, r), takeLane(t, r)
	commitLane(t, r, second, "docs/two.md")

	in := func(id int64) *flow.Input {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		return &flow.Input{Item: i}
	}

	r.land.Hold(first)

	if kind := landAwayOf(ctx, r, in(second), &flow.Decision{Kind: flow.Land}); kind != flow.Hold || r.landing[second] {
		t.Fatalf("second land %q, landing %t; want it held while #%d is on the land path", kind, r.landing[second], first)
	}

	r.land.Keep(in(first), &flow.Decision{Kind: flow.Launch, Step: tracker.StepCode})

	var during bool

	stub(r).landCheck = func(context.Context, int64, string) error {
		during = r.land.Queued(first)

		return nil
	}

	if kind := landAwayOf(ctx, r, withChecks(t, r, in(second)), &flow.Decision{Kind: flow.Land}); kind != flow.Land {
		t.Fatalf("second land %q once #%d left the land path, want it landing", kind, first)
	}

	r.flights.Wait()

	if !during || r.land.Queued(first) || stateOf(t, r, second) != tracker.StateDone {
		t.Fatalf("first held during the land %t, after %t, #%d %s; want the ticket held until #%d landed",
			during, r.land.Queued(first), second, stateOf(t, r, second), second)
	}

	if got := git(t, root, "show", "main:docs/two.md"); got != "docs/two.md" {
		t.Fatalf("main docs/two.md %q", got)
	}
}

// slotOrder is one issue slot held by a running coder and, waiting for it, an issue on the land path, an issue in work
// back from a hold, a new issue, a groomed one and main's warm run.
type slotOrder struct {
	r                               *Runner
	f                               *fakeSessions
	busy, land, back, fresh, queued int64
}

func slotOrderRunner(t *testing.T) *slotOrder {
	t.Helper()

	r, f, ids := liveRunner(t, 1, 1)
	o := &slotOrder{r: r, f: f, busy: ids[0]}
	f.answers[tracker.RoleLead] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	ticks(t, r, 2)

	if got := launchedFor(f, o.busy); !slices.Equal(got, []string{tracker.RoleCoder}) {
		t.Fatalf("busy #%d launched %v, want its coder", o.busy, got)
	}

	o.land, o.back = takeLane(t, r), takeLane(t, r)

	r.toldMu.Lock()
	r.land.Seam().Path[o.land], r.unseated[o.land], r.unseated[o.back] = true, true, true
	r.toldMu.Unlock()

	o.fresh, o.queued = fileIssue(t, r), groomedIssue(t, r)

	put(t, filepath.Join(r.paths.Root, "Makefile"), "check-app:\n")
	r.checks.QueueWarm(false)

	return o
}

func TestFreeSlotOrder(t *testing.T) {
	t.Parallel()

	o := slotOrderRunner(t)
	r, f, busy, lander, back, fresh, queued := o.r, o.f, o.busy, o.land, o.back, o.fresh, o.queued
	ctx := t.Context()

	next := func(closed int64, want string) {
		t.Helper()

		noErr(t, r.t.SetState(ctx, closed, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
		ticks(t, r, 1)
		wantSlotsWithin(t, r)

		got := map[string]bool{"land": len(launchedFor(f, lander)) > 0, "back": len(launchedFor(f, back)) > 0}
		order := []string{"land", "back"}
		at := slices.Index(order, want)

		for k, step := range order {
			if got[step] != (k <= at) {
				t.Fatalf("after #%d freed its slot: %v; want the slot to go to %s", closed, got, want)
			}
		}
	}

	ticks(t, r, 1)

	if len(launchedFor(f, lander)) != 0 || len(launchedFor(f, back)) != 0 {
		t.Fatal("a step that takes a slot started while the one slot was busy")
	}

	if triageOf(t, r, fresh) == "" || r.checks.Due() || stateOf(t, r, queued) != tracker.StateGroomed {
		t.Fatalf("triage %q, warm due %v, #%d %s; want the triage and the warm run outside the slot and no take into the busy one",
			triageOf(t, r, fresh), r.checks.Due(), queued, stateOf(t, r, queued))
	}

	next(busy, "land")
	next(lander, "back")
}

func TestBusyNeverExceedsParallel(t *testing.T) {
	t.Parallel()

	r, f, _ := liveRunner(t, 2, 3)
	ctx := t.Context()
	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	for range 2 {
		fileIssue(t, r)
	}

	put(t, filepath.Join(r.paths.Root, "Makefile"), "check-app:\n")
	r.checks.QueueWarm(false)

	for tick := range 10 {
		ticks(t, r, 1)
		wantSlotsWithin(t, r)

		open, err := r.t.OpenSteps(ctx)
		noErr(t, err)

		list, err := r.t.List(ctx, openItems())
		noErr(t, err)

		running := 0

		for k := range list {
			if list[k].Kind == tracker.KindIssue && slices.ContainsFunc(open, func(s tracker.Step) bool {
				return s.Item == list[k].ID && r.lvl().TakesSlot(s.Step)
			}) {
				running++
			}
		}

		if running > 2 {
			t.Fatalf("tick %d: %d issues run a step that takes a slot, want at most 2", tick, running)
		}

		if holders := r.SlotHolders(); len(holders) > 0 && tick%2 == 1 {
			noErr(t, r.t.SetState(ctx, holders[0], tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
		}
	}
}

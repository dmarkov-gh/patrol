package issueflow

import (
	"cmp"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/flow"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

func TestPartFollowsTaskRun(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		run   tracker.Run
		state tracker.State
	}{
		"auto":  {tracker.RunAuto, tracker.StateNew},
		"start": {tracker.RunStart, tracker.StateWorking},
		"stop":  {tracker.RunStop, tracker.StateNew},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			partRepos(t, r)

			f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})
			f.answers[tracker.RoleReviewer] = ans(tracker.ResClean, &tracker.Output{Report: "clean"})
			r.Running().Slots = map[tracker.Kind]int{tracker.KindPart: 2}

			on := true

			freezeWhen(r, &on)

			stub(r).taskRun = func(context.Context, string) tracker.Run { return tc.run }

			i := filePart(t, r, "x", tracker.SizeS)
			ticks(t, r, 3)

			if got, err := r.t.Get(t.Context(), i.ID); err != nil || got.State != tc.state {
				t.Errorf("part %s (%v) under a paused intake and run %q, want %s", got.State, err, tc.run, tc.state)
			}
		})
	}
}

// A retry is the user's own start of that step: it runs once on a stopped item, which then holds again.
func TestSkipRetryIgnoreRun(t *testing.T) {
	t.Parallel()

	for name, setup := range map[string]func(*testing.T) (*Runner, *fakeSessions, int64, *bool){"issue": frozenIssue, "part": frozenPart} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, id, on := setup(t)

			setRun(t, r, id, tracker.RunStop)

			*on = false

			ticks(t, r, 4)

			held := len(allSteps(t, r, id))

			if name == "issue" {
				noErr(t, r.RetryIssue(t.Context(), id, tracker.StepCode, ""))
			} else {
				noErr(t, r.RetryItem(t.Context(), id, tracker.KindPart, tracker.StepCode, ""))
			}

			ticks(t, r, 4)

			again := len(allSteps(t, r, id))
			if again <= held {
				t.Fatalf("steps %d after a retry of a stopped item, want the code step rerun past %d", again, held)
			}

			ticks(t, r, 4)

			if got := len(allSteps(t, r, id)); got != again || r.Frozen()[id] == "" {
				t.Errorf("steps %d (was %d), frozen %v, want the stopped item held after the retried step", got, again, r.Frozen())
			}
		})
	}
}

// A grooming new issue and one on the land path with no step open hold no slot, and the count is the busy one.
func TestSlotHoldersAreWorkingIssues(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 3, 2)
	ctx := t.Context()

	ticks(t, r, 3)

	grooming := fileIssue(t, r)
	landing := ids[1]

	ticks(t, r, 1)

	_, busy, _ := r.Slots(tracker.KindIssue)
	if got := r.SlotHolders(); slices.Contains(got, grooming) || len(got) != busy || busy != 2 {
		t.Fatalf("holders %v, busy %d; want the two coders, not the grooming #%d", got, busy, grooming)
	}

	endOpenSteps(t, r, landing)

	r.toldMu.Lock()
	r.land.Seam().Path[landing] = true
	r.toldMu.Unlock()

	list, err := r.t.List(ctx, openItems())
	noErr(t, err)

	if p := r.slotHolders(ctx, list); !slices.Contains(p.ids, ids[0]) || slices.Contains(p.ids, grooming) ||
		slices.Contains(p.ids, landing) || p.used != len(p.ids) {
		t.Fatalf("holders %v, busy %d; want #%d, not the grooming #%d or the landing #%d", p.ids, p.used, ids[0], grooming, landing)
	}

	endOpenSteps(t, r, ids[0])

	if between := r.workingIDs(ctx, list); !slices.Contains(between, ids[0]) {
		t.Errorf("holders %v between two steps, want #%d kept", between, ids[0])
	}
}

// breakageIssue is a groomed issue its triage accepted as a breakage.
func breakageIssue(t *testing.T, r *Runner) int64 {
	t.Helper()

	ctx := t.Context()
	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "reload fails"})
	noErr(t, err)

	st, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{Model: "sonnet"})
	noErr(t, err)

	end := &tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Report: "take it", Level: "breakage"}}
	_, err = r.t.EndStep(ctx, st.ID, end)
	noErr(t, err)
	noErr(t, r.applyTriage(ctx, &st, end))
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, groomed("docs/c.md").Groom))

	return id
}

// landedBreakage runs a breakage to its land with the reload toggle off; built answers Built, reloads gathers MainChanged's flag.
func landedBreakage(t *testing.T) (r *Runner, f *fakeSessions, id int64, built *atomic.Bool, reloads *[]bool) {
	t.Helper()

	r, f, _ = newRunner(t)
	id = breakageIssue(t, r)
	built, reloads = &atomic.Bool{}, &[]bool{}

	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix the reload"}, func() { put(t, filepath.Join(r.Worktree(id), "docs", "c.md"), "c\n") }
	}
	stub(r).mainChanged = func(_ context.Context, issue int64, _ []string, reload bool) {
		if issue == id {
			*reloads = append(*reloads, reload)
		}
	}
	stub(r).builtFn = func(context.Context, *tracker.Item) bool { return built.Load() }

	ticks(t, r, 8)

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateLanded || i.SHA == "" {
		t.Fatalf("breakage #%d after its land: %+v %v, want landed", id, i, err)
	}

	requireLaneGone(t, r, id)

	return r, f, id, built, reloads
}

func TestBreakageLandReloadDone(t *testing.T) {
	t.Parallel()

	r, _, id, built, reloads := landedBreakage(t)

	if !slices.Equal(*reloads, []bool{true}) {
		t.Fatalf("MainChanged reload flags %v, want one true with the toggle off", *reloads)
	}

	ticks(t, r, 2)
	wantState(t, r, id, tracker.StateLanded)

	built.Store(true)
	ticks(t, r, 1)
	wantState(t, r, id, tracker.StateDone)
}

func TestBreakageReloadFailedBackToSteward(t *testing.T) {
	t.Parallel()

	r, f, id, _, _ := landedBreakage(t)
	ctx := t.Context()

	var told []string

	stub(r).tell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	other := queuedIssue(t, r, "landed plain")
	noErr(t, r.t.SetState(ctx, other, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, other, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))

	before, err := r.t.Get(ctx, id)
	noErr(t, err)

	r.ReloadFailed(ctx, "go: build failed: undefined: x")

	i, err := r.t.Get(ctx, id)
	if err != nil || i.State != tracker.StateWorking || i.Attempt != before.Attempt {
		t.Fatalf("breakage after the failed reload: %+v %v, want working in attempt %d", i, err, before.Attempt)
	}

	wantState(t, r, other, tracker.StateLanded)

	if _, serr := os.Stat(filepath.Join(r.Worktree(id), ".git")); serr != nil {
		t.Fatalf("no worktree from main after the failed reload: %v", serr)
	}

	ran := len(f.ran)

	ticks(t, r, 2)

	if len(f.ran) != ran || !slices.ContainsFunc(told, func(s string) bool {
		return strings.Contains(s, flow.ReasonBuildFailed+"go: build failed: undefined: x")
	}) {
		t.Fatalf("ran %v, told %q; want no step and the steward told the build error", f.ran[ran:], told)
	}

	noErr(t, r.t.MarkRetried(ctx, id, tracker.RoleSteward, tracker.StepCode))
	ticks(t, r, 1)

	if !slices.Contains(f.ran[ran:], tracker.RoleCoder) {
		t.Fatalf("ran %v after retry code, want the coder", f.ran[ran:])
	}
}

// fullPoolBreakage fills two slots with the running steps of #2, high, then #1, then files a breakage left groomed.
func fullPoolBreakage(t *testing.T) (r *Runner, ids []int64, b int64) {
	t.Helper()

	r, f, ids := liveRunner(t, 2, 3)
	noErr(t, r.t.SetLevel(t.Context(), ids[1], tracker.AuthorUser, "high", ""))
	ticks(t, r, 3)

	if open, err := r.t.OpenSteps(t.Context()); err != nil || len(open) != 2 || !slices.Equal(workingIDs(t, r, ids), ids[:2]) {
		t.Fatalf("open steps %v (%v), want one of #%d and #%d", open, err, ids[0], ids[1])
	}

	b = breakageIssue(t, r)
	ticks(t, r, 2)

	if got := stateOf(t, r, b); got != tracker.StateGroomed || len(launchedFor(f, b)) != 0 {
		t.Fatalf("breakage #%d is %s, launched %v while both steps run; want it left groomed", b, got, launchedFor(f, b))
	}

	return r, ids, b
}

func TestBreakageTakesSlotAfterStepEnd(t *testing.T) {
	t.Parallel()

	r, ids, b := fullPoolBreakage(t)
	ctx := t.Context()
	first, last := ids[1], ids[0]

	if held, out := slotMarks(r, ids); len(held)+len(out) != 0 {
		t.Fatalf("breakage-held %v, unseated %v while every step runs; want none", held, out)
	}

	steps := len(allSteps(t, r, last))
	endOpenSteps(t, r, first)
	endOpenSteps(t, r, last)
	unqueue(t, r, first, last) // queued checks would be barred as a land
	ticks(t, r, 1)

	wantState(t, r, b, tracker.StateWorking)

	if got := len(allSteps(t, r, last)); got != steps || r.Frozen()[last] == "" {
		t.Fatalf("#%d, taken last, has %d steps (was %d), frozen %v; want it held at its step end", last, got, steps, r.Frozen())
	}

	if held, _ := slotMarks(r, []int64{first}); len(held) != 0 || r.Frozen()[first] != "" {
		t.Errorf("#%d, taken first, breakage-held %v, frozen %v; want it to go on", first, held, r.Frozen())
	}

	ticks(t, r, 1)

	if got := len(allSteps(t, r, b)); got == 0 {
		t.Fatalf("breakage #%d has %d steps after both steps ended, want its step in the freed slot", b, got)
	}

	if got := stateOf(t, r, ids[2]); got != tracker.StateGroomed {
		t.Errorf("#%d is %s, want groomed behind the breakage", ids[2], got)
	}

	endOpenSteps(t, r, b)
	noErr(t, r.t.SetState(ctx, b, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))
	ticks(t, r, 2)

	if got := len(allSteps(t, r, last)); got <= steps || r.Frozen()[last] != "" {
		t.Errorf("held #%d has %d steps (was %d), frozen %v; want its next step started once the breakage landed",
			last, got, steps, r.Frozen())
	}
}

// slotMarks are the issues of ids held for a breakage and those marked holding no slot.
func slotMarks(r *Runner, ids []int64) (held, unseated []int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	for _, id := range ids {
		if r.breakHeld[id] {
			held = append(held, id)
		}

		if r.unseated[id] {
			unseated = append(unseated, id)
		}
	}

	return held, unseated
}

func TestBreakageHoldsOtherTakeAndLand(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 3, 1)
	ctx := t.Context()
	b := breakageIssue(t, r)

	ticks(t, r, 3)

	if got := stateOf(t, r, b); got != tracker.StateWorking {
		t.Fatalf("breakage #%d is %s, want working", b, got)
	}

	if got := stateOf(t, r, ids[0]); got != tracker.StateGroomed {
		t.Fatalf("#%d is %s with a free slot while the breakage is open, want groomed", ids[0], got)
	}

	other, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	breakage, err := r.t.Get(ctx, b)
	noErr(t, err)

	held, own := landFinal(t, r, &other), landFinal(t, r, &breakage)
	if held.Move.Kind != "" || !strings.Contains(held.Reason, "held for the breakage #"+strconv.FormatInt(b, 10)) ||
		own.Move.Kind != flow.Land {
		t.Errorf("land of #%d %+v, of the breakage #%d %+v; want only the other issue's land held", ids[0], held, b, own)
	}
}

// landFinal is the final decision of a land of the item.
func landFinal(t *testing.T, r *Runner, i *tracker.Item) flow.Final {
	t.Helper()

	in, err := r.Input(t.Context(), i)
	noErr(t, err)

	return r.final(t.Context(), in, &flow.Decision{Kind: flow.Land}, true)
}

// heldFor is r.HeldFor over the open items now.
func heldFor(t *testing.T, r *Runner) map[int64][]int64 {
	t.Helper()

	list, err := r.t.List(t.Context(), openItems())
	noErr(t, err)

	return r.HeldFor(list)
}

func TestBreakageHeldFor(t *testing.T) {
	t.Parallel()

	t.Run("held", func(t *testing.T) {
		t.Parallel()

		r, ids, b := fullPoolBreakage(t)
		want := []int64{b}

		if got := heldFor(t, r); !slices.Equal(got[ids[2]], want) || got[ids[1]] != nil || got[b] != nil {
			t.Fatalf("held for %v while #%d steps, want only the groomed #%d held for #%d", got, ids[1], ids[2], b)
		}

		endOpenSteps(t, r, ids[1])
		ticks(t, r, 2)

		if got := heldFor(t, r); !slices.Equal(got[ids[1]], want) {
			t.Fatalf("held for %v once #%d froze, want it held for #%d", got, ids[1], b)
		}

		endOpenSteps(t, r, b)
		noErr(t, r.t.SetState(t.Context(), b, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))
		ticks(t, r, 2)

		if got := heldFor(t, r); len(got) != 0 {
			t.Errorf("held for %v after the breakage landed, want none", got)
		}
	})

	t.Run("admitted", func(t *testing.T) {
		t.Parallel()

		r, _, ids := liveRunner(t, 3, 4)
		ctx := t.Context()
		dep, stopped, waiter, barred := ids[0], ids[1], ids[2], ids[3]
		b := breakageIssue(t, r)
		fix := queuedIssue(t, r, "main fix", "TestEarly")

		noErr(t, r.t.SetState(ctx, b, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitDep, Ref: "#" + strconv.FormatInt(dep, 10)}))
		setRun(t, r, stopped, tracker.RunStop)
		noErr(t, r.t.SetState(ctx, waiter, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitSlot}))

		list, err := r.t.List(ctx, openItems())
		noErr(t, err)
		r.readBreakage(ctx, list)
		r.holdForMain(b, true)

		got := r.HeldFor(list)
		if want := map[int64][]int64{waiter: {b}, barred: {b}}; !maps.EqualFunc(got, want, slices.Equal) {
			t.Errorf("held for %v, want the slot waiter #%d and the groomed #%d alone; not the breakage #%d, its dep #%d, "+
				"the main fix #%d or the stopped #%d", got, waiter, barred, b, dep, fix, stopped)
		}
	})
}

// A breakage waiting on a dep lets that dep be taken and land; another issue stays groomed.
func TestBreakageAdmitsItsDep(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 3, 2)
	ctx := t.Context()
	dep, other := ids[0], ids[1]
	b := breakageIssue(t, r)

	noErr(t, r.t.SetState(ctx, b, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitDep, Ref: "#" + strconv.FormatInt(dep, 10)}))
	ticks(t, r, 3)

	if got := stateOf(t, r, dep); got != tracker.StateWorking {
		t.Fatalf("dep #%d of the waiting breakage is %s, want working", dep, got)
	}

	if got := stateOf(t, r, other); got != tracker.StateGroomed {
		t.Fatalf("#%d is %s while the breakage is open, want groomed", other, got)
	}

	i, err := r.t.Get(ctx, dep)
	noErr(t, err)

	if f := landFinal(t, r, &i); f.Move.Kind != flow.Land {
		t.Errorf("the land of dep #%d is %+v, want it to go on", dep, f)
	}
}

// While main is red under an open breakage, the intake still admits the main fix.
func TestBreakageAdmitsMainFix(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 3, 1)
	ctx := t.Context()
	b := breakageIssue(t, r)
	fix := queuedIssue(t, r, mainRedTitle+"TestEarly", "TestEarly")
	noErr(t, r.t.SetTitle(ctx, fix, tracker.RoleSteward, "Repair main"))

	ticks(t, r, 1)
	r.holdForMain(b, true)

	for id, want := range map[int64]bool{fix: true, ids[0]: false} {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		if got := r.intakeMay(&i); got != want {
			t.Errorf("intake may take #%d %q: %v, want %v", id, i.Title, got, want)
		}
	}
}

// While main is red, the intake admits the dep an open main fix waits on, and no other groomed issue.
func TestMainRedAdmitsFixDep(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 1, 3)
	ctx := t.Context()
	dep, other := ids[1], ids[2]
	fix := queuedIssue(t, r, mainRedTitle+"TestEarly", "TestEarly")

	noErr(t, r.t.SetState(ctx, fix, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitDep, Ref: "#" + strconv.FormatInt(dep, 10)}))
	ticks(t, r, 1)
	r.holdForMain(other, true)

	for id, want := range map[int64]bool{dep: true, other: false} {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		if got := r.intakeMay(&i); got != want {
			t.Errorf("intake may take #%d: %v, want %v", id, got, want)
		}
	}

	i, err := r.t.Get(ctx, dep)
	noErr(t, err)

	r.toldMu.Lock()
	urgent := r.urgent(&i)
	r.toldMu.Unlock()

	if !urgent {
		t.Errorf("dep #%d of the main fix is not urgent", dep)
	}
}

// endOpenSteps ends the item's open steps done.
func endOpenSteps(t *testing.T, r *Runner, id int64) {
	t.Helper()

	open, err := r.t.OpenSteps(t.Context())
	noErr(t, err)

	for k := range open {
		if open[k].Item == id {
			_, err = r.t.EndStep(t.Context(), open[k].ID, &tracker.End{Result: tracker.ResDone})
			noErr(t, err)
		}
	}
}

func stoppedIssueFreesSlot(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := queuedIssue(t, r, "busy")

	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	st := openStepOf(t, r, id, tracker.StepCode, tracker.RoleCoder)
	noErr(t, r.SetRun(ctx, id, tracker.RunStop))

	inWork := func() int {
		list, err := r.t.List(ctx, openItems())
		noErr(t, err)

		return r.issuesInWork(ctx, list)
	}

	if got := inWork(); got != 1 {
		t.Fatalf("a stopped issue with its step running holds %d slots, want 1", got)
	}

	_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone})
	noErr(t, err)

	if got := inWork(); got != 0 {
		t.Errorf("a stopped issue with no step running holds %d slots, want 0", got)
	}
}

func groomedStopStaysOut(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := queuedIssue(t, r, "queued")

	noErr(t, r.StopIssue(t.Context(), id, ""))
	ticks(t, r, 4)
	wantState(t, r, id, tracker.StateGroomed)
}

// Under an off intake with every slot kept by an issue frozen between steps, the user's Start on a groomed issue takes
// the slot of the one taken last.
func TestStartedGroomedTakesFrozenSlot(t *testing.T) {
	t.Parallel()

	r, f, ids := liveRunner(t, 2, 3)
	ctx := t.Context()
	first, last, started := ids[0], ids[1], ids[2]

	ticks(t, r, 3)

	off := func(context.Context, tracker.Kind) bool { return true }
	stub(r).paused, stub(r).frozenFn = off, off

	endOpenSteps(t, r, first)
	endOpenSteps(t, r, last)
	ticks(t, r, 2)

	if got := r.SlotHolders(); !slices.Equal(slices.Sorted(slices.Values(got)), []int64{first, last}) {
		t.Fatalf("holders %v under an off intake, want the frozen #%d and #%d", got, first, last)
	}

	noErr(t, r.SetRun(ctx, started, tracker.RunStart))
	ticks(t, r, 3)

	if got := stateOf(t, r, started); got != tracker.StateWorking || len(launchedFor(f, started)) == 0 {
		t.Fatalf("started #%d is %s, launched %v; want its step in a slot", started, got, launchedFor(f, started))
	}

	if got := r.SlotHolders(); !slices.Contains(got, first) || slices.Contains(got, last) {
		t.Errorf("holders %v, want #%d, taken first, kept and #%d, taken last, out", got, first, last)
	}
}

// A started groomed issue told to its leader keeps neither a later started one from the take nor the free slots from a
// waiting step; alone, patrol takes it.
func TestStartedGroomedPassesToldOne(t *testing.T) {
	t.Parallel()

	for name, other := range map[string]bool{"another waits": true, "alone": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := liveRunner(t, 3, 0)
			waiting := findingsLane(t, r)
			unseat(r, waiting)

			told, next := startedIssue(t, r), int64(0)
			if other {
				next = startedIssue(t, r)
			}

			r.toldMu.Lock()
			r.told[told] = "handed over before its regroom"
			r.toldMu.Unlock()

			ticks(t, r, 3)

			want := cmp.Or(next, told)
			if got := stateOf(t, r, want); got != tracker.StateWorking || len(launchedFor(f, want)) == 0 {
				t.Fatalf("started #%d is %s, launched %v; want it taken", want, got, launchedFor(f, want))
			}

			if got := launchedFor(f, waiting); !slices.Contains(got, tracker.RoleCoder) {
				t.Errorf("launched %v for #%d, want its waiting step in a free slot", got, waiting)
			}
		})
	}
}

// A taker whose take keeps failing holds neither the free slots from a waiting step nor the next taker from the take;
// patrol retries it after a pause that doubles.
func TestFailingTakeKeepsNoSlot(t *testing.T) {
	t.Parallel()

	for name, taker := range map[string]func(*testing.T, *Runner) int64{
		"level next": func(t *testing.T, r *Runner) int64 {
			t.Helper()

			id := groomedIssue(t, r)
			noErr(t, r.t.SetLevel(t.Context(), id, tracker.AuthorUser, "next", ""))

			return id
		},
		"user-started": startedIssue,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := liveRunner(t, 3, 0)

			var passed atomic.Int64

			r.Clock = func() time.Time { return time.Now().Add(time.Duration(passed.Load())) }

			waiting := findingsLane(t, r)
			unseat(r, waiting)

			failing, next := taker(t, r), taker(t, r)
			// a file where the worktree goes fails its create
			put(t, r.Worktree(failing), "in the way\n")

			ticks(t, r, 3)

			wantState(t, r, failing, tracker.StateGroomed)
			wantState(t, r, next, tracker.StateWorking)

			if got := launchedFor(f, waiting); !slices.Contains(got, tracker.RoleCoder) {
				t.Errorf("launched %v for #%d, want its waiting step in a free slot", got, waiting)
			}

			passed.Add(int64(takeRetryFirst))
			ticks(t, r, 1)
			noErr(t, os.Remove(r.Worktree(failing)))

			passed.Add(int64(takeRetryFirst))
			ticks(t, r, 1)
			wantState(t, r, failing, tracker.StateGroomed)

			passed.Add(int64(takeRetryFirst))
			ticks(t, r, 1)
			wantState(t, r, failing, tracker.StateWorking)
		})
	}
}

// startedIssue is a groomed issue the user started.
func startedIssue(t *testing.T, r *Runner) int64 {
	t.Helper()

	id := groomedIssue(t, r)
	noErr(t, r.SetRun(t.Context(), id, tracker.RunStart))

	return id
}

// unseat leaves the issue in work out of the pool until a slot is free for it.
func unseat(r *Runner, id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.unseated[id] = true
}

func TestStartedWaiterTakesSlotOfFirstStepEnd(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 2, 2)
	ctx := t.Context()
	first, last := ids[1], ids[0]
	noErr(t, r.t.SetLevel(ctx, first, tracker.AuthorUser, "high", ""))
	ticks(t, r, 3)

	if open, err := r.t.OpenSteps(ctx); err != nil || len(open) != 2 {
		t.Fatalf("open steps %v (%v), want both slots running", open, err)
	}

	waiter := slotWaiting(t, r)
	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }

	noErr(t, r.SetRun(ctx, waiter, tracker.RunStart))
	ticks(t, r, 2)

	if got := stateOf(t, r, waiter); got != tracker.StateWaiting {
		t.Fatalf("started waiter #%d is %s while both steps run, want waiting", waiter, got)
	}

	if _, out := slotMarks(r, ids); len(out) != 0 {
		t.Fatalf("unseated %v while every step runs, want none", out)
	}

	steps := len(allSteps(t, r, last))
	endOpenSteps(t, r, first)
	endOpenSteps(t, r, last)
	unqueue(t, r, first, last) // the first read settled would take the land ticket

	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })

	t.Cleanup(release)

	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		if in.Item.ID == first {
			<-gate
		}

		return r.readLane(ctx, in)
	}

	r.Tick(ctx)
	testkit.Eventually(t, "the last taken issue's read settles first", func() bool { return !r.readPending(last) })
	release()
	r.flights.Wait()

	if got := stateOf(t, r, waiter); got != tracker.StateWorking {
		t.Fatalf("started waiter #%d is %s after both steps ended, want working", waiter, got)
	}

	if got := len(allSteps(t, r, last)); got != steps {
		t.Errorf("#%d, taken last, has %d steps (was %d), want its next step waiting for a slot", last, got, steps)
	}

	if _, out := slotMarks(r, []int64{first}); len(out) != 0 {
		t.Errorf("#%d, taken first, is unseated; want it to keep its slot", first)
	}
}

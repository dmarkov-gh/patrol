package issueflow

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/queue"
	"patrol/internal/tracker"
)

const heldCheck = "cpu"

// overload holds a check down on r.
func overload(r *Runner) { stub(r).overload = func() string { return heldCheck } }

// macWaitsOf is the items whose next step the Mac held in the last tick, with the check holding each.
func macWaitsOf(r *Runner) map[int64]string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return maps.Clone(r.MacWaits)
}

// openCount is how many steps are open.
func openCount(t *testing.T, r *Runner) int {
	t.Helper()

	open, err := r.t.OpenSteps(t.Context())
	noErr(t, err)

	return len(open)
}

// workingIssue is an issue in work with no step.
func workingIssue(t *testing.T, r *Runner) int64 {
	t.Helper()

	id := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	return id
}

// writeRejectedLog gives st a log that ends on a usage limit rejection.
func writeRejectedLog(t *testing.T, r *Runner, st *tracker.Step) {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "limit-rejected.jsonl"))
	noErr(t, err)
	put(t, r.stepLog(st), string(data))
}

func TestOverloadHoldsSlotStep(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 3, 2)
	ctx := t.Context()
	ticks(t, r, 1)

	for _, id := range ids {
		endOpenSteps(t, r, id)
	}

	running := openStepOf(t, r, ids[0], tracker.StepCode, tracker.RoleCoder)
	standStill(r, ids[0])
	overload(r)

	for range 3 {
		ticks(t, r, 1)
	}

	if open := openCount(t, r); open != 1 {
		t.Fatalf("%d open steps, want the running one alone", open)
	}

	if held := macWaitsOf(r); held[ids[1]] != heldCheck || !slices.Contains(r.SlotHolders(), ids[1]) {
		t.Fatalf("held %v, holders %v; want #%d held with its slot kept", held, r.SlotHolders(), ids[1])
	}

	i, err := r.t.Get(ctx, ids[1])
	noErr(t, err)

	if why := r.idleReason(ctx, &i); !strings.Contains(why, heldCheck+" is down") {
		t.Errorf("idle reason %q, want the held check", why)
	}

	for _, kind := range []tracker.Kind{tracker.KindPart, tracker.KindReview} {
		in := &flow.Input{Item: tracker.Item{ID: ids[1], Kind: kind}}
		in.Gates.Slot = r.SlotGate(ctx, in, tracker.StepReview, true)

		if f := flow.DecideMove(in, &flow.Decision{Kind: flow.Launch, Step: tracker.StepReview}); f.Effects.Slot != flow.MacWaits {
			t.Errorf("a %s step starts while the Mac is overloaded: %+v", kind, f)
		}
	}

	ended, err := r.t.EndStep(ctx, running.ID, &tracker.End{Result: tracker.ResDone})
	noErr(t, err)

	if !ended {
		t.Error("the running step did not end")
	}
}

func TestOverloadAdmitsOneStep(t *testing.T) {
	t.Parallel()

	r, f, fr := reviewRunner(t, tracker.LevelReview)
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &tracker.Output{})

	overload(r)
	fileReview(t, r, 1, fr.head)
	fileReview(t, r, 2, fr.head)

	waiting := workingIssue(t, r)
	standStill(r, waiting)
	openStepOf(t, r, waiting, tracker.StepCI, tracker.RolePatrol)

	for tick := 0; len(f.ran) == 0 && tick < 3; tick++ {
		ticks(t, r, 1)
	}

	// Both reviews prepare outside the tick; the flights' own advance admits one and holds the other.
	if len(f.ran) != 1 {
		t.Fatalf("ran %v, held %v; want one review step started and the other held", f.ran, macWaitsOf(r))
	}
}

func TestOverloadCountsRunningSteps(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	ctx := t.Context()

	overload(r)

	id := workingIssue(t, r)
	openStepOf(t, r, id, tracker.StepShip, tracker.RolePatrol)

	if check := r.MacHolds(ctx, tracker.StepCode); check != "" {
		t.Fatalf("held by %q with only patrol's ship open", check)
	}

	openStepOf(t, r, workingIssue(t, r), tracker.StepCI, tracker.RolePatrol)

	if check := r.MacHolds(ctx, tracker.StepCode); check != "" {
		t.Fatalf("held by %q with only a ci wait open", check)
	}

	limited := openStepOf(t, r, workingIssue(t, r), tracker.StepReview, tracker.RoleReviewer)
	writeRejectedLog(t, r, &limited)

	f.live = false

	if check := r.MacHolds(ctx, tracker.StepCode); check != "" {
		t.Fatalf("held by %q with only a step waiting on a usage limit", check)
	}

	openStepOf(t, r, workingIssue(t, r), tracker.StepChecks, tracker.RolePatrol)

	if check := r.MacHolds(ctx, tracker.StepCode); check != heldCheck {
		t.Fatalf("held by %q with checks open, want %q", check, heldCheck)
	}
}

func TestOverloadSkipsSlotless(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	ctx := t.Context()

	overload(r)
	r.Queue.Steps[tracker.StepGroom] = queue.Step{Slot: new(false)}
	openStepOf(t, r, workingIssue(t, r), tracker.StepCode, tracker.RoleCoder)

	id := workingIssue(t, r)
	in := &flow.Input{Item: tracker.Item{ID: id, Kind: tracker.KindIssue}}

	if stepWaitsOf(ctx, r, in, &flow.Decision{Kind: flow.Launch, Step: tracker.StepGroom}, false) {
		t.Error("a slotless groom waits for the Mac")
	}

	_, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "new"})
	noErr(t, err)
	standStill(r, id)
	ticks(t, r, 1)

	if !slices.Contains(f.ran, tracker.RoleSteward) {
		t.Errorf("ran %v, want the slotless triage", f.ran)
	}

	for kind, step := range map[string]string{flow.Land: "", flow.Ship: tracker.StepShip, flow.Post: tracker.StepPost} {
		moveWhileOverloaded(t, r, kind, step)
	}
}

// moveWhileOverloaded wants a lane's move of kind, with no free slot, carried out: a land takes the land ticket, any
// other opens step.
func moveWhileOverloaded(t *testing.T, r *Runner, kind, step string) {
	t.Helper()

	id := takeLane(t, r)
	standStill(r, id)

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	in, d := &flow.Input{Item: i}, &flow.Decision{Kind: kind, Step: step}

	var got string

	if kind == flow.Land {
		f := r.final(t.Context(), in, d, false)
		got, err = r.move(t.Context(), in, &f, false, true)
	} else {
		f := r.Final(t.Context(), in, d, false)
		got, err = f.Move.Kind, r.MRMove(t.Context(), in, &f.Move, r.MakeAfterReview, r.StepTimeout)
	}

	noErr(t, err)

	landed := r.land.HoldsLand(id)

	r.flights.Wait()

	moved := landed
	if step != "" {
		moved = slices.ContainsFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step == step })
	}

	if got != kind || !moved || macWaitsOf(r)[id] != "" {
		t.Errorf("%s while overloaded: move %q, carried out %v, held %q", kind, got, moved, macWaitsOf(r)[id])
	}
}

func TestOverloadTakesNoYieldersSlot(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	ctx := t.Context()

	openStepOf(t, r, workingIssue(t, r), tracker.StepCode, tracker.RoleCoder)

	id := workingIssue(t, r)
	r.SetMove(id, engine.LastMove{Kind: flow.Launch, Step: tracker.StepCode})
	r.NextStep = map[int64]string{id: tracker.StepCode}

	if !r.stepsNext(ctx, id) {
		t.Fatal("no next step with no check held")
	}

	overload(r)

	if r.stepsNext(ctx, id) {
		t.Error("a step the Mac holds takes a slot")
	}
}

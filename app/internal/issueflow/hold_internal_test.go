package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/tracker"
)

// ownSteps counts the item's make and checks steps.
func ownSteps(t *testing.T, r *Runner, id int64) int {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	n := 0

	for k := range steps {
		if engine.OwnStep(&steps[k]) {
			n++
		}
	}

	return n
}

func TestFlyForHeld(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))

	i, err = r.t.Get(ctx, id)
	noErr(t, err)

	pass := func(context.Context, int64) tracker.End { return tracker.End{Result: tracker.ResPassed} }

	r.Hold()

	for _, step := range []string{tracker.StepChecks, tracker.StepMake} {
		if err = r.FlyFor(ctx, &i, step, 0, pass, nil, nil); !errors.Is(err, errHeld) {
			t.Fatalf("%s under hold: %v, want errHeld", step, err)
		}
	}

	noErr(t, r.checkIssue(ctx, &i, "", false))
	r.flights.Wait()

	if n := ownSteps(t, r, id); n != 0 {
		t.Fatalf("%d own steps opened under hold", n)
	}

	if got := r.flagged[id]; got != "" {
		t.Fatalf("problem %q under hold", got)
	}

	open, err := r.OwnOpen(ctx)
	if err != nil || len(open) != 0 {
		t.Fatalf("open own steps %v, %v", open, err)
	}

	r.Release()

	noErr(t, r.FlyFor(ctx, &i, tracker.StepChecks, 0, pass, nil, nil))
	r.flights.Wait()

	if n := ownSteps(t, r, id); n != 1 {
		t.Fatalf("%d own steps after release, want 1", n)
	}
}

func TestShipWaitsForHold(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))

	i, err = r.t.Get(ctx, id)
	noErr(t, err)

	ships := func() (n int) {
		steps, serr := r.t.Steps(ctx, id, 0)
		noErr(t, serr)

		for k := range steps {
			if steps[k].Step == tracker.StepShip {
				n++
			}
		}

		return n
	}

	in := &flow.Input{Item: i}
	d := &flow.Decision{Kind: flow.Ship, Step: tracker.StepShip}

	r.Hold()

	if err = r.MRMove(ctx, in, d, r.MakeAfterReview, r.StepTimeout); err != nil || ships() != 0 {
		t.Fatalf("a Ship under hold: %v, %d ship steps, want nil and none", err, ships())
	}

	r.Release()

	noErr(t, r.MRMove(ctx, in, d, r.MakeAfterReview, r.StepTimeout))
	r.flights.Wait()

	if n := ships(); n != 1 {
		t.Fatalf("%d ship steps after Release, want 1", n)
	}
}

func TestOwnOpenListsShipAndPost(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))

	i, err = r.t.Get(ctx, id)
	noErr(t, err)

	for step, result := range map[string]string{tracker.StepShip: tracker.ResPushed, tracker.StepPost: tracker.ResPosted} {
		st, serr := r.t.StartStep(ctx, id, step, tracker.RolePatrol, tracker.Tier{})
		noErr(t, serr)

		open, oerr := r.OwnOpen(ctx)
		if want := fmt.Sprintf("#%d %s", id, step); oerr != nil || !slices.Equal(open, []string{want}) {
			t.Fatalf("open own steps %v, %v, want %q", open, oerr, want)
		}

		_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: result})
		noErr(t, err)
	}

	pass := func(context.Context, int64) tracker.End { return tracker.End{Result: tracker.ResPushed} }

	r.Hold()

	for _, step := range []string{tracker.StepShip, tracker.StepPost} {
		err = r.FlyFor(ctx, &i, step, 0, pass, nil, nil)
		if !errors.Is(err, errHeld) || engine.HeldOK(err) != nil {
			t.Fatalf("%s under hold: %v, want errHeld that a move drops", step, err)
		}
	}

	r.Release()

	noErr(t, r.FlyFor(ctx, &i, tracker.StepShip, 0, pass, nil, nil))
	r.flights.Wait()
}

// tryFlights starts the prep and land flights of issue i and the take flight of review rev as a tick does, and lists
// the flights that started; under a hold it also tries a land batch and the user's take, which must refuse.
func tryFlights(t *testing.T, r *Runner, i, rev *tracker.Item) []string {
	t.Helper()

	ctx := t.Context()

	r.mu.Lock()
	defer func() {
		r.mu.Unlock()
		r.flights.Wait()
	}()

	r.moving[i.ID] = true
	r.prepAway(ctx, i.ID, func(context.Context) bool { return false })
	r.landAway(ctx, &flow.Input{Item: *i}, &flow.Final{Move: flow.Decision{Kind: flow.Land}, Effects: flow.Effects{Ticket: flow.TicketTake}})
	r.takeOrAway(ctx, rev, func(context.Context, error) {})

	if r.FlightsHeld() {
		if err := r.land.StartBatch(ctx, &land.Batch{}); !errors.Is(err, errHeld) {
			t.Errorf("land batch under hold: %v, want errHeld", err)
		}

		if err := r.TakeUser(ctx, &tracker.Item{ID: rev.ID + 1, Kind: tracker.KindReview}); !errors.Is(err, errHeld) {
			t.Errorf("user's take under hold: %v, want errHeld", err)
		}

		if r.moving[i.ID] || r.inflight[i.ID] || r.landing[i.ID] || r.Taken(rev.ID) {
			t.Errorf("marks under hold: moving %v, inflight %v, landing %v, taking %v",
				r.moving[i.ID], r.inflight[i.ID], r.landing[i.ID], r.Taken(rev.ID))
		}
	}

	running := r.flights.Running()
	names := make([]string, 0, len(running))

	for _, task := range running {
		names = append(names, task.Name)
	}

	slices.Sort(names)

	return names
}

func TestHoldKeepsFlightsFromStarting(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	rev := &tracker.Item{ID: id + 10, Kind: tracker.KindReview}

	r.Hold()

	if started := tryFlights(t, r, &i, rev); len(started) > 0 {
		t.Fatalf("flights %v started under hold", started)
	}

	if got, gerr := r.t.Get(ctx, id); gerr != nil || got.State != i.State {
		t.Fatalf("item under hold: %v, %v, want state %s", got.State, gerr, i.State)
	}

	r.Release()

	want := []string{fmt.Sprintf("land #%d", id), fmt.Sprintf("prep #%d", id), fmt.Sprintf("take #%d", rev.ID)}
	if started := tryFlights(t, r, &i, rev); !slices.Equal(started, want) {
		t.Fatalf("flights %v started after Release, want %v", started, want)
	}
}

func TestQuietRefusedWithOpenStep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)

	_, err = r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
	noErr(t, err)

	if ok, qerr := r.Quiet(ctx); ok || qerr != nil || r.Quieted() {
		t.Fatalf("quiet %v, %v, flag %v with a step open; want refused", ok, qerr, r.Quieted())
	}
}

func TestQuietHoldsTick(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)

	if ok, qerr := r.Quiet(ctx); !ok || qerr != nil {
		t.Fatalf("quiet %v, %v with nothing open", ok, qerr)
	}

	ticks(t, r, 1)

	steps, err := r.t.Steps(ctx, id, 0)
	noErr(t, err)

	if len(steps) != 0 {
		t.Fatalf("%d steps opened while quiet", len(steps))
	}

	r.Unquiet()
	ticks(t, r, 1)

	steps, err = r.t.Steps(ctx, id, 0)
	noErr(t, err)

	if len(steps) == 0 {
		t.Fatal("no step opened after Unquiet")
	}
}

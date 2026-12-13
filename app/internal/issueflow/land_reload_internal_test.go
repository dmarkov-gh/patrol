package issueflow

import (
	"slices"
	"testing"

	"patrol/internal/tracker"
)

// storedRunner is a restored Runner that has stored its land marks.
func storedRunner(t *testing.T, r *Runner, f *fakeSessions, set func(*Runner)) *Runner {
	t.Helper()

	r = reloaded(t, r, f)
	set(r)

	r.mu.Lock()
	defer r.mu.Unlock()

	noErr(t, r.land.StoreErr(t.Context()))

	return r
}

func TestLandDelaysSurviveRebuild(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := takeLane(t, r)

	r = storedRunner(t, r, f, func(r *Runner) {
		r.land.DelayLand(id)
		r.land.DelayLand(id)
		r.land.DelayBatch()
	})

	fresh := reloaded(t, r, f)

	if got, want := fresh.land.Seam().Delays[id], r.land.Seam().Delays[id]; !got.At.Equal(want.At) || got.Wait != want.Wait || got.Wait == 0 {
		t.Fatalf("land delay %+v after the reload, want %+v", got, want)
	}

	if got, want := *fresh.land.Seam().BatchDelay, *r.land.Seam().BatchDelay; !got.At.Equal(want.At) || got.Wait != want.Wait || got.Wait == 0 {
		t.Fatalf("batch delay %+v after the reload, want %+v", got, want)
	}

	if !fresh.land.Delayed(id) || !fresh.land.BatchDelayed() {
		t.Fatal("the reloaded runner does not wait for the delays")
	}

	before := fresh.land.Seam().Delays[id].Wait

	fresh.land.DelayLand(id)

	if got := fresh.land.Seam().Delays[id].Wait; got != min(before+before, fresh.tun.LandRetryMax) {
		t.Fatalf("next wait %v after %v", got, before)
	}
}

func TestPruneMainHeldDropsClosedLandDelay(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := takeLane(t, r)

	r = storedRunner(t, r, f, func(r *Runner) { r.land.DelayLand(id) })

	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, r.t.Delete(t.Context(), r.paths.Work, id))

	tickStores(t, r, nil)

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.land.Seam().Delays[id]; ok {
		t.Fatalf("land delay of the closed #%d kept", id)
	}

	noErr(t, r.land.StoreErr(t.Context()))

	m, err := r.t.LandMarks(t.Context())
	noErr(t, err)

	if _, ok := m.Delays[id]; ok {
		t.Fatalf("stored delays %+v hold the closed #%d", m.Delays, id)
	}
}

func TestLandSplitSurvivesRebuild(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	a, b, c, d := takeLane(t, r), takeLane(t, r), takeLane(t, r), takeLane(t, r)
	want := [][]int64{{a, b}, {c, d}}

	r = storedRunner(t, r, f, func(r *Runner) { *r.land.Seam().Split = want })

	fresh := reloaded(t, r, f)

	if !slices.EqualFunc(*fresh.land.Seam().Split, want, slices.Equal) {
		t.Fatalf("land split %v after the reload, want %v", *fresh.land.Seam().Split, want)
	}

	m, err := fresh.t.LandMarks(t.Context())
	noErr(t, err)

	if m.Delay.Wait != 0 || !m.Delay.At.IsZero() || len(m.Delays) != 0 {
		t.Fatalf("stored delays %+v, want none", m)
	}
}

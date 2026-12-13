package issueflow

import (
	"context"
	"strings"
	"testing"
	"time"

	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func TestDecisionStored(t *testing.T) {
	t.Parallel()

	r, f, fr := reviewRunner(t, tracker.LevelComment)
	partRepos(t, r)

	ctx := t.Context()
	at := time.Unix(1_800_000_000, 0)
	r.Clock = func() time.Time { return at }

	issue := findingsLane(t, r)
	noErr(t, r.t.SetRun(ctx, issue, tracker.AuthorUser, tracker.RunStop))

	part := takePart(t, r)
	stub(r).frozenFn = func(_ context.Context, kind tracker.Kind) bool { return kind == tracker.KindPart }

	review := fileReview(t, r, 1, fr.head)
	rv, err := r.t.Get(ctx, review)
	noErr(t, err)
	noErr(t, r.Take(ctx, &rv))
	noErr(t, f.OpenReviewChat(ctx, review, "", "chat", "", "", session.Model{}))

	ticks(t, r, 2)

	want := map[int64]string{issue: "Stop", part.ID: "intake", review: "chat"}
	first := storedDecisions(t, r, want, at.Unix())

	at = at.Add(time.Minute)
	fresh := reloaded(t, r, f)
	fresh.Clock = r.Clock

	ticks(t, fresh, 1)

	for id := range want {
		if d, _, derr := fresh.t.Decision(ctx, id); derr != nil || d != first[id] {
			t.Errorf("#%d decision %+v after a recreated runner's tick, want %+v kept", id, d, first[id])
		}
	}

	noErr(t, fresh.t.SetRun(ctx, issue, tracker.AuthorUser, tracker.RunAuto))
	stub(fresh).frozenFn = func(context.Context, tracker.Kind) bool { return true }

	ticks(t, fresh, 1)

	if d, _, derr := fresh.t.Decision(ctx, issue); derr != nil || d.Reason == first[issue].Reason || d.At != at.Unix() {
		t.Errorf("decision %+v after the reason changed, want a new reason decided at %d", d, at.Unix())
	}
}

func TestSameDecisionWritesNothing(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id := takeLane(t, r)
	noErr(t, r.t.SetRun(ctx, id, tracker.AuthorUser, tracker.RunStop))
	ticks(t, r, 1)

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	// A BEFORE INSERT trigger fires for an upsert too, even one that updates nothing.
	_, err = db.ExecContext(ctx, `CREATE TABLE decision_writes (item INTEGER);
		CREATE TRIGGER decision_written BEFORE INSERT ON item_decision BEGIN INSERT INTO decision_writes VALUES (NEW.item); END`)
	noErr(t, err)

	writes := func() int {
		var n int
		noErr(t, db.QueryRowContext(ctx, `SELECT count(*) FROM decision_writes`).Scan(&n))

		return n
	}

	ticks(t, r, 1)

	if n := writes(); n != 0 {
		t.Fatalf("%d writes to item_decision on a tick with the same decision, want none", n)
	}

	noErr(t, r.t.SetRun(ctx, id, tracker.AuthorUser, tracker.RunAuto))
	stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return true }

	ticks(t, r, 1)

	if writes() == 0 {
		t.Fatal("no write to item_decision once the reason changed")
	}
}

func TestDropClearsTheDecision(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	part := takePart(t, r)
	noErr(t, r.t.SetState(ctx, part.ID, tracker.RolePatrol, tracker.StateWaiting,
		tracker.Waiting{Reason: tracker.WaitFeature, Ref: "docker"}))
	noErr(t, r.t.SetDecision(ctx, part.ID, tracker.StepCode, "waits for a slot: 2 of 2 busy", r.now().Unix()))
	noErr(t, r.Drop(ctx, part.ID))

	if i, _ := r.t.Get(ctx, part.ID); i.State != tracker.StateNew {
		t.Fatalf("dropped part is %s, want new", i.State)
	}

	if d, ok, err := r.t.Decision(ctx, part.ID); err != nil || ok {
		t.Fatalf("dropped part keeps the decision %+v %t %v, want none", d, ok, err)
	}
}

// storedDecisions are the decisions of the items of want, each with a step and a reason naming its fact, decided at.
func storedDecisions(t *testing.T, r *Runner, want map[int64]string, at int64) map[int64]tracker.Decided {
	t.Helper()

	got := map[int64]tracker.Decided{}

	for id, fact := range want {
		d, ok, err := r.t.Decision(t.Context(), id)
		noErr(t, err)

		if !ok || d.Step == "" || !strings.Contains(d.Reason, fact) || d.At != at {
			t.Fatalf("#%d decision %+v %t, want a step and a reason naming %q decided at %d", id, d, ok, fact, at)
		}

		got[id] = d
	}

	return got
}

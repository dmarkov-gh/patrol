package area

import (
	"errors"
	"slices"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/tracker"
)

func TestItemAskHeldUntilArmed(t *testing.T) {
	t.Parallel()

	const bind = tracker.BindBefore + tracker.StepReview

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateWorking)

	check := mustCheck(t, r, 5, &tracker.StepAsk{Text: "read the log", Bind: bind})
	ask := &tracker.StepAsk{Text: "run it", Bind: bind}

	id, err := r.AddItemAsk(ctx, 5, 0, ask)
	if err != nil {
		t.Fatal(err)
	}

	shown := func() bool {
		t.Helper()

		rows, rerr := bus.ToUser(ctx, r.DB)
		if rerr != nil {
			t.Fatal(rerr)
		}

		return slices.ContainsFunc(rows, func(o bus.Open) bool { return o.ID == id })
	}
	arm := func(at string) {
		t.Helper()

		if aerr := r.ArmBound(ctx, 5, at); aerr != nil {
			t.Fatal(aerr)
		}
	}
	armed := func() bool {
		t.Helper()

		c, cerr := r.CheckByID(ctx, check)
		if cerr != nil {
			t.Fatal(cerr)
		}

		return c.Due != 0
	}

	if open, oerr := r.OpenAsksOfItem(ctx, 5); oerr != nil || len(open) != 1 || !open[0].Held {
		t.Errorf("open asks %+v, %v, want the held one", open, oerr)
	}

	if _, err = r.AddItemAsk(ctx, 5, 0, ask); !errors.Is(err, ErrDuplicateAsk) {
		t.Errorf("the held ask again: %v", err)
	}

	if err = r.Answer(ctx, id, VerdictDone, ""); !errors.Is(err, ErrAreas) {
		t.Errorf("answer of a held ask: %v", err)
	}

	arm(tracker.BindBefore + tracker.StepChecks)

	if shown() {
		t.Error("shown before the flow holds on its bind")
	}

	arm(bind)

	if !shown() || armed() {
		t.Errorf("shown %v, check armed %v; want the ask shown and the check unarmed", shown(), armed())
	}

	if err = r.Answer(ctx, id, VerdictDone, ""); err != nil {
		t.Fatal(err)
	}

	arm(bind)

	if !armed() {
		t.Error("the check stays unarmed after the answer")
	}
}

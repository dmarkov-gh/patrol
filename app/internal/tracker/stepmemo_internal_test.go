package tracker

import (
	"slices"
	"testing"
)

func TestItemStepsReusesEndedOutputs(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id, other := working(t, s), working(t, s)

	ended := func(report string) int64 {
		st := startedStep(t, s, id, StepCode, RoleCoder)
		_, err := s.EndStep(ctx, st.ID, &End{Result: ResDone, Output: Output{Report: report}})
		noErr(t, err)

		return st.ID
	}

	first, draft := ended("first"), ended("draft")
	_, err := s.db.ExecContext(ctx, `UPDATE item_step SET step = ? WHERE id = ?`, StepDraft, draft)
	noErr(t, err)

	open := startedStep(t, s, id, StepCode, RoleCoder)
	noErr(t, s.SetStepOutput(ctx, open.ID, &Output{Report: "running"}))

	reports := func(want ...string) {
		t.Helper()

		steps, _, rerr := s.ItemSteps(ctx, id)
		noErr(t, rerr)

		got := make([]string, 0, len(steps))
		for k := range steps {
			got = append(got, steps[k].Output.Report)
		}

		if !slices.Equal(got, want) {
			t.Fatalf("reports %q, want %q", got, want)
		}
	}

	reports("first", "draft", "running")

	for step, report := range map[int64]string{first: "rewritten", draft: "edited"} {
		_, err = s.db.ExecContext(ctx, `UPDATE item_step SET output = json_object('report', ?) WHERE id = ?`, report, step)
		noErr(t, err)
	}

	noErr(t, s.SetStepOutput(ctx, open.ID, &Output{Report: "running more"}))
	reports("first", "edited", "running more")

	_, _, err = s.ItemSteps(ctx, other)
	noErr(t, err)
	s.PruneStepMemo([]int64{id})

	s.runMu.Lock()
	_, kept := s.runSteps[id]
	_, dropped := s.runSteps[other]
	s.runMu.Unlock()

	if !kept || dropped {
		t.Fatalf("memo of #%d kept %t, of #%d kept %t; want only the open item's", id, kept, other, dropped)
	}
}

package tracker

import (
	"slices"
	"testing"
	"time"

	"patrol/internal/contract"
)

func TestDesignCites(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	now := time.Unix(1_000_000, 0)

	s.SetClock(func() time.Time { return now })

	cite := func(item, step int64, findings ...contract.Finding) {
		t.Helper()
		noErr(t, s.change(ctx, func(tx *txn) error { return tx.logCites(ctx, RoleDesigner, item, step, findings) }))
	}
	design := func(text string) contract.Finding {
		return contract.Finding{Check: contract.CheckDesignMD, Text: text}
	}

	cite(1, 1, design("one-row · #/a · old"))

	now = now.Add(time.Hour)
	since := now.Unix()

	live := working(t, s)
	cite(live, 2, design("one-row · #/a · wraps"), design("`tones` · #/b · wrong tone"), design("#/c · no id"),
		design("meta · #/f · x; `type` · #/f · y; meta · #/f · z"),
		contract.Finding{Check: "ux", Text: "one-row · #/d · other check"})

	id := working(t, s)
	st, err := s.StartStep(ctx, id, StepDesign, RoleDesigner, Tier{Model: "opus"})
	noErr(t, err)

	now = now.Add(time.Hour)
	_, err = s.EndStep(ctx, st.ID, &End{Result: ResFindings, Output: Output{Findings: []contract.Finding{
		design("tones · #/e · again"),
	}}})
	noErr(t, err)
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.Delete(ctx, t.TempDir(), id))

	got, err := s.DesignCites(ctx, since)
	noErr(t, err)

	for i := range got {
		got[i].Seq = 0
	}

	want := []RuleCite{
		{Rule: "meta", Cites: 1, Last: since, Item: live},
		{Rule: "one-row", Cites: 1, Last: since, Item: live},
		{Rule: "tones", Cites: 2, Last: now.Unix()},
		{Rule: "type", Cites: 1, Last: since, Item: live},
	}
	if !slices.Equal(got, want) {
		t.Errorf("DesignCites = %+v, want %+v", got, want)
	}
}

package issueflow

import (
	"errors"
	"testing"

	"patrol/internal/tracker"
)

func TestApplyGroomCause(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := fileBug(t, r, "two things")

	bare := groomed("docs/a.md").Groom
	bare.CausedBy = ""

	aside := []tracker.Aside{{Kind: "bug", Title: "aside", Body: "b"}}

	for name, end := range map[string]*tracker.End{
		"a groom": {Result: tracker.ResGroomed, Output: tracker.Output{Groom: bare, Issues: aside}},
		"a split part": {Result: tracker.ResSplit, Output: tracker.Output{Issues: aside, Parts: []tracker.Split{
			{Title: "part a", Body: "a", Groom: groomed("docs/a.md").Groom}, {Title: "part b", Body: "b", Groom: bare}}}},
	} {
		err := r.applyGroom(ctx, &tracker.Step{Item: id, Step: tracker.StepGroom}, end)
		if !errors.Is(err, errNoResult) || !errors.Is(err, tracker.ErrInvalid) {
			t.Errorf("%s without caused_by: %v, want refused", name, err)
		}
	}

	open, err := r.t.List(ctx, openItems())
	noErr(t, err)

	if len(open) != 1 {
		t.Errorf("%d open issues, want the refused answers to file none", len(open))
	}
}

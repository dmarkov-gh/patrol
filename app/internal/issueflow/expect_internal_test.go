package issueflow

import (
	"context"
	"strings"
	"testing"

	"patrol/internal/tracker"
)

func TestGroomSetsExpect(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.figures = func(context.Context) (string, error) { return "`own-time-ui` 25.8m", nil }

	ctx := t.Context()
	filed := tracker.Expect{Figure: "own-time-ui", Label: "own time · with UI", From: "25.8m", To: "18.0m", Days: 7}

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "slow", Expect: &filed})
	noErr(t, err)

	prompt, err := r.expectPrompt(ctx, id)
	if err != nil || !strings.Contains(prompt, "`own-time-ui` 25.8m") || !strings.Contains(prompt, "18.0m") {
		t.Errorf("the prompt %q, %v; want the figures and the filed expectation", prompt, err)
	}

	corrected := filed
	corrected.To = "20.0m"

	for _, c := range []struct {
		name  string
		set   *tracker.Expect
		want  tracker.Expect
		notes int
	}{
		{"none", nil, filed, 0},
		{"a correction", &tracker.Expect{Figure: "own-time-ui", From: "25.8m", To: "20m", Days: 7}, corrected, 0},
		{"a refused one", &tracker.Expect{Figure: "queue-growth", From: "9", To: "3", Days: 7}, corrected, 1},
	} {
		end := &tracker.End{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")}
		end.Output.Expect = c.set
		noErr(t, r.applyGroom(ctx, &tracker.Step{Item: id}, end))

		got, gerr := r.t.ExpectOf(ctx, id)
		noErr(t, gerr)

		notes, cerr := r.t.Comments(ctx, id)
		noErr(t, cerr)

		if got == nil || got.Expect != c.want || len(notes) != c.notes {
			t.Errorf("%s: stored %+v with %d notes, want %+v with %d", c.name, got, len(notes), c.want, c.notes)
		}
	}
}

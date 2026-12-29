package issueflow

import (
	"strings"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

func TestNarrowPromptOverAChain(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/a.md")
	noErr(t, r.MarkReviewed(ctx, &tracker.Item{ID: id, Kind: tracker.KindIssue}, 5))

	d := &flow.Decision{Narrow: []string{"docs/a.md"}, Chain: 2, Delta: &flow.Delta{Step: 5}}
	git := "git -C " + r.Worktree(id)

	got := r.narrowPrompt(ctx, d, id)
	mustContain(t, "prompt", got, git+" show "+reviewedRef(id)+":<path>", git+" diff "+reviewedRef(id)+" -- <path>", "- docs/a.md")

	if strings.Contains(got, conflictRef(id)) {
		t.Errorf("a chain names the last conflict only:\n%s", got)
	}

	d.Delta.Step = 6

	got = r.narrowPrompt(ctx, d, id)
	mustContain(t, "prompt", got, "- docs/a.md")

	if strings.Contains(got, reviewedRef(id)) || strings.Contains(got, conflictRef(id)) {
		t.Errorf("names a version the clean round did not read:\n%s", got)
	}
}

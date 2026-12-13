package issueflow

import (
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/tracker"
)

func TestPartReviewPromptAnchors(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.checkout(tracker.KindPart).Dir(&i)
	review := &tracker.Step{Step: tracker.StepReview}

	put(t, filepath.Join(wt, "docs", "a.md"), "`x` <!-- gone.go:1 -->\n")

	got, err := r.part.StepText(ctx, review, &i)
	noErr(t, err)
	mustContain(t, "review prompt", got, "Doc anchors checked by patrol", "fault docs/a.md:1 `gone.go:1`: no such file")

	for _, step := range []string{tracker.StepPlan, tracker.StepChecks, tracker.StepCode} {
		got, err = r.part.StepText(ctx, &tracker.Step{Step: step}, &i)
		noErr(t, err)

		if strings.Contains(got, "Doc anchors") {
			t.Errorf("%s prompt carries the anchors", step)
		}
	}
}

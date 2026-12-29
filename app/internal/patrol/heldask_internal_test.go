package patrol

import (
	"testing"

	"patrol/internal/area"
	"patrol/internal/tracker"
)

func TestCommentIssueLeavesHeldAsk(t *testing.T) {
	t.Parallel()

	p, id := commentIssue(t, tracker.StateGroomed, tracker.StateWorking)
	ctx := t.Context()

	ask, err := p.areaRuns().AddItemAsk(ctx, id, 0, &tracker.StepAsk{Text: "apply it", Bind: "before:review"})
	noErr(t, err)

	_, err = (desk{p}).CommentIssue(ctx, id, "not now", nil, nil, false)
	noErr(t, err)

	asks, err := p.areaRuns().OpenAsksOfItem(ctx, id)
	if err != nil || len(asks) != 1 || asks[0].ID != ask || asks[0].State != area.AskOpen {
		t.Errorf("asks %+v, %v, want the held one open", asks, err)
	}

	wantWorkingWithUserComment(t, p, id, "not now")
}

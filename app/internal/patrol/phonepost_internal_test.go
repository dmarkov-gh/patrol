package patrol

import (
	"errors"
	"strings"
	"testing"

	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestPhonePostsReachTheSteward(t *testing.T) {
	t.Parallel()

	p, _, _ := commentPatrol(t, "before:code", tracker.StateGroomed, tracker.StateWorking)
	ctx, d := t.Context(), desk{p}
	shot := []tracker.Blob{{Name: "shot.png", Data: []byte("\x89PNG\r\n\x1a\n")}}

	id, err := d.NewIssue(ctx, tracker.CategoryFriction, " The bar hides a row\nat 390px ", shot, nil, true)
	noErr(t, err)

	cid, err := d.CommentIssue(ctx, id, "and at 430px", nil, []tracker.Blob{{Name: "n.md", Data: []byte("x")}}, true)
	noErr(t, err)

	brief, err := p.tracker.Brief(ctx, id, tracker.RoleSteward)
	noErr(t, err)

	for _, want := range []string{" The bar hides a row (friction, new, from user, from the phone)\n", "user, from the phone: and at 430px"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}

	v, err := d.IssueView(ctx, id)
	if err != nil || !v.FromPhone || v.Origin != tracker.OriginUser || v.Body != "The bar hides a row\nat 390px" || len(v.Comments) != 1 ||
		!v.Comments[0].FromPhone || v.Comments[0].Author != tracker.AuthorUser || v.Comments[0].ID != cid {
		t.Errorf("issue %+v, %v, want the user's, from a phone with its comment", v, err)
	}

	arts, err := p.tracker.Artifacts(ctx, id)
	if err != nil || len(arts) != 2 || arts[0].Comment+arts[1].Comment != cid {
		t.Errorf("artifacts %+v, %v, want the issue's shot and the comment's doc", arts, err)
	}

	wantMarkedBanter(t, d, id)

	part, err := p.tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindPart, Origin: "task:DEMO-1", Title: "a part", Task: "DEMO-1",
		Name: "api", Repo: "g/svc", Branch: "DEMO-1-api"})
	noErr(t, err)
	noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	for name, item := range map[string]int64{"a settled issue": id, "a part": part} {
		wantNoPhoneComment(t, d, name, item)
	}
}

// wantMarkedBanter fails unless the issue's filing and a comment of it carry the phone's mark.
func wantMarkedBanter(t *testing.T, d desk, id int64) {
	t.Helper()

	page, err := d.IssueBanter(t.Context(), id, "")
	noErr(t, err)

	marked := func(r *web.FeedComment) bool { return r != nil && r.Meta != nil && r.Meta.FromPhone }
	rows := 0

	for i := range page.Entries {
		if marked(page.Entries[i].Row) {
			rows++
		}
	}

	if !marked(page.Filed) || rows == 0 {
		t.Errorf("banter: filed %+v, %d marked rows", page.Filed, rows)
	}
}

func wantNoPhoneComment(t *testing.T, d desk, name string, item int64) {
	t.Helper()

	before, err := d.p.tracker.Comments(t.Context(), item)
	noErr(t, err)

	if _, err = d.CommentIssue(t.Context(), item, "late", nil, nil, true); !errors.Is(err, tracker.ErrState) {
		t.Errorf("%s: %v, want ErrState", name, err)
	}

	if after, aerr := d.p.tracker.Comments(t.Context(), item); aerr != nil || len(after) != len(before) {
		t.Errorf("%s: comments %+v, %v, want none added", name, after, aerr)
	}
}

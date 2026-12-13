package patrol

import (
	"errors"
	"strings"
	"testing"

	"patrol/internal/area"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestPhonePostsReachTheSteward(t *testing.T) {
	t.Parallel()

	p, asked, stepAsk := commentPatrol(t, "before:code", tracker.StateGroomed, tracker.StateWorking)
	ctx, d := t.Context(), desk{p}

	reply, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: asked, Question: "which?",
		Options: []tracker.Option{{Key: "Answer", Label: "reply", Action: tracker.ActReply}}})
	noErr(t, err)
	noErr(t, d.CommentFromPhone(ctx, asked, " this one "))

	asks, err := p.tracker.Asks(ctx, asked)
	if err != nil || len(asks) != 1 || asks[0].ID != reply || asks[0].Answered != 0 {
		t.Errorf("asks %+v, %v, want the ask open", asks, err)
	}

	if got, aerr := p.areaRuns().AskByID(ctx, stepAsk); aerr != nil || got.State != area.AskOpen {
		t.Errorf("step ask %+v, %v, want it open", got, aerr)
	}

	id, err := d.FilePhoneIssue(ctx, tracker.CategoryFriction, " The bar hides a row\nat 390px ")
	noErr(t, err)
	noErr(t, d.CommentFromPhone(ctx, id, "and at 430px"))

	brief, err := p.tracker.Brief(ctx, id, tracker.RoleSteward)
	noErr(t, err)

	for _, want := range []string{" The bar hides a row (friction, new, from user, from the phone)\n", "user, from the phone: and at 430px"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}

	v, err := d.IssueView(ctx, id)
	if err != nil || !v.FromPhone || v.Origin != tracker.OriginUser || v.Body != "The bar hides a row\nat 390px" || len(v.Comments) != 1 ||
		!v.Comments[0].FromPhone || v.Comments[0].Author != tracker.AuthorUser {
		t.Errorf("issue %+v, %v, want the user's, from a phone with its comment", v, err)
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

	if err = d.CommentFromPhone(t.Context(), item, "late"); !errors.Is(err, tracker.ErrState) {
		t.Errorf("%s: %v, want ErrState", name, err)
	}

	if after, aerr := d.p.tracker.Comments(t.Context(), item); aerr != nil || len(after) != len(before) {
		t.Errorf("%s: comments %+v, %v, want none added", name, after, aerr)
	}
}

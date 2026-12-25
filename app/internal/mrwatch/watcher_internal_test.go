package mrwatch

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/forge"
	"patrol/internal/gitlab"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func TestUnresolved(t *testing.T) {
	t.Parallel()

	thread := func(resolvable, resolved bool) gitlab.Discussion {
		return gitlab.Discussion{Notes: []gitlab.Note{{Resolvable: resolvable, Resolved: resolved}}}
	}

	got := unresolved([]gitlab.Discussion{
		thread(true, false),
		thread(true, false),
		thread(true, true),
		{IndividualNote: true, Notes: []gitlab.Note{{Body: "ok"}}},
		{Notes: []gitlab.Note{{System: true, Body: "added 1 commit"}}},
		{},
	})
	if got != 2 {
		t.Errorf("unresolved %d, want 2", got)
	}
}

func TestNotifyInfoNeverPending(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	w := &Watcher{db: db, repo: NewRepository(db), now: func() time.Time { return time.Unix(100, 0) }}

	if err = w.Notify(t.Context(), "DEMO-1", "deploy started", false); err != nil {
		t.Fatal(err)
	}

	checkCounts(t, w, 0, 1)

	if err = w.Notify(t.Context(), "DEMO-1", "deploy failed", true); err != nil {
		t.Fatal(err)
	}

	checkCounts(t, w, 1, 2)
}

// reviewersForge serves one open MR with mr's reviewers, no approvals and no discussions.
type reviewersForge struct {
	forge.Forge

	mr forge.MergeRequest
}

func (f *reviewersForge) MR(context.Context, string) (*forge.MergeRequest, error) { return &f.mr, nil }

func (f *reviewersForge) ShipReviewers() []string { return []string{"cat"} }

func (f *reviewersForge) Approvals(context.Context, string) (*forge.Approvals, error) {
	return &forge.Approvals{}, nil
}

func (f *reviewersForge) Discussions(context.Context, string) ([]forge.Discussion, error) {
	return nil, nil
}

func TestFetchReviewers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	g := &reviewersForge{mr: forge.MergeRequest{State: StateOpened, Reviewers: []forge.User{{ID: 1, Username: "ann"}, {ID: 2, Username: "bob"}}}}
	w := &Watcher{paths: p, gitlab: g, db: db, repo: NewRepository(db), now: func() time.Time { return time.Unix(100, 0) }}

	m, err := w.fetch(t.Context(), &target{URL: "https://gitlab.example/g/r/-/merge_requests/1", Key: "DEMO-1"}, "me")
	if err != nil || !slices.Equal(m.Reviewers, []string{"ann", "bob"}) {
		t.Fatalf("fetched reviewers %v: %v", m, err)
	}

	out, err := w.output(t.Context(), nil, []MR{*m}, nil)
	if err != nil || len(out.MRs) != 1 || !slices.Equal(out.MRs[0].Reviewers, []string{"ann", "bob"}) ||
		!slices.Equal(out.MRs[0].ReviewerPick, []string{"cat"}) {
		t.Fatalf("output %+v: %v", out, err)
	}
}

func TestUnapprovedPersists(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	w := New(nil, nil, nil, NewRepository(db), db)

	for i, run := range []struct {
		approvers, unapproved []string
		events                int
	}{
		{approvers: []string{"bob"}},
		{unapproved: []string{"bob"}, events: 1},
		{unapproved: []string{"bob"}},
		{approvers: []string{"eve"}, events: 1},
	} {
		m := opened()
		m.Key, m.ApprovedBy = "DEMO-1", run.approvers

		out, rerr := w.record(t.Context(), []MR{m}, nil)
		if rerr != nil {
			t.Fatal(rerr)
		}

		prev, serr := w.repo.Snapshots(t.Context())
		if serr != nil {
			t.Fatal(serr)
		}

		if got := prev[url].Unapproved; !slices.Equal(got, run.unapproved) || len(out["DEMO-1"]) != run.events {
			t.Errorf("run %d: unapproved %v, events %v; want %v, %d", i, got, out["DEMO-1"], run.unapproved, run.events)
		}
	}
}

func checkCounts(t *testing.T, w *Watcher, pending, fresh int) {
	t.Helper()

	p, err := w.repo.Pending(t.Context())
	if err != nil || len(p["DEMO-1"]) != pending {
		t.Fatalf("pending %v, %v; want %d", p, err, pending)
	}

	f, err := w.repo.Fresh(t.Context())
	if err != nil || len(f["DEMO-1"]) != fresh {
		t.Fatalf("fresh %v, %v; want %d", f, err, fresh)
	}
}

func TestOpenThreadsKeepsWholeNotes(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("the loop reads the budget once. ", 30)
	d := &forge.Discussion{ID: "d1", Notes: []forge.Note{
		{ID: 1, Author: forge.User{Username: "ann"}, Body: long + "end-one"},
		{ID: 2, Author: forge.User{Username: "bob"}, Body: long + "end-two"},
	}}

	body := thread(d, &d.Notes[1]).Body
	if !strings.Contains(body, "end-one") || !strings.Contains(body, "end-two") || len(body) < 2*len(long) {
		t.Fatalf("the thread body was cut: %d bytes", len(body))
	}
}

func TestOpenThreads(t *testing.T) {
	t.Parallel()

	note := func(id int64, who, at string) forge.Note {
		return forge.Note{ID: id, Author: forge.User{Username: who}, Body: fmt.Sprintf("n%d", id), CreatedAt: at}
	}
	system := func(n forge.Note) forge.Note {
		n.System = true

		return n
	}
	diff := func(id string, notes ...forge.Note) forge.Discussion {
		notes[0].Resolvable = true

		return forge.Discussion{ID: id, Notes: notes}
	}
	general := func(id string, notes ...forge.Note) forge.Discussion {
		return forge.Discussion{ID: id, IndividualNote: len(notes) == 1, Notes: notes}
	}

	comment := general("g1", note(1, "bob", "10:00"))

	for name, tc := range map[string]struct {
		in   []forge.Discussion
		want map[string]int64 // the open discussions and their last notes
	}{
		"my later reply in a diff thread":  {[]forge.Discussion{comment, diff("d1", note(2, "bob", "09:00"), note(3, "me", "11:00"))}, map[string]int64{"g1": 1}},
		"a system note of my later push":   {[]forge.Discussion{comment, general("s1", system(note(2, "me", "11:00")))}, map[string]int64{"g1": 1}},
		"my later general note":            {[]forge.Discussion{comment, general("g2", note(2, "me", "11:00"))}, map[string]int64{}},
		"a reply after mine in a general":  {[]forge.Discussion{general("g1", note(1, "bob", "10:00"), note(2, "me", "11:00"), note(3, "bob", "12:00"))}, map[string]int64{"g1": 3}},
		"my last word in a general":        {[]forge.Discussion{general("g1", note(1, "bob", "10:00"), note(2, "me", "11:00"))}, map[string]int64{}},
		"a bot and a system general note":  {[]forge.Discussion{general("g1", note(1, "project_7_bot_ab", "10:00")), general("g2", system(note(2, "bob", "10:00")))}, map[string]int64{}},
		"a bot after a general comment":    {[]forge.Discussion{general("g1", note(1, "bob", "10:00"), note(2, "project_7_bot_ab", "11:00"))}, map[string]int64{"g1": 1}},
		"my push after a diff thread note": {[]forge.Discussion{diff("d1", note(1, "bob", "10:00"), system(note(2, "me", "11:00")))}, map[string]int64{"d1": 1}},
	} {
		got := map[string]int64{}

		for _, o := range OpenThreads(tc.in, "me") {
			got[o.Discussion] = o.Note

			if o.Last != "bob" || o.Discussion == "d1" && o.Body != "bob: n1" {
				t.Errorf("%s: last %q, body %q", name, o.Last, o.Body)
			}
		}

		if !maps.Equal(got, tc.want) {
			t.Errorf("%s: open %v, want %v", name, got, tc.want)
		}
	}
}

func TestFirstSeenMRReportsThreads(t *testing.T) {
	t.Parallel()

	m := opened()
	m.Key, m.ApprovedBy, m.Todo = "DEMO-1", []string{"bob"}, []Thread{{ID: 7, Note: 9, Last: "bob"}}
	m.Pipeline = nil

	w := &Watcher{}

	got := w.events(t.Context(), []MR{m}, nil, false)[0]
	if len(got) != 1 || got[0].Kind != KindThread || !got[0].Action {
		t.Errorf("events of a first-seen MR %+v, want its open thread", got)
	}

	if got = w.events(t.Context(), []MR{m}, nil, true)[0]; len(got) != 0 {
		t.Errorf("events of the first run %+v, want none", got)
	}
}

func TestTuneSetsTheWaits(t *testing.T) {
	t.Parallel()

	w := (&Watcher{repo: &Repository{}}).Tune(time.Hour, 2*time.Hour, 3*time.Hour)
	if w.keep != time.Hour || w.repo.goneGrace != 2*time.Hour || w.pilotWait != 3*time.Hour {
		t.Errorf("keep %s, gone grace %s, pilot wait %s; want 1h, 2h, 3h", w.keep, w.repo.goneGrace, w.pilotWait)
	}
}

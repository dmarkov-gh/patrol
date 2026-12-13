package mrwatch

import (
	"context"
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

	body := thread(d).Body
	if !strings.Contains(body, "end-one") || !strings.Contains(body, "end-two") || len(body) < 2*len(long) {
		t.Fatalf("the thread body was cut: %d bytes", len(body))
	}
}

func TestTuneSetsTheWaits(t *testing.T) {
	t.Parallel()

	w := (&Watcher{repo: &Repository{}}).Tune(time.Hour, 2*time.Hour, 3*time.Hour)
	if w.keep != time.Hour || w.repo.goneGrace != 2*time.Hour || w.pilotWait != 3*time.Hour {
		t.Errorf("keep %s, gone grace %s, pilot wait %s; want 1h, 2h, 3h", w.keep, w.repo.goneGrace, w.pilotWait)
	}
}

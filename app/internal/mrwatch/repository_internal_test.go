package mrwatch

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

func TestReplaceSnapshotsKeep(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	r := NewRepository(db)
	ctx := t.Context()
	other := opened()
	other.URL = "https://gitlab.example/acme/backend/demo/-/merge_requests/3"

	replace := func(mrs []MR, keep []string) map[string]Snapshot {
		t.Helper()

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}

		if rerr := r.ReplaceSnapshots(ctx, tx, mrs, keep); rerr != nil {
			t.Fatal(rerr)
		}

		if cerr := tx.Commit(); cerr != nil {
			t.Fatal(cerr)
		}

		got, err := r.Snapshots(ctx)
		if err != nil {
			t.Fatal(err)
		}

		return got
	}

	withID := opened()
	withID.PipelineID = 42

	if got := replace([]MR{withID, other}, nil); len(got) != 2 || got[withID.URL].PipelineID != 42 {
		t.Fatalf("two snapshots with the pipeline id, got %+v", got)
	}

	if got := replace([]MR{opened()}, []string{other.URL}); len(got) != 2 {
		t.Fatalf("kept url dropped: %v", got)
	}

	if got := replace([]MR{opened()}, nil); len(got) != 1 {
		t.Fatalf("stale url kept: %v", got)
	}
}

func TestRetriedPipelineFailsAgain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	r := NewRepository(db)
	ctx := t.Context()
	m := opened()
	m.Pipeline, m.PipelineID = new("failed"), 10

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	if rerr := r.ReplaceSnapshots(ctx, tx, []MR{m}, nil); rerr != nil {
		t.Fatal(rerr)
	}

	if cerr := tx.Commit(); cerr != nil {
		t.Fatal(cerr)
	}

	if rerr := r.Retried(ctx, m.URL); rerr != nil {
		t.Fatal(rerr)
	}

	got, err := r.Snapshots(ctx)
	if err != nil {
		t.Fatal(err)
	}

	prev := got[m.URL]
	if !slices.ContainsFunc(m.Events(&prev), func(e Event) bool { return e.Kind == KindCIFailed }) {
		t.Fatalf("no ci-failed after a retry, snapshot %+v", prev)
	}
}

func addEvents(t *testing.T, db *sql.DB, r *Repository, m *MR, events []Event, now time.Time) {
	t.Helper()

	ctx := t.Context()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err = r.AddEvents(ctx, tx, m, events, now); err != nil {
		t.Fatal(err)
	}

	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestPruneDropsSeenAndGoneEvents(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	r := NewRepository(db)
	ctx := t.Context()
	now := time.Now()
	old := now.Add(-EventRetention - time.Hour)

	if _, err = db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('LIVE-1')`); err != nil {
		t.Fatal(err)
	}

	addEvents(t, db, r, &MR{Key: "LIVE-1"}, []Event{{Text: "seen"}, {Text: "unseen"}}, old)
	addEvents(t, db, r, &MR{Key: "LIVE-1"}, []Event{{Text: "recent"}}, now)
	addEvents(t, db, r, &MR{Key: "GONE-1"}, []Event{{Text: "gone"}}, old)
	addEvents(t, db, r, &MR{Key: "NEW-1"}, []Event{{Text: "no row yet"}}, now)

	if _, err = db.ExecContext(ctx, `UPDATE mr_event SET seen_at = 1 WHERE text = 'seen'`); err != nil {
		t.Fatal(err)
	}

	if n, serr := r.StaleEvents(ctx, now, EventRetention); serr != nil || n != 2 {
		t.Fatalf("stale %d, %v; want the seen old event and the gone task's", n, serr)
	}

	err = store.Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error { return r.Prune(ctx, tx, now, EventRetention) })
	if err != nil {
		t.Fatal(err)
	}

	left, err := store.All(ctx, db, func(s store.Scanner) (string, error) {
		var text string

		serr := s.Scan(&text)

		return text, serr
	}, `SELECT text FROM mr_event ORDER BY id`)
	if err != nil || !slices.Equal(left, []string{"unseen", "recent", "no row yet"}) {
		t.Errorf("events left %v, %v; want the unseen, the recent and the one of a task with no row yet", left, err)
	}
}

func TestSeenUpTo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	r := NewRepository(db)
	ctx := t.Context()
	now := time.Unix(100, 0)

	addEvents(t, db, r, &MR{Key: "DEMO-1", URL: "u"}, []Event{{Text: "a"}, {Text: "b"}}, now)

	fresh, err := r.Fresh(ctx)
	if err != nil || len(fresh["DEMO-1"]) != 2 {
		t.Fatalf("fresh %v, %v", fresh, err)
	}

	if err = r.Seen(ctx, "DEMO-1", fresh["DEMO-1"][0].ID, now); err != nil {
		t.Fatal(err)
	}

	if fresh, _ = r.Fresh(ctx); len(fresh["DEMO-1"]) != 1 || fresh["DEMO-1"][0].Text != "b" {
		t.Fatalf("second event not left fresh: %v", fresh)
	}

	if err = r.Seen(ctx, "DEMO-1", 0, now); err != nil {
		t.Fatal(err)
	}

	if fresh, _ = r.Fresh(ctx); len(fresh["DEMO-1"]) != 0 {
		t.Fatalf("zero upTo left events fresh: %v", fresh)
	}
}

func TestGoneGraceFollowsTheSetting(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	r := NewRepository(db)
	ctx := t.Context()
	now := time.Now()

	addEvents(t, db, r, &MR{Key: "NEW-1"}, []Event{{Text: "two hours old"}}, now.Add(-2*time.Hour))

	if n, serr := r.StaleEvents(ctx, now, EventRetention); serr != nil || n != 0 {
		t.Fatalf("stale %d, %v; want none inside the default grace", n, serr)
	}

	if n, serr := r.WithGoneGrace(time.Hour).StaleEvents(ctx, now, EventRetention); serr != nil || n != 1 {
		t.Errorf("stale %d, %v; want the event past a one hour grace", n, serr)
	}
}

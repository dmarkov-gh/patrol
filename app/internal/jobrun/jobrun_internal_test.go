package jobrun

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

type row struct {
	job, owner, feature, status, errText string
	started, took                        int64
	ended                                sql.NullInt64
}

func open(t *testing.T) (*Repository, *sql.DB) {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return NewRepository(db), db
}

func rowOf(t *testing.T, db *sql.DB, id int64) row {
	t.Helper()

	var r row

	err := db.QueryRowContext(t.Context(), `SELECT job, owner, feature, started, ended, took, status, error FROM job_run WHERE id = ?`, id).
		Scan(&r.job, &r.owner, &r.feature, &r.started, &r.ended, &r.took, &r.status, &r.errText)
	if err != nil {
		t.Fatal(err)
	}

	return r
}

func TestRepositoryLifecycle(t *testing.T) {
	t.Parallel()

	repo, db := open(t)
	start := time.Unix(1_000, 0)

	id, err := repo.Open(t.Context(), "mrs", "patrol", "tasks", start)
	if err != nil {
		t.Fatal(err)
	}

	want := row{job: "mrs", owner: "patrol", feature: "tasks", status: StatusRunning, started: 1_000}
	if got := rowOf(t, db, id); got != want {
		t.Fatalf("open row %+v, want %+v", got, want)
	}

	if err = repo.Finish(t.Context(), id, StatusFailed, "boom", start.Add(3*time.Second), 3*time.Second); err != nil {
		t.Fatal(err)
	}

	want = row{job: "mrs", owner: "patrol", feature: "tasks", status: StatusFailed, errText: "boom", started: 1_000, took: 3_000,
		ended: sql.NullInt64{Int64: 1_003, Valid: true}}
	if got := rowOf(t, db, id); got != want {
		t.Fatalf("finished row %+v, want %+v", got, want)
	}
}

func TestFinishKeepsEndedRow(t *testing.T) {
	t.Parallel()

	repo, db := open(t)
	start := time.Unix(1_000, 0)

	id, err := repo.Open(t.Context(), "mrs", "patrol", "tasks", start)
	if err != nil {
		t.Fatal(err)
	}

	for _, status := range []string{StatusFailed, StatusDone} {
		if err = repo.Finish(t.Context(), id, status, status, start.Add(time.Second), time.Second); err != nil {
			t.Fatal(err)
		}
	}

	if got := rowOf(t, db, id); got.status != StatusFailed || got.errText != StatusFailed {
		t.Fatalf("a finished row changed: %+v", got)
	}
}

func TestMarkLost(t *testing.T) {
	t.Parallel()

	repo, db := open(t)
	start := time.Unix(1_000, 0)

	open1, _ := repo.Open(t.Context(), "robots", "patrol", "patrol", start)
	open2, _ := repo.Open(t.Context(), "web", "patrol", "patrol", start)
	done, _ := repo.Open(t.Context(), "mrs", "patrol", "tasks", start)

	if err := repo.Finish(t.Context(), done, StatusDone, "", start.Add(time.Second), time.Second); err != nil {
		t.Fatal(err)
	}

	n, err := repo.MarkLost(t.Context(), start.Add(time.Minute))
	if err != nil || n != 2 {
		t.Fatalf("lost %d, %v; want 2", n, err)
	}

	for _, id := range []int64{open1, open2} {
		if got := rowOf(t, db, id); got.status != StatusLost || got.ended.Int64 != 1_060 || got.took != 60_000 {
			t.Errorf("row %d %+v, want lost", id, got)
		}
	}

	if got := rowOf(t, db, done); got.status != StatusDone || got.took != 1_000 {
		t.Errorf("finished row %+v changed", got)
	}
}

func TestMarkLostSkipsRowsWithAPid(t *testing.T) {
	t.Parallel()

	repo, db := open(t)
	start := time.Unix(1_000, 0)

	detached, _ := repo.Open(t.Context(), "keeper/check", "keeper", "patrol", start)
	plain, _ := repo.Open(t.Context(), "web", "patrol", "patrol", start)

	if err := repo.Detach(t.Context(), detached, 42, "/spool/1", start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	n, err := repo.MarkLost(t.Context(), start.Add(time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("lost %d, %v; want 1", n, err)
	}

	if got := rowOf(t, db, detached); got.status != StatusRunning {
		t.Errorf("detached row %+v, want running", got)
	}

	if got := rowOf(t, db, plain); got.status != StatusLost {
		t.Errorf("plain row %+v, want lost", got)
	}
}

func TestCloseRunning(t *testing.T) {
	t.Parallel()

	repo, db := open(t)
	start := time.Unix(1_000, 0)

	loop1, _ := repo.Open(t.Context(), "web", "patrol", "patrol", start)
	loop2, _ := repo.Open(t.Context(), "inbox", "patrol", "patrol", start)
	other, _ := repo.Open(t.Context(), "mrs", "patrol", "tasks", start)
	detached, _ := repo.Open(t.Context(), "web", "patrol", "patrol", start)
	finished, _ := repo.Open(t.Context(), "web", "patrol", "patrol", start)

	noErrAt(t, repo.Detach(t.Context(), detached, 42, "/spool/1", start))
	noErrAt(t, repo.Finish(t.Context(), finished, StatusFailed, "boom", start.Add(time.Second), time.Second))

	n, err := repo.CloseRunning(t.Context(), nil, start.Add(time.Minute))
	noErrAt(t, err)

	if n != 0 {
		t.Fatalf("closed %d for no jobs; want 0", n)
	}

	n, err = repo.CloseRunning(t.Context(), []string{"web", "inbox"}, start.Add(time.Minute))
	noErrAt(t, err)

	if n != 2 {
		t.Fatalf("closed %d; want 2", n)
	}

	for _, id := range []int64{loop1, loop2} {
		if got := rowOf(t, db, id); got.status != StatusDone || got.ended.Int64 != 1_060 || got.took != 60_000 {
			t.Errorf("row %d %+v, want done", id, got)
		}
	}

	for id, want := range map[int64]string{other: StatusRunning, detached: StatusRunning, finished: StatusFailed} {
		if got := rowOf(t, db, id); got.status != want {
			t.Errorf("row %d %+v, want %s", id, got, want)
		}
	}
}

func noErrAt(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// pruneCountsStale wants one stale run before the cutoff, which is not the running run nor the newest of each job, and
// Prune to drop that many.
func pruneCountsStale(t *testing.T, repo *Repository, cutoff time.Time) {
	t.Helper()

	stale, err := repo.Stale(t.Context(), cutoff)
	if err != nil || stale != 1 {
		t.Fatalf("stale %d, %v; want 1: not the running run nor the newest of each job", stale, err)
	}

	n, err := repo.Prune(t.Context(), cutoff)
	if err != nil || n != stale {
		t.Fatalf("pruned %d, %v; want the %d counted", n, err, stale)
	}
}

func TestPrune(t *testing.T) {
	t.Parallel()

	repo, db := open(t)
	old, recent := time.Unix(1_000, 0), time.Unix(5_000, 0)

	oldDone, _ := repo.Open(t.Context(), "mrs", "patrol", "tasks", old)
	oldRunning, _ := repo.Open(t.Context(), "web", "patrol", "patrol", old)
	newDone, _ := repo.Open(t.Context(), "mrs", "patrol", "tasks", recent)

	for _, id := range []int64{oldDone, newDone} {
		if err := repo.Finish(t.Context(), id, StatusDone, "", recent, time.Second); err != nil {
			t.Fatal(err)
		}
	}

	pruneCountsStale(t, repo, time.Unix(2_000, 0))

	var (
		left int
		err  error
	)

	if err = db.QueryRowContext(t.Context(), `SELECT count(*) FROM job_run WHERE id IN (?, ?)`, oldRunning, newDone).Scan(&left); err != nil || left != 2 {
		t.Fatalf("running and recent rows left: %d, %v; want 2", left, err)
	}

	if err = db.QueryRowContext(t.Context(), `SELECT count(*) FROM job_run WHERE id = ?`, oldDone).Scan(&left); err != nil || left != 0 {
		t.Fatalf("old finished row left: %d, %v", left, err)
	}
}

func TestAddEndedRun(t *testing.T) {
	t.Parallel()

	repo, db := open(t)
	start := time.Unix(1_000, 0)

	noErrAt(t, repo.Add(t.Context(), "mrs", "patrol", "tasks", StatusFailed, "boom", start, start.Add(3*time.Second)))

	var id int64

	noErrAt(t, db.QueryRowContext(t.Context(), `SELECT id FROM job_run`).Scan(&id))

	got := rowOf(t, db, id)
	if got.status != StatusFailed || got.errText != "boom" || got.started != 1_000 || got.ended.Int64 != 1_003 || got.took != 3000 {
		t.Errorf("row %+v", got)
	}
}

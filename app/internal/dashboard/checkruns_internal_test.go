package dashboard

import (
	"database/sql"
	"reflect"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/web"
)

func TestSaveCheckRunsPrunes(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	ctx := t.Context()
	start := time.Unix(1000, 0)

	saveCheckRuns(t, db, []checks.Attempt{{Name: "docker", State: checks.Up, At: start, OK: true}})

	const total = 150

	changes := map[int]bool{3: true, 20: true, 140: true}
	attempts := make([]checks.Attempt, 0, total)

	for i := range total {
		attempts = append(attempts, checks.Attempt{Name: "internet", State: checks.Up, At: start.Add(time.Duration(i) * 30 * time.Second),
			OK: true, Changed: changes[i]})
	}

	saveCheckRuns(t, db, attempts[:total/2])
	saveCheckRuns(t, db, attempts[total/2:])

	var changed, plain, oldest, others int

	err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM check_run WHERE name = 'internet' AND changed = 1),
		(SELECT count(*) FROM check_run WHERE name = 'internet' AND changed = 0),
		(SELECT min(at) FROM check_run WHERE name = 'internet' AND changed = 0),
		(SELECT count(*) FROM check_run WHERE name = 'docker')`).Scan(&changed, &plain, &oldest, &others)
	if err != nil {
		t.Fatal(err)
	}

	// The newest 100 plain attempts of 147 start after the 47 oldest plain ones, which skip the changes at 3 and 20.
	wantOldest := start.Add(49 * 30 * time.Second).Unix()
	if changed != len(changes) || plain != CheckRunKeep || int64(oldest) != wantOldest || others != 1 {
		t.Errorf("kept %d changes, %d plain from %d, %d of another check; want %d, %d from %d, 1",
			changed, plain, oldest, others, len(changes), CheckRunKeep, wantOldest)
	}
}

func saveCheckRuns(t *testing.T, db *sql.DB, attempts []checks.Attempt) {
	t.Helper()

	if err := SaveCheckRuns(t.Context(), db, attempts, CheckRunKeep); err != nil {
		t.Fatal(err)
	}
}

func TestCheckStates(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	rows := []web.CheckRow{{Name: "net", State: "unknown"}, {Name: "docker", State: "up", Output: "ok"}}
	if err := SaveCheckStates(t.Context(), db, rows); err != nil {
		t.Fatal(err)
	}

	if err := SaveCheckStates(t.Context(), db, rows[:1]); err != nil {
		t.Fatal(err)
	}

	got := LoadCheckStates(t.Context(), db)
	if len(got) != 1 || got[0].Name != "net" || got[0].State != "unknown" {
		t.Errorf("check states %+v", got)
	}
}

func TestCheckRunLogPages(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	ctx := t.Context()
	at := time.Unix(1000, 0)

	attempts := make([]checks.Attempt, 0, web.CheckRunsPage+6)
	attempts = append(attempts, checks.Attempt{Name: "docker", State: checks.Up, At: at, OK: true})

	for i := range web.CheckRunsPage + 5 {
		attempts = append(attempts, checks.Attempt{Name: "internet", State: checks.Down, At: at.Add(time.Duration(i) * time.Second),
			Output: "refused", Changed: i == 0})
	}

	saveCheckRuns(t, db, attempts)

	read := func(check string, before int64) *web.CheckRunPage {
		t.Helper()

		page, err := CheckRunLog{DB: db}.CheckRuns(ctx, check, before)
		if err != nil {
			t.Fatal(err)
		}

		return page
	}

	if none := read("nothing", 0); !reflect.DeepEqual(none, &web.CheckRunPage{Runs: []web.CheckRun{}}) {
		t.Errorf("unknown check %+v, want an empty page", none)
	}

	first := read("internet", 0)
	newest := web.CheckRun{ID: int64(len(attempts)), At: at.Add((web.CheckRunsPage + 4) * time.Second).Unix(), State: "down",
		Output: "refused"}

	if len(first.Runs) != web.CheckRunsPage || first.Total != web.CheckRunsPage+5 || first.Runs[0] != newest {
		t.Fatalf("first page %d of %d, newest %+v; want %d of %d, newest %+v",
			len(first.Runs), first.Total, first.Runs[0], web.CheckRunsPage, web.CheckRunsPage+5, newest)
	}

	rest := read("internet", first.Runs[len(first.Runs)-1].ID)
	if len(rest.Runs) != 5 || rest.Runs[4] != (web.CheckRun{ID: 2, At: at.Unix(), State: "down", Output: "refused", Changed: true}) {
		t.Errorf("next page %+v, want the 5 oldest ending with the change", rest.Runs)
	}
}

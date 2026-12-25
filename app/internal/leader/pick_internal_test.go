package leader

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
)

func TestPickRespectsSlots(t *testing.T) {
	t.Parallel()

	ctx, db := t.Context(), pickDB(t)

	var started []string

	p := &Picker{DB: db, Startable: func(s string) bool { return s == "To Do" || s == "In Progress" },
		Start: func(ctx context.Context, key string) error {
			started = append(started, key)
			_, err := db.ExecContext(ctx, `INSERT INTO task (key) VALUES (?)`, key)

			return err
		}}

	if got, err := p.Pick(ctx, 3); err != nil || got != nil {
		t.Fatalf("intake off picked %v %v", got, err)
	}

	if err := (&Intake{DB: db}).Set(ctx, Foreman, true, "user"); err != nil {
		t.Fatal(err)
	}

	if got, err := p.Pick(ctx, 3); err != nil || !slices.Equal(got, []string{"P-5", "P-2"}) {
		t.Fatalf("first pick %v %v", got, err)
	}

	if got, err := p.Pick(ctx, 3); err != nil || got != nil || len(started) != 2 {
		t.Fatalf("full slots picked %v %v, started %v", got, err, started)
	}
}

func TestPickSkipsFailedStart(t *testing.T) {
	t.Parallel()

	ctx, db := t.Context(), pickDB(t)

	if err := (&Intake{DB: db}).Set(ctx, Foreman, true, "user"); err != nil {
		t.Fatal(err)
	}

	p := &Picker{DB: db, Startable: func(s string) bool { return s == "To Do" || s == "In Progress" },
		Start: func(ctx context.Context, key string) error {
			if key == "P-5" {
				return errors.New("boom")
			}

			_, err := db.ExecContext(ctx, `INSERT INTO task (key) VALUES (?)`, key)

			return err
		}}

	got, err := p.Pick(ctx, 3)
	if err == nil || !strings.Contains(err.Error(), "P-5") || !slices.Equal(got, []string{"P-2", "P-1"}) {
		t.Fatalf("picked %v, err %v", got, err)
	}
}

// pickDB holds five issues in Jira order and three tasks, of which only the first takes a slot: one is held, one done.
func pickDB(t *testing.T) *sql.DB {
	t.Helper()

	root := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), DB: filepath.Join(root, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for k, row := range [][2]string{{"P-5", "To Do"}, {"P-3", "Backlog"}, {"P-2", "In Progress"}, {"P-1", "To Do"}, {"P-4", "To Do"}} {
		if _, err = db.ExecContext(t.Context(), `INSERT INTO jira_issue (key, summary, status, open, rank) VALUES (?, '', ?, 1, ?)`,
			row[0], row[1], k); err != nil {
			t.Fatal(err)
		}
	}

	for _, q := range []string{`INSERT INTO task (key) VALUES ('P-9')`, `INSERT INTO task (key, hold) VALUES ('P-8', 'why')`,
		`INSERT INTO task (key, stage) VALUES ('P-7', 'done')`} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func TestPickSkipsBlocked(t *testing.T) {
	t.Parallel()

	ctx, db := t.Context(), pickDB(t)

	if err := (&Intake{DB: db}).Set(ctx, Foreman, true, "user"); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO jira_epic_child (key, epic, summary, status, mine, blocked_by, rank)
		VALUES ('P-5', 'E-1', '', 'To Do', 1, '["P-0"]', 0)`); err != nil {
		t.Fatal(err)
	}

	p := &Picker{DB: db, Startable: func(s string) bool { return s == "To Do" || s == "In Progress" },
		Start: func(ctx context.Context, key string) error {
			_, err := db.ExecContext(ctx, `INSERT INTO task (key) VALUES (?)`, key)

			return err
		}}

	if got, err := p.Pick(ctx, 2); err != nil || !slices.Equal(got, []string{"P-2"}) {
		t.Fatalf("blocked pick %v %v", got, err)
	}

	if _, err := db.ExecContext(ctx, `UPDATE jira_epic_child SET blocked_by = '[]'`); err != nil {
		t.Fatal(err)
	}

	if got, err := p.Pick(ctx, 3); err != nil || !slices.Equal(got, []string{"P-5"}) {
		t.Fatalf("unblocked pick %v %v", got, err)
	}
}

func TestPickSkipsHeldQueued(t *testing.T) {
	t.Parallel()

	ctx, db := t.Context(), pickDB(t)

	if err := (&Intake{DB: db}).Set(ctx, Foreman, true, "user"); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO mark (name, value, at) VALUES (?, 'why', 0)`,
		tasks.AutostartHoldMark+"P-5"); err != nil {
		t.Fatal(err)
	}

	p := &Picker{DB: db, Startable: func(s string) bool { return s == "To Do" || s == "In Progress" },
		Start: func(ctx context.Context, key string) error {
			_, err := db.ExecContext(ctx, `INSERT INTO task (key) VALUES (?)`, key)

			return err
		}}

	if got, err := p.Pick(ctx, 2); err != nil || !slices.Equal(got, []string{"P-2"}) {
		t.Fatalf("held pick %v %v", got, err)
	}

	if _, err := db.ExecContext(ctx, `DELETE FROM mark WHERE name = ?`, tasks.AutostartHoldMark+"P-5"); err != nil {
		t.Fatal(err)
	}

	if got, err := p.Pick(ctx, 3); err != nil || !slices.Equal(got, []string{"P-5"}) {
		t.Fatalf("unheld pick %v %v", got, err)
	}
}

func TestPickIgnoresStoppedTasks(t *testing.T) {
	t.Parallel()

	ctx, db := t.Context(), pickDB(t)

	if err := (&Intake{DB: db}).Set(ctx, Foreman, true, "user"); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO task (key, run) VALUES ('P-4', 'stop')`); err != nil {
		t.Fatal(err)
	}

	var started []string

	p := &Picker{DB: db, Startable: func(s string) bool { return s == "To Do" || s == "In Progress" },
		Start: func(ctx context.Context, key string) error {
			started = append(started, key)
			_, err := db.ExecContext(ctx, `INSERT INTO task (key) VALUES (?)`, key)

			return err
		}}

	if got, err := p.Pick(ctx, 3); err != nil || !slices.Equal(got, []string{"P-5", "P-2"}) || slices.Contains(started, "P-4") {
		t.Fatalf("a stopped task took a slot or was restarted: %v %v", got, err)
	}
}

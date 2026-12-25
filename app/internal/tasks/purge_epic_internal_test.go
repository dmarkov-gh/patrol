package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/tasktracker"
)

// ledEpic is a Tasks leading the released epic DEMO-10, which has no task card, with one child card DEMO-11.
func ledEpic(t *testing.T, child string) (*Tasks, *epicTracker) {
	t.Helper()

	tk, _ := setupJira(t, map[string]string{})
	f := &epicTracker{epics: map[string]*tasktracker.Epic{"DEMO-10": {Children: []tasktracker.Child{{Key: "DEMO-11", Status: child}}}}}
	tk.SetTaskTracker(f)

	if err := os.MkdirAll(filepath.Dir(tk.epicFile("DEMO-10")), dirMode); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(tk.epicFile("DEMO-10"), []byte("# DEMO-10\n"), fileMode); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	if err := tk.cards.Create(ctx, &card.Card{Key: "DEMO-11", Status: "Done", Epic: "DEMO-10"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(tk.paths.Cards(), "DEMO-10"), dirMode); err != nil {
		t.Fatal(err)
	}

	sh(t, tk.paths.Work, "git init -q -b main && git add -A && git commit -q -m card")

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES ('DEMO-10', 'Done', 's', 0)`); err != nil {
		t.Fatal(err)
	}

	return tk, f
}

// A released epic loses both folders and its rows; an open child or a failed Jira read keeps it whole.
func TestPurgeLedEpic(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		child         string
		down, foreign bool
		kept          string
	}{
		"released":    {child: "Done"},
		"foreign":     {child: "To Do", foreign: true},
		"open child":  {child: "To Do", kept: "DEMO-11"},
		"failed read": {child: "Done", down: true, kept: errEpicDown.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			tk, f := ledEpic(t, c.child)
			if c.foreign {
				f.epics["DEMO-10"].Task = tasktracker.Task{Status: "Done", Foreign: true}
			}

			if c.down {
				f.epics = nil
			}

			err := tk.Purge(t.Context(), "DEMO-10", false, false)
			if c.kept == "" && err != nil || c.kept != "" && (!errors.Is(err, ErrKept) || !strings.Contains(err.Error(), c.kept)) {
				t.Fatalf("purge: %v", err)
			}

			checkEpicKept(t, tk, c.kept != "")
		})
	}
}

// A purge that fails on the way keeps epic.md, so the next one finishes it.
func TestPurgeLedEpicRunsAgain(t *testing.T) {
	t.Parallel()

	tk, _ := ledEpic(t, "Done")
	ctx := t.Context()

	for _, q := range []string{
		`INSERT INTO task (key, card) VALUES ('DEMO-10', 0)`,
		`CREATE TRIGGER stuck BEFORE DELETE ON task BEGIN SELECT RAISE(ABORT, 'stuck'); END`,
	} {
		if _, err := tk.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	if err := tk.Purge(ctx, "DEMO-10", false, false); err == nil || !tk.IsLedEpic("DEMO-10") {
		t.Fatalf("failed purge: %v, led %v", err, tk.IsLedEpic("DEMO-10"))
	}

	if _, err := tk.db.ExecContext(ctx, `DROP TRIGGER stuck`); err != nil {
		t.Fatal(err)
	}

	if err := tk.Purge(ctx, "DEMO-10", false, false); err != nil {
		t.Fatal(err)
	}

	checkEpicKept(t, tk, false)
}

// checkEpicKept checks the epic's folders, its child's header link, its rows and that _work is committed.
func checkEpicKept(t *testing.T, tk *Tasks, kept bool) {
	t.Helper()

	for _, dir := range []string{filepath.Dir(tk.epicFile("DEMO-10")), filepath.Join(tk.paths.Cards(), "DEMO-10")} {
		if _, serr := os.Stat(dir); (serr == nil) != kept {
			t.Errorf("%s: %v", dir, serr)
		}
	}

	header, err := os.ReadFile(tk.cardPath("DEMO-11"))
	if err != nil || strings.Contains(string(header), "epics/DEMO-10/epic.md") != kept {
		t.Errorf("child card %v:\n%s", err, header)
	}

	var rows int
	if err := tk.db.QueryRowContext(t.Context(), `SELECT count(*) FROM task WHERE key = 'DEMO-10'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}

	if !kept && rows != 0 {
		t.Errorf("%d rows left", rows)
	}

	if out, err := tk.workGit(t.Context(), "status", "--porcelain"); err != nil || strings.TrimSpace(out) != "" {
		t.Errorf("_work: %q, %v", out, err)
	}
}

// releasingEpic is an epicTracker that records the transition instead of failing it.
type releasingEpic struct {
	*epicTracker

	moved []string
}

func (f *releasingEpic) Transition(_ context.Context, key, to string) error {
	f.moved = append(f.moved, key+" "+to)

	return nil
}

// An epic releases without a task card once every child is done.
func TestReleaseLedEpic(t *testing.T) {
	t.Parallel()

	for child, released := range map[string]bool{"Done": true, "To Do": false} {
		t.Run(child, func(t *testing.T) {
			t.Parallel()

			tk, f := ledEpic(t, child)
			jira := &releasingEpic{epicTracker: f}
			tk.SetTaskTracker(jira)

			ctx := t.Context()
			if _, err := tk.db.ExecContext(ctx, `UPDATE jira_issue SET status = 'In Progress', open = 1`); err != nil {
				t.Fatal(err)
			}

			err := tk.Release(ctx, "DEMO-10")
			if released != (err == nil) || released != (len(jira.moved) == 1) {
				t.Fatalf("release: %v, moved %q", err, jira.moved)
			}

			var open bool
			if err := tk.db.QueryRowContext(ctx, `SELECT open FROM jira_issue WHERE key = 'DEMO-10'`).Scan(&open); err != nil || open == released {
				t.Errorf("cached open %v, %v", open, err)
			}
		})
	}
}

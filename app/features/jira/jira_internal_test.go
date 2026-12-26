package jira

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/autopilot"
	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/sdk"
	sdktracker "patrol/sdk/tasktracker"
)

var errSearch = errors.New("search failed")

// failingTracker fails the first read of a refresh.
type failingTracker struct{ sdktracker.Tracker }

func (failingTracker) Search(context.Context, string, int) ([]tasktracker.Task, error) {
	return nil, errSearch
}

type fakeHost struct {
	ran   []string
	swept int
	sweep func(context.Context)
}

func (h *fakeHost) RunNow(ids ...string) { h.ran = append(h.ran, ids...) }

func (h *fakeHost) SweepKept(ctx context.Context) {
	h.swept++

	if h.sweep != nil {
		h.sweep(ctx)
	}
}

func (h *fakeHost) TaskTracker() (sdktracker.Tracker, time.Duration) { return nil, 0 }

func testTasks(t *testing.T) (*paths.Paths, *sql.DB, *card.Cards, *tasks.Tasks) {
	t.Helper()

	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{}, p, db)

	return p, db, cards, tasks.New(p, db, session.New(p, db), nil, cards)
}

func TestRefresh(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		tracker sdktracker.Tracker
		err     error
		ran     []string
		swept   int
	}{
		"no Jira config": {ran: []string{sdk.JobSessionUpkeep}, swept: 1},
		"Jira fails":     {tracker: failingTracker{}, err: errSearch},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, _, _, tk := testTasks(t)
			tk.SetTaskTracker(c.tracker)

			h := &fakeHost{}

			err := New(h, Config{Tasks: tk}).refresh(t.Context())
			if !errors.Is(err, c.err) {
				t.Errorf("error %v, want %v", err, c.err)
			}

			if !slices.Equal(h.ran, c.ran) || h.swept != c.swept {
				t.Errorf("ran %v, swept %d, want %v and %d", h.ran, h.swept, c.ran, c.swept)
			}
		})
	}
}

func TestReadsWithoutTracker(t *testing.T) {
	t.Parallel()

	socket := func() (string, error) {
		t.Error("asked for the socket")

		return "", nil
	}

	if err := New(&fakeHost{}, Config{Socket: socket}).serveReads(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestJiraRefreshDoesNotPurge(t *testing.T) {
	t.Parallel()

	p, db, cards, tk := testTasks(t)
	ctx := t.Context()

	if err := cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "t", Status: "Done"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`UPDATE task SET stage = '` + tasks.StageRelease + `' WHERE key = 'DEMO-1'`,
		`INSERT INTO jira_issue (key, status, summary, open) VALUES ('DEMO-1', 'Finished', 's', 0)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := proc.Git(ctx, p.Work, "init", "-q"); err != nil {
		t.Fatal(err)
	}

	pilot := autopilot.New(p, db, cards, tk, nil, nil, nil)

	if err := New(&fakeHost{sweep: pilot.Sweep}, Config{Tasks: tk}).refresh(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := cards.Read(ctx, "DEMO-1"); err != nil {
		t.Errorf("card gone after the jira refresh: %v", err)
	}
}

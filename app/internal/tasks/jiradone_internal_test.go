package tasks

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"patrol/internal/card"
	"patrol/internal/jira"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

// fakeJira serves issue statuses and counts transition posts; unknown issues answer 404.
type fakeJira struct {
	mu     sync.Mutex
	status map[string]string
	posts  int
}

func (f *fakeJira) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	w := httptest.NewRecorder()
	path := strings.TrimPrefix(r.URL.Path, "/rest/api/3")

	switch {
	case strings.HasSuffix(path, "/transitions"):
		f.posts++

		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(path, "/issue/"):
		st, ok := f.status[strings.TrimPrefix(path, "/issue/")]
		if !ok {
			http.Error(w, `{"errorMessages":["no"]}`, http.StatusNotFound)

			break
		}

		_, _ = w.WriteString(`{"fields":{"status":{"name":"` + st + `"},"project":{"key":"DEMO"},"assignee":{"accountId":"other"}}}`)
	default:
		http.NotFound(w, r)
	}

	return w.Result(), nil
}

// setupJira is Tasks whose tracker is a fake Jira.
func setupJira(t *testing.T, status map[string]string) (*Tasks, *fakeJira) {
	t.Helper()

	f := &fakeJira{status: status}
	cfg := jira.Config{
		Site: "https://jira.test", Project: "DEMO", EmailCmd: []string{"echo", "me@x"}, TokenCmd: []string{"echo", "tok"},
		Statuses: tasktracker.Statuses{Done: []string{"Done", "Nixed"}},
	}
	cfg.Defaults()

	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	tk := New(p, db, session.New(p, db), nil, card.New(&card.Config{Tracker: cfg.Settings()}, p, db))
	tk.SetTaskTracker(jira.NewWithHTTP(&cfg, &http.Client{Transport: f}))

	return tk, f
}

// An uncached issue is done when Jira says so; a Jira error or an open status keeps it.
func TestJiraDoneAsksJira(t *testing.T) {
	t.Parallel()

	tk, _ := setupJira(t, map[string]string{"DEMO-1": "Done", "DEMO-2": "In Progress"})
	ctx := t.Context()

	for key, want := range map[string]bool{"DEMO-1": true, "DEMO-2": false, "DEMO-3": false, "OT-1": false} {
		if got := tk.jiraDone(ctx, key); got != want {
			t.Errorf("%s: done %v, want %v", key, got, want)
		}
	}

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES ('DEMO-2', 'Done', 's', 0)`); err != nil {
		t.Fatal(err)
	}

	if !tk.jiraDone(ctx, "DEMO-2") {
		t.Error("cached closed issue is not done")
	}
}

// An open search that returns a done status stores the issue closed; a non-done status stays open.
func TestStoreIssuesDoneStatusClosesOpen(t *testing.T) {
	t.Parallel()

	tk, _ := setupJira(t, map[string]string{})
	ctx := t.Context()

	batch := issueBatch{open: true, issues: []tasktracker.Task{{Key: "DEMO-1", Status: "Done"}, {Key: "DEMO-2", Status: "In Progress"}}}
	if err := tk.storeIssues(ctx, []issueBatch{batch}, map[string]issue{}, nil, nil); err != nil {
		t.Fatal(err)
	}

	if !tk.jiraDone(ctx, "DEMO-1") || tk.jiraDone(ctx, "DEMO-2") {
		t.Error("want DEMO-1 done and DEMO-2 not done")
	}

	var open bool
	if err := tk.db.QueryRowContext(ctx, `SELECT open FROM jira_issue WHERE key = 'DEMO-2'`).Scan(&open); err != nil || !open {
		t.Errorf("DEMO-2 open %v, %v; want open", open, err)
	}
}

// Releasing an issue Jira already shows as finished makes no transition and still marks the card.
func TestReleaseAlreadyReleased(t *testing.T) {
	t.Parallel()

	tk, f := setupJira(t, map[string]string{"DEMO-1": "Done"})
	ctx := t.Context()

	if err := tk.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "t", Status: "In Progress"}, ""); err != nil {
		t.Fatal(err)
	}

	if err := tk.Release(ctx, "DEMO-1"); err != nil {
		t.Fatalf("release: %v", err)
	}

	if f.posts != 0 {
		t.Errorf("%d transitions posted", f.posts)
	}

	c, err := tk.cards.Read(ctx, "DEMO-1")
	if err != nil || c.Status != "Done" {
		t.Errorf("card status %q, %v", c.Status, err)
	}
}

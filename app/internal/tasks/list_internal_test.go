package tasks

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

// listFixture holds issues K-1 and K-2 and ended sessions of both, of an issue without a task and of K-9, which has
// neither a card nor a cached issue.
func listFixture(t *testing.T) *Tasks {
	t.Helper()

	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	ss := session.New(p, db)
	ctx := t.Context()

	_, err = db.ExecContext(ctx, `INSERT INTO jira_issue (key, summary, status, open) VALUES ('K-1', 's', 'To Do', 1), ('K-2', 's', 'To Do', 1)`)
	if err != nil {
		t.Fatal(err)
	}

	for _, s := range []*session.Session{
		{Name: "K-1", Kind: session.KindPlanner, Task: "K-1", State: session.StateEnded, StartedAt: 1},
		{Name: "item:1:coder:1", Kind: session.KindStep, Task: "K-1", State: session.StateEnded, StartedAt: 2},
		{Name: "chat-K-2", Kind: session.KindChat, Task: "K-2", State: session.StateEnded, StartedAt: 3},
		{Name: "item:2:coder:1", Kind: session.KindStep, Task: "K-2", State: session.StateEnded, StartedAt: 4},
		{Name: "item:3:coder:1", Kind: session.KindStep, State: session.StateEnded, StartedAt: 5},
		{Name: "K-9", Kind: session.KindPlanner, Task: "K-9", State: session.StateEnded, StartedAt: 6},
	} {
		if err = ss.Put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	return New(p, db, ss, nil, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db))
}

func TestListKeepsOnlyOwnSessions(t *testing.T) {
	t.Parallel()

	got, err := listFixture(t).List(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := map[string][]string{"K-1": {"K-1", "item:1:coder:1"}, "K-2": {"chat-K-2", "item:2:coder:1"}}
	if len(got) != len(want) {
		t.Fatalf("tasks %+v, want %d", got, len(want))
	}

	for i := range got {
		if names := sessionNames(&got[i]); !slices.Equal(names, want[got[i].Key]) {
			t.Errorf("%s sessions %v, want %v", got[i].Key, names, want[got[i].Key])
		}
	}

	if !got[0].PlannerRan || got[1].PlannerRan {
		t.Errorf("PlannerRan: K-1 %v, K-2 %v", got[0].PlannerRan, got[1].PlannerRan)
	}
}

func TestSetHoldQueued(t *testing.T) {
	t.Parallel()

	tk := listFixture(t)
	ctx := t.Context()

	hold := func() string {
		t.Helper()

		list, err := tk.List(ctx)
		if err != nil {
			t.Fatal(err)
		}

		i := slices.IndexFunc(list, func(x Task) bool { return x.Key == "K-1" })

		return list[i].Hold
	}

	for _, reason := range []string{"why", "", ""} {
		if err := tk.SetHold(ctx, "K-1", reason, "user"); err != nil {
			t.Fatalf("hold %q: %v", reason, err)
		}

		if got := hold(); got != reason {
			t.Fatalf("held %q, want %q", got, reason)
		}
	}

	if rows, err := tk.StageMap(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("task rows %v %v", rows, err)
	}

	for _, reason := range []string{"why", ""} {
		if err := tk.SetHold(ctx, "K-7", reason, "user"); !errors.Is(err, ErrNoTask) {
			t.Fatalf("unknown key, hold %q: %v", reason, err)
		}
	}
}

func TestRefreshJiraStoresAge(t *testing.T) {
	t.Parallel()

	tk := listFixture(t)
	ctx := t.Context()

	batch := issueBatch{open: true, issues: []tasktracker.Task{
		{Key: "K-1", Status: "To Do", Priority: "High", PriorityID: 2, Created: 100, Updated: 200},
		{Key: "K-2", Status: "To Do"},
	}}
	if err := tk.storeIssues(ctx, []issueBatch{batch}, map[string]issue{}, nil, nil); err != nil {
		t.Fatal(err)
	}

	known, err := tk.issues(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if got := known["K-1"]; got.priority != "High" || got.priorityID != 2 || got.created != 100 || got.updated != 200 {
		t.Errorf("K-1 cached %+v", got)
	}

	if got := known["K-2"]; got.priority != "" || got.priorityID != 0 || got.created != 0 || got.updated != 0 {
		t.Errorf("K-2 cached %+v", got)
	}

	list, err := tk.List(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if got := list[0]; got.Key != "K-1" || got.Priority != "High" || got.PriorityID != 2 || got.Created != 100 || got.Updated != 200 {
		t.Errorf("K-1 listed %+v", got)
	}
}

func sessionNames(task *Task) []string {
	names := make([]string, 0, len(task.Sessions))
	for i := range task.Sessions {
		names = append(names, task.Sessions[i].Name)
	}

	return names
}

package patrol

import (
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/card"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/testkit"
)

func TestPurgeDoneLedEpic(t *testing.T) {
	t.Parallel()

	st := tasktracker.Statuses{Done: []string{"Done"}}

	for name, c := range map[string]struct {
		status, child string
		foreign, want bool
	}{
		"released":     {status: "Done", child: "Done", want: true},
		"open child":   {status: "Done", child: "To Do"},
		"open epic":    {status: "In Progress", child: "Done"},
		"foreign done": {status: "Done", child: "To Do", foreign: true, want: true},
	} {
		epic := &tasks.Task{Key: "DEMO-10", Led: true, Foreign: c.foreign, Status: &c.status, Children: []tasks.EpicChild{{Key: "DEMO-11", Status: c.child}}}
		if got := purgeable(epic, &st); got != c.want {
			t.Errorf("%s: purgeable %v", name, got)
		}
	}
}

// Closing the last Next item of a finished epic or of one closed in Jira recomputes the holds at once.
func TestEpicItemRunsReleases(t *testing.T) {
	t.Parallel()

	for _, status := range []string{"In Progress", "Done"} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			epicItemRunsReleases(t, status)
		})
	}
}

func epicItemRunsReleases(t *testing.T, status string) {
	t.Helper()

	p := pauseTestPatrol(t)
	ctx := t.Context()
	ran := releasesProbe(t, p)
	p.cards = card.New(&card.Config{Tracker: tasktracker.Settings{Statuses: tasktracker.Statuses{Done: []string{"Done"}}}}, p.paths, p.db)
	p.tasks = tasks.New(p.paths, p.db, session.New(p.paths, p.db), nil, p.cards)

	file := filepath.Join(p.paths.Work, "tasks", "epics", "DEMO-10", "epic.md")
	noErr(t, os.MkdirAll(filepath.Dir(file), 0o755))
	noErr(t, os.WriteFile(file, []byte("# DEMO-10\n"), 0o600))

	_, err := p.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, type, is_epic, open) VALUES ('DEMO-10', ?, 's', 'Epic', 1, 1)`, status)
	noErr(t, err)
	_, err = p.db.ExecContext(ctx, `INSERT INTO jira_epic_child (key, epic, summary, status, assignee, mine, blocked_by, rank)
		VALUES ('DEMO-11', 'DEMO-10', 's', 'Done', '', 0, '[]', 0)`)
	noErr(t, err)

	id, err := p.tasks.AddItem(ctx, "DEMO-10", &taskitem.Item{Text: "ship it"})
	noErr(t, err)

	check := func() {
		t.Helper()

		list, err := p.tasks.List(ctx)
		noErr(t, err)
		p.refreshHolds(ctx, list)
	}

	check()
	noErr(t, p.tasks.CloseItem(ctx, "DEMO-10", id, taskitem.StateDone, taskitem.ByUser, ""))
	check()

	testkit.Await(t, "closing the item runs the releases job", ran)
}

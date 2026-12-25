package release

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
)

// A finished epic is checked for release holds, one with an open child is not; a task or epic closed in Jira is held by
// an open Next item alone.
func TestReleaseHoldsFinishedEpic(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	ctx := t.Context()
	p.cards = card.New(&card.Config{Tracker: tasktracker.Settings{Statuses: tasktracker.Statuses{Done: []string{"Done"}}}}, p.paths, p.db())
	p.tasks = tasks.New(p.paths, p.db(), session.New(p.paths, p.db()), nil, p.cards)

	for key, c := range map[string]struct{ status, child string }{
		"DEMO-10": {"In Progress", "Done"}, "DEMO-20": {"In Progress", "To Do"}, "DEMO-30": {"Done", "Done"},
	} {
		file := filepath.Join(p.paths.Work, "tasks", "epics", key, "epic.md")
		noErr(t, os.MkdirAll(filepath.Dir(file), 0o755))
		noErr(t, os.WriteFile(file, []byte("# "+key+"\n"), 0o600))

		_, err := p.db().ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, type, is_epic, open) VALUES (?, ?, 's', 'Epic', 1, 1)`, key, c.status)
		noErr(t, err)
		_, err = p.db().ExecContext(ctx, `INSERT INTO jira_epic_child (key, epic, summary, status, assignee, mine, blocked_by, rank)
			VALUES (?, ?, 's', ?, '', 0, '[]', 0)`, key+"1", key, c.child)
		noErr(t, err)
		_, err = p.tasks.AddItem(ctx, key, &taskitem.Item{Text: "ship it"})
		noErr(t, err)
	}

	for _, key := range []string{"DEMO-40", "DEMO-50"} {
		noErr(t, p.cards.Create(ctx, &card.Card{Key: key, Title: "t", Status: "Done"}, "Goal.\n"))

		_, err := p.db().ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES (?, 'Done', 's', 0)`, key)
		noErr(t, err)
		_, err = p.db().ExecContext(ctx, `UPDATE task SET stage = ? WHERE key = ?`, tasks.StageParts, key)
		noErr(t, err)
	}

	_, err := p.tasks.AddItem(ctx, "DEMO-40", &taskitem.Item{Text: "ship it"})
	noErr(t, err)

	holds, err := p.releaseHolds(ctx)
	noErr(t, err)

	for key, want := range map[string]bool{"DEMO-10": true, "DEMO-20": false, "DEMO-30": true, "DEMO-40": true, "DEMO-50": false} {
		held := slices.ContainsFunc(holds[key], func(w string) bool { return strings.HasPrefix(w, "Next item #") })
		if held != want || !want && len(holds[key]) > 0 {
			t.Errorf("%s: holds %q, held by an item %v", key, holds[key], want)
		}
	}
}

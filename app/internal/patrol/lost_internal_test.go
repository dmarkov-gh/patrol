package patrol

import (
	"path/filepath"
	"slices"
	"testing"

	jirafeature "patrol/features/jira"
	"patrol/internal/autopilot"
	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/rollouts"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// itemPatrol is callPatrol with K-1 carded, one open Next item and the stage set.
func itemPatrol(t *testing.T, stage string) (*Patrol, *callRig) {
	t.Helper()

	p, rig := callPatrol(t)
	ctx := t.Context()

	dir := t.TempDir()
	p.paths = &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	cards := card.New(&card.Config{}, p.paths, p.db)
	p.cards = cards
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, cards)
	p.rollouts = rollouts.NewRepository(p.db)

	noErr(t, cards.Create(ctx, &card.Card{Key: "K-1", Title: "t"}, "Goal.\n"))

	_, err := p.tasks.AddItem(ctx, "K-1", &taskitem.Item{Text: "dev-env check"})
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE task SET stage = ? WHERE key = 'K-1'`, stage)
	noErr(t, err)
	noErr(t, p.intake().Set(ctx, leader.Foreman, true, userName))

	return p, rig
}

// patrolMessages are the messages of patrol that wait for the planner of K-1.
func patrolMessages(t *testing.T, p *Patrol) []string {
	t.Helper()

	pending, err := p.sessions.Pending(t.Context(), "K-1")
	noErr(t, err)

	var out []string

	for _, e := range pending {
		if e.Sender == patrolName {
			out = append(out, e.Text)
		}
	}

	return out
}

func TestLostFilesOneNextItem(t *testing.T) {
	t.Parallel()

	p, _ := itemPatrol(t, "parts")
	ctx := t.Context()
	part := &tracker.Item{ID: 7, Task: "K-1"}
	text := "#7: the MR merged without the latest changes; read them with `scripts/patrol part show 7`"

	noErr(t, p.lostChanges(ctx, part, text))
	noErr(t, p.lostChanges(ctx, part, text))

	items, err := p.tasks.Items(ctx, "K-1")
	noErr(t, err)

	var n int

	for i := range items {
		if items[i].Text == "Planner: "+text {
			n++
		}
	}

	if got := patrolMessages(t, p); n != 1 || len(got) != 1 || got[0] != text {
		t.Errorf("%d items, messages %q, want one of each", n, got)
	}
}

func TestDoneTaskItemsStartNoPlanner(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct{ stage, status string }{
		"done":           {tasks.StageDone, "In Progress"},
		"closed in Jira": {tasks.StageParts, "Finished"},
	} {
		p, rig := itemPatrol(t, c.stage)
		ctx := t.Context()

		_, err := p.db.ExecContext(ctx, `INSERT INTO jira_issue (key, status, summary, open) VALUES ('K-1', ?, 's', 0)`, c.status)
		noErr(t, err)

		p.board.Update(func(n *dashboard.Board) { n.Statuses.Done = []string{"Finished"} })
		p.pilot = autopilot.New(p.paths, p.db, p.cards, p.tasks, nil, nil, nil)

		jira := jirafeature.New(p, jirafeature.Config{Tasks: p.tasks, Socket: JiraSocket}).Module()
		at := slices.IndexFunc(jira.Jobs, func(j features.Job) bool { return j.ID == dispatch.JobJiraTasks })
		noErr(t, jira.Jobs[at].Run(ctx))

		if got := patrolMessages(t, p); len(rig.starts) != 0 || len(got) != 0 {
			t.Errorf("%s: starts %v, messages %q", name, rig.starts, got)
		}
	}
}

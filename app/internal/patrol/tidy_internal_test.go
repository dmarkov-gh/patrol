package patrol

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// tidyPatrol is callPatrol with K-1 carded, one open Next item and the stage set.
func tidyPatrol(t *testing.T, stage string) (*Patrol, *callRig) {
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

func tidyMessages(t *testing.T, p *Patrol) []string {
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

func tidyJiraDone(t *testing.T, p *Patrol, status string) {
	t.Helper()

	_, err := p.db.ExecContext(t.Context(), `INSERT INTO jira_issue (key, status, summary, open) VALUES ('K-1', ?, 's', 0)`, status)
	noErr(t, err)

	p.board.Update(func(n *dashboard.Board) { n.Statuses.Done = []string{"Finished", "Nixed"} })
}

func tidyMark(t *testing.T, p *Patrol) string {
	t.Helper()

	v, err := p.mark(t.Context(), "tidy:K-1")
	noErr(t, err)

	return v
}

// A done task with an open item gets one message and one planner start; the mark stops a second pass.
func TestTidyItemsWakesOnce(t *testing.T) {
	t.Parallel()

	p, rig := tidyPatrol(t, tasks.StageDone)
	ctx := t.Context()

	p.tidyItems(ctx)

	if len(rig.starts) != 1 || tidyMark(t, p) != tidyStarted {
		t.Fatalf("starts %v, mark %q", rig.starts, tidyMark(t, p))
	}

	callSet(t, p, map[string]any{"state": session.StateEnded})
	p.tidyItems(ctx)

	if len(rig.starts) != 1 {
		t.Fatalf("a second pass started planner again: %v", rig.starts)
	}

	items, _ := p.tasks.Items(ctx, "K-1")
	if len(items) != 1 || items[0].State != taskitem.StateOpen {
		t.Fatalf("items %+v", items)
	}
}

// An off foreman intake holds an auto task's tidy until it is on again.
func TestTidyItemsHeldByIntake(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	p, rig := tidyPatrol(t, tasks.StageDone)
	noErr(t, p.intake().Set(ctx, leader.Foreman, false, userName))

	p.tidyItems(ctx)

	if len(rig.starts) != 0 || len(tidyMessages(t, p)) != 0 || tidyMark(t, p) != "" {
		t.Fatalf("intake off: starts %v, messages %q, mark %q", rig.starts, tidyMessages(t, p), tidyMark(t, p))
	}

	rig.fail = errNoStart

	noErr(t, p.intake().Set(ctx, leader.Foreman, true, userName))
	p.tidyItems(ctx)

	if len(tidyMessages(t, p)) != 1 || tidyMark(t, p) != tidySaid {
		t.Fatalf("intake on: messages %q, mark %q", tidyMessages(t, p), tidyMark(t, p))
	}

	noErr(t, p.intake().Set(ctx, leader.Foreman, false, userName))
	callBackdate(t, p)

	rig.fail = nil

	p.tidyItems(ctx)

	if len(rig.starts) != 0 {
		t.Fatalf("intake off started a task already said: %v", rig.starts)
	}

	noErr(t, p.intake().Set(ctx, leader.Foreman, true, userName))
	p.tidyItems(ctx)

	if len(rig.starts) != 1 || tidyMark(t, p) != tidyStarted {
		t.Fatalf("intake on again: starts %v, mark %q", rig.starts, tidyMark(t, p))
	}
}

// A task the user started is tidied with the foreman intake off.
func TestTidyItemsStartedIgnoresIntake(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	p, rig := tidyPatrol(t, tasks.StageDone)
	noErr(t, p.intake().Set(ctx, leader.Foreman, false, userName))
	noErr(t, p.tasks.SetRun(ctx, "K-1", tracker.RunStart, userName))

	p.tidyItems(ctx)

	if len(rig.starts) != 1 || tidyMark(t, p) != tidyStarted {
		t.Errorf("starts %v, mark %q", rig.starts, tidyMark(t, p))
	}
}

// The message names the change and the open items, and asks the planner to check how the task stands.
func TestTidyItemsMessage(t *testing.T) {
	t.Parallel()

	p, rig := tidyPatrol(t, tasks.StageDone)
	rig.fail = errNoStart

	p.tidyItems(t.Context())

	msgs := tidyMessages(t, p)
	if len(msgs) != 1 {
		t.Fatalf("messages %q", msgs)
	}

	for _, want := range []string{tidyTag, "stage of K-1 is now done", "#1 dev-env check", "Check how the task stands",
		"scripts/patrol task item done|drop K-1 ID"} {
		if !strings.Contains(msgs[0], want) {
			t.Errorf("message lacks %q:\n%s", want, msgs[0])
		}
	}
}

// A Jira issue turned released or trashed wakes the planner whatever the stage.
func TestTidyItemsWakesOnJiraDone(t *testing.T) {
	t.Parallel()

	for _, status := range []string{"Finished", "Nixed"} {
		p, rig := tidyPatrol(t, tasks.StageParts)
		tidyJiraDone(t, p, status)

		p.tidyItems(t.Context())

		if len(rig.starts) != 1 {
			t.Errorf("%s: starts %v", status, rig.starts)
		}
	}
}

// A running the planner, a stopped task, an open chat, an unfinished rollout, a task still in parts or without an open item
// wake nothing.
func TestTidyItemsSkips(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	chat := &session.Session{Name: session.TaskChatName("K-1"), Kind: session.KindChat, Task: "K-1", State: session.StateRunning, StartedAt: 1}
	deploy := rollouts.Deploy{Repo: "r/svc", Service: "svc", Env: "prod", Ref: "v1", SHA: "a"}

	setups := map[string]func(p *Patrol) error{
		"running planner": func(p *Patrol) error {
			return p.sessions.Set(ctx, "K-1", map[string]any{"state": session.StateRunning})
		},
		"stopped": func(p *Patrol) error { return p.tasks.SetRun(ctx, "K-1", tracker.RunStop, userName) },
		"tasks not ready": func(p *Patrol) error {
			p.feat = map[string]featureState{"tasks": {Live: true, Holder: "work-net"}}

			return nil
		},
		"chat open": func(p *Patrol) error { return p.sessions.Put(ctx, chat) },
		"unfinished rollout": func(p *Patrol) error {
			_, err := p.rollouts.Open(ctx, &deploy, []rollouts.MR{{Key: "K-1", URL: "u"}}, time.Unix(1000, 0))

			return err
		},
		"stage parts": func(p *Patrol) error {
			_, err := p.db.ExecContext(ctx, `UPDATE task SET stage = ? WHERE key = 'K-1'`, tasks.StageParts)

			return err
		},
		"no open item": func(p *Patrol) error {
			return p.tasks.CloseItem(ctx, "K-1", 1, taskitem.StateDone, taskitem.ByPlanner, "")
		},
	}

	for name, setup := range setups {
		p, rig := tidyPatrol(t, tasks.StageDone)
		noErr(t, setup(p))

		p.tidyItems(ctx)

		if len(rig.starts) != 0 || len(tidyMessages(t, p)) != 0 || tidyMark(t, p) != "" {
			t.Errorf("%s: starts %v, messages %q, mark %q", name, rig.starts, tidyMessages(t, p), tidyMark(t, p))
		}
	}
}

// A failed start keeps the message waiting and the mark `said`; the next start after the timeout takes it. A message
// the planner got meanwhile ends the retries.
func TestTidyItemsRetriesWhileMessageWaits(t *testing.T) {
	t.Parallel()

	p, rig := tidyPatrol(t, tasks.StageDone)
	ctx := t.Context()

	rig.fail = errNoStart

	p.tidyItems(ctx)

	if tidyMark(t, p) != tidySaid || len(tidyMessages(t, p)) != 1 || len(rig.starts) != 0 {
		t.Fatalf("after a failed start: mark %q, messages %q", tidyMark(t, p), tidyMessages(t, p))
	}

	rig.fail = nil

	p.tidyItems(ctx)

	if len(rig.starts) != 0 {
		t.Fatalf("the timeout after a failed start did not hold: %v", rig.starts)
	}

	callBackdate(t, p)

	p.tidyItems(ctx)

	if len(rig.starts) != 1 || tidyMark(t, p) != tidyStarted {
		t.Fatalf("after the timeout: starts %v, mark %q", rig.starts, tidyMark(t, p))
	}

	q, rig := tidyPatrol(t, tasks.StageDone)
	rig.fail = errNoStart

	q.tidyItems(ctx)

	noErr(t, takeRow(ctx, q.sessions, "K-1"))
	callSet(t, q, map[string]any{"state": session.StateEnded})

	rig.fail = nil

	callBackdate(t, q)

	q.tidyItems(ctx)

	if len(rig.starts) != 0 || tidyMark(t, q) != tidyStarted {
		t.Errorf("a delivered message: starts %v, mark %q", rig.starts, tidyMark(t, q))
	}
}

package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/proc"
	"patrol/internal/store"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// resetPatrol is a disk test patrol whose exec only counts.
func resetPatrol(t *testing.T) (p *Patrol, execs *atomic.Int32) {
	t.Helper()

	p = cleanPatrol(t)
	p.handPoll = 10 * time.Millisecond
	p.cfg.Areas = area.Areas{{Agent: "guard"}, {Agent: "keeper"}}
	execs = &atomic.Int32{}
	p.execFn = func(string, []string, []string) error {
		execs.Add(1)

		return errExecCameBack
	}

	noErrT(t, os.MkdirAll(p.paths.Work, 0o755))

	return p, execs
}

var errExecCameBack = errors.New("exec came back")

// reset runs a fresh start; the stubbed exec returns, so a reset that got to it fails with errExecCameBack.
func reset(t *testing.T, p *Patrol) {
	t.Helper()

	if err := p.Reset(t.Context()); !errors.Is(err, errExecCameBack) {
		t.Fatalf("reset: %v, want the exec's return", err)
	}
}

func rows(t *testing.T, p *Patrol, query string, args ...any) (n int) {
	t.Helper()

	noErrT(t, p.db.QueryRowContext(t.Context(), query, args...).Scan(&n))

	return n
}

func exec1(t *testing.T, p *Patrol, query string, args ...any) {
	t.Helper()

	_, err := p.db.ExecContext(t.Context(), query, args...)
	noErrT(t, err)
}

// openWork files an open issue with a step, a comment and an ask, and returns its id.
func openWork(t *testing.T, p *Patrol) int64 {
	t.Helper()

	ctx := t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "open"})
	noErrT(t, err)

	exec1(t, p, `INSERT INTO item_step (item, attempt, step, round, role, started) VALUES (?, 0, 'groom', 1, 'lead', 1)`, id)

	_, err = p.tracker.AddComment(ctx, id, "user", "still here", 0)
	noErrT(t, err)

	_, err = p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "which?",
		Options: []tracker.Option{{Key: "Answer", Label: "reply", Action: tracker.ActReply}}})
	noErrT(t, err)

	return id
}

// seedHistory adds two-day-old history of every kind a fresh start drops, and the open work's own lines.
func seedHistory(t *testing.T, p *Patrol, open int64) {
	t.Helper()

	old := time.Now().Add(-48 * time.Hour).Unix()

	exec1(t, p, `INSERT INTO event (at, kind, actor) VALUES (?, 'old.line', 'patrol')`, old)
	exec1(t, p, `INSERT INTO event (at, kind, actor, item) VALUES (?, 'seed.open', 'steward', ?)`, old, open)
	exec1(t, p, `INSERT INTO delivery (at, channel, recipient, sender, body, transport, answered_at) VALUES (?, 'run', 'steward', 'user', 'hi',
		'read', ?)`, old, old)

	for i := range 3 {
		exec1(t, p, `INSERT INTO job_run (job, owner, feature, started, ended, status) VALUES ('j', 'patrol', 'store', ?, ?, 'done')`,
			old+int64(i), old+int64(i))
	}

	exec1(t, p, `INSERT INTO mark (name, value, at) VALUES ('retried:x', '1', ?)`, old)
	exec1(t, p, `INSERT INTO subscription (subscriber, kind, text, state, created) VALUES ('keeper', 'a', 'open', 'open', 1)`)
	exec1(t, p, `INSERT INTO subscription (subscriber, kind, text, state, created) VALUES ('keeper', 'b', 'shut', 'fired', 1)`)
	exec1(t, p, `UPDATE subscription SET seq = (SELECT max(seq) FROM event) WHERE state = 'open'`)
}

// seedChain adds four settled issues merged into one another and a queued agent message, and returns the chain.
func seedChain(t *testing.T, p *Patrol) []int64 {
	t.Helper()

	chain := []int64{settledIssue(t, p, time.Hour), settledIssue(t, p, time.Hour), settledIssue(t, p, time.Hour),
		settledIssue(t, p, time.Hour)}
	for i := range len(chain) - 1 {
		exec1(t, p, `UPDATE item SET state = 'merged', merged_into = ? WHERE id = ?`, chain[i+1], chain[i])
	}

	exec1(t, p, `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (?, 'run', 'keeper', 'user', 'queued')`,
		time.Now().Add(-time.Hour).Unix())

	return chain
}

// checkChainDropped checks a reset dropped the merged chain and the queued agent messages.
func checkChainDropped(t *testing.T, p *Patrol, chain []int64) {
	t.Helper()

	for _, id := range chain {
		if n := itemRows(t, p, id); n != 0 {
			t.Errorf("item #%d of a merged chain has %d rows, want 0", id, n)
		}
	}

	if n := rows(t, p, `SELECT count(*) FROM delivery WHERE body = 'queued'`); n != 0 {
		t.Errorf("%d queued agent messages kept, want 0", n)
	}
}

func TestResetKeepsOpenWork(t *testing.T) {
	t.Parallel()

	p, execs := resetPatrol(t)
	ctx := t.Context()

	settled, open := settledIssue(t, p, time.Hour), openWork(t, p)
	settledReview, working := review(t, p, 1, true), review(t, p, 2, false)
	talk := rows(t, p, `SELECT count(*) FROM delivery WHERE item = ?`, open)

	task(t, p, "NOTASK-done", false)
	task(t, p, "NOTASK-open", true)

	for _, who := range leader.Leaders() {
		noErrT(t, p.intake().Set(ctx, who, true, userName))
	}

	seedHistory(t, p, open)

	chain := seedChain(t, p)

	p.board.Action(dispatch.CmdReload, dispatch.CmdReload, dashboard.ActionRunning, nil)
	p.board.Action(dispatch.CmdReset, dispatch.CmdReset, dashboard.ActionRunning, nil)

	dir := p.backupDir()
	touch(t, filepath.Join(dir, "patrol-2026-01-01.db"), 0)
	touch(t, filepath.Join(dir, "patrol-fresh-2026-01-02.db"), 0)

	reset(t, p)

	if execs.Load() != 1 {
		t.Fatalf("%d execs, want one", execs.Load())
	}

	p.board.View(func(n *dashboard.Board) {
		if got := n.Actions[dispatch.CmdReset].Detail; got != "restarting" {
			t.Errorf("reset row detail %q after the reset, want restarting", got)
		}
	})

	checkChainDropped(t, p, chain)

	for id, want := range map[int64]int{settled: 0, settledReview: 0, open: 1, working: 1} {
		if n := itemRows(t, p, id); n != want {
			t.Errorf("item #%d has %d rows, want %d", id, n, want)
		}
	}

	if n := rows(t, p, `SELECT count(*) FROM delivery WHERE item = ?`, open); n < 2 || n != talk {
		t.Errorf("the open issue keeps %d comments and asks, want its %d", n, talk)
	}

	if n := rows(t, p, `SELECT count(*) FROM item_step WHERE item = ?`, open); n != 1 {
		t.Errorf("the open issue keeps %d steps, want 1", n)
	}

	checkKeptFiles(t, p, settled, working)
	checkResetDropped(t, p, open)
	checkResetState(t, p, dir)
}

// checkKeptFiles checks the item dirs and cards: a settled item's and a finished task's go, an open item's and task's stay.
func checkKeptFiles(t *testing.T, p *Patrol, settled, working int64) {
	t.Helper()

	if exists(tracker.ItemDir(p.paths.Work, settled)) || !exists(tracker.ItemDir(p.paths.Work, working)) {
		t.Error("an item dir of a settled item stayed or one of an open review went")
	}

	for key, want := range map[string]bool{"NOTASK-done": false, "NOTASK-open": true} {
		if got := exists(filepath.Join(p.paths.Work, "tasks", key, "task.md")); got != want {
			t.Errorf("card %s kept %t, want %t", key, got, want)
		}
	}
}

// checkResetState checks the intakes are off, every agent's conversation cleared and one fresh snapshot is all the backups.
func checkResetState(t *testing.T, p *Patrol, dir string) {
	t.Helper()

	for _, who := range leader.Leaders() {
		if p.intake().On(t.Context(), who) {
			t.Errorf("the %s intake is still on", who)
		}
	}

	if n := rows(t, p, `SELECT count(*) FROM area_cleared`); n != len(p.cfg.Areas) {
		t.Errorf("%d agents cleared, want %d", n, len(p.cfg.Areas))
	}

	kept, err := store.Backups(dir)
	noErrT(t, err)

	if want := filepath.Join(dir, "patrol-fresh-"+time.Now().Format("2006-01-02")+".db"); len(kept) != 1 || kept[0] != want {
		t.Errorf("backups %v, want the one fresh snapshot %s", kept, want)
	}
}

// checkResetDropped checks the history rows of a reset database: the old ones are gone, the open item's stay.
func checkResetDropped(t *testing.T, p *Patrol, open int64) {
	t.Helper()

	for _, c := range []struct {
		query string
		args  []any
		want  int
	}{
		{`SELECT count(*) FROM event WHERE kind = 'old.line'`, nil, 0},
		{`SELECT count(*) FROM event WHERE kind = 'seed.open' AND item = ?`, []any{open}, 1},
		{`SELECT count(*) FROM event WHERE kind = 'store.reset'`, nil, 1},
		{`SELECT count(*) FROM delivery WHERE body = 'hi'`, nil, 0},
		{`SELECT count(*) FROM job_run WHERE job = 'j'`, nil, 1},
		{`SELECT count(*) FROM mark WHERE name = 'retried:x'`, nil, 0},
		{`SELECT count(*) FROM subscription WHERE text = 'open'`, nil, 1},
		{`SELECT count(*) FROM subscription WHERE text = 'shut'`, nil, 0},
	} {
		if n := rows(t, p, c.query, c.args...); n != c.want {
			t.Errorf("%s = %d, want %d", c.query, n, c.want)
		}
	}
}

func TestResetIDsContinueAndSubscriptionsFire(t *testing.T) {
	t.Parallel()

	p, _ := resetPatrol(t)
	ctx := t.Context()
	old := time.Now().Add(-48 * time.Hour).Unix()

	open := openWork(t, p)

	exec1(t, p, `INSERT INTO item (id, created, updated, category, origin, title, state, closed) VALUES (400, 1, 1, 'bug', 'user', 'old',
		'done', 1)`)
	exec1(t, p, `INSERT INTO event (seq, at, kind, actor) VALUES (900, ?, 'old.line', 'patrol')`, old)
	exec1(t, p, `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport, answered_at) VALUES (800, ?, 'run', 'steward',
		'user', 'hi', 'read', ?)`, old, old)
	exec1(t, p, `INSERT INTO launch (id, session, kind, claude_id, transcript, started, done) VALUES (700, 's', 'step', 'c', 't', ?, 1)`, old)
	exec1(t, p, `INSERT INTO job_run (id, job, owner, feature, started, ended, status) VALUES (600, 'j', 'patrol', 'store', ?, ?, 'done')`,
		old, old)
	exec1(t, p, `INSERT INTO job_run (id, job, owner, feature, started, ended, status) VALUES (601, 'k', 'patrol', 'store', ?, ?, 'done')`,
		old, old)
	exec1(t, p, `INSERT INTO subscription (id, subscriber, kind, text, state, created) VALUES (500, 'keeper', 'a', 'shut', 'fired', 1)`)

	_, err := p.areaRuns().Bus().Subscribe(ctx, &bus.Subscription{Subscriber: "steward", Kind: "item.state", Item: open, Text: "watch"})
	noErrT(t, err)

	reset(t, p)

	checkNewIDs(t, p)

	seq, err := journal.Record(ctx, p.db, &journal.Event{Kind: "item.state", Actor: "steward", Item: open,
		Payload: journal.JSON(map[string]any{"from": "new", "to": "done"})})
	noErrT(t, err)

	if seq <= 900 {
		t.Fatalf("the new event is %d, want above 900", seq)
	}

	noErrT(t, p.areaRuns().Bus().Deliver(ctx))

	list, err := p.areaRuns().Messages(ctx, "steward", 50, true)
	noErrT(t, err)

	if len(list) == 0 {
		t.Error("the open subscription did not fire on the new event")
	}
}

// checkNewIDs inserts a row into each table that numbers by AUTOINCREMENT and checks its id is above the old top.
func checkNewIDs(t *testing.T, p *Patrol) {
	t.Helper()

	for _, c := range []struct {
		table, col, insert string
		top                int
	}{
		{"item", "id", `INSERT INTO item (created, updated, category, origin, title) VALUES (1, 1, 'bug', 'user', 'new')`, 400},
		{"event", "seq", `INSERT INTO event (at, kind, actor) VALUES (1, 'new.line', 'patrol')`, 900},
		{"delivery", "id", `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (1, 'run', 'steward', 'user', 'new')`, 800},
		{"launch", "id", `INSERT INTO launch (session, kind, claude_id, transcript, started) VALUES ('s', 'step', 'c2', 't', 1)`, 700},
		{"job_run", "id", `INSERT INTO job_run (job, owner, feature, started) VALUES ('j', 'patrol', 'store', 1)`, 601},
		{"subscription", "id", `INSERT INTO subscription (subscriber, kind, text, created) VALUES ('keeper', 'a', 'new', 1)`, 500},
	} {
		exec1(t, p, c.insert)

		if got := rows(t, p, `SELECT max(`+c.col+`) FROM `+c.table); got <= c.top {
			t.Errorf("%s: the new id is %d, want above %d", c.table, got, c.top)
		}
	}
}

// checkPlan checks the plan lists every class, the on-request ones too, with the settled issue and the finished task
// counted, and the open work as what stays.
func checkPlan(t *testing.T, p *Patrol, plan *web.ResetPlan) {
	t.Helper()

	classes := map[string]int{}
	onRequest := map[string]bool{}

	for _, c := range plan.Classes {
		classes[c.Class] = c.Count
		onRequest[c.Class] = c.OnRequest
	}

	if len(plan.Classes) != len(p.cleanupRows()) || classes[issuesClass] != 1 || !onRequest[tasksClass] || classes[tasksClass] != 1 {
		t.Errorf("plan classes %v (on request %v), want every class with the settled issue and the finished task counted", classes, onRequest)
	}

	stays := map[string]int{}
	for _, s := range plan.Stays {
		stays[s.What] = s.Count
	}

	subs := rows(t, p, `SELECT count(*) FROM subscription WHERE state = 'open'`)

	for what, want := range map[string]int{"open issues": 1, "tasks": 1, "open Next items": 1, "open subscriptions": subs,
		"worktrees of open issues, parts and reviews": 1} {
		if stays[what] != want {
			t.Errorf("%s stay %d, want %d", what, stays[what], want)
		}
	}
}

func TestKeptWorktreesIgnoresBranchOnlyOrphans(t *testing.T) {
	t.Parallel()

	p, _ := resetPatrol(t)
	ctx := t.Context()
	settled, open := settledIssue(t, p, time.Hour), openWork(t, p)

	touch(t, filepath.Join(p.paths.Work, "issues", "lanes", issueflow.Lane(open), "x"), 0)

	_, err := proc.Git(ctx, p.paths.Root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "init")
	noErrT(t, err)
	_, err = proc.Git(ctx, p.paths.Root, "branch", issueflow.Branch(settled))
	noErrT(t, err)

	if n, kerr := p.keptWorktrees(ctx); kerr != nil || n != 1 {
		t.Errorf("kept %d worktrees, %v; want 1", n, kerr)
	}
}

func TestRefreshCleanupPublishesResetPlan(t *testing.T) {
	t.Parallel()

	p, execs := resetPatrol(t)

	settled, open := settledIssue(t, p, time.Hour), openWork(t, p)

	touch(t, filepath.Join(p.paths.Work, "issues", "lanes", issueflow.Lane(settled), "x"), 0)
	touch(t, filepath.Join(p.paths.Work, "issues", "lanes", issueflow.Lane(open), "x"), 0)
	task(t, p, "NOTASK-done", false)
	task(t, p, "NOTASK-open", true)
	exec1(t, p, `INSERT INTO subscription (subscriber, kind, text, state, created) VALUES ('keeper', 'a', 'open', 'open', 1)`)

	noErrT(t, p.refreshCleanup(t.Context()))

	var plan *web.ResetPlan

	p.board.View(func(n *dashboard.Board) { plan = n.Reset })

	if plan == nil {
		t.Fatal("the board holds no reset plan after a recount")
	}

	if want := "patrol-fresh-" + time.Now().Format("2006-01-02") + ".db"; filepath.Base(plan.Snapshot) != want {
		t.Errorf("snapshot %s, want %s", plan.Snapshot, want)
	}

	checkPlan(t, p, plan)

	noErrT(t, p.refreshCleanup(t.Context()))

	var again *web.ResetPlan

	p.board.View(func(n *dashboard.Board) { again = n.Reset })

	if again != plan {
		t.Error("an unchanged recount replaced the plan")
	}

	const total = `SELECT (SELECT count(*) FROM item) + (SELECT count(*) FROM event) + (SELECT count(*) FROM task)`

	before := rows(t, p, total)

	direct, err := p.ResetPlan(t.Context())
	noErrT(t, err)

	checkPlan(t, p, &direct)

	if after := rows(t, p, total); after != before || execs.Load() != 0 || !exists(filepath.Join(p.paths.Work, "tasks", "NOTASK-done", "task.md")) {
		t.Errorf("the plan changed the database (%d rows before, %d after), ran %d execs or removed a card", before, after, execs.Load())
	}
}

func TestResetRowDetailWaits(t *testing.T) {
	t.Parallel()

	p, _ := resetPatrol(t)

	p.board.Action(dispatch.CmdReload, dispatch.CmdReload, dashboard.ActionRunning, nil)
	p.board.Action(dispatch.CmdReset, dispatch.CmdReset, dashboard.ActionRunning, nil)

	cmd := dispatch.CmdReset

	p.exclusiveCmd.Store(&cmd)
	p.reloadWaiting("a job")

	detail := func(cmd string) (d string) {
		p.board.View(func(n *dashboard.Board) { d = n.Actions[cmd].Detail })

		return d
	}

	if got := detail(dispatch.CmdReset); got != "waiting for a job" {
		t.Errorf("reset row detail %q while it waits, want waiting for a job", got)
	}

	if got := detail(dispatch.CmdReload); got != "" {
		t.Errorf("reload row detail %q, want it untouched", got)
	}
}

func TestSendRefusesResetFromSession(t *testing.T) {
	t.Setenv("PATROL_SESSION", "step")

	if err := Send("reset"); err == nil {
		t.Fatal("a session sent reset")
	}
}

func TestResetStoppingRefuses(t *testing.T) {
	t.Parallel()

	p, execs := resetPatrol(t)
	p.stopping.Store(true)

	if err := p.Reset(t.Context()); !errors.Is(err, ErrStopping) || execs.Load() != 0 {
		t.Fatalf("reset while stopping: %v, %d execs", err, execs.Load())
	}
}

// seedFresh adds what a prune job spares for a grace or until it is seen, made this second.
func seedFresh(t *testing.T, p *Patrol) (unseenReview int64) {
	t.Helper()

	now := time.Now().Unix()

	exec1(t, p, `INSERT INTO delivery (at, channel, recipient, sender, body, transport, failed_at) VALUES (?, 'run', 'keeper', 'user',
		'fresh-failed', 'failed', ?)`, now, now)
	exec1(t, p, `INSERT INTO delivery (at, channel, recipient, sender, body, transport, reason, read_at, closed_at) VALUES (?, 'run', 'keeper',
		'user', 'fresh-cancelled', 'read', 'cancelled', ?, ?)`, now, now, now)
	exec1(t, p, `INSERT INTO mark (name, value, at) VALUES ('released:https://h/g/svc/-/merge_requests/9', '1', ?)`, now)
	exec1(t, p, `INSERT INTO mr_event (task_key, text, action, at) VALUES ('GONE-1', 'x', 0, ?)`, now)
	exec1(t, p, `INSERT INTO subscription (subscriber, kind, text, state, created, closed_at) VALUES ('keeper', 'c', 'closed-now', 'fired', 1, ?)`, now)

	unseenReview = review(t, p, 7, true)
	exec1(t, p, `UPDATE item SET unseen = 1 WHERE id = ?`, unseenReview)

	return unseenReview
}

const freshRows = `SELECT (SELECT count(*) FROM delivery WHERE body LIKE 'fresh-%') + (SELECT count(*) FROM mark WHERE name LIKE 'released:%')
	+ (SELECT count(*) FROM mr_event) + (SELECT count(*) FROM subscription WHERE text = 'closed-now')`

func TestResetDropsFreshAndUnseen(t *testing.T) {
	t.Parallel()

	p, _ := resetPatrol(t)
	unseen := seedFresh(t, p)
	open := openWork(t, p)

	plan, err := p.ResetPlan(t.Context())
	noErrT(t, err)

	counts := map[string]int{}
	for _, c := range plan.Classes {
		counts[c.Class] += c.Count
	}

	if counts["reviews"] != 1 || counts["deliveries"] < 2 {
		t.Errorf("the plan counts %v, want the unseen review and the fresh failed and cancelled deliveries", counts)
	}

	reset(t, p)

	if n := rows(t, p, freshRows); n != 0 {
		t.Errorf("%d fresh rows kept after a reset", n)
	}

	if n := itemRows(t, p, unseen); n != 0 {
		t.Errorf("the unseen settled review has %d rows, want 0", n)
	}

	if n := itemRows(t, p, open); n != 1 {
		t.Errorf("the open issue has %d rows, want 1", n)
	}
}

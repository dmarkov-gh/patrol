package patrol

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/paths"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

var errNoStart = errors.New("claude is not installed")

// callRig is what a stubbed start did: the keys it ran, and the error it fails with while one is set.
type callRig struct {
	starts []string
	fail   error
}

// callPatrol is a patrol whose task K-1 has an ended planner; a start is stubbed to take the row as a run would.
func callPatrol(t *testing.T) (*Patrol, *callRig) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	p := &Patrol{manifest: testManifest(), db: db, sessions: sessions, tasks: tasks.New(pp, db, sessions, nil, nil), tracker: tracker.New(db), board: dashboard.NewKeeper("", testManifest(), jobSpecs()),
		cfg: &Config{Tuning: *DefaultTuning(), Sessions: session.Config{ContextSave: 60}}}

	rig := &callRig{}
	p.startCall = func(ctx context.Context, key string) error {
		if rig.fail != nil {
			return rig.fail
		}

		rig.starts = append(rig.starts, key)

		return takeRow(ctx, sessions, key)
	}

	ctx := t.Context()
	if _, err = db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	planner := &session.Session{Name: "K-1", Kind: session.KindPlanner, Task: "K-1", State: session.StateEnded, StartedAt: 1}
	if err = sessions.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	return p, rig
}

// takeRow starts the row as a run would, and its SessionStart hook hands over what waits.
func takeRow(ctx context.Context, sessions *session.Sessions, key string) error {
	err := sessions.Set(ctx, key, map[string]any{"state": session.StateRunning, "started_at": time.Now().Unix()})
	if err != nil {
		return err
	}

	waiting, err := sessions.Pending(ctx, key)
	if err != nil {
		return err
	}

	for _, e := range waiting {
		err = sessions.Delivered(ctx, e.ID)
		if err != nil {
			return err
		}
	}

	return nil
}

func callSay(t *testing.T, p *Patrol, sender string) {
	t.Helper()

	if _, err := p.sessions.Say(t.Context(), "K-1", sender, "a message from "+sender); err != nil {
		t.Fatal(err)
	}
}

func callSet(t *testing.T, p *Patrol, fields map[string]any) {
	t.Helper()

	if err := p.sessions.Set(t.Context(), "K-1", fields); err != nil {
		t.Fatal(err)
	}
}

// callStop ends the run the way a Stop hook and the exit do: the turn ends, then the row.
func callStop(t *testing.T, p *Patrol) {
	t.Helper()

	s, err := p.sessions.Get(t.Context(), "K-1")
	if err != nil || s == nil {
		t.Fatalf("planner row: %v", err)
	}

	open, err := p.sessions.Open(t.Context())
	noErr(t, err)

	for i := range open {
		if open[i].Target == "K-1" && open[i].Transport == bus.TransportDelivered {
			_, err = bus.RespondSession(t.Context(), p.db, open[i].ID, "K-1", &bus.Response{Verdict: bus.VerdictRead, By: "K-1", At: 1})
			noErr(t, err)
		}
	}

	noErr(t, p.sessions.TurnEnded(t.Context(), s))
	callSet(t, p, map[string]any{"state": session.StateEnded})
}

// callBackdate makes every open message due.
func callBackdate(t *testing.T, p *Patrol) {
	t.Helper()

	_, err := p.db.ExecContext(t.Context(), `UPDATE delivery SET timeout_at = 1 WHERE channel = 'session' AND transport IN ('queued', 'delivered')`)
	noErr(t, err)
}

// msgRow is a session message: its id, transport, attempts and timeout.
type msgRow struct {
	id        int64
	transport string
	attempts  int
	timeoutAt int64
}

// lastMessage is the newest session message.
func lastMessage(t *testing.T, db *sql.DB) (m msgRow) {
	t.Helper()

	err := db.QueryRowContext(t.Context(), `SELECT id, transport, attempts, timeout_at FROM delivery WHERE channel = 'session'
		ORDER BY id DESC LIMIT 1`).Scan(&m.id, &m.transport, &m.attempts, &m.timeoutAt)
	noErr(t, err)

	return m
}

func callRedeliver(t *testing.T, p *Patrol) {
	t.Helper()

	noErr(t, p.redeliver(t.Context()))
}

func callProblems(p *Patrol) (n int) {
	p.board.View(func(b *dashboard.Board) { n = len(b.Problems) })

	return n
}

// callProblem returns the board problem under key, or nil.
func callProblem(p *Patrol, key string) (got *dashboard.Problem) {
	p.board.View(func(b *dashboard.Board) {
		if pr := b.Problems[key]; pr != nil {
			c := *pr
			got = &c
		}
	})

	return got
}

// callJournaled says whether the task's journal holds a session line with every part.
func callJournaled(t *testing.T, p *Patrol, parts ...string) bool {
	t.Helper()

	journal, err := p.tasks.Journal(t.Context(), "K-1", 20)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range journal {
		if e.Kind == kindSession && !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(e.Text, part) }) {
			return true
		}
	}

	return false
}

func TestCallHQStartsOneRun(t *testing.T) {
	t.Parallel()

	p, rig := callPatrol(t)

	callRedeliver(t, p)

	if len(rig.starts) != 0 {
		t.Fatalf("started with no note: %v", rig.starts)
	}

	callSay(t, p, userName)
	callSay(t, p, userName)
	callSay(t, p, patrolName)
	callRedeliver(t, p)

	if len(rig.starts) != 1 || rig.starts[0] != "K-1" {
		t.Fatalf("starts after three notes: %v", rig.starts)
	}

	// A note during the run waits, and the run after it takes it.
	callSay(t, p, userName)
	callRedeliver(t, p)

	if len(rig.starts) != 1 {
		t.Fatalf("started during a run: %v", rig.starts)
	}

	callStop(t, p)
	callRedeliver(t, p)

	if len(rig.starts) != 2 {
		t.Fatalf("starts after the run ended: %v", rig.starts)
	}

	callStop(t, p)
	callBackdate(t, p)
	callRedeliver(t, p)

	if len(rig.starts) != 2 || callProblems(p) != 0 {
		t.Errorf("a run that read its notes was started again: %v, %d problems", rig.starts, callProblems(p))
	}
}

// callHold is what keeps a waiting note from starting the planner.
type callHold struct {
	stopped, offline, inTab   bool
	noRow, stopping, headless bool
	chat                      bool
}

func (h callHold) apply(t *testing.T, p *Patrol) {
	t.Helper()

	ctx := t.Context()

	if h.stopped {
		noErr(t, p.tasks.SetRun(ctx, "K-1", tracker.RunStop, userName))
	}

	if h.chat {
		chat := &session.Session{Name: session.TaskChatName("K-1"), Kind: session.KindChat, Task: "K-1",
			State: session.StateRunning, StartedAt: 1}
		noErr(t, p.sessions.Put(ctx, chat))
	}

	if h.inTab {
		callSet(t, p, map[string]any{"state": session.StateRunning, "workspace": "ws:K-1"})
	}

	if h.headless {
		callSet(t, p, map[string]any{"state": session.StateRunning, "workspace": ""})
	}

	if h.noRow {
		_, err := p.db.ExecContext(ctx, `DELETE FROM session WHERE name = 'K-1'`)
		noErr(t, err)
	}

	p.stopping.Store(h.stopping)

	if h.offline {
		p.feat = map[string]featureState{"tasks": {Live: true, Holder: "work-net"}}
	}
}

// Stopping, a stopped task, an open chat and a live the planner leave a note unstarted with its attempts untouched, even
// where the note is past its timeout and out of attempts.
func TestCallHQHoldsSpendNoAttempt(t *testing.T) {
	t.Parallel()

	for name, hold := range map[string]callHold{
		"stopped":           {stopped: true},
		"chat open":         {chat: true},
		"running planner":   {inTab: true},
		"headless run live": {headless: true},
		"offline":           {offline: true},
		"no planner row":    {noRow: true},
		"stopping":          {stopping: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, rig := callPatrol(t)

			callSay(t, p, userName)

			_, err := p.db.ExecContext(t.Context(), `UPDATE delivery SET attempts = ?, timeout_at = 1`, p.cfg.DeliveryAttempts)
			noErr(t, err)

			hold.apply(t, p)
			callRedeliver(t, p)

			if m := lastMessage(t, p.db); len(rig.starts) != 0 || callProblems(p) != 0 || m.transport != "queued" || m.attempts != p.cfg.DeliveryAttempts {
				t.Errorf("starts %v, %d problems, row %s with %d attempts", rig.starts, callProblems(p), m.transport, m.attempts)
			}
		})
	}
}

// A message of patrol's own to an ended planner starts nothing and spends no attempt; the next run takes it with a note.
func TestCallHQPatrolMessageWaits(t *testing.T) {
	t.Parallel()

	for _, from := range []string{patrolName, "instruction", "devkube"} {
		p, rig := callPatrol(t)

		callSay(t, p, from)
		callBackdate(t, p)
		callRedeliver(t, p)
		callRedeliver(t, p)

		if m := lastMessage(t, p.db); len(rig.starts) != 0 || callProblems(p) != 0 || m.transport != "queued" || m.attempts != 0 {
			t.Fatalf("%s: starts %v, %d problems, row %s with %d attempts", from, rig.starts, callProblems(p), m.transport, m.attempts)
		}

		callSay(t, p, userName)
		callRedeliver(t, p)

		waiting, err := p.sessions.Pending(t.Context(), "K-1")
		if len(rig.starts) != 1 || err != nil || len(waiting) != 0 {
			t.Errorf("%s: after a note starts %v, %d waiting, %v", from, rig.starts, len(waiting), err)
		}
	}
}

// The research chat's hand-off to an ended planner starts it in one pass; a patrol message alone does not.
func TestReopenCallsPlannerForChatResult(t *testing.T) {
	t.Parallel()

	p, rig := callPatrol(t)

	callSay(t, p, patrolName)
	callRedeliver(t, p)

	if len(rig.starts) != 0 {
		t.Fatalf("started for a patrol message: %v", rig.starts)
	}

	callSay(t, p, session.TaskChatName("K-1"))
	callBackdate(t, p)
	callRedeliver(t, p)

	waiting, err := p.sessions.Pending(t.Context(), "K-1")
	if len(rig.starts) != 1 || err != nil || len(waiting) != 0 {
		t.Errorf("starts %v, %d waiting, %v", rig.starts, len(waiting), err)
	}
}

// The foreman's or another task's message starts the planner only while its task has an open part, once per message.
func TestCallPlannerForOtherTaskMessage(t *testing.T) {
	t.Parallel()

	for _, from := range []string{"K-2", tracker.RoleForeman} {
		t.Run(from, func(t *testing.T) {
			t.Parallel()

			p, rig := callPatrol(t)
			ctx := t.Context()

			_, err := p.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-2')`)
			noErr(t, err)
			noErr(t, p.sessions.Put(ctx, &session.Session{Name: "K-2", Kind: session.KindPlanner, Task: "K-2",
				State: session.StateEnded, StartedAt: 1}))

			callSay(t, p, from)
			callBackdate(t, p)
			callRedeliver(t, p)

			if m := lastMessage(t, p.db); len(rig.starts) != 0 || callProblems(p) != 0 || m.transport != "queued" || m.attempts != 0 {
				t.Fatalf("no open part: starts %v, row %s with %d attempts", rig.starts, m.transport, m.attempts)
			}

			_, err = p.tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindPart, Task: "K-1", Name: "api", Repo: "app",
				Branch: "K-1-api", Origin: tracker.OriginUser, Title: "p"})
			noErr(t, err)
			callRedeliver(t, p)

			if len(rig.starts) != 1 {
				t.Fatalf("starts with an open part: %v", rig.starts)
			}

			callStop(t, p)
			callBackdate(t, p)
			callRedeliver(t, p)

			if len(rig.starts) != 1 {
				t.Errorf("a read message started the planner again: %v", rig.starts)
			}
		})
	}
}

// A note to an ended planner while tasks is not ready starts nothing and spends no attempt; it goes through once ready.
func TestCallWaitsWhileNotReady(t *testing.T) {
	t.Parallel()

	p, rig := callPatrol(t)
	p.feat = map[string]featureState{"tasks": {Live: true, Hand: true}}

	callSay(t, p, userName)
	callBackdate(t, p)
	callRedeliver(t, p)
	callRedeliver(t, p)

	if m := lastMessage(t, p.db); len(rig.starts) != 0 || callProblems(p) != 0 || m.transport != "queued" || m.attempts != 0 {
		t.Fatalf("starts %v, %d problems, row %s with %d attempts", rig.starts, callProblems(p), m.transport, m.attempts)
	}

	p.feat = map[string]featureState{"tasks": {Live: true, Ready: true, Hand: true}}

	callRedeliver(t, p)

	if len(rig.starts) != 1 {
		t.Errorf("starts %v once tasks is ready, want one", rig.starts)
	}
}

// A note on a task the planner never ran for starts nothing and fails nothing; it waits for the first run.
func TestCallHQNeverStartedKeepsNote(t *testing.T) {
	t.Parallel()

	p, rig := callPatrol(t)
	ctx := t.Context()

	noErr(t, p.sessions.DeleteRow(ctx, "K-1"))

	callSay(t, p, userName)
	callRedeliver(t, p)

	waiting, err := p.sessions.Pending(ctx, "K-1")
	if err != nil {
		t.Fatal(err)
	}

	if attempts := lastMessage(t, p.db).attempts; len(rig.starts) != 0 || attempts != 0 || callProblems(p) != 0 || len(waiting) != 1 {
		t.Fatalf("starts %v, %d attempts, %d problems, %d waiting", rig.starts, attempts, callProblems(p), len(waiting))
	}

	planner := &session.Session{Name: "K-1", Kind: session.KindPlanner, Task: "K-1", State: session.StateEnded, StartedAt: 1}
	noErr(t, p.sessions.Put(ctx, planner))

	if waiting, err = p.sessions.Pending(ctx, "K-1"); err != nil || len(waiting) != 1 {
		t.Fatalf("after the planner row exists: %d waiting, %v", len(waiting), err)
	}
}

// A note waiting while the task's research chat is open starts nothing and fails nothing; the planner starts once the chat ends,
// unless the task is stopped.
func TestCallHQHeldByChat(t *testing.T) {
	t.Parallel()

	for _, stopped := range []bool{false, true} {
		p, rig := callPatrol(t)
		ctx := t.Context()

		callSay(t, p, userName)

		chat := &session.Session{Name: session.TaskChatName("K-1"), Kind: session.KindChat, Task: "K-1", State: session.StateRunning,
			StartedAt: 1}
		noErr(t, p.sessions.Put(ctx, chat))

		callRedeliver(t, p)

		if attempts := lastMessage(t, p.db).attempts; len(rig.starts) != 0 || attempts != 0 || callProblems(p) != 0 {
			t.Fatalf("stopped %t: during the chat starts %v, %d attempts, %d problems", stopped, rig.starts, attempts, callProblems(p))
		}

		// A start that meets the chat between the check and the row spends no attempt either.
		rig.fail = tasks.ErrChatOpen

		noErr(t, p.sessions.Ended(ctx, chat.Name))
		callRedeliver(t, p)

		if attempts := lastMessage(t, p.db).attempts; attempts != 0 || callProblems(p) != 0 {
			t.Fatalf("stopped %t: a refused start spent %d attempts", stopped, attempts)
		}

		rig.fail = nil

		if stopped {
			noErr(t, p.tasks.SetRun(ctx, "K-1", tracker.RunStop, userName))
		}

		callRedeliver(t, p)

		if want := map[bool]int{false: 1, true: 0}[stopped]; len(rig.starts) != want {
			t.Errorf("stopped %t: starts after the chat %v, want %d", stopped, rig.starts, want)
		}
	}
}

// callSpend fails the starts from attempt number from to the limit, each past the timeout of the last.
func callSpend(t *testing.T, p *Patrol, rig *callRig, from int) {
	t.Helper()

	for want := from; want <= p.cfg.DeliveryAttempts; want++ {
		rig.fail = errNoStart

		callBackdate(t, p)
		callRedeliver(t, p)

		if got := lastMessage(t, p.db).attempts; got != want {
			t.Fatalf("attempt %d recorded as %d", want, got)
		}
	}

	rig.fail = nil
}

// A failed first start counts one attempt and sets the planner timeout, with no alert yet.
func wantFirstAttempt(t *testing.T, p *Patrol) {
	t.Helper()

	m := lastMessage(t, p.db)
	if want := time.Now().Add(p.cfg.PlannerTimeout).Unix(); m.attempts != 1 || m.timeoutAt < want-5 || m.timeoutAt > want+5 {
		t.Fatalf("after a failed start: %d attempts, timeout_at %d, want 1 and about %d", m.attempts, m.timeoutAt, want)
	}

	if callProblems(p) != 0 || !callJournaled(t, p, "did not start", errNoStart.Error()) {
		t.Fatalf("a failed start: %d problems, journal lacks the failure", callProblems(p))
	}
}

// A start no ack follows is retried only past the planner timeout, three times; then no start follows and the bus job
// fails the row.
func TestCallHQRedeliversThenFails(t *testing.T) {
	t.Parallel()

	p, rig := callPatrol(t)

	callSay(t, p, userName)

	rig.fail = errNoStart

	callRedeliver(t, p)
	wantFirstAttempt(t, p)

	rig.fail = nil

	callRedeliver(t, p)

	if got := lastMessage(t, p.db).attempts; len(rig.starts) != 0 || got != 1 {
		t.Fatalf("retried within the timeout: starts %v, %d attempts", rig.starts, got)
	}

	callSpend(t, p, rig, 2)
	callBackdate(t, p)
	callRedeliver(t, p)

	m := lastMessage(t, p.db)

	if len(rig.starts) != 0 || m.attempts != p.cfg.DeliveryAttempts || callProblems(p) != 0 {
		t.Fatalf("after exhaustion: starts %v, %d attempts, %d problems", rig.starts, m.attempts, callProblems(p))
	}

	counts, err := bus.Sweep(t.Context(), p.db, p, bus.SweepLimits{Attempts: p.cfg.DeliveryAttempts}, time.Now().Unix())
	if m = lastMessage(t, p.db); err != nil || counts[bus.ReasonAttempts] != 1 || m.transport != "failed" {
		t.Errorf("sweep: %v, %v; row %s; want the exhausted row failed", counts, err, m.transport)
	}
}

// The attempts live in the database: a fresh patrol keeps the count and still starts nothing for an exhausted note.
func TestCallHQAttemptsSurviveRestart(t *testing.T) {
	t.Parallel()

	p, rig := callPatrol(t)

	callSay(t, p, userName)
	callSpend(t, p, rig, 1)

	if callProblems(p) != 0 {
		t.Fatalf("an alert before the attempts ran out")
	}

	q := &Patrol{manifest: testManifest(), db: p.db, sessions: p.sessions, tasks: p.tasks, board: dashboard.NewKeeper("", testManifest(), jobSpecs()), cfg: p.cfg, startCall: p.startCall}

	callBackdate(t, p)
	callRedeliver(t, q)

	if got := lastMessage(t, q.db).attempts; callProblems(q) != 0 || len(rig.starts) != 0 || got != p.cfg.DeliveryAttempts {
		t.Errorf("fresh patrol: %d problems, starts %v, %d attempts", callProblems(q), rig.starts, got)
	}
}

// A row the run read at SessionStart, with the run ended before its Stop, returns to the queue with its attempts and
// starts the next run once its timeout passes.
func TestCallHQCrashedRunRedelivers(t *testing.T) {
	t.Parallel()

	p, rig := callPatrol(t)

	callSay(t, p, userName)
	callRedeliver(t, p)

	if m := lastMessage(t, p.db); len(rig.starts) != 1 || m.transport != "delivered" || m.attempts != 1 {
		t.Fatalf("first run: starts %v, row %s with %d attempts", rig.starts, m.transport, m.attempts)
	}

	callSet(t, p, map[string]any{"state": session.StateEnded})
	callRedeliver(t, p)

	if m := lastMessage(t, p.db); len(rig.starts) != 1 || m.transport != "queued" || m.attempts != 1 {
		t.Fatalf("after the crash: starts %v, row %s with %d attempts; want it queued and unchanged", rig.starts, m.transport, m.attempts)
	}

	callBackdate(t, p)
	callRedeliver(t, p)

	if m := lastMessage(t, p.db); len(rig.starts) != 2 || m.attempts != 2 {
		t.Errorf("next run: starts %v, %d attempts", rig.starts, m.attempts)
	}
}

package boardhealth

import (
	"cmp"
	"database/sql"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/flow"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

// night is the end of a night on which no step started from 02:49 to 08:02.
var night = time.Date(2026, 12, 25, 8, 2, 0, 0, time.UTC)

type board struct {
	*testing.T

	db *sql.DB
}

func newBoard(t *testing.T) *board {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return &board{t, db}
}

func (b *board) exec(query string, args ...any) int64 {
	b.Helper()

	res, err := b.db.ExecContext(b.Context(), query, args...)
	if err != nil {
		b.Fatal(err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		b.Fatal(err)
	}

	return id
}

func (b *board) item(kind tracker.Kind, state tracker.State) int64 {
	b.Helper()

	category, task, repo := "bug", "", ""
	if kind != tracker.KindIssue {
		category, repo = "", "group/app"
	}

	if kind == tracker.KindPart {
		task = "DEMO-1"
	}

	return b.exec(`INSERT INTO item (created, updated, kind, category, origin, task, repo, branch, title, state, attempt)
		VALUES (1, 1, ?, ?, 'user', ?, ?, (SELECT 'b' || count(*) FROM item), 'A title', ?, 1)`, kind, category, task, repo, state)
}

func (b *board) event(at int64, kind, actor, text string, item int64, payload string) {
	b.Helper()
	b.exec(`INSERT INTO event (at, kind, actor, text, item, payload) VALUES (?, ?, ?, ?, ?, ?)`, at, kind, actor, text, item, payload)
}

func (b *board) step(item int64, step string, round int, ended int64, result, tree, brief string) int64 {
	b.Helper()

	return b.exec(`INSERT INTO item_step (item, attempt, step, round, role, started, ended, result, tree, brief)
		VALUES (?, 1, ?, ?, 'coder', ?, ?, ?, ?, ?)`, item, step, round, max(ended-60, 1), ended, result, tree, brief)
}

func (b *board) problem(item int64, reason string) {
	b.Helper()
	b.event(10, tracker.EventProblem, tracker.RolePatrol, "needs you: "+reason, item, `{}`)
}

func (b *board) ask(item, at int64, text string) {
	b.Helper()
	b.toUser(bus.KindQuestion, item, at, text)
}

func (b *board) toUser(kind string, item, at int64, text string) {
	b.Helper()

	_, err := bus.Insert(b.Context(), b.db, &bus.Row{At: at, Channel: bus.ChannelItem, Recipient: bus.SubscriberUser, Sender: tracker.RoleSteward,
		Kind: kind, Expects: bus.ExpectsAnswer, Item: item, Blocks: bus.Blocks{Text: &bus.Text{Markdown: text}}})
	if err != nil {
		b.Fatal(err)
	}
}

// waits puts the item in waiting since at.
func (b *board) waits(item int64, reason, ref string, at int64) {
	b.Helper()
	b.exec(`UPDATE item SET state = 'waiting', waiting_reason = ?, waiting_ref = ? WHERE id = ?`, reason, ref, item)
	b.event(at, tracker.EventState, tracker.RolePatrol, "", item, `{"to":"waiting"}`)
}

// breakage is an issue of the level breakage.
func (b *board) breakage(state tracker.State) int64 {
	b.Helper()

	id := b.item(tracker.KindIssue, state)
	b.exec(`UPDATE item SET level = 'breakage' WHERE id = ?`, id)

	return id
}

func (b *board) awake(from, to time.Time) {
	b.Helper()

	for at := from; at.Before(to); at = at.Add(time.Minute) {
		b.exec(`INSERT INTO job_run (job, owner, feature, started) VALUES ('item-steps', 'patrol', 'issues', ?)`, at.Unix())
	}
}

func (b *board) decide(item int64, reason string) {
	b.Helper()
	b.exec(`INSERT INTO item_decision (item, reason, decided_at) VALUES (?, ?, 1)`, item, reason)
}

func (b *board) findings(who string, st State, now time.Time) []Finding {
	b.Helper()

	got, err := Load(b.Context(), b.db, who, st, now)
	if err != nil {
		b.Fatal(err)
	}

	return got.check()
}

// only checks that the findings are one of the rule on the item, or none for rule "".
func (b *board) only(got []Finding, rule string, item int64) {
	b.Helper()

	if rule == "" && len(got) == 0 {
		return
	}

	if len(got) != 1 || got[0].Rule != rule || got[0].Item != item || got[0].Subject == "" {
		b.Errorf("findings %+v; want one %q of item %d", got, rule, item)
	}
}

func TestRules(t *testing.T) {
	t.Parallel()

	const reason = "coder blocked: the brief contradicts the plan"

	retry := func(b *board, item int64, actor, step, text string, after int64) {
		b.exec(`INSERT INTO event (at, kind, actor, item, payload) VALUES (10, ?, ?, ?, json_object('step', ?, 'text', ?, 'after', ?))`,
			tracker.EventRetried, actor, item, step, text, after)
	}
	// retried seeds one round of the code step per result, each rerun by the actor.
	retried := func(actor, text string, results ...string) func(*board, int64) {
		return func(b *board, i int64) {
			for n, result := range results {
				retry(b, i, actor, tracker.StepCode, text, b.step(i, tracker.StepCode, n+1, 100, result, "", ""))
			}
		}
	}

	for _, c := range []struct {
		name string
		seed func(b *board, item int64)
		rule string
	}{
		{"one reason", func(b *board, i int64) { b.problem(i, reason) }, ""},
		{"two reasons", func(b *board, i int64) { b.problem(i, reason); b.problem(i, "another") }, ""},
		{"issue 1640, the coder blocked twice for one reason", func(b *board, i int64) {
			b.step(i, tracker.StepCode, 1, 100, tracker.ResBlocked, "t1", "b1")
			b.problem(i, reason)
			b.step(i, tracker.StepCode, 2, 200, tracker.ResBlocked, "t1", "b2")
			b.problem(i, reason)
		}, RuleNeedsYou},
		{"two team reviews with threads", func(b *board, i int64) {
			b.problem(i, flow.ReasonThreadsLeft)
			b.problem(i, flow.ReasonThreadsLeft)
		}, ""},
		{"user comments", func(b *board, i int64) { b.problem(i, "user comment"); b.problem(i, "user comment") }, ""},
		{"a settled item", func(b *board, i int64) {
			b.problem(i, reason)
			b.problem(i, reason)
			b.exec(`UPDATE item SET state = 'done' WHERE id = ?`, i)
		}, ""},

		{"equal input", func(b *board, i int64) {
			b.step(i, tracker.StepCode, 1, 100, tracker.ResDone, "t1", "b1")
			b.step(i, tracker.StepReview, 1, 150, tracker.ResFindings, "t2", "b3")
			b.step(i, tracker.StepCode, 2, 200, tracker.ResDone, "t1", "b1")
		}, RuleSameInput},
		{"equal tree, another brief", func(b *board, i int64) {
			b.step(i, tracker.StepCode, 1, 100, tracker.ResDone, "t1", "b1")
			b.step(i, tracker.StepCode, 2, 200, tracker.ResDone, "t1", "b2")
		}, ""},
		{"no stored brief", func(b *board, i int64) {
			b.step(i, tracker.StepChecks, 1, 100, tracker.ResFailed, "t1", "")
			b.step(i, tracker.StepChecks, 2, 200, tracker.ResFailed, "t1", "")
		}, ""},
		{"a stopped and a lost round", func(b *board, i int64) {
			b.step(i, tracker.StepCode, 1, 100, tracker.ResStopped, "t1", "b1")
			b.step(i, tracker.StepCode, 2, 200, tracker.ResLost, "t1", "b1")
			b.step(i, tracker.StepCode, 3, 300, tracker.ResDone, "t1", "b1")
		}, ""},
		{"an older pair", func(b *board, i int64) {
			b.step(i, tracker.StepCode, 1, 100, tracker.ResDone, "t1", "b1")
			b.step(i, tracker.StepCode, 2, 200, tracker.ResDone, "t1", "b1")
			b.step(i, tracker.StepCode, 3, 300, tracker.ResDone, "t2", "b1")
		}, ""},

		{"one retry", retried(tracker.AuthorUser, "x", tracker.ResFailed), ""},
		{"retries of two steps", func(b *board, i int64) {
			for _, step := range []string{tracker.StepCode, tracker.StepReview} {
				retry(b, i, tracker.AuthorUser, step, "x", b.step(i, step, 1, 100, tracker.ResFailed, "", ""))
			}
		}, ""},
		{"two failed rounds retried by the user and the leader", func(b *board, i int64) {
			retry(b, i, tracker.AuthorUser, tracker.StepCode, "", b.step(i, tracker.StepCode, 1, 100, tracker.ResFailed, "", ""))
			retry(b, i, tracker.RoleSteward, tracker.StepCode, "x", b.step(i, tracker.StepCode, 2, 200, tracker.ResBlocked, "", ""))
		}, RuleRetried},
		{"one failed round retried twice", func(b *board, i int64) {
			id := b.step(i, tracker.StepCode, 1, 100, tracker.ResFailed, "", "")
			retry(b, i, tracker.AuthorUser, tracker.StepCode, "x", id)
			retry(b, i, tracker.RoleSteward, tracker.StepCode, "x", id)
		}, ""},
		{"reruns after an answer", retried(tracker.AuthorUser, "", tracker.ResWontfix, tracker.ResWontfix), ""},
		{"reruns after a comment", retried(tracker.RoleSteward, "x", tracker.ResGroomed, tracker.ResGroomed), ""},
		{"patrol's and the deputy's retries", func(b *board, i int64) {
			for n, actor := range []string{tracker.RolePatrol, tracker.AuthorDeputy, tracker.RolePatrol} {
				retry(b, i, actor, tracker.StepCode, "x", b.step(i, tracker.StepCode, n+1, 100, tracker.ResFailed, "", ""))
			}
		}, ""},
		{"reruns of stopped rounds", retried(tracker.AuthorUser, "", tracker.ResStopped, tracker.ResStopped), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			b := newBoard(t)
			item := b.item(tracker.KindIssue, tracker.StateWorking)
			c.seed(b, item)

			b.only(b.findings(leader.Steward, State{Ready: true}, night), c.rule, item)

			for _, other := range []string{leader.Foreman, leader.Inspector} {
				b.only(b.findings(other, State{Ready: true}, night), "", 0)
			}
		})
	}
}

type idleRow struct {
	name   string
	seed   func(b *board)
	st     State
	awake  time.Duration // patrol ran jobs so long from start
	rule   string
	facts  []string
	leader string // "" for the steward
}

func (c *idleRow) run(t *testing.T, start time.Time) {
	t.Helper()

	who := cmp.Or(c.leader, leader.Steward)
	b := newBoard(t)
	b.intake(who)
	c.seed(b)
	b.awake(start, start.Add(c.awake))

	got := b.findings(who, c.st, night)
	b.only(got, c.rule, 0)

	for _, f := range c.facts {
		if len(got) == 1 && !strings.Contains(got[0].Text, f) {
			t.Errorf("finding lacks %q:\n%s", f, got[0].Text)
		}
	}
}

func TestIdleRules(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 12, 25, 2, 49, 0, 0, time.UTC)
	asked := func(b *board) {
		b.ask(b.item(tracker.KindIssue, tracker.StateAsking), start.Add(-time.Hour).Unix(), "Which of the two?")
		b.ask(b.item(tracker.KindIssue, tracker.StateWorking), start.Unix(), "Land it?")

		held := b.item(tracker.KindIssue, tracker.StateGroomed)
		b.exec(`UPDATE item SET approvals = '[{"bind":"after:groom","by":"user","open":true}]' WHERE id = ?`, held)
		b.ask(held, start.Add(-2*time.Hour).Unix(), "Approve the groom?")
	}
	groomed := func(reason string) func(*board) {
		return func(b *board) {
			id := b.item(tracker.KindIssue, tracker.StateGroomed)
			if reason != "" {
				b.decide(id, reason)
			}
		}
	}
	ready := State{Ready: true}
	holds := State{Ready: true, HoldTake: []string{"breakage"}}
	since := start.Add(-time.Hour)
	reviews := func(more tracker.State) func(*board) {
		return func(b *board) {
			b.ask(b.item(tracker.KindReview, tracker.StateAsking), since.Unix(), "Post the review?")

			if more != "" {
				b.ask(b.item(tracker.KindReview, more), since.Unix(), "Approve it?")
			}

			b.item(tracker.KindReview, tracker.StateNew)
		}
	}
	onReviews := State{Ready: true, Slots: 2, Rules: []leader.Rule{{Repos: []string{"group/app"}, Paths: []string{"group/app"}}}}

	for _, c := range []idleRow{
		{name: "full review slots", seed: reviews(tracker.StateAsking), st: onReviews, awake: time.Hour, leader: leader.Inspector},
		{name: "a free review slot", seed: reviews(""), st: onReviews, awake: time.Hour, rule: RuleIdle, facts: []string{"#2"},
			leader: leader.Inspector},
		{name: "a breakage with an ask", seed: func(b *board) {
			b.ask(b.breakage(tracker.StateAsking), since.Unix(), "Which fix?")
			groomed("")(b)
		}, st: holds, awake: time.Hour},
		{name: "a breakage without an ask", seed: func(b *board) {
			b.decide(b.breakage(tracker.StateWorking), "problem: the take failed")
			groomed("")(b)
		}, st: holds, awake: time.Hour, rule: RuleIdle, facts: []string{"#1 A title: problem", "#2 A title: the open breakage #1"}},
		{name: "a breakage that waits for a slot", seed: func(b *board) {
			b.decide(b.breakage(tracker.StateWorking), "the code step "+flow.SlotWait+"1 of 1 busy, held by #9")
			groomed("")(b)
		}, st: holds, awake: time.Hour},
		{name: "a dep of a breakage", seed: func(b *board) {
			b.waits(b.breakage(tracker.StateWorking), tracker.WaitDep, "#2", since.Unix())
			groomed("")(b)
		}, st: holds, awake: time.Hour, rule: RuleIdle, facts: []string{"#2 A title: patrol stored no reason"}},
		{name: "a main fix with an ask", seed: func(b *board) {
			fix := b.item(tracker.KindIssue, tracker.StateAsking)
			b.exec(`UPDATE item SET main_red = '["TestX"]' WHERE id = ?`, fix)
			b.ask(fix, since.Unix(), "Drop the test?")
			groomed("")(b)
		}, st: ready, awake: time.Hour},
		{name: "a part that waits for the user's action", seed: func(b *board) {
			b.waits(b.item(tracker.KindPart, tracker.StateWorking), tracker.WaitUserAction, tracker.RefProposals, since.Unix())
		}, st: ready, awake: time.Hour, leader: leader.Foreman},
		{name: "the user's action beside an ask", seed: func(b *board) {
			b.waits(b.item(tracker.KindPart, tracker.StateWorking), tracker.WaitUserAction, tracker.RefProposals, since.Unix())
			b.ask(b.item(tracker.KindPart, tracker.StateAsking), start.Unix(), "Ship it?")
		}, st: ready, awake: time.Hour, leader: leader.Foreman},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t, start)
		})
	}

	for _, c := range []struct {
		name  string
		seed  func(b *board)
		st    State
		awake time.Duration
		rule  string
		facts []string
	}{
		{"the night of 25.12", asked, ready, night.Sub(start), "", nil},
		{"under 30 minutes", groomed(""), ready, 20 * time.Minute, "", nil},
		{"one item without an ask", func(b *board) {
			asked(b)
			b.decide(b.item(tracker.KindIssue, tracker.StateWorking), "problem: the take failed")
		}, ready, time.Hour, RuleIdle, []string{"#4", "problem: the take failed"}},
		{"groomed work with a reason", groomed("waits for a dep"), ready, time.Hour, RuleIdle, []string{"#1", "waits for a dep"}},
		{"groomed work without a reason", groomed(""), ready, time.Hour, RuleIdle, []string{"#1", "patrol stored no reason"}},
		{"main is red", func(b *board) {
			groomed("")(b)
			b.exec(`UPDATE item SET state = 'waiting', waiting_reason = 'dep', main_red = '["TestX"]' WHERE id = ?`,
				b.item(tracker.KindIssue, tracker.StateWorking))
		}, ready, time.Hour, RuleIdle, []string{"main is red: its fix #2 is open"}},
		{"no work", func(*board) {}, ready, time.Hour, "", nil},
		{"off intake", func(b *board) {
			groomed("")(b)
			b.exec(`UPDATE intake SET "on" = 0`)
		}, ready, time.Hour, "", nil},
		{"a slot", groomed("the code step " + flow.SlotWait + "1 of 1 busy, held by #9"), ready, time.Hour, "", nil},
		{"the step's limit", groomed("the checks step waits for its own limit: 1 of 1 busy, held by #9"), ready, time.Hour, "", nil},
		{"the Mac", groomed("the code step waits for the Mac: its memory is short"), ready, time.Hour, "", nil},
		{"a reload", groomed(flow.HeldByIntake), ready, time.Hour, "", nil},
		{"a usage limit", groomed(""), State{Ready: true, Limited: true}, time.Hour, "", nil},
		{"a feature not ready", groomed(""), State{}, time.Hour, "", nil},
		{"a running step", func(b *board) {
			groomed("")(b)
			b.step(1, tracker.StepCode, 1, 0, "", "", "")
		}, ready, time.Hour, "", nil},
		{"the Mac slept", groomed(""), ready, 10 * time.Minute, "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			row := idleRow{name: c.name, seed: c.seed, st: c.st, awake: c.awake, rule: c.rule, facts: c.facts}
			row.run(t, start)
		})
	}

	t.Run("a proposal beside its wait", func(t *testing.T) {
		t.Parallel()

		b := newBoard(t)
		b.intake(leader.Foreman)
		b.awake(start, start.Add(time.Hour))

		part := b.item(tracker.KindPart, tracker.StateWorking)
		b.waits(part, tracker.WaitUserAction, tracker.RefProposals, since.Unix())
		b.toUser(bus.KindProposal, part, since.Unix(), "config.yml")

		b.only(b.findings(leader.Foreman, ready, night), "", 0)
	})

	t.Run("new parts and reviews", func(t *testing.T) {
		t.Parallel()

		b := newBoard(t)
		b.awake(start, start.Add(time.Hour))
		b.intake(leader.Foreman)
		b.intake(leader.Inspector)

		part, review := b.item(tracker.KindPart, tracker.StateNew), b.item(tracker.KindReview, tracker.StateNew)
		b.exec(`UPDATE item SET author = 'alice' WHERE id = ?`, review)
		b.only(b.findings(leader.Foreman, ready, night), "", 0)
		b.only(b.findings(leader.Inspector, ready, night), "", 0)

		b.exec(`INSERT INTO item_doc (item, kind, version, at, actor, body) VALUES (?, ?, 1, 1, 'lead', '{}')`, part, tracker.DocSpec)
		b.only(b.findings(leader.Foreman, ready, night), RuleIdle, 0)
		b.only(b.findings(leader.Inspector, State{Ready: true, Rules: []leader.Rule{{Authors: []string{"alice"}}}}, night), RuleIdle, 0)
	})
}

func (b *board) intake(who string) {
	b.Helper()
	b.exec(`INSERT OR REPLACE INTO intake (leader, "on", by, at) VALUES (?, 1, 'user', 1)`, who)
}

// closed adds n issues taken and closed on the day so many days ago, each after the rounds given.
func (b *board) closed(daysAgo, n, rounds int) {
	b.Helper()

	at := night.AddDate(0, 0, -daysAgo).Unix()

	for range n {
		id := b.item(tracker.KindIssue, tracker.StateDone)
		b.exec(`UPDATE item SET created = ?1, closed = ?1 WHERE id = ?2`, at, id)
		b.event(at-3600, tracker.EventState, tracker.RolePatrol, "", id, `{"to":"working"}`)

		for r := range rounds {
			b.step(id, tracker.StepGroom, r+1, at, tracker.ResDone, "", "")
		}
	}
}

// landedIssue is an issue closed the day before with the state, design and size.
func (b *board) landedIssue(state tracker.State, design, size string) int64 {
	b.Helper()

	id := b.item(tracker.KindIssue, state)
	b.exec(`UPDATE item SET created = ?1 - 7200, closed = ?1, size = ?2, shape = json_object('design', ?3) WHERE id = ?4`,
		night.AddDate(0, 0, -1).Unix(), size, design, id)

	return id
}

// work adds an ended step of so many seconds.
func (b *board) work(item int64, attempt int, step string, round, secs, slept int, result, output string) {
	b.Helper()
	b.exec(`INSERT INTO item_step (item, attempt, step, round, role, started, ended, slept, result, output)
		VALUES (?1, ?2, ?3, ?4, 'coder', 1000, 1000 + ?5, ?6, ?7, ?8)`, item, attempt, step, round, secs, slept, result, output)
}

func (b *board) launched(item int64, role string, tokens int, usage string) {
	b.Helper()
	b.exec(`INSERT INTO launch (session, kind, claude_id, transcript, started, tokens, usage) VALUES (?1, 'step', ?1, '', ?2, ?3, ?4)`,
		tracker.StepSession(item, role, 1), night.AddDate(0, 0, -1).Unix()-3600, tokens, usage)
}

func TestIssueFigures(t *testing.T) {
	t.Parallel()

	const none = `{}`

	b := newBoard(t)

	full := b.landedIssue(tracker.StateDone, tracker.DesignCheck, tracker.SizeS)
	b.work(full, 1, tracker.StepCode, 1, 600, 60, tracker.ResDone, none)
	b.work(full, 1, tracker.StepChecks, 1, 400, 0, tracker.ResPassed, `{"waited":100}`)
	b.work(full, 1, tracker.StepReview, 1, 60, 0, tracker.ResStopped, none)
	b.work(full, 1, tracker.StepReview, 2, 60, 0, tracker.ResFindings, `{"findings":[{"severity":"nit"},{"severity":"should"}]}`)
	b.work(full, 1, tracker.StepDesign, 1, 60, 0, tracker.ResFindings, `{"findings":[{"severity":"nit"}]}`)
	b.work(full, 2, tracker.StepCode, 1, 300, 0, tracker.ResDone, none)
	b.work(full, 2, tracker.StepReview, 1, 0, 0, tracker.ResClean, none)
	b.launched(full, tracker.RoleCoder, 7, `{"input":100000,"cache_creation":200000,"output":60000,"cache_read":1000000}`)
	b.launched(full, tracker.RoleReviewer, 50000, "")

	for actor, keys := range map[string][]string{tracker.AuthorUser: {"Approve", tracker.KeyRework}, tracker.AuthorDeputy: {tracker.KeyRework}} {
		for _, key := range keys {
			b.event(10, tracker.EventAnswered, actor, "", full, `{"key":"`+key+`"}`)
		}
	}

	plainOne := b.landedIssue(tracker.StateDone, "", tracker.SizeM)
	b.work(plainOne, 1, tracker.StepCode, 1, 60, 0, tracker.ResDone, none)
	b.work(plainOne, 1, tracker.StepReview, 1, 60, 0, tracker.ResClean, none)
	b.launched(plainOne, tracker.RoleCoder, 20000, "")

	for _, i := range []struct {
		design, size string
		tokens       int
	}{
		{tracker.DesignMockup, tracker.SizeM, 30000}, {tracker.DesignMockup, tracker.SizeL, 40000}, {tracker.DesignMockup, tracker.SizeL, 0},
		{tracker.DesignNone, tracker.SizeS, 5000}, {tracker.DesignNone, tracker.SizeL, 60000},
	} {
		id := b.landedIssue(tracker.StateDone, i.design, i.size)
		b.work(id, 1, tracker.StepCode, 1, 60, 0, tracker.ResDone, none)

		if i.tokens > 0 {
			b.launched(id, tracker.RoleCoder, i.tokens, "")
		}
	}

	b.work(b.landedIssue(tracker.StateWontfix, tracker.DesignCheck, tracker.SizeS), 1, tracker.StepCode, 1, 60, 0, tracker.ResDone, none)
	b.work(b.landedIssue(tracker.StateDone, tracker.DesignCheck, tracker.SizeS), 1, tracker.StepGroom, 1, 60, 0, tracker.ResDone, none)

	b.save()

	want := map[string]span{
		"own-time-ui": {25, 4}, "own-time-no-ui": {4, 3},
		"code-rounds-ui": {5, 4}, "code-rounds-no-ui": {3, 3},
		"tokens-s-ui": {510000, 1}, "tokens-m-ui": {30000, 1}, "tokens-l-ui": {40000, 1},
		"tokens-s-no-ui": {5000, 1}, "tokens-m-no-ui": {20000, 1}, "tokens-l-no-ui": {60000, 1},
		"first-design-ui": {1, 1}, "first-review-ui": {0, 1}, "first-review-no-ui": {1, 1},
		"questions-ui": {2, 4}, "questions-no-ui": {0, 3},
		"reworks-ui": {1, 4}, "reworks-no-ui": {0, 3},
	}

	days, err := storedDays(t.Context(), b.db, leader.Steward, "", 0)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]span{}

	for _, d := range days {
		got[d.name] = d.span
	}

	for _, f := range issueFigures() {
		w, ok := want[f.name]
		if g := got[f.name]; !ok || g != w {
			t.Errorf("%s stored %+v, want %+v (known %t)", f.name, g, w, ok)
		}
	}

	if n := len(issueFigures()); n != len(want) {
		t.Errorf("%d figures, want %d", n, len(want))
	}
}

func TestQueueGrowthLanded(t *testing.T) {
	t.Parallel()

	b := newBoard(t)
	day := func(daysAgo int) int64 { return night.AddDate(0, 0, -daysAgo).Unix() }
	landed := func(state tracker.State) int64 {
		id := b.item(tracker.KindIssue, state)
		b.exec(`UPDATE item SET created = ? WHERE id = ?`, day(3), id)
		b.event(day(2), tracker.EventState, tracker.RolePatrol, "", id, `{"to":"landed"}`)

		return id
	}
	queue := figures(leader.Steward)
	f := &queue[slices.IndexFunc(queue, func(f figure) bool { return f.name == "queue-growth" })]
	check := func(when string) {
		t.Helper()

		got, err := f.samples(t.Context(), b.db, tracker.KindIssue, day(10))
		if err != nil {
			t.Fatal(err)
		}

		sums := map[int64]float64{}
		for _, s := range got {
			sums[(night.Unix()/daySeconds*daySeconds-s.day)/daySeconds] += s.value
		}

		if want := (map[int64]float64{3: 2, 2: -1}); !maps.Equal(sums, want) {
			t.Errorf("%s: growth by days ago %v, want %v", when, sums, want)
		}
	}

	waits := landed(tracker.StateLanded)
	landed(tracker.StateWorking) // reopened: still queued

	check("landed")

	b.exec(`UPDATE item SET state = 'done', closed = ? WHERE id = ?`, day(1), waits)
	check("then closed")
}

func TestTrend(t *testing.T) {
	t.Parallel()

	const week = 10

	for _, c := range []struct {
		name          string
		more, total   bool
		last          float64
		before        []float64
		worse, better bool
	}{
		{"less is better, above", false, false, 4, []float64{2, 2, 2}, true, false},
		{"less is better, at the factor", false, false, 3, []float64{2, 2, 2}, false, false},
		{"less is better, below", false, false, 1.7, []float64{2, 2, 2}, false, true},
		{"less is better, by too little", false, false, 1.9, []float64{2, 2, 2}, false, false},
		{"less is better, not below each week", false, false, 1.5, []float64{2, 2, 1, 2}, false, false},
		{"a share, below", true, false, 0.25, []float64{0.5, 0.5, 0.5}, true, false},
		{"a share, at the factor", true, false, 2, []float64{3, 3, 3}, false, false},
		{"a share, above", true, false, 0.75, []float64{0.5, 0.5, 0.5}, false, true},
		{"a share, by too little", true, false, 0.52, []float64{0.5, 0.5, 0.5}, false, false},
		{"a share, not above each week", true, false, 0.75, []float64{0.5, 0.5, 1, 0.5}, false, false},
		{"a falling total, faster", false, true, -12, []float64{-10, -10, -10}, false, true},
		{"a falling total, by too little", false, true, -10.5, []float64{-10, -10, -10}, false, false},
		{"a falling total that grew", false, true, 3, []float64{-2, -2, -2}, true, false},
		{"two weeks before", false, false, 9, []float64{2, 2}, false, false},
		{"one event over none", false, true, 1, []float64{0, 0, 0}, false, false},
		{"two events over none", false, false, 0.2, []float64{0, 0, 0}, false, false},
		{"a total over none", false, true, 3, []float64{0, 0, 0}, true, false},
	} {
		var w figureWeeks

		w.more, w.total = c.more, c.total

		for k, v := range append([]float64{c.last}, c.before...) {
			if !c.total {
				v *= week
			}

			w.weeks[k] = span{v, week}
		}

		if _, worse, better := w.trend(); worse != c.worse || better != c.better {
			t.Errorf("%s: worse %t, better %t; want %t, %t", c.name, worse, better, c.worse, c.better)
		}
	}
}

func TestFigureDetail(t *testing.T) {
	t.Parallel()

	b := newBoard(t)
	b.closed(20, 3, 2)
	b.exec(`UPDATE item SET title = 'An old one'`)
	b.closed(1, 2, 2)
	b.closed(1, 1, 4)
	b.save()

	detail := func() []Week {
		t.Helper()

		d, err := FigureDetail(t.Context(), b.db, leader.Steward, "rounds", night)
		if err != nil {
			t.Fatal(err)
		}

		if len(d.Weeks) != 3 || d.Reading.Value != "2.7" || d.Reading.Usual != "" {
			t.Fatalf("detail %+v, want three weeks and the last one's value", d)
		}

		return d.Weeks
	}

	got := detail()
	if want := []WeekItem{{6, "A title", "4.0"}, {5, "A title", "2.0"}, {4, "A title", "2.0"}}; got[0].N != 3 || got[0].Gone != 0 ||
		!slices.Equal(got[0].Items, want) {
		t.Errorf("last week %+v, want %+v", got[0], want)
	}

	if got[1].N != 0 || got[1].Value != "" || got[1].From != got[2].To {
		t.Errorf("the week with no sample %+v", got[1])
	}

	if got[2].Value != "2.0" || len(got[2].Items) != 3 || got[2].Items[0].Title != "An old one" {
		t.Errorf("the first week %+v", got[2])
	}

	b.exec(`UPDATE item SET kind = 'review', category = '', repo = 'group/app' WHERE id <= 3`)

	if w := detail()[2]; w.Value != "2.0" || w.N != 3 || w.Gone != 3 || len(w.Items) != 0 {
		t.Errorf("the first week with its items deleted %+v", w)
	}

	if _, err := FigureDetail(t.Context(), b.db, leader.Foreman, "own-time-ui", night); !errors.Is(err, ErrNoFigure) {
		t.Errorf("a figure of another leader: %v", err)
	}
}

func TestBugFigure(t *testing.T) {
	t.Parallel()

	b := newBoard(t)
	landed := func(daysAgo, n int) (ids []int64) {
		for range n {
			id := b.item(tracker.KindIssue, tracker.StateDone)
			at := night.AddDate(0, 0, -daysAgo).Unix()
			b.exec(`UPDATE item SET sha = 'abc', closed = ?1 WHERE id = ?2`, at+30*daySeconds, id)
			b.event(at, tracker.EventLanded, tracker.RolePatrol, "", id, `{}`)
			ids = append(ids, id)
		}

		return ids
	}
	bug := func(cause int64, state tracker.State) {
		b.exec(`UPDATE item SET caused_by = ? WHERE id = ?`, cause, b.item(tracker.KindIssue, state))
	}
	detail := func() *Detail {
		t.Helper()
		b.save()

		d, err := FigureDetail(t.Context(), b.db, leader.Steward, bugsFigure, night)
		if err != nil {
			t.Fatal(err)
		}

		return d
	}

	for week := 1; week <= minWeeks; week++ {
		bug(landed(week*weekDays+1, minSamples)[0], tracker.StateNew)
	}

	last := landed(1, minSamples)
	old := landed(10, 1)[0]

	if d := detail(); d.Reading.Value != "0 of 10" || d.Reading.Better || len(d.Weeks[0].Items) != 0 {
		t.Errorf("no bug yet: %+v, %+v; want no better mark and no item", d.Reading, d.Weeks[0])
	}

	bug(old, tracker.StateDone)
	bug(old, tracker.StateWontfix)
	bug(last[0], tracker.StateNew)

	d := detail()
	if got := d.Weeks[1]; got.Value != "2 of 11" || len(got.Items) != 2 || got.Items[0].Value != "1" {
		t.Errorf("a bug filed after its cause's day was stored: %+v", got)
	}

	if d.Reading.Value != "1 of 10" || d.Reading.Usual != "10% of landed" {
		t.Errorf("reading %+v", d.Reading)
	}

	b.exec(`UPDATE item SET state = ? WHERE caused_by = ?`, tracker.StateWontfix, old)

	if got := detail().Weeks[1]; got.Value != "2 of 11" || len(got.Items) != 1 {
		t.Errorf("a counted bug closed as wontfix: %+v, want the number kept", got)
	}

	b.exec(`UPDATE item SET kind = 'review', category = '', repo = 'group/app' WHERE id = ?`, old)

	if got := detail().Weeks[1]; got.Value != "2 of 11" || got.Gone != 1 {
		t.Errorf("the cause deleted: %+v, want its bug kept", got)
	}
}

func (b *board) save() {
	b.Helper()

	if err := saveFigures(b.Context(), b.db, leader.Steward, night); err != nil {
		b.Fatal(err)
	}
}

func TestFigures(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name   string
		before []int // the rounds per item of the earlier weeks, the nearest first
		n      int   // the items of the last week
		rounds int
		off    bool
	}{
		{"two earlier weeks", []int{2, 2}, 10, 9, false},
		{"few samples", []int{2, 2, 2, 2}, 9, 9, false},
		{"over the usual", []int{2, 2, 2}, 10, 4, true},
		{"at the factor", []int{2, 2, 2, 2}, 10, 3, false},
		{"below one earlier week", []int{2, 2, 6, 2}, 10, 5, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			b := newBoard(t)
			b.closed(1, c.n, c.rounds)

			for week, rounds := range c.before {
				b.closed((week+1)*weekDays+1, c.n, rounds)
			}

			b.save()

			read, err := Readings(t.Context(), b.db, leader.Steward, night)
			if err != nil {
				t.Fatal(err)
			}

			i := slices.IndexFunc(read, func(r Reading) bool { return r.Name == "rounds" })
			if i < 0 {
				t.Fatalf("no reading of rounds in %+v", read)
			}

			want := Reading{Name: "rounds", Label: "rounds per item", Value: plain(float64(c.rounds)), Off: c.off}
			if len(c.before) >= minWeeks && c.n >= minSamples {
				want.Usual = plain(float64(c.before[0]))
			}

			if read[i] != want {
				t.Errorf("reading %+v, want %+v", read[i], want)
			}

			got := b.findings(leader.Steward, State{}, night)
			if !c.off {
				b.only(got, "", 0)

				return
			}

			b.only(got, RuleFigures, 0)

			if got[0].Subject != "rounds" {
				t.Errorf("finding of %q", got[0].Subject)
			}
		})
	}

	t.Run("a pruned day", func(t *testing.T) {
		t.Parallel()

		b := newBoard(t)
		b.closed(20, 3, 2)
		b.save()
		b.exec(`UPDATE item SET kind = 'review', category = '', repo = 'group/app'`)
		b.save()

		var n int
		if err := b.db.QueryRowContext(t.Context(), `SELECT sum(n) FROM board_figure WHERE name = 'rounds'`).Scan(&n); err != nil || n != 3 {
			t.Errorf("stored samples %d, error %v; want 3", n, err)
		}
	})
}

func TestRecordTellsOnce(t *testing.T) {
	t.Parallel()

	b := newBoard(t)
	item := b.item(tracker.KindIssue, tracker.StateWorking)

	var told []Finding

	record := func(fail error) error {
		told = nil

		return Record(t.Context(), b.db, leader.Steward, State{Ready: true}, night, func(f []Finding) error {
			told = f

			return fail
		})
	}
	stored := func(want int) string {
		t.Helper()

		got, err := Standing(t.Context(), b.db, leader.Steward)
		if err != nil || len(got) != want {
			t.Fatalf("standing %+v, error %v; want %d", got, err, want)
		}

		if want == 0 {
			return ""
		}

		return got[0].Text
	}
	tells := func(want int) {
		t.Helper()

		if err := record(nil); err != nil || len(told) != want {
			t.Fatalf("told %+v, error %v; want %d", told, err, want)
		}
	}

	b.problem(item, "stuck")
	b.problem(item, "stuck")

	failed := errors.New("closed pipe")
	if err := record(failed); !errors.Is(err, failed) {
		t.Fatalf("error %v, want that of the failed tell", err)
	}

	stored(0)
	tells(1)

	first := stored(1)

	b.problem(item, "stuck")
	tells(0)

	if stored(1) == first {
		t.Error("the standing finding kept its old text")
	}

	b.exec(`UPDATE item SET state = 'done' WHERE id = ?`, item)
	tells(0)
	stored(0)

	b.exec(`UPDATE item SET state = 'working' WHERE id = ?`, item)
	tells(1)
}

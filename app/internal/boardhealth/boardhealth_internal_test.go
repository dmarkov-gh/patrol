package boardhealth

import (
	"cmp"
	"database/sql"
	"errors"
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
		{name: "full review slots", seed: reviews(tracker.StateAsking), st: onReviews, awake: time.Hour, rule: RuleAllWait,
			facts: []string{"#1", "Post the review?", "#2", "Approve it?", clock(since.Unix())}, leader: leader.Inspector},
		{name: "a free review slot", seed: reviews(""), st: onReviews, awake: time.Hour, rule: RuleIdle, facts: []string{"#2"},
			leader: leader.Inspector},
		{name: "a breakage with an ask", seed: func(b *board) {
			b.ask(b.breakage(tracker.StateAsking), since.Unix(), "Which fix?")
			groomed("")(b)
		}, st: holds, awake: time.Hour, rule: RuleAllWait, facts: []string{"#1", "Which fix?", clock(since.Unix())}},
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
		}, st: ready, awake: time.Hour, rule: RuleAllWait, facts: []string{"#1", "Drop the test?", clock(since.Unix())}},
		{name: "a part that waits for the user's action", seed: func(b *board) {
			b.waits(b.item(tracker.KindPart, tracker.StateWorking), tracker.WaitUserAction, tracker.RefProposals, since.Unix())
		}, st: ready, awake: time.Hour, rule: RuleAllWait, facts: []string{"#1", tracker.RefProposals, clock(since.Unix())},
			leader: leader.Foreman},
		{name: "the user's action beside an ask", seed: func(b *board) {
			b.waits(b.item(tracker.KindPart, tracker.StateWorking), tracker.WaitUserAction, tracker.RefProposals, since.Unix())
			b.ask(b.item(tracker.KindPart, tracker.StateAsking), start.Unix(), "Ship it?")
		}, st: ready, awake: time.Hour, rule: RuleAllWait, facts: []string{"#1", tracker.RefProposals, "#2", "Ship it?"},
			leader: leader.Foreman},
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
		{"the night of 25.12", asked, ready, night.Sub(start), RuleAllWait, []string{"#1", "#2", "#3", "Which of the two?", "Land it?",
			"Approve the groom?", clock(start.Unix()), clock(start.Add(-time.Hour).Unix()), clock(start.Add(-2 * time.Hour).Unix())}},
		{"under 30 minutes", asked, ready, 24 * time.Minute, "", nil},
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
			asked(b)
			b.exec(`UPDATE intake SET "on" = 0`)
		}, ready, time.Hour, "", nil},
		{"a slot", groomed("the code step " + flow.SlotWait + "1 of 1 busy, held by #9"), ready, time.Hour, "", nil},
		{"the step's limit", groomed("the checks step waits for its own limit: 1 of 1 busy, held by #9"), ready, time.Hour, "", nil},
		{"the Mac", groomed("the code step waits for the Mac: its memory is short"), ready, time.Hour, "", nil},
		{"a reload", groomed(flow.HeldByIntake), ready, time.Hour, "", nil},
		{"a usage limit", asked, State{Ready: true, Limited: true}, time.Hour, "", nil},
		{"a feature not ready", asked, State{}, time.Hour, "", nil},
		{"a running step", func(b *board) {
			asked(b)
			b.step(2, tracker.StepCode, 1, 0, "", "", "")
		}, ready, time.Hour, "", nil},
		{"the Mac slept", asked, ready, 10 * time.Minute, "", nil},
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

		got := b.findings(leader.Foreman, ready, night)
		b.only(got, RuleAllWait, 0)

		if len(got) == 1 && (strings.Count(got[0].Text, "#1") != 1 || !strings.Contains(got[0].Text, "config.yml")) {
			t.Errorf("the part is not listed once by its proposal:\n%s", got[0].Text)
		}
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
			b.step(id, tracker.StepCode, r+1, at, tracker.ResDone, "", "")
		}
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

			want := Reading{Name: "rounds", Label: "rounds per item"}
			if len(c.before) >= minWeeks && c.n >= minSamples {
				want.Value, want.Usual, want.Off = plain(float64(c.rounds)), plain(float64(c.before[0])), c.off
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

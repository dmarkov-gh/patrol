package patrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/deputy"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/usage"
	"patrol/internal/web"
)

func summariesOf(t *testing.T, p *Patrol) []tracker.DeputySummary {
	t.Helper()

	rows, err := p.tracker.Summaries(t.Context(), 20)
	noErr(t, err)

	return rows
}

// writtenSummary stores an ended unread summary of [since, until).
func writtenSummary(t *testing.T, p *Patrol, since, until time.Time) *tracker.DeputySummary {
	t.Helper()

	row := &tracker.DeputySummary{Since: since.Unix(), Until: until.Unix(), Cause: tracker.SummaryReturn}
	opened, err := p.tracker.OpenSummary(t.Context(), row)
	noErr(t, err)

	ended, err := p.tracker.EndSummary(t.Context(), row.ID, &tracker.SummaryEnd{})
	noErr(t, err)

	if !opened || !ended {
		t.Fatalf("summary %+v: opened %t, ended %t", row, opened, ended)
	}

	return row
}

// passTwice steps the clock at by a second before each pass, the second one being that of a restart or the next beat, and
// returns the runs started and whether a summary is still due.
func passTwice(t *testing.T, p *Patrol, at *time.Time) (started []tracker.DeputySummary, due bool) {
	t.Helper()

	for range 2 {
		*at = at.Add(time.Second)
		noErr(t, p.summaryPass(t.Context(), *at, func(_ context.Context, row *tracker.DeputySummary, prompt string) {
			if !strings.Contains(prompt, "typo") {
				t.Errorf("the prompt has no fact: %s", prompt)
			}

			started = append(started, *row)
		}))

		_, err := p.tracker.Beat(t.Context(), *at)
		noErr(t, err)
	}

	presence, err := p.tracker.Presence(t.Context())
	noErr(t, err)

	_, newest, err := p.tracker.SummaryBounds(t.Context())
	noErr(t, err)

	return started, summaryDue(presence, newest) != ""
}

// stoodOff files an issue no step ran for up to now, with the steward's intake never turned on.
func stoodOff(t *testing.T, p *Patrol, now time.Time) {
	t.Helper()

	p.tracker.SetClock(func() time.Time { return now.Add(-2 * summaryBack) })
	fileBug(t, p, "typo")

	st, err := p.summaryNow(t.Context(), now)
	noErr(t, err)

	if len(st.facts) != 1 || st.facts[0].Section != deputy.SectionStops {
		t.Errorf("facts %+v, want the stop", st.facts)
	}
}

// chooseLevel chooses level 1, unless the case has none chosen.
func chooseLevel(t *testing.T, p *Patrol, unset bool) {
	t.Helper()

	if !unset {
		noErr(t, p.tracker.SetDeputyLevel(t.Context(), 1))
	}
}

func askSummaryAt(at time.Time) func(*testing.T, *Patrol) {
	return func(t *testing.T, p *Patrol) {
		t.Helper()
		noErr(t, p.tracker.AskSummary(t.Context(), at))
	}
}

func TestSummaryStarts(t *testing.T) {
	t.Parallel()

	noon := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	left := noon.Add(-9 * time.Hour)

	for name, c := range map[string]struct {
		quiet bool // nothing happened
		here  bool // the user made no break
		unset bool // no level chosen
		setup func(t *testing.T, p *Patrol)
		cause string // "" for no run
		since time.Time
		due   bool // a summary with no run waits
	}{
		"a return with no level chosen": {unset: true, due: true},
		"an ask with no level chosen": {unset: true, here: true, cause: tracker.SummaryAsked, since: noon.Add(time.Second - summaryBack),
			setup: askSummaryAt(noon)},
		"a return over an ask with no level chosen": {unset: true, cause: tracker.SummaryReturn, since: left,
			setup: askSummaryAt(left)},
		"a return":         {cause: tracker.SummaryReturn, since: left},
		"a return to none": {quiet: true},
		"a return to a stop in an off intake": {quiet: true, setup: func(t *testing.T, p *Patrol) {
			t.Helper()
			stoodOff(t, p, noon)
		}},
		"no return": {here: true},
		"an ask with no return": {here: true, cause: tracker.SummaryAsked, since: noon.Add(time.Second - summaryBack),
			setup: askSummaryAt(noon)},
		"the fifth of the day": {setup: func(t *testing.T, p *Patrol) {
			t.Helper()

			for k := range summariesPerDay {
				at := noon.Add(time.Duration(k-summariesPerDay) * time.Minute)
				writtenSummary(t, p, left, at)
			}
		}},
		"at level off": {cause: tracker.SummaryReturn, since: left, setup: func(t *testing.T, p *Patrol) {
			t.Helper()
			noErr(t, p.tracker.SetDeputyLevel(t.Context(), 0))
		}},
		"after an unread one": {cause: tracker.SummaryReturn, since: left.Add(-9 * time.Hour), setup: func(t *testing.T, p *Patrol) {
			t.Helper()
			writtenSummary(t, p, left.Add(-9*time.Hour), left)
		}},
		"after a read one": {cause: tracker.SummaryReturn, since: left.Add(-time.Hour), setup: func(t *testing.T, p *Patrol) {
			t.Helper()

			row := writtenSummary(t, p, left.Add(-9*time.Hour), left.Add(-time.Hour))
			noErr(t, p.tracker.ReadSummary(t.Context(), row.ID))
		}},
		"a limited account": {due: true, setup: func(t *testing.T, p *Patrol) {
			t.Helper()

			account := p.accountOf(p.agentProfile(tracker.RoleEditor))
			noErr(t, p.accounts().Record(t.Context(), account, usage.Limits{Status: usage.StatusRejected, Rejected: true,
				Until: time.Now().Add(time.Hour).Unix()}))
		}},
		"a pending reload": {cause: tracker.SummaryReturn, since: left, setup: func(t *testing.T, p *Patrol) {
			t.Helper()
			p.pendingReload.Store(&web.PendingReload{})
		}},
		"a pending reload that holds": {due: true, setup: func(t *testing.T, p *Patrol) {
			t.Helper()
			p.pendingReload.Store(&web.PendingReload{Critical: true})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, ctx, at := askingPatrol(t), t.Context(), noon
			p.tracker.SetClock(func() time.Time { return at })

			chooseLevel(t, p, c.unset)

			if c.setup != nil {
				c.setup(t, p)
			}

			if !c.quiet {
				judgedAsk(t, p)
			}

			from := left
			if c.here {
				from = noon.Add(-time.Hour)
			}

			for _, beat := range []time.Time{from, noon} {
				_, err := p.tracker.Beat(ctx, beat)
				noErr(t, err)
			}

			before := len(summariesOf(t, p))

			started, due := passTwice(t, p, &at)
			if due != c.due {
				t.Errorf("due %t, want %t", due, c.due)
			}

			if c.cause == "" {
				if len(started) != 0 || len(summariesOf(t, p)) != before {
					t.Errorf("started %+v, want no run and no row", started)
				}

				return
			}

			if len(started) != 1 || started[0].Cause != c.cause || started[0].Since != c.since.Unix() || started[0].ID == 0 {
				t.Errorf("started %+v, want one %s from %s", started, c.cause, c.since)
			}
		})
	}
}

// openedSummary is a row over one land of issue #7 whose run starts now.
func openedSummary(t *testing.T, p *Patrol) *tracker.DeputySummary {
	t.Helper()

	now := time.Now().Unix()
	row := &tracker.DeputySummary{Since: now - 9000, Until: now, Cause: tracker.SummaryReturn, Facts: []tracker.SummaryFact{
		{Key: "landed-1", Section: deputy.SectionLanded, Items: []int64{7}, Text: "it works"}}}
	_, err := p.tracker.OpenSummary(t.Context(), row)
	noErr(t, err)

	return row
}

func toldLog(t *testing.T) string {
	t.Helper()

	return answerLog(t, map[string]any{"opening": "The works are done.", "lines": []map[string]any{{"keys": []string{"landed-1"}, "text": "It is done"}}})
}

func TestSummaryRunEnds(t *testing.T) {
	t.Parallel()

	failed := errors.New("no launch")

	for name, c := range map[string]struct {
		det     askDetacher
		short   bool   // the run has no time
		opening string // of the model's answer
		text    string // of the line; "" for a freed row
		err     error
	}{
		"answered":      {det: askDetacher{log: toldLog(t)}, opening: "The works are done.", text: "It is done"},
		"no answer":     {det: askDetacher{log: "\n"}, text: "it works"},
		"over its time": {det: askDetacher{hang: true}, short: true, text: "it works"},
		"a usage limit": {det: askDetacher{log: limitedLog}},
		"no launch":     {det: askDetacher{err: failed}, err: failed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := askingPatrol(t)
			if c.short {
				p.cfg.Experts.Timeout = 50 * time.Millisecond
			}

			if err := p.runSummary(t.Context(), &c.det, openedSummary(t, p), "tell it", time.Millisecond); !errors.Is(err, c.err) {
				t.Fatalf("ran: %v, want %v", err, c.err)
			}

			rows := summariesOf(t, p)
			if c.text == "" {
				if len(rows) != 0 {
					t.Errorf("rows %+v, want the row freed", rows)
				}

				return
			}

			answered := c.opening != ""
			if len(rows) != 1 || rows[0].Ended == 0 || rows[0].Opening != c.opening || len(rows[0].Lines) != 1 || (rows[0].EndWhy == "") != answered {
				t.Fatalf("rows %+v, want one with the opening %q", rows, c.opening)
			}

			if l := rows[0].Lines[0]; l.Text != c.text || l.Plain == answered || !slices.Equal(l.Items, []int64{7}) || answered && rows[0].Tokens != 10 {
				t.Errorf("line %+v and %d tokens, want %q", l, rows[0].Tokens, c.text)
			}

			wantBare(t, c.det.args)
		})
	}
}

func wantBare(t *testing.T, args []string) {
	t.Helper()

	tools := slices.Index(args, "--tools")
	if tools < 0 || args[tools+1] != "StructuredOutput" || slices.Contains(args, "--mcp-config") ||
		!slices.Contains(args, "--strict-mcp-config") || !slices.Contains(args, deputy.SummarySchema()) {
		t.Errorf("args %q, want no tool, no MCP server and the summary's schema", args)
	}
}

func TestSummaryRecovers(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		session, answered, alive, running bool
		ago                               time.Duration
		opening                           string
		rows                              int
		ended                             bool
	}{
		"dead with an answer":  {session: true, answered: true, rows: 1, ended: true, opening: "The works are done."},
		"dead without one":     {session: true, rows: 1, ended: true},
		"alive":                {session: true, alive: true, rows: 1},
		"never had a session":  {ago: time.Hour},
		"waited for right now": {ago: time.Hour, running: true, rows: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := askingPatrol(t)
			p.alive = func(*session.Session) bool { return c.alive }
			row := openedSummary(t, p)
			run, log := p.summarySession(row)

			if c.session {
				noErr(t, p.sessions.Put(t.Context(), &session.Session{Name: run, Kind: session.KindStep, State: session.StateRunning,
					Caller: tracker.AuthorDeputy, StartedAt: time.Now().Unix()}))
				noErr(t, os.MkdirAll(filepath.Dir(log), 0o755))

				text := "\n"
				if c.answered {
					text = toldLog(t)
				}

				noErr(t, os.WriteFile(log, []byte(text), 0o600))
			}

			_, err := p.db.ExecContext(t.Context(), `UPDATE deputy_summary SET started = ? WHERE id = ?`, time.Now().Add(-c.ago).Unix(), row.ID)
			noErr(t, err)

			if c.running {
				p.summing.Store(row.ID, true)
			}

			for range 2 {
				noErr(t, p.recoverSummaries(context.WithoutCancel(t.Context())))
			}

			rows := summariesOf(t, p)
			if len(rows) != c.rows || c.rows > 0 && ((rows[0].Ended != 0) != c.ended || rows[0].Opening != c.opening) {
				t.Errorf("rows %+v, want %d, ended %t with the opening %q", rows, c.rows, c.ended, c.opening)
			}
		})
	}
}

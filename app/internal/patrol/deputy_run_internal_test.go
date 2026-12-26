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
	"patrol/internal/web"
)

const limitedLog = `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":9}}` + "\n" +
	`{"type":"result","is_error":true,"api_error":"usage_limit_reached","result":"limit"}` + "\n"

// judgedAsk is an open ask of a new issue with the opened row of sage's run on it.
func judgedAsk(t *testing.T, p *Patrol) *tracker.DeputyVerdict {
	t.Helper()

	id := fileBug(t, p, "typo")
	ask, err := p.tracker.AskUser(t.Context(), &tracker.Ask{Item: id, Question: "land it?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand}, {Key: "Rework", Label: "rework", Action: tracker.ActReply}}})
	noErr(t, err)

	rows, err := p.tracker.OpenVerdicts(t.Context(), []tracker.DeputyVerdict{{Item: id, Ask: ask, Approver: "sage", Level: 3, Panel: 1,
		Mode: tracker.ToldTrial, Tree: "t1", Offers: []tracker.DeputyOffer{{Key: "Land", Action: tracker.ActLand}}}})
	noErr(t, err)

	if len(rows) != 1 {
		t.Fatalf("opened %+v, want one row", rows)
	}

	return &rows[0]
}

func passedLog(t *testing.T) string {
	t.Helper()

	return answerLog(t, map[string]any{"result": deputy.ResultPassed, "key": "Land", "text": "", "reason": "it holds",
		"facts": []map[string]string{{"path": "docs/a.md", "fact": "one line"}}, "decides": deputy.DecidesNo})
}

func verdictsOn(t *testing.T, p *Patrol, ask int64) []tracker.DeputyVerdict {
	t.Helper()

	rows, err := p.tracker.Verdicts(t.Context(), ask)
	noErr(t, err)

	return rows
}

// wantJudged fails unless the row ended with the result and one call of the deputy's, or is freed for "".
func wantJudged(t *testing.T, p *Patrol, row *tracker.DeputyVerdict, result string) {
	t.Helper()

	rows, calls := verdictsOn(t, p, row.Ask), askEvents(t, p)

	if result == "" {
		if len(rows) != 0 || len(calls) != 0 {
			t.Errorf("rows %+v, calls %+v; want the row freed", rows, calls)
		}

		return
	}

	if len(rows) != 1 || len(calls) != 1 || calls[0].Actor != tracker.AuthorDeputy || calls[0].Item != row.Item {
		t.Fatalf("rows %+v, calls %+v; want one verdict and one call of the deputy's", rows, calls)
	}

	got, passed := rows[0], result == deputy.ResultPassed
	if got.Ended == 0 || got.Result != result || (got.Pick == "Land") != passed ||
		passed && (got.Tokens != 10 || len(got.Facts) != 1 || got.Reason != "it holds") {
		t.Errorf("verdict %+v, want %s with its tokens, facts and reason", got, result)
	}
}

func TestDeputyRunOnlyReads(t *testing.T) {
	t.Parallel()

	p := askingPatrol(t)
	row := judgedAsk(t, p)
	f := &askDetacher{log: passedLog(t)}

	noErr(t, p.runJudge(t.Context(), f, row, "judge it", time.Millisecond))

	value := func(flag string) string {
		if k := slices.Index(f.args, flag); k >= 0 && k+1 < len(f.args) {
			return f.args[k+1]
		}

		return ""
	}

	if tools := value("--tools"); tools != "Read,Grep,Glob,StructuredOutput" || !slices.Contains(f.args, "--no-session-persistence") {
		t.Errorf("tools %q in %q, want the reading ones and no kept conversation", tools, f.args)
	}

	for _, tool := range []string{"Bash", "WebFetch", "WebSearch", "Agent", "Edit", "Write", "NotebookEdit"} {
		if !slices.Contains(strings.Split(value("--disallowedTools"), ","), tool) {
			t.Errorf("%s is not refused: %q", tool, value("--disallowedTools"))
		}
	}

	if slices.Contains(f.args, "--mcp-config") || !slices.Contains(f.args, "--strict-mcp-config") || !slices.Contains(f.args, deputy.JudgeSchema()) {
		t.Errorf("args %q, want no MCP server and the verdict's schema", f.args)
	}

	settings := value("--settings")
	if !strings.HasPrefix(settings, "{") {
		data, err := os.ReadFile(settings)
		noErrT(t, err)

		settings = string(data)
	}

	for _, want := range []string{filepath.Join(p.paths.Root, "_work", "issues"), `"autoMemoryEnabled":false`,
		filepath.Join(p.paths.Root, "_work", "**", "CLAUDE.md")} {
		if !strings.Contains(settings, want) {
			t.Errorf("settings %s, want %s: the lanes unread, no auto memory and no agent's instruction file", settings, want)
		}
	}

	if f.got.Caller != tracker.AuthorDeputy || f.prompt != "judge it" {
		t.Errorf("session %+v on %q, want the deputy's", f.got, f.prompt)
	}
}

func TestDeputyRunStoresItsModel(t *testing.T) {
	t.Parallel()

	p := askingPatrol(t)
	row := judgedAsk(t, p)
	init := `{"type":"system","subtype":"init","model":"claude-opus-4"}` + "\n"

	noErr(t, p.runJudge(t.Context(), &askDetacher{log: init + passedLog(t)}, row, "judge it", time.Millisecond))

	if got := verdictsOn(t, p, row.Ask); len(got) != 1 || got[0].Model != "claude-opus-4" {
		t.Errorf("verdicts %+v, want the model of the run's log", got)
	}
}

func TestDeputyRunEnds(t *testing.T) {
	t.Parallel()

	spent := `{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":900,"output_tokens":200}}}` + "\n"
	failed := errors.New("no launch")

	for name, c := range map[string]struct {
		det    askDetacher
		short  bool   // the run has no time
		result string // "" for a freed row
		err    error
	}{
		"passed":          {det: askDetacher{log: passedLog(t)}, result: deputy.ResultPassed},
		"unsure":          {det: askDetacher{log: answerLog(t, map[string]any{"result": deputy.ResultUnsure, "reason": "no idea"})}, result: deputy.ResultUnsure},
		"another option":  {det: askDetacher{log: answerLog(t, map[string]any{"result": deputy.ResultPassed, "key": "Rework", "reason": "r"})}, result: deputy.ResultUnsure},
		"no answer":       {det: askDetacher{log: spent}, result: deputy.ResultUnsure},
		"over its time":   {det: askDetacher{hang: true}, short: true, result: deputy.ResultUnsure},
		"over its tokens": {det: askDetacher{log: spent, hang: true}, result: deputy.ResultUnsure},
		"no launch":       {det: askDetacher{err: failed}, err: failed},
		"a usage limit":   {det: askDetacher{log: limitedLog}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := askingPatrol(t)
			if c.short {
				p.cfg.Experts.Timeout = 50 * time.Millisecond
			}

			row := judgedAsk(t, p)

			var mark, deliveries int64

			noErr(t, p.db.QueryRowContext(t.Context(), `SELECT max(seq), (SELECT count(*) FROM delivery) FROM event`).Scan(&mark, &deliveries))

			if err := p.runJudge(t.Context(), &c.det, row, "judge it", time.Millisecond); !errors.Is(err, c.err) {
				t.Fatalf("ran: %v, want %v", err, c.err)
			}

			wantJudged(t, p, row, c.result)

			var users, now int64

			noErr(t, p.db.QueryRowContext(t.Context(), `SELECT count(*), (SELECT count(*) FROM delivery) FROM event WHERE seq > ? AND actor = 'user'`,
				mark).Scan(&users, &now))

			if asks, err := p.tracker.Asks(t.Context(), row.Item); err != nil || asks[0].Answered != 0 || users != 0 || now != deliveries {
				t.Errorf("ask %+v, %v, %d events of the user, %d new messages; want the ask open and none", asks, err, users, now-deliveries)
			}
		})
	}
}

func TestDeputyRunShowsItsVerdictInTheFeed(t *testing.T) {
	t.Parallel()

	for name, answer := range map[string]func(t *testing.T, p *Patrol, row *tracker.DeputyVerdict){
		"the user answers": userLands,
		"the deputy answers": func(t *testing.T, p *Patrol, row *tracker.DeputyVerdict) {
			t.Helper()

			noErr(t, p.tracker.SetDeputyLevel(t.Context(), 3))
			_, err := p.tracker.AnswerDeputy(t.Context(), row.Ask, &tracker.DeputyAnswer{Key: "Land", Tree: "t1",
				Basis: []string{"sage"}, Level: 3})
			noErr(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := askingPatrol(t)
			p.boardTracker = p.tracker
			row := judgedAsk(t, p)

			noErr(t, p.runJudge(t.Context(), &askDetacher{log: passedLog(t)}, row, "judge it", time.Millisecond))

			call := func() *web.FeedComment {
				page, err := desk{p: p}.IssueBanter(t.Context(), row.Item, "")
				noErr(t, err)

				for i := range page.Entries {
					if r := page.Entries[i].Row; r != nil && r.Who == "sage" {
						return r
					}
				}

				t.Fatalf("no call row in %+v", page.Entries)

				return nil
			}

			if r := call(); strings.Contains(r.Text, "it holds") || strings.Contains(r.Text, "**") || r.Kind == "gave no answer" {
				t.Errorf("open ask: %q %q, want the verdict hidden", r.Kind, r.Text)
			}

			page, err := desk{p: p}.IssueBanter(t.Context(), row.Item, "")
			noErr(t, err)

			if !slices.ContainsFunc(page.Entries, func(e web.BanterEntry) bool { return e.Line != nil && e.Line.What == "took the question" }) {
				t.Errorf("no line that the deputy took the question in %+v", page.Entries)
			}

			answer(t, p, row)

			if r := call(); !strings.Contains(r.Text, "**Land** it holds") || r.Kind == "gave no answer" {
				t.Errorf("answered ask: %q %q, want the pick and the reason", r.Kind, r.Text)
			}
		})
	}
}

func TestDeputyRunRecovers(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		log     string // "" for a run that has no session
		alive   bool
		running bool // this process waits for the run
		ago     time.Duration
		rows    int
		result  string // "" for an open row
	}{
		"dead with an answer":  {log: "passed", rows: 1, result: deputy.ResultPassed},
		"dead without one":     {log: "cut", rows: 1, result: deputy.ResultUnsure},
		"alive":                {log: "cut", alive: true, rows: 1},
		"alive over its time":  {log: "cut", alive: true, ago: time.Hour, rows: 1, result: deputy.ResultUnsure},
		"no session yet":       {rows: 1},
		"never had a session":  {ago: time.Hour},
		"waited for right now": {ago: time.Hour, running: true, rows: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := askingPatrol(t)
			p.alive = func(*session.Session) bool { return c.alive }
			row := judgedAsk(t, p)
			run, log := p.judgeSession(row)

			if c.log != "" {
				noErr(t, p.sessions.Put(t.Context(), &session.Session{Name: run, Kind: session.KindStep, State: session.StateRunning,
					Caller: tracker.AuthorDeputy, StartedAt: time.Now().Add(-c.ago).Unix()}))
				noErr(t, os.MkdirAll(filepath.Dir(log), 0o755))

				text := "\n"
				if c.log == "passed" {
					text = passedLog(t)
				}

				noErr(t, os.WriteFile(log, []byte(text), 0o600))
			}

			_, err := p.db.ExecContext(t.Context(), `UPDATE deputy_verdict SET started = ? WHERE id = ?`, time.Now().Add(-c.ago).Unix(), row.ID)
			noErr(t, err)

			if c.running {
				p.judging.Store(row.ID, true)
			}

			for range 2 {
				noErr(t, p.recoverJudgements(context.WithoutCancel(t.Context())))
			}

			got := verdictsOn(t, p, row.Ask)
			if len(got) != c.rows || c.rows > 0 && (got[0].Result != c.result || (got[0].Ended != 0) != (c.result != "")) {
				t.Errorf("rows %+v, want %d with the result %q", got, c.rows, c.result)
			}
		})
	}
}

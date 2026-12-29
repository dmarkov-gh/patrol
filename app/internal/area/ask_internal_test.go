package area

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/features"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

var errBadCommand = errors.New("no such command")

// Asks that carry their commands in the text.
const (
	captureAsk = "Выполни из каталога `/repo/demo` (nushell):\n\n" +
		"[(scripts/patrol cmux get identify) (scripts/patrol cmux get tree)] | str join (char nl) | save -f _work/issues/tree.txt"
	probeAsk = "Сделай пробный запуск (nushell).\n\ncd /repo/demo\n" +
		"claude -p --agent lead --model sonnet --output-format stream-json \"Say ok.\" | save -f _work/issues/probe.jsonl"
)

func mustAsk(t *testing.T, r *Runs, agent string, a *Ask) int64 {
	t.Helper()

	id, err := r.AddAsk(t.Context(), agent, 1, a)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestAskIsAnActionDelivery(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateLanded)

	id, err := r.AddItemAsk(ctx, 5, 7, &tracker.StepAsk{Text: "apply it", Command: "make apply", Dir: "/repo", Bind: tracker.BindAfterLand})
	if err != nil {
		t.Fatal(err)
	}

	row := func() (got string) {
		err = r.DB.QueryRowContext(ctx, `SELECT kind || ' ' || channel || ' ' || recipient || ' ' || sender || ' ' || transport || ' ' || conversation || ' '
			|| payload || ' ' || json_remove(blocks, '$.meta') || ' ' || expects || ' ' || item || ' ' || about_run FROM delivery WHERE id = ?`, id).Scan(&got)
		if err != nil {
			t.Fatal(err)
		}

		return got
	}

	const payload = `{"bind":"after:land"} {"text":{"markdown":"apply it"},` +
		`"commands":[{"command":"make apply","dir":"/repo","bind":"after:land"}]} answer`

	if got, want := row(), "action note user steward delivered open "+payload+" 5 7"; got != want {
		t.Errorf("action %q, want %q", got, want)
	}

	var at int64
	if err = r.DB.QueryRowContext(ctx, `SELECT blocks ->> '$.meta.at' FROM delivery WHERE id = ?`, id).Scan(&at); err != nil || at == 0 {
		t.Errorf("meta time %d, err %v; want the row's time", at, err)
	}

	if err = r.Answer(ctx, id, VerdictDone, ""); err != nil {
		t.Fatal(err)
	}

	if got, want := row(), "action note user steward read answered "+payload+" 5 7"; got != want {
		t.Errorf("answered action %q, want %q", got, want)
	}
}

func TestAddItemAskRefusedCommand(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateLanded)

	r.CheckCommand = func(_, dir string) (string, error) { return dir, errBadCommand }

	count := func() (n int) {
		if err := r.DB.QueryRowContext(ctx, `SELECT count(*) FROM delivery`).Scan(&n); err != nil {
			t.Fatal(err)
		}

		return n
	}
	before := count()

	_, err := r.AddItemAsk(ctx, 5, 7, &tracker.StepAsk{Text: "apply it", Command: "make apply", Bind: tracker.BindAfterLand})
	if !errors.Is(err, errBadCommand) || !errors.Is(err, ErrAreas) {
		t.Errorf("AddItemAsk: %v, want the refusal wrapped in ErrAreas", err)
	}

	if _, err = r.AddAsk(ctx, "keeper", 1, &Ask{Text: "prune", Command: "make prune"}); !errors.Is(err, errBadCommand) {
		t.Errorf("AddAsk: %v, want the refusal", err)
	}

	_, err = r.AddItemAsk(ctx, 5, 7, &tracker.StepAsk{Text: probeAsk, Bind: tracker.BindAfterLand})
	if !errors.Is(err, contract.ErrCommandText) || !errors.Is(err, ErrAreas) {
		t.Errorf("AddItemAsk with the command in its text: %v, want the refusal wrapped in ErrAreas", err)
	}

	if n := count(); n != before {
		t.Errorf("%d deliveries, want %d: a refused ask writes none", n, before)
	}

	if _, err = r.AddAsk(ctx, "keeper", 1, &Ask{Text: "look"}); err != nil {
		t.Errorf("an ask without a command: %v", err)
	}

	r.CheckCommand = nil
	mustAsk(t, r, "keeper", &Ask{Text: "prune", Command: "make prune"})
}

func TestAddItemAskAsIs(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateGroomed)

	a := &tracker.StepAsk{Text: probeAsk, Bind: "before:code", Approval: true}
	if id, err := r.AddItemAsk(ctx, 5, 7, a); err != nil || id == 0 {
		t.Errorf("ask %d, %v, want it filed with its text", id, err)
	}
}

func TestAddAskTextFiledAsIs(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	a := &Ask{Text: captureAsk}
	if id, err := r.AddAsk(ctx, "keeper", 1, a); err != nil || id == 0 {
		t.Fatalf("ask %d, %v, want it filed with its text", id, err)
	}

	if !errors.Is(a.TextRefused, contract.ErrCommandText) {
		t.Errorf("TextRefused %v, want the command-text refusal", a.TextRefused)
	}

	var body string
	if err := r.DB.QueryRowContext(ctx, `SELECT blocks ->> '$.text.markdown' FROM delivery ORDER BY id DESC LIMIT 1`).
		Scan(&body); err != nil || body != captureAsk {
		t.Errorf("filed text %q, %v; want it unchanged", body, err)
	}

	plain := &Ask{Text: "look"}
	mustAsk(t, r, "keeper", plain)

	if plain.TextRefused != nil {
		t.Errorf("a plain ask's TextRefused %v, want none", plain.TextRefused)
	}
}

func TestPartAskNeedsDir(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateLanded)

	if _, err := r.DB.ExecContext(ctx, `INSERT INTO item (id, created, updated, kind, category, origin, title, state, task, `+
		`name, repo, branch) VALUES (6, 1, 1, 'part', '','task:K-1', 'T', 'landed', 'K-1', 'svc', 'svc', 'K-1')`); err != nil {
		t.Fatal(err)
	}

	asks := map[string]func(dir string) error{
		"foreman ask": func(dir string) error {
			_, err := r.AddAsk(ctx, "foreman", 1, &Ask{Text: "deploy " + dir, Command: "make deploy", Dir: dir})

			return err
		},
		"part item ask": func(dir string) error {
			_, err := r.AddItemAsk(ctx, 6, 7, &tracker.StepAsk{Text: "apply " + dir, Command: "make apply", Dir: dir,
				Bind: tracker.BindAfterLand})

			return err
		},
		"part chat ask": func(dir string) error {
			_, err := r.AddChatAsk(ctx, "keeper", 1, 6, &Ask{Text: "chat " + dir, Command: "make chat", Dir: dir})

			return err
		},
		"part step check": func(dir string) error {
			return r.CheckStepAsk(ctx, 6, tracker.RoleSteward, &tracker.StepAsk{Text: "step " + dir, Command: "make step",
				Dir: dir, Bind: tracker.BindAfterLand}, false)
		},
		"part check": func(dir string) error {
			_, err := r.AddItemCheck(ctx, 6, 7, tracker.RoleSteward, &tracker.StepAsk{Text: "check " + dir,
				Command: "make check-" + strings.Trim(dir, "/"), Dir: dir, Bind: tracker.BindAfterLand})

			return err
		},
	}

	for name, add := range asks {
		if err := add(""); !errors.Is(err, ErrAreas) || !strings.Contains(fmt.Sprint(err), "`dir`") {
			t.Errorf("%s without dir: %v, want refused naming dir", name, err)
		}

		if err := add("/wt/svc"); err != nil {
			t.Errorf("%s with a dir: %v", name, err)
		}
	}

	if _, err := r.AddItemAsk(ctx, 5, 7, &tracker.StepAsk{Text: "apply", Command: "make apply",
		Bind: tracker.BindAfterLand}); err != nil {
		t.Errorf("an issue ask without dir: %v, want it filed", err)
	}
}

func TestAddChatAskQuestionRule(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateLanded)

	if _, err := r.AddChatAsk(ctx, "keeper", 1, 0, &Ask{Text: captureAsk}); !errors.Is(err, contract.ErrCommandText) {
		t.Errorf("a chat question with an inline command: %v, want refused", err)
	}

	if _, err := r.AddChatAsk(ctx, "keeper", 1, 0, &Ask{Text: "Запусти:\n\n```sh\nscripts/patrol cmux get tree\n```"}); !errors.Is(err, contract.ErrCommandText) {
		t.Errorf("a chat question with a shell block without cd: %v, want refused", err)
	}

	if _, err := r.AddChatAsk(ctx, "keeper", 1, 0, &Ask{Text: "Запусти:\n\n```sh\ncd /repo\nscripts/patrol cmux get tree\n```"}); err != nil {
		t.Errorf("a chat question with a shell block starting with cd: %v", err)
	}

	id, err := r.AddItemCheck(ctx, 5, 0, tracker.RoleSteward, &tracker.StepAsk{Text: captureAsk, Bind: tracker.BindAfterLand})
	if err != nil {
		t.Fatal(err)
	}

	_, ask, err := r.CloseCheck(ctx, tracker.RoleSteward, 3, &CheckResult{ID: id, Result: CheckUser, Text: "no cmux here"})
	if err != nil || ask == 0 {
		t.Errorf("the user ask of a check with its command in the text: ask %d, %v, want it filed", ask, err)
	}
}

func TestAddAskRefusesAnOpenDuplicate(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	mustAsk(t, r, "keeper", &Ask{Text: "prune", Command: "make prune", Dir: "/repo"})
	mustAsk(t, r, "keeper", &Ask{Text: "look"})

	for _, c := range []struct {
		name  string
		agent string
		ask   Ask
	}{
		{"same command, other words", "keeper", Ask{Text: "worded differently", Command: " make prune "}},
		{"same text without a command", "keeper", Ask{Text: " look "}},
	} {
		if _, err := r.AddAsk(ctx, c.agent, 2, &c.ask); !errors.Is(err, ErrDuplicateAsk) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	if _, err := r.AddAsk(ctx, "keeper", 2, &Ask{Text: " "}); !errors.Is(err, ErrAreas) {
		t.Errorf("empty text: %v", err)
	}
}

func TestAddAskReplaces(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	old := mustAsk(t, r, "keeper", &Ask{Text: "prune"})
	other := mustAsk(t, r, "scribe", &Ask{Text: "other"})
	closed := mustAsk(t, r, "keeper", &Ask{Text: "closed"})

	if err := r.Answer(ctx, closed, VerdictDone, ""); err != nil {
		t.Fatal(err)
	}

	for _, id := range []int64{other, closed, 9999} {
		if _, err := r.AddAsk(ctx, "keeper", 2, &Ask{Text: "new", Replaces: id}); !errors.Is(err, ErrAreas) {
			t.Errorf("replaces %d: %v", id, err)
		}
	}

	if open, err := r.OpenAsksOf(ctx, "keeper"); err != nil || len(open) != 1 || open[0].ID != old {
		t.Fatalf("refusals changed the asks: %+v, %v", open, err)
	}

	var before int

	if err := r.DB.QueryRowContext(ctx, `SELECT count(*) FROM delivery`).Scan(&before); err != nil {
		t.Fatal(err)
	}

	raw := fmt.Sprintf(`{"result":%q,"report":"r","asks":[{"text":"different words","replaces":%d}]}`, ResClean, old)

	res, err := Check("keeper", []string{features.OutputAsks}, nil, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}

	id, err := r.AddAsk(ctx, "keeper", 2, &res.Asks[0])
	if err != nil {
		t.Fatal(err)
	}

	open, err := r.OpenAsksOf(ctx, "keeper")
	if err != nil || len(open) != 1 || open[0].ID != id {
		t.Fatalf("open asks %+v, %v", open, err)
	}

	var after int

	if err := r.DB.QueryRowContext(ctx, `SELECT count(*) FROM delivery`).Scan(&after); err != nil {
		t.Fatal(err)
	}

	if after != before+1 {
		t.Errorf("deliveries %d, want %d: closing the old ask sent a message", after, before+1)
	}
}

func TestAddAskWaits(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	id := mustAsk(t, r, "keeper", &Ask{Text: "prune", Waits: []int64{3, 4}})

	var payload string

	var item int64

	err := r.DB.QueryRowContext(t.Context(), `SELECT payload, item FROM delivery WHERE id = ?`, id).Scan(&payload, &item)
	if err != nil || payload != `{"bind":"","waits":[3,4]}` || item != 0 {
		t.Fatalf("payload %s, item %d, %v", payload, item, err)
	}
}

func TestAddAskAllowsAnotherAgentAndAnAnsweredAsk(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	first := mustAsk(t, r, "keeper", &Ask{Text: "prune", Command: "make prune"})
	mustAsk(t, r, "keeper", &Ask{Text: "look"})
	mustAsk(t, r, "guard", &Ask{Text: "look"})

	if err := r.Answer(ctx, first, VerdictDone, ""); err != nil {
		t.Fatal(err)
	}

	mustAsk(t, r, "keeper", &Ask{Text: "prune", Command: "make prune"})

	open, err := r.OpenAsksOf(ctx, "keeper")
	if err != nil || len(open) != 2 || open[0].Text != "look" || open[1].Command != "make prune" {
		t.Fatalf("open asks of keeper %+v, %v", open, err)
	}

	if all, aerr := r.OpenAsks(ctx); aerr != nil || len(all) != 3 {
		t.Fatalf("open asks %+v, %v", all, aerr)
	}
}

// answered answers a new ask of keeper and returns its stored state, answer and time, and the message queued for keeper.
func answered(t *testing.T, r *Runs, verdict, text string) (state, answer string, at int64, msg Message) {
	t.Helper()

	id := mustAsk(t, r, "keeper", &Ask{Text: "ask " + verdict, Command: "run " + verdict, Dir: "/repo"})
	if err := r.Answer(t.Context(), id, verdict, text); err != nil {
		t.Fatalf("%s: %v", verdict, err)
	}

	stored, err := r.AskByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	state, answer, at = stored.State, stored.Answer, stored.AnsweredAt

	queued, err := r.Messages(t.Context(), "keeper", 10, true)
	if err != nil || len(queued) != 1 {
		t.Fatalf("%s: queued %+v, %v", verdict, queued, err)
	}

	if _, err = r.DB.ExecContext(t.Context(), `DELETE FROM delivery WHERE id = ?`, queued[0].ID); err != nil {
		t.Fatal(err)
	}

	if err = r.Answer(t.Context(), id, VerdictDone, ""); !errors.Is(err, ErrAreas) {
		t.Errorf("%s: a second answer: %v", verdict, err)
	}

	return state, answer, at, queued[0]
}

func TestAnswerClosesTheAskAndMessagesItsAgent(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)

	for _, c := range []struct{ verdict, text, state, tail string }{
		{VerdictDone, "", AskDone, "): done. Update notes.md"},
		{VerdictRefused, "", AskRefused, "): refused. Update notes.md"},
		{VerdictReply, "not now", AskAnswered, "): answered: not now. Update notes.md"},
	} {
		state, answer, at, m := answered(t, r, c.verdict, c.text)
		if state != c.state || answer != c.text || at == 0 {
			t.Errorf("%s: state %q, answer %q, at %d", c.verdict, state, answer, at)
		}

		if m.Author != bus.SubscriberUser || !strings.Contains(m.Body, "ask "+c.verdict+", command run "+c.verdict+" in /repo") ||
			!strings.Contains(m.Body, c.tail) {
			t.Errorf("%s: message %q from %s", c.verdict, m.Body, m.Author)
		}
	}
}

func TestAddAskLookRefused(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	if _, err := r.AddAsk(ctx, "designer", 1, &Ask{Text: "does the page read?", Look: true}); !errors.Is(err, ErrAreas) ||
		!strings.Contains(err.Error(), "patrol ask designer") {
		t.Fatalf("look with nothing: err %v, want the refusal naming the designer", err)
	}

	if open, err := r.OpenAsks(ctx); err != nil || len(open) != 0 {
		t.Fatalf("open asks %v, err %v; want none written", open, err)
	}
}

func TestAddAskLook(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	r.Work = t.TempDir()

	shots := mustAsk(t, r, "designer", &Ask{Text: "does the board read?", Look: true,
		Files: []bus.Upload{{Kind: bus.UploadImage, Name: "a.png", Data: []byte("x")}}})
	link := mustAsk(t, r, "designer", &Ask{Text: "does the page read?", Look: true, URL: "http://localhost:5173/board"})

	got, err := r.AskByID(ctx, shots)
	if err != nil || got.Shots != 1 || got.URL != "" {
		t.Errorf("ask with shots %+v, err %v; want one shot and no url", got, err)
	}

	got, err = r.AskByID(ctx, link)
	if err != nil || got.Shots != 0 || got.URL != "http://localhost:5173/board" {
		t.Errorf("ask with a url %+v, err %v; want the url and no shots", got, err)
	}
}

// decisionAsk is a decision ask of two options with the first as the pick.
func decisionAsk(text string) *Ask {
	return &Ask{Text: text, Options: []AskOption{{Key: "keep", Label: "Keep the columns"}, {Key: "drop", Label: "Drop them"}}, Pick: "keep"}
}

func setAwaits(t *testing.T, r *Runs, id int64, awaits bool) {
	t.Helper()

	if _, err := r.DB.ExecContext(t.Context(), `UPDATE item SET awaits_build = ? WHERE id = ?`, awaits, id); err != nil {
		t.Fatal(err)
	}
}

func TestAddAskDecisionRefused(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateWorking)

	options := func(keys ...string) func(*Ask) {
		return func(a *Ask) {
			a.Options = nil
			for _, k := range keys {
				a.Options = append(a.Options, AskOption{Key: k, Label: "L"})
			}

			a.Pick = keys[0]
		}
	}

	for name, change := range map[string]func(*Ask){
		"one option":               options("a"),
		"five options":             options("a", "b", "c", "d", "e"),
		"a duplicate key":          options("a", "a"),
		"a reserved key":           options("a", VerdictDone),
		"a key with a space":       options("a", "b c"),
		"an empty label":           func(a *Ask) { a.Options[1].Label = " " },
		"a pick off the options":   func(a *Ask) { a.Pick = "x" },
		"no pick":                  func(a *Ask) { a.Pick = "" },
		"a command":                func(a *Ask) { a.Command, a.Dir = "make x", "/repo" },
		"pick without options":     func(a *Ask) { a.Options = nil },
		"landed without options":   func(a *Ask) { a.Options, a.Pick, a.Landed, a.URL = nil, "", 5, "http://localhost/x" },
		"landed without a url":     func(a *Ask) { a.Landed = 5 },
		"landed on work under way": func(a *Ask) { a.Landed, a.URL = 5, "http://localhost/x" },
		"landed on no issue":       func(a *Ask) { a.Landed, a.URL = 6, "http://localhost/x" },
	} {
		a := decisionAsk("columns?")
		change(a)

		if _, err := r.AddAsk(ctx, "designer", 1, a); !errors.Is(err, ErrAreas) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}

	if _, err := r.AddChatAsk(ctx, "designer", 1, 5, decisionAsk("columns?")); !errors.Is(err, ErrAreas) {
		t.Errorf("options on an item's ask: %v, want refused", err)
	}

	var n int
	if err := r.DB.QueryRowContext(ctx, `SELECT count(*) FROM delivery`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d deliveries, %v; a refused ask writes none", n, err)
	}
}

func TestOneOpenDecisionPerAgent(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateLanded)
	setAwaits(t, r, 5, true)

	refused := func(when string, a *Ask, want string) {
		t.Helper()

		_, err := r.AddAsk(ctx, "designer", 2, a)
		if !errors.Is(err, ErrAreas) || errors.Is(err, ErrDuplicateAsk) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want a refusal with %q that is no duplicate", when, err, want)
		}
	}

	held := decisionAsk("held?")
	held.Landed, held.URL = 5, "http://localhost/x"
	first := mustAsk(t, r, "designer", held)

	refused("while one is held", decisionAsk("columns?"), fmt.Sprintf("ask %d ", first))

	next := decisionAsk("columns?")
	next.Replaces = first
	second := mustAsk(t, r, "designer", next)

	refused("while one is open", decisionAsk("other?"), fmt.Sprintf("ask %d ", second))
	refused("the open one again", decisionAsk("columns?"), fmt.Sprintf("ask %d ", second))

	mustAsk(t, r, "keeper", decisionAsk("columns?"))
	mustAsk(t, r, "designer", &Ask{Text: "a plain ask"})

	if err := r.Answer(ctx, second, "option keep", ""); err != nil {
		t.Fatal(err)
	}

	refused("an answered one again", decisionAsk(" columns? "), "columns?")

	mustAsk(t, r, "designer", decisionAsk("held?"))
}

// approvalsOf is what an answer may not change: the issue's state, approvals and messages and the proposal's state.
func approvalsOf(t *testing.T, r *Runs, item int64) (got string) {
	t.Helper()

	if err := r.DB.QueryRowContext(t.Context(), `SELECT i.state || i.approvals || p.state ||
		(SELECT count(*) FROM delivery WHERE item = i.id) FROM item i, proposal p WHERE i.id = ?`, item).Scan(&got); err != nil {
		t.Fatal(err)
	}

	return got
}

// wantReply checks the one message the answer of ask id queued to the designer.
func wantReply(t *testing.T, r *Runs, id int64, key, answer string) {
	t.Helper()

	var to, transport, expects, gotKey, body string
	if err := r.DB.QueryRowContext(t.Context(), `SELECT recipient, transport, expects, blocks ->> '$.answer.option', body FROM delivery
		WHERE reply_to = ?`, id).Scan(&to, &transport, &expects, &gotKey, &body); err != nil {
		t.Fatal(err)
	}

	if to != "designer" || transport != bus.TransportQueued || expects != string(bus.ExpectsAnswer) || gotKey != key ||
		!strings.Contains(body, answer) {
		t.Errorf("reply to %s %s %s %q: %s; want key %q and %q", to, transport, expects, gotKey, body, key, answer)
	}
}

func TestAnswerDecision(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ verdict, text, key, state, answer string }{
		{"option drop", "", "drop", AskAnswered, "Drop them"},
		{"option drop", " but keep the ids ", "drop", AskAnswered, "Drop them: but keep the ids"},
		{VerdictReply, "neither", VerdictReply, AskAnswered, "neither"},
		{VerdictRefused, "", VerdictRefused, AskRefused, ""},
	} {
		r, ctx := areaRuns(t), t.Context()
		itemAt(t, r, 5, tracker.StateLanded)

		if _, err := r.DB.ExecContext(ctx, `INSERT INTO proposal (author, target, root, path, why, content, sha, state, created_at)
			VALUES ('designer', 'file', '/r', 'a.md', 'w', x'63', 's', 'waiting', 1)`); err != nil {
			t.Fatal(err)
		}

		before := approvalsOf(t, r, 5)

		a := decisionAsk("columns?")
		a.Landed, a.URL = 5, "http://localhost/x"
		id := mustAsk(t, r, "designer", a)

		for _, bad := range []string{VerdictDone, "option gone", VerdictOption, "done keep"} {
			if err := r.Answer(ctx, id, bad, ""); !errors.Is(err, ErrAreas) {
				t.Errorf("%q: %v, want refused", bad, err)
			}
		}

		if open, err := r.OpenAsksOf(ctx, "designer"); err != nil || len(open) != 1 || len(open[0].Options) != 2 || open[0].Pick != "keep" {
			t.Fatalf("open asks %+v, %v; want the decision with its options", open, err)
		}

		if err := r.Answer(ctx, id, c.verdict, c.text); err != nil {
			t.Fatalf("%s: %v", c.verdict, err)
		}

		if got, err := r.AskByID(ctx, id); err != nil || got.State != c.state || got.Answer != c.answer {
			t.Errorf("%s: ask %+v, %v; want %s %q", c.verdict, got, err, c.state, c.answer)
		}

		wantReply(t, r, id, c.key, c.answer)

		if got := approvalsOf(t, r, 5); got != before {
			t.Errorf("%s: the issue and the proposal are %s, want %s", c.verdict, got, before)
		}
	}
}

func TestLandedDecisionHeld(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateLanded)
	setAwaits(t, r, 5, true)

	ask := decisionAsk("columns?")
	ask.Landed, ask.URL = 5, "http://localhost/x"
	id := mustAsk(t, r, "designer", ask)

	release := func(want int64, open int) {
		t.Helper()

		if n, err := r.ReleaseLanded(ctx); err != nil || n != want {
			t.Errorf("released %d, %v; want %d", n, err, want)
		}

		if list, err := r.OpenAsks(ctx); err != nil || len(list) != open {
			t.Errorf("open asks %+v, %v; want %d", list, err, open)
		}
	}

	release(0, 0)

	if err := r.Answer(ctx, id, "option keep", ""); !errors.Is(err, ErrAreas) {
		t.Errorf("answer of a held ask: %v, want refused", err)
	}

	setAwaits(t, r, 5, false)
	release(1, 1)
	release(0, 1)

	mustAsk(t, r, "keeper", ask)

	if open, err := r.OpenAsksOf(ctx, "keeper"); err != nil || len(open) != 1 {
		t.Errorf("an ask about a land the build holds: %+v, %v; want it open", open, err)
	}
}

func TestAnswerRefusesABadVerdict(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	id := mustAsk(t, r, "keeper", &Ask{Text: "reply"})

	if err := r.Answer(ctx, id, "option keep", ""); !errors.Is(err, ErrAreas) {
		t.Errorf("an option of an ask without options: %v", err)
	}

	if err := r.Answer(ctx, id, VerdictReply, " "); !errors.Is(err, ErrAreas) {
		t.Errorf("a reply without text: %v", err)
	}

	if err := r.Answer(ctx, id, "later", ""); !errors.Is(err, ErrAreas) {
		t.Errorf("an unknown verdict: %v", err)
	}
}

func TestItemAskDedupAndBind(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	ask := tracker.StepAsk{Text: "apply it", Command: "make apply", Bind: tracker.BindBefore + tracker.StepCode}

	if _, err := r.AddItemAsk(ctx, 5, 0, &tracker.StepAsk{Text: "x", Bind: "before:land"}); !errors.Is(err, ErrAreas) {
		t.Errorf("a bind the flow lacks: %v", err)
	}

	land := tracker.StepAsk{Text: "approve the change", Bind: tracker.BindBeforeLand, Approval: true}
	if _, err := r.AddItemAsk(ctx, 7, 0, &land); err != nil {
		t.Errorf("the user's approval before the land: %v", err)
	}

	if _, err := r.AddItemCheck(ctx, 7, 0, "guard", &land); err != nil {
		t.Errorf("guard's approval before the land: %v", err)
	}

	if _, err := r.AddItemAsk(ctx, 5, 0, &ask); err != nil {
		t.Fatal(err)
	}

	if _, err := r.AddItemAsk(ctx, 5, 0, &ask); !errors.Is(err, ErrDuplicateAsk) {
		t.Errorf("the same ask of the same issue: %v", err)
	}

	if _, err := r.AddItemAsk(ctx, 6, 0, &ask); err != nil {
		t.Errorf("the same ask of another issue: %v", err)
	}

	mustAsk(t, r, tracker.RoleSteward, &Ask{Text: "agent's own", Command: "make apply"})

	open, err := r.OpenAsksOfItem(ctx, 5)
	if err != nil || len(open) != 1 || open[0].Item != 5 || open[0].Bind != ask.Bind || open[0].Agent != tracker.RoleSteward {
		t.Errorf("open asks of #5: %+v, %v", open, err)
	}
}

func TestStepAsksOfItemStates(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateWorking)
	itemAt(t, r, 6, tracker.StateWorking)

	must := func(id int64, err error) int64 {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}

		return id
	}
	userAsk := func(item int64, text string) int64 {
		t.Helper()

		id := must(r.AddItemAsk(ctx, item, 0, &tracker.StepAsk{Text: text, Bind: "before:code"}))
		if err := r.ArmBound(ctx, item, "before:code"); err != nil {
			t.Fatal(err)
		}

		return id
	}
	check := func(text, bind string) int64 {
		t.Helper()

		return must(r.AddItemCheck(ctx, 5, 0, "keeper", &tracker.StepAsk{Text: text, Bind: bind}))
	}

	open := userAsk(5, "open")
	replied := userAsk(5, "replied")

	if err := r.Answer(ctx, replied, VerdictReply, "use the other one"); err != nil {
		t.Fatal(err)
	}

	waiting := check("waiting", tracker.BindAfterLand)
	passed := check("passed", tracker.BindAfterReload)

	err := store.Tx(ctx, r.DB, func(ctx context.Context, tx *sql.Tx) error {
		_, _, err := r.closeCheck(ctx, tx, "keeper", 1, &CheckResult{ID: passed, Result: CheckPassed}, "it holds")

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	dropped := userAsk(5, "dropped")

	if _, err = bus.Close(ctx, r.DB, dropped, "gone", bus.SubscriberPatrol, 1); err != nil {
		t.Fatal(err)
	}

	userAsk(6, "another item's")
	must(r.AddChatAsk(ctx, "keeper", 1, 5, &Ask{Text: "a chat's"}))

	got, err := r.StepAsksOfItem(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}

	want := []tracker.FiledAsk{
		{ID: open, Recipient: bus.SubscriberUser, Bind: "before:code", Text: "open", State: AskOpen},
		{ID: replied, Recipient: bus.SubscriberUser, Bind: "before:code", Text: "replied", State: AskAnswered, Answer: "use the other one"},
		{ID: waiting, Recipient: "keeper", Bind: tracker.BindAfterLand, Text: "waiting", State: AskOpen},
		{ID: passed, Recipient: "keeper", Bind: tracker.BindAfterReload, Text: "passed", State: CheckPassed, Answer: "it holds"},
		{ID: dropped, Recipient: bus.SubscriberUser, Bind: "before:code", Text: "dropped", State: "closed"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("filed asks %+v, want %+v", got, want)
	}
}

func itemAt(t *testing.T, r *Runs, id int64, state tracker.State) {
	t.Helper()

	_, err := r.DB.ExecContext(t.Context(),
		`INSERT INTO item (id, created, updated, category, origin, title, state) VALUES (?, 1, 1, 'bug', 'user', 'T', ?)`, id, state)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAnswerAfterLandBeforeLand(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		item int64
		live bool
	}{{"working", 5, true}, {"missing", 6, false}} {
		r, ctx := areaRuns(t), t.Context()

		if c.live {
			itemAt(t, r, c.item, tracker.StateWorking)
		}

		id, err := r.AddItemAsk(ctx, c.item, 0, &tracker.StepAsk{Text: "apply it", Bind: tracker.BindAfterLand})
		if err != nil {
			t.Fatal(err)
		}

		if err = r.Answer(ctx, id, VerdictDone, ""); !errors.Is(err, ErrAreas) {
			t.Errorf("%s: answer before land: %v", c.name, err)
		}

		open, err := r.OpenAsksOfItem(ctx, c.item)
		if err != nil || len(open) != 1 {
			t.Errorf("%s: open asks after the refusal: %+v, %v", c.name, open, err)
		}
	}
}

func TestAnswerAfterLandLanded(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	itemAt(t, r, 5, tracker.StateLanded)

	id, err := r.AddItemAsk(ctx, 5, 0, &tracker.StepAsk{Text: "apply it", Bind: tracker.BindAfterLand})
	if err != nil {
		t.Fatal(err)
	}

	if err = r.Answer(ctx, id, VerdictDone, ""); err != nil {
		t.Fatal(err)
	}

	if a, err := r.AskByID(ctx, id); err != nil || a.State != AskDone {
		t.Errorf("ask after done: %+v, %v", a, err)
	}
}

func TestAnswerItemAskMessagesSteward(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ verdict, text, want string }{
		{VerdictDone, "", ""},
		{VerdictRefused, "", "Issue #5: ask 1 (apply it), bound after:land: refused. The issue is landed and closes as done; check the result."},
		{VerdictReply, "not today",
			"Issue #5: ask 1 (apply it), bound after:land: answered: not today. The issue is landed and closes as done; check the result."},
	} {
		r, ctx := areaRuns(t), t.Context()
		itemAt(t, r, 5, tracker.StateLanded)

		id, err := r.AddItemAsk(ctx, 5, 0, &tracker.StepAsk{Text: "apply it", Bind: tracker.BindAfterLand})
		if err != nil {
			t.Fatal(err)
		}

		if err = r.Answer(ctx, id, c.verdict, c.text); err != nil {
			t.Fatalf("%s: %v", c.verdict, err)
		}

		queued, err := r.Messages(ctx, tracker.RoleSteward, 10, true)
		if err != nil {
			t.Fatal(err)
		}

		got := ""
		if len(queued) == 1 {
			got = queued[0].Body
		}

		if got != c.want {
			t.Errorf("%s: queued %+v, want %q", c.verdict, queued, c.want)
		}
	}
}

func TestNotifyAnswerItemLeader(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ kind, category, task, repo, leader string }{
		{"issue", "bug", "", "", tracker.RoleSteward}, {"part", "", "K-1", "svc", tracker.RoleForeman},
	} {
		r, ctx := areaRuns(t), t.Context()

		_, err := r.DB.ExecContext(ctx, `INSERT INTO item (id, created, updated, kind, category, task, repo, origin, title, state)
			VALUES (5, 1, 1, ?, ?, ?, ?, 'user', 'T', 'working')`, c.kind, c.category, c.task, c.repo)
		if err != nil {
			t.Fatal(err)
		}

		id, err := r.AddChatAsk(ctx, "designer", 3, 5, &Ask{Text: "which palette?"})
		if err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}

		if err = r.Answer(ctx, id, VerdictReply, "the dark one"); err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}

		msgs, err := r.Messages(ctx, c.leader, 10, true)

		want := "Item #5: the user's answer to the question a chat left on it (ask 1, which palette?): answered: the dark one"
		if err != nil || len(msgs) != 1 || msgs[0].Body != want {
			t.Errorf("%s: messages of %s %+v, %v, want %q", c.kind, c.leader, msgs, err, want)
		}
	}
}

func TestAnswerBeforeAskMessagesSteward(t *testing.T) {
	t.Parallel()

	const head = "Issue #5: ask 1 (apply it), bound before:code: answered: not now. "

	for _, c := range []struct {
		state tracker.State
		want  string
		read  bool
	}{
		{tracker.StateWorking, head + "The answer is the user's comment on the issue and holds its next step: " +
			"rerun groom to change the card, answer the comment to go on, or close the issue.", true},
		{tracker.StateAsking, head + "The answer is the user's comment on the issue and holds its next step: " +
			"rerun groom to change the card, answer the comment to go on, or close the issue.", true},
		{tracker.StateGroomed, head + "The issue waits for you: change its card, or close it.", false},
	} {
		r, ctx := areaRuns(t), t.Context()
		itemAt(t, r, 5, c.state)

		id, err := r.AddItemAsk(ctx, 5, 0, &tracker.StepAsk{Text: "apply it", Bind: "before:code"})
		if err != nil {
			t.Fatal(err)
		}

		if err = r.ArmBound(ctx, 5, "before:code"); err != nil {
			t.Fatal(err)
		}

		if err = r.Answer(ctx, id, VerdictReply, "not now"); err != nil {
			t.Fatalf("%s: %v", c.state, err)
		}

		rows := repliesOf(t, r)
		if len(rows) != 1 || rows[0].recipient != tracker.RoleSteward || (rows[0].transport == "read") != c.read {
			t.Fatalf("%s: replies %+v, want one steward reply, read %v", c.state, rows, c.read)
		}

		msgs, err := r.Messages(ctx, tracker.RoleSteward, 10, false)
		if err != nil || len(msgs) != 1 || msgs[0].Body != c.want {
			t.Errorf("%s: messages %+v, %v, want %q", c.state, msgs, err, c.want)
		}
	}
}

func TestAnswerOfASubscriptionAskSendsNoMessage(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	id := mustAsk(t, r, bus.SubAuthor, &Ask{Text: "settled"})

	if err := r.Answer(ctx, id, VerdictDone, ""); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := r.DB.QueryRowContext(ctx, `SELECT count(*) FROM delivery WHERE transport = 'queued'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("queued deliveries %d, %v", n, err)
	}
}

type replyRow struct {
	kind, transport, options, payload, recipient, sender string
	replyTo, item                                        int64
}

func repliesOf(t *testing.T, r *Runs) []replyRow {
	t.Helper()

	rows, err := r.DB.QueryContext(t.Context(), `SELECT kind, transport,
			CASE WHEN blocks ->> '$.answer.option' IS NULL THEN '[]' ELSE json_array(blocks ->> '$.answer.option') END,
			payload, recipient, sender, reply_to, item
		FROM delivery WHERE kind = 'reply' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()

	var out []replyRow

	for rows.Next() {
		var x replyRow

		if err = rows.Scan(&x.kind, &x.transport, &x.options, &x.payload, &x.recipient, &x.sender, &x.replyTo, &x.item); err != nil {
			t.Fatal(err)
		}

		out = append(out, x)
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	return out
}

// fileAsk opens an ask of agent, or of landed issue 5 when forItem; it returns the ask and its item.
func fileAsk(t *testing.T, r *Runs, forItem bool, agent string) (id, item int64) {
	t.Helper()

	var err error

	if forItem {
		item = 5
		itemAt(t, r, item, tracker.StateLanded)

		id, err = r.AddItemAsk(t.Context(), item, 0, &tracker.StepAsk{Text: "apply it", Bind: tracker.BindAfterLand})
	} else {
		id, err = r.AddAsk(t.Context(), agent, 1, &Ask{Text: "look"})
	}

	if err != nil {
		t.Fatal(err)
	}

	return id, item
}

func TestAreaAnswerIsReply(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, verdict, transport, to string
		item                         bool
	}{
		{"agent ask", VerdictReply, "queued", "keeper", false},
		{"agent without area role", VerdictDone, "read", bus.SubAuthor, false},
		{"issue ask refused", VerdictRefused, "queued", tracker.RoleSteward, true},
		{"issue ask done", VerdictDone, "read", "", true},
	} {
		r, ctx := areaRuns(t), t.Context()

		id, item := fileAsk(t, r, c.item, c.to)

		if err := r.Answer(ctx, id, c.verdict, "text"); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		got := repliesOf(t, r)
		if len(got) != 1 {
			t.Fatalf("%s: deliveries %+v", c.name, got)
		}

		w := replyRow{"reply", c.transport, `["` + c.verdict + `"]`, `{"text":"text"}`, c.to, bus.SubscriberUser, id, item}
		if c.to == "" {
			w.recipient = got[0].recipient
		}

		if got[0] != w {
			t.Errorf("%s: %+v, want %+v", c.name, got[0], w)
		}
	}
}

package cli

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/journal"
	"patrol/internal/session"
	"patrol/internal/tasks"
)

// countOf is the one number the query returns.
func countOf(t *testing.T, a *app.App, query string, args ...any) int {
	t.Helper()

	var n int
	if err := a.DB.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

func TestSplitChatQuestion(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, text, result, question string }{
		{"none", "Settled it.\nNothing open.", "Settled it.\nNothing open.", ""},
		{"trailing section", "Settled it.\n\nQuestion:\nShip it today?\n", "Settled it.", "Ship it today?"},
		{"same line", "Settled it.\nQuestion: Ship it?", "Settled it.", "Ship it?"},
		{"the last marker", "Question:\nold\n\nQuestion:\nnew?", "Question:\nold", "new?"},
		{"empty question", "Settled it.\nQuestion:\n", "Settled it.\nQuestion:", ""},
		{"no result before", "Question:\nShip it?", "Question:\nShip it?", ""},
		{"marker inside a line", "Settled it. Question: none", "Settled it. Question: none", ""},
	} {
		if result, question := splitChatQuestion(c.text); result != c.result || question != c.question {
			t.Errorf("%s: got %q, %q; want %q, %q", c.name, result, question, c.result, c.question)
		}
	}
}

func TestNextRunOf(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, text, want string }{
		{"none", "Settled it.", ""},
		{"with text", "Settled it.\n\nNext run:\nFile items 1-5.\n", "File items 1-5."},
		{"same line", "Settled it.\nNext run: ask guard", "ask guard"},
		{"empty text", "Settled it.\nNext run:\n", ""},
		{"the last marker", "Next run:\nold\n\nNext run:\nnew", "new"},
		{"marker inside a line", "Settled it. Next run: none", ""},
	} {
		if got := nextRunOf(c.text); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAgentChatDoneNextRunSendsMessage(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, text, want string }{
		{"with section", "Settled it.\n\nNext run:\nFile items 1-5.", "File items 1-5."},
		{"without section", "Settled it.", ""},
	} {
		a, runs, result := keeperChats(t)

		writeFiles(t, map[string]string{result: answerJSON(t, c.text)})
		handOverOf(t, a, &ChatDone{File: result}, "chat-agent-keeper")

		msgs, err := runs.Messages(t.Context(), "keeper", 10, true)
		if err != nil {
			t.Fatal(err)
		}

		if c.want == "" {
			if len(msgs) != 0 {
				t.Errorf("%s: messages to keeper: %+v, want none", c.name, msgs)
			}

			continue
		}

		if len(msgs) != 1 || msgs[0].Body != c.want || msgs[0].Author != "chat-agent-keeper" {
			t.Errorf("%s: messages to keeper: %+v, want one with %q from the chat", c.name, msgs, c.want)
		}
	}
}

func TestAgentChatDoneJournalsOnce(t *testing.T) {
	t.Parallel()

	a, runs, result := keeperChats(t)
	ctx := t.Context()

	_, err := a.DB.ExecContext(ctx, `INSERT INTO item (id, created, updated, category, origin, title, state)
		VALUES (2, 1, 1, 'bug', 'user', 'T', 'new')`)
	if err != nil {
		t.Fatal(err)
	}

	_, err = journal.Record(ctx, a.DB, &journal.Event{At: 250, Kind: "item.filed", Actor: "keeper", Session: "chat-agent-keeper", Item: 2})
	if err != nil {
		t.Fatal(err)
	}

	handOverOf(t, a, &ChatDone{File: result}, "chat-agent-keeper")

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result' AND item = 0`); n != 1 {
		t.Errorf("chat.result events of the agent: %d, want 1", n)
	}

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result' AND item = 2`); n != 0 {
		t.Errorf("chat.result events of an item the chat filed: %d, want 0: the executor journals what it did", n)
	}

	putSessions(t, a.Sessions, session.Session{Name: "chat-agent-coder", Kind: session.KindChat, State: session.StateRunning, StartedAt: 100})

	coder, err := runs.Start(ctx, "coder", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	if err = runs.SetSketch(ctx, coder.ID, "--worktree /w"); err != nil {
		t.Fatal(err)
	}

	_, err = journal.Record(ctx, a.DB, &journal.Event{At: 250, Kind: "item.filed", Actor: "coder", Session: "chat-agent-coder", Item: 2})
	if err != nil {
		t.Fatal(err)
	}

	tree := filepath.Join(a.Paths.Work, "tree-result.md")
	writeFiles(t, map[string]string{tree: "Title\n\nDone when:\n- x\n\nDid it.\nTwo."})
	handOverOf(t, a, &ChatDone{File: tree}, "chat-agent-coder")

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result' AND actor = 'coder' AND item = 2`); n != 1 {
		t.Errorf("chat.result events of the item a worktree chat touched: %d, want 1", n)
	}

	open, err := runs.Open(ctx)
	if err != nil || len(open) != 2 {
		t.Fatalf("open runs %+v, %v", open, err)
	}
}

func TestAgentChatDoneQuestionOpensAsk(t *testing.T) {
	t.Parallel()

	a, runs, result := keeperChats(t)
	ctx := t.Context()

	s, err := a.Sessions.Get(ctx, "chat-agent-keeper")
	if err != nil || s == nil {
		t.Fatalf("session: %v, %v", s, err)
	}

	writeFiles(t, map[string]string{result: answerJSON(t, "Settled it.\n\nQuestion:\nShip it today? SELECT id FROM item WHERE state = 'landed'")})

	_, err = (&ChatDone{File: result}).handOver(&Ctx{Context: ctx, app: a}, a, s)
	wantUsage(t, "a question with inline SQL", err)
	wantReportStored(t, runs, false)

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result'`); n != 0 {
		t.Errorf("chat.result events before a refused question: %d", n)
	}

	writeFiles(t, map[string]string{result: answerJSON(t, "Settled it.\n\nQuestion:\nShip it today?")})
	handOverOf(t, a, &ChatDone{File: result}, "chat-agent-keeper")

	if n := countOf(t, a, `SELECT count(*) FROM delivery WHERE recipient = 'user' AND kind != 'action'`); n != 0 {
		t.Errorf("deliveries to the user besides the question: %d", n)
	}

	asks, err := runs.OpenAsksOf(ctx, "keeper")
	if err != nil || len(asks) != 1 || asks[0].Text != "Ship it today?" || asks[0].Item != 0 {
		t.Fatalf("open asks of keeper: %+v, %v", asks, err)
	}

	open, err := runs.Open(ctx)
	if err != nil || len(open) != 1 || open[0].Output.Report != "Settled it." {
		t.Errorf("the run's report: %+v, %v, want the result without the question", open, err)
	}

	if err = runs.Answer(ctx, asks[0].ID, area.VerdictReply, "yes"); err != nil {
		t.Fatal(err)
	}

	msgs, err := runs.Messages(ctx, "keeper", 10, true)
	if err != nil || len(msgs) != 1 {
		t.Errorf("messages to keeper: %+v, %v, want the answer", msgs, err)
	}
}

func TestAgentChatDoneQuestionOnItem(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	ctx := t.Context()

	putSessions(t, a.Sessions, session.Session{Name: "chat-agent-designer", Kind: session.KindChat, State: session.StateRunning, StartedAt: 100})

	_, err := a.DB.ExecContext(ctx, `INSERT INTO item (id, created, updated, category, origin, title, state)
		VALUES (7, 1, 1, 'bug', 'user', 'T', 'working')`)
	if err != nil {
		t.Fatal(err)
	}

	runs := &area.Runs{DB: a.DB, Now: func() time.Time { return time.Unix(200, 0) }}

	run, err := runs.Start(ctx, "designer", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	if err = runs.SetItem(ctx, run.ID, 7); err != nil {
		t.Fatal(err)
	}

	result := filepath.Join(a.Paths.Work, "chat-result.md")
	writeFiles(t, map[string]string{result: answerJSON(t, "Mockup drawn.\n\nQuestion:\nWhich palette?")})
	handOverOf(t, a, &ChatDone{File: result}, "chat-agent-designer")

	asks, err := runs.OpenAsksOfItem(ctx, 7)
	if err != nil || len(asks) != 1 || asks[0].Text != "Which palette?" || asks[0].Agent != "designer" {
		t.Fatalf("open asks of #7: %+v, %v", asks, err)
	}

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result' AND item = 7`); n != 1 {
		t.Errorf("chat.result events of the run's item: %d, want 1", n)
	}

	if err = runs.Answer(ctx, asks[0].ID, area.VerdictReply, "the dark one"); err != nil {
		t.Fatal(err)
	}

	msgs, err := runs.Messages(ctx, "steward", 10, true)
	if err != nil || len(msgs) != 1 {
		t.Errorf("messages to the steward: %+v, %v, want the answer", msgs, err)
	}
}

func TestAgentChatDoneQuestionRefusedWithoutAreaOrItem(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	ctx := t.Context()

	putSessions(t, a.Sessions, session.Session{Name: "chat-agent-coder", Kind: session.KindChat, State: session.StateRunning, StartedAt: 100})

	runs := &area.Runs{DB: a.DB, Now: func() time.Time { return time.Unix(200, 0) }}
	if _, err := runs.Start(ctx, "coder", area.KindChat, "h", nil); err != nil {
		t.Fatal(err)
	}

	result := filepath.Join(a.Paths.Work, "chat-result.md")
	writeFiles(t, map[string]string{result: answerJSON(t, "Title\n\nDone when:\n- x\n\nDid it.\nTwo.\n\nQuestion:\nAnd now?")})

	s, err := a.Sessions.Get(ctx, "chat-agent-coder")
	if err != nil || s == nil {
		t.Fatalf("session: %v, %v", s, err)
	}

	_, err = (&ChatDone{File: result}).handOver(&Ctx{Context: ctx, app: a}, a, s)
	wantUsage(t, "a question from a chat with no area role and no item", err)
	wantReportStored(t, runs, false)

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result'`); n != 0 {
		t.Errorf("chat.result events after a refusal: %d", n)
	}
}

func TestReposChatHandoverNoUserDelivery(t *testing.T) {
	t.Parallel()

	a, run := reposChatApp(t)
	ctx := t.Context()

	s, err := a.Sessions.Get(ctx, "chat-agent-coder")
	if err != nil || s == nil {
		t.Fatalf("session: %v, %v", s, err)
	}

	wantReposDone(t, a, s, "ABC-1", false)

	if n := countOf(t, a, `SELECT count(*) FROM delivery WHERE recipient = 'user'`); n != 0 {
		t.Errorf("deliveries to the user: %d, want none", n)
	}

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result' AND task = 'ABC-1' AND actor = 'coder'`); n != 1 {
		t.Errorf("chat.result events of the task: %d, want 1", n)
	}

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result' AND task = '' AND item = 0 AND actor = 'coder'
		AND json_extract(payload, '$.run') = ?`, run.ID); n != 1 {
		t.Errorf("chat.result events of the agent: %d, want 1", n)
	}
}

func TestResearchChatDoneQuestion(t *testing.T) {
	t.Parallel()

	a := chatApp(t, false)
	ctx := t.Context()

	if _, err := a.DB.ExecContext(ctx, `INSERT INTO task (key) VALUES ('DEMO-1')`); err != nil {
		t.Fatal(err)
	}

	result := filepath.Join(a.Paths.Work, "tasks", "DEMO-1", "chat-result.md")

	s, err := a.Sessions.Get(ctx, "chat-DEMO-1")
	if err != nil || s == nil {
		t.Fatalf("session: %v, %v", s, err)
	}

	writeFiles(t, map[string]string{result: "the plan\n\nQuestion:\nRun this first?\n\nscripts/patrol task show DEMO-1"})

	_, err = (&ChatDone{File: result}).handOver(&Ctx{Context: ctx, app: a}, a, s)
	wantUsage(t, "a question with an inline command", err)

	if n := countOf(t, a, `SELECT count(*) FROM delivery WHERE recipient = 'DEMO-1' AND sender = 'chat-DEMO-1'`); n != 0 {
		t.Errorf("results sent to the planner before a refused question: %d, want none", n)
	}

	writeFiles(t, map[string]string{result: "the plan\n\nQuestion:\nWhich repo first?"})
	handOverOf(t, a, &ChatDone{File: result}, "chat-DEMO-1")

	if n := countOf(t, a, `SELECT count(*) FROM delivery
		WHERE recipient = 'DEMO-1' AND sender = 'chat-DEMO-1' AND kind = 'message' AND body = 'the plan'`); n != 1 {
		t.Errorf("results sent to the planner without the question: %d, want 1", n)
	}

	if n := countOf(t, a, `SELECT count(*) FROM delivery WHERE recipient = 'user' AND kind = 'question' AND task = 'DEMO-1'
		AND body = 'Which repo first?' AND conversation = 'open'`); n != 1 {
		t.Errorf("open questions of the task: %d, want 1", n)
	}

	events, err := a.Tasks.Journal(ctx, "DEMO-1", 20)
	if err != nil || !slices.ContainsFunc(events, func(e tasks.Event) bool { return e.Kind == "chat.result" && e.Text == "the plan" }) {
		t.Errorf("the task's journal %+v, %v, want its chat.result", events, err)
	}

	writeFiles(t, map[string]string{result: "more\n\nQuestion:\nAnd then?"})

	_, err = (&ChatDone{File: result}).handOver(&Ctx{Context: ctx, app: a}, a, s)
	wantUsage(t, "a second question on a task with one open", err)

	if n := countOf(t, a, `SELECT count(*) FROM delivery WHERE recipient = 'DEMO-1' AND sender = 'chat-DEMO-1' AND kind = 'message'`); n != 1 {
		t.Errorf("results sent to the planner after the refusal: %d, want 1", n)
	}
}

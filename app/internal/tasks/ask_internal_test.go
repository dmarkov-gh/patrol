package tasks

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// plannerOpen is the open planner question of each task the user waits on, by task key.
func plannerOpen(t *testing.T, tk *Tasks) map[string]bus.Open {
	t.Helper()

	rows, err := bus.ToUser(t.Context(), tk.db)
	if err != nil {
		t.Fatal(err)
	}

	open := map[string]bus.Open{}

	for i := range rows {
		if o := rows[i]; o.Kind == bus.KindQuestion && o.Item == 0 && o.Task != "" {
			open[o.Task] = o
		}
	}

	return open
}

func askFixture(t *testing.T) (*Tasks, *session.Sessions, *session.Session) {
	t.Helper()

	tk, ss, planner := callFixture(t)

	if _, err := tk.db.ExecContext(t.Context(), `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	return tk, ss, planner
}

var askOptions = []tracker.Option{{Key: "now", Label: "Tag now"}, {Key: "wait", Label: "Wait"}}

//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestAskKeepsOneOpenQuestion(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	first, err := tk.Ask(ctx, "K-1", "First?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	second, err := tk.Ask(ctx, "K-1", "Second?\nwith detail", askOptions[:1])
	if err != nil || second == first {
		t.Fatalf("second ask %d %v", second, err)
	}

	open := plannerOpen(t, tk)
	if got := open["K-1"]; len(open) != 1 || got.ID != second || got.Body != "Second?\nwith detail" {
		t.Fatalf("open %+v", open)
	}

	all, err := tk.Asks(ctx, "K-1")
	if err != nil || len(all) != 2 || all[0].Answered == 0 || all[0].AnswerKey != tracker.AnswerClosed || all[1].Answered != 0 {
		t.Fatalf("asks %+v %v", all, err)
	}

	if n := eventCounts(t, tk, "K-1")[KindPlannerAsked]; n != 2 {
		t.Errorf("%d %s events, want 2", n, KindPlannerAsked)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestPlannerOpenSkipsItemQuestions(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO delivery (at, channel, recipient, sender, body, transport, conversation, kind,
		blocks, item) VALUES (1, 'note', 'user', 'steward', 'of an item', 'delivered', 'open', 'question',
		'{"question":{"text":"of an item","options":[{"key":"a","label":"A"}]}}', 7)`); err != nil {
		t.Fatal(err)
	}

	if open := plannerOpen(t, tk); len(open) != 0 {
		t.Fatalf("open %+v, want none", open)
	}

	own, err := tk.Ask(ctx, "K-1", "Own?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	open := plannerOpen(t, tk)
	if got := open["K-1"]; len(open) != 1 || got.ID != own {
		t.Fatalf("open %+v, want only the task's question", open)
	}

	all, err := tk.Asks(ctx, "K-1")
	if err != nil || len(all) != 1 || all[0].ID != own {
		t.Fatalf("asks %+v %v, want only the task's question", all, err)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestAskRefusesBadInput(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	for name, q := range map[string]struct {
		question string
		options  []tracker.Option
	}{
		"empty":                  {" ", nil},
		"too long":               {strings.Repeat("x", askMaxBytes+1), nil},
		"duplicate key":          {"Q?", []tracker.Option{{Key: "a", Label: "A"}, {Key: "a", Label: "B"}}},
		"no label":               {"Q?", []tracker.Option{{Key: "a"}}},
		"too many":               {"Q?", make([]tracker.Option, askMaxOptions+1)},
		"inline command":         {"Запусти и пришли вывод:\n\nlocal/bin/db shop 'SELECT 1'", nil},
		"inline SQL":             {"Проверь: SELECT id FROM picture WHERE state = 'new'", nil},
		"shell block without cd": {"Запусти:\n\n```sh\nmake check\n```", nil},
	} {
		if _, err := tk.Ask(ctx, "K-1", q.question, q.options); !errors.Is(err, ErrAskInput) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if _, err := tk.AskFromChat(ctx, "K-1", "Запусти:\n\nscripts/patrol task show K-1"); !errors.Is(err, ErrAskInput) {
		t.Errorf("a chat question with an inline command: %v", err)
	}

	for _, ok := range []string{
		"Поправить `app/internal/tasks/ask.go` и поле `dir`?", "Запусти:\n\n```sh\ncd /repo\nmake check\n```",
		"Смотреть `git diff` или ждать `make app-test`?", "Шаг вызовет `scripts/patrol propose`, ок?",
		"Смотреть `git -C /repo log` по ветке?",
	} {
		if _, err := tk.Ask(ctx, "K-1", ok, nil); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}

	if _, err := tk.Ask(ctx, "NONE-1", "Q?", nil); !errors.Is(err, ErrNoTask) {
		t.Errorf("unknown task: %v", err)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestAskFromChatIgnoresChatLock(t *testing.T) {
	tk, ss, _ := askFixture(t)
	ctx := t.Context()

	openChatRow(t, ss, "K-1", 100)

	if _, err := tk.Ask(ctx, "K-1", "From the planner?", nil); !errors.Is(err, ErrChatOpen) {
		t.Fatalf("Ask with the chat open: %v, want ErrChatOpen", err)
	}

	id, err := tk.AskFromChat(ctx, "K-1", "From the chat?")
	if err != nil {
		t.Fatal(err)
	}

	if open := plannerOpen(t, tk); open["K-1"].Body != "From the chat?" {
		t.Errorf("open questions %+v, want the chat's", open)
	}

	if _, err = tk.AskFromChat(ctx, "K-1", "Another?"); !errors.Is(err, ErrAskOpen) {
		t.Errorf("a second question: %v, want ErrAskOpen", err)
	}

	if has, herr := tk.HasOpenAsk(ctx, "K-1"); herr != nil || !has {
		t.Errorf("HasOpenAsk %v, %v after question %d", has, herr, id)
	}

	if _, err = tk.AskFromChat(ctx, "NONE-1", "Q?"); !errors.Is(err, ErrNoTask) {
		t.Errorf("unknown task: %v", err)
	}
}

//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestCloseAsks(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	first, err := tk.Ask(ctx, "K-1", "First?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.Answer(ctx, "K-1", first, "now", ""); err != nil {
		t.Fatal(err)
	}

	second, err := tk.Ask(ctx, "K-1", "Second?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err = tk.CloseAsks(ctx, "K-1"); err != nil {
			t.Fatal(err)
		}
	}

	all, err := tk.Asks(ctx, "K-1")
	if err != nil || len(all) != 2 || all[0].AnswerKey != "now" || all[1].Answered == 0 || all[1].AnswerKey != tracker.AnswerClosed {
		t.Fatalf("asks %+v %v", all, err)
	}

	if open := plannerOpen(t, tk); len(open) != 0 {
		t.Errorf("open %+v", open)
	}

	if err = tk.Answer(ctx, "K-1", second, "now", ""); !errors.Is(err, ErrAskClosed) {
		t.Errorf("answer after close: %v", err)
	}

	var n int

	row := tk.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE task = ? AND text = ?`, "K-1", "planner question closed unanswered")
	if err = row.Scan(&n); err != nil || n != 1 {
		t.Errorf("%d close lines, want 1: %v", n, err)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestAnswerRefusals(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	id, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		key          string
		id           int64
		option, text string
		want         error
	}{
		"unknown option": {"K-1", id, "nope", "", ErrAskAnswer},
		"nothing":        {"K-1", id, "", " ", ErrAskAnswer},
		"unknown id":     {"K-1", id + 9, "now", "", ErrNoAsk},
		"another task":   {"OTHER-1", id, "now", "", ErrNoAsk},
	} {
		if err = tk.Answer(ctx, c.key, c.id, c.option, c.text); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestAnswerSendsNote(t *testing.T) {
	tk, ss, _ := askFixture(t)
	ctx := t.Context()

	id, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.Answer(ctx, "K-1", id, "now", "after lunch"); err != nil {
		t.Fatal(err)
	}

	all, err := tk.Asks(ctx, "K-1")
	if err != nil || len(all) != 1 || all[0].Answered == 0 || all[0].AnswerKey != "now" || all[0].AnswerText != "after lunch" {
		t.Fatalf("asks %+v %v", all, err)
	}

	pending, err := ss.Pending(ctx, "K-1")
	if err != nil || len(pending) != 1 || pending[0].Sender != "user" ||
		!strings.Contains(pending[0].Text, "Tag now") || !strings.Contains(pending[0].Text, "after lunch") {
		t.Fatalf("pending %+v %v", pending, err)
	}

	if err = tk.Answer(ctx, "K-1", id, "wait", ""); !errors.Is(err, ErrAskClosed) {
		t.Errorf("answered twice: %v", err)
	}

	if counts := eventCounts(t, tk, "K-1"); counts[KindAskAnswered] != 1 || counts["comment"] != 0 || counts["say"] != 1 {
		t.Errorf("events %v, want one %s and one say, no comment", counts, KindAskAnswered)
	}
}

// An answer with a doc keeps it on the reply; the planner's body names it and ask.answered names the reply.
//
//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestAnswerCarriesFiles(t *testing.T) {
	tk, ss, _ := askFixture(t)
	ctx := t.Context()

	id, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.Answer(ctx, "K-1", id, "now", "the log", bus.Upload{Kind: "doc", Name: "run.log", Data: []byte("ok")}); err != nil {
		t.Fatal(err)
	}

	pending, err := ss.Pending(ctx, "K-1")
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending %+v, %v", pending, err)
	}

	reply := pending[0].ID
	path := filepath.Join("_work", "bus", "deliveries", strconv.FormatInt(reply, 10), "1-run.log")

	if !strings.HasSuffix(pending[0].Text, "\n\nFiles: "+path) {
		t.Errorf("body %q does not name %s", pending[0].Text, path)
	}

	if got, ferr := bus.ReplyOf(ctx, tk.db, id); ferr != nil || got != reply {
		t.Errorf("reply of the question %d, %v; want %d", got, ferr, reply)
	}

	all, err := tk.Asks(ctx, "K-1")
	if err != nil || len(all) != 1 || all[0].AnswerText != "the log" {
		t.Errorf("asks %+v, %v; want the user's text without the files line", all, err)
	}

	if got := messageOf(t, tk, KindAskAnswered); got != reply {
		t.Errorf("%s names delivery %d; want %d", KindAskAnswered, got, reply)
	}
}

//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestPlannerAnswerIsReply(t *testing.T) {
	tk, ss, _ := askFixture(t)
	ctx := t.Context()

	id, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.Answer(ctx, "K-1", id, "now", ""); err != nil {
		t.Fatal(err)
	}

	var (
		kind, task, ref, options string
		replyTo                  int64
		n                        int
	)

	err = tk.db.QueryRowContext(ctx, `SELECT count(*), kind, task, ref, json_array(blocks ->> '$.answer.option'), reply_to FROM delivery
		WHERE channel = 'session'`).
		Scan(&n, &kind, &task, &ref, &options, &replyTo)
	if err != nil || n != 1 || kind != "reply" || task != "K-1" || ref != "" || options != `["now"]` || replyTo != id {
		t.Errorf("deliveries %d: %s %s %q %s %d, %v", n, kind, task, ref, options, replyTo, err)
	}

	pending, err := ss.Pending(ctx, "K-1")
	if err != nil || len(pending) != 1 || pending[0].Sender != "user" {
		t.Errorf("pending %+v %v", pending, err)
	}
}

//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestAskStoresQuestionDelivery(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	first, err := tk.Ask(ctx, "K-1", "First?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	var channel, recipient, sender, task, state, options string

	err = tk.db.QueryRowContext(ctx, `SELECT channel, recipient, sender, task, transport || ' ' || conversation,
		blocks -> '$.question.options' FROM delivery
		WHERE id = ? AND kind = 'question'`, first).Scan(&channel, &recipient, &sender, &task, &state, &options)
	if err != nil || channel != "note" || recipient != "user" || sender != "K-1" || task != "K-1" || state != "delivered open" ||
		!strings.Contains(options, `"now"`) {
		t.Fatalf("question %s %s %s %s %s %s, %v", channel, recipient, sender, task, state, options, err)
	}

	if _, err = tk.Ask(ctx, "K-1", "Second?", nil); err != nil {
		t.Fatal(err)
	}

	all, err := tk.Asks(ctx, "K-1")
	if err != nil || len(all) != 2 || all[0].AnswerKey != tracker.AnswerClosed || all[0].Answered == 0 || all[1].Answered != 0 {
		t.Errorf("asks %+v %v", all, err)
	}

	var closed string
	if err = tk.db.QueryRowContext(ctx, `SELECT conversation || ':' || reason || ':' || closed_by || ':' || (closed_at > 0)
		FROM delivery WHERE id = ?`, first).Scan(&closed); err != nil || closed != "closed:closed:K-1:1" {
		t.Errorf("closed question %q, %v; want closed by K-1 with its reason and time", closed, err)
	}

	var says int
	if err = tk.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE kind GLOB 'say*'`).Scan(&says); err != nil || says != 0 {
		t.Errorf("%d say events for questions, %v", says, err)
	}
}

//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestAnswerRepliesToQuestion(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	id, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.Answer(ctx, "K-1", id, "wait", "later"); err != nil {
		t.Fatal(err)
	}

	var state, options, task string

	err = tk.db.QueryRowContext(ctx, `SELECT q.conversation, json_array(r.blocks ->> '$.answer.option'), r.task FROM delivery q
		JOIN delivery r ON r.reply_to = q.id
		WHERE q.id = ? AND r.kind = 'reply'`, id).Scan(&state, &options, &task)
	if err != nil || state != "answered" || options != `["wait"]` || task != "K-1" {
		t.Fatalf("question %s, reply %s %s, %v", state, options, task, err)
	}

	all, err := tk.Asks(ctx, "K-1")
	if err != nil || len(all) != 1 || all[0].AnswerKey != "wait" || all[0].Answered == 0 || all[0].AnswerText == "" {
		t.Errorf("asks %+v %v", all, err)
	}

	if err = tk.Answer(ctx, "K-1", id, "now", ""); !errors.Is(err, ErrAskClosed) {
		t.Errorf("second answer: %v", err)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestPurgeDropsQuestions(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	id, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.Answer(ctx, "K-1", id, "now", ""); err != nil {
		t.Fatal(err)
	}

	if err = tk.forget(ctx, "K-1"); err != nil {
		t.Fatal(err)
	}

	var n int
	if err = tk.db.QueryRowContext(ctx, `SELECT count(*) FROM delivery WHERE task = 'K-1'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows left, %v", n, err)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestStagesCountOpenQuestion(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-2')`); err != nil {
		t.Fatal(err)
	}

	first, err := tk.Ask(ctx, "K-1", "First?", nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = tk.Ask(ctx, "K-2", "Other?", nil); err != nil {
		t.Fatal(err)
	}

	if err = tk.Answer(ctx, "K-1", first, "", "ok"); err != nil {
		t.Fatal(err)
	}

	st, err := tk.stages(ctx)
	if err != nil || st["K-1"].asks != 0 || st["K-2"].asks != 1 {
		t.Errorf("stages %+v %v", st, err)
	}
}

//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestWaitEnds(t *testing.T) {
	tk, ss, _ := askFixture(t)
	ctx := t.Context()
	poll := 5 * time.Millisecond

	if _, end, err := tk.Wait(ctx, "K-1", time.Second, poll); err != nil || end != WaitNoAsk {
		t.Fatalf("nothing open: %q %v", end, err)
	}

	id, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	if _, end, werr := tk.Wait(ctx, "K-1", 30*time.Millisecond, poll); werr != nil || end != WaitTimeout {
		t.Fatalf("nothing pending: %q %v", end, werr)
	}

	if _, err = ss.Say(ctx, "K-1", "patrol", "a patrol message"); err != nil {
		t.Fatal(err)
	}

	if _, end, werr := tk.Wait(ctx, "K-1", 30*time.Millisecond, poll); werr != nil || end != WaitTimeout {
		t.Fatalf("a patrol message ended the wait: %q %v", end, werr)
	}

	if err = tk.Answer(ctx, "K-1", id, "now", ""); err != nil {
		t.Fatal(err)
	}

	events, end, err := tk.Wait(ctx, "K-1", time.Second, poll)
	if err != nil || end != WaitMessages || len(events) != 1 || !strings.Contains(events[0].Text, "Tag now") {
		t.Fatalf("answer: %q %+v %v", end, events, err)
	}

	left, err := ss.Pending(ctx, "K-1")
	if err != nil || len(left) != 1 || left[0].Sender != "patrol" {
		t.Errorf("pending after the claim: %+v %v", left, err)
	}
}

//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestWaitEndsOnAnswer(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()
	poll := 5 * time.Millisecond

	id, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions)
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.Answer(ctx, "K-1", id, "now", ""); err != nil {
		t.Fatal(err)
	}

	if events, end, werr := tk.Wait(ctx, "K-1", time.Second, poll); werr != nil || end != WaitMessages || len(events) != 1 {
		t.Fatalf("answer: %q %+v %v", end, events, werr)
	}

	if _, end, werr := tk.Wait(ctx, "K-1", time.Second, poll); werr != nil || end != WaitNoAsk {
		t.Fatalf("answered question: %q %v", end, werr)
	}

	if _, err = tk.Ask(ctx, "K-1", "Again?", nil); err != nil {
		t.Fatal(err)
	}

	if err = tk.CloseAsks(ctx, "K-1"); err != nil {
		t.Fatal(err)
	}

	if _, end, werr := tk.Wait(ctx, "K-1", time.Second, poll); werr != nil || end != WaitNoAsk {
		t.Errorf("closed question: %q %v", end, werr)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestWaitWallClockJump(t *testing.T) {
	tk, _, _ := askFixture(t)
	ctx := t.Context()

	if _, err := tk.Ask(ctx, "K-1", "Tag now?", askOptions); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	calls := 0
	tk.wallNow = func() time.Time {
		calls++
		if calls == 1 {
			return start
		}

		return start.Add(time.Hour)
	}

	began := time.Now()

	if _, end, err := tk.Wait(ctx, "K-1", 30*time.Second, 5*time.Millisecond); err != nil || end != WaitTimeout {
		t.Fatalf("wall jump: %q %v", end, err)
	}

	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("wait took %s after the jump", took)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestWaitEndsOnWind(t *testing.T) {
	tk, ss, planner := askFixture(t)
	ctx := t.Context()

	if _, err := tk.Ask(ctx, "K-1", "Again?", nil); err != nil {
		t.Fatal(err)
	}

	planner.State, planner.Wind = session.StateRunning, session.WindHeld
	if err := ss.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	if _, end, err := tk.Wait(ctx, "K-1", time.Second, 5*time.Millisecond); err != nil || end != WaitWind {
		t.Errorf("winding: %q %v", end, err)
	}
}

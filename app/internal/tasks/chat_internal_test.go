package tasks

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// openChatRow marks the research chat of key as running, without a claude behind it.
func openChatRow(t *testing.T, ss *session.Sessions, key string, startedAt int64) *session.Session {
	t.Helper()

	chat := &session.Session{Name: session.TaskChatName(key), Kind: session.KindChat, Task: key, Title: key,
		State: session.StateRunning, StartedAt: startedAt, Cwd: t.TempDir()}

	if err := ss.Put(t.Context(), chat); err != nil {
		t.Fatal(err)
	}

	return chat
}

// chatFixture is callFixture with task K-1 known, stopped and asking, and its research chat open.
func chatFixture(t *testing.T) (*Tasks, *session.Sessions, *session.Session) {
	t.Helper()

	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	if _, err := tk.Ask(ctx, "K-1", "Which one?", nil); err != nil {
		t.Fatal(err)
	}

	if err := tk.SetRun(ctx, "K-1", tracker.RunStop, "user"); err != nil {
		t.Fatal(err)
	}

	return tk, ss, openChatRow(t, ss, "K-1", 100)
}

// Every way into the task refuses while the chat is open, naming the chat, and leaves the stop, the planner and the open question as
// they were.
//
//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestChatLockRefusals(t *testing.T) {
	tk, ss, _ := chatFixture(t)
	ctx := claudeCtx(t)

	note := func() error {
		_, err := tk.Note(ctx, "K-1", "hello")

		return err
	}
	ask := func() error {
		_, err := tk.Ask(ctx, "K-1", "Again?", nil)

		return err
	}

	for what, fn := range map[string]func() error{
		"Start":     func() error { return tk.Start(ctx, "K-1", "go") },
		"Autostart": func() error { return tk.Autostart(ctx, "K-1") },
		"Restart":   func() error { return tk.Restart(ctx, "K-1") },
		"Call":      func() error { return tk.Call(ctx, "K-1", 60) },
		"Note":      note,
		"Answer":    func() error { return tk.Answer(ctx, "K-1", 1, "", "this one") },
		"Ask":       ask,
	} {
		err := fn()
		if !errors.Is(err, ErrChatOpen) || !errors.Is(err, tracker.ErrState) || !strings.Contains(err.Error(), "research chat of K-1") {
			t.Errorf("%s: %v, want ErrChatOpen naming the chat", what, err)
		}
	}

	if stopped, err := tk.Stopped(ctx, "K-1"); err != nil || !stopped {
		t.Errorf("a refused Start or Restart lifted the stop: %t, %v", stopped, err)
	}

	if planner, err := ss.Get(ctx, "K-1"); err != nil || planner == nil || planner.State != session.StateEnded || planner.Wind != "" {
		t.Errorf("planner after the refusals: %+v, %v", planner, err)
	}

	if pending, err := ss.Pending(ctx, "K-1"); err != nil || len(pending) != 0 {
		t.Errorf("a refused post was stored: %+v, %v", pending, err)
	}

	events, err := tk.Journal(ctx, "K-1", 20)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range events {
		if slices.Contains([]string{"comment", KindAskAnswered, "say"}, e.Kind) {
			t.Errorf("a refused post journaled %+v", e)
		}
	}

	if open, err := tk.openAsk(ctx, "K-1"); err != nil || !open {
		t.Errorf("the question did not stay open: %t, %v", open, err)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestChatLockRefusesDrop(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()
	key := "NOTASK-x"

	if err := os.MkdirAll(filepath.Join(tk.paths.Work, "tasks", key), 0o755); err != nil {
		t.Fatal(err)
	}

	openChatRow(t, ss, key, 100)

	if err := tk.Drop(ctx, key); !errors.Is(err, ErrChatOpen) {
		t.Fatalf("Drop: %v, want ErrChatOpen", err)
	}

	if _, err := os.Stat(filepath.Join(tk.paths.Work, "tasks", key)); err != nil {
		t.Errorf("a refused Drop removed the card dir: %v", err)
	}
}

// A planner that runs, a run waiting for an answer included, keeps the chat from opening, and is not wound down.
//
//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestOpenChatRefusedWhileHQRuns(t *testing.T) {
	tk, ss, planner := callFixture(t)
	ctx := t.Context()

	planner.State = session.StateRunning
	if err := ss.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	for _, waiting := range []bool{false, true} {
		if waiting {
			if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
				t.Fatal(err)
			}

			if _, err := tk.Ask(ctx, "K-1", "Which one?", nil); err != nil {
				t.Fatal(err)
			}
		}

		err := tk.OpenChat(ctx, "K-1", session.ChatPick{Browser: session.BrowserChrome})
		if !errors.Is(err, tracker.ErrState) || !strings.Contains(err.Error(), "stop the planner first") {
			t.Errorf("waiting %t: %v, want a refusal telling the user to stop the planner first", waiting, err)
		}

		if got, gerr := ss.Get(ctx, session.TaskChatName("K-1")); gerr != nil || got != nil {
			t.Errorf("waiting %t: a chat row after the refusal: %+v, %v", waiting, got, gerr)
		}

		if got, gerr := ss.Get(ctx, "K-1"); gerr != nil || got == nil || got.State != session.StateRunning || got.Wind != "" {
			t.Errorf("waiting %t: planner after the refusal: %+v, %v", waiting, got, gerr)
		}
	}
}

// A chat row that ended or was found dead releases the task with no step of the user's.
//
//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestChatReleaseOnEndedRow(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	openChatRow(t, ss, "K-1", 100)

	state := func() string {
		t.Helper()

		got, err := tk.CallState(ctx, "K-1")
		if err != nil {
			t.Fatal(err)
		}

		return got
	}

	if got := state(); got != CallLocked {
		t.Fatalf("with the chat open: %q, want %q", got, CallLocked)
	}

	// The sweep's way: a running row whose claude is gone.
	if stopped, err := ss.StopIfDead(ctx, session.TaskChatName("K-1"), 0); err != nil || !stopped {
		t.Fatalf("StopIfDead: %t, %v", stopped, err)
	}

	if got := state(); got != CallReady {
		t.Errorf("after the sweep: %q, want %q", got, CallReady)
	}

	if _, err := tk.Note(ctx, "K-1", "hello"); err != nil {
		t.Errorf("Note after the release: %v", err)
	}

	openChatRow(t, ss, "K-1", 200)

	if err := ss.Ended(ctx, session.TaskChatName("K-1")); err != nil {
		t.Fatal(err)
	}

	if open, err := tk.ChatOpen(ctx, "K-1"); err != nil || open {
		t.Errorf("after the end: open %t, %v", open, err)
	}
}

const chatResult = "Plan: one part in svc/api."

// checkChatDone runs ChatDone on task K-1 with its chat open and checks what it left: the result as one delivery,
// the text waiting for the planner's next run, which it did not start.
func checkChatDone(t *testing.T, tk *Tasks, ss *session.Sessions) {
	t.Helper()

	ctx := t.Context()
	openChatRow(t, ss, "K-1", 100)

	if err := tk.ChatDone(ctx, "K-1", chatResult); err != nil {
		t.Fatal(err)
	}

	checkResultDelivered(t, tk)

	pending, err := ss.Pending(ctx, "K-1")
	if err != nil || len(pending) != 1 || pending[0].Sender != "chat-K-1" || pending[0].Text != chatResult {
		t.Errorf("pending %+v, %v", pending, err)
	}

	if planner, gerr := ss.Get(ctx, "K-1"); gerr != nil || planner == nil || planner.State != session.StateEnded {
		t.Errorf("ChatDone started planner: %+v, %v", planner, gerr)
	}
}

func checkResultDelivered(t *testing.T, tk *Tasks) {
	t.Helper()

	ctx := t.Context()

	var n int

	err := tk.db.QueryRowContext(ctx, `SELECT count(*) FROM delivery
		WHERE recipient = 'K-1' AND sender = 'chat-K-1' AND kind = 'message' AND task = 'K-1' AND body = ?`, chatResult).Scan(&n)
	if err != nil || n != 1 {
		t.Errorf("deliveries of the result: %d, %v", n, err)
	}

	err = tk.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE kind = 'chat.result'`).Scan(&n)
	if err != nil || n != 0 {
		t.Errorf("chat.result events: %d, %v", n, err)
	}

	events, err := tk.Journal(ctx, "K-1", 20)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.ContainsFunc(events, func(e Event) bool {
		return e.Kind == "chat.result" && e.Who == "chat" && e.Text == chatResult
	}) {
		t.Errorf("no chat.result by chat in %+v", events)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestChatDoneHoldsMessageForHQ(t *testing.T) {
	tk, ss, _ := callFixture(t)

	if _, err := tk.db.ExecContext(t.Context(), `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	checkChatDone(t, tk, ss)
}

// A design the chat stored stays pending through ChatDone and files no part.
//
//nolint:paralleltest // the fixture sets the environment
func TestChatDoneKeepsPendingDesign(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	tk.paths.Repos = filepath.Join(t.TempDir(), "repos")

	if err := os.MkdirAll(filepath.Join(tk.paths.Repos, "svc", "api"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := tk.ProposeDesign(ctx, "K-1", &Design{Parts: []tracker.PartSpec{spec("api")}}); err != nil {
		t.Fatal(err)
	}

	checkChatDone(t, tk, ss)

	if got, _, err := tk.PendingDesign(ctx, "K-1"); err != nil || len(got.Parts) != 1 {
		t.Errorf("the design did not stay pending: %+v, %v", got, err)
	}

	if st, err := tk.Stage(ctx, "K-1"); err != nil || st != StageDesign {
		t.Errorf("stage %q, %v", st, err)
	}
}

// The close of a chat that handed in nothing says so; one that did, does not. The card it edited is committed.
//
//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestLogExitChat(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	chat := openChatRow(t, ss, "K-1", 100)

	if err := os.WriteFile(filepath.Join(tk.paths.Work, "tasks", "K-1", "task.md"), []byte("# K-1\n\n## Next\n\n- edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := tk.LogExit(ctx, chat, "user", "closed from the page"); err != nil {
		t.Fatal(err)
	}

	if out, err := tk.workGit(ctx, "status", "--short", argsEnd, "K-1"); err != nil || strings.TrimSpace(out) != "" {
		t.Errorf("the card edit is not committed: %q, %v", out, err)
	}

	texts := func() []string {
		t.Helper()

		events, err := tk.Journal(ctx, "K-1", 20)
		if err != nil {
			t.Fatal(err)
		}

		var out []string

		for _, e := range events {
			if e.Kind == KindSession {
				out = append(out, e.Text)
			}
		}

		return out
	}

	if got := texts(); len(got) != 1 || got[0] != "research chat closed from the page: closed without a result" {
		t.Fatalf("journal %q", got)
	}

	if err := tk.ChatDone(ctx, "K-1", "done"); err != nil {
		t.Fatal(err)
	}

	if err := tk.LogExit(ctx, chat, "chat-K-1", "exited"); err != nil {
		t.Fatal(err)
	}

	if got := texts(); len(got) != 2 || got[1] != "research chat exited" {
		t.Errorf("journal after a result %q", got)
	}

	// A chat without a task and a later run's result do not mix in.
	later := *chat
	later.StartedAt = time.Now().Add(time.Hour).Unix()

	if err := tk.LogExit(ctx, &later, "user", "exited"); err != nil {
		t.Fatal(err)
	}

	if got := texts(); len(got) != 3 || !strings.HasSuffix(got[2], "closed without a result") {
		t.Errorf("journal for a later run %q", got)
	}

	plain := &session.Session{Name: "chat-1", Kind: session.KindChat, StartedAt: 1}
	if err := tk.LogExit(ctx, plain, "user", "exited"); err != nil || len(texts()) != 3 {
		t.Errorf("a chat without a task journaled: %v", err)
	}
}

// A result the hand-in run stored counts for the chat that ended, so its end journals no missing result.
//
//nolint:paralleltest // the fixture sets the environment
func TestChatClosedAfterHandIn(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	chat := openChatRow(t, ss, "K-1", 100)

	if got, err := tk.ChatResult(ctx, "K-1", chat.StartedAt); err != nil || got {
		t.Fatalf("ChatResult before a hand-in: %t, %v", got, err)
	}

	if err := tk.ChatDone(ctx, "K-1", "plan agreed"); err != nil {
		t.Fatal(err)
	}

	if got, err := tk.ChatResult(ctx, "K-1", chat.StartedAt); err != nil || !got {
		t.Fatalf("ChatResult after a hand-in: %t, %v", got, err)
	}

	if got, err := tk.ChatResult(ctx, "K-1", time.Now().Add(time.Hour).Unix()); err != nil || got {
		t.Fatalf("ChatResult counted a delivery before since: %t, %v", got, err)
	}

	if err := tk.LogExit(ctx, chat, "patrol", "exited"); err != nil {
		t.Fatal(err)
	}

	events, err := tk.Journal(ctx, "K-1", 20)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range events {
		if e.Kind == KindSession && strings.Contains(e.Text, "without a result") {
			t.Errorf("journal %q", e.Text)
		}
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestPurgeHoldsWhileChatOpen(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	openChatRow(t, ss, "K-1", 100)

	why, _, err := tk.purgeCheck(ctx, "K-1", &card.Card{Key: "K-1"}, false)
	if err != nil || !strings.Contains(strings.Join(why, "\n"), "research chat is open") {
		t.Fatalf("purgeCheck: %q, %v", why, err)
	}

	if err = ss.Ended(ctx, session.TaskChatName("K-1")); err != nil {
		t.Fatal(err)
	}

	if err = tk.forget(ctx, "K-1"); err != nil {
		t.Fatal(err)
	}

	if got, gerr := ss.Get(ctx, session.TaskChatName("K-1")); gerr != nil || got != nil {
		t.Errorf("forget left the chat row: %+v, %v", got, gerr)
	}
}

// The task row carries the running chat, and a chat leaves the planner and HQRan alone.
func TestAddSessionsSetsChat(t *testing.T) {
	t.Parallel()

	chat := session.Session{Name: "chat-K-1", Kind: session.KindChat, Task: "K-1", State: session.StateRunning}
	task := Task{Key: "K-1"}

	addSessions(&task, []session.Session{chat})

	if task.Chat != "chat-K-1" || task.Planner || task.PlannerRan {
		t.Errorf("task %+v", task)
	}

	chat.State = session.StateEnded
	task = Task{Key: "K-1"}

	addSessions(&task, []session.Session{chat})

	if task.Chat != "" {
		t.Errorf("an ended chat holds the task: %+v", task)
	}
}

// The user's note waiting from before the chat is still the user's after it, and the chat's result waits beside it.
//
//nolint:paralleltest // the fixture sets the environment; one scenario, step by step
func TestHeldMessagesReachPendingOfHQ(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	if _, err := tk.Note(ctx, "K-1", "before the chat"); err != nil {
		t.Fatal(err)
	}

	openChatRow(t, ss, "K-1", 100)

	for _, from := range []string{"patrol", "foreman", "release"} {
		if _, err := ss.Say(ctx, "K-1", from, from+" has news"); err != nil {
			t.Fatal(err)
		}
	}

	if pending, err := ss.Pending(ctx, session.TaskChatName("K-1")); err != nil || len(pending) != 0 {
		t.Fatalf("the chat has messages: %+v, %v", pending, err)
	}

	if err := tk.ChatDone(ctx, "K-1", "result"); err != nil {
		t.Fatal(err)
	}

	pending, err := ss.Pending(ctx, "K-1")
	if err != nil || len(pending) != 5 {
		t.Fatalf("pending for planner: %+v, %v", pending, err)
	}

	if pending[0].Sender != "user" || pending[4].Sender != "chat-K-1" {
		t.Errorf("order or senders: %+v", pending)
	}
}

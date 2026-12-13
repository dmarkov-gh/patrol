package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/issueflow"
	"patrol/internal/patrol"
	"patrol/internal/session"
)

func TestAgentChatRefusals(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	a := stewardApp(t, "")

	if err := os.MkdirAll(filepath.Join(a.Paths.Root, ".claude", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}

	for agent, want := range map[string]string{
		"nobody": "no agent", "chat": "no agent", "keeper": "no file in .claude/agents", "planner": "research chat",
	} {
		err := runArgs(t, a, "agent", "chat", agent)
		wantUsage(t, "agent chat "+agent, err)

		if err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("agent chat %s: %v, want it to say %q", agent, err, want)
		}
	}

	if sent := inboxFiles(t); len(sent) != 0 {
		t.Errorf("a refused chat reached the inbox: %v", sent)
	}
}

func TestAgentChatOnlyFromTheUsersTerminal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	a := stewardApp(t, "")
	agents := filepath.Join(a.Paths.Root, ".claude", "agents")

	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFiles(t, map[string]string{filepath.Join(agents, "keeper.md"): "---\nname: keeper\n---\n"})

	for _, from := range []string{"DEMO-1", "chat-agent-keeper", "chat-1"} {
		t.Setenv(session.Env, from)
		wantUsage(t, "agent chat from "+from, runArgs(t, a, "agent", "chat", "keeper"))
	}

	if sent := inboxFiles(t); len(sent) != 0 {
		t.Fatalf("a call from a session reached the inbox: %v", sent)
	}

	t.Setenv(session.Env, "")

	if err := runArgs(t, a, "agent", "chat", "keeper"); err != nil {
		t.Fatal(err)
	}

	if sent := inboxFiles(t); len(sent) != 1 || sent[0] != "agent-chat keeper\n" {
		t.Errorf("inbox %q, want agent-chat keeper", sent)
	}
}

// inboxFiles is the content of each command in the inbox.
func inboxFiles(t *testing.T) []string {
	t.Helper()

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	files, _ := filepath.Glob(filepath.Join(home, ".local", "state", "patrol", "inbox", "*.cmd"))
	out := make([]string, 0, len(files))

	for _, f := range files {
		b, rerr := os.ReadFile(f)
		if rerr != nil {
			t.Fatal(rerr)
		}

		out = append(out, string(b))
	}

	return out
}

// keeperChats is an app with the chats with keeper and guard and one open chat run of keeper's, and a result file.
func keeperChats(t *testing.T) (a *app.App, runs *area.Runs, result string) {
	t.Helper()

	a = stewardApp(t, "")

	putSessions(t, a.Sessions,
		session.Session{Name: "chat-agent-keeper", Kind: session.KindChat, State: session.StateRunning, StartedAt: 100},
		session.Session{Name: "chat-agent-guard", Kind: session.KindChat, State: session.StateRunning, StartedAt: 100})

	runs = &area.Runs{DB: a.DB, Now: func() time.Time { return time.Unix(200, 0) }}

	if _, err := runs.Start(t.Context(), "keeper", area.KindChat, "h", nil); err != nil {
		t.Fatal(err)
	}

	result = filepath.Join(a.Paths.Work, "chat-result.md")
	writeFiles(t, map[string]string{result: answerJSON(t, "the result")})

	return a, runs, result
}

// answerJSON is a typed chat answer holding report.
func answerJSON(t *testing.T, report string) string {
	t.Helper()

	b, err := json.Marshal(map[string]string{"result": "answer", "report": report})
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

func TestAgentChatDoneInsertsNoUserDelivery(t *testing.T) {
	t.Parallel()

	a, runs, result := keeperChats(t)

	handOverOf(t, a, &ChatDone{File: result}, "chat-agent-keeper")

	if n := countOf(t, a, `SELECT count(*) FROM delivery WHERE recipient = 'user'`); n != 0 {
		t.Errorf("deliveries to the user: %d, want none", n)
	}

	open, err := runs.Open(t.Context())
	if err != nil || len(open) != 1 || open[0].Output.Report != "the result" {
		t.Fatalf("open runs %+v, %v", open, err)
	}

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result' AND actor = 'keeper' AND session = 'chat-agent-keeper'
		AND item = 0 AND task = '' AND text = 'the result' AND json_extract(payload, '$.run') = ?`, open[0].ID); n != 1 {
		t.Errorf("chat.result events of the agent: %d, want 1", n)
	}
}

func TestChatDoneSketchNeedsFormat(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	ctx := t.Context()

	putSessions(t, a.Sessions, session.Session{Name: "chat-agent-designer", Kind: session.KindChat, State: session.StateRunning, StartedAt: 100})

	runs := &area.Runs{DB: a.DB, Now: func() time.Time { return time.Unix(200, 0) }}

	run, err := runs.Start(ctx, "designer", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	if err = os.MkdirAll(issueflow.SketchDir(a.Paths.Work, run.ID), 0o755); err != nil {
		t.Fatal(err)
	}

	bad, good := filepath.Join(a.Paths.Work, "bad.md"), filepath.Join(a.Paths.Work, "good.md")
	writeFiles(t, map[string]string{
		bad:  answerJSON(t, "Hero page\n\nHero drawn."),
		good: answerJSON(t, "Hero page\n\nDone when:\n- it shows\n\nHero drawn."),
	})

	s, err := a.Sessions.Get(ctx, "chat-agent-designer")
	if err != nil || s == nil {
		t.Fatalf("session: %v, %v", s, err)
	}

	_, err = (&ChatDone{File: bad}).handOver(&Ctx{Context: ctx, app: a}, a, s)
	wantUsage(t, "a sketch result without Done when", err)

	if !strings.Contains(err.Error(), "Done when:") {
		t.Errorf("refusal %q does not name the format", err)
	}

	wantReportStored(t, runs, false)
	handOverOf(t, a, &ChatDone{File: good}, "chat-agent-designer")
	wantReportStored(t, runs, true)
}

// wantReportStored expects the one open run to hold a report, or none.
func wantReportStored(t *testing.T, runs *area.Runs, stored bool) {
	t.Helper()

	open, err := runs.Open(t.Context())
	if err != nil || len(open) != 1 || (open[0].Output.Report != "") != stored {
		t.Errorf("open runs %+v, %v, want a stored report: %v", open, err, stored)
	}
}

func TestAgentActSendsTheAnswer(t *testing.T) {
	t.Parallel()

	a, _, result := keeperChats(t)

	var sent []*patrol.ActRequest

	var fail error

	reply := patrol.ActReply{Run: 1, Taken: true}
	acts := func(_ context.Context, r *patrol.ActRequest) (patrol.ActReply, error) {
		sent = append(sent, r)

		return reply, fail
	}

	act := func(sess, file string) error {
		return (&AgentAct{File: file}).Run(&Ctx{Context: t.Context(), app: a, as: &caller{session: sess}, acts: acts})
	}

	for _, from := range []string{"", "DEMO-1", "keeper"} {
		wantUsage(t, "agent act from "+from, act(from, result))
	}

	if err := act("chat-agent-keeper", filepath.Join(a.Paths.Work, "missing.json")); err == nil {
		t.Error("agent act with a missing file: no error")
	}

	if len(sent) != 0 {
		t.Fatalf("refused calls reached the executor: %+v", sent)
	}

	if err := act("chat-agent-keeper", result); err != nil {
		t.Fatal(err)
	}

	if len(sent) != 1 || sent[0].Session != "chat-agent-keeper" || sent[0].Close || string(sent[0].Answer) != answerJSON(t, "the result") {
		t.Fatalf("requests %+v, want the file's answer from the keeper chat", sent)
	}

	reply = patrol.ActReply{Run: 1, Refused: "`note` is not a field of this answer"}

	err := act("chat-agent-keeper", result)
	wantUsage(t, "a refused answer", err)

	if !strings.Contains(err.Error(), "`note`") {
		t.Errorf("refusal %q does not relay the executor's", err)
	}

	fail = ErrNotRunning
	if err = act("chat-agent-keeper", result); !errors.Is(err, ErrNotRunning) {
		t.Errorf("agent act with patrol down: %v", err)
	}
}

func TestHandInClosesWithTheTypedAnswer(t *testing.T) {
	t.Parallel()

	a, runs, _ := keeperChats(t)
	ctx := t.Context()

	s, err := a.Sessions.Get(ctx, "chat-agent-keeper")
	if err != nil || s == nil {
		t.Fatalf("session: %v, %v", s, err)
	}

	var sent []*patrol.ActRequest

	store := storeActs(a)
	k := &Ctx{Context: ctx, app: a, acts: func(ctx context.Context, r *patrol.ActRequest) (patrol.ActReply, error) {
		sent = append(sent, r)

		return store(ctx, r)
	}}

	empty, log := filepath.Join(t.TempDir(), "empty.log"), filepath.Join(t.TempDir(), "hand-in.log")
	writeFiles(t, map[string]string{
		empty: `{"type":"system"}` + "\n",
		log: `{"type":"result","structured_output":{"result":"findings","report":"Settled it.",` +
			`"issues":[{"kind":"bug","title":"Fix the store test","body":"FAIL x"}]}}` + "\n",
	})

	if err = handInClose(k, a, s, empty); err != nil || len(sent) != 0 {
		t.Fatalf("a hand-in with no answer: %v, sent %+v", err, sent)
	}

	wantReportStored(t, runs, false)

	if err = handInClose(k, a, s, log); err != nil {
		t.Fatal(err)
	}

	var out area.Output
	if len(sent) != 1 || !sent[0].Close || json.Unmarshal(sent[0].Answer, &out) != nil || len(out.Issues) != 1 {
		t.Fatalf("closes %+v, want the log's answer as the close", sent)
	}

	open, err := runs.Open(ctx)
	if err != nil || len(open) != 1 || open[0].Output.Report != "Settled it." {
		t.Errorf("the run after the hand-in: %+v, %v", open, err)
	}

	if n := countOf(t, a, `SELECT count(*) FROM event WHERE kind = 'chat.result' AND text = 'Settled it.'`); n != 1 {
		t.Errorf("chat.result events of the hand-in: %d, want 1", n)
	}
}

func TestAgentChatDoneOnlyFromItsChat(t *testing.T) {
	t.Parallel()

	a, runs, result := keeperChats(t)

	for _, from := range []string{"", "DEMO-1", "chat-gone", "keeper"} {
		wantUsage(t, "chat done from "+from, runAs(t, a, from, "chat", "done", "-f", result))
	}

	const guard = "chat-agent-guard"

	wantUsage(t, "chat done in an agent chat without a run", runAs(t, a, guard, "chat", "done", "-f", result))
	wantUsage(t, "chat done in an agent chat without -f", runAs(t, a, guard, "chat", "done"))
	wantUsage(t, "chat done in an agent chat with a KEY", runAs(t, a, guard, "chat", "done", "DEMO-1", "-f", result))

	open, err := runs.Open(t.Context())
	if err != nil || len(open) != 1 || open[0].Output.Report != "" {
		t.Errorf("a refused call changed the runs: %+v, %v", open, err)
	}
}

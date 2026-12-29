package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/app"
	"patrol/internal/bus"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/gate"
	"patrol/internal/launch"
	"patrol/internal/paths"
	"patrol/internal/roles"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const exitInput = `{"reason":"prompt_input_exit"}`

func TestPrintGrants(t *testing.T) {
	t.Parallel()

	var b bytes.Buffer

	printGrants(&b, rolestest.Must(), "chat-agent-renovator", "", nil)

	row, ok := gate.SessionRow(rolestest.Must(), "chat-agent-renovator", "", nil)
	if !ok || b.String() != rolestest.Must().Brief(row) || !strings.Contains(b.String(), "- agent: act\n") ||
		!strings.Contains(b.String(), "- chat: done\n") || strings.Contains(b.String(), "session: saved") {
		t.Errorf("agent chat block %q", b.String())
	}

	for role, trees := range map[string][2][]string{roles.WorktreeChat: {{"/w"}, nil}, roles.ReposChat: {nil, {"/r"}}} {
		b.Reset()

		tree := ""
		if len(trees[0]) > 0 {
			tree = trees[0][0]
		}

		printGrants(&b, rolestest.Must(), "chat-agent-coder", tree, trees[1])

		if want := rolestest.Must().Brief(rolestest.Must().For(role, roles.Session)); b.String() != want {
			t.Errorf("coder's %s block %q, want its own role's", role, b.String())
		}
	}

	b.Reset()
	printGrants(&b, rolestest.Must(), "chat-1107-2120", "", nil)

	brief := rolestest.Must().Brief(rolestest.Must().For(roles.Chat, roles.Session))
	if rest, ok := strings.CutPrefix(b.String(), brief); !ok || !strings.Contains(rest, "`scripts/patrol issue add`") {
		t.Errorf("new chat block %q", b.String())
	}

	b.Reset()
	printGrants(&b, rolestest.Must(), "area:renovator:1", "", nil)

	if b.Len() != 0 {
		t.Errorf("area name printed %q", b.String())
	}
}

// endedChat is what a research chat's SessionEnd hook left: its row, the hand-ins it started and the journal.
type endedChat struct {
	row     *session.Session
	started []string
	events  []string
}

// researchChatEnds runs the SessionEnd hook of the research chat of K-1; handed has it hand in a result first.
func researchChatEnds(t *testing.T, handIn string, handed bool) endedChat {
	t.Helper()

	ctx := t.Context()
	a := stewardApp(t, "")

	if _, err := a.DB.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	name := session.TaskChatName("K-1")

	err := a.Sessions.Put(ctx, &session.Session{Name: name, Kind: session.KindChat, Task: "K-1", Cwd: a.Paths.Root,
		ClaudeID: "cid", State: session.StateRunning, StartedAt: 100, HandIn: handIn})
	if err != nil {
		t.Fatal(err)
	}

	if handed {
		_, err = a.Sessions.SayRow(ctx, &bus.Row{Recipient: "K-1", Sender: name, Kind: bus.KindMessage, Task: "K-1",
			Blocks: bus.TextBlocks("plan"), Expects: bus.ExpectsAnswer})
		if err != nil {
			t.Fatal(err)
		}
	}

	var out endedChat

	a.Sessions.SetHandInStarter(func(n, how string) error {
		out.started = append(out.started, n+" "+how)

		return nil
	})

	row, err := a.Sessions.Get(ctx, name)
	if err != nil {
		t.Fatal(err)
	}

	stopInput(t, exitInput)

	_ = hookSessionEnd(ctx, a, name, row)

	out.row, err = a.Sessions.Get(ctx, name)
	if err != nil {
		t.Fatal(err)
	}

	out.events = sessionTexts(t, a)

	return out
}

func sessionTexts(t *testing.T, a *app.App) []string {
	t.Helper()

	events, err := a.Tasks.Journal(t.Context(), "K-1", 20)
	if err != nil {
		t.Fatal(err)
	}

	var out []string

	for _, e := range events {
		if e.Kind == tasks.KindSession {
			out = append(out, e.Text)
		}
	}

	return out
}

//nolint:paralleltest // the hook reads the process's stdin
func TestSessionEndStartsHandIn(t *testing.T) {
	got := researchChatEnds(t, "", false)

	if len(got.started) != 1 || got.started[0] != "chat-K-1 exited" {
		t.Errorf("hand-ins started: %q", got.started)
	}

	if got.row.State != session.StateRunning || got.row.HandIn != session.HandInRun {
		t.Errorf("the row is %s with hand_in %q, want running with run", got.row.State, got.row.HandIn)
	}

	if len(got.events) != 0 {
		t.Errorf("journaled before the hand-in ended: %q", got.events)
	}
}

//nolint:paralleltest // the hook reads the process's stdin
func TestSessionEndWithResultEndsAtOnce(t *testing.T) {
	for name, c := range map[string]struct {
		handIn string
		handed bool
	}{"result": {"", true}, "skip": {session.HandInSkip, false}} {
		got := researchChatEnds(t, c.handIn, c.handed)

		if len(got.started) != 0 || got.row.State != session.StateEnded {
			t.Errorf("%s: hand-ins %q, row %s", name, got.started, got.row.State)
		}

		if len(got.events) != 1 || !strings.HasPrefix(got.events[0], "research chat exited") {
			t.Errorf("%s: journal %q", name, got.events)
		}
	}
}

// plannerTurn is a running planner of DEMO-1 whose turn read the delivered row of kind from sender.
func plannerTurn(t *testing.T, kind string) (a *app.App, s *session.Session, id int64) {
	t.Helper()

	a = taskApp(t)
	s = &session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateRunning}

	if err := a.Sessions.Put(t.Context(), s); err != nil {
		t.Fatal(err)
	}

	id, err := bus.Insert(t.Context(), a.DB, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: "DEMO-1", Sender: "user",
		Blocks: bus.TextBlocks("please"), Expects: bus.ExpectsAnswer, Kind: kind, Transport: bus.TransportDelivered, Task: "DEMO-1"})
	if err != nil {
		t.Fatal(err)
	}

	if err = a.Sessions.Read(t.Context(), "DEMO-1"); err != nil {
		t.Fatal(err)
	}

	return a, s, id
}

// stopped runs the Stop hook of s with last as the turn's final message and returns what it printed.
func stopped(t *testing.T, a *app.App, s *session.Session, input string) string {
	t.Helper()

	var out bytes.Buffer

	if err := hookStop(t.Context(), a, s.Name, s, strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}

	return out.String()
}

// answers is the journal's count of planner answers of DEMO-1.
func answers(t *testing.T, a *app.App) int {
	t.Helper()

	events, err := a.Tasks.Journal(t.Context(), "DEMO-1", 20)
	if err != nil {
		t.Fatal(err)
	}

	n := 0

	for _, e := range events {
		if e.Kind == tasks.KindPlannerAnswered {
			n++
		}
	}

	return n
}

// rowAxes is the transport, conversation, answered flag (1 or 0) and the replies of row id, space-joined.
func rowAxes(t *testing.T, a *app.App, id int64) string {
	t.Helper()

	var got string

	err := a.DB.QueryRowContext(t.Context(), `SELECT d.transport || ' ' || coalesce(d.conversation, '-') || ' ' || (d.answered_at > 0) || '|' ||
		coalesce((SELECT group_concat(r.kind || ' ' || r.recipient || ' ' || r.transport || ' ' || r.body, ';') FROM delivery r
		WHERE r.reply_to = d.id), '') FROM delivery d WHERE d.id = ?`, id).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}

	return got
}

func TestStopAgentChatMarksInAgentAct(t *testing.T) {
	t.Parallel()

	a := taskApp(t)
	a.Sessions.HandInSchema = func(context.Context, string) string { return "{}" }
	s := &session.Session{Name: "chat-agent-keeper", Kind: session.KindChat, State: session.StateRunning}
	noErr(t, a.Sessions.Put(t.Context(), s))

	id, err := bus.Insert(t.Context(), a.DB, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: s.Name, Sender: "user",
		Blocks: bus.TextBlocks("please"), Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered})
	noErr(t, err)
	noErr(t, a.Sessions.Read(t.Context(), s.Name))

	out := stopped(t, a, s, `{"last_assistant_message":"Done."}`)
	if !strings.Contains(out, strconv.FormatInt(id, 10)) || !strings.Contains(out, "agent act") ||
		strings.Contains(out, "patrol reply") {
		t.Errorf("agent chat stop printed %q", out)
	}
}

func TestStopBlocksUnansweredActionOnce(t *testing.T) {
	t.Parallel()

	a, s, action := plannerTurn(t, bus.KindAction)

	out := stopped(t, a, s, `{"last_assistant_message":"Working on it."}`)

	var block struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}

	if err := json.Unmarshal([]byte(out), &block); err != nil || block.Decision != "block" ||
		!strings.Contains(block.Reason, strconv.FormatInt(action, 10)) || !strings.Contains(block.Reason, "scripts/patrol reply") {
		t.Fatalf("first stop printed %q, %v", out, err)
	}

	if n := answers(t, a); n != 0 {
		t.Errorf("the blocked stop ended the turn: %d answers journaled", n)
	}

	if out = stopped(t, a, s, `{"stop_hook_active":true,"last_assistant_message":"Still working."}`); out != "" {
		t.Errorf("second stop printed %q", out)
	}

	if got, want := rowAxes(t, a, action), "delivered open 0|"; got != want {
		t.Errorf("action %q; want %q", got, want)
	}

	if n := answers(t, a); n != 1 {
		t.Errorf("the second stop journaled %d answers; want 1", n)
	}
}

func TestDeliverMissedTagsEveryRow(t *testing.T) { //nolint:paralleltest // captures the process's stdout
	ctx := t.Context()
	a := taskApp(t)

	if err := a.Sessions.Put(ctx, &session.Session{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateEnded}); err != nil {
		t.Fatal(err)
	}

	for _, say := range [][2]string{{"user", "from user"}, {bus.SubscriberPatrol, "from patrol"}} {
		if _, err := a.Sessions.Say(ctx, "DEMO-1", say[0], say[1]); err != nil {
			t.Fatal(err)
		}
	}

	var first, second int64
	if err := a.DB.QueryRowContext(ctx, `SELECT min(id), max(id) FROM delivery`).Scan(&first, &second); err != nil {
		t.Fatal(err)
	}

	var err error

	out := captureStdout(t, func() { err = deliverMissed(ctx, a, "DEMO-1") })
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{fmt.Sprintf("user: #%d from user\n", first), fmt.Sprintf("patrol: #%d from patrol\n", second)} {
		if !strings.Contains(out, want) {
			t.Errorf("replay %q lacks %q", out, want)
		}
	}
}

// seenRow puts a delivered row from sender to name and has the turn read it.
func seenRow(t *testing.T, a *app.App, name, sender, body string) int64 {
	t.Helper()

	id, err := bus.Insert(t.Context(), a.DB, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: name, Sender: sender,
		Blocks: bus.TextBlocks(body), Expects: bus.ExpectsFrom(sender, name), Transport: bus.TransportDelivered})
	if err != nil {
		t.Fatal(err)
	}

	if err = a.Sessions.Read(t.Context(), name); err != nil {
		t.Fatal(err)
	}

	return id
}

func TestStopPlannerLastMessageMarksRows(t *testing.T) {
	t.Parallel()

	a, s, note := plannerTurn(t, bus.KindMessage)
	fromPatrol := seenRow(t, a, "DEMO-1", bus.SubscriberPatrol, "pipeline passed")

	if out := stopped(t, a, s, `{"last_assistant_message":"The design is ready.\n"}`); out != "" {
		t.Errorf("the stop printed %q", out)
	}

	if got, want := rowAxes(t, a, note), "read - 1|reply user delivered The design is ready."; got != want {
		t.Errorf("note %q; want %q", got, want)
	}

	if got, want := rowAxes(t, a, fromPatrol), "read - 0|"; got != want {
		t.Errorf("patrol row %q; want %q", got, want)
	}

	if n := answers(t, a); n != 1 {
		t.Errorf("planner answers journaled %d times; want 1", n)
	}
}

func TestStopHandsPlannerQueuedMessages(t *testing.T) {
	t.Parallel()

	a, s, _ := plannerTurn(t, bus.KindMessage)
	stopped(t, a, s, `{"last_assistant_message":"Started."}`)

	queue := func(text string) int64 {
		_, err := a.Sessions.Say(t.Context(), s.Name, "user", text)
		noErr(t, err)

		pending, err := a.Sessions.Pending(t.Context(), s.Name)
		noErr(t, err)

		if len(pending) != 1 {
			t.Fatalf("pending %+v", pending)
		}

		return pending[0].ID
	}
	id := queue("one more thing")
	before := answers(t, a)

	var block struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}

	out := stopped(t, a, s, `{"last_assistant_message":"Done."}`)
	if err := json.Unmarshal([]byte(out), &block); err != nil || block.Decision != "block" ||
		!strings.Contains(block.Reason, fmt.Sprintf("user: #%d one more thing", id)) {
		t.Fatalf("stop with a queued message printed %q, %v", out, err)
	}

	if n := answers(t, a); n != before+1 {
		t.Errorf("the blocked stop journaled %d answers; want %d", n, before+1)
	}

	if pending, err := a.Sessions.Pending(t.Context(), s.Name); err != nil || len(pending) != 0 {
		t.Fatalf("still pending %+v, %v", pending, err)
	}

	if out = stopped(t, a, s, `{"stop_hook_active":true,"last_assistant_message":"Noted."}`); out != "" {
		t.Errorf("the next stop printed %q", out)
	}

	if got, want := rowAxes(t, a, id), "read - 1|reply user delivered Noted."; got != want {
		t.Errorf("handed message %q; want %q", got, want)
	}

	id = queue("too late")
	s.Wind = session.WindHeld

	if out = stopped(t, a, s, `{"last_assistant_message":"Stopping."}`); out != "" {
		t.Errorf("a wound planner's stop printed %q", out)
	}

	if got, want := rowAxes(t, a, id), "queued - 0|"; got != want {
		t.Errorf("wound planner's message %q; want %q", got, want)
	}
}

func TestStopBlocksUnmarkedRowOnce(t *testing.T) {
	a := taskApp(t)
	s := &session.Session{Name: "chat-DEMO-1", Kind: session.KindChat, Task: "DEMO-1", State: session.StateRunning}

	if err := a.Sessions.Put(t.Context(), s); err != nil {
		t.Fatal(err)
	}

	left := seenRow(t, a, s.Name, bus.SubscriberPatrol, "pipeline passed")

	var block struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}

	out := stopped(t, a, s, `{"last_assistant_message":"Done."}`)
	if err := json.Unmarshal([]byte(out), &block); err != nil || block.Decision != "block" ||
		!strings.Contains(block.Reason, fmt.Sprintf("#%d from patrol: pipeline passed", left)) || !strings.Contains(block.Reason, "--read") {
		t.Fatalf("first stop printed %q, %v", out, err)
	}

	if out = stopped(t, a, s, `{"stop_hook_active":true,"last_assistant_message":"Done."}`); out != "" {
		t.Errorf("second stop printed %q", out)
	}

	if got, want := rowAxes(t, a, left), "delivered - 0|"; got != want {
		t.Errorf("unmarked row %q; want %q", got, want)
	}

	t.Setenv(session.Env, s.Name)

	var err error

	captureStdout(t, func() { err = (&ReplyCmd{ID: left, Read: true}).Run(&Ctx{Context: t.Context(), app: a}) })

	if err != nil {
		t.Fatal(err)
	}

	if out = stopped(t, a, s, `{"last_assistant_message":"Done."}`); out != "" {
		t.Errorf("stop after the mark printed %q", out)
	}
}

func TestAnswerTurnReasonNamesEachAction(t *testing.T) {
	t.Parallel()

	a, s, first := plannerTurn(t, bus.KindAction)

	second, err := bus.Insert(t.Context(), a.DB, &bus.Row{At: 2, Channel: bus.ChannelSession, Recipient: "DEMO-1", Sender: "K-2:svc",
		Blocks: bus.TextBlocks("\n  check the schema\nthen reply"), Expects: bus.ExpectsAnswer, Kind: bus.KindAction,
		Transport: bus.TransportDelivered, Task: "DEMO-1"})
	if err != nil {
		t.Fatal(err)
	}

	if err = a.Sessions.Read(t.Context(), "DEMO-1"); err != nil {
		t.Fatal(err)
	}

	var block struct {
		Reason string `json:"reason"`
	}

	if err = json.Unmarshal([]byte(stopped(t, a, s, `{"last_assistant_message":"Working."}`)), &block); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{fmt.Sprintf("#%d from user: please\n", first), fmt.Sprintf("#%d from K-2:svc: check the schema\n", second)} {
		if !strings.Contains(block.Reason, want) {
			t.Errorf("reason %q lacks %q", block.Reason, want)
		}
	}

	if strings.Contains(block.Reason, "then reply") {
		t.Errorf("reason %q shows more than the first line", block.Reason)
	}
}

func TestHookStoresBridge(t *testing.T) {
	a := taskApp(t)
	t.Setenv("CLAUDE_CODE_BRIDGE_SESSION_ID", "session_1")

	for name, remote := range map[string]bool{"chat-1": true, "chat-2": false} {
		if err := a.Sessions.Put(t.Context(), &session.Session{Name: name, Kind: session.KindChat, Remote: remote,
			State: session.StateRunning}); err != nil {
			t.Fatal(err)
		}

		if err := (&HookPrompt{}).Run(&Ctx{Context: t.Context(), app: a, as: &caller{session: name}}); err != nil {
			t.Fatal(err)
		}

		want := ""
		if remote {
			want = "session_1"
		}

		if s, err := a.Sessions.Get(t.Context(), name); err != nil || s.Bridge != want {
			t.Errorf("%s: row %+v, %v; want bridge %q", name, s, err, want)
		}
	}
}

func TestStopSkipsRowAnsweredByReply(t *testing.T) {
	t.Setenv(session.Env, "DEMO-1")

	a, s, action := plannerTurn(t, bus.KindAction)

	var err error

	captureStdout(t, func() {
		err = (&ReplyCmd{ID: action, Text: []string{"done"}}).Run(&Ctx{Context: t.Context(), app: a})
	})

	if err != nil {
		t.Fatal(err)
	}

	if out := stopped(t, a, s, `{"last_assistant_message":"All set."}`); out != "" {
		t.Errorf("the stop printed %q", out)
	}

	if got, want := rowAxes(t, a, action), "read answered 1|reply user delivered done"; got != want {
		t.Errorf("action %q; want %q", got, want)
	}
}

func TestRootStepIssueStepsOnly(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	a := stewardApp(t, "")

	rows := map[string]*session.Session{
		"item:5:coder:1":  {Name: "item:5:coder:1", Kind: session.KindStep, Item: "issue", Cwd: a.Paths.Root},
		"item:6:coder:1":  {Name: "item:6:coder:1", Kind: session.KindStep, Item: "part", Repo: "svc", Cwd: a.Paths.Root},
		"area:steward:1":  {Name: "area:steward:1", Kind: session.KindStep, Cwd: a.Paths.Root},
		"ask:architect:1": {Name: "ask:architect:1", Kind: session.KindStep, Cwd: a.Paths.Root},
	}

	for name, row := range rows {
		if err := a.Sessions.Put(ctx, row); err != nil {
			t.Fatal(err)
		}

		want := name == "item:5:coder:1"
		if got := rootStep(ctx, a.Paths, a.DB, name); got != want {
			t.Errorf("%s: rootStep %v, want %v", name, got, want)
		}
	}
}

func TestPagePorts(t *testing.T) {
	t.Parallel()

	const addr = "127.0.0.1:7307"

	page := pagePorts(addr)
	for _, p := range []int{7307, 7327, 7342, 7343, 7362} {
		if !slices.Contains(page, p) {
			t.Errorf("pagePorts lacks %d: %v", p, page)
		}
	}

	for _, p := range []int{7308, 7311, 7326, 7344, 7363, 7379, 73070} {
		if slices.Contains(page, p) {
			t.Errorf("pagePorts holds %d: %v", p, page)
		}
	}

	dump := designerPorts(addr)
	if slices.Contains(dump, 7307) || !slices.Contains(dump, 7327) || !slices.Contains(dump, 7343) {
		t.Errorf("designerPorts = %v", dump)
	}

	if got := pagePorts("no-port"); got != nil {
		t.Errorf("pagePorts of a bad address = %v", got)
	}
}

func TestDeniedPorts(t *testing.T) {
	t.Parallel()

	const addr = "127.0.0.1:7307"

	for _, name := range []string{"item:5:designer:2", "area:designer:3", "chat-agent-designer"} {
		if got := deniedPorts(addr, name); !slices.Equal(got, []int{7307, 7362}) {
			t.Errorf("deniedPorts(%s) = %v, want the ports of the page and its view only", name, got)
		}
	}

	for _, name := range []string{"item:5:coder:2", "chat-agent-guard", "chat-1", ""} {
		if got := deniedPorts(addr, name); !slices.Equal(got, pagePorts(addr)) {
			t.Errorf("deniedPorts(%q) = %v, want every page port", name, got)
		}
	}
}

func TestJudgeEvalPageView(t *testing.T) {
	t.Parallel()

	srv, err := web.New(&web.Config{Addr: "127.0.0.1:7307"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	a := &app.App{Base: &app.Base{}}
	a.Config, a.Web, a.Paths = &config.YAML{Data: []byte("remote:\n  addr: 127.0.0.1:7306\n")}, srv, &paths.Paths{Run: t.TempDir()}

	for code, viewing := range map[string]bool{
		"page.goto('http://127.0.0.1:7362/patrol?k=0a')": true,
		"page.goto('http://localhost:7362/patrol')":      true,
		"page.goto('http://127.0.0.1:7307/patrol')":      false,
		"page.goto('http://127.0.0.1:'+(7300+7))":        false,
	} {
		for _, name := range []string{"chat-agent-designer", "chat-agent-renovator"} {
			if d := judgeEval(a, code, name, true); (d.Verdict == "") != viewing {
				t.Errorf("viewing %s's %q: %+v, want allowed %v", name, code, d, viewing)
			}
		}

		for _, name := range []string{"chat-agent-designer", "chat-1"} {
			if d := judgeEval(a, code, name, false); d.Verdict != gate.Deny {
				t.Errorf("%s's %q without the view: %+v, want a refusal", name, code, d)
			}
		}
	}

	if d := judgeEval(a, "page.goto('http://127.0.0.1:7327/patrol')", "chat-agent-renovator", true); d.Verdict != gate.Deny {
		t.Errorf("a viewing chat's dump preview: %+v, want a refusal", d)
	}
}

func TestIsDesigner(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{
		"item:5:designer:2": true, "area:designer:3": true, "chat-agent-designer": true,
		"item:5:coder:2": false, "area:guard:3": false, "chat-agent-guard": false, "designer": false, "": false,
	} {
		if got := isDesigner(name); got != want {
			t.Errorf("isDesigner(%q) = %v, want %v", name, got, want)
		}
	}
}

var errBrokenPipe = errors.New("write answer: broken pipe")

func TestFailClosedSession(t *testing.T) {
	t.Parallel()

	for _, err := range []error{errBrokenPipe, fmt.Errorf("wrapped: %w", gate.ErrBadInput)} {
		got := failClosed(err, "item:1:coder:1")

		var ec exitError
		if !errors.As(got, &ec) || ec.code != hookBlock || !errors.Is(got, err) {
			t.Errorf("failClosed(%v) = %#v, want exitError %d", err, got, hookBlock)
		}

		if code := report(got); code != hookBlock {
			t.Errorf("report(%v) = %d, want %d", err, code, hookBlock)
		}
	}
}

func TestFailClosedNoSession(t *testing.T) {
	t.Parallel()

	got := failClosed(errBrokenPipe, "")

	var ec exitError
	if errors.As(got, &ec) || !errors.Is(got, errBrokenPipe) || report(got) != 1 {
		t.Errorf("failClosed without a session = %v, exit %d, want the error plain, exit 1", got, report(got))
	}

	if got := failClosed(gate.ErrBadInput, ""); report(got) != hookBlock {
		t.Errorf("bad input exits %d, want %d", report(got), hookBlock)
	}

	if got := failClosed(nil, ""); got != nil {
		t.Errorf("failClosed(nil) = %v", got)
	}

	if got := failClosed(nil, "item:1:coder:1"); got != nil {
		t.Errorf("failClosed(nil, session) = %v", got)
	}
}

func TestBashDenies(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	good, bad := filepath.Join(dir, "settings.json"), filepath.Join(dir, "bad.json")

	for path, body := range map[string]string{
		good: `{"permissions":{"deny":["Edit(/x)","Bash(git -C * merge *)","Read(~/.ssh)","Bash(git push)"]}}`,
		bad:  `{"permissions":`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got, want := bashDenies(good), []string{"Bash(git -C * merge *)", "Bash(git push)"}; !slices.Equal(got, want) {
		t.Errorf("bashDenies = %q, want %q", got, want)
	}

	for _, path := range []string{bad, filepath.Join(dir, "missing.json")} {
		if got := bashDenies(path); got != nil {
			t.Errorf("bashDenies(%s) = %q, want none", path, got)
		}
	}
}

//nolint:paralleltest // the hook reads the process's stdin and writes its stdout
func TestSessionStartJournalsDrift(t *testing.T) {
	for name, c := range map[string]struct {
		input  string
		events int
		audit  bool // the part step's `session-start --audit`, which prints nothing
	}{
		"other model": {`{"session_id":"cid","source":"startup","model":"claude-sonnet-5-5"}`, 1, false},
		"matching":    {`{"session_id":"cid","source":"startup","model":"claude-opus-5-5","permission_mode":"auto"}`, 0, false},
		"object effort": {`{"session_id":"cid","source":"startup","model":"claude-opus-5-5","effort":{"level":"high"}}`,
			0, false},
		"audit other model": {`{"session_id":"cid","source":"startup","model":"claude-sonnet-5-5"}`, 1, true},
	} {
		ctx := t.Context()
		a, board, s := launchedStep(t)

		var err error

		if c.audit {
			// The row's id comes from the input's session_id.
			bare := *s
			bare.ClaudeID = ""

			if out := captureStdout(t, func() { hookAuditStart(ctx, a, board, &bare, strings.NewReader(c.input)) }); out != "" {
				t.Errorf("%s: printed %q", name, out)
			}
		} else {
			stopInput(t, c.input)

			out := captureStdout(t, func() { err = hookSessionStart(ctx, a, board, s.Name, s) })
			if err != nil || !strings.Contains(out, "missed note") {
				t.Errorf("%s: briefing %q, %v", name, out, err)
			}
		}

		if l, ok, lerr := a.Sessions.Launches().Of(ctx, s.Name, "cid"); lerr != nil || !ok || l.Reported.Model == "" {
			t.Errorf("%s: reported %+v, %t, %v", name, l.Reported, ok, lerr)
		}

		checkDriftEvents(t, a, name, s.Name, c.events)

		if c.audit {
			repeatDrift(t, a, s, c.input)
		}
	}
}

//nolint:paralleltest // the hook reads the process's stdin and writes its stdout
func TestSessionStartTellsAnApproverNothing(t *testing.T) {
	a, board, s := launchedStep(t)
	s.Caller = tracker.AuthorDeputy

	stopInput(t, `{"session_id":"cid","source":"startup","model":"claude-opus-5-5"}`)

	var err error

	if out := captureStdout(t, func() { err = hookSessionStart(t.Context(), a, board, s.Name, s) }); err != nil || out != "" {
		t.Errorf("told %q, %v, want nothing", out, err)
	}
}

// repeatDrift starts s again, notes its conversation anew and starts another session on the same drift, each in a
// fresh hook process, and wants the one event already journaled.
func repeatDrift(t *testing.T, a *app.App, s *session.Session, input string) {
	t.Helper()

	ctx := t.Context()
	audit := func(name string, run *session.Session) {
		board := dashboard.NewKeeper("", testManifest(t), nil)
		board.SetJournal(a.DB)

		bare := *run
		bare.ClaudeID = ""
		hookAuditStart(ctx, a, board, &bare, strings.NewReader(input))
		checkDriftEvents(t, a, name, s.Name, 1)
	}

	opus := func(run *session.Session) {
		err := a.Sessions.Launches().Note(ctx, &launch.Launch{Session: run.Name, Kind: string(run.Kind), ClaudeID: "cid",
			Expected: launch.Facts{Cwd: a.Paths.Root, Model: "opus", Effort: "high", Mode: "auto"}})
		if err != nil {
			t.Fatal(err)
		}
	}

	audit("same session again", s)

	opus(s)
	audit("relaunched", s)

	other := *s
	other.Name = tracker.StepSession(7, "coder", 4)

	if err := a.Sessions.Put(ctx, &other); err != nil {
		t.Fatal(err)
	}

	opus(&other)
	audit("other session", &other)
}

// launchedStep is a running step session of item 7 with a launch row on opus and a message it missed.
func launchedStep(t *testing.T) (*app.App, *dashboard.Keeper, *session.Session) {
	t.Helper()

	ctx := t.Context()
	a := stewardApp(t, "")
	board := dashboard.NewKeeper("", testManifest(t), nil)
	board.SetJournal(a.DB)

	s := &session.Session{Name: tracker.StepSession(7, "coder", 3), Kind: session.KindStep, Task: "K-1", Cwd: a.Paths.Root,
		ClaudeID: "cid", State: session.StateRunning}
	if err := a.Sessions.Put(ctx, s); err != nil {
		t.Fatal(err)
	}

	err := a.Sessions.Launches().Note(ctx, &launch.Launch{Session: s.Name, Kind: string(s.Kind), ClaudeID: "cid",
		Expected: launch.Facts{Cwd: a.Paths.Root, Model: "opus", Effort: "high", Mode: "auto"}})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = a.Sessions.Say(ctx, s.Name, "user", "missed note"); err != nil {
		t.Fatal(err)
	}

	return a, board, s
}

// checkDriftEvents wants want patrol.error events, one keyed launch-drift on item 7 naming sessionName and the model drift.
func checkDriftEvents(t *testing.T, a *app.App, name, sessionName string, want int) {
	t.Helper()

	var (
		n         int
		key, text string
		item      int64
	)

	err := a.DB.QueryRowContext(t.Context(), `SELECT count(*), coalesce(max(json_extract(payload, '$.key')), ''),
		coalesce(max(text), ''), coalesce(max(item), 0) FROM event WHERE kind = ?`, dashboard.EventError).Scan(&n, &key, &text, &item)
	if err != nil {
		t.Fatal(err)
	}

	if n != want {
		t.Errorf("%s: %d patrol.error events %q, want %d", name, n, text, want)
	}

	if n == 0 {
		return
	}

	if key != "launch-drift" || item != 7 {
		t.Errorf("%s: event key %q item %d", name, key, item)
	}

	for _, f := range []string{sessionName, "model", `"opus"`, `"claude-sonnet-5-5"`} {
		if !strings.Contains(text, f) {
			t.Errorf("%s: event %q lacks %s", name, text, f)
		}
	}
}

//nolint:paralleltest // the hook reads the process's stdin
func TestSessionEndOfHandInRunKeepsRow(t *testing.T) {
	got := researchChatEnds(t, session.HandInRun, false)

	if len(got.started) != 0 || got.row.State != session.StateRunning || len(got.events) != 0 {
		t.Errorf("hand-ins %q, row %s, journal %q", got.started, got.row.State, got.events)
	}
}

func testManifest(t *testing.T) *features.Manifest {
	t.Helper()

	man, err := app.NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	return man
}

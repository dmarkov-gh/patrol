package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/expert"
	"patrol/internal/journal"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

type callRowCols struct {
	channel, kind, sender, recipient, transport, conversation, reason, closedBy string
	item                                                                        int64
}

func readCallRow(t *testing.T, p *Patrol, id int64) callRowCols {
	t.Helper()

	var c callRowCols

	err := p.db.QueryRowContext(t.Context(), `SELECT channel, kind, sender, recipient, transport, coalesce(conversation, ''), reason,
		closed_by, item FROM delivery WHERE id = ?`, id).Scan(&c.channel, &c.kind, &c.sender, &c.recipient, &c.transport,
		&c.conversation, &c.reason, &c.closedBy, &c.item)
	if err != nil {
		t.Fatal(err)
	}

	return c
}

var architectCaller = expert.Caller{Session: "item:3:architect:9", Agent: "architect", Item: 3, Step: 9}

// openedCall opens the question row of a call by the architect of item 3.
func openedCall(t *testing.T, p *Patrol, question, name string) *expert.Call {
	t.Helper()

	c := &expert.Call{Agent: "sage", Caller: architectCaller, Question: question}

	id, err := p.openCall(t.Context(), c, name)
	if err != nil {
		t.Fatal(err)
	}

	c.Delivery = id

	return c
}

func TestExpertCallOpensAndAnswers(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	c := openedCall(t, p, "which way?", "ask:sage:1")

	if got, want := readCallRow(t, p, c.Delivery), (callRowCols{channel: bus.ChannelCall, kind: bus.KindQuestion,
		sender: "architect", recipient: "sage", transport: bus.TransportDelivered, conversation: bus.ConversationOpen,
		item: 3}); got != want {
		t.Fatalf("open question %+v, want %+v", got, want)
	}

	c.Answer = &expert.Answer{Result: expert.ResAnswer, Answer: "A"}
	if err := p.settleCall(ctx, c); err != nil {
		t.Fatal(err)
	}

	if got := readCallRow(t, p, c.Delivery); got.conversation != bus.ConversationAnswered || got.transport != bus.TransportRead {
		t.Errorf("answered question %+v", got)
	}

	rows, err := bus.Calls(ctx, p.db, []int64{c.Delivery})
	if err != nil || rows[c.Delivery].Reply == "" || rows[c.Delivery].Conversation != bus.ConversationAnswered {
		t.Errorf("reply %+v, %v", rows, err)
	}
}

func TestExpertCallClosesWithEnd(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()

	for _, end := range []string{expert.EndTimeout, expert.EndTokens} {
		c := openedCall(t, p, "again?", "ask:sage:2")
		c.End = end

		if err := p.settleCall(ctx, c); err != nil {
			t.Fatal(err)
		}

		if got := readCallRow(t, p, c.Delivery); got.conversation != bus.ConversationClosed || got.reason != end ||
			got.closedBy != bus.SubscriberPatrol || got.transport != bus.TransportRead {
			t.Errorf("%s: closed question %+v", end, got)
		}

		if rows, err := bus.Calls(ctx, p.db, []int64{c.Delivery}); err != nil || rows[c.Delivery].Reply != "" {
			t.Errorf("%s: reply %+v, %v", end, rows, err)
		}
	}
}

// askDetacher writes log at launch and exits at once unless hang or err.
type askDetacher struct {
	log    string
	hang   bool
	err    error
	args   []string
	prompt string
	got    session.Session
	onExit func()
}

func (f *askDetacher) Detached(_ context.Context, s *session.Session, args []string, prompt, log string, onExit func()) error {
	f.got, f.args, f.prompt, f.onExit = *s, args, prompt, onExit

	if f.err != nil {
		return f.err
	}

	if err := os.WriteFile(log, []byte(f.log), 0o600); err != nil {
		return err
	}

	if !f.hang {
		go onExit()
	}

	return nil
}

func (f *askDetacher) Stop(context.Context, string) error {
	go f.onExit()

	return nil
}

func answerLog(t *testing.T, answer map[string]any) string {
	t.Helper()

	b, err := json.Marshal(map[string]any{"type": "result", "usage": map[string]int{"output_tokens": 10},
		"structured_output": answer})
	noErr(t, err)

	return string(b) + "\n"
}

// askingPatrol has the files of the designer, who holds browser tools, and the sage, who holds none.
func askingPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := areaPatrol(t)
	p.cfg.Experts = expert.Config{Timeout: time.Minute, Tokens: 1000}
	dir := filepath.Join(p.paths.Root, ".claude", "agents")
	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "settings.json"), []byte("{}"), 0o600))

	for agent, tools := range map[string]string{"designer": "Read, mcp__browser__*", "sage": "Read"} {
		def := "---\nname: " + agent + "\ntools: " + tools + "\n---\nbody\n"
		noErr(t, os.WriteFile(filepath.Join(dir, agent+".md"), []byte(def), 0o600))
	}

	return p
}

func askEvents(t *testing.T, p *Patrol) []journal.Event {
	t.Helper()

	got, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{expert.EventCall}})
	noErr(t, err)

	return got
}

func TestAskAnsweredSettles(t *testing.T) {
	t.Parallel()

	p := askingPatrol(t)
	f := &askDetacher{log: answerLog(t, map[string]any{"result": expert.ResAnswer, "answer": "A"})}
	c := &expert.Call{Agent: "sage", Caller: architectCaller, Question: "which way?\nfacts"}

	noErr(t, p.askExpert(t.Context(), f, c, time.Millisecond))

	if got := readCallRow(t, p, c.Delivery); got.conversation != bus.ConversationAnswered || c.End != "" || c.Tokens != 10 {
		t.Errorf("question %+v, call %+v", got, c)
	}

	if args := strings.Join(f.args, " "); !strings.Contains(args, "--disallowedTools Agent,Edit,Write,NotebookEdit") ||
		!slices.Contains(f.args, expert.Schema()) || f.got.Caller != architectCaller.Session {
		t.Errorf("session %+v args %v", f.got, f.args)
	}

	events := askEvents(t, p)
	if len(events) != 1 {
		t.Fatalf("events %+v", events)
	}

	var payload map[string]any

	noErr(t, json.Unmarshal(events[0].Payload, &payload))

	if e := events[0]; e.Actor != "architect" || e.Item != 3 || e.Step != 9 || e.Session != f.got.Name || payload["question"] != nil ||
		payload["answer"] != nil || payload["delivery"] != float64(c.Delivery) {
		t.Errorf("event %+v payload %v", e, payload)
	}
}

func TestAskTimeoutSettlesWithEnd(t *testing.T) {
	t.Parallel()

	spent := `{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":900,"output_tokens":200}}}` + "\n"

	for end, c := range map[string]struct {
		log     string
		timeout time.Duration
	}{
		expert.EndTimeout: {timeout: 50 * time.Millisecond},
		expert.EndTokens:  {log: spent, timeout: time.Minute},
	} {
		p := askingPatrol(t)
		p.cfg.Experts.Timeout = c.timeout
		call := &expert.Call{Agent: "sage", Caller: architectCaller, Question: "q"}

		noErr(t, p.askExpert(t.Context(), &askDetacher{log: c.log, hang: true}, call, time.Millisecond))

		if got := readCallRow(t, p, call.Delivery); got.conversation != bus.ConversationClosed || got.reason != end ||
			len(askEvents(t, p)) != 1 {
			t.Errorf("%s: question %+v", end, got)
		}
	}
}

func TestAskLaunchErrorSettles(t *testing.T) {
	t.Parallel()

	p := askingPatrol(t)
	failed := errors.New("no launch")
	c := &expert.Call{Agent: "sage", Caller: architectCaller, Question: "q"}

	if err := p.askExpert(t.Context(), &askDetacher{err: failed}, c, time.Millisecond); !errors.Is(err, failed) {
		t.Fatalf("error %v", err)
	}

	if got := readCallRow(t, p, c.Delivery); got.reason != expert.EndLaunch || len(askEvents(t, p)) != 0 {
		t.Errorf("question %+v, events %+v", got, askEvents(t, p))
	}
}

func TestAskGivesBrowserToAgentsHoldingIt(t *testing.T) {
	t.Parallel()

	p := askingPatrol(t)
	notes := filepath.Join(p.paths.Root, sandboxset.AgentDir("designer"))
	noErr(t, os.MkdirAll(notes, 0o755))
	noErr(t, os.WriteFile(filepath.Join(notes, "notes.md"), []byte("pins stay left\n"), 0o600))

	ask := func(agent string) *askDetacher {
		f := &askDetacher{log: answerLog(t, map[string]any{"result": expert.ResAnswer, "answer": "wait"})}
		noErr(t, p.askExpert(t.Context(), f, &expert.Call{Agent: agent, Question: "q"}, time.Millisecond))

		return f
	}

	seer := ask("designer")
	nano := seer.got.Name[strings.LastIndex(seer.got.Name, ":")+1:]
	dir := filepath.Join(p.paths.Root, sandboxset.RunDir("designer", "ask-"+nano))

	want, err := session.LaunchMCP(p.paths.Root, &session.LaunchSpec{Browser: seer.got.Name, BrowserDir: dir})
	noErr(t, err)

	if i := slices.Index(seer.args, "--mcp-config"); i < 0 || seer.args[i+1] != want[2] {
		t.Errorf("designer: want the browser server of %s started in %s: %v", seer.got.Name, dir, seer.args)
	}

	if info, serr := os.Stat(dir); serr != nil || !info.IsDir() || !strings.Contains(seer.prompt, "Shots dir: "+dir) ||
		!strings.Contains(seer.prompt, "pins stay left") {
		t.Errorf("designer: run dir %v, prompt %q", serr, seer.prompt)
	}

	plain := ask("sage")
	if slices.Contains(plain.args, "--mcp-config") || !slices.Contains(plain.args, "--strict-mcp-config") ||
		strings.Contains(plain.prompt, "Shots dir") {
		t.Errorf("sage: want strict MCP with no server: %v", plain.args)
	}

	if _, err := os.Stat(filepath.Join(p.paths.Root, sandboxset.AgentDir("sage"))); !os.IsNotExist(err) {
		t.Errorf("sage: want no run dir created: %v", err)
	}
}

func TestAskFilesIssues(t *testing.T) {
	t.Parallel()

	p, ctx := askingPatrol(t), t.Context()
	item, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "Plan it"})
	noErr(t, err)

	step, err := p.tracker.StartStep(ctx, item, tracker.StepGroom, tracker.RoleArchitect, tracker.Tier{})
	noErr(t, err)

	caller := expert.Caller{Session: fmt.Sprintf("item:%d:architect:%d", item, step.ID), Agent: "architect", Item: item, Step: step.ID}
	ask := func(answer map[string]any) *expert.Call {
		c := &expert.Call{Agent: "sage", Caller: caller, Question: "q"}
		noErr(t, p.askExpert(ctx, &askDetacher{log: answerLog(t, answer)}, c, time.Millisecond))

		return c
	}

	if c := ask(map[string]any{"result": expert.ResAnswer, "answer": "A"}); len(c.Filed) != 0 || len(c.Unfiled) != 0 {
		t.Errorf("no issues: %+v", c)
	}

	c := ask(map[string]any{"result": expert.ResAnswer, "answer": "A", "issues": []tracker.Aside{
		{Kind: "friction", Title: "Fix the hook", Body: "hook.go:1"}, {Kind: "nope", Title: "Refused", Body: "b"}}})
	if len(c.Filed) != 1 || len(c.Unfiled) != 1 || c.Answer == nil || !strings.Contains(c.Text(), fmt.Sprintf("#%d", c.Filed[0])) {
		t.Fatalf("call %+v", c)
	}

	got, err := p.tracker.Get(ctx, c.Filed[0])
	noErr(t, err)

	if got.Origin != tracker.OriginArea+"sage" || got.FiledBy != item || got.FiledStep != tracker.StepGroom ||
		got.Category != tracker.CategoryFriction {
		t.Errorf("filed %+v", got)
	}
}

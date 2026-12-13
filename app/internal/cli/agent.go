package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/areachat"
	"patrol/internal/issueflow"
	"patrol/internal/patrol"
	"patrol/internal/session"
	"patrol/internal/sock"
	"patrol/internal/tracker"
)

// AgentCmd is `patrol agent`.
type AgentCmd struct {
	Chat AgentChat `cmd:"" help:"opens an interactive chat with AGENT, whose area runs wait until it closes; the user's (refused in a session)"`
	Act  AgentAct  `cmd:"" write:"" help:"inside an agent chat: patrol carries out the typed answer in -f FILE at once, as it does a run's"`
}

// AgentAct is `agent act`.
type AgentAct struct {
	File string `short:"f" required:"" placeholder:"FILE" help:"the answer as JSON, a path from the current directory inside _work/"`
}

var errNotAgentChat = errors.New("agent act runs only inside an agent chat")

// Run sends the answer to the running patrol, which carries it out on the chat's run; a refusal exits with its text.
func (c *AgentAct) Run(k *Ctx) error {
	name := k.caller().session
	if _, ok := session.AgentChatOf(name); !ok {
		return exitError{errNotAgentChat, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	raw, err := (&Message{File: c.File}).required(a.Paths.Work)
	if err != nil {
		return err
	}

	reply, err := k.act(k.Context, &patrol.ActRequest{Session: name, Answer: json.RawMessage(raw)})
	if err != nil {
		return err
	}

	return printActed(&reply)
}

// printActed prints what patrol did with an answer; an answer it took in no part is a usage error with the refusal.
func printActed(r *patrol.ActReply) error {
	if !r.Taken {
		return exitError{errors.New(r.Refused), exitUsage}
	}

	o := &r.Outcome
	fmt.Printf("carried out on chat run #%d: issues %v, asks %v, instructions %v, sent %v, actions %v\n", r.Run, o.Issues,
		o.Asks, o.Instructions, o.Sent, o.Actions)

	if r.Refused != "" {
		fmt.Println(r.Refused)
	}

	return nil
}

// act sends req to the running patrol's executor over the act socket, or the test's own.
func (k *Ctx) act(ctx context.Context, req *patrol.ActRequest) (patrol.ActReply, error) {
	if k.acts != nil {
		return k.acts(ctx, req)
	}

	var reply patrol.ActReply

	path, err := patrol.ActSocket()
	if err != nil {
		return reply, err
	}

	conn, err := sock.Dial(ctx, path)
	if err != nil {
		return reply, fmt.Errorf("%w: %w", ErrNotRunning, err)
	}

	defer func() { _ = conn.Close() }()

	if err = json.NewEncoder(conn).Encode(req); err != nil {
		return reply, fmt.Errorf("agent act: %w", err)
	}

	if err = json.NewDecoder(conn).Decode(&reply); err != nil {
		return reply, fmt.Errorf("agent act: %w", err)
	}

	return reply, nil
}

// AgentChat is `agent chat`.
type AgentChat struct {
	Name string `arg:"" help:"the agent, a file in .claude/agents with a model in the registry"`
}

// Run hands patrol the chat to open; only the user's own terminal may.
func (c *AgentChat) Run(k *Ctx) error {
	if os.Getenv(session.Env) != "" {
		msg := "only the user opens a chat with an agent: the page, or agent chat in your own terminal"

		return exitError{errors.New(msg), exitUsage}
	}

	if !name.MatchString(c.Name) {
		return bad("agent", c.Name)
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if err = areachat.CheckAgentChat(a.Sessions.Models(), a.Paths.Root, c.Name); err != nil {
		return exitError{err, exitUsage}
	}

	return patrol.Send("agent-chat " + c.Name)
}

const typedCloseMsg = "an agent chat closes with its typed answer in -f FILE: a JSON object with `result` and `report`"

// agentChatHandover closes the chat with its answer: a worktree chat's text becomes the run's report, any other
// agent chat's typed answer goes to the executor as the close. It returns the call that closes the chat.
func agentChatHandover(ctx context.Context, k *Ctx, a *app.App, s *session.Session, agent, text string) (func() error, error) {
	runs := &area.Runs{DB: a.DB, Now: time.Now}

	run, err := openChatRun(ctx, runs, agent)
	if err != nil {
		return nil, err
	}

	answer, report := []byte(nil), text
	if !patrol.TreeChat(a.Paths.Repos, &run) {
		if answer, report, err = typedReport(text); err != nil {
			return nil, err
		}
	}

	result, question := splitChatQuestion(report)

	if cerr := checkSketchResult(a, &run, result); cerr != nil {
		return nil, cerr
	}

	if cerr := checkChatQuestion(agent, &run, question); cerr != nil {
		return nil, cerr
	}

	if cerr := closeRun(ctx, k, runs, s, &run, answer, result); cerr != nil {
		return nil, cerr
	}

	record := recordAgentChatResult
	if answer == nil {
		record = recordChatResult
	}

	if rerr := record(ctx, a, s, agent, &run, result); rerr != nil {
		return nil, rerr
	}

	if nerr := sendChatNextRun(ctx, runs, s, agent, nextRunOf(result)); nerr != nil {
		return nil, nerr
	}

	if question != "" {
		if qerr := fileChatQuestion(ctx, runs, agent, &run, question); qerr != nil {
			return nil, qerr
		}
	}

	fmt.Println("saved: patrol closes this chat in a few seconds")

	return func() error { return session.StopLater(s.Name, s.StartedAt, a.Sessions.CloseDelay()) }, nil
}

// typedReport is the typed answer text with its report cut to the result before its `Question:` section, and that report.
func typedReport(text string) (answer []byte, report string, err error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &fields) != nil || json.Unmarshal(fields["report"], &report) != nil {
		return nil, "", exitError{errors.New(typedCloseMsg), exitUsage}
	}

	result, _ := splitChatQuestion(report)

	if fields["report"], err = json.Marshal(result); err != nil {
		return nil, "", fmt.Errorf("answer: %w", err)
	}

	if answer, err = json.Marshal(fields); err != nil {
		return nil, "", fmt.Errorf("answer: %w", err)
	}

	return answer, report, nil
}

// closeRun has the executor carry out a typed answer as the chat's close, or stores a worktree chat's result as its report.
func closeRun(ctx context.Context, k *Ctx, runs *area.Runs, s *session.Session, run *area.Run, answer []byte, result string) error {
	if answer == nil {
		return runs.SetReport(ctx, run.ID, result)
	}

	reply, err := k.act(ctx, &patrol.ActRequest{Session: s.Name, Close: true, Answer: answer})
	if err != nil {
		return err
	}

	return printActed(&reply)
}

const sketchFormat = "a sketch result is the issue's title on the first line, then a `Done when:` section and the " +
	"designer's two-line report; the chat stays open"

const issueSketchFormat = "an issue sketch's result is the designer's two-line report; the chat stays open"

const worktreeChatFormat = "a worktree chat's result is the issue's title on the first line, then a `Done when:` section " +
	"and your two-line report; the chat stays open"

// checkSketchResult refuses a result a sketch or worktree chat run cannot file: an issue's mockup report, or a new issue.
func checkSketchResult(a *app.App, run *area.Run, text string) error {
	format := sketchFormat

	switch {
	case run.Area == tracker.RoleCoder && run.Item == 0:
		format = worktreeChatFormat
	case run.Area != "designer":
		return nil
	case run.Item != 0:
		if strings.TrimSpace(text) == "" {
			return exitError{errors.New(issueSketchFormat), exitUsage}
		}

		return nil
	}

	if _, err := os.Stat(issueflow.SketchDir(a.Paths.Work, run.ID)); err != nil {
		return nil //nolint:nilerr // a chat with no sketch files nothing
	}

	if _, _, ok := issueflow.ParseSketch(text); !ok {
		return exitError{errors.New(format), exitUsage}
	}

	return nil
}

// openChatRun is the open chat run of agent.
func openChatRun(ctx context.Context, runs *area.Runs, agent string) (area.Run, error) {
	open, err := runs.Open(ctx)
	if err != nil {
		return area.Run{}, err
	}

	i := slices.IndexFunc(open, func(r area.Run) bool { return r.Area == agent && r.Kind == area.KindChat })
	if i < 0 {
		return area.Run{}, exitError{fmt.Errorf("%s has no chat run open", agent), exitUsage}
	}

	return open[i], nil
}

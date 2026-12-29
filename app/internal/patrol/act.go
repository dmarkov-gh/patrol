package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/areaout"
	"patrol/internal/arearun"
	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/issueflow"
	"patrol/internal/leader"
	"patrol/internal/roles"
	"patrol/internal/session"
	"patrol/internal/sock"
	"patrol/internal/tasks"
)

// ActVia is the path an answer reaches the executor by.
type ActVia string

const (
	viaRun   ActVia = "run"   // a headless run's output
	viaAct   ActVia = "act"   // `agent act` in a chat
	viaClose ActVia = "close" // a chat's close: `chat done` or its hand-in
)

// actWait bounds one act request on the socket, its carrying out included.
const actWait = 2 * time.Minute

// ActRequest is one answer of the agent chat Session; Close ends the chat with it.
type ActRequest struct {
	Session string          `json:"session"`
	Close   bool            `json:"close,omitempty"`
	Answer  json.RawMessage `json:"answer"`
}

// ActReply is what the executor did with an ActRequest: Taken when it carried the answer out, Refused the refusal
// text of what it did not.
type ActReply struct {
	Run     int64        `json:"run,omitempty"`
	Taken   bool         `json:"taken,omitempty"`
	Outcome area.Outcome `json:"outcome"`
	Refused string       `json:"refused,omitempty"`
}

var (
	errActSession = errors.New("only a plain agent chat acts: not a worktree or repos chat, nor any other session")
	errNoChatRun  = errors.New("no chat run open")
)

// Execute checks out against its agent's answer schema and carries it out, the same for a run, a chat's act and its
// close; a run's messages, deep request and refusal message follow, a chat's `replies` mark its session's messages.
func (p *Patrol) Execute(ctx context.Context, run *area.Run, out *area.Output, via ActVia) area.Outcome {
	checked, err := p.checkAnswer(run.Area, out)
	run.Output, run.Result = checked, out.Result

	var o area.Outcome

	if err != nil {
		run.Output = *out
		o.Errors = []string{err.Error()}
	} else {
		o = p.carryOut(ctx, run)
	}

	if via != viaRun {
		if err == nil {
			p.answerChat(ctx, run, &o)
		}

		return o
	}

	run.Outcome = o

	if err == nil {
		p.areaMessages().HoldNeedsYou(ctx, run)
		p.areaMessages().AnswerMessages(ctx, run)
		p.areaMessages().AnswerDeep(ctx, run)
	}

	p.areaMessages().ReadMessages(ctx, run)
	p.areaRunner().TellRefused(ctx, run)

	return run.Outcome
}

// carryOut applies an answer; a message run of an agent that is no leader and lacks the message_files output files only
// the items of its own plans.
func (p *Patrol) carryOut(ctx context.Context, run *area.Run) area.Outcome {
	var o area.Outcome

	p.areaFiler().ApplySubscriptions(ctx, run, &o)
	p.areaFiler().CloseChecks(ctx, run, &o)
	p.areaFiler().ApplySends(ctx, run, &o)
	p.areaRunner().QueueAskedDeeps(ctx, run, &o)
	p.applyTriage(ctx, run, &o)
	p.areaFiler().FileSettings(ctx, run, &o)
	p.fileRechecked(ctx, run, &o)
	p.fileClasses(ctx, run, &o)

	if leader.IsLeader(run.Area) {
		p.leaderActions(ctx, run, &o)
	} else if run.Kind == area.KindMessage && !p.hasOutput(run.Area, features.OutputMessageFiles) {
		p.areaFiler().FilePlanned(ctx, run, &o)
		p.areaFiler().FileAsks(ctx, run, &o)

		return o
	}

	p.areaFiler().FileOutput(ctx, run, &o)
	p.areaFiler().FileAsks(ctx, run, &o)
	p.areaFiler().MarkLanded(ctx, run, &o)

	if run.Kind == area.KindDeep && run.Area == leader.Foreman {
		if err := p.tracker.ReadMREdits(ctx, run.Started, mrEdits); err != nil {
			o.Errors = append(o.Errors, err.Error())
		}

		if run.Daily {
			if err := p.areaFiler().MarkDebriefs(ctx, run.Started); err != nil {
				o.Errors = append(o.Errors, err.Error())
			}
		}
	}

	return o
}

// applyTriage records the steward's decisions on the new issues its run was handed and its levels of groomed ones; an
// issue handed over and left out gets a lost triage.
func (p *Patrol) applyTriage(ctx context.Context, run *area.Run, o *area.Outcome) {
	if run.Area != leader.Steward || p.runner == nil {
		return
	}

	taken, err := p.areaRuns().Taken(ctx, run.ID)
	if err != nil {
		o.Errors = append(o.Errors, err.Error())

		return
	}

	a := issueflow.TriageAnswer{Decisions: run.Output.Triage, Levels: run.Output.Levels}

	for i := range taken {
		if id, ok := bus.TriageItem(taken[i].Body); ok {
			a.Delivered = append(a.Delivered, id)
		}
	}

	if len(a.Decisions)+len(a.Levels)+len(a.Delivered) == 0 {
		return
	}

	done, err := p.runner.ApplyTriage(ctx, &a)
	o.Actions = append(o.Actions, done...)

	if err != nil {
		o.Errors = append(o.Errors, "triage: "+err.Error())
	}
}

// answerOutputs are the answer blocks of agent as its area row bounds them; an agent without the area role answers
// only with those that need no area run of its own.
func (p *Patrol) answerOutputs(agent string) []string {
	own, _ := p.cfg.Areas.Get(agent)

	return boundOutputs(p.Roles(), agent, &own, len(p.proposableIDs(agent)) > 0)
}

func boundOutputs(tb *roles.Table, agent string, own *area.Area, mayPropose bool) []string {
	outputs := tb.OutputsOf(agent)
	if outputs == nil {
		outputs = []string{features.OutputIssues, features.OutputInstructions, features.OutputMessages}
	}

	return own.BoundOutputs(outputs, mayPropose)
}

// answerSchema is the JSON schema of agent's answer, the same for its runs and its chat.
func (p *Patrol) answerSchema(agent string) string {
	own, _ := p.cfg.Areas.Get(agent)

	return areaSchema(p.Roles(), agent, &own, p.levels().Names(), p.proposableIDs(agent))
}

// checkAnswer is out as agent's schema takes it; a field the schema refuses is the error.
func (p *Patrol) checkAnswer(agent string, out *area.Output) (area.Output, error) {
	raw, err := json.Marshal(out)
	if err != nil {
		return *out, fmt.Errorf("%w: %w", area.ErrAnswer, err)
	}

	return area.Check(agent, p.answerOutputs(agent), p.proposableIDs(agent), raw, p.levels().Names()...)
}

// ChatSchema is the answer schema of agent's open plain chat; "" for a worktree or repos chat, or none open.
func (p *Patrol) ChatSchema(ctx context.Context, agent string) string {
	run, err := p.openChatRun(ctx, agent)
	if err != nil || p.treeChat(run) {
		return ""
	}

	return p.answerSchema(agent)
}

// openChatRun is the open chat run of agent.
func (p *Patrol) openChatRun(ctx context.Context, agent string) (*area.Run, error) {
	open, err := p.areaRuns().Open(ctx)
	if err != nil {
		return nil, err
	}

	i := slices.IndexFunc(open, func(r area.Run) bool { return r.Area == agent && r.Kind == area.KindChat })
	if i < 0 {
		return nil, fmt.Errorf("%w: %s", errNoChatRun, agent)
	}

	return &open[i], nil
}

// openAreaRun is the open area run id.
func (p *Patrol) openAreaRun(ctx context.Context, id int64) (*area.Run, error) {
	open, err := p.areaRuns().Open(ctx)
	if err != nil {
		return nil, err
	}

	i := slices.IndexFunc(open, func(r area.Run) bool { return r.ID == id })
	if i < 0 {
		return nil, fmt.Errorf("area run %d: %w", id, area.ErrNoOpenRun)
	}

	return &open[i], nil
}

func (p *Patrol) treeChat(run *area.Run) bool { return TreeChat(p.paths.Repos, run) }

// TreeChat says the chat run is the coder's worktree chat, or its repos chat on worktrees under repos.
func TreeChat(repos string, run *area.Run) bool {
	return strings.HasPrefix(strings.TrimSpace(run.Sketch), "--worktree") || len(tasks.ParseChatTrees(repos, run.Sketch)) > 0
}

// answerChat ends the `#ID` messages of the chat's session its replies name.
func (p *Patrol) answerChat(ctx context.Context, run *area.Run, o *area.Outcome) {
	if run.Session == "" || len(run.Output.Replies) == 0 {
		return
	}

	route := func(to string) (string, error) {
		isArea, _, err := p.areaFiler().Recipient(ctx, to)
		if err != nil || isArea {
			return bus.ChannelRun, err
		}

		if s, serr := p.sessions.Get(ctx, to); serr == nil && s != nil {
			return bus.ChannelSession, nil
		}

		return "", fmt.Errorf("%w: %s", areaout.ErrUnknownTarget, to)
	}

	for _, err := range p.areaRuns().AnswerSession(ctx, run.Session, &run.Output, route) {
		o.Errors = append(o.Errors, err.Error())
	}
}

// Act carries out one answer of an agent chat on its open chat run, one at a time and never while that run settles,
// and stores it on the run before it replies; a refused answer is carried out in no part.
func (p *Patrol) Act(ctx context.Context, req *ActRequest) ActReply {
	agent, ok := session.AgentChatOf(req.Session)
	if !ok {
		return ActReply{Refused: arearun.RefusedText(0, []string{errActSession.Error()})}
	}

	p.actMu.Lock()
	defer p.actMu.Unlock()

	run, err := p.openChatRun(ctx, agent)

	switch {
	case err != nil:
		return ActReply{Refused: arearun.RefusedText(0, []string{err.Error()})}
	case p.treeChat(run):
		return ActReply{Run: run.ID, Refused: arearun.RefusedText(run.ID, []string{errActSession.Error()})}
	}

	out, err := area.Check(agent, p.answerOutputs(agent), p.proposableIDs(agent), req.Answer, p.levels().Names()...)
	if err != nil {
		return ActReply{Run: run.ID, Refused: arearun.RefusedText(run.ID, []string{err.Error()})}
	}

	via := viaAct
	if req.Close {
		via = viaClose
	}

	o := p.Execute(ctx, run, &out, via)

	if !req.Close {
		out.Result, out.Report = "", ""
	}

	if err = p.areaRuns().Accumulate(ctx, run.ID, &out, &o); err != nil {
		o.Errors = append(o.Errors, err.Error())
	}

	reply := ActReply{Run: run.ID, Taken: true, Outcome: o}
	if len(o.Errors) > 0 {
		reply.Refused = arearun.RefusedText(run.ID, o.Errors)
	}

	return reply
}

// ServeAgentActs carries out each agent chat's answer the act socket brings, one connection at a time, until ctx ends.
func (p *Patrol) ServeAgentActs(ctx context.Context) error {
	path, err := ActSocket()
	if err != nil {
		return err
	}

	l, err := sock.Listen(ctx, path)
	if err != nil {
		return fmt.Errorf("act socket: %w", err)
	}

	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()

	for {
		conn, aerr := l.Accept()
		if aerr != nil {
			if ctx.Err() != nil {
				return nil
			}

			return fmt.Errorf("act socket: %w", aerr)
		}

		p.serveAct(ctx, conn)
	}
}

func (p *Patrol) serveAct(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(actWait))

	var (
		req   ActRequest
		reply ActReply
	)

	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		reply.Refused = arearun.RefusedText(0, []string{"bad request: " + err.Error()})
	} else {
		reply = p.Act(ctx, &req)
	}

	if err := json.NewEncoder(conn).Encode(reply); err != nil {
		fmt.Fprintln(p.log, "patrol: agent act:", err)
	}
}

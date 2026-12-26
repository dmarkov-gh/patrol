package patrol

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/claude"
	"patrol/internal/cmux"
	"patrol/internal/expert"
	"patrol/internal/instruction"
	"patrol/internal/journal"
	"patrol/internal/roles"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

var errRepo = errors.New("repo must be a path under the repos dir")

// askNotesAdvice is what an expert reads of a notes.md over the limit.
const askNotesAdvice = "Read the whole file when the question needs what is left out.\n"

// Experts are the registry agents with the expert role.
func (p *Patrol) Experts() []string {
	var out []string

	all := agents.All()
	for i := range all {
		if slices.Contains(all[i].Roles, agents.RoleExpert) {
			out = append(out, all[i].Name)
		}
	}

	return out
}

// Ask has agent answer question for the caller and records the call; repo adds local/experts/AGENT/REPO.md.
func (p *Patrol) Ask(ctx context.Context, caller *expert.Caller, agent, repo, question string) (*expert.Call, error) {
	if err := caller.Check(agent, p.Experts()); err != nil {
		return nil, err
	}

	if a, ok := p.cfg.Areas.Get(agent); ok {
		if err := scopeOf(&a, repo); err != nil {
			return nil, err
		}
	}

	if _, err := os.Stat(filepath.Join(p.paths.Root, ".claude", "agents", agent+".md")); err != nil {
		return nil, fmt.Errorf("%w: %s has no agent file: %w", expert.ErrAgent, agent, err)
	}

	profile := p.agentProfile(agent)
	if p.sessions != nil {
		profile = cmp.Or(p.sessions.ProfileOf(ctx, caller.Session), profile)
	}

	if until, rejected := p.limitRejected(ctx, profile); rejected {
		return nil, fmt.Errorf("%w until %s: the %s account takes no session", usage.ErrLimited, until.Format("15:04"), profile)
	}

	c := &expert.Call{Agent: agent, Caller: *caller, Repo: repo, Question: question}

	return c, p.askExpert(ctx, p.sessions, c, session.HeadlessPoll)
}

// askExpert launches c's agent through d within the experts bounds, settles its question row, files the answer's issues
// and records the call, an unanswered one too.
func (p *Patrol) askExpert(ctx context.Context, d session.Detacher, c *expert.Call, poll time.Duration) error {
	notes, err := p.expertNotes(c.Agent, c.Repo)
	if err != nil {
		return err
	}

	block, err := p.expertInstructions(ctx, c.Agent, c.Repo)
	if err != nil {
		return err
	}

	prompt := expert.Prompt(&c.Caller, p.areaBrief().AgentNotes(c.Agent, askNotesAdvice), notes, block, c.Question)
	start := time.Now()
	name := fmt.Sprintf("%s:%s:%d", expert.SessionPrefix, c.Agent, start.UnixNano())
	log := p.paths.RunPath("asks", fmt.Sprintf("%s-%d.jsonl", c.Agent, start.UnixNano()))

	timeout := p.cfg.Experts.Timeout

	browser, dir := "", ""
	if session.AgentBrowser(p.paths.Root, c.Agent) {
		browser = name
		dir = filepath.Join(p.paths.Root, sandboxset.RunDir(c.Agent, fmt.Sprintf("ask-%d", start.UnixNano())))

		if err = os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("ask run dir: %w", err)
		}

		prompt += "\n\nShots dir: " + dir

		pages, waited, release := p.landedPages(ctx, c.Caller.Item)
		defer release()

		if pages != "" {
			prompt += "\n" + pages
		}

		timeout -= waited
	}

	workspace := ""
	if browser != "" {
		workspace, _ = cmux.BrowserWorkspace(ctx) // cmux reports the failure; the ask runs without the workspace
	}

	// A call runs on its caller's profile; one without a caller session routes by its area.
	out, err := p.runAsk(ctx, d, &headlessAsk{agent: c.Agent, name: name, prompt: prompt, schema: expert.Schema(), log: log,
		caller: c.Caller.Session, profile: p.sessions.ProfileOf(ctx, c.Caller.Session), browser: browser, browserDir: dir,
		workspace: workspace, timeout: timeout, poll: poll, opened: func() error {
			id, oerr := p.openCall(ctx, c, name)
			if oerr != nil {
				return fmt.Errorf("ask question: %w", oerr)
			}

			c.Delivery = id

			return nil
		}})
	// What follows records a call that ran, whether or not its caller still waits.
	ctx = context.WithoutCancel(ctx)

	if err != nil {
		if out.End != session.EndLaunch {
			return err
		}

		c.End = out.End

		return errors.Join(err, p.settleCall(ctx, c))
	}

	if lerr := dropLogImages(log); lerr != nil {
		p.board.Errorf(ctx, "ask-log", "  ask %s: %v", c.Agent, lerr)
	}

	c.Fill(out.End, out.Tokens, out.Model, out.Result, max(1, int(time.Since(start).Round(time.Minute)/time.Minute)))
	serr := p.settleCall(ctx, c)
	p.fileAskIssues(ctx, c)

	_, rerr := journal.Record(ctx, p.db, c.Event(name))

	return errors.Join(serr, rerr)
}

// HeadlessAnswer is agent's answer to prompt by schema from one headless run within the experts bounds, with no tool but
// that answer; with no answer, end says why.
func (p *Patrol) HeadlessAnswer(ctx context.Context, agent, prompt, schema string) (answer json.RawMessage, end string,
	err error,
) {
	return p.headlessAnswer(ctx, p.sessions, &headlessAsk{agent: agent, prompt: prompt, schema: schema, poll: session.HeadlessPoll})
}

// headlessAnswer runs r, of which the caller sets the agent, the prompt, the schema and the poll, through d.
func (p *Patrol) headlessAnswer(ctx context.Context, d session.Detacher, r *headlessAsk) (answer json.RawMessage, end string,
	err error,
) {
	r.profile = p.agentProfile(r.agent)
	if until, rejected := p.limitRejected(ctx, r.profile); rejected {
		return nil, "", fmt.Errorf("%w until %s: the %s account takes no session", usage.ErrLimited, until.Format("15:04"), r.profile)
	}

	now := time.Now().UnixNano()
	r.name = fmt.Sprintf("%s:%s:%d", expert.SessionPrefix, r.agent, now)
	r.log = p.paths.RunPath("asks", fmt.Sprintf("%s-%d.jsonl", r.agent, now))
	r.timeout, r.bare = p.cfg.Experts.Timeout, true

	out, err := p.runAsk(ctx, d, r)
	if err != nil {
		return nil, "", err
	}

	if out.Result != nil {
		answer = out.Result.Structured
	}

	return answer, cmp.Or(out.End, expert.EndNoAnswer), nil
}

// headlessAsk is one headless run of an agent within the experts bounds; judge narrows it to an approver's of the deputy,
// bare to one that reads its prompt alone.
type headlessAsk struct {
	agent, name, prompt, schema, log string
	caller, profile                  string // the calling session, and the profile the run takes
	browser, browserDir, workspace   string
	timeout, poll                    time.Duration
	judge, bare                      bool
	opened                           func() error
}

func (p *Patrol) runAsk(ctx context.Context, d session.Detacher, r *headlessAsk) (session.Outcome, error) {
	model := p.sessions.Models().AgentProfile(r.agent).Model
	if r.judge || r.bare {
		model.MCP = nil
	}

	set, err := p.sessions.Resolve(&session.LaunchSpec{Role: r.agent, Kind: roles.Ask, Name: r.name, Servers: model.MCP,
		Browser: r.browser, BrowserDir: r.browserDir, BrowserWorkspace: r.workspace, Judge: r.judge})
	if err != nil {
		return session.Outcome{}, fmt.Errorf("ask settings: %w", err)
	}

	args := claude.Launch(p.sessions.Roles(), r.agent, claude.Headless, &claude.Params{Cause: roles.Ask, Model: model.Model,
		Effort: model.Effort, Name: r.name, Schema: r.schema, Settings: set.Settings, MCP: set.MCP, Browser: r.browser != "", Stream: true})
	if r.judge {
		args = judgeArgs(args)
	}

	if r.bare {
		args = claude.Only(claude.Narrow(args, "Read"), "StructuredOutput")
	}

	return session.RunHeadless(ctx, d, &session.Session{Name: r.name, Kind: session.KindStep, Cwd: p.paths.Root, Caller: r.caller,
		Profile: r.profile}, args, r.prompt, r.log, session.Bounds{Timeout: r.timeout, Poll: r.poll, Tokens: p.cfg.Experts.Tokens}, r.opened)
}

func dropLogImages(log string) error {
	data, err := os.ReadFile(log)
	if err != nil {
		return fmt.Errorf("call log: %w", err)
	}

	if err = os.WriteFile(log, claude.DropImages(data), 0o600); err != nil { //nolint:gosec // askExpert builds the path
		return fmt.Errorf("call log: %w", err)
	}

	return nil
}

// fileAskIssues files the issues of c's answer for triage; a refused one is reported and kept on c.
func (p *Patrol) fileAskIssues(ctx context.Context, c *expert.Call) {
	if c.Answer == nil || len(c.Answer.Issues) == 0 {
		return
	}

	var by int64

	step := ""

	if c.Caller.Step != 0 {
		by = c.Caller.Item

		steps, err := p.tracker.AllSteps(ctx, by)
		if err != nil {
			p.board.Errorf(ctx, "ask-issue", "  ask %s: steps of #%d: %v", c.Agent, by, err)
		}

		if i := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == c.Caller.Step }); i >= 0 {
			step = steps[i].Step
		}
	}

	for _, a := range c.Answer.Issues {
		id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.Category(a.Kind), Origin: tracker.OriginArea + c.Agent,
			Title: a.Title, Body: a.Body, FiledBy: by, FiledStep: step})
		if err != nil {
			p.board.Errorf(ctx, "ask-issue", "  ask %s: issue %q: %v", c.Agent, a.Title, err)
			c.Unfiled = append(c.Unfiled, fmt.Sprintf("%s: %v", a.Title, err))

			continue
		}

		c.Filed = append(c.Filed, id)
	}
}

// expertInstructions is the block of every target the expert reads, read-only: an expert neither proposes nor asks one off.
func (p *Patrol) expertInstructions(ctx context.Context, agent, repo string) (string, error) {
	if p.instructions == nil {
		return "", nil
	}

	r := &instruction.Reader{Agent: agent, AnyPlace: true}
	if repo != "" {
		r.Repos = []string{repo}
	}

	list, over, err := p.instructions.For(ctx, r)
	if err != nil {
		return "", fmt.Errorf("instructions of %s: %w", agent, err)
	}

	return instruction.Block(list, instruction.WayRead) + instruction.Over(over), nil
}

// callMember is the member that asked c.
func callMember(c *expert.Call) string {
	return cmp.Or(journal.Member(cmp.Or(c.Caller.Session, "user")), bus.SubscriberPatrol)
}

// openCall writes c's question row, delivered at once: nothing reads the call channel.
func (p *Patrol) openCall(ctx context.Context, c *expert.Call, name string) (int64, error) {
	return bus.Insert(ctx, p.db, &bus.Row{At: time.Now().Unix(), Channel: bus.ChannelCall, Kind: bus.KindQuestion,
		Transport: bus.TransportDelivered, Sender: callMember(c), Recipient: c.Agent,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: c.Question, Free: true}}, Expects: bus.ExpectsAnswer,
		Item: c.Caller.Item, Task: c.Caller.Task, Ref: name})
}

// settleCall answers c's question row with the reply, or closes it with c.End.
func (p *Patrol) settleCall(ctx context.Context, c *expert.Call) error {
	now := time.Now().Unix()

	return store.Tx(ctx, p.db, func(ctx context.Context, tx *sql.Tx) error {
		if c.Answer == nil {
			_, err := bus.Close(ctx, tx, c.Delivery, c.End, bus.SubscriberPatrol, now)

			return err
		}

		_, err := bus.Reply(ctx, tx, &bus.ReplyRow{At: now, Channel: bus.ChannelCall, From: c.Agent, To: callMember(c),
			Body: c.Answer.Answer, Payload: string(journal.JSON(c.Answer)), Transport: bus.TransportRead, ReplyTo: c.Delivery,
			Item: c.Caller.Item, Task: c.Caller.Task})
		if err != nil {
			return err
		}

		_, err = bus.AnswerQuestion(ctx, tx, c.Delivery, now)

		return err
	})
}

// scopeOf refuses a --repo the agent's scope does not take, or its lack where the scope needs one.
func scopeOf(a *area.Area, repo string) error {
	switch {
	case a.Scope == area.ScopePatrol && repo != "":
		return fmt.Errorf("%w: %s knows this repo only; drop --repo", expert.ErrScope, a.Agent)
	case a.Scope == area.ScopeRepos && repo == "":
		return fmt.Errorf("%w: %s knows the repos under REPOS; name one with --repo", expert.ErrScope, a.Agent)
	}

	return nil
}

func (p *Patrol) expertNotes(agent, repo string) (string, error) {
	if repo == "" {
		return "", nil
	}

	if !filepath.IsLocal(repo) {
		return "", fmt.Errorf("%w: %s", errRepo, repo)
	}

	b, err := os.ReadFile(filepath.Join(p.paths.Local, "experts", agent, repo+".md"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("expert notes: %w", err)
	}

	return string(b), nil
}

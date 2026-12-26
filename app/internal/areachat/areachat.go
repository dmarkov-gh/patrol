// Package areachat opens and settles the chats of the area agents and of a task's worktrees and repos, and the designer's sketches.
package areachat

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/dashboard"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/usage"
	"patrol/internal/web"
)

const (
	agentDesigner = "designer"
	patrolName    = "patrol"
)

const (
	causeDirMode  = 0o755
	causeFileMode = 0o600
)

// Host is what the chats read of patrol.
type Host interface {
	Paths() *paths.Paths
	Runner() *issueflow.Runner
	Tasks() *tasks.Tasks
	Sessions() *session.Sessions
	Previews() *preview.Host
	Tracker() *tracker.Store
	Board() *dashboard.Keeper
	Runs() *area.Runs
	RunsOn(db *sql.DB) *area.Runs
	ReadDB() *sql.DB
	DB() *sql.DB
	Profile(agent string) string
	LimitRejected(ctx context.Context, profile string) (time.Time, bool)
	ChatBrief(ctx context.Context, agent string, run int64) (brief string, ok bool, err error)
	DevPreview() func(ctx context.Context, lane string) (string, error)
}

// Chats opens and settles chats.
type Chats struct{ h Host }

// New is a Chats over h.
func New(h Host) *Chats { return &Chats{h: h} }

// ErrAgentChat is a chat with an agent that cannot open.
var ErrAgentChat = errors.New("no agent chat")

// CheckAgentChat is nil for an agent with roles and a model in the registry and a file in root's .claude/agents; the
// planner talks in a research chat.
func CheckAgentChat(models *session.Models, root, agent string) error {
	if slices.Contains(agents.Of(agent).Roles, agents.RolePlanner) {
		return fmt.Errorf("%w: %s is the task's planner; talk to it in the task's research chat (the page's Research chat)",
			ErrAgentChat, agent)
	}

	p := models.AgentProfile(agent)
	if p.Model.Model == "" || len(agents.Of(agent).Roles) == 0 || !strings.HasPrefix(p.Prompt, ".claude/agents/") {
		return fmt.Errorf("%w: %q is no agent of the registry", ErrAgentChat, agent)
	}

	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p.Prompt))); err != nil {
		return fmt.Errorf("%w: %s has no file in .claude/agents", ErrAgentChat, agent)
	}

	return nil
}

// OpenAgentChat opens the chat with agent on the model t picks (a new conversation if fresh) and holds its area behind its run.
func (c *Chats) OpenAgentChat(ctx context.Context, agent, cause string, sketch bool, t tracker.Tier, fresh bool) error {
	mdl, err := c.chatModel(agent, t)
	if err != nil {
		return err
	}

	if cerr := c.checkChatOpens(ctx, agent); cerr != nil {
		return cerr
	}

	if cerr := c.checkSketch(agent, sketch); cerr != nil {
		return cerr
	}

	var start sketchStarter
	if sketch {
		start = c.startSketch
	}

	return c.openChat(ctx, agent, cause, 0, mdl, start, session.AgentBrowser(c.h.Paths().Root, agent), fresh)
}

// OpenWorktreeChat opens the coder's chat on the model t picks in a new conversation, on a new worktree at HEAD on
// branch, a generated one when empty; browser gives it the browser MCP.
func (c *Chats) OpenWorktreeChat(ctx context.Context, branch string, t tracker.Tier, browser bool) error {
	mdl, err := c.chatModel(tracker.RoleCoder, t)
	if err != nil {
		return err
	}

	if cerr := c.checkChatOpens(ctx, tracker.RoleCoder); cerr != nil {
		return cerr
	}

	if c.h.Runner() == nil {
		return fmt.Errorf("%w: a worktree chat needs the runner", ErrAgentChat)
	}

	if branch != "" {
		if cerr := c.h.Runner().CheckChatBranch(ctx, branch); cerr != nil {
			return cerr
		}
	}

	return c.openChat(ctx, tracker.RoleCoder, "", 0, mdl, func(ctx context.Context, run int64) (string, session.ChatScope, error) {
		wt, aerr := c.h.Runner().AddSketch(ctx, run, branch)
		if aerr != nil {
			return "", session.ChatScope{}, aerr
		}

		rel, rerr := filepath.Rel(c.h.Paths().Root, wt)
		if rerr != nil {
			return "", session.ChatScope{}, fmt.Errorf("chat worktree: %w", rerr)
		}

		return " --worktree " + rel, session.ChatScope{Tree: wt}, nil
	}, browser, true)
}

// OpenReposChat opens the coder's chat on the model t picks in a new conversation, on a new worktree of each of repos
// on one branch, `chat-<run>` when empty; browser gives it the browser MCP.
func (c *Chats) OpenReposChat(ctx context.Context, repos []string, branch string, t tracker.Tier, browser bool) error {
	mdl, err := c.chatModel(tracker.RoleCoder, t)
	if err != nil {
		return err
	}

	if cerr := c.checkChatOpens(ctx, tracker.RoleCoder); cerr != nil {
		return cerr
	}

	if c.h.Tasks() == nil {
		return fmt.Errorf("%w: a repos chat needs the tasks", ErrAgentChat)
	}

	if branch != "" {
		if cerr := c.h.Tasks().CheckChatBranch(ctx, repos, branch); cerr != nil {
			return cerr
		}
	}

	return c.openChat(ctx, tracker.RoleCoder, "", 0, mdl, func(ctx context.Context, run int64) (string, session.ChatScope, error) {
		dirs, aerr := c.h.Tasks().AddChatWorktrees(ctx, repos, cmp.Or(branch, "chat-"+strconv.FormatInt(run, 10)))
		if aerr != nil {
			return "", session.ChatScope{}, aerr
		}

		return tasks.ChatTreesWords(dirs), session.ChatScope{Trees: dirs}, nil
	}, browser, true)
}

// OpenIssueSketch opens the designer's chat on the model t picks, on the lane of issue id, whose mockup is due, with its live page.
func (c *Chats) OpenIssueSketch(ctx context.Context, id int64, t tracker.Tier, fresh bool) error {
	mdl, err := c.chatModel(agentDesigner, t)
	if err != nil {
		return err
	}

	if cerr := c.checkChatOpens(ctx, agentDesigner); cerr != nil {
		return cerr
	}

	if cerr := c.checkSketch(agentDesigner, true); cerr != nil {
		return cerr
	}

	if cerr := c.h.Runner().CheckSketch(ctx, id); cerr != nil {
		return cerr
	}

	return c.openChat(ctx, agentDesigner, "", id, mdl, func(ctx context.Context, _ int64) (string, session.ChatScope, error) {
		return c.startIssueSketch(ctx, id)
	}, session.AgentBrowser(c.h.Paths().Root, agentDesigner), fresh)
}

// sketchStarter starts a sketch's page or worktree for the chat run; words are for the chat's brief, scope its writes.
type sketchStarter func(ctx context.Context, run int64) (words string, scope session.ChatScope, err error)

// LaunchAgentChat starts the chat session of the open chat run on the sketch start gives, if any, and returns its scope.
func (c *Chats) LaunchAgentChat(
	ctx context.Context, agent string, run int64, cause string, mdl session.Model, start sketchStarter, browser, fresh bool,
) (session.ChatScope, error) {
	var (
		words string
		scope session.ChatScope
	)

	if start != nil {
		var err error
		if words, scope, err = start(ctx, run); err != nil {
			return scope, err
		}

		if err := c.h.Runs().SetSketch(ctx, run, words); err != nil {
			return scope, err
		}
	}

	prompt, dir, err := c.chatPrompt(agent, run, cause, browser)
	if err != nil {
		return scope, err
	}

	prompt += words

	brief, ok, err := c.h.ChatBrief(ctx, agent, run)
	if err != nil {
		return scope, err
	}

	if ok {
		prompt += "\n\n" + brief

		if err := c.writeUnderRoot(sandboxset.ChatBrief(filepath.Base(agent), run), []byte(brief)); err != nil {
			return scope, err
		}
	}

	if err := c.h.Sessions().OpenAgentChat(ctx, agent, prompt, dir, scope, mdl, fresh); err != nil {
		return scope, err
	}

	return scope, c.h.Runs().SetSession(ctx, run, session.AgentChatName(agent))
}

// SettleSketch settles a closed chat run's sketch: an issue's own keeps its lane, else a result adopts it and none removes it.
func (c *Chats) SettleSketch(ctx context.Context, run *area.Run) {
	if run.Item != 0 {
		c.settleIssueSketch(ctx, run)

		return
	}

	if trees := tasks.ParseChatTrees(c.h.Paths().Repos, run.Sketch); len(trees) > 0 {
		c.settleReposChat(ctx, run, trees)

		return
	}

	if run.Output.Report == "" {
		c.dropSketch(ctx, run)

		return
	}

	if err := c.adoptSketch(ctx, run); err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())

		c.dropSketch(ctx, run)
	}
}

// Sketching says the designer has an open chat on issue id's lane.
func (c *Chats) Sketching(ctx context.Context, id int64) bool {
	open, _ := c.SketchRuns(ctx)

	return open[id]
}

// RefuseSketchAnswer refuses an answer to an ask whose issue has the designer's chat open.
func (c *Chats) RefuseSketchAnswer(ctx context.Context, ask int64) error {
	item, err := c.h.Tracker().AskItem(ctx, ask)
	if err != nil {
		return err
	}

	if c.Sketching(ctx, item) {
		return fmt.Errorf("%w: #%d has the designer's chat open; answer once it closes", tracker.ErrState, item)
	}

	return nil
}

// SketchRuns are the issues the designer's open chats work on, and whether the designer has any run open.
func (c *Chats) SketchRuns(ctx context.Context) (issues map[int64]bool, busy bool) {
	runs, err := c.h.RunsOn(c.h.ReadDB()).Open(ctx)
	if err != nil {
		return nil, false
	}

	issues = map[int64]bool{}

	for k := range runs {
		if runs[k].Area != agentDesigner {
			continue
		}

		busy = true

		if runs[k].Kind == area.KindChat && runs[k].Item != 0 {
			issues[runs[k].Item] = true
		}
	}

	return issues, busy
}

// The page's sketch states: due to open, busy while the designer has another run open, open while its chat runs.
const (
	SketchDue  = "due"
	SketchBusy = "busy"
	SketchOpen = "open"
)

// SketchView is the issue's sketch state on the page, "" for none.
func SketchView(i *tracker.ItemView, open map[int64]bool, busy bool) string {
	switch {
	case open[i.ID]:
		return SketchOpen
	case !issueflow.SketchDue(&i.Item, i.Steps, i.Asks, i.NextStep):
		return ""
	case busy:
		return SketchBusy
	}

	return SketchDue
}

// CauseText is a cause as `field: value` lines, empty fields left out, then its items one per line.
func CauseText(c *web.Cause) string {
	var b strings.Builder

	field := func(name, value string) {
		if value != "" {
			b.WriteString(name + ": " + value + "\n")
		}
	}

	field("id", c.ID)
	field("kind", c.Kind)
	field("what", c.What)
	field("why", c.Why)

	if c.Since != 0 {
		field("since", time.Unix(c.Since, 0).UTC().Format(time.RFC3339))
	}

	field("fix", strings.TrimSpace(c.Fix.Kind+" "+c.Fix.Name+" "+c.Fix.How))

	if len(c.Items) > 0 {
		b.WriteString("items:\n")

		for _, i := range c.Items {
			line := i.Kind + " " + i.Name
			if i.Why != "" {
				line += " · " + i.Why
			}

			b.WriteString("- " + line + "\n")
		}
	}

	return b.String()
}

// RefuseAgentChat is the refusal of a chat beside the agent's open run; its open chat is focused and told the cause text.
func (c *Chats) RefuseAgentChat(ctx context.Context, agent, cause string, sketch bool) error {
	open, err := c.h.Runs().Open(ctx)
	if err != nil {
		return err
	}

	name, then := session.AgentChatName(agent), "open the chat"
	if sketch {
		then = "start the sketch"
	}

	for i := range open {
		r := &open[i]
		if r.Area != agent {
			continue
		}

		if r.Kind == area.KindChat && !sketch {
			err = c.h.Sessions().Focus(ctx, name)
			if cause == "" {
				return err
			}

			_, serr := c.h.Sessions().Say(ctx, name, patrolName, cause)

			return errors.Join(err, serr)
		}

		return fmt.Errorf("%w: %s has %s run #%d open; %s once it ends", area.ErrBusy, agent, r.Kind, r.ID, then)
	}

	return fmt.Errorf("%w: %s", area.ErrBusy, agent)
}

// checkChatOpens refuses an agent with no chat and one whose account's limit is rejected.
func (c *Chats) checkChatOpens(ctx context.Context, agent string) error {
	if err := CheckAgentChat(c.h.Sessions().Models(), c.h.Paths().Root, agent); err != nil {
		return err
	}

	if until, rejected := c.h.LimitRejected(ctx, c.h.Profile(agent)); rejected {
		return fmt.Errorf("%w until %s: %s's account takes no session", usage.ErrLimited, until.Format("15:04"), agent)
	}

	return nil
}

// chatCauseText is the text of the board cause, or of the `patrol.error` row `error:KEY`, under the page's key.
func (c *Chats) chatCauseText(ctx context.Context, key string) (string, error) {
	if key == "" {
		return "", nil
	}

	if c, ok := c.h.Board().Cause(key); ok {
		return CauseText(&c), nil
	}

	if jkey, ok := strings.CutPrefix(key, "error:"); ok && c.h.DB() != nil {
		text, err := dashboard.ErrorText(ctx, c.h.DB(), jkey)
		if err == nil {
			return CauseText(&web.Cause{Kind: "error", What: jkey, Why: text}), nil
		}

		if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
	}

	return "", fmt.Errorf("cause %s is gone", key)
}

// chatPrompt makes the folders of the agent's chat run and returns its prompt and browser dir, if any; a cause text is saved for it.
func (c *Chats) chatPrompt(agent string, runID int64, cause string, browser bool) (prompt, dir string, err error) {
	prompt, base := "/agent-chat "+agent, filepath.Base(agent)

	err = os.MkdirAll(filepath.Join(c.h.Paths().Root, sandboxset.AgentDir(base)), 0o755)

	if err == nil && browser {
		rel := sandboxset.RunDir(base, fmt.Sprintf("chat-%d", runID))
		dir = filepath.Join(c.h.Paths().Root, rel)
		prompt += " " + rel
		err = os.MkdirAll(dir, 0o755)
	}

	if err == nil && cause != "" {
		rel := sandboxset.AgentDir(base) + "/files/" + fmt.Sprintf("cause-%d.md", runID)
		prompt += " --cause " + rel

		err = c.writeUnderRoot(rel, []byte(cause))
	}

	return prompt, dir, err
}

// writeUnderRoot writes data to rel under the repo root, creating its folder.
func (c *Chats) writeUnderRoot(rel string, data []byte) error {
	r, err := os.OpenRoot(c.h.Paths().Root)
	if err != nil {
		return fmt.Errorf("open %s: %w", c.h.Paths().Root, err)
	}

	defer r.Close()

	if err = r.MkdirAll(path.Dir(rel), causeDirMode); err != nil {
		return fmt.Errorf("mkdir %s: %w", path.Dir(rel), err)
	}

	if err = r.WriteFile(rel, data, causeFileMode); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}

	return nil
}

// chatModel is the model of a chat with agent: its profile's, with what t picks within its bound.
func (c *Chats) chatModel(agent string, t tracker.Tier) (session.Model, error) {
	profile := c.h.Sessions().Models().AgentProfile(agent)

	return profile.Pick(t)
}

// dropChatStart undoes what a chat run that failed to launch started: issue item's page, its repos trees or its sketch.
func (c *Chats) dropChatStart(ctx context.Context, item, run int64, sketch bool, scope session.ChatScope) error {
	switch {
	case item != 0:
		return c.h.Runner().DropLanePreview(ctx, item)
	case len(scope.Trees) > 0:
		return c.h.Tasks().RemoveChatWorktrees(ctx, tasks.ParseChatTrees(c.h.Paths().Repos, tasks.ChatTreesWords(scope.Trees)))
	case sketch && c.h.Runner() != nil:
		return c.h.Runner().RemoveSketch(ctx, run)
	}

	return nil
}

// openChat starts the agent's chat run, for issue item when it is not 0, and its session; start is the sketch's, nil for none.
func (c *Chats) openChat(
	ctx context.Context, agent, cause string, item int64, mdl session.Model, start sketchStarter, browser, fresh bool,
) error {
	text, err := c.chatCauseText(ctx, cause)
	if err != nil {
		return err
	}

	head, err := proc.Git(ctx, c.h.Paths().Root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}

	runs := c.h.Runs()

	run, err := runs.Start(ctx, agent, area.KindChat, strings.TrimSpace(head), nil)
	if errors.Is(err, area.ErrBusy) {
		return c.RefuseAgentChat(ctx, agent, text, start != nil)
	}

	if err != nil {
		return err
	}

	if item != 0 {
		if err = runs.SetItem(ctx, run.ID, item); err != nil {
			run.Result, run.Output.Report = area.EndLost, "could not start: "+err.Error()

			return errors.Join(err, runs.End(context.WithoutCancel(ctx), &run))
		}
	}

	if scope, lerr := c.LaunchAgentChat(ctx, agent, run.ID, text, mdl, start, browser, fresh); lerr != nil {
		err = errors.Join(lerr, c.dropChatStart(context.WithoutCancel(ctx), item, run.ID, start != nil, scope))
		run.Result, run.Output.Report = area.EndLost, "could not start: "+err.Error()

		return errors.Join(err, runs.End(context.WithoutCancel(ctx), &run))
	}

	c.h.Board().Sayf("  area %s: chat run #%d opened", agent, run.ID)

	return nil
}

// checkSketch refuses a sketch of any agent but the designer, and one without a runner.
func (c *Chats) checkSketch(agent string, sketch bool) error {
	if sketch && (agent != agentDesigner || c.h.Runner() == nil) {
		return fmt.Errorf("%w: only the designer sketches", ErrAgentChat)
	}

	return nil
}

// startSketch adds the worktree of run's sketch and serves its dev page.
func (c *Chats) startSketch(ctx context.Context, run int64) (words string, scope session.ChatScope, err error) {
	wt, err := c.h.Runner().AddSketch(ctx, run, "")
	if err != nil {
		return "", scope, err
	}

	return c.serveSketch(ctx, wt, issueflow.SketchLane(run), "")
}

// startIssueSketch brings issue id's lane onto main and serves its dev page; no worktree is added.
func (c *Chats) startIssueSketch(ctx context.Context, id int64) (words string, scope session.ChatScope, err error) {
	if rerr := c.h.Runner().RefreshSketch(ctx, id); rerr != nil {
		return "", scope, rerr
	}

	return c.serveSketch(ctx, issueflow.LaneDir(c.h.Paths().Work, id), issueflow.Lane(id), " --issue "+strconv.FormatInt(id, 10))
}

// serveSketch starts the dev page of lane in wt; tail ends the brief's words.
func (c *Chats) serveSketch(ctx context.Context, wt, lane, tail string) (words string, scope session.ChatScope, err error) {
	start := c.h.DevPreview()
	if start == nil {
		start = c.h.Previews().StartDevPreview
	}

	url, err := start(ctx, lane)
	if err != nil {
		return "", scope, err
	}

	rel, err := filepath.Rel(c.h.Paths().Root, wt)
	if err != nil {
		return "", scope, fmt.Errorf("sketch dir: %w", err)
	}

	return " --sketch " + rel + " " + url + tail, session.ChatScope{UI: filepath.Join(wt, "ui")}, nil
}

// dropSketch removes the sketch of a closed chat run, if it made one.
func (c *Chats) dropSketch(ctx context.Context, run *area.Run) {
	if c.h.Runner() == nil {
		return
	}

	if _, err := os.Stat(issueflow.SketchDir(c.h.Paths().Work, run.ID)); err != nil {
		return
	}

	if err := c.h.Runner().RemoveSketch(ctx, run.ID); err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	}
}

// settleReposChat removes the worktrees and branches of a repos chat closed with no report: only `chat done KEY` sets
// one, having handed them to its task.
func (c *Chats) settleReposChat(ctx context.Context, run *area.Run, trees []tasks.ChatTree) {
	if run.Output.Report != "" || c.h.Tasks() == nil {
		return
	}

	if err := c.h.Tasks().RemoveChatWorktrees(ctx, trees); err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	}
}

// settleIssueSketch records the designer's report as issue run.Item's mockup step; with none it only ends the preview.
func (c *Chats) settleIssueSketch(ctx context.Context, run *area.Run) {
	if c.h.Runner() == nil {
		return
	}

	var err error

	if run.Output.Report == "" {
		err = c.h.Runner().DropLanePreview(ctx, run.Item)
	} else {
		runDir := filepath.Join(c.h.Paths().Root, sandboxset.RunDir(agentDesigner, fmt.Sprintf("chat-%d", run.ID)))
		err = c.h.Runner().RecordSketch(ctx, run.Item, runDir, run.Output.Report)
	}

	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	}
}

// adoptSketch files the run's result as an issue and gives it the run's worktree as its lane; a chat with none is no-op.
func (c *Chats) adoptSketch(ctx context.Context, run *area.Run) error {
	if c.h.Runner() == nil {
		return nil
	}

	if _, err := os.Stat(issueflow.SketchDir(c.h.Paths().Work, run.ID)); err != nil {
		return nil //nolint:nilerr // a chat with no sketch has nothing to adopt
	}

	title, body, ok := issueflow.ParseSketch(run.Output.Report)
	if !ok {
		return fmt.Errorf("%w: the sketch result has no title or Done when line", ErrAgentChat)
	}

	origin := tracker.OriginArea + agentDesigner
	if run.Area == tracker.RoleCoder {
		origin = tracker.OriginUser
	}

	id, err := c.h.Tracker().File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: origin,
		Title: title, Body: body})
	if err != nil {
		return err
	}

	run.Outcome.Issues = append(run.Outcome.Issues, id)

	if run.Area == tracker.RoleCoder {
		return c.h.Runner().AdoptChatTree(ctx, run.ID, id, title)
	}

	runDir := filepath.Join(c.h.Paths().Root, sandboxset.RunDir(agentDesigner, fmt.Sprintf("chat-%d", run.ID)))

	return c.h.Runner().AdoptSketch(ctx, run.ID, id, runDir, body)
}

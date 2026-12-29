package cli

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/cmux"
	"patrol/internal/config"
	pgdb "patrol/internal/db"
	"patrol/internal/gate"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/kube"
	"patrol/internal/lang"
	"patrol/internal/launch"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/roles"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tasks"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
	"patrol/internal/version"
	"patrol/internal/web"
)

const (
	sourceStartup = "startup"
	sourceClear   = "clear"
	clearReady    = "ready"
	fieldClear    = "clear"
	toolBash      = "Bash"
	eventFailure  = "PostToolUseFailure"
)

// HookCmd is `patrol hook`: Claude Code hooks, which read their input on stdin.
type HookCmd struct {
	SessionStart HookSessionStart `cmd:"" name:"session-start" help:"SessionStart: records the conversation and prints the session's briefing"`
	SessionEnd   HookSessionEnd   `cmd:"" name:"session-end" help:"SessionEnd: marks a clean exit"`
	Prompt       HookPrompt       `cmd:"" help:"UserPromptSubmit: a turn started"`
	Stop         HookStop         `cmd:"" help:"Stop: the turn ended"`
	Bash         HookBash         `cmd:"" help:"PreToolUse of Bash: the policy of every session here"`
	Browser      HookBrowser      `cmd:"" help:"PreToolUse of the browser tool: the policy of every session here"`
	Ran          HookRan          `cmd:"" hidden:"" help:"PostToolUse and PostToolUseFailure of Bash and MCP tools: keeps how a call ended"`
	Jira         HookJira         `cmd:"" hidden:"" help:"PostToolUse of a Jira write: journals it on the task"`
	ClearNow     HookClearNow     `cmd:"" name:"clear-now" hidden:"" help:"clears a session's context now"`
}

// HookBash is `hook bash`.
type HookBash struct{}

// Run judges the Bash call on stdin; it builds only what the policy reads, as it runs on every tool call.
func (c *HookBash) Run(k *Ctx) error { return hookBash(k.Context, k.Root, k.Parser) }

// HookRan is `hook ran`.
type HookRan struct{}

// Run keeps the outcome of a finished Bash or MCP call.
func (c *HookRan) Run(k *Ctx) error { return hookRan(k.Context, k.Root, k.Parser) }

// HookBrowser is `hook browser`.
type HookBrowser struct{}

// Run judges the browser call on stdin.
func (c *HookBrowser) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return browserHook(k.Context, a, k.caller())
}

// HookJira is `hook jira`.
type HookJira struct{}

// Run journals the Jira write on stdin.
func (c *HookJira) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return jiraHook(k.Context, a)
}

// withSession runs fn for the session named in the environment; others get no hook.
func withSession(k *Ctx, name string, fn func(a *app.App, name string, s *session.Session) error) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	s, err := a.Sessions.Get(k.Context, name)
	if err != nil || s == nil {
		return err
	}

	return fn(a, name, s)
}

// HookSessionStart is `hook session-start`.
type HookSessionStart struct {
	Audit bool `help:"audit the launch only, print nothing"`
}

// Run briefs a patrol session; others get only the warning that they lack patrol's sandbox exclusions.
func (c *HookSessionStart) Run(k *Ctx) error {
	name := os.Getenv(session.Env)

	a, err := k.App()
	if err != nil {
		return err
	}

	s, err := a.Sessions.Get(k.Context, name)
	if err != nil {
		return err
	}

	if s == nil {
		if name == "" && os.Getenv(launcherEnv) == "" && !c.Audit {
			fmt.Println(unmanagedStart)
		}

		return nil
	}

	var sink errorSink
	if a.Patrol != nil {
		sink = a.Patrol.Board()
	}

	if c.Audit {
		hookAuditStart(k.Context, a, sink, s, os.Stdin)

		return nil
	}

	return hookSessionStart(k.Context, a, sink, name, s)
}

// hookAuditStart audits the launch of s against the SessionStart input on stdin and prints nothing.
func hookAuditStart(ctx context.Context, a *app.App, sink errorSink, s *session.Session, stdin io.Reader) {
	var in hookInput
	if json.NewDecoder(stdin).Decode(&in) == nil && in.SessionID != "" {
		s.ClaudeID = in.SessionID
		auditStart(ctx, a, sink, s, &in)
	}
}

// errorSink journals a failure as a patrol.error.
type errorSink interface {
	ErrorfForAs(ctx context.Context, key, identity string, item int64, task, format string, args ...any)
}

// auditStart stores what SessionStart reported on the launch row and journals a drift from the launch; it never fails
// the hook.
func auditStart(ctx context.Context, a *app.App, sink errorSink, s *session.Session, in *hookInput) {
	got := launch.Facts{Cwd: in.Cwd, Agent: string(in.AgentType), Model: string(in.Model), Effort: string(in.Effort),
		Mode: string(in.PermissionMode)}

	drifts, err := a.Sessions.AuditStart(ctx, s, in.Source, &got)
	if err != nil {
		fmt.Fprintln(os.Stderr, "launch audit:", err)

		return
	}

	if len(drifts) == 0 || sink == nil {
		return
	}

	var item int64
	if n, ok := tracker.ParseStepSession(s.Name); ok {
		item = n.Item
	}

	fields := make([]string, 0, len(drifts))
	ids := make([]string, 0, len(drifts))

	for _, d := range drifts {
		fields = append(fields, fmt.Sprintf("%s %q, launched with %q", d.Field, d.Got, d.Want))
		ids = append(ids, d.Field+" "+d.Want+"→"+d.Got)
	}

	sink.ErrorfForAs(ctx, "launch-drift", strings.Join(ids, "; "), item, s.Task,
		"session %s started off its launch: %s", s.Name, strings.Join(fields, "; "))
}

// HookSessionEnd is `hook session-end`.
type HookSessionEnd struct{}

// Run marks a clean exit.
func (c *HookSessionEnd) Run(k *Ctx) error {
	return withSession(k, os.Getenv(session.Env), func(a *app.App, name string, s *session.Session) error {
		return hookSessionEnd(k.Context, a, name, s)
	})
}

// HookPrompt is `hook prompt`.
type HookPrompt struct{}

// Run marks a turn started.
func (c *HookPrompt) Run(k *Ctx) error {
	return withSession(k, k.caller().session, func(a *app.App, name string, s *session.Session) error {
		_, _ = io.Copy(io.Discard, os.Stdin)

		return errors.Join(noteBridge(k.Context, a, s), a.Sessions.TurnStarted(k.Context, name), a.Sessions.Read(k.Context, name))
	})
}

// noteBridge stores the Remote Control session id claude gives its hooks on a remote session's row.
func noteBridge(ctx context.Context, a *app.App, s *session.Session) error {
	bridge := os.Getenv("CLAUDE_CODE_BRIDGE_SESSION_ID")
	if !s.Remote || bridge == "" || bridge == s.Bridge {
		return nil
	}

	s.Bridge = bridge

	return a.Sessions.SetBridge(ctx, s.Name, bridge)
}

// HookStop is `hook stop`.
type HookStop struct{}

// Run ends the turn.
func (c *HookStop) Run(k *Ctx) error {
	return withSession(k, os.Getenv(session.Env), func(a *app.App, name string, s *session.Session) error {
		return hookStop(k.Context, a, name, s, os.Stdin, os.Stdout)
	})
}

// HookClearNow is `hook clear-now`.
type HookClearNow struct {
	Name string `arg:"" help:"session name"`
}

// Run clears the session's context.
func (c *HookClearNow) Run(k *Ctx) error {
	return withSession(k, c.Name, func(a *app.App, name string, s *session.Session) error {
		return hookClearNow(k.Context, a, name, s)
	})
}

// hookInput is what Claude Code passes a SessionStart, Stop or PreToolUse hook on stdin.
type hookInput struct {
	SessionID       string                   `json:"session_id"`
	Source          string                   `json:"source"`
	Reason          string                   `json:"reason"`
	BackgroundTasks []session.BackgroundTask `json:"background_tasks"`
	StopHookActive  bool                     `json:"stop_hook_active"`
	Cwd             string                   `json:"cwd"`
	Model           looseString              `json:"model"`
	PermissionMode  looseString              `json:"permission_mode"`
	AgentType       looseString              `json:"agent_type"`
	Effort          looseString              `json:"effort"`
	Prompt          string                   `json:"prompt"`
	LastMessage     string                   `json:"last_assistant_message"`
	ToolName        string                   `json:"tool_name"`
	ToolInput       struct {
		Command string `json:"command"`
		Code    string `json:"code"`
	} `json:"tool_input"`
}

// looseString is a JSON string; any other shape decodes as "", so it never fails the input the briefing reads.
type looseString string

func (l *looseString) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*l = looseString(s)
	}

	return nil
}

// gateEnv is what the Bash policy runs against in this checkout.
func gateEnv(ctx context.Context, tb *roles.Table, p *paths.Paths, g *gate.Config, webAddr string) gate.Env {
	state, _ := patrol.StateDir() // on error State stays empty

	return gate.Env{
		Roles: tb, Root: p.Root, Repos: p.Repos, Prod: g.Prod, Other: g.Contexts, Web: webAddr, WebPorts: pagePorts(webAddr),
		MetricsPorts: g.MetricsPorts, MetricsServices: g.MetricsServices, Gateways: g.Gateways, MakeTargets: g.MakeTargets, MakeAfterReview: g.MakeAfterReview, Repositories: g.Repositories,
		State: state, BashDenies: bashDenies(filepath.Join(p.Root, ".claude", "settings.json")), Proc: proc.From(ctx),
		Protected: g.Protected, KubeGrants: g.KubeGrants,
	}
}

// bashDenies are the Bash deny rules of the settings file at path; none when it cannot be read.
func bashDenies(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var s struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}

	if json.Unmarshal(data, &s) != nil {
		return nil
	}

	return slices.DeleteFunc(s.Permissions.Deny, func(r string) bool { return !strings.HasPrefix(r, "Bash(") })
}

// pagePorts are the ports a session may not name: the page's, its read-only view's and every dump preview's, the main
// dump's last.
func pagePorts(addr string) []int {
	port := pagePort(addr)
	if port == 0 {
		return nil
	}

	return append([]int{port, viewPort(addr)}, designerPorts(addr)...)
}

// viewPort is the port of the read-only view of the page at addr.
func viewPort(addr string) int { return pagePort(addr) + preview.PageViewPort }

// designerPorts are the dump preview ports beside the page, which the designer may open.
func designerPorts(addr string) []int {
	port := pagePort(addr)
	if port == 0 {
		return nil
	}

	ports := make([]int, 0, preview.LanePreviewPorts+1)
	for n := 0; n <= preview.LanePreviewPorts; n++ { // the last is the main dump's, past the lanes'
		ports = append(ports, port+preview.DumpPreviewPort+n)
	}

	return ports
}

// pagePort is the port of host:port addr; 0 when it has none.
func pagePort(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}

	port, err := strconv.Atoi(p)
	if err != nil || port < 0 {
		return 0
	}

	return port
}

// deniedPorts are the ports session's calls and evals may not name: pagePorts, for a designer without its dump previews.
func deniedPorts(addr, name string) []int {
	if !isDesigner(name) {
		return pagePorts(addr)
	}

	return slices.DeleteFunc(pagePorts(addr), func(p int) bool { return slices.Contains(designerPorts(addr), p) })
}

// isDesigner is whether name is a designer's step, area run or chat.
func isDesigner(name string) bool {
	if n, ok := tracker.ParseStepSession(name); ok {
		return n.Role == tracker.RoleDesigner
	}

	if agent, ok := session.AgentChatOf(name); ok {
		return agent == tracker.RoleDesigner
	}

	parts := strings.Split(name, ":")

	return len(parts) == 3 && parts[0] == "area" && parts[1] == tracker.RoleDesigner
}

// judgeEval judges a browser eval: a tester step's by the forwarded devkube ports, any other session's by the web ports
// and the ports, names and addresses of the entries for a phone; pageView opens the read-only view's port alone.
func judgeEval(a *app.App, code, name string, pageView bool) gate.Decision {
	if n, ok := tracker.ParseStepSession(name); ok && n.Role == tracker.RoleTester {
		return gate.JudgeTesterBrowser(code, a.Devkube.Ports.First, a.Devkube.Ports.Last)
	}

	hosts, ports, err := appRemoteGate(a)
	if err != nil {
		return gate.Decision{Verdict: gate.Deny, Reason: "patrol policy: the remote config does not read: " + err.Error()}
	}

	addr := a.Web.Addr()
	denied := deniedPorts(addr, name)

	if pageView {
		denied = slices.DeleteFunc(denied, func(p int) bool { return p == viewPort(addr) })
	}

	return gate.JudgeBrowser(code, append(denied, ports...), hosts...)
}

// browserHook refuses unreadable input and a failed page lock; else it passes the allowed eval shapes.
func browserHook(ctx context.Context, a *app.App, by caller) error {
	deny := func(why string) error {
		return printJSON(gate.HookAnswer(gate.Decision{Verdict: gate.Deny, Reason: "patrol policy: " + why}))
	}

	var in hookInput
	if json.NewDecoder(os.Stdin).Decode(&in) != nil {
		return deny("the browser hook cannot read its input")
	}

	ws := os.Getenv("CMUX_WORKSPACE_ID")
	name := by.session

	var row *session.Session

	if name != "" {
		var err error
		if row, err = a.Sessions.Get(ctx, name); err != nil {
			return deny("the session is unreadable: " + err.Error())
		}
	}

	d := judgeEval(a, in.ToolInput.Code, name, row != nil && row.ViewsPage())
	if d.Verdict != "" {
		return printJSON(gate.HookAnswer(gate.ForSession(a.Roles, d, name)))
	}

	if name == "" {
		return nil
	}

	scope := ""

	switch {
	case row == nil:
	case row.Kind == session.KindPlanner:
		scope = cmp.Or(row.Workspace, ws) // a terminal moved beside Bridge keeps the environment of its closed workspace
	case row.Kind == session.KindStep || row.Kind == session.KindRollout:
		scope, _ = cmux.BrowserWorkspace(ctx) // the lock still runs without it
	}

	err := cmux.LockPage(ctx, session.BrowserSession(name), scope, livePagePatterns(a.Web.Addr()))
	marked := noteLook(ctx, a, name, err)

	if err != nil {
		return deny(lockRefusal(err).Error())
	}

	if marked != nil {
		return deny(marked.Error())
	}

	return nil
}

// lockRefusal says why a page lock failed: cmux being away, else a page left open to the browser.
func lockRefusal(err error) error {
	if errors.Is(err, cmux.ErrUnavailable) {
		return fmt.Errorf("cmux is unavailable: %w", err)
	}

	return fmt.Errorf("patrol's page is not locked out of the browser: %w", err)
}

// noteLook marks the design or mockup step of session name blind when err says cmux is away, and clears the mark on nil.
func noteLook(ctx context.Context, a *app.App, name string, err error) error {
	n, ok := tracker.ParseStepSession(name)
	if !ok || n.Role != tracker.RoleDesigner || err != nil && !errors.Is(err, cmux.ErrUnavailable) {
		return nil
	}

	return a.Tracker.SetBlind(ctx, n.Step, err != nil)
}

// lookNote notes what a browser call of this process met; nil outside a designer step.
type lookNote func(ctx context.Context, err error) error

func (n lookNote) note(ctx context.Context, err error) error {
	if n == nil {
		return nil
	}

	return n(ctx, err)
}

func stepLook(k *Ctx) lookNote {
	name := os.Getenv(session.Env)
	if n, ok := tracker.ParseStepSession(name); !ok || n.Role != tracker.RoleDesigner {
		return nil
	}

	return func(ctx context.Context, err error) error {
		a, aerr := k.App()
		if aerr != nil {
			return aerr
		}

		return noteLook(ctx, a, name, err)
	}
}

const (
	clearPause   = 2 * time.Second
	clearSettle  = time.Second
	clearPoll    = 250 * time.Millisecond
	clearTimeout = 10 * time.Second
)

const unmanagedStart = "This session was not started by patrol, so it lacks patrol's sandbox exclusions: scripts/patrol, " +
	"kubectl, glab and writes under REPOS run in the sandbox and fail. Ask the user to restart it with " +
	"`scripts/patrol claude` in their own terminal, or to open the work through the page's New chat."

const launcherEnv = "PATROL_LAUNCHER"

func hookSessionStart(ctx context.Context, a *app.App, sink errorSink, name string, s *session.Session) (retErr error) {
	var in hookInput
	if json.NewDecoder(os.Stdin).Decode(&in) != nil || in.SessionID == "" {
		return nil
	}

	if in.Source == sourceClear || in.Source == sourceStartup {
		defer func() {
			retErr = errors.Join(retErr, a.Sessions.Set(ctx, name, map[string]any{fieldClear: ""}))
		}()
	}

	if err := startConversation(ctx, a, name, s, &in); err != nil {
		return err
	}

	if err := noteBridge(ctx, a, s); err != nil {
		return err
	}

	auditStart(ctx, a, sink, s, &in)

	if s.Caller == tracker.AuthorDeputy {
		return nil // its prompt is all it is told
	}

	if s.Kind != session.KindStep {
		list, over, werr := a.Instructions.ForSession(ctx, s)
		if werr != nil {
			fmt.Fprintln(os.Stderr, "instructions:", werr)
		}

		fmt.Print(instruction.Block(list, instruction.WaySession), instruction.Over(over))
		fmt.Println("Run scripts/patrol as one plain command from the repo root: no cd, ;, &&, pipes or redirects.")
		printGrants(os.Stdout, a.Roles, name, chatTreeOf(ctx, a.DB, a.Paths.Work, name), chatTreesOf(ctx, a.DB, a.Paths, name))

		if s.ViewsPage() {
			fmt.Println(pageViewLine)
		}
	}

	printBuild(os.Stdout)
	printText(os.Stdout, a.Paths.Root, a.Text, s, a.Sessions.ProfileOf(ctx, name))

	return deliverMissed(ctx, a, name)
}

// printGrants writes the grant block of session name, of the worktree or repos chat on tree or trees; nothing for a
// name with no session role.
func printGrants(w io.Writer, tb *roles.Table, name, tree string, trees []string) {
	if row, ok := gate.SessionRow(tb, name, tree, trees); ok {
		_, _ = io.WriteString(w, tb.Brief(row))
	}

	if role, _ := gate.SessionRole(name); role == roles.Chat {
		_, _ = io.WriteString(w, plainChatScope)
	}
}

const plainChatScope = "This chat is for work questions and tools: repos under REPOS, tasks, research, incidents.\n" +
	"It does not change patrol, only files it with `scripts/patrol issue add`; Write/Edit of this repo outside `_work/` " +
	"and `local/` is refused.\n"

const pageViewLine = "This chat may look at patrol's page: `scripts/patrol page view` prints a one-time URL of its read-only " +
	"view to open in the cmux browser; no button there acts."

// printBuild names the commit and time bin/patrol was built from, `+` after the commit when its tree was dirty.
func printBuild(w io.Writer) { _, _ = fmt.Fprintf(w, "patrol build: %s\n", version.String()) }

// printText names the team text language, the writing guide, a non-zsh user shell and where commands go in texts;
// except for an item step, it names the Jira description blocks and inlines the user guide of profile.
func printText(w io.Writer, root string, c *lang.Config, s *session.Session, profile string) {
	if c == nil {
		return
	}

	_, _ = fmt.Fprintf(w, "Team texts: %s, a reply in its thread's language first.\n", c.Team)

	guide := "built-in editor rules"

	if c.Guide != "" {
		path := filepath.Join(root, c.Guide)
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			guide += " + " + path
		}
	}

	_, _ = fmt.Fprintf(w, "Writing guide: %s (pass it to the editor agent).\n", guide)
	_, _ = io.WriteString(w, lang.ShellLine(c.Shell)+lang.CommandLine())

	if _, step := tracker.ParseStepSession(s.Name); step {
		return
	}

	_, _ = fmt.Fprintf(w, "Jira description blocks, in order: `%s:`.\n", strings.Join(c.JiraBlocks(), ":`, `"))

	if text := c.UserGuideText(root, profile); text != "" {
		_, _ = fmt.Fprintf(w, "Guide for texts to the user:\n%s", text)
	}
}

// startConversation records the new conversation and tells a cleared planner, agent chat or research chat how to go on.
func startConversation(ctx context.Context, a *app.App, name string, s *session.Session, in *hookInput) error {
	err := a.Sessions.SetConversation(ctx, name, s, in.SessionID)

	if err == nil && s.Task != "" && (in.Source == sourceStartup || in.Source == sourceClear) {
		s.ClaudeID = in.SessionID
		// The steward reads a purged task's conversations from these lines.
		err = a.Tasks.Log(ctx, s.Task, "conversation", name+" "+a.Sessions.Transcript(s))
	}

	if err != nil || in.Source != sourceClear {
		return err
	}

	return printCleared(ctx, a, s)
}

func printCleared(ctx context.Context, a *app.App, s *session.Session) error {
	agent, isAgent := session.AgentChatOf(s.Name)

	switch {
	case s.Kind == session.KindPlanner:
		fmt.Printf("Context was cleared. This session is the planner of %s.\n"+
			"Run `%s %s` before anything else; running steps keep their items.\n", s.Task, tasks.PlannerCommand(), s.Task)
	case s.Kind == session.KindChat && isAgent:
		return printClearedAgentChat(ctx, a, s, agent)
	case s.Kind == session.KindChat && s.Task != "" && s.Name == session.TaskChatName(s.Task):
		fmt.Printf("Context was cleared. This session is the research chat of %s.\n"+
			"Run `/task-chat %s` before anything else.\n", s.Task, s.Task)
	}

	return nil
}

// printClearedAgentChat names the launch command of the agent chat: its open chat run's run dir when it has a browser, then its sketch flags.
func printClearedAgentChat(ctx context.Context, a *app.App, s *session.Session, agent string) error {
	cmd := "/agent-chat " + agent

	run, err := openChatRun(ctx, &area.Runs{DB: a.DB, Now: time.Now}, agent)

	var ex exitError
	if err != nil && !errors.As(err, &ex) {
		return err
	}

	brief := ""

	if err == nil {
		if s.Browser {
			cmd += " " + sandboxset.RunDir(filepath.Base(agent), fmt.Sprintf("chat-%d", run.ID))
		}

		cmd += run.Sketch

		rel := sandboxset.ChatBrief(filepath.Base(agent), run.ID)
		if st, serr := os.Stat(filepath.Join(a.Paths.Root, rel)); serr == nil && st.Mode().IsRegular() {
			brief = "Then read " + rel + ": your brief, state to read.\n"
		}
	}

	fmt.Printf("Context was cleared. This session is the chat with agent %s.\n"+
		"Run `%s` before anything else.\n%s", agent, cmd, brief)

	return nil
}

func deliverMissed(ctx context.Context, a *app.App, name string) error {
	missed, err := a.Sessions.Pending(ctx, name)
	if err != nil {
		return err
	}

	if len(missed) > 0 {
		fmt.Println("Messages that arrived while this session was not running:")
	}

	for _, e := range missed {
		fmt.Printf("- %s %s: %s\n", time.Unix(e.At, 0).Format("01-02 15:04"), e.Sender, e.Tagged())

		if err := a.Sessions.Delivered(ctx, e.ID); err != nil {
			return err
		}
	}

	return nil
}

// hookSessionEnd marks a clean exit ended at once, so a restart never resumes a tab the user closed; `/clear` is a
// new conversation of the same session. A chat that ends with no result stays running while a headless run hands it in.
func hookSessionEnd(ctx context.Context, a *app.App, name string, s *session.Session) error {
	var in hookInput
	if json.NewDecoder(os.Stdin).Decode(&in) != nil || in.Reason == sourceClear || s.State != session.StateRunning ||
		s.HandIn == session.HandInRun {
		return nil //nolint:nilerr // input the hook cannot read ends nothing
	}

	if handedIn(ctx, a, s) {
		return nil
	}

	err := a.Sessions.Ended(ctx, name)
	if err != nil || s.Wind != "" {
		return err
	}

	return a.Tasks.LogExit(ctx, s, name, "exited")
}

// handedIn starts the hand-in of an ended chat's result; false when none is due or it did not start.
func handedIn(ctx context.Context, a *app.App, s *session.Session) bool {
	if s.HandIn != "" || s.Wind != "" {
		return false
	}

	due, err := patrol.HandInDue(ctx, a.DB, a.Tasks, s)

	return err == nil && due && a.Sessions.StartHandIn(ctx, s.Name, "exited") == nil
}

// holdsTurn: background work still runs, so the turn is not over; a clear waits for agents only, as a shell never ends.
func holdsTurn(s *session.Session, running []session.BackgroundTask) bool {
	if s.Clear == clearReady {
		return session.InFlightAgents(running)
	}

	return session.InFlight(running)
}

func hookStop(ctx context.Context, a *app.App, name string, s *session.Session, stdin io.Reader, stdout io.Writer) error {
	var in hookInput

	_ = json.NewDecoder(stdin).Decode(&in)

	if err := noteBridge(ctx, a, s); err != nil {
		return err
	}

	if holdsTurn(s, in.BackgroundTasks) {
		return nil
	}

	blocked, err := answerTurn(ctx, a, s, &in, stdout)
	if err != nil || blocked {
		return err
	}

	blocked, err = deliverPending(ctx, a, name, s, in.LastMessage, stdout)
	if err != nil || blocked {
		return err
	}

	return endStopTurn(ctx, a, name, s, in.LastMessage)
}

// deliverPending journals last and blocks a planner's stop with its queued messages, unless it is held.
func deliverPending(ctx context.Context, a *app.App, name string, s *session.Session, last string,
	stdout io.Writer,
) (blocked bool, err error) {
	if s.Kind != session.KindPlanner || session.Held(s) {
		return false, nil
	}

	pending, err := a.Sessions.Pending(ctx, name)
	if err != nil || len(pending) == 0 {
		return false, err
	}

	if err := plannerAnswered(ctx, a, name, s, last); err != nil {
		return false, err
	}

	lines := make([]string, 0, len(pending))

	for _, e := range pending {
		if err := a.Sessions.Delivered(ctx, e.ID); err != nil {
			return false, err
		}

		lines = append(lines, fmt.Sprintf("%s: %s", e.Sender, e.Tagged()))
	}

	return blockStop(stdout, "These messages arrived during this run:\n"+strings.Join(lines, "\n"))
}

// answerTurn takes the messages a planner's last message answers, and the rows beside them, to read, and blocks the stop
// once while a row the session saw stays unmarked; blocked says the turn goes on.
func answerTurn(ctx context.Context, a *app.App, s *session.Session, in *hookInput, stdout io.Writer) (blocked bool, err error) {
	seen, err := bus.SessionInbox{}.Seen(ctx, a.DB, s.Name)
	if err != nil || len(seen) == 0 {
		return false, err
	}

	var left []string

	for _, r := range seen {
		handled, aerr := answerNote(ctx, a, s, &r, in.LastMessage)
		if aerr != nil {
			return false, aerr
		}

		if !handled {
			left = append(left, fmt.Sprintf("#%d from %s: %s", r.ID, r.Sender, textcut.FirstLine(r.Body)))
		}
	}

	if len(left) == 0 || in.StopHookActive {
		return false, nil
	}

	how := "\nMark each with `scripts/patrol reply ID TEXT`, or `--read` when it needs no answer (--refuse WHY, --forward NAME, " +
		"--close WHY), then end your turn."
	if a.Sessions.AnswerSchema(ctx, s.Name) != "" {
		how = "\nMark each in `replies` of the answer to `scripts/patrol agent act -f FILE`, keyed by its number, `read` " +
			"when it needs no answer, then end your turn."
	}

	return blockStop(stdout, "You read messages you have not marked:\n"+strings.Join(left, "\n")+how)
}

// blockStop answers a Stop hook so the turn goes on with reason.
func blockStop(stdout io.Writer, reason string) (bool, error) {
	if err := json.NewEncoder(stdout).Encode(map[string]string{"decision": "block", "reason": reason}); err != nil {
		return false, fmt.Errorf("block the stop: %w", err)
	}

	return true, nil
}

// answerNote ends row r with a planner's last message, as an answer when it owes one and an action never; false: left.
func answerNote(ctx context.Context, a *app.App, s *session.Session, r *bus.Seen, last string) (bool, error) {
	text := strings.TrimSpace(last)
	if s.Kind != session.KindPlanner || text == "" || r.Kind == bus.KindAction {
		return false, nil
	}

	resp := &bus.Response{Verdict: bus.VerdictRead, By: s.Name, At: time.Now().Unix()}
	if r.Owes {
		resp.Verdict, resp.Text = bus.VerdictAnswered, text
	}

	_, err := bus.RespondSession(ctx, a.DB, r.ID, s.Name, resp)

	return err == nil, err
}

// endStopTurn ends the turn; last is the session's final message, which a planner's task feed shows as its answer.
func endStopTurn(ctx context.Context, a *app.App, name string, s *session.Session, last string) error {
	err := errors.Join(a.Sessions.TurnEnded(ctx, s), plannerAnswered(ctx, a, name, s, last))

	if err != nil || s.Clear != clearReady || s.Wind != "" || s.Workspace == "" {
		return err
	}

	claimed, err := a.Sessions.ClaimClear(ctx, name, false)
	if err != nil || !claimed {
		return err
	}

	return a.Sessions.StartClear(ctx, name)
}

// plannerAnswered journals a planner's last message on its task, where the task's feed shows it.
func plannerAnswered(ctx context.Context, a *app.App, name string, s *session.Session, last string) error {
	text := strings.TrimSpace(last)
	if s.Kind != session.KindPlanner || s.Task == "" || text == "" {
		return nil
	}

	return a.Tasks.LogAs(ctx, s.Task, tasks.KindPlannerAnswered, name, text)
}

func hookClearNow(ctx context.Context, a *app.App, name string, s *session.Session) error {
	then := ""

	switch s.Kind {
	case session.KindPlanner:
		then = tasks.PlannerCommand() + " " + s.Task
	case session.KindRollout, session.KindChat, session.KindStep:
	}

	cleared, err := a.Sessions.Clear(ctx, name, session.ClearLoop{
		Type: func(ctx context.Context, text string) error {
			return cmux.Type(ctx, s.Workspace, s.Surface, text)
		},
		Pause: clearPause, Settle: clearSettle, Poll: clearPoll, Timeout: clearTimeout, Then: then,
	})
	if err == nil && cleared && s.Kind == session.KindPlanner {
		err = a.Tasks.Log(ctx, s.Task, tasks.KindSession, "context cleared")
	}

	return err
}

// partStep is the session row of a part's step, its cwd the part's worktree; nil without a database or for any other.
func partStep(ctx context.Context, p *paths.Paths, db *sql.DB, name string) *session.Session {
	if db == nil || name == "" {
		return nil
	}

	s, err := session.New(p, db).Get(ctx, name)
	if err != nil || s == nil || s.Kind != session.KindStep || s.Repo == "" || s.Cwd == "" {
		return nil
	}

	return s
}

// rootStep reports an issue's step session: an `item:ID:ROLE:N` step row of an issue, without a repo, whose cwd is the root.
func rootStep(ctx context.Context, p *paths.Paths, db *sql.DB, name string) bool {
	if _, ok := tracker.ParseStepSession(name); !ok || db == nil {
		return false
	}

	s, err := session.New(p, db).Get(ctx, name)

	return err == nil && s != nil && s.Kind == session.KindStep && s.Item == string(tracker.KindIssue) &&
		s.Repo == "" && s.Cwd == p.Root
}

// draftsOf is the drafts dir a part's coder session may write; "" for any other step or a session without a task.
func draftsOf(work, name string, s *session.Session) string {
	id, ok := coderItem(name)
	if !ok || s == nil || s.Task == "" {
		return ""
	}

	return tracker.PartDrafts(work, s.Task, id)
}

// laneOf is the lane worktree of an issue coder's session; "" for a part's step, any other role or a session without an item.
func laneOf(work, name string, part *session.Session) string {
	id, ok := coderItem(name)
	if !ok || part != nil {
		return ""
	}

	return issueflow.LaneDir(work, id)
}

// designLaneOf is the lane worktree of an issue designer step; "" for a part's step, any other session or a lane not yet made.
func designLaneOf(work, name string, part *session.Session) string {
	n, ok := tracker.ParseStepSession(name)
	if !ok || n.Role != tracker.RoleDesigner || part != nil {
		return ""
	}

	dir := issueflow.LaneDir(work, n.Item)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return ""
	}

	return dir
}

// stepLaneOf is the lane worktree of an issue step of any role; "" for a part's step, any other session or a lane not yet made.
func stepLaneOf(work, name string, part *session.Session) string {
	n, ok := tracker.ParseStepSession(name)
	if !ok || part != nil {
		return ""
	}

	dir := issueflow.LaneDir(work, n.Item)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return ""
	}

	return dir
}

// sketchOf is the ui dir of the sketch or issue lane an agent chat's open chat run works on; "" for any other session.
func sketchOf(ctx context.Context, db *sql.DB, work, name string) string {
	id, item, ok := openChatIDs(ctx, db, name)
	if !ok || name == session.AgentChatName(tracker.RoleCoder) {
		return ""
	}

	dir := issueflow.SketchDir(work, id)
	if item != 0 {
		dir = issueflow.LaneDir(work, item)
	}

	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return ""
	}

	return filepath.Join(dir, "ui")
}

// chatTreeOf is the worktree of the coder's open worktree chat run; "" for any other session.
func chatTreeOf(ctx context.Context, db *sql.DB, work, name string) string {
	id, item, ok := openChatIDs(ctx, db, name)
	if !ok || item != 0 || name != session.AgentChatName(tracker.RoleCoder) {
		return ""
	}

	dir := issueflow.SketchDir(work, id)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return ""
	}

	return dir
}

// chatTreesOf are the REPOS worktrees of the coder's open repos chat run; nil for any other session.
func chatTreesOf(ctx context.Context, db *sql.DB, p *paths.Paths, name string) []string {
	if name != session.AgentChatName(tracker.RoleCoder) || db == nil {
		return nil
	}

	var words string

	err := db.QueryRowContext(ctx, `SELECT sketch FROM area_run WHERE area = ? AND kind = ? AND ended = 0 AND item = 0`,
		tracker.RoleCoder, area.KindChat).Scan(&words)
	if err != nil {
		return nil
	}

	var dirs []string

	for _, c := range tasks.ParseChatTrees(p.Repos, words) {
		dirs = append(dirs, filepath.Join(p.Repos, c.Repo, ".claude", "worktrees", c.Branch))
	}

	return dirs
}

// openChatIDs is the id and item of the open chat run of the agent an agent chat session talks to; ok is false for any other session.
func openChatIDs(ctx context.Context, db *sql.DB, name string) (id, item int64, ok bool) {
	agent, isAgent := session.AgentChatOf(name)
	if !isAgent || db == nil {
		return 0, 0, false
	}

	err := db.QueryRowContext(ctx, `SELECT id, item FROM area_run WHERE area = ? AND kind = ? AND ended = 0`, agent, area.KindChat).
		Scan(&id, &item)
	if err != nil {
		return 0, 0, false
	}

	return id, item, true
}

// chatRunOf is the absolute run dir of an agent chat's open chat run; "" for any other session.
func chatRunOf(ctx context.Context, db *sql.DB, root, name string) string {
	id, _, ok := openChatIDs(ctx, db, name)
	if !ok {
		return ""
	}

	agent, _ := session.AgentChatOf(name)

	return filepath.Join(root, sandboxset.RunDir(filepath.Base(agent), fmt.Sprintf("chat-%d", id)))
}

// hookBash is the Bash policy hook: unreadable config or input exits 2; a database that does not open only costs the audit.
func hookBash(ctx context.Context, root string, parser func() (*config.YAML, error)) error {
	start := time.Now()

	h, err := openHookBash(root, parser)
	if err != nil {
		return exitError{err, hookBlock}
	}

	if h.db != nil {
		defer func() { _ = h.db.Close() }()
	}

	addr, err := h.web.Address()
	if err != nil {
		return exitError{err, hookBlock}
	}

	env := judgeEnv(ctx, h, addr, os.Getenv(session.Env))
	env.Start = start

	step := partStep(ctx, h.paths, h.db, os.Getenv(session.Env))
	if step != nil {
		env.Worktree = step.Cwd
		env.Drafts = draftsOf(h.paths.Work, os.Getenv(session.Env), step)
		env.Frozen = tasks.Frozen(ctx, h.db, step.Task, step.Repo, step.Branch, step.Cwd)
	}

	env.RootStep = rootStep(ctx, h.paths, h.db, os.Getenv(session.Env))
	env.Lane = laneOf(h.paths.Work, os.Getenv(session.Env), step)

	env.DesignLane = designLaneOf(h.paths.Work, os.Getenv(session.Env), step)
	if env.DesignLane != "" {
		env.DesignSweep = preview.SweepDir(h.paths.Work, filepath.Base(env.DesignLane))
		env.DesignDump = issueflow.DumpDir(h.paths.Work, filepath.Base(env.DesignLane))
	}

	if env.RootStep {
		env.StepLane = stepLaneOf(h.paths.Work, os.Getenv(session.Env), step)
	}

	env.Sketch = sketchOf(ctx, h.db, h.paths.Work, os.Getenv(session.Env))

	if tree := chatTreeOf(ctx, h.db, h.paths.Work, os.Getenv(session.Env)); tree != "" {
		env.ChatTree, env.Lane = tree, tree
	}

	env.ChatTrees = chatTreesOf(ctx, h.db, h.paths, os.Getenv(session.Env))

	env.ChatRun = chatRunOf(ctx, h.db, h.paths.Root, os.Getenv(session.Env))

	env.Denied, env.ClaudeDir = sessionRules(ctx, h.roles, h.paths, h.db, os.Getenv(session.Env)), claudeDir()
	cwd := func() string {
		d, _ := os.Getwd()

		return d
	}

	err = gate.BashHook(ctx, os.Stdin, os.Stdout, os.Stderr, h.rec, env, os.Getenv(session.Env), cwd)

	return failClosed(err, os.Getenv(session.Env))
}

// failClosed makes err block the call (exit 2): any error inside a session, bad input outside one.
func failClosed(err error, name string) error {
	var ec exitError

	switch {
	case err == nil, errors.As(err, &ec):
		return err
	case name != "", errors.Is(err, gate.ErrBadInput):
		return exitError{err, hookBlock}
	default:
		return err
	}
}

// bashHookParts is the slice of patrol the Bash hook needs; it runs on every call, so it builds nothing else.
type bashHookParts struct {
	roles *roles.Table
	paths *paths.Paths
	gate  *gate.Config
	web   *web.Config
	host  string
	// remoteHosts and remotePorts are what configRemoteGate answers.
	remoteHosts []string
	remotePorts []int
	rec         gate.Recorder
	db          *sql.DB
}

// judgeEnv is the Env the Bash policy judges session name's calls against before its session facts are added.
func judgeEnv(ctx context.Context, h *bashHookParts, addr, name string) gate.Env {
	env := gateEnv(ctx, h.roles, h.paths, h.gate, addr)

	env.GitLabHost, env.WebPorts, env.WebHosts = h.host, append(deniedPorts(addr, name), h.remotePorts...), h.remoteHosts

	return env
}

// openHookBash reads the hook's config; a database that does not open only costs the audit.
func openHookBash(root string, parser func() (*config.YAML, error)) (*bashHookParts, error) {
	h, err := openHookConfig(root, parser)
	if err != nil {
		return nil, err
	}

	h.db, err = store.Open(h.paths)
	if err != nil {
		h.rec = gate.BrokenAudit(err)

		return h, nil
	}

	h.rec = gate.NewAudit(h.db)

	return h, nil
}

// openHookConfig reads what the Bash policy needs of config; it opens no database.
func openHookConfig(root string, parser func() (*config.YAML, error)) (*bashHookParts, error) {
	cfg, err := parser()
	if err != nil {
		return nil, err
	}

	pc, err := config.ReadOptional(cfg, "app:paths", paths.DefaultConfig())
	if err != nil {
		return nil, err
	}

	h := &bashHookParts{}

	if h.paths, err = paths.New(paths.Root(root), pc); err != nil {
		return nil, err
	}

	k, err := config.ReadOptional(cfg, "rollouts:kube", kube.DefaultConfig())
	if err != nil {
		return nil, err
	}

	if h.gate, err = gate.NewConfig(cfg, k); err != nil {
		return nil, err
	}

	man, err := app.NewManifest()
	if err != nil {
		return nil, err
	}

	if h.roles, err = roles.New(man); err != nil {
		return nil, err
	}

	if h.web, err = patrol.ReadWeb(man, cfg); err != nil {
		return nil, err
	}

	if h.host, err = app.ForgeHost(cfg); err != nil {
		return nil, err
	}

	if h.remoteHosts, h.remotePorts, err = configRemoteGate(cfg, h.paths.Run); err != nil {
		return nil, err
	}

	return h, nil
}

// ranOutcome is how the finished Bash call on in ended; ok is false for a session patrol did not launch and for input that
// is not a Bash result with a tool use id. Result is set for a patrol command only: no other output is kept.
func ranOutcome(in io.Reader, name, root string) (toolUseID string, o gate.Outcome, ok bool) {
	var req struct {
		Event     string `json:"hook_event_name"`
		ToolName  string `json:"tool_name"`
		ToolUseID string `json:"tool_use_id"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
		ToolResponse json.RawMessage `json:"tool_response"`
		Error        string          `json:"error"`
		IsInterrupt  bool            `json:"is_interrupt"`
		DurationMS   *int64          `json:"duration_ms"`
	}

	if name == "" || json.NewDecoder(in).Decode(&req) != nil || req.ToolName != toolBash || req.ToolUseID == "" {
		return "", o, false
	}

	var resp struct {
		Stdout                   string `json:"stdout"`
		Stderr                   string `json:"stderr"`
		Interrupted              bool   `json:"interrupted"`
		BackgroundTaskID         string `json:"backgroundTaskId"`         //nolint:tagliatelle // Claude Code's field
		ReturnCodeInterpretation string `json:"returnCodeInterpretation"` //nolint:tagliatelle // Claude Code's field
		PersistedOutputSize      int64  `json:"persistedOutputSize"`      //nolint:tagliatelle // Claude Code's field
	}

	if json.Unmarshal(req.ToolResponse, &resp) != nil {
		_ = json.Unmarshal(req.ToolResponse, &resp.Stdout)
	}

	failure := req.Event == eventFailure

	switch {
	case req.IsInterrupt || resp.Interrupted:
		o.Status = gate.StatusInterrupted
	case resp.BackgroundTaskID != "":
		o.Status = gate.StatusBackground
	case failure:
		o.Status = gate.StatusFailed
	default:
		o.Status = gate.StatusOK
	}

	if req.DurationMS != nil {
		o.RunMS = sql.NullInt64{Int64: *req.DurationMS, Valid: true}
	}

	code, printed, coded := cutExitCode(req.Error)

	// A returnCodeInterpretation marks a non-zero exit reported as success, its code unknown.
	switch {
	case o.Status == gate.StatusOK && resp.ReturnCodeInterpretation == "":
		o.ExitCode = sql.NullInt64{Valid: true}
	case o.Status == gate.StatusFailed && coded:
		o.ExitCode = sql.NullInt64{Int64: code, Valid: true}
	}

	if o.Status == gate.StatusBackground {
		return req.ToolUseID, o, true
	}

	if !failure {
		o.OutputBytes = sql.NullInt64{Int64: cmp.Or(resp.PersistedOutputSize, int64(len(resp.Stdout)+len(resp.Stderr))), Valid: true}
		printed = resp.Stdout
	}

	if patrolCall(req.ToolInput.Command, root) {
		o.Result = gate.Summary(req.ToolInput.Command, printed, resp.Stderr)
	}

	return req.ToolUseID, o, true
}

// cutExitCode splits the `Exit code N` first line off a failed call's error; without one rest is the whole text.
func cutExitCode(text string) (code int64, rest string, ok bool) {
	first, after, _ := strings.Cut(text, "\n")

	n, found := strings.CutPrefix(strings.TrimSpace(first), "Exit code ")
	if !found {
		return 0, text, false
	}

	code, err := strconv.ParseInt(n, 10, 64)
	if err != nil {
		return 0, text, false
	}

	return code, after, true
}

func patrolCall(command, root string) bool {
	return strings.HasPrefix(command, "scripts/patrol ") || strings.HasPrefix(command, root+"/bin/patrol ")
}

// ranMCP is the row of the finished MCP call in in; ok is false for a session patrol did not launch and for input that
// is not an MCP result with a tool use id. Neither the response nor the error text is read.
func ranMCP(in []byte, name string) (gate.Call, bool) {
	var req struct {
		Event       string          `json:"hook_event_name"`
		ToolName    string          `json:"tool_name"`
		ToolUseID   string          `json:"tool_use_id"`
		ToolInput   json.RawMessage `json:"tool_input"`
		IsInterrupt bool            `json:"is_interrupt"`
		DurationMS  *int64          `json:"duration_ms"`
	}

	if name == "" || json.Unmarshal(in, &req) != nil || !strings.HasPrefix(req.ToolName, "mcp__") || req.ToolUseID == "" {
		return gate.Call{}, false
	}

	c := gate.Call{
		At: time.Now().Unix(), Session: name, Tool: req.ToolName, ToolUseID: req.ToolUseID, Status: gate.StatusOK,
		Command:    gate.MCPCommand(req.ToolName, req.ToolInput),
		InputBytes: sql.NullInt64{Int64: int64(len(req.ToolInput)), Valid: true},
	}

	switch {
	case req.IsInterrupt:
		c.Status = gate.StatusInterrupted
	case req.Event == eventFailure:
		c.Status = gate.StatusFailed
	}

	if req.DurationMS != nil {
		c.RunMS = sql.NullInt64{Int64: *req.DurationMS, Valid: true}
	}

	return c, true
}

// hookRan is the PostToolUse and PostToolUseFailure hook of Bash and MCP tools: it keeps how a call ended.
// It never blocks: a failure goes to stderr and the exit is 0.
func hookRan(ctx context.Context, root string, parser func() (*config.YAML, error)) error {
	name := os.Getenv(session.Env)

	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "patrol: answer:", err)

		return nil
	}

	if toolUseID, o, ok := ranOutcome(bytes.NewReader(in), name, root); ok {
		err = withStore(root, parser, func(conn *sql.DB) error { return answerCall(ctx, conn, name, toolUseID, &o) })
	} else if c, isMCP := ranMCP(in, name); isMCP {
		err = withStore(root, parser, func(conn *sql.DB) error { return gate.NewAudit(conn).Record(ctx, c) })
	}

	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "patrol: answer:", err)
	}

	return nil
}

// withStore opens the database alone, as it runs after every Bash and MCP call.
func withStore(root string, parser func() (*config.YAML, error), write func(*sql.DB) error) error {
	cfg, err := parser()
	if err != nil {
		return err
	}

	pc, err := config.ReadOptional(cfg, "app:paths", paths.DefaultConfig())
	if err != nil {
		return err
	}

	p, err := paths.New(paths.Root(root), pc)
	if err != nil {
		return err
	}

	conn, err := store.Open(p)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}

	defer func() { _ = conn.Close() }()

	return write(conn)
}

// answerCall keeps how the call ended; a `patrol db` call's result is its query's, which gate.Summary leaves empty.
func answerCall(ctx context.Context, conn *sql.DB, name, toolUseID string, o *gate.Outcome) error {
	var err error
	if o.Result == "" {
		o.Result, err = pgdb.NewRepository(conn).ResultOf(ctx, name, toolUseID)
	}

	return errors.Join(err, gate.NewAudit(conn).Answer(ctx, name, toolUseID, o))
}

package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"patrol/internal/claude"
	"patrol/internal/cmux"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

const modelOpus = "opus"

const colTitle = "title"

const mcpFlag = "--mcp-config"

// TaskChatName is the row of the research chat of task key; the planner keeps the row named key.
func TaskChatName(key string) string { return "chat-" + key }

const agentChatPrefix = "chat-agent-"

// AgentChatName is the row of the chat with agent.
func AgentChatName(agent string) string { return agentChatPrefix + agent }

// AgentChatOf is the agent a chat row talks to; false for any other name.
func AgentChatOf(name string) (agent string, ok bool) {
	agent, ok = strings.CutPrefix(name, agentChatPrefix)
	if !ok || agent == "" {
		return "", false
	}

	return agent, true
}

const reviewChatPrefix = "chat-review-"

// ReviewChatName is the row of the chat with the reviewer on review id.
func ReviewChatName(id int64) string { return reviewChatPrefix + strconv.FormatInt(id, 10) }

// ReviewChatOf is the review a chat row talks about; false for any other name.
func ReviewChatOf(name string) (id int64, ok bool) {
	rest, ok := strings.CutPrefix(name, reviewChatPrefix)
	if !ok {
		return 0, false
	}

	id, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}

	return id, true
}

// Browser is the browser a chat starts with: none, the Chrome extension, or the cmux browser tools.
type Browser string

const (
	BrowserNone   Browser = "none"
	BrowserChrome Browser = "chrome"
	BrowserCmux   Browser = "cmux"
)

// ParseBrowser is s as a Browser; "" stays the kind's default, anything but the three values is refused.
func ParseBrowser(s string) (Browser, error) {
	switch b := Browser(s); b {
	case "", BrowserNone, BrowserChrome, BrowserCmux:
		return b, nil
	}

	return "", fmt.Errorf("%w: browser %q is not none, chrome or cmux", ErrStart, s)
}

// ChatPick is what a chat launch chooses over its defaults; a zero field keeps the default.
type ChatPick struct {
	Tier    tracker.Tier
	Browser Browser
	Fresh   bool // session=new: open a new conversation instead of resuming the last
}

const (
	// fieldModel and fieldEffort name a launch's model and effort in a chat's launch words and a drift.
	fieldModel  = "model"
	fieldEffort = "effort"
	// pickBrowser is the launch word that picks the chat's browser.
	pickBrowser = "browser"
	// pickSession is the launch word that picks the conversation; only pickSessionNew is valid.
	pickSession    = "session"
	pickSessionNew = "new"
)

// ErrPick is a chat launch choice that is no model=, effort=, browser= or session=new word.
var ErrPick = errors.New("bad launch choice")

// CutPick reads the leading model=, effort=, session=new and, when browser is set, browser= words of a chat launch and returns the rest.
func CutPick(words []string, browser bool) (ChatPick, []string, error) {
	var pick ChatPick

	for len(words) > 0 {
		key, val, ok := strings.Cut(words[0], "=")
		if !ok {
			break
		}

		if err := pick.set(key, val, browser); err != nil {
			return pick, nil, fmt.Errorf("%w: %w", ErrPick, err)
		}

		words = words[1:]
	}

	return pick, words, nil
}

// set applies one key=val launch word; browser says browser= is allowed.
func (p *ChatPick) set(key, val string, browser bool) error {
	switch {
	case key == fieldModel:
		p.Tier.Model = val
	case key == fieldEffort:
		p.Tier.Effort = val
	case key == pickBrowser && browser:
		b, err := ParseBrowser(val)
		if err != nil {
			return err
		}

		p.Browser = b
	case key == pickSession && val == pickSessionNew:
		p.Fresh = true
	default:
		return fmt.Errorf("%q", key+"="+val)
	}

	return nil
}

// ChatScope keeps an agent chat's writes to a sketch's ui dir UI, a worktree chat's Tree or a repos chat's Trees.
type ChatScope struct {
	UI, Tree string
	Trees    []string
}

// chatArgs is the claude argv of a chat on mdl, its browser REPL started in dir and its writes kept to scope.
func (m *Sessions) chatArgs(role, name string, mdl Model, browser bool, dir string, scope ChatScope) ([]string, error) {
	p, err := m.chatParams(role, name, mdl, browser, dir, scope)
	if err != nil {
		return nil, err
	}

	return claude.Launch(m.roles, "", claude.Interactive, &p), nil
}

// chatParams are the launch params of a chat on mdl, its browser REPL started in dir and its writes kept to scope.
func (m *Sessions) chatParams(role, name string, mdl Model, browser bool, dir string, scope ChatScope) (claude.Params, error) {
	repl := ""
	if browser {
		repl = name
	}

	r, err := m.Resolve(&LaunchSpec{Role: role, Kind: roles.Session, Name: name, Scope: scope, Servers: mdl.MCP,
		Browser: repl, BrowserDir: dir})
	if err != nil {
		return claude.Params{}, err
	}

	return claude.Params{Cause: roles.Session, Role: r.Role, Model: mdl.Model, Effort: mdl.Effort, Name: name,
		Settings: r.Settings, MCP: r.MCP, Browser: browser}, nil
}

// freeChatName is the first chat-MMDD-HHMM[-N] name no row has.
func (m *Sessions) freeChatName(ctx context.Context) (string, error) {
	name := "chat-" + m.now().Format("0102-1504")

	for i := 2; ; i++ {
		prev, err := m.Get(ctx, name)
		if err != nil {
			return "", err
		}

		if prev == nil {
			return name, nil
		}

		name = fmt.Sprintf("chat-%s-%d", m.now().Format("0102-1504"), i)
	}
}

// NewChat opens a chat without a task in the repo root on pick, the cmux browser by default, with prompt as its first message.
func (m *Sessions) NewChat(ctx context.Context, pick ChatPick, prompt string) (string, error) {
	return m.NewChatFor(ctx, pick, prompt, nil)
}

// NewChatFor is NewChat that gives hold the chat's name before the launch; an error of hold stops it.
func (m *Sessions) NewChatFor(ctx context.Context, pick ChatPick, prompt string, hold func(name string) error) (string, error) {
	return m.newChat(ctx, pick, &Session{Cwd: m.paths.Root, Title: "new chat"}, prompt, hold)
}

// newChat is NewChatFor on s, which holds the chat's cwd, title and, to resume one, its conversation and profile.
func (m *Sessions) newChat(ctx context.Context, pick ChatPick, s *Session, prompt string, hold func(name string) error) (string, error) {
	chat := m.Models().AgentProfile(roles.Chat)

	mdl, err := chat.Pick(pick.Tier)
	if err != nil {
		return "", err
	}

	browser := cmp.Or(pick.Browser, BrowserCmux)

	name, err := m.freeChatName(ctx)
	if err != nil {
		return "", err
	}

	s.Name, s.Kind = name, KindChat
	s.Chrome, s.Browser = browser == BrowserChrome, browser == BrowserCmux

	args, err := m.chatArgs(roles.Chat, name, mdl, browser == BrowserCmux, "", ChatScope{})
	if err != nil {
		return "", err
	}

	if hold != nil {
		if herr := hold(name); herr != nil {
			return "", herr
		}
	}

	err = m.Start(ctx, s, &Launch{Args: args, Focus: true}, prompt)
	if err == nil && prompt != "" {
		err = m.settle(ctx, s)
	}

	if err != nil && !errors.Is(err, ErrRunning) {
		_, _ = m.StopIfDead(context.WithoutCancel(ctx), name, 0)
	}

	return name, err
}

// settle is ErrStart when the started claude of s exits within waits.Settle.
func (m *Sessions) settle(ctx context.Context, s *Session) error {
	if m.waits.Settle == 0 {
		return nil
	}

	deadline := time.Now().Add(m.waits.Settle)

	for {
		if !m.alive(s) {
			return fmt.Errorf("%s %w: claude exited at once", s.Name, ErrStart)
		}

		left := time.Until(deadline)
		if left <= 0 {
			return nil
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(min(stopPoll, left)):
		}
	}
}

// OpenTaskChat opens the research chat of task key on pick, with no browser by default and prompt as its first message,
// its conversation resumed when it ran before; beside a running the planner it is refused with ErrHeld.
func (m *Sessions) OpenTaskChat(ctx context.Context, key, prompt string, pick ChatPick) error {
	chat := m.Models().AgentProfile(roles.ResearchChat)

	mdl, err := chat.Pick(pick.Tier)
	if err != nil {
		return err
	}

	browser := cmp.Or(pick.Browser, BrowserNone)
	name := TaskChatName(key)
	s := &Session{Name: name, Kind: KindChat, Task: key, Cwd: m.paths.Root, Title: key,
		Chrome: browser == BrowserChrome, Browser: browser == BrowserCmux}

	prev, err := m.Get(ctx, name)
	if err != nil {
		return err
	}

	if prev != nil {
		s.ClaudeID, s.Profile = prev.ClaudeID, prev.Profile
	}

	args, err := m.chatArgs(roles.ResearchChat, name, mdl, browser == BrowserCmux, "", ChatScope{})
	if err != nil {
		return err
	}

	err = m.Start(ctx, s, &Launch{Args: args, Focus: true}, prompt)
	if err != nil && !errors.Is(err, ErrHeld) && !errors.Is(err, ErrRunning) {
		_, _ = m.StopIfDead(context.WithoutCancel(ctx), name, 0)
	}

	return err
}

// Continues says s has a conversation below context_save, which an agent chat resumes.
func (m *Sessions) Continues(s *Session) bool {
	row := *s // ContextPercent routes the row's profile in place.

	return s.ClaudeID != "" && m.ContextPercent(&row, "") < m.contextSave
}

// OpenAgentChat opens the chat with agent on mdl, resumed when Continues unless fresh; a dir gives it a browser REPL started there.
func (m *Sessions) OpenAgentChat(ctx context.Context, agent, prompt, dir string, scope ChatScope, mdl Model, fresh bool) error {
	name := AgentChatName(agent)
	s := &Session{Name: name, Kind: KindChat, Cwd: m.paths.Root, Title: agent, Browser: dir != ""}

	prev, err := m.Get(ctx, name)
	if err != nil {
		return err
	}

	if !fresh && prev != nil && m.Continues(prev) {
		s.ClaudeID, s.Profile = prev.ClaudeID, prev.Profile
	}

	if len(scope.Trees) > 0 {
		s.Profile = m.FolderProfile(scope.Trees[0])
	}

	p, err := m.chatParams(agent, name, mdl, dir != "", dir, scope)
	if err != nil {
		return err
	}

	err = m.Start(ctx, s, &Launch{Args: claude.Launch(m.roles, agent, claude.Interactive, &p), Focus: true}, prompt)
	if err != nil && !errors.Is(err, ErrRunning) {
		_, _ = m.StopIfDead(context.WithoutCancel(ctx), name, 0)
	}

	return err
}

// OpenReviewChat opens the chat with the reviewer on review id in cwd, resuming claudeID on profile when set.
func (m *Sessions) OpenReviewChat(ctx context.Context, id int64, cwd, claudeID, profile, prompt string, mdl Model) error {
	name := ReviewChatName(id)
	s := &Session{Name: name, Kind: KindChat, Cwd: cwd, Title: fmt.Sprintf("review #%d", id), ClaudeID: claudeID, Profile: profile}

	p, err := m.chatParams(roles.ReviewChat, name, mdl, false, "", ChatScope{})
	if err != nil {
		return err
	}

	defs, err := m.chatAgentsJSON("", "")
	if err != nil {
		return err
	}

	args := claude.Launch(m.roles, agentReviewer, claude.Interactive, &p)
	if defs != "" {
		args = append(args, agentsFlag, defs)
	}

	err = m.Start(ctx, s, &Launch{Args: args, Focus: true}, prompt)
	if err != nil && !errors.Is(err, ErrRunning) {
		_, _ = m.StopIfDead(context.WithoutCancel(ctx), name, 0)
	}

	return err
}

// plainChat is the chat of that name when it has no task and talks to no agent or review.
func (m *Sessions) plainChat(ctx context.Context, name string) (*Session, error) {
	if _, ok := AgentChatOf(name); ok {
		return nil, fmt.Errorf("%w: %s is an agent chat", ErrStart, name)
	}

	if _, ok := ReviewChatOf(name); ok {
		return nil, fmt.Errorf("%w: %s is a review chat", ErrStart, name)
	}

	s, err := m.Get(ctx, name)
	if err != nil || s == nil || s.Kind != KindChat {
		return nil, fmt.Errorf("%w: no chat %s", ErrStart, name)
	}

	if s.Task != "" {
		return nil, fmt.Errorf("%w: %s is the research chat of %s", ErrStart, name, s.Task)
	}

	return s, nil
}

// Retitle names a chat in its row and its cmux workspace, in patrol's its tab; Park would otherwise take the workspace's
// title over the row's.
func (m *Sessions) Retitle(ctx context.Context, name, title string) error {
	s, err := m.plainChat(ctx, name)
	if err != nil {
		return err
	}

	err = m.Set(ctx, name, map[string]any{colTitle: title})
	if err != nil {
		return err
	}

	if s.Workspace == "" {
		return nil
	}

	if w, ferr := cmux.Find(ctx, s.Workspace); ferr == nil && w.Patrol() {
		_ = cmux.RenameTab(ctx, s.Workspace, s.Surface, title)
	} else {
		_ = cmux.Rename(ctx, s.Workspace, title)
	}

	return nil
}

// Park ends a chat and keeps it for later under the title cmux gave its workspace, its own one in patrol's.
func (m *Sessions) Park(ctx context.Context, name string) error {
	s, err := m.plainChat(ctx, name)
	if err != nil {
		return err
	}

	if w, ferr := cmux.Find(ctx, s.Workspace); ferr == nil && !w.Patrol() && w.Title != "" && w.Title != name {
		_ = m.Set(ctx, name, map[string]any{colTitle: w.Title})
	}

	err = m.Set(ctx, name, map[string]any{colState: StateParked})
	if err != nil {
		return err
	}

	return m.Stop(ctx, name)
}

// Resume reopens an ended or parked chat where it stopped.
func (m *Sessions) Resume(ctx context.Context, name string) error {
	s, err := m.plainChat(ctx, name)
	if err != nil {
		return err
	}

	args, err := m.chatArgs(roles.Chat, name, m.Models().AgentProfile(roles.Chat).Model, true, "", ChatScope{})
	if err != nil {
		return err
	}

	return m.Start(ctx, s, &Launch{Args: args, Focus: true}, "")
}

// DeleteLater deletes the session after the chat close delay in a detached process, so a session can close itself.
func DeleteLater(name string, after time.Duration) error {
	cmd := exec.Command(os.Args[0], "session", "delete", name, "--after", after.String()) //nolint:gosec,noctx // our own binary, detached
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	err := cmd.Start()
	if err != nil {
		return fmt.Errorf("delete later: %w", err)
	}

	return nil
}

// ParkLater parks the chat after the chat close delay in a detached process, so a chat can park itself.
func ParkLater(name string, after time.Duration) error {
	cmd := exec.Command(os.Args[0], "session", "delete", name, //nolint:gosec,noctx // our own binary, detached
		"--after", after.String(), "--park")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	err := cmd.Start()
	if err != nil {
		return fmt.Errorf("park later: %w", err)
	}

	return nil
}

// StopLater stops the run of the session that started at run after the chat close delay in a detached process, its row kept.
func StopLater(name string, run int64, after time.Duration) error {
	cmd := exec.Command(os.Args[0], "session", "delete", name, //nolint:gosec,noctx // our own binary, detached
		"--after", after.String(), "--run", strconv.FormatInt(run, 10))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	err := cmd.Start()
	if err != nil {
		return fmt.Errorf("stop later: %w", err)
	}

	return nil
}

// StopRun stops the session when it still runs the run that started at run.
func (m *Sessions) StopRun(ctx context.Context, name string, run int64) error {
	s, err := m.Get(ctx, name)
	if err != nil || s == nil || s.StartedAt != run {
		return err
	}

	return m.Stop(ctx, name)
}

// IsChat: the name is a chat's.
func IsChat(name string) bool {
	return strings.HasPrefix(name, "chat-")
}

const closeText = "The user closed this chat from the page. Run /chat-done now as that skill describes, then end the turn; " +
	"patrol closes the chat in 30 seconds anyway."

// AskToClose has a live chat run /chat-done and waits up to wait for its run to end; false when it is unreachable or still runs.
func (m *Sessions) AskToClose(ctx context.Context, name string, wait time.Duration) (bool, error) {
	s, err := m.Get(ctx, name)
	if err != nil || s == nil || s.State != StateRunning || !m.alive(s) || s.Workspace == "" {
		return false, err
	}

	if err = m.message(ctx, s.Target(), "patrol", closeText); err != nil {
		return false, nil //nolint:nilerr // an unreachable chat is closed at once
	}

	m.Typed(ctx, s.Name, "patrol", closeText)

	return m.awaitEnd(ctx, name, s.StartedAt, wait)
}

// HandIn values of a session: the ended chat's result is handed in by a headless run, or by none.
const (
	HandInRun  = "run"
	HandInSkip = "skip"

	colHandIn = "hand_in"
)

const (
	handInText      = "This chat ended without handing in its result. Run /chat-done now as that skill describes, then end the turn."
	handInAgentText = "This chat ended without handing in its result. Answer now with the chat's closing answer as /chat-done " +
		"describes for an agent chat, in the schema of your run; run no command: patrol carries the answer out."
)

// ErrNoHandIn: the chat has no hand-in due.
var ErrNoHandIn = errors.New("no hand-in due for this chat")

// StartHandIn marks the ended chat's row as handing in and starts `patrol session hand-in` detached; the row stays running.
func (m *Sessions) StartHandIn(ctx context.Context, name, how string) error {
	err := m.Set(ctx, name, map[string]any{colHandIn: HandInRun, colStarted: m.now().Unix()})
	if err != nil {
		return err
	}

	return m.startHandIn(name, how)
}

func spawnHandIn(name, how string) error {
	cmd := exec.Command(os.Args[0], "session", "hand-in", name, "--how", how) //nolint:gosec,noctx // our own binary, detached
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// cmux's claude wrapper would otherwise hook the headless run into notifications from the caller's tab.
	cmd.Env = append(os.Environ(), "CMUX_CLAUDE_HOOKS_DISABLED=1")

	err := cmd.Start()
	if err != nil {
		return fmt.Errorf("start hand-in %s: %w", name, err)
	}

	return nil
}

// SetHandInStarter replaces the process StartHandIn spawns, for tests.
func (m *Sessions) SetHandInStarter(f func(name, how string) error) { m.startHandIn = f }

// SkipHandIn marks that the chat's end hands nothing in.
func (m *Sessions) SkipHandIn(ctx context.Context, name string) error {
	return m.Set(ctx, name, map[string]any{colHandIn: HandInSkip})
}

// HandIn resumes the ended chat's conversation headless to run /chat-done, out taking its output; a plain agent chat's
// run answers in its agent's schema instead. The row ends with the run. ErrNoHandIn: none is due.
func (m *Sessions) HandIn(ctx context.Context, name string, out io.Writer) error {
	s, err := m.awaitExit(ctx, name)
	if err != nil {
		return err
	}

	if s == nil || s.State != StateRunning || s.HandIn != HandInRun || s.ClaudeID == "" {
		return ErrNoHandIn
	}

	args, schema, err := m.handInArgs(ctx, s)
	if err != nil {
		return err
	}

	s.Workspace, s.Surface = "", ""

	ctx, cancel := context.WithTimeout(ctx, m.waits.HandIn)
	defer cancel()

	prompt := handInText
	if schema != "" {
		prompt = handInAgentText
	}

	return m.runHandIn(ctx, s, args, prompt, out)
}

// AnswerSchema is the answer schema of the plain agent chat name, "" for any other chat.
func (m *Sessions) AnswerSchema(ctx context.Context, name string) string {
	agent, ok := AgentChatOf(name)
	if !ok || m.HandInSchema == nil {
		return ""
	}

	return m.HandInSchema(ctx, agent)
}

// awaitExit rereads the row once its claude has exited, for at most StartGrace.
func (m *Sessions) awaitExit(ctx context.Context, name string) (*Session, error) {
	deadline := time.Now().Add(StartGrace)

	for {
		s, err := m.Get(ctx, name)
		if err != nil || s == nil || !m.alive(s) || !time.Now().Before(deadline) {
			return s, err
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("await exit of %s: %w", name, ctx.Err())
		case <-time.After(m.windPoll):
		}
	}
}

// handInArgs is the claude argv of the headless hand-in run: the chat's own role, agent and model, no browser or sketch;
// a plain agent chat's carries its answer schema, which it returns.
func (m *Sessions) handInArgs(ctx context.Context, s *Session) (args []string, schema string, err error) {
	role, agent := roles.ResearchChat, ""
	if a, ok := AgentChatOf(s.Name); ok {
		role, agent = a, a
	}

	profile := m.Models().AgentProfileOf(s.Name)

	mdl, err := profile.Pick(tracker.Tier{})
	if err != nil {
		return nil, "", err
	}

	p, err := m.chatParams(role, s.Name, mdl, false, "", ChatScope{})
	if err != nil {
		return nil, "", err
	}

	if schema = m.AnswerSchema(ctx, s.Name); schema != "" {
		p.Schema, p.Stream = schema, true
	}

	return claude.Launch(m.roles, agent, claude.Headless, &p), schema, nil
}

// awaitEnd polls until the run of name that started at started is over; false when wait or ctx runs out first.
func (m *Sessions) awaitEnd(ctx context.Context, name string, started int64, wait time.Duration) (bool, error) {
	tick := time.NewTicker(m.windPoll)
	timeout := time.NewTimer(wait)

	defer tick.Stop()
	defer timeout.Stop()

	for {
		select {
		case <-ctx.Done():
			return false, nil
		case <-timeout.C:
			return false, nil
		case <-tick.C:
		}

		cur, gerr := m.Get(ctx, name)
		if gerr != nil {
			return false, gerr
		}

		if cur == nil || cur.State != StateRunning || cur.StartedAt != started {
			return true, nil
		}
	}
}

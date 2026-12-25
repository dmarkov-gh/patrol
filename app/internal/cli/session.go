package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/issueflow"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// SessionCmd is `patrol session`.
type SessionCmd struct {
	Started SessionStarted `cmd:"" help:"a launch script reports the claude it is about to exec; own: records the workspace it runs in"`
	Saved   SessionSaved   `cmd:"" help:"run by a session a stop asked to save: patrol ends it after this turn"`
	Refuse  SessionRefuse  `cmd:"" help:"run by the planner a release asked to end: patrol keeps it running and fails the release with REASON"`
	Delete  SessionDelete  `cmd:"" hidden:"" help:"deletes a session after a delay, for a session that closes itself"`
	HandIn  SessionHandIn  `cmd:"" hidden:"" name:"hand-in" help:"resumes an ended chat headless to run /chat-done"`
}

// SessionStarted is `session started`.
type SessionStarted struct {
	Name string `arg:"" help:"session name"`
	PID  int    `arg:"" help:"the claude process"`
}

// Run records the launched claude.
func (c *SessionStarted) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return a.Sessions.Started(k.Context, c.Name, c.PID)
}

// SessionSaved is `session saved`: the session a stop asked saved its state, a planner's card included.
type SessionSaved struct{}

// Run ends the session after this turn.
func (c *SessionSaved) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	s, err := a.Sessions.Saved(k.Context, os.Getenv(session.Env))
	if errors.Is(err, session.ErrNotWinding) {
		return exitError{err, exitUsage}
	}

	if err != nil {
		return err
	}

	if s.Kind == session.KindPlanner {
		err = a.Tasks.CommitCard(k.Context, s.Task, "Update "+s.Task+" card")
		if err != nil {
			return err
		}
	}

	fmt.Println("saved: patrol ends this session after this turn")

	return nil
}

// SessionRefuse is `session refuse`.
type SessionRefuse struct {
	Reason string `arg:"" help:"why the release fails"`
}

// Run keeps the session running.
func (c *SessionRefuse) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	err = a.Sessions.Refuse(k.Context, os.Getenv(session.Env), c.Reason)
	if errors.Is(err, session.ErrNotWinding) {
		return exitError{err, exitUsage}
	}

	if err == nil {
		fmt.Println("refused: the release fails with your reason and this session keeps running")
	}

	return err
}

// SessionDelete is `session delete`.
type SessionDelete struct {
	Name  string        `arg:"" help:"session name"`
	After time.Duration `required:"" help:"how long to wait"`
	Only  int64         `name:"run" help:"stop only the run that started at this time and keep the row"`
	Park  bool          `help:"park the chat instead of deleting it"`
}

// Run deletes the session after the delay, or with --run only stops that run, or with --park parks the chat.
func (c *SessionDelete) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	time.Sleep(c.After)

	if c.Park {
		return a.Sessions.Park(k.Context, c.Name)
	}

	if c.Only != 0 {
		return a.Sessions.StopRun(k.Context, c.Name, c.Only)
	}

	return a.Sessions.Delete(k.Context, c.Name)
}

// SessionHandIn is `session hand-in`.
type SessionHandIn struct {
	Name string `arg:"" help:"chat session name"`
	How  string `required:"" help:"how the chat ended, for the journal"`
}

// Run resumes the ended chat headless to hand in its result, a plain agent chat's typed answer then closing it through
// the executor; a research chat's end is journaled after it.
func (c *SessionHandIn) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	log, err := c.handIn(k, a)
	if errors.Is(err, session.ErrNoHandIn) {
		return nil
	}

	s, gerr := a.Sessions.Get(k.Context, c.Name)
	if _, agent := session.AgentChatOf(c.Name); agent && gerr == nil && s != nil {
		if log != "" {
			err = errors.Join(err, handInClose(k, a, s, log))
		}

		err = errors.Join(err, a.Sessions.SkipHandIn(k.Context, c.Name))
	}

	if gerr != nil || s == nil {
		return errors.Join(err, gerr)
	}

	if s.State == session.StateRunning {
		err = errors.Join(err, a.Sessions.Ended(k.Context, c.Name))
	}

	if s.Task == "" {
		return err
	}

	return errors.Join(err, a.Tasks.LogExit(k.Context, s, "patrol", c.How))
}

// handIn runs the hand-in, a plain agent chat's output into the log it returns, "" for any other chat.
func (c *SessionHandIn) handIn(k *Ctx, a *app.App) (string, error) {
	agent, ok := session.AgentChatOf(c.Name)
	if !ok || a.Sessions.AnswerSchema(k.Context, c.Name) == "" {
		return "", a.Sessions.HandIn(k.Context, c.Name, os.Stdout)
	}

	run, err := openChatRun(k.Context, &area.Runs{DB: a.DB, Now: time.Now}, agent)
	if err != nil {
		return "", err
	}

	log := issueflow.AreaLog(a.Paths.Run, agent, run.ID)
	if err = os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		return "", fmt.Errorf("hand-in log: %w", err)
	}

	f, err := os.Create(log)
	if err != nil {
		return "", fmt.Errorf("hand-in log: %w", err)
	}

	defer func() { _ = f.Close() }()

	return log, a.Sessions.HandIn(k.Context, c.Name, f)
}

// handInClose closes the agent chat s with the typed answer its hand-in log ends with; no answer leaves it closed
// without a result.
func handInClose(k *Ctx, a *app.App, s *session.Session, log string) error {
	out, _, ok := area.Result(log)
	if !ok {
		return nil
	}

	agent, _ := session.AgentChatOf(s.Name)

	raw, err := json.Marshal(out)
	if err != nil {
		return fmt.Errorf("hand-in answer: %w", err)
	}

	_, err = agentChatHandover(k.Context, k, a, s, agent, string(raw))

	return err
}

// detach reruns patrol with args in the background, outside the calling session.
func detach(args ...string) error {
	cmd := exec.Command(os.Args[0], args...) //nolint:gosec,noctx // our own binary, outlives the caller
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, session.Env+"=") })
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start detached patrol: %w", err)
	}

	return nil
}

// SayCmd is `patrol say`: it messages a session patrol launched; the sender is this session, or `user` outside one.
type SayCmd struct {
	Name string `arg:"" help:"session name"`

	Message
}

// Run delivers or queues the message.
func (c *SayCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	s, err := sayTarget(k.Context, a, c.Name)
	if err != nil {
		return err
	}

	sender, err := saySender(k.Context, a, k.caller())
	if err != nil {
		return err
	}

	text, err := c.required(a.Paths.Work)
	if err != nil {
		return err
	}

	note := isNote(a, s, sender)

	now, err := sendSay(k.Context, a, note, c.Name, sender, text)
	if err != nil {
		return err
	}

	switch {
	case now:
		fmt.Printf("delivered to %s\n", c.Name)
	case note:
		fmt.Printf("queued for %s: %s\n", c.Name, noteNotice(k.Context, a, c.Name))
	default:
		fmt.Printf("queued for %s (%s): it gets the message when it next runs\n", c.Name, s.State)
	}

	return nil
}

// isNote: the user's message to a task's planner is a note, which the task's Activity shows as the user's own.
func isNote(a *app.App, target *session.Session, sender string) bool {
	return sender == userSender && target.Kind == session.KindPlanner && target.Task != "" && a.Tasks != nil
}

// sendSay sends the message, as the user's note to the task's planner when note is set.
func sendSay(ctx context.Context, a *app.App, note bool, name, sender, text string) (bool, error) {
	if note {
		return a.Tasks.Note(ctx, name, text)
	}

	return a.Sessions.Say(ctx, name, sender, text)
}

// noteNotice says what becomes of a note the planner did not take at once, by the task's call state.
func noteNotice(ctx context.Context, a *app.App, key string) string {
	state, _ := a.Tasks.CallState(ctx, key)

	switch state {
	case tasks.CallLocked:
		return "the research chat holds the task: the planner gets this message after the chat closes"
	case tasks.CallReady:
		return "the planner starts on this message"
	case tasks.CallWaiting:
		return "the planner is waiting for an answer: it gets this message at once"
	case tasks.CallRunning:
		return "the planner is working: it gets this message at its next question or next run"
	}

	return "the planner is not running: the message waits for its next start"
}

func sayTarget(ctx context.Context, a *app.App, target string) (*session.Session, error) {
	s, err := a.Sessions.Get(ctx, target)
	if err != nil {
		return nil, err
	}

	if s == nil {
		return nil, exitError{fmt.Errorf("no session %s", target), exitUsage}
	}

	if s.Caller == tracker.AuthorDeputy {
		return nil, exitError{fmt.Errorf("%s judges an ask for the deputy and takes no messages", target), exitUsage}
	}

	return s, nil
}

// saySender is this session, or `user` outside one.
func saySender(ctx context.Context, a *app.App, who caller) (string, error) {
	sender := who.session
	if sender == "" {
		return userSender, nil
	}

	from, err := a.Sessions.Get(ctx, sender)
	if err != nil || from == nil {
		return "", exitError{fmt.Errorf("unknown sender %s", sender), exitUsage}
	}

	return sender, nil
}

// ChatCmd is `patrol chat`.
type ChatCmd struct {
	Done     ChatDone     `cmd:"" write:"" help:"closes the chat after this turn: -f FILE in a research chat hands the result to the task, -f FILE in an agent chat shows it in the agent's banter, KEY in a chat that became task KEY commits the task's card and ends it (a repos chat: the second such call), nothing in any other chat parks it"`
	Research ChatResearch `cmd:"" write:"" help:"inside a chat that wrote _work/tasks/research/SLUG/report.md: links the report to this chat's conversation, which the page's Continue opens; a chat without a task is also named \"research: SLUG\" and stays open"`
}

func chatName(who caller) (string, error) {
	n := who.session
	if !session.IsChat(n) {
		return "", exitError{errors.New("not a chat session"), exitUsage}
	}

	return n, nil
}

// ChatDone is `chat done`.
type ChatDone struct {
	Key  TaskKey `arg:"" optional:"" help:"the task a plain chat became"`
	File string  `short:"f" placeholder:"FILE" help:"the result, a path from the current directory inside _work/"`
}

// Run hands the chat over by its kind and ends it after this turn.
func (c *ChatDone) Run(k *Ctx) error {
	n, err := chatName(k.caller())
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	s, err := a.Sessions.Get(k.Context, n)
	if err != nil {
		return err
	}

	if s == nil || s.Kind != session.KindChat {
		return exitError{fmt.Errorf("no chat %s", n), exitUsage}
	}

	closeChat, err := c.handOver(k, a, s)
	if err != nil || closeChat == nil {
		return err
	}

	return closeChat()
}

// handOver stores the chat's result and returns the call that ends the chat, nil for one that stays open.
func (c *ChatDone) handOver(k *Ctx, a *app.App, s *session.Session) (func() error, error) {
	if agent, ok := session.AgentChatOf(s.Name); ok {
		if run, trees := reposChatRun(k.Context, a, agent); len(trees) > 0 {
			return c.reposHandover(k.Context, a, s, &run, trees)
		}

		text, err := c.result(a, "")
		if err != nil {
			return nil, err
		}

		return agentChatHandover(k.Context, k, a, s, agent, text)
	}

	if s.Task != "" {
		text, err := c.result(a, s.Task)
		if err != nil {
			return nil, err
		}

		return taskChatHandover(k.Context, a, s, text)
	}

	if c.File != "" {
		return nil, exitError{errors.New("a chat without a task keeps no result: run chat done without -f"), exitUsage}
	}

	if c.Key == "" {
		fmt.Println("parked: patrol parks this chat after this turn")

		return func() error { return session.ParkLater(s.Name, a.Sessions.CloseDelay()) }, nil
	}

	if err := commitChatCard(k.Context, a, string(c.Key)); err != nil {
		return nil, err
	}

	if err := a.Tasks.Log(k.Context, string(c.Key), "chat", "from "+s.Name); err != nil {
		return nil, err
	}

	if err := takeChatRequests(k.Context, a, s.Name, string(c.Key)); err != nil {
		return nil, err
	}

	return func() error { return session.DeleteLater(s.Name, a.Sessions.CloseDelay()) }, nil
}

// takeChatRequests marks the requests the chat holds taken by task key and prints them.
func takeChatRequests(ctx context.Context, a *app.App, chat, key string) error {
	ids, err := a.Instructions.TakeChat(ctx, chat, key)
	if err != nil {
		return err
	}

	for _, id := range ids {
		fmt.Printf("request #%d taken by %s\n", id, key)
	}

	return nil
}

func commitChatCard(ctx context.Context, a *app.App, key string) error {
	return a.Tasks.CommitCard(ctx, key, "Update "+key+" card")
}

// reposChatRun is the agent's open chat run and the REPOS worktrees it was launched on; no trees for any other chat.
func reposChatRun(ctx context.Context, a *app.App, agent string) (area.Run, []tasks.ChatTree) {
	run, err := openChatRun(ctx, &area.Runs{DB: a.DB, Now: time.Now}, agent)
	if err != nil {
		return run, nil
	}

	return run, tasks.ParseChatTrees(a.Paths.Repos, run.Sketch)
}

const reposChatDoneMsg = "a repos chat closes with chat done KEY, KEY the task /task-new filed: it hands the chat's " +
	"worktrees to that task; the chat stays open"

// reposHandover hands the repos chat's worktrees to task KEY and keeps it open; a second call for that KEY closes it.
func (c *ChatDone) reposHandover(ctx context.Context, a *app.App, s *session.Session, run *area.Run, trees []tasks.ChatTree) (
	func() error, error,
) {
	if c.File != "" || c.Key == "" {
		return nil, exitError{errors.New(reposChatDoneMsg), exitUsage}
	}

	key := string(c.Key)

	switch run.Output.Report {
	case "":
	case "task " + key:
		return closeReposChat(ctx, a, s, key)
	default:
		return nil, exitError{fmt.Errorf("this chat was handed to another task: %s", run.Output.Report), exitUsage}
	}

	adopted, err := a.Tasks.HandChatWorktrees(ctx, key, trees)
	if err != nil {
		return nil, err
	}

	printAdopted(adopted)

	text := "task " + key
	if rerr := (&area.Runs{DB: a.DB, Now: time.Now}).SetReport(ctx, run.ID, text); rerr != nil {
		return nil, rerr
	}

	if lerr := a.Tasks.Log(ctx, key, "chat", "from "+s.Name); lerr != nil {
		return nil, lerr
	}

	if rerr := recordReposResult(ctx, a, s, run, key, text); rerr != nil {
		return nil, rerr
	}

	fmt.Println("handed over to " + key + ": the chat stays open; run chat done " + key + " again last to close it")

	return nil, nil //nolint:nilnil // a chat that stays open has no closing call
}

// closeReposChat commits the card of task key and returns the call that ends its handed-over repos chat.
func closeReposChat(ctx context.Context, a *app.App, s *session.Session, key string) (func() error, error) {
	if err := commitChatCard(ctx, a, key); err != nil {
		return nil, err
	}

	fmt.Println("closed: patrol closes this chat in a few seconds")

	return func() error { return session.StopLater(s.Name, s.StartedAt, a.Sessions.CloseDelay()) }, nil
}

// result is the text of -f; a KEY other than the chat's own task is refused.
func (c *ChatDone) result(a *app.App, task string) (string, error) {
	if c.Key != "" && string(c.Key) != task {
		return "", exitError{errors.New("this chat closes without a KEY: run chat done -f FILE"), exitUsage}
	}

	return (&Message{File: c.File}).required(a.Paths.Work)
}

// ChatResearch is `chat research`.
type ChatResearch struct {
	Slug Slug `arg:"" help:"the report's directory name"`
}

// Run keeps the calling chat's conversation as the report's and names the chat after it; a task's research chat keeps
// its title.
func (c *ChatResearch) Run(k *Ctx) error {
	n, err := chatName(k.caller())
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if _, serr := os.Stat(filepath.Join(a.Paths.Work, "tasks", "research", string(c.Slug), "report.md")); serr != nil {
		return exitError{fmt.Errorf("no report: %w", serr), exitUsage}
	}

	s, err := a.Sessions.Get(k.Context, n)
	if err != nil {
		return err
	}

	if s == nil {
		return exitError{fmt.Errorf("no chat %s", n), exitUsage}
	}

	if s.Task == "" || s.Name != session.TaskChatName(s.Task) {
		if err := a.Sessions.Retitle(k.Context, n, "research: "+string(c.Slug)); err != nil {
			return err
		}
	}

	return a.Sessions.KeepReport(k.Context, string(c.Slug), s)
}

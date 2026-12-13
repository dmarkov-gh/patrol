package tasks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/checks"
	"patrol/internal/claude"
	"patrol/internal/journal"
	"patrol/internal/proc"
	"patrol/internal/roles"
	"patrol/internal/session"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

var (
	ErrNoCard   = errors.New("no card")
	ErrGone     = errors.New("task is gone")
	ErrKept     = errors.New("kept")
	ErrJiraOpen = errors.New("jira open")
	ErrNotTask  = errors.New("only NOTASK cards are dropped")
	ErrNoJira   = errors.New("a NOTASK card has no issue to release")
	ErrNoTree   = errors.New("no open worktree")
)

const jiraOpen = "Jira status is not done"

func epicCardRef(key string) string { return "[task.md](../../" + key + "/task.md)" }

// takeInProgress moves a startable issue to the start status in Jira and on the card; a failure only warns.
func (t *Tasks) takeInProgress(ctx context.Context, key string) {
	st := t.cards.Tracker().Statuses

	c, err := t.cards.Read(ctx, key)
	if err != nil || card.IsNoTask(key) || !st.IsStartable(c.Status) {
		return
	}

	err = tasktracker.Transition(ctx, t.taskTracker, key, st.Start)
	if err == nil {
		err = t.cards.Set(ctx, key, "status", st.Start)
	}

	if err != nil {
		fmt.Fprintf(t.errOut(), "patrol: %s stays %s: %v\n", key, c.Status, err)

		return
	}

	_ = t.Log(ctx, key, "jira", st.Start)
	t.commitWarn(ctx, key, "Follow Jira status of "+key)
}

// Start runs the planner headless, a new conversation that reads the card.
func (t *Tasks) Start(ctx context.Context, key, description string) error {
	if err := t.checks.Gate(ctx, t.errOut(), checks.TaskStart); err != nil {
		return err
	}

	if err := t.ChatLock(ctx, key); err != nil {
		return err
	}

	run, err := t.Run(ctx, key)
	if err != nil {
		return err
	}

	if run == tracker.RunStop {
		err = t.SetRun(ctx, key, tracker.RunAuto, actorUser)
		if err != nil && !errors.Is(err, ErrNoTask) {
			return err
		}
	}

	return t.start(ctx, key, description)
}

// Autostart is Start for the foreman's intake.
func (t *Tasks) Autostart(ctx context.Context, key string) error {
	if err := t.checks.Gate(ctx, t.errOut(), checks.TaskStart); err != nil {
		return err
	}

	return t.start(ctx, key, "")
}

const (
	// CallReady: the next note or answer to the task starts its planner. CallRunning: a planner run is going.
	// CallWaiting: the running the planner waits for the user's answer.
	CallReady   = "ready"
	CallRunning = "running"
	CallWaiting = "waiting"
	// CallLocked: the task's research chat is open, so no planner run starts and no post is taken.
	CallLocked = "locked"

	callLogDir = "planner"
	callLog    = "call.jsonl"
)

// PlannerCommand is the slash command a planner session starts with: the skill its registry row names.
func PlannerCommand() string { return "/" + agents.Skill(roles.Planner) }

// callArgs is the claude argv of an on-call the planner run: headless, no browser, no question to ask, the MCP flags mcp.
func callArgs(tb *roles.Table, m session.Model, key, settings string, mcp []string) []string {
	return claude.Launch(tb, "", claude.Headless, &claude.Params{Cause: roles.Session, Role: roles.Planner, Model: m.Model,
		Effort: m.Effort, Name: key, Settings: settings, MCP: mcp, Stream: true})
}

// Call runs the task's planner headless for the messages waiting. It resumes the row's conversation while that is
// below contextSave percent of its window, else starts a new one from the card.
func (t *Tasks) Call(ctx context.Context, key string, contextSave int) error {
	if err := t.checks.Gate(ctx, t.errOut(), checks.TaskStart); err != nil {
		return err
	}

	err := t.ensureCardDir(key)
	if err != nil {
		return err
	}

	prompt := PlannerCommand() + " " + key + " on call: answer the messages SessionStart listed"

	err = t.detach(ctx, key, prompt, true, contextSave)
	if err != nil {
		return err
	}

	return t.Log(ctx, key, KindSession, "planner started on call")
}

// detach runs the task's planner as a headless claude, no tab; it refuses while the planner row runs. resume continues the
// row's conversation while it is below contextSave percent of its window.
func (t *Tasks) detach(ctx context.Context, key, prompt string, resume bool, contextSave int) error {
	prev, err := t.sessions.Get(ctx, key)
	if err != nil {
		return err
	}

	if resume && prev == nil {
		return fmt.Errorf("%w: no planner session for %s", ErrNoCard, key)
	}

	planner := t.sessions.Models().AgentProfile(roles.Planner).Model

	r, err := t.sessions.Resolve(&session.LaunchSpec{Role: roles.Planner, Kind: roles.Session, Name: key,
		Servers: planner.MCP, Cwd: t.paths.Root})
	if err != nil {
		return err
	}

	log := filepath.Join(t.paths.Cards(), key, callLogDir, callLog)

	err = os.MkdirAll(filepath.Dir(log), 0o755)
	if err != nil {
		return fmt.Errorf("call log dir: %w", err)
	}

	s := &session.Session{Name: key, Kind: session.KindPlanner, Task: key, Cwd: r.Cwd, Title: key}
	if resume {
		s.Profile = prev.Profile

		if t.sessions.ContextPercent(prev, log) < contextSave {
			s.ClaudeID = prev.ClaudeID
		}
	}

	err = t.sessions.Detached(ctx, s, callArgs(t.sessions.Roles(), planner, key, r.Settings, r.MCP), prompt, log, nil)
	if errors.Is(err, session.ErrHeld) {
		return errChatOpen(key)
	}

	return err
}

// Note stores the user's text and uploads as a note to the task's planner and sends it, and reports whether the planner got it at once.
func (t *Tasks) Note(ctx context.Context, key, text string, ups ...bus.Upload) (bool, error) {
	if err := t.ChatLock(ctx, key); err != nil {
		return false, err
	}

	if text == "" && len(ups) == 0 {
		return false, fmt.Errorf("%w: nothing to share", ErrShared)
	}

	id, handed, err := t.sessions.SayFiles(ctx, &bus.Row{Recipient: key, Sender: actorUser, Blocks: bus.TextBlocks(text),
		Expects: bus.ExpectsAnswer, Task: key}, ups)
	if err != nil {
		return false, err
	}

	_, err = journal.Record(ctx, t.db, &journal.Event{At: t.now().Unix(), Kind: EventComment, Actor: actorUser, Task: key,
		Text: text, Payload: journal.JSON(messagePayload{Message: id})})
	if err != nil {
		return handed, fmt.Errorf("log %s: %w", key, err)
	}

	return handed, nil
}

// CallState: locked by the research chat, waiting on an open question, running, ready for the next note, else "".
func (t *Tasks) CallState(ctx context.Context, key string) (string, error) {
	err := t.ChatLock(ctx, key)
	if errors.Is(err, ErrChatOpen) {
		return CallLocked, nil
	}

	if err != nil {
		return "", err
	}

	return t.hqCallState(ctx, key)
}

// hqCallState is CallState by the task's planner row.
func (t *Tasks) hqCallState(ctx context.Context, key string) (string, error) {
	s, err := t.sessions.Get(ctx, key)
	if err != nil || s == nil || s.Kind != session.KindPlanner {
		return "", err
	}

	if s.State == session.StateRunning {
		open, oerr := t.openAsk(ctx, key)
		if oerr != nil {
			return "", oerr
		}

		if open {
			return CallWaiting, nil
		}

		return CallRunning, nil
	}

	if s.State != session.StateEnded {
		return "", nil
	}

	stopped, err := t.Stopped(ctx, key)
	if err != nil || stopped {
		return "", err
	}

	return CallReady, nil
}

func (t *Tasks) start(ctx context.Context, key, description string) error {
	err := t.ensureTask(ctx, key)
	if err != nil {
		return err
	}

	err = t.ensureCardDir(key)
	if err != nil {
		return err
	}

	err = t.detach(ctx, key, strings.TrimSpace(PlannerCommand()+" "+key+" "+description), false, 0)
	if err != nil {
		return err
	}

	t.takeInProgress(ctx, key)

	return t.Log(ctx, key, KindSession, "planner started")
}

// Clear clears the planner's context and reruns /task-start, at once when it is idle, else at its turn end, and reports
// which.
func (t *Tasks) Clear(ctx context.Context, key string) (bool, error) {
	if _, err := os.Stat(t.cardPath(key)); err != nil {
		return false, fmt.Errorf("%w for %s", ErrNoCard, key)
	}

	s, err := t.sessions.Get(ctx, key)
	if err != nil {
		return false, err
	}

	if s == nil {
		return false, fmt.Errorf("%w: no planner session for %s", ErrNoCard, key)
	}

	err = t.CommitCard(ctx, key, "Update "+key+" card")
	if err != nil {
		return false, err
	}

	now, err := t.sessions.RequestClear(ctx, key)
	if err != nil {
		return false, err
	}

	note := "context clear: queued for turn end"
	if now {
		note = "context clear: running now"
	}

	return now, t.Log(ctx, key, KindSession, note)
}

// Stop has the task's planner end at its turn end, its workspace and tabs staying; part steps keep running.
func (t *Tasks) Stop(ctx context.Context, key string) error {
	names, err := t.sessionNames(ctx, key)
	if err != nil || len(names) == 0 {
		return err
	}

	err = t.sessions.Wind(ctx, names, t.Ended(ctx))
	if err != nil {
		return err
	}

	return t.Log(ctx, key, KindSession, "stopped")
}

// Ended journals a task session a stop ended.
func (t *Tasks) Ended(ctx context.Context) func(session.Session, bool) {
	return func(s session.Session, midTurn bool) {
		text := "stopped by patrol"
		if midTurn {
			text = "stopped mid-turn by patrol"
		}

		switch s.Kind {
		case session.KindPlanner:
			_ = t.Log(ctx, s.Task, KindSession, "Planner "+text)
		case session.KindRollout, session.KindChat, session.KindStep:
		}
	}
}

// LogExit journals, as who, a planner or a research chat that ended without a stop of patrol's; how is the verb it ends with.
func (t *Tasks) LogExit(ctx context.Context, s *session.Session, who, how string) error {
	switch s.Kind {
	case session.KindPlanner:
		return t.LogAs(ctx, s.Task, KindSession, who, "Planner "+how)
	case session.KindChat:
		if s.Task != "" {
			return t.chatClosed(ctx, s, who, how)
		}
	case session.KindRollout, session.KindStep:
	}

	return nil
}

// Restart stops the task and starts its planner anew from the card.
func (t *Tasks) Restart(ctx context.Context, key string) error {
	if err := t.ChatLock(ctx, key); err != nil {
		return err
	}

	err := t.Stop(ctx, key)
	if err != nil {
		return err
	}

	return t.Start(ctx, key, "")
}

// Force has a running stop of the task end its sessions now.
func (t *Tasks) Force(ctx context.Context, key string) (int64, error) {
	names, err := t.sessionNames(ctx, key)
	if err != nil {
		return 0, err
	}

	return t.sessions.Force(ctx, names)
}

func (t *Tasks) sessionNames(ctx context.Context, key string) ([]string, error) {
	list, err := t.sessions.List(ctx, `task_key = ? AND kind = ? AND state = ?`, key, session.KindPlanner, session.StateRunning)
	if err != nil {
		return nil, err
	}

	names := make([]string, len(list))
	for i := range list {
		s := &list[i]

		names[i] = s.Name
	}

	return names, nil
}

// kill ends the task's planner and its parts' steps at once.
func (t *Tasks) kill(ctx context.Context, key string) error {
	list, err := t.sessions.List(ctx, `task_key = ? AND kind IN (?, ?, ?)`, key, session.KindPlanner, session.KindStep, session.KindChat)
	if err != nil {
		return err
	}

	var errs []error

	for i := range list {
		s := &list[i]

		errs = append(errs, t.sessions.Stop(ctx, s.Name))
	}

	return errors.Join(errs...)
}

// Drop deletes a NOTASK card and its sessions; worktrees and branches stay.
func (t *Tasks) Drop(ctx context.Context, key string) error {
	if !card.IsNoTask(key) {
		return fmt.Errorf("%s: %w", key, ErrNotTask)
	}

	if _, err := os.Stat(filepath.Join(t.paths.Cards(), key)); err != nil && !t.Known(ctx, key) {
		return fmt.Errorf("%w for %s", ErrNoCard, key)
	}

	if err := t.ChatLock(ctx, key); err != nil {
		return err
	}

	err := t.kill(ctx, key)
	if err != nil {
		return err
	}

	return t.remove(ctx, key, "Drop "+key+" card", nil)
}

// Known reports whether the task has a row.
func (t *Tasks) Known(ctx context.Context, key string) bool {
	var n int

	return t.db.QueryRowContext(ctx, `SELECT count(*) FROM task WHERE key = ?`, key).Scan(&n) == nil && n > 0
}

// ensureCardDir creates the card dir and refreshes its mtime so SweepEmpty does not take a restarted task's dir as old.
func (t *Tasks) ensureCardDir(key string) error {
	dir := filepath.Join(t.paths.Cards(), key)

	err := os.MkdirAll(dir, 0o755)
	if err != nil {
		return fmt.Errorf("card dir: %w", err)
	}

	now := t.now()

	err = os.Chtimes(dir, now, now)
	if err != nil {
		return fmt.Errorf("touch card dir: %w", err)
	}

	return nil
}

// EmptyKeep is the default of tasks.empty_keep: how long a task dir stays empty before SweepEmpty drops it.
const EmptyKeep = 24 * time.Hour

// EmptyDirs lists the task dirs SweepEmpty would drop: empty for a day, held by nothing and untracked in _work.
func (t *Tasks) EmptyDirs(ctx context.Context) ([]string, error) {
	entries, err := os.ReadDir(t.paths.Cards())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read work: %w", err)
	}

	var keys []string

	for _, e := range entries {
		if !t.emptyStale(e) {
			continue
		}

		free, serr := t.sweepable(ctx, e.Name())
		if serr != nil {
			return keys, serr
		}

		if free {
			keys = append(keys, e.Name())
		}
	}

	return keys, nil
}

// sweepable: no session or worktree holds the task and git does not track its dir.
func (t *Tasks) sweepable(ctx context.Context, key string) (bool, error) {
	busy, err := t.busy(ctx, key)
	if err != nil || busy {
		return false, err
	}

	tracked, err := t.workGit(ctx, "ls-files", argsEnd, "tasks/"+key)
	if err != nil {
		return false, err
	}

	return strings.TrimSpace(tracked) == "", nil
}

// SweepEmpty drops task dirs empty for a day and untracked in _work, with their rows; it keeps no debrief and no journal.
func (t *Tasks) SweepEmpty(ctx context.Context) ([]string, error) {
	entries, err := os.ReadDir(t.paths.Cards())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read work: %w", err)
	}

	var swept []string

	for _, e := range entries {
		key := e.Name()
		if !t.emptyStale(e) {
			continue
		}

		gone, err := t.sweepDir(ctx, key)
		if err != nil {
			return swept, err
		}

		if gone {
			swept = append(swept, key)
		}
	}

	return swept, nil
}

// emptyStale: a task dir left empty for a day.
func (t *Tasks) emptyStale(e os.DirEntry) bool {
	key := e.Name()
	if !e.IsDir() || !taskKey.MatchString(key) {
		return false
	}

	info, err := e.Info()
	if err != nil || t.now().Sub(info.ModTime()) < cmp.Or(t.emptyKeep, EmptyKeep) {
		return false
	}

	inner, err := os.ReadDir(filepath.Join(t.paths.Cards(), key))

	return err == nil && len(inner) == 0
}

// sweepDir removes an empty task dir and forgets the task unless a session or worktree holds it or git tracks the dir;
// a task that turned busy meanwhile gets its dir back.
func (t *Tasks) sweepDir(ctx context.Context, key string) (bool, error) {
	free, err := t.sweepable(ctx, key)
	if err != nil || !free {
		return false, err
	}

	if os.Remove(filepath.Join(t.paths.Cards(), key)) != nil {
		return false, nil //nolint:nilerr // a non-empty dir is kept, not an error
	}

	busy, err := t.busy(ctx, key)
	if err != nil {
		return false, err
	}

	if busy {
		_ = os.MkdirAll(filepath.Join(t.paths.Cards(), key), 0o755)

		return false, nil
	}

	if err := t.forget(ctx, key); err != nil {
		return false, err
	}

	return true, nil
}

// busy: a running session of the task or a worktree row holds it.
func (t *Tasks) busy(ctx context.Context, key string) (bool, error) {
	var n int

	err := t.db.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM session WHERE state = ?2 AND (name IN (?1, 'chat-' || ?1) OR name LIKE ?1 || ':%'))
			+ (SELECT count(*) FROM item WHERE kind = 'part' AND task = ?1)`, key, session.StateRunning).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("sweep %s: %w", key, err)
	}

	return n > 0, nil
}

func command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir

	return cmd
}

// runHeld runs a command through proc.RunHeld; waitDelay holds while groups are not held.
func runHeld(ctx context.Context, dir string, stdout, stderr io.Writer, waitDelay time.Duration, args ...string) error {
	return proc.RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		cmd := command(ctx, dir, args...)
		cmd.Stdout, cmd.Stderr, cmd.WaitDelay = stdout, stderr, waitDelay

		return cmd
	})
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return proc.Git(ctx, dir, args...)
}

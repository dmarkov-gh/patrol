package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"patrol/internal/agents"
	"patrol/internal/awake"
	"patrol/internal/bus"
	"patrol/internal/cmux"
	"patrol/internal/launch"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/roles"
	"patrol/internal/store"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

const (
	colPID       = "pid"
	colPIDStart  = "pid_start"
	colWorkspace = "workspace"
)

const (
	colState   = "state"
	colEndedAt = "ended_at"
	colStarted = "started_at"
	colSurface = "surface"
	colWind    = "wind"
	colClear   = "clear"

	clearReady    = "ready"
	clearClearing = "clearing"

	colWindNote = "wind_note"
)

const (
	stopPoll        = 300 * time.Millisecond
	uuidLen         = 16
	uuidVersion4    = 0x40
	uuidVariant     = 0x80
	uuidVersionMask = 0x0f
	uuidVariantMask = 0x3f
)

type (
	Session struct {
		Name      string `json:"name"`
		Kind      Kind   `json:"kind"`
		Task      string `json:"task,omitempty"`
		Repo      string `json:"repo,omitempty"`
		Branch    string `json:"branch,omitempty"`
		Cwd       string `json:"-"`
		ClaudeID  string `json:"-"`
		Workspace string `json:"workspace,omitempty"`
		Surface   string `json:"surface,omitempty"`
		PID       int    `json:"-"`
		PIDStart  int64  `json:"-"`
		State     State  `json:"state"`
		Clear     string `json:"clear,omitempty"`
		Title     string `json:"title,omitempty"`
		Chrome    bool   `json:"chrome,omitempty"`
		// Browser: the run has the cmux browser tools and `patrol cmux shot`.
		Browser   bool   `json:"-"`
		StartedAt int64  `json:"started_at"`
		EndedAt   int64  `json:"-"`
		BusyAt    int64  `json:"-"`
		IdleAt    int64  `json:"-"`
		Wind      string `json:"wind,omitempty"`
		WindAt    int64  `json:"wind_at,omitempty"`
		WindNote  string `json:"-"`
		// Item is a step session's item kind.
		Item string `json:"item,omitempty"`
		// Profile is the profile it runs on, a name under profiles or a route name; Route sets it at the first launch.
		Profile string `json:"profile,omitempty"`
		// Caller is the session that called an ask run.
		Caller string `json:"caller,omitempty"`
		// HandIn is how an ended chat's result is handed in: HandInRun or HandInSkip.
		HandIn string `json:"-"`
		// Remote: the launch has Remote Control; Bridge is its claude.ai/code session id, "" until a hook reports it.
		Remote bool   `json:"-"`
		Bridge string `json:"-"`
		// CPUs is the launch's share of cores, 0 for none; not stored.
		CPUs int `json:"-"`
		// Memory is the soft GiB a check command of the launch keeps to, 0 for none; not stored.
		Memory int `json:"-"`
	}

	Sessions struct {
		paths    *paths.Paths
		db       *sql.DB
		models   *Models
		roles    *roles.Table
		profiles *Profiles
		now      func() time.Time
		// alive, message and kill reach the processes and cmux for a stop; tests replace them.
		alive   func(*Session) bool
		message func(ctx context.Context, target, from, text string) error
		kill    func(ctx context.Context, name string) error
		// holdPID keeps the Mac awake while a claude's pid lives, holdRun a while longer; tests replace them.
		holdPID, holdRun func(pid int) (func(), error)
		// holdMu guards low, nil until SetLowPower read the mode, and holds, the detached runs' holds by pid.
		holdMu sync.Mutex
		low    *bool
		holds  map[int]func()
		// readLowPower reads the mode for a CLI process, which gets no SetLowPower; tests replace it.
		readLowPower func(context.Context) bool
		// show selects a workspace and lists its tabs; focusTab focuses one.
		show     func(ctx context.Context, workspace string) ([]cmux.Surface, error)
		focusTab func(ctx context.Context, workspace, surface string) error
		// create and surfaces open a session's view in cmux; waits.Start bounds Start's wait.
		create   func(ctx context.Context, w *cmux.NewWorkspace) (string, error)
		surfaces func(ctx context.Context, workspace string) ([]cmux.Surface, error)
		// waits are the bounds and limits the sessions section sets; New takes the defaults.
		waits Waits
		// contextSave is the context percent from which an agent chat starts anew.
		contextSave int
		// transcripts is where claude keeps conversation logs; tests point it elsewhere.
		transcripts string
		launches    *launch.Store
		// startClear runs a claimed clear in a process of its own; tests replace it.
		startClear func(name string) error
		// startHandIn and runHandIn start and run an ended chat's hand-in; tests replace them.
		startHandIn func(name, how string) error
		runHandIn   func(ctx context.Context, s *Session, args []string, prompt string, out io.Writer) error
		// HandInSchema is the answer schema of agent's open plain chat, "" for a worktree or repos chat or none.
		HandInSchema func(ctx context.Context, agent string) string
		// OnLost is told of a stored conversation whose transcript is missing, which a new one replaces.
		OnLost func(ctx context.Context, s *Session, oldID, path string)
		// OnLimits is told of a detached session's final rate limits, its profile and the account logged in at launch.
		OnLimits func(ctx context.Context, profile, account string, l usage.Limits)
		// Sup starts the goroutines that end headless runs; nil only in a CLI process.
		Sup *supervise.Node
		// windPoll is how often Wind checks the sessions it ends; tests shorten it.
		windPoll time.Duration
		// shellScans caches each transcript's background shells, read up to its last complete line.
		shellMu    sync.Mutex
		shellScans map[string]*shellScan
	}

	// Launch is a claude command line run in a workspace of its own.
	Launch struct {
		Args  []string
		Focus bool
	}
)

const (
	// Env names the session to the hooks and the statusline of the claude it runs.
	Env = "PATROL_SESSION"
)

var (
	ErrRunning    = errors.New("already running")
	ErrNotRunning = errors.New("not running")
	ErrStart      = errors.New("did not start")
	ErrStop       = errors.New("did not exit")
	ErrKind       = errors.New("unknown kind")
	ErrHeld       = errors.New("held by the task's other session")
)

func kinds() []Kind {
	return []Kind{KindPlanner, KindRollout, KindChat, KindStep}
}

// NewWith is New with the grant table and the configured models.
func NewWith(p *paths.Paths, db *sql.DB, tb *roles.Table, models *Models, profiles *Profiles) *Sessions {
	m := New(p, db).WithRoles(tb)
	m.models = models.WithRoles(tb)
	m.profiles = profiles

	if profiles != nil && p != nil {
		profiles.Root, profiles.Repos = p.Root, p.Repos
	}

	return m
}

// Waits are the bounds and limits of the sessions section the manager works by.
type Waits struct {
	Start, Stop, CloseDelay, HandIn, AgentFresh time.Duration
	// Settle is how long a new chat's claude must stay alive to count as started.
	Settle        time.Duration
	ClearAttempts int
}

const startSettle = 2 * time.Second

// Configure sets the waits and limits of c.
func (m *Sessions) Configure(c *Config) {
	m.contextSave = c.ContextSave
	m.waits = Waits{Start: c.StartWait, Stop: c.StopWait, CloseDelay: c.ChatCloseDelay, HandIn: c.HandInWait,
		AgentFresh: c.AgentFresh, Settle: startSettle, ClearAttempts: c.ClearAttempts}
}

// CloseDelay is how long the turn that converted a chat may end before its workspace closes.
func (m *Sessions) CloseDelay() time.Duration { return m.waits.CloseDelay }

// HandInWait is how long the headless run that hands in an ended chat's result may take.
func (m *Sessions) HandInWait() time.Duration { return m.waits.HandIn }

// ConfigDirs are the claude config dirs of the configured profiles.
func (m *Sessions) ConfigDirs() []string { return m.profiles.ConfigDirs() }

// NamedProfiles are the profiles with their claude config dirs, one per dir.
func (m *Sessions) NamedProfiles() []NamedProfile { return m.profiles.Named() }

// ProfileOf is the profile of the named session, "" for none.
func (m *Sessions) ProfileOf(ctx context.Context, name string) string {
	if name == "" {
		return ""
	}

	s, err := m.Get(ctx, name)
	if err != nil || s == nil {
		return ""
	}

	return m.profiles.Route(s)
}

// WithRoles sets the grant table every launch of m reads, and returns m.
func (m *Sessions) WithRoles(tb *roles.Table) *Sessions {
	m.roles = tb

	return m
}

// Roles is the grant table m was built with.
func (m *Sessions) Roles() *roles.Table { return m.roles }

// Models are the configured models, the defaults when none were given.
func (m *Sessions) Models() *Models {
	if m.models == nil {
		return NewModels().WithRoles(m.roles)
	}

	return m.models
}

func New(p *paths.Paths, db *sql.DB) *Sessions {
	m := &Sessions{paths: p, db: db, now: time.Now, alive: (*Session).Alive, message: cmux.AgentMessageFrom,
		transcripts: transcriptDir(), windPoll: windEvery, launches: launch.New(db),
		holdPID: awake.Hold, holdRun: awake.HoldRun, readLowPower: readLowPower}
	m.kill = m.Stop
	m.startClear = spawnClear
	m.startHandIn, m.runHandIn = spawnHandIn, m.ExecTo
	m.show = func(ctx context.Context, ws string) ([]cmux.Surface, error) {
		if err := cmux.Select(ctx, ws); err != nil {
			return nil, err
		}

		return cmux.Surfaces(ctx, ws)
	}
	m.focusTab = cmux.FocusSurface
	m.create, m.surfaces = cmux.Create, cmux.Surfaces
	m.Configure(DefaultConfig())

	return m
}

const terminalTab = "terminal"

const columns = `name, kind, task_key, repo, branch, cwd, claude_id, workspace, surface, pid, pid_start, state, clear, title, ` +
	`chrome, browser, started_at, ended_at, busy_at, idle_at, wind, wind_at, wind_note, item_kind, profile, caller, hand_in, ` +
	`remote, bridge`

const placeholders = `?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?`

type phoneKey struct{}

// FromPhone marks ctx as a phone's command: a chat it starts runs with Remote Control.
func FromPhone(ctx context.Context) context.Context { return context.WithValue(ctx, phoneKey{}, true) }

func fromPhone(ctx context.Context) bool {
	phone, _ := ctx.Value(phoneKey{}).(bool)

	return phone
}

// SetBridge stores the claude.ai/code session id of a remote session.
func (m *Sessions) SetBridge(ctx context.Context, name, bridge string) error {
	return m.Set(ctx, name, map[string]any{"bridge": bridge})
}

func scan(row interface{ Scan(dest ...any) error }) (Session, error) {
	var s Session

	err := row.Scan(&s.Name, &s.Kind, &s.Task, &s.Repo, &s.Branch, &s.Cwd, &s.ClaudeID, &s.Workspace, &s.Surface,
		&s.PID, &s.PIDStart, &s.State, &s.Clear, &s.Title, &s.Chrome, &s.Browser, &s.StartedAt, &s.EndedAt, &s.BusyAt, &s.IdleAt, &s.Wind,
		&s.WindAt, &s.WindNote, &s.Item, &s.Profile, &s.Caller, &s.HandIn, &s.Remote, &s.Bridge)

	return s, err
}

// Get is nil for an unknown name.
func (m *Sessions) Get(ctx context.Context, name string) (*Session, error) {
	s, err := scan(m.db.QueryRowContext(ctx, `SELECT `+columns+` FROM session WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // unknown is not an error
	}

	if err != nil {
		return nil, fmt.Errorf("session %s: %w", name, err)
	}

	return &s, nil
}

// List returns the sessions matching where, a SQL condition over the session columns.
func (m *Sessions) List(ctx context.Context, where string, args ...any) ([]Session, error) {
	q := `SELECT ` + columns + ` FROM session`
	if where != "" {
		q += ` WHERE ` + where
	}

	rows, err := m.db.QueryContext(ctx, q+` ORDER BY started_at`, args...)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Session

	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}

		out = append(out, s)
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("read sessions: %w", rerr)
	}

	return out, nil
}

// rival is the name of the row that may not run beside a running s: a task's planner and its research chat exclude each other.
func rival(s *Session) string {
	if s.Task == "" || s.State != StateRunning {
		return ""
	}

	switch {
	case s.Kind == KindPlanner && s.Name == s.Task:
		return TaskChatName(s.Task)
	case s.Kind == KindChat && s.Name == TaskChatName(s.Task):
		return s.Task
	}

	return ""
}

// Put stores s; a running the planner or research chat of a task whose other one runs is refused with ErrHeld, in the same statement.
func (m *Sessions) Put(ctx context.Context, s *Session) error {
	if !slices.Contains(kinds(), s.Kind) {
		return fmt.Errorf("put session %s: %w %q", s.Name, ErrKind, s.Kind)
	}

	s.Profile = m.profiles.Route(s)
	other := rival(s)

	res, err := m.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO session (`+columns+`) SELECT `+placeholders+
			` WHERE NOT EXISTS (SELECT 1 FROM session WHERE name = ? AND state = ?)`,
		s.Name, s.Kind, s.Task, s.Repo, s.Branch, s.Cwd, s.ClaudeID, s.Workspace, s.Surface, s.PID, s.PIDStart, s.State, s.Clear,
		s.Title, s.Chrome, s.Browser, s.StartedAt, s.EndedAt, s.BusyAt, s.IdleAt, s.Wind, s.WindAt, s.WindNote, s.Item, s.Profile,
		s.Caller, s.HandIn, s.Remote, s.Bridge, other, StateRunning)
	if err != nil {
		return fmt.Errorf("put session %s: %w", s.Name, err)
	}

	if n, _ := res.RowsAffected(); n == 0 && other != "" {
		return fmt.Errorf("put session %s: %w (%s runs)", s.Name, ErrHeld, other)
	}

	return nil
}

// Set updates the named columns of a session.
func (m *Sessions) Set(ctx context.Context, name string, fields map[string]any) error {
	sets := make([]string, 0, len(fields))
	args := make([]any, 0, len(fields)+1)

	for k, v := range fields {
		sets = append(sets, k+" = ?")
		args = append(args, v)
	}

	//nolint:gosec // only consts and placeholders are joined
	_, err := m.db.ExecContext(ctx, `UPDATE session SET `+strings.Join(sets, ", ")+` WHERE name = ?`, append(args, name)...)
	if err != nil {
		return fmt.Errorf("set session %s: %w", name, err)
	}

	return nil
}

// DeleteRow drops the session's row and closes the session rows to it; it leaves a running process alone.
func (m *Sessions) DeleteRow(ctx context.Context, name string) error {
	err := store.Tx(ctx, m.db, func(ctx context.Context, tx *sql.Tx) error {
		_, cerr := bus.CloseTo(ctx, tx, bus.ChannelSession, []string{name}, bus.ReasonRecipientGone, "patrol", m.now().Unix())
		if cerr != nil {
			return cerr
		}

		_, derr := store.Exec(ctx, tx, `DELETE FROM session WHERE name = ?`, name)

		return derr
	})
	if err != nil {
		return fmt.Errorf("delete session %s: %w", name, err)
	}

	return nil
}

// Alive: its claude process still runs.
func (s *Session) Alive() bool {
	return s.PID > 0 && proc.IsClaude(s.PID, s.PIDStart)
}

// ViewsPage says s may open the read-only view of patrol's page: a running chat, with the cmux browser, of an agent
// with the area role.
func (s *Session) ViewsPage() bool {
	agent, ok := AgentChatOf(s.Name)

	return ok && s.Kind == KindChat && s.State == StateRunning && s.Browser && slices.Contains(agents.Of(agent).Roles, agents.RoleArea)
}

// pidStart is pid's process start, 0 when it cannot be read.
func pidStart(pid int) int64 {
	start, err := proc.StartTime(pid)
	if err != nil {
		return 0
	}

	return start
}

// StartGrace is how long after StartedAt a session's claude may still be starting, not yet seen as claude.
const StartGrace = time.Minute

// Starting: the row runs, its pid exists, and it started less than StartGrace ago.
func (s *Session) Starting() bool {
	return s.State == StateRunning && s.PID > 0 && syscall.Kill(s.PID, 0) == nil &&
		time.Since(time.Unix(s.StartedAt, 0)) < StartGrace
}

// Started records the pid and tab (CMUX_SURFACE_ID) a launch script reports; own also records the workspace.
func (m *Sessions) Started(ctx context.Context, name string, pid int) error {
	fields := map[string]any{colPID: pid, colPIDStart: pidStart(pid), colState: StateRunning, colStarted: m.now().Unix(), colEndedAt: 0}

	if ws := os.Getenv("CMUX_WORKSPACE_ID"); ws != "" {
		fields[colWorkspace] = ws
	}

	if sf := os.Getenv("CMUX_SURFACE_ID"); sf != "" {
		fields[colSurface] = sf
	}

	return m.Set(ctx, name, fields)
}

// Start runs s with l, keeping its row: claude_id resumes it when set, else a new id is given.
func (m *Sessions) Start(ctx context.Context, s *Session, l *Launch, prompt string) error {
	s.Remote, s.Bridge = s.Kind == KindChat && fromPhone(ctx), ""

	args, err := m.idleArgs(ctx, s, l.Args, prompt)
	if err != nil {
		return err
	}

	script, err := m.script(s.Name, m.configDir(s), s.Cwd, args)
	if err != nil {
		return err
	}

	s.PID, s.PIDStart = 0, 0
	s.State, s.StartedAt, s.EndedAt, s.Clear, s.BusyAt, s.IdleAt, s.Wind, s.WindAt = StateRunning, m.now().Unix(), 0, "", 0, 0, "", 0
	s.Surface, s.WindNote, s.HandIn = "", "", ""

	err = m.Put(ctx, s)
	if err != nil {
		return err
	}

	m.noteLaunch(ctx, s, args, "")

	// The shell in a workspace may be nushell, so it only ever runs `zsh FILE`.
	noWorkspace, err := m.openView(ctx, s, l, "zsh "+quote(script))
	if noWorkspace {
		return m.wait(ctx, s)
	}

	if err != nil {
		return err
	}

	fields := map[string]any{colWorkspace: s.Workspace}
	if s.Surface != "" {
		fields[colSurface] = s.Surface
	}

	err = m.Set(ctx, s.Name, fields)
	if err != nil {
		return err
	}

	return m.wait(ctx, s)
}

// ForkScript writes the launch file of a user's shell: cd, profile's config dir (unset when empty), the before
// commands, then argv with name as its session, which gets no session row.
func (m *Sessions) ForkScript(name, profile, cwd string, argv []string, before ...string) (string, error) {
	lines := append(slices.Clone(before), "export "+Env+"="+quote(name), quoteAll(argv))
	body := "cd " + quote(cwd) + " || exit 1\n" + configDirLine(m.profiles.Dir(profile)) + strings.Join(lines, "\n") + "\n"

	return m.writeLaunch(name, ".zsh", body)
}

// Target is where agent messages go: the session's tab, else its workspace.
func (s *Session) Target() string {
	if s.Surface != "" {
		return s.Surface
	}

	return s.Workspace
}

// idArgs resumes s's conversation, or gives a new id (lost: the stored one had no log).
func idArgs(s *Session, log string, args []string) (out []string, lost bool) {
	if s.ClaudeID != "" {
		if _, err := os.Stat(log); err == nil {
			return append(args, "--resume", s.ClaudeID), false
		}

		lost = true
	}

	s.ClaudeID = newID()

	return append(args, "--session-id", s.ClaudeID), lost
}

// Exec runs s in the foreground without cmux, as a headless `claude -p` whose output goes to stdout.
func (m *Sessions) Exec(ctx context.Context, s *Session, args []string, prompt string) error {
	return m.ExecTo(ctx, s, args, prompt, os.Stdout)
}

// ExecTo is Exec with the claude's stdout written to out.
func (m *Sessions) ExecTo(ctx context.Context, s *Session, args []string, prompt string, out io.Writer) error {
	if prev, err := m.Get(ctx, s.Name); err != nil {
		return err
	} else if prev != nil && prev.Alive() {
		return fmt.Errorf("%s %w (pid %d)", s.Name, ErrRunning, prev.PID)
	}

	args, err := launchArgs(ctx, m, s, args)
	if err != nil {
		return err
	}

	s.State, s.StartedAt, s.BusyAt, s.IdleAt, s.Wind, s.WindAt = StateRunning, m.now().Unix(), 0, 0, "", 0
	s.Remote, s.Bridge = false, ""

	err = m.Put(ctx, s)
	if err != nil {
		return err
	}

	m.noteLaunch(ctx, s, args, "")

	lowPower := m.readLowPower(ctx)
	release := func() {}
	started := func(pid int) error {
		if !lowPower {
			release = m.holdAwake(m.holdPID, s.Name, pid)
		}

		return m.Set(ctx, s.Name, map[string]any{colPID: pid, colPIDStart: pidStart(pid)})
	}

	err = proc.ForegroundTo(ctx, s.Cwd, m.sessionEnv(s), started, out, proc.UtilityArgv(append(args, prompt))...)

	release()

	return errors.Join(err, m.Set(context.WithoutCancel(ctx), s.Name, map[string]any{colState: StateEnded, colEndedAt: m.now().Unix()}))
}

// launchArgs is the argv of a launch of s: args with its binary resolved, the agents and the resume flags added.
func launchArgs(ctx context.Context, m *Sessions, s *Session, args []string) ([]string, error) {
	args, err := resolveBinary(ctx, args)
	if err != nil {
		return nil, err
	}

	args, err = m.withAgents(s, args, true)
	if err != nil {
		return nil, err
	}

	args, err = m.withInstructions(s, args)
	if err != nil {
		return nil, err
	}

	return m.resumeArgs(ctx, s, args), nil
}

// resolveBinary is a copy of args with argv[0] resolved through ctx's fakes; under test a claude outside os.TempDir() is
// refused.
func resolveBinary(ctx context.Context, args []string) ([]string, error) {
	args = slices.Clone(args)
	if len(args) == 0 {
		return args, nil
	}

	claude := filepath.Base(args[0]) == "claude"
	args[0] = proc.Binary(ctx, args[0])

	if !testing.Testing() || !claude {
		return args, nil
	}

	bin, err := exec.LookPath(args[0])
	if err != nil {
		return args, nil //nolint:nilerr // exec reports the missing binary itself
	}

	if resolved, err := filepath.EvalSymlinks(bin); err == nil {
		bin = resolved
	}

	return args, proc.GuardTemp(bin)
}

// maxArgBytes is the longest argument cmux's claude wrapper takes.
const maxArgBytes = 122880

// withPrompt appends prompt to args, or returns it as stdin when it is too long for an argument.
func withPrompt(args []string, prompt string) (argv []string, stdin string) {
	if len(prompt) > maxArgBytes {
		return args, prompt
	}

	return appendPrompt(args, prompt), ""
}

// appendPrompt puts "--" before prompt, else claude parses a leading dash as an option.
func appendPrompt(args []string, prompt string) []string {
	if prompt == "" {
		return args
	}

	return append(args, "--", prompt)
}

// Detached runs a headless claude for s in the background, its output in log; the row ends when it exits, then
// onExit (if any) runs. claude_id resumes it when set, else a new id is given.
func (m *Sessions) Detached(ctx context.Context, s *Session, args []string, prompt, log string, onExit func()) error {
	if prev, err := m.Get(ctx, s.Name); err != nil {
		return err
	} else if prev != nil && m.alive(prev) {
		return fmt.Errorf("%s %w (pid %d)", s.Name, ErrRunning, prev.PID)
	}

	args, err := launchArgs(ctx, m, s, args)
	if err != nil {
		return err
	}

	s.State, s.StartedAt, s.BusyAt, s.IdleAt, s.Wind, s.WindAt = StateRunning, m.now().Unix(), 0, 0, "", 0
	s.Remote, s.Bridge = false, ""

	err = m.Put(ctx, s)
	if err != nil {
		return err
	}

	m.noteLaunch(ctx, s, args, log)

	args, stdin := withPrompt(args, prompt)

	// cmux's claude wrapper would otherwise hook a headless run into notifications from patrol's tab.
	env := append(m.sessionEnv(s), "CMUX_CLAUDE_HOOKS_DISABLED=1")

	account := m.Account(s.Profile)

	pid, wait, err := proc.Detached(s.Cwd, env, log, stdin, proc.UtilityArgv(args)...)
	if err != nil {
		return errors.Join(err, m.Ended(context.WithoutCancel(ctx), s.Name))
	}

	name, profile := s.Name, s.Profile
	// Written before the hold, so a concurrent SetLowPower cannot miss the run.
	err = m.Set(ctx, name, map[string]any{colPID: pid, colPIDStart: pidStart(pid)})
	// Never released at exit: it ends by itself after the run, also one that outlives patrol's reload.
	ended := m.holdRunFor(ctx, name, pid)

	m.Sup.Go("run "+name, supervise.Cut, func() {
		_ = wait()

		ended()
		m.endRun(context.WithoutCancel(ctx), name, pid)

		if l, ok := usage.ReadLimits(log); ok && m.OnLimits != nil {
			m.OnLimits(context.WithoutCancel(ctx), profile, account, l)
		}

		if onExit != nil {
			onExit()
		}
	})

	return err
}

// Stop ends the session's claude, killing it when SIGTERM is ignored, and closes its workspace or tab; the row stays resumable.
func (m *Sessions) Stop(ctx context.Context, name string) error {
	s, err := m.Get(ctx, name)
	if err != nil || s == nil {
		return err
	}

	err = m.shut(ctx, s)
	if err != nil {
		return err
	}

	state := StateEnded
	if s.State == StateParked {
		state = StateParked
	}

	return m.Set(ctx, name, map[string]any{colState: state, colEndedAt: m.now().Unix(),
		colWorkspace: "", colSurface: "", colPID: 0, colPIDStart: 0, colWind: ""})
}

// Hangup ends the session's claude and view but writes no state, so the SessionEnd hook and the sweep see a tab the user
// closed.
func (m *Sessions) Hangup(ctx context.Context, name string) error {
	s, err := m.Get(ctx, name)
	if err != nil || s == nil {
		return err
	}

	return m.shut(ctx, s)
}

// kill ends the claude and its tree; a live pid that is no claude, a reused one, is left alone.
func kill(s *Session, wait time.Duration) {
	if s.PID <= 1 || (syscall.Kill(s.PID, 0) == nil && !proc.IsClaude(s.PID, s.PIDStart)) {
		return
	}

	killTree(s.PID, wait)
}

// killTree: SIGTERM (docker forwards it to its container) to pid, its descendants and its group, then SIGKILL after wait.
func killTree(pid int, wait time.Duration) {
	all := append([]int{pid}, proc.Descendants(pid)...)
	pgid, err := syscall.Getpgid(pid)
	group := err != nil || pgid == pid

	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		for _, p := range all {
			_ = syscall.Kill(p, sig)
		}

		if group {
			_ = syscall.Kill(-pid, sig)
		}

		deadline := time.Now().Add(wait)
		for anyLive(all) && time.Now().Before(deadline) {
			time.Sleep(min(stopPoll, wait/10+time.Millisecond))
		}

		all = slices.DeleteFunc(all, func(p int) bool { return !live(p) })
	}
}

func live(pid int) bool { return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

func anyLive(pids []int) bool { return slices.ContainsFunc(pids, live) }

// Ended records that the session's claude exited on its own; its tab closes with it.
func (m *Sessions) Ended(ctx context.Context, name string) error {
	state := StateEnded

	if s, err := m.Get(ctx, name); err == nil && s != nil && s.State == StateParked {
		state = StateParked
	}

	return m.Set(ctx, name, map[string]any{colState: state, colEndedAt: m.now().Unix(),
		colWorkspace: "", colSurface: "", colPID: 0, colPIDStart: 0, colWind: ""})
}

// StopIfDead stops a running session whose claude exited, rereading it so a restart since the caller looked survives.
func (m *Sessions) StopIfDead(ctx context.Context, name string, grace time.Duration) (bool, error) {
	s, err := m.Get(ctx, name)
	if err != nil || s == nil || s.State != StateRunning || s.Alive() || time.Since(time.Unix(s.StartedAt, 0)) < grace {
		return false, err
	}

	return true, m.Stop(ctx, name)
}

// Delete stops the session and drops its row.
func (m *Sessions) Delete(ctx context.Context, name string) error {
	err := m.Stop(ctx, name)
	if err != nil {
		return err
	}

	return m.DeleteRow(ctx, name)
}

// endedRows is the sessions ended before the unix time but a live task's planner and chat, an agent's chat and an open item's step.
func endedRows(before int64) (from string, args []any) {
	settled := tracker.SettledStates()
	args = append(make([]any, 0, len(settled)+1), StateEnded, before)

	for _, s := range settled {
		args = append(args, s)
	}

	return `FROM session WHERE state = ? AND ended_at > 0 AND ended_at < ?
		AND NOT (kind IN ('planner', 'chat') AND task_key IN (SELECT key FROM task))
		AND NOT (kind = 'chat' AND name GLOB 'chat-agent-*')
		AND NOT (kind = 'step' AND name GLOB 'item:*' AND EXISTS (SELECT 1 FROM item
			WHERE item.id = CAST(substr(session.name, 6, instr(substr(session.name, 6) || ':', ':') - 1) AS INTEGER)
			AND item.state NOT IN (` + strings.TrimSuffix(strings.Repeat("?, ", len(settled)), ", ") + `)))`, args
}

// StaleEnded counts the rows PruneEnded drops.
func (m *Sessions) StaleEnded(ctx context.Context, before int64) (int64, error) {
	from, args := endedRows(before)

	var n int64

	err := m.db.QueryRowContext(ctx, `SELECT count(*) `+from, args...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count ended sessions: %w", err)
	}

	return n, nil
}

// PruneEnded drops the ended sessions that ended before the unix time and returns how many.
func (m *Sessions) PruneEnded(ctx context.Context, before int64) (int64, error) {
	from, args := endedRows(before)

	//nolint:gosec // from is this package's literal and placeholders
	res, err := m.db.ExecContext(ctx, `DELETE `+from, args...)
	if err != nil {
		return 0, fmt.Errorf("prune ended sessions: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune ended sessions: %w", err)
	}

	return n, nil
}

// Focus shows the terminal of the running session name: its workspace, then its own tab, so a browser tab beside it
// does not stay in front.
func (m *Sessions) Focus(ctx context.Context, name string) error {
	s, err := m.Get(ctx, name)
	if err != nil {
		return err
	}

	if s == nil || s.State != StateRunning || s.Workspace == "" {
		return fmt.Errorf("%s %w", name, ErrNotRunning)
	}

	tabs, err := m.show(ctx, s.Workspace)
	if err != nil {
		return err
	}

	surface := s.Surface
	if surface == "" {
		surface = firstTerminal(tabs)
	}

	if surface == "" {
		return nil
	}

	return m.focusTab(ctx, s.Workspace, surface)
}

// firstTerminal is the id of the leftmost terminal tab, else "".
func firstTerminal(tabs []cmux.Surface) string {
	id, at := "", 0

	for _, t := range tabs {
		if t.Type == terminalTab && (id == "" || t.Index < at) {
			id, at = t.ID, t.Index
		}
	}

	return id
}

// shut ends s's claude and closes its view.
func (m *Sessions) shut(ctx context.Context, s *Session) error {
	// A sandboxed patrol gets EPERM here and would otherwise take the live claude for dead.
	if s.PID > 0 && errors.Is(syscall.Kill(s.PID, 0), syscall.EPERM) {
		return fmt.Errorf("%s pid %d, sandboxed patrol?: %w", s.Name, s.PID, syscall.EPERM)
	}

	kill(s, m.waits.Stop)

	if s.Alive() {
		return fmt.Errorf("%s %w (pid %d)", s.Name, ErrStop, s.PID)
	}

	m.closeView(ctx, s)

	return nil
}

// endRun ends the row unless a newer run than pid's owns it: the SessionEnd hook frees it before the process exits.
func (m *Sessions) endRun(ctx context.Context, name string, pid int) {
	_, _ = m.db.ExecContext(ctx, `UPDATE session SET state = CASE state WHEN ? THEN state ELSE ? END, ended_at = ?,
		workspace = '', surface = '', pid = 0, pid_start = 0, wind = '' WHERE name = ? AND pid IN (0, ?)`,
		StateParked, StateEnded, m.now().Unix(), name, pid)
}

// resumeArgs is idArgs at s's transcript, reporting a replaced conversation.
func (m *Sessions) resumeArgs(ctx context.Context, s *Session, args []string) []string {
	old, log := s.ClaudeID, m.Transcript(s)

	args, lost := idArgs(s, log, args)
	if !lost {
		return args
	}

	if m.OnLost != nil {
		m.OnLost(ctx, s, old, log)
	} else {
		slog.Warn("conversation not found, a new one starts", "session", s.Name, "claude_id", old, "transcript", log)
	}

	return args
}

// startArgs are the claude argv of s: l's args, chrome, the conversation to resume or a new id, and the prompt.
func (m *Sessions) startArgs(ctx context.Context, s *Session, base []string, prompt string) []string {
	args := slices.Clone(base)
	if s.Chrome {
		args = append(args, "--chrome")
	}

	if s.Remote {
		args = append(args, "--remote-control", s.Name)
	}

	return appendPrompt(m.resumeArgs(ctx, s, args), prompt)
}

// idleArgs is startArgs with the agents flag, once no claude of s runs.
func (m *Sessions) idleArgs(ctx context.Context, s *Session, base []string, prompt string) ([]string, error) {
	if prev, err := m.Get(ctx, s.Name); err != nil {
		return nil, err
	} else if prev != nil && prev.Alive() {
		return nil, fmt.Errorf("%s %w (pid %d)", s.Name, ErrRunning, prev.PID)
	}

	base, err := m.withAgents(s, slices.Clone(base), false)
	if err != nil {
		return nil, err
	}

	return m.startArgs(ctx, s, base, prompt), nil
}

// openView runs input in a new workspace; noWorkspace is cmux without one to open.
func (m *Sessions) openView(ctx context.Context, s *Session, l *Launch, input string) (noWorkspace bool, err error) {
	s.Workspace, err = m.create(ctx, &cmux.NewWorkspace{Name: s.Title, Cwd: s.Cwd, Command: input, Focus: l.Focus})
	if err == nil {
		if tabs, terr := m.surfaces(ctx, s.Workspace); terr == nil {
			s.Surface = firstTerminal(tabs)
		}
	}

	return errors.Is(err, cmux.ErrNoWorkspace), err
}

func (m *Sessions) wait(ctx context.Context, s *Session) error {
	deadline := time.Now().Add(m.waits.Start)

	for time.Now().Before(deadline) {
		cur, err := m.Get(ctx, s.Name)
		if err != nil {
			return err
		}

		if cur.Alive() {
			*s = *cur

			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", s.Name, ctx.Err())
		case <-time.After(stopPoll):
		}
	}

	return fmt.Errorf("%s %w: check its workspace", s.Name, ErrStart)
}

// sessionEnv is the daemon's environment for s's claude, a stale CLAUDE_CONFIG_DIR and inherited GIT_CONFIG_COUNT/KEY_0/VALUE_0 replaced.
func (m *Sessions) sessionEnv(s *Session) []string {
	// Sandboxed Go and npm keep the shared caches; the host ones are for patrol's own builds and checks.
	env := proc.WithoutHostCaches(proc.Environ("CLAUDE_CONFIG_DIR", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0"))
	env = proc.WithGoFlag(append(env, Env+"="+s.Name), "-trimpath")

	if dir := m.configDir(s); dir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+dir)
	}

	// A part's or an issue's coder commits unsigned: signing must not block it, patrol signs the squash.
	if s.Kind == KindStep && (s.Repo != "" || s.Item == itemIssue) {
		env = append(env, proc.Unsigned()...)
	}

	if s.CPUs > 0 {
		env = proc.WithCPUs(env, s.CPUs)
	}

	return proc.WithMemory(env, s.Memory)
}

// script writes the launch file that reports its pid and execs claude in cwd with the session named in the environment
// and config dir set, unset when empty. The cd is needed: cmux may open the tab in the workspace's directory, where
// claude misses the skills.
func (m *Sessions) script(name, configDir, cwd string, args []string) (string, error) {
	patrol := filepath.Join(m.paths.Root, "bin", "patrol")

	exports := "export " + Env + "=" + quote(name) + "\n" + configDirLine(configDir)

	body := fmt.Sprintf("%s session started %s $$\ncd %s || exit 1\n%sexec %s\n",
		quote(patrol), quote(name), quote(cwd), exports, quoteAll(args))

	return m.writeLaunch(name, ".zsh", body)
}

// writeLaunch writes name's launch file with the suffix ext and returns its path.
func (m *Sessions) writeLaunch(name, ext, body string) (string, error) {
	dir := m.paths.RunPath("launch")

	err := os.MkdirAll(dir, 0o755)
	if err != nil {
		return "", fmt.Errorf("launch dir: %w", err)
	}

	file := filepath.Join(dir, strings.NewReplacer("/", "_", ":", "_").Replace(name)+ext)

	err = os.WriteFile(file, []byte(body), 0o600)
	if err != nil {
		return "", fmt.Errorf("launch file: %w", err)
	}

	return file, nil
}

// otherTerminal reports whether tabs hold a terminal other than surface.
func otherTerminal(tabs []cmux.Surface, surface string) bool {
	for _, t := range tabs {
		if t.Type == terminalTab && t.ID != surface {
			return true
		}
	}

	return false
}

// closeView closes the session's workspace, unless another terminal remains (any tab for a shared-workspace kind) or,
// for an unknown tab, it is patrol's.
func (m *Sessions) closeView(ctx context.Context, s *Session) {
	switch {
	case s.Surface != "":
		// cmux refuses to close a workspace's last tab and would leave a bare shell behind.
		tabs, err := cmux.Surfaces(ctx, s.Workspace)
		shared := s.Kind == KindPlanner

		var closeAll bool
		if shared {
			closeAll = err == nil && len(tabs) <= 1
		} else {
			closeAll = err == nil && !otherTerminal(tabs, s.Surface)
		}

		if closeAll {
			_ = cmux.CloseWorkspace(ctx, s.Workspace)
		} else {
			_ = cmux.SurfaceClose(ctx, s.Surface)
		}
	case s.Workspace != "":
		if w, err := cmux.Find(ctx, s.Workspace); err == nil && !w.Patrol() {
			_ = cmux.CloseWorkspace(ctx, s.Workspace)
		}
	}
}

func configDirLine(dir string) string {
	if dir == "" {
		return "unset CLAUDE_CONFIG_DIR\n"
	}

	return "export CLAUDE_CONFIG_DIR=" + quote(dir) + "\n"
}

func newID() string {
	b := make([]byte, uuidLen)
	_, _ = rand.Read(b)
	b[6] = (b[6] & uuidVersionMask) | uuidVersion4
	b[8] = (b[8] & uuidVariantMask) | uuidVariant

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// quote single-quotes s for zsh.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func quoteAll(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = quote(a)
	}

	return strings.Join(q, " ")
}

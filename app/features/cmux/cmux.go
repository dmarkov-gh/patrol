// Package cmux is the cmux feature: the Dock, missed turns, the workspace layout and the cmux events loop, whose events
// other features take through Subscribe.
package cmux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patrol/sdk"
	"patrol/sdk/cmux"
	"patrol/sdk/journal"
	"patrol/sdk/page"
	"patrol/sdk/session"
	"patrol/sdk/tasks"
)

// Name is the cmux feature.
const Name = "cmux"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 80

	return sdk.Entry{
		Order:    order,
		Role:     sdk.RoleTerminal,
		What:     "The cmux workspaces: the Dock, the tab layout, missed turns and cmux events",
		Icon:     sdk.IconPanelsTopLeft,
		Settings: []string{"notify_timeout", "cli_timeout", "retries", "socket_timeout", "events_timeout", "events_retry", "dock_every"},
		Grants:   grants(),
		Seats:    []sdk.Seat{{Agent: "coder"}, {Agent: "designer"}, {Agent: "lead"}, {Agent: "architect"}, {Agent: "reviewer"}},
	}
}

func grants() []sdk.Grant {
	coder := sdk.GrantSeat("coder", Name)
	chat, research := sdk.GrantSession(sdk.SessionChat), sdk.GrantSession(sdk.SessionResearchChat)
	reposChat, worktreeChat := sdk.GrantSession(sdk.SessionReposChat), sdk.GrantSession(sdk.SessionWorktreeChat)

	return []sdk.Grant{
		{Verb: "cmux get", To: []string{sdk.GrantSet(sdk.SetRead), sdk.GrantSet(sdk.SetSession)}},
		{Verb: "cmux repl eval", To: []string{coder}},
		{Verb: "cmux repl guide", To: []string{
			coder, sdk.GrantSeat("lead", Name), sdk.GrantSeat("architect", Name), sdk.GrantSeat("reviewer", Name),
		}},
		{Verb: "cmux repl url", To: []string{coder}},
		{Verb: "cmux shot", To: []string{chat, research, reposChat, worktreeChat}},
		{Verb: "sidebar shot demo", To: []string{coder, sdk.GrantSeat("designer", Name)}},
		{Verb: Name, Group: true, To: []string{
			sdk.GrantKind(sdk.LaunchStep), sdk.GrantSession(sdk.SessionPlanner), chat, research, reposChat, worktreeChat,
			sdk.GrantSession(sdk.SessionAgentChat), sdk.GrantSession(sdk.SessionReviewChat),
		}},
	}
}

// The cmux events a subscriber may name besides the agent ones.
const (
	Selected        = cmux.Selected
	SurfaceClosed   = cmux.SurfaceClosed
	WorkspaceClosed = cmux.WorkspaceClosed
)

const (
	promptEvent = "workspace.prompt.submitted"
	// eventsStable is how long a stream must live for its end to count as a fresh failure; eventsFailures in a row are an error.
	eventsStable   = time.Minute
	eventsFailures = 3
	eventsDebounce = time.Second
)

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	page.Boards
	page.Anchor
	page.Address
	session.Registry
	session.Inferred
	journal.Recorder
}

// Config is what the module reads of the config: Hooks is cmux's hook log, EventsRetry the pause before the event stream
// reconnects, DockEvery the longest the Dock flag goes unchecked without a cmux event.
type Config struct {
	Hooks       string
	EventsRetry time.Duration
	DockEvery   time.Duration
}

// Event is one cmux event; Seed marks the workspace on screen sent at each connect, as cmux sends no event until a switch.
type Event = cmux.Signal

type subscriber struct {
	names []string
	fn    func(context.Context, Event)
}

// Cmux is the module over h.
type Cmux struct {
	h   Host
	cfg Config

	// stream and current replace cmux's event stream and its focused workspace; tests set them.
	stream   func(ctx context.Context, names []string, fn func(name, workspace string)) error
	current  func(ctx context.Context) (string, error)
	debounce time.Duration
	retry    time.Duration
	stable   time.Duration

	mu      sync.Mutex
	subs    []subscriber
	settled []func()

	// dockStale is set by a workspace or tab event; dockAt is when CheckDock last ran full.
	dockStale atomic.Bool
	dockAt    atomic.Int64
	// dockNoPage is the last full check's verdict that the Dock lacks patrol's page.
	dockNoPage atomic.Bool
	// dockShown is the Dock state the last check saw; a cheap check that finds it newly shown runs the full one.
	dockShown atomic.Bool
}

// New is the module over h.
func New(h Host, cfg Config) *Cmux {
	return &Cmux{h: h, cfg: cfg, stream: cmux.Events, current: cmux.CurrentWorkspace, debounce: eventsDebounce,
		retry: cfg.EventsRetry, stable: eventsStable}
}

// Declaration is the module with no run bound; the core's job order places its jobs.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() }, Jobs: []sdk.Job{
		{ID: sdk.JobWorkspacesDock, Rank: 20, Class: sdk.JobClassLocal,
			Every: 30 * time.Second, Timeout: 10 * time.Second,
			Label: "Dock", Slot: sdk.SlotTasks,
			Refresh: true, DuringStop: true, Does: []string{"checks the Dock is shown", "checks it holds the page"}},
		{ID: JobMissedTurns, Rank: 100, Class: sdk.JobClassLocal,
			Every: time.Minute, Timeout: 10 * time.Second,
			Label: "Missed turns",
			Does:  []string{"reads the cmux hook log", "stamps turns hooks missed"}},
		{ID: JobWorkspaceLayout, Rank: 150, Class: sdk.JobClassLocal,
			Every: 5 * time.Minute, Timeout: 10 * time.Second,
			Label: "Layout",
			Does:  []string{"keeps workspace titles", "moves tabs back"}},
		{ID: JobEvents, Rank: 390, Class: sdk.JobClassLoop, Label: "Events",
			Does: []string{"listens to cmux events", "runs sessions and workspaces"}},
	}, Keeps: sdk.Owned{Entries: []string{"cmux"}}}
}

// Module is Declaration with the runs set.
func (c *Cmux) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		sdk.JobWorkspacesDock: c.refreshDock,
		JobMissedTurns:        c.refreshMissedTurns,
		JobWorkspaceLayout:    c.refreshWorkspaceLayout,
		JobEvents: func(ctx context.Context) error {
			c.events(ctx)

			return nil
		},
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	return m
}

// Subscribe has fn called with each event of names, in the events loop's goroutine.
func (c *Cmux) Subscribe(names []string, fn func(context.Context, Event)) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.subs = append(c.subs, subscriber{names: slices.Clone(names), fn: fn})
}

// OnSettled has fn called once a burst of workspace, tab and agent events has settled.
func (c *Cmux) OnSettled(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.settled = append(c.settled, fn)
}

// CheckDock publishes whether the Dock is hidden, elsewhere or lacks patrol's page; a failed check hides the flag.
// Without full it only checks that the Dock is shown, keeping the last page verdict.
func (c *Cmux) CheckDock(ctx context.Context, full bool) {
	if full {
		c.dockAt.Store(time.Now().Unix())
	}

	pageURL, ws := c.h.PageURL(), c.h.Workspace()
	missing := false

	if pageURL != "" && ws != "" {
		missing = c.dockMissing(ctx, ws, pageURL, full)
	}

	same := false

	c.h.Board().View(func(n *page.Board) { same = n.NoDockPage == missing })

	if !same {
		c.h.Board().Update(func(n *page.Board) { n.NoDockPage = missing })
	}
}

// workspaceEvents are what changes the sessions and terminals the board shows between two sessions runs; the agent ones
// move a terminal's state and latest prompt.
func workspaceEvents() []string {
	return []string{
		"workspace.created", WorkspaceClosed, "surface.created", SurfaceClosed,
		"agent.state.changed", "agent.turn.started", "agent.turn.completed", "agent.session.started", "agent.session.ended",
		promptEvent,
	}
}

// agentEvent is an event of an agent's state, which leaves the Dock as it is.
func agentEvent(name string) bool {
	return strings.HasPrefix(name, "agent.") || name == promptEvent
}

// publish calls the subscribers of the event's name.
func (c *Cmux) publish(ctx context.Context, ev Event) {
	c.mu.Lock()
	subs := slices.Clone(c.subs)
	c.mu.Unlock()

	for _, s := range subs {
		if slices.Contains(s.names, ev.Name) {
			s.fn(ctx, ev)
		}
	}
}

// settle calls the OnSettled handlers and runs the workspaces job.
func (c *Cmux) settle() {
	c.mu.Lock()
	fns := slices.Clone(c.settled)
	c.mu.Unlock()

	for _, fn := range fns {
		fn()
	}

	c.h.RunNow(sdk.JobWorkspacesDock)
}

// bumper is the stream's handler: it publishes an event and settles each burst of them after the debounce.
func (c *Cmux) bumper(ctx context.Context) func(name, workspace string) {
	var (
		mu    sync.Mutex
		timer *time.Timer
	)

	return func(name, workspace string) {
		if !agentEvent(name) {
			c.dockStale.Store(true)
		}

		c.publish(ctx, Event{Name: name, Workspace: workspace})

		if name == Selected {
			return
		}

		mu.Lock()
		defer mu.Unlock()

		if timer == nil {
			timer = time.AfterFunc(c.debounce, c.settle)

			return
		}

		timer.Reset(c.debounce)
	}
}

// eventsFailed tells the board that the event stream ended with err, a warning at first and an error once it keeps failing.
func (c *Cmux) eventsFailed(ctx context.Context, failed int, err error) {
	if failed < eventsFailures {
		c.h.Board().Warnf("events: %v; again in %s", err, c.retry)

		return
	}

	c.h.Board().Errorf(ctx, "events", "events: %v; again in %s", err, c.retry)
}

// events hands cmux's workspace and tab events to the subscribers and settles each burst, instead of waiting for the
// jobs' timers, which stay.
func (c *Cmux) events(ctx context.Context) {
	bump := c.bumper(ctx)
	failed := 0

	for ctx.Err() == nil {
		if ws, err := c.current(ctx); err == nil {
			c.publish(ctx, Event{Name: Selected, Workspace: ws, Seed: true})
		}

		began := time.Now()
		err := c.stream(ctx, append(workspaceEvents(), Selected), bump)

		if err == nil || time.Since(began) >= c.stable {
			failed = 0
		}

		if err != nil && ctx.Err() == nil {
			failed++

			c.eventsFailed(ctx, failed, err)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(c.retry):
		}
	}
}

// refreshDock publishes whether the Dock shows the page.
func (c *Cmux) refreshDock(ctx context.Context) error {
	c.CheckDock(ctx, c.dockStale.Swap(false) || time.Since(time.Unix(c.dockAt.Load(), 0)) >= c.cfg.DockEvery)

	return nil
}

// dockMissing tells that the Dock is hidden or lacks the page; a failed check tells it is not.
func (c *Cmux) dockMissing(ctx context.Context, ws, pageURL string, full bool) bool {
	shown, err := cmux.DockShown(ctx)
	if err != nil {
		return false
	}

	full = full || shown && !c.dockShown.Load()

	var missing bool

	switch {
	case !shown:
		missing = true
	case full:
		has, err := cmux.DockHasPage(ctx, ws, pageURL)
		missing = err == nil && !has
	default:
		missing = c.dockNoPage.Load()
	}

	if full {
		c.dockNoPage.Store(shown && missing)
	}

	c.dockShown.Store(shown)

	return missing
}

const (
	lifeRunning    = "running"
	lifeNeedsInput = "needsInput"
	msPerSecond    = 1000
	kindSession    = tasks.KindSession
)

//nolint:tagliatelle // cmux hook wire format
type hookSession struct {
	PID            int     `json:"pid"`
	UpdatedAt      float64 `json:"updatedAt"`
	AgentLifecycle string  `json:"agentLifecycle"`
	HookEventName  string  `json:"hookEventName"`
	TurnSettled    bool    `json:"turnSettled"`
}

// hookRecord is cmux's newest record of the session; its key is the claude session id, as cmux often leaves the pid out.
// A pid match counts only when no record has that key.
func hookRecord(hooks map[string]hookSession, s *session.Session) *hookSession {
	if h, ok := hooks[s.ClaudeID]; ok && s.ClaudeID != "" {
		return &h
	}

	var last *hookSession

	for _, h := range hooks {
		if h.PID == s.PID && (last == nil || h.UpdatedAt > last.UpdatedAt) {
			last = &h
		}
	}

	return last
}

// turnStart is the time of a turn patrol's hooks missed, such as one cmux's inbox rewake starts.
func turnStart(s *session.Session, h *hookSession) (int64, bool) {
	at := int64(h.UpdatedAt * msPerSecond)

	return at, !h.TurnSettled && (h.AgentLifecycle == lifeRunning || h.AgentLifecycle == lifeNeedsInput) && at > s.BusyAt && at > s.IdleAt
}

// refreshMissedTurns stamps turns patrol's hooks missed.
func (c *Cmux) refreshMissedTurns(ctx context.Context) error {
	data, err := os.ReadFile(c.cfg.Hooks)
	if err != nil {
		return nil //nolint:nilerr // no hook log yet
	}

	var hooks struct {
		Sessions map[string]hookSession `json:"sessions"`
	}

	err = json.Unmarshal(data, &hooks)
	if err != nil {
		return fmt.Errorf("hook sessions: %w", err)
	}

	running, err := c.h.Sessions().List(ctx, `state = ?`, session.StateRunning)
	if err != nil {
		return err
	}

	return c.stampMissedTurns(ctx, hooks.Sessions, running)
}

func (c *Cmux) stampMissedTurns(ctx context.Context, hooks map[string]hookSession, running []session.Session) error {
	for i := range running {
		s := &running[i]

		last := hookRecord(hooks, s)
		if !s.Alive() || last == nil {
			continue
		}

		err := c.stampMissedTurn(ctx, s, last)
		if err != nil {
			return err
		}
	}

	return nil
}

// stampMissedTurn moves busy_at to a turn cmux saw; only a turn that began after the session went idle counts as one
// the hooks missed, as cmux touches its record on every tool call of a turn a hook already marked.
func (c *Cmux) stampMissedTurn(ctx context.Context, s *session.Session, last *hookSession) error {
	at, ok := turnStart(s, last)
	if !ok {
		return nil
	}

	missed := s.BusyAt < s.IdleAt

	moved, err := c.h.Sessions().TurnSeen(ctx, s.Name, at)
	if err != nil || !moved || !missed {
		return err
	}

	c.h.MarkInferred(s.Name, at)
	c.h.Journal(ctx, kindSession, s.Task, "busy_at set from a cmux record, not a hook: "+s.Name)

	return nil
}

const (
	layoutKey = "layout:"
	ownTitle  = "patrol"
)

// refreshWorkspaceLayout keeps cmux in the shape patrol left it: its own workspace named so, renamed back when someone
// renamed it, and every running session's tab in its row's workspace; what it cannot repair is a problem.
func (c *Cmux) refreshWorkspaceLayout(ctx context.Context) error {
	ws, err := cmux.Workspaces(ctx)
	if err != nil {
		return err
	}

	byID := map[string]cmux.Workspace{}
	for _, w := range ws {
		byID[w.ID] = w
	}

	var errs []error

	if own := c.h.Workspace(); own != "" {
		errs = append(errs, c.keepTitle(ctx, byID, own, ownTitle))
	}

	sessions, err := c.h.Sessions().List(ctx, "")
	if err != nil {
		return errors.Join(append(errs, err)...)
	}

	for i := range sessions {
		errs = append(errs, c.checkSession(ctx, byID, &sessions[i]))
	}

	return errors.Join(errs...)
}

// keepTitle renames a workspace back to title; a closed one is a problem.
func (c *Cmux) keepTitle(ctx context.Context, byID map[string]cmux.Workspace, id, title string) error {
	key := layoutKey + title

	w, ok := byID[id]
	if !ok {
		c.h.Failf(ctx, key, "layout: the %s workspace is closed", title)

		return nil
	}

	c.h.Dismiss(key)

	if w.Title == title {
		return nil
	}

	c.h.Board().Sayf("layout: %s workspace was named %q, renamed back", title, w.Title)

	return cmux.Rename(ctx, id, title)
}

// checkSession reports a running session whose workspace is gone or whose tab left it.
func (c *Cmux) checkSession(ctx context.Context, byID map[string]cmux.Workspace, s *session.Session) error {
	if !s.Alive() || s.Workspace == "" {
		return nil
	}

	key := layoutKey + s.Name
	if _, ok := byID[s.Workspace]; !ok {
		c.h.Failf(ctx, key, "layout: %s runs, but its workspace is closed", s.Name)

		return nil
	}

	if s.Surface == "" {
		return nil
	}

	tabs, err := cmux.Surfaces(ctx, s.Workspace)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(tabs, func(t cmux.Surface) bool { return t.ID == s.Surface }) {
		c.h.Failf(ctx, key, "layout: %s's tab left its workspace", s.Name)

		return nil
	}

	c.h.Dismiss(key)

	return nil
}

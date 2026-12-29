package patrol

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/devkube"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/roles"
	"patrol/internal/selfrelease"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/usage"
	"patrol/internal/web"
)

// Use gives patrol a module declared outside the core, replacing one of the same name; it runs before the modules are
// first read. The module's jobs, its loops too, run as its Run says.
func (p *Patrol) Use(m features.Module) { //nolint:gocritic // a module is handed over once, at start
	if i := slices.IndexFunc(p.outer, func(o features.Module) bool { return o.Name == m.Name }); i >= 0 {
		p.outer[i] = m
	} else {
		p.outer = append(p.outer, m)
	}

	for i := range m.Jobs {
		if j := p.jobs[m.Jobs[i].ID]; j != nil && m.Jobs[i].Run != nil {
			j.run = m.Jobs[i].Run
		}
	}
}

// asleep are the features the bound modules hold asleep, each since the earliest of its sleeps.
func (p *Patrol) asleep(ctx context.Context) map[string]time.Time {
	var out map[string]time.Time

	for i := range p.outer {
		if p.outer[i].Asleep == nil {
			continue
		}

		for name, at := range p.outer[i].Asleep(ctx) {
			if prev, ok := out[name]; ok && !at.Before(prev) {
				continue
			}

			if out == nil {
				out = map[string]time.Time{}
			}

			out[name] = at
		}
	}

	return out
}

// DB is the writer database.
func (p *Patrol) DB() *sql.DB { return p.db }

// ReadDB is the read pool, the writer where none is set.
func (p *Patrol) ReadDB() *sql.DB { return p.readDB() }

// Store is the feature's database access: its declared capabilities, a dangerous one only when the config grants it. A
// refusal is a failure on the page under capability:FEATURE.
func (p *Patrol) Store(feature string) *features.Store {
	if p.db == nil {
		return nil
	}

	f, ok := p.Features()[feature]
	if !ok {
		f = p.manifest.Builtin()[feature]
	}

	return features.NewStore(feature, f.Effective(), func(table string) bool { return p.modules().TableOwner(table) == feature },
		p.db, p.readDB(), func(ctx context.Context, err error) {
			p.board.Failf(ctx, "capability:"+feature, "%s", err.Error())
		})
}

// Board is the page's board.
func (p *Patrol) Board() *dashboard.Keeper { return p.board }

// Features are the features of the config, with their power.
func (p *Patrol) Features() map[string]features.Feature {
	if p.cfg == nil {
		return nil
	}

	return p.cfg.Features
}

// Manifest is the features' owners.
func (p *Patrol) Manifest() *features.Manifest { return p.manifest }

// Roles is the grant table every launch and the gate read.
func (p *Patrol) Roles() *roles.Table {
	if p.sessions == nil {
		return nil
	}

	return p.sessions.Roles()
}

// CheckRegistry holds the periodic checks' states.
func (p *Patrol) CheckRegistry() *checks.Registry { return p.reg }

// Ready says the feature is ready.
func (p *Patrol) Ready(feature string) bool { return p.ready(feature) }

// TableOwner is the feature that owns the table, "" for none.
func (p *Patrol) TableOwner(table string) string { return p.modules().TableOwner(table) }

// Failf lists a failure under key in Problems.
func (p *Patrol) Failf(ctx context.Context, key, format string, args ...any) {
	p.board.Failf(ctx, key, format, args...)
}

// Dismiss drops the entry under key from Problems.
func (p *Patrol) Dismiss(key string) { p.board.Dismiss(key) }

// Prune drops the classes of the feature that its prune job owns.
func (p *Patrol) Prune(ctx context.Context, feature string) error { return p.dropFeature(ctx, feature) }

// AgentKnown says name is an agent of the config or an agent of the registry.
func (p *Patrol) AgentKnown(name string) bool {
	if _, ok := p.cfg.Areas.Get(name); ok {
		return true
	}

	return agents.Of(name).Name != ""
}

// SessionExists says a session of that name has a row.
func (p *Patrol) SessionExists(ctx context.Context, name string) (bool, error) {
	s, err := p.sessions.Get(ctx, name)

	return s != nil, err
}

// ItemState is the state of item id; found is false once it is deleted.
func (p *Patrol) ItemState(ctx context.Context, id int64) (state string, found bool, err error) {
	i, err := p.tracker.Get(ctx, id)
	if errors.Is(err, tracker.ErrNoItem) {
		return "", false, nil
	}

	return string(i.State), err == nil, err
}

// TaskStage is the stage of task key and when it began; found is false once the task is purged.
func (p *Patrol) TaskStage(ctx context.Context, key string) (stage string, stageAt int64, found bool, err error) {
	err = p.db.QueryRowContext(ctx, `SELECT stage, stage_at FROM task WHERE key = ?`, key).Scan(&stage, &stageAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}

	if err != nil {
		return "", 0, false, fmt.Errorf("stage of task %s: %w", key, err)
	}

	return stage, stageAt, true, nil
}

// DiskRoots are the card dir, the checkouts, the profiles' transcripts dirs and the user's caches dir.
func (p *Patrol) DiskRoots() *diskuse.Roots {
	roots := &diskuse.Roots{Work: p.paths.Work, Run: p.paths.Run, Transcripts: p.sessions.TranscriptDirs(), Caches: p.cfg.caches,
		Original: laneModulesOriginal(p.paths.Work, p.paths.Root), InUse: devkube.CopyHeld}

	checkouts, _ := p.paths.Checkouts() // a walk error still lists the checkouts found before it
	for _, c := range checkouts {
		roots.Checkouts = append(roots.Checkouts, filepath.Join(p.paths.Repos, c))
	}

	return roots
}

// laneModulesOriginal maps a file of a lane's ui/node_modules to the same file of the root's, any other path to "".
func laneModulesOriginal(work, root string) func(string) string {
	lanes := filepath.Join(work, "issues", "lanes") + string(filepath.Separator)

	return func(path string) string {
		rel, ok := strings.CutPrefix(path, lanes)
		if !ok {
			return ""
		}

		_, rest, ok := strings.Cut(rel, string(filepath.Separator))
		if !ok {
			return ""
		}

		mod, ok := strings.CutPrefix(rest, filepath.Join("ui", "node_modules")+string(filepath.Separator))
		if !ok {
			return ""
		}

		return filepath.Join(root, "ui", "node_modules", mod)
	}
}

// ScanDisk measures the classes under DiskRoots.
func (p *Patrol) ScanDisk(ctx context.Context) (*diskuse.Result, error) {
	return diskuse.Scan(ctx, p.cfg.DiskClasses, p.DiskRoots())
}

// QuietSteps holds the runner from opening steps while none is open; release ends the hold.
func (p *Patrol) QuietSteps(ctx context.Context) (release func(), ok bool, err error) {
	if p.runner == nil {
		return func() {}, true, nil
	}

	ok, err = p.runner.Quiet(ctx)
	if !ok || err != nil {
		return nil, false, err
	}

	return p.runner.Unquiet, true, nil
}

// AskUser files the agent's ask in Your move; one it has open already is done.
func (p *Patrol) AskUser(ctx context.Context, agent string, a *area.Ask) error {
	if _, err := p.areaRuns().AddAsk(ctx, agent, 0, a); err != nil && !errors.Is(err, area.ErrDuplicateAsk) {
		return err
	}

	return nil
}

// Push has the page rebuilt now: the board sections under keys, else every wanted one. A push of the pins also has the
// sidebar sent again.
func (p *Patrol) Push(keys ...string) {
	if slices.Contains(keys, features.KeyPins) {
		p.board.Republish()
	}

	switch {
	case p.web == nil:
	case len(keys) > 0:
		p.web.PushSections(keys...)
	default:
		p.web.Push()
	}
}

// RunNow runs the jobs now.
func (p *Patrol) RunNow(ids ...string) {
	if p.sched == nil {
		return
	}

	for _, id := range ids {
		_ = p.sched.RunNow(id)
	}
}

// WorkDir is the work dir.
func (p *Patrol) WorkDir() string { return p.paths.Work }

func (p *Patrol) RunDir() string { return p.paths.Run }

// Workspace is patrol's own workspace.
func (p *Patrol) Workspace() string { return p.workspace }

// PageURL is the page's base URL, "" without a web server.
func (p *Patrol) PageURL() string {
	if p.web == nil {
		return ""
	}

	return p.web.DashboardURL()
}

// Web is the page's server.
func (p *Patrol) Web() *web.Server { return p.web }

// Sessions are the sessions patrol launched.
func (p *Patrol) Sessions() *session.Sessions { return p.sessions }

// MarkInferred notes a busy_at that came from a cmux record, not a hook.
func (p *Patrol) MarkInferred(name string, at int64) { p.markInferred(name, at) }

// Journal records text under kind and key.
func (p *Patrol) Journal(ctx context.Context, kind, key, text string) {
	p.journal(ctx, kind, key, text)
}

// Focused is the page route to show, its change count and whether an explicit show set it.
func (p *Patrol) Focused() (route string, seq int64, exact bool) { return p.focused() }

// SetFocus stores the route and has the page streams send it at once; exact marks an explicit show.
func (p *Patrol) SetFocus(route string, exact bool) { p.setFocus(route, exact) }

// WorkspaceRoute is the page of a workspace's session, "" for one patrol does not own.
func (p *Patrol) WorkspaceRoute(ctx context.Context, workspace string) string {
	return p.workspaceRoute(ctx, workspace)
}

// KeyedLink is link keyed when it is a page of patrol, else unchanged.
func (p *Patrol) KeyedLink(link string) string { return p.keyedLink(link) }

// Stderr is the process's stderr writer.
func (p *Patrol) Stderr() io.Writer { return p.log }

// CaptureSpan is how long a user's capture records the CPU profile.
func (p *Patrol) CaptureSpan() time.Duration { return p.cfg.ProfileCommandSpan }

// errCaptureHeld is a capture asked for while a reload, reset, stop or quit runs.
var errCaptureHeld = errors.New("patrol is updating or stopping: no profile capture")

// captureGate lets an exclusive command cut the user's captures short and refuse new ones.
type captureGate struct {
	mu   sync.Mutex
	held int
	next int
	cuts map[int]context.CancelFunc
}

// enter is ctx for one capture, ended by the next hold; leave drops it.
func (g *captureGate) enter(ctx context.Context) (cut context.Context, leave func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.held > 0 {
		return nil, nil, errCaptureHeld
	}

	cut, cancel := context.WithCancel(ctx)

	if g.cuts == nil {
		g.cuts = map[int]context.CancelFunc{}
	}

	g.next++
	id := g.next
	g.cuts[id] = cancel

	return cut, func() {
		g.mu.Lock()
		defer g.mu.Unlock()

		delete(g.cuts, id)
		cancel()
	}, nil
}

// hold cuts the running captures and refuses new ones until release.
func (g *captureGate) hold() (release func()) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.held++

	for _, cancel := range g.cuts {
		cancel()
	}

	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()

		g.held--
	}
}

// CaptureProfile saves a runtime capture at the user's command.
func (p *Patrol) CaptureProfile(ctx context.Context) error {
	if p.profiles == nil {
		return errors.New("no profiler: the page is not wired")
	}

	ctx, leave, err := p.captures.enter(ctx)
	if err != nil {
		return err
	}

	defer leave()

	if _, err := p.profiles.CaptureNow(ctx, "user", p.CaptureSpan()); err != nil {
		return fmt.Errorf("capture profile: %w", err)
	}

	return nil
}

// BrowseTask opens link in the task's planner workspace.
func (p *Patrol) BrowseTask(ctx context.Context, key, link, keyed string) error {
	return p.tasks.Browse(ctx, key, link, keyed, p.workspace)
}

// Refresh runs the named jobs, or the refresh jobs for none.
func (p *Patrol) Refresh(ctx context.Context, names []string) error { return p.refresh(ctx, names) }

// RunCheck runs the named check now and applies the features.
func (p *Patrol) RunCheck(ctx context.Context, name string) error { return p.runCheck(ctx, name) }

// Reload rebuilds bin/patrol and replaces this process with it.
func (p *Patrol) Reload(ctx context.Context) error { return p.reload(ctx) }

// ForceTask ends the running stop of the task now.
func (p *Patrol) ForceTask(ctx context.Context, arg string) error { return p.force(ctx, arg) }

// Stop stops a task, or patrol itself for no task.
func (p *Patrol) Stop(ctx context.Context, arg string) error { return p.stop(ctx, arg) }

// Quit closes patrol's workspace and leaves the sessions running.
func (p *Patrol) Quit(ctx context.Context) error { return p.quit(ctx) }

// LogPath is patrol.log.
func (p *Patrol) LogPath() string { return p.paths.Log() }

// ForceChecks makes watchChecks run a pass over every check now.
func (p *Patrol) ForceChecks() {
	p.forceChecks.Store(true)

	select {
	case p.checksWake <- struct{}{}:
	default:
	}
}

// RunChecks runs a pass over every check now, for the page's Run all.
func (p *Patrol) RunChecks(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ChecksTimeout)
	defer cancel()

	return p.runChecks(ctx, time.Now(), true)
}

// ApplyChecks derives the features from the checks' states.
func (p *Patrol) ApplyChecks(ctx context.Context, now time.Time) error {
	return p.applyChecks(ctx, now)
}

// Stopping says patrol is stopping.
func (p *Patrol) Stopping() bool { return p.stopping.Load() }

// PublishTasks lists the tasks and puts them on the board.
func (p *Patrol) PublishTasks(ctx context.Context) ([]tasks.Task, error) { return p.publishTasks(ctx) }

// RefreshHolds runs the releases job when a releasable task's card or unfinished rollouts changed.
func (p *Patrol) RefreshHolds(ctx context.Context, list []tasks.Task) { p.refreshHolds(ctx, list) }

// CheckStale publishes whether main changed what a reload rebuilds since this build.
func (p *Patrol) CheckStale(ctx context.Context) { p.checkStale(ctx) }

// CheckLeases tells the next task waiting for a namespace that it is free and returns the board rows.
func (p *Patrol) CheckLeases(ctx context.Context) ([]web.DevkubeRow, error) {
	return p.checkLeases(ctx)
}

// Sweep marks sessions whose claude exited as ended and closes the workspace or tab left behind.
func (p *Patrol) Sweep(ctx context.Context) error { return p.sweep(ctx) }

// Redeliver nudges idle sessions, queues a gone session's messages again and starts a planner for the user's notes.
func (p *Patrol) Redeliver(ctx context.Context) error { return p.redeliver(ctx) }

// NoteStatusline stores the windows the chats' statuslines saved under each profile.
func (p *Patrol) NoteStatusline(ctx context.Context, byDir map[string]usage.Limits) {
	p.noteStatusline(ctx, byDir)
}

// FocusPatrol selects patrol's own workspace and its terminal tab.
func (p *Patrol) FocusPatrol(ctx context.Context) error { return p.focusPatrol(ctx) }

// StopWork stops s through its item, as a planner or as a chat, and says whether it did; any other session is false.
func (p *Patrol) StopWork(ctx context.Context, s *session.Session) (bool, error) {
	if done, err := p.stopStepSession(ctx, s.Name); done {
		return true, err
	}

	if s.Kind == session.KindPlanner {
		return true, p.stopPlanner(ctx, s)
	}

	if s.Kind == session.KindChat {
		return true, p.stopChat(ctx, s)
	}

	return false, nil
}

// resendTimeout bounds the resend of unsent messages, which outlives its caller.
const resendTimeout = time.Minute

// TickItems advances the item steps, takes new items and the inspector's reviews, settles the checks behind a values
// card, shows the decision asks whose land the running build now holds, and resends unsent messages.
func (p *Patrol) TickItems(ctx context.Context) {
	p.runner.Tick(ctx)

	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resendTimeout)
	defer cancel()

	p.settleCards(rctx)
	p.releaseLanded(rctx)
	p.resendTells(rctx)
}

// releaseLanded shows the user the decision asks held for a land, after the runner's tick cleared the build waits.
func (p *Patrol) releaseLanded(ctx context.Context) {
	n, err := p.areaRuns().ReleaseLanded(ctx)
	if err != nil {
		p.board.Errorf(ctx, "release-landed", "  asks about landed changes: %v", err)
	}

	if n > 0 {
		p.Push(keyMoves, keyAreas)
	}
}

// PublishItemSteps starts the foreman's next tasks and publishes the steward's state, the reviews and the leaders.
func (p *Patrol) PublishItemSteps(ctx context.Context) error { return p.publishItemSteps(ctx) }

// TickAreas settles the area runs that ended and, with start, starts what each idle area has waiting.
func (p *Patrol) TickAreas(ctx context.Context, start bool) error {
	return p.areaRunner().Tick(ctx, start)
}

// AnswerAsk answers an agent's ask: `ID done|refused|reply|option KEY[ -- TEXT]`.
func (p *Patrol) AnswerAsk(ctx context.Context, arg string) error { return p.answerAsk(ctx, arg) }

// AreaClear hides an agent's conversation on the page and in its next brief.
func (p *Patrol) AreaClear(ctx context.Context, agent string) error { return p.areaClear(ctx, agent) }

// AreaDeep queues a deep pass of an agent as if its interval had elapsed.
func (p *Patrol) AreaDeep(ctx context.Context, agent string) error { return p.areaDeep(ctx, agent) }

// AgentLaunch opens the user's chat with an agent, the designer's chat on a live page or the coder's worktree chat.
func (p *Patrol) AgentLaunch(ctx context.Context, cmd, arg string) error {
	return p.agentLaunch(ctx, cmd, arg)
}

// ReposChat opens the coder's chat on new worktrees of the repos in arg.
func (p *Patrol) ReposChat(ctx context.Context, arg string) error { return p.reposChatLaunch(ctx, arg) }

// SetIntake turns a leader's intake on or off: `LEADER on|off`.
func (p *Patrol) SetIntake(ctx context.Context, arg string) error { return p.setIntake(ctx, arg) }

// ResumeItem is the user's Resume tap on an item waiting for them.
func (p *Patrol) ResumeItem(ctx context.Context, arg string) error { return p.resumeItem(ctx, arg) }

// AcceptItem is the user's Skip to Land tap on an issue.
func (p *Patrol) AcceptItem(ctx context.Context, arg string) error { return p.acceptItem(ctx, arg) }

// RunItem is the user's Start, Stop or Auto of an issue, review or task: cmd names the run, arg the item id or task key.
func (p *Patrol) RunItem(ctx context.Context, cmd, arg string) error { return p.runItem(ctx, cmd, arg) }

// StepLogs lists the step logs of closed items still whole past cutoff, a unix time.
func (p *Patrol) StepLogs(ctx context.Context, cutoff int64) ([]string, error) {
	return p.runner.UntrimmedLogs(ctx, cutoff)
}

// TrimStepLogs cuts the logs StepLogs lists to their result line.
func (p *Patrol) TrimStepLogs(ctx context.Context, cutoff int64) (int, error) {
	return p.runner.TrimLogs(ctx, cutoff)
}

// OrphanProposed lists the proposed dirs of gone issues.
func (p *Patrol) OrphanProposed() ([]string, error) { return p.runner.OrphanProposed() }

// SweepProposed removes the dirs OrphanProposed lists and returns how many went.
func (p *Patrol) SweepProposed() (int, error) { return p.runner.SweepProposed() }

// Tracker is the items' store.
func (p *Patrol) Tracker() *tracker.Store { return p.tracker }

// IssueCommand runs the issue command cmd over arg.
func (p *Patrol) IssueCommand(ctx context.Context, cmd, arg string) error {
	return p.issueCommand(ctx, cmd, arg)
}

// DeleteIssue erases the issue in arg.
func (p *Patrol) DeleteIssue(ctx context.Context, arg string) error { return p.deleteIssue(ctx, arg) }

// modeOffArg is the word that turns a level or a mode off.
const modeOffArg = "off"

var (
	errDeputyPage = errors.New("the deputy's level and summaries (deputy-summary, deputy-summary-read) and the asks " +
		"the user takes from it (deputy-mine) change only on patrol's page")
	errDeputyLevel = errors.New("the deputy's level is off, 1, 2 or 3")
)

// SetDeputyLevel stores the deputy's level, off, 1, 2 or 3, on a command of the page alone.
func (p *Patrol) SetDeputyLevel(ctx context.Context, level string) error {
	if commandID(ctx) == "" {
		return errDeputyPage
	}

	n := slices.Index([]string{modeOffArg, "1", "2", "3"}, strings.TrimSpace(level))
	if n < 0 {
		return errDeputyLevel
	}

	return p.tracker.SetDeputyLevel(ctx, n)
}

// fromPage runs a write of what the deputy reads on a command of the page alone.
func fromPage(ctx context.Context, write func() error) error {
	if commandID(ctx) == "" {
		return errDeputyPage
	}

	return write()
}

// TakeAsk keeps the open ask id for the user.
func (p *Patrol) TakeAsk(ctx context.Context, id int64) error {
	return fromPage(ctx, func() error {
		if err := p.tracker.TakeAsk(ctx, id); err != nil {
			return err
		}

		p.Push("leaders", keyDeputy)

		return nil
	})
}

// deputyKeepsFor is the longest an ask holds its push for a run that never starts.
const deputyKeepsFor = 30 * time.Minute

// DeputyKeeps says the deputy still has the ask, waiting since since, so no push of it goes yet; an ask no pass has
// listed counts.
func (p *Patrol) DeputyKeeps(ctx context.Context, ask, since int64) bool {
	if p.runner == nil || time.Since(time.Unix(since, 0)) >= deputyKeepsFor {
		return false
	}

	level, err := p.tracker.DeputyLevel(ctx)
	if err != nil {
		p.board.Errorf(ctx, "deputy-keeps", "  deputy: %v", err)

		return false
	}

	if level.Level == 0 {
		return false
	}

	taken, err := p.tracker.TakenAsks(ctx, []int64{ask})
	if err != nil {
		p.board.Errorf(ctx, "deputy-keeps", "  deputy: %v", err)

		return false
	}

	if taken[ask] {
		return false
	}

	kept, seen := p.runner.DeputyKept(ask)

	return kept || !seen
}

// userIsHere says the user is at a page; an unread presence counts as here, so the deputy never hurries past them.
func (p *Patrol) userIsHere(ctx context.Context) bool {
	at, err := p.tracker.Presence(ctx)
	if err != nil {
		p.board.Errorf(ctx, "deputy-presence", "  deputy: %v", err)

		return true
	}

	return at.Here(time.Now())
}

// wakeDeputyAt runs the deputy's job at the earliest of the due times, in place of the wake set before.
func (p *Patrol) wakeDeputyAt(dues map[int64]int64) {
	p.deputyDueMu.Lock()
	defer p.deputyDueMu.Unlock()

	if p.deputyDue != nil {
		p.deputyDue.Stop()
		p.deputyDue = nil
	}

	if len(dues) == 0 {
		return
	}

	first := slices.Min(slices.Collect(maps.Values(dues)))
	p.deputyDue = time.AfterFunc(time.Until(time.Unix(first, 0)), func() { p.RunNow(jobDeputy) })
}

// DeputyPass settles the approvers' runs and the summary an earlier process left, starts a due summary at any level, then
// runs the deputy over the issues' asks and sends guard a due check of its answers; nothing while patrol
// stops.
func (p *Patrol) DeputyPass(ctx context.Context) error {
	if p.stopping.Load() || p.runner == nil {
		return nil
	}

	settled := errors.Join(p.recoverJudgements(ctx), p.recoverSummaries(ctx), p.summaryPass(ctx, time.Now(), p.summarize))

	waits, dues := p.runner.DeputyWaits(), p.runner.DeputyDues()
	// A wait reason and a due time write no journal event, so only a push shows them.
	defer func() {
		now := p.runner.DeputyDues()
		if !slices.Equal(waits, p.runner.DeputyWaits()) || !maps.Equal(dues, now) {
			p.Push("leaders", keyDeputy)
		}

		p.wakeDeputyAt(now)
	}()

	held := p.deputyHeldWhy(ctx)

	return errors.Join(settled, p.runner.DeputyPass(ctx, issueflow.Around{
		Behind: func(ctx context.Context) (int, error) {
			rev := p.runningRev()
			if rev == "" {
				return 0, nil
			}

			return selfrelease.Behind(ctx, p.paths.Root, rev)
		},
		Intake:  p.readIntake().On(ctx, tracker.RoleSteward),
		Here:    p.userIsHere(ctx),
		Held:    held,
		Reload:  held == deputyWaitReload,
		Limited: func(agent string) bool { return p.judgeLimited(ctx, agent) },

		Instructions: p.deputyInstructions,
		Judge:        p.judge,
	}), p.deputyRecheck(ctx))
}

const (
	deputyWaitReload = "waits for patrol's reload"
	deputyWaitUsage  = "waits for the usage limit"
)

// deputyHeldWhy is why the deputy may start no run now, "" for none; a plain pending reload is none.
func (p *Patrol) deputyHeldWhy(ctx context.Context) string {
	if p.reloadHolds() || p.reloading.Load() {
		return deputyWaitReload
	}

	if _, rejected := p.limitRejected(ctx, session.RoutePatrol); rejected || p.usageHeld(session.RoutePatrol) != "" {
		return deputyWaitUsage
	}

	return ""
}

// NoteDeputyAnswer compares the user's answer e with the approvers' verdicts on its ask, through q.
func (p *Patrol) NoteDeputyAnswer(ctx context.Context, q store.Querier, e *journal.Event) error {
	return tracker.NoteDeputyAnswer(ctx, q, e)
}

// IssueLanes lists the lane paths of gone or settled issues with a lane dir or branch left.
func (p *Patrol) IssueLanes(ctx context.Context) ([]string, error) {
	ids, err := p.runner.OrphanLanes(ctx)

	dirs := make([]string, 0, len(ids))
	for _, id := range ids {
		dirs = append(dirs, p.runner.Worktree(id))
	}

	return dirs, err
}

// SweepIssueLanes removes the lane dirs and branches of what IssueLanes lists and returns how many went.
func (p *Patrol) SweepIssueLanes(ctx context.Context) (int, error) { return p.runner.SweepLanes(ctx) }

// RefreshReviews files the MRs to review, settles gone ones and forwards the authors' replies.
func (p *Patrol) RefreshReviews(ctx context.Context) error { return p.refreshReviewMRs(ctx) }

// ReviewCommand runs the review or rule command cmd over arg and the jobs it changed.
func (p *Patrol) ReviewCommand(ctx context.Context, cmd, arg string) error {
	_, err := p.reviewCommand(ctx, cmd, arg)

	return err
}

// ReviewChat opens the user's chat on the review in arg.
func (p *Patrol) ReviewChat(ctx context.Context, arg string) error { return p.reviewChat(ctx, arg) }

// ShowReview shows the review page named in arg.
func (p *Patrol) ShowReview(ctx context.Context, arg string) error { return p.reviewPage(ctx, arg) }

// RetryReview runs `ID STEP` of the review.
func (p *Patrol) RetryReview(ctx context.Context, arg string) error {
	return p.retryCommand(ctx, cmdReviewRetry, arg)
}

// ReviewStep runs review-stop or review-reset on the review in arg.
func (p *Patrol) ReviewStep(ctx context.Context, cmd, arg string) error {
	return p.stepCommand(ctx, tracker.KindReview, cmd, arg)
}

// SidebarIssues is the steward's leader row.
func (p *Patrol) SidebarIssues(context.Context) []features.SidebarRow {
	return p.boardRows(dashboard.IssueRows)
}

// SidebarTasks are the foreman's leader row, then the tasks, each with its research chat and parts.
func (p *Patrol) SidebarTasks(context.Context) []features.SidebarRow {
	return p.boardRows(dashboard.TaskRows)
}

// SidebarReviews are the inspector's leader row, then the reviews in work.
func (p *Patrol) SidebarReviews(context.Context) []features.SidebarRow {
	return p.boardRows(dashboard.ReviewRows)
}

// boardRows are the sidebar rows build makes of the board.
func (p *Patrol) boardRows(build func(*dashboard.Board) []features.SidebarRow) (rows []features.SidebarRow) {
	p.board.View(func(n *dashboard.Board) { rows = build(n) })

	return rows
}

// StartTask starts the task's planner: `KEY[ -- TEXT]`.
func (p *Patrol) StartTask(ctx context.Context, arg string) error { return p.startTask(ctx, arg) }

// StartAll starts the planner of every task waiting for one.
func (p *Patrol) StartAll(ctx context.Context) { p.startAll(ctx) }

// EndTask runs drop, purge or release on the task in arg.
func (p *Patrol) EndTask(ctx context.Context, cmd, arg string) error { return p.endTask(ctx, cmd, arg) }

// RestartTask restarts the planner of the task in arg.
func (p *Patrol) RestartTask(ctx context.Context, arg string) error { return p.restartTask(ctx, arg) }

// ChatTask opens the research chat of the task in arg.
func (p *Patrol) ChatTask(ctx context.Context, arg string) error { return p.chatTask(ctx, arg) }

// ResumeTask resumes the planner conversation of the task in arg.
func (p *Patrol) ResumeTask(ctx context.Context, arg string) error { return p.resumeTask(ctx, arg) }

// ShowTask shows the home or card page of the task in arg.
func (p *Patrol) ShowTask(ctx context.Context, cmd, arg string) error {
	return p.showTask(ctx, cmd, arg)
}

// Console opens a console on the worktree in arg: `KEY REPO BRANCH`.
func (p *Patrol) Console(ctx context.Context, arg string) error { return p.console(ctx, arg) }

// ApproveDesign files the pending design of the task: `KEY[ HASH]`, the hash of the split approved.
func (p *Patrol) ApproveDesign(ctx context.Context, arg string) error {
	return p.approveDesign(ctx, arg)
}

// Seen marks the task's events seen, up to ID when given: `KEY[ ID]`.
func (p *Patrol) Seen(ctx context.Context, arg string) error { return p.seen(ctx, arg) }

// DeleteResearch erases the research report in arg.
func (p *Patrol) DeleteResearch(ctx context.Context, arg string) error {
	return p.deleteResearch(ctx, arg)
}

// CloseItem ticks or drops the Next item in arg: `KEY ID[ confirmed]`.
func (p *Patrol) CloseItem(ctx context.Context, cmd, arg string) error {
	return p.closeItem(ctx, cmd, arg)
}

// RemoveWorktree removes the worktree in arg: `KEY REPO BRANCH`.
func (p *Patrol) RemoveWorktree(ctx context.Context, arg string) error {
	return p.removeWorktree(ctx, arg)
}

// TapPart answers the open ask of the part in arg with the option that cmd, ship or post, names.
func (p *Patrol) TapPart(ctx context.Context, cmd, arg string) error { return p.tapPart(ctx, cmd, arg) }

// PartCommand runs part-stop, part-reset, part-threads, part-close or part-accept on the part in arg.
func (p *Patrol) PartCommand(ctx context.Context, cmd, arg string) error {
	return p.partCommand(ctx, cmd, arg)
}

// SkipPart runs `ID STEP -- REASON` of the part.
func (p *Patrol) SkipPart(ctx context.Context, arg string) error { return p.skipPart(ctx, arg) }

// RetryPart runs `ID STEP` of the part.
func (p *Patrol) RetryPart(ctx context.Context, arg string) error {
	return p.retryCommand(ctx, dispatch.CmdPartRetry, arg)
}

// ReleaseCommand runs stage, rebase, merge, tag or prod over the words of arg.
func (p *Patrol) ReleaseCommand(ctx context.Context, cmd, arg string) error {
	return p.releaseCommand(ctx, cmd, strings.Fields(arg))
}

// Untrack stops tracking the MR in arg.
func (p *Patrol) Untrack(ctx context.Context, arg string) error { return p.untrack(ctx, arg) }

// ShellRollout opens a shell on the rollout in arg.
func (p *Patrol) ShellRollout(ctx context.Context, arg string) error { return p.shellRollout(ctx, arg) }

// RolloutCommand runs the rollout command cmd on the rollout in arg.
func (p *Patrol) RolloutCommand(ctx context.Context, cmd, arg string) error {
	return p.rolloutCommand(ctx, cmd, arg)
}

// PickRollout runs the checks the user picked for the rollout: `ID OFFSET…`.
func (p *Patrol) PickRollout(ctx context.Context, arg string) error { return p.pickRollout(ctx, arg) }

// SweepEmpty removes the empty card dirs and says which.
func (p *Patrol) SweepEmpty(ctx context.Context) string { return p.sweepEmpty(ctx) }

// CountMarks counts the marks PruneMarks drops at now.
func (p *Patrol) CountMarks(ctx context.Context, now time.Time, keep time.Duration) (int64, error) {
	return p.countMarks(ctx, now, keep)
}

// PruneMarks drops the retry, refusal, CI and MR marks past keep.
func (p *Patrol) PruneMarks(ctx context.Context, keep time.Duration) error {
	return p.pruneMarks(ctx, keep)
}

// DockerSteps are the parts with an open code, checks, test or make step that needs docker.
func (p *Patrol) DockerSteps(ctx context.Context) []tracker.Item {
	open, err := p.tracker.OpenSteps(ctx)
	if err != nil {
		return nil
	}

	var out []tracker.Item

	for k := range open {
		if !slices.Contains([]string{tracker.StepCode, tracker.StepChecks, tracker.StepTest, tracker.StepMake}, open[k].Step) {
			continue
		}

		if i, gerr := p.tracker.Get(ctx, open[k].Item); gerr == nil && p.runner.NeedsDocker(&i, open[k].Step) {
			out = append(out, i)
		}
	}

	return out
}

// WaitingParts are the parts waiting for the feature whose repo waits for docker.
func (p *Patrol) WaitingParts(ctx context.Context, feature string) []tracker.Item {
	waiting, err := p.tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindPart}, States: []tracker.State{tracker.StateWaiting}})
	if err != nil {
		return nil
	}

	return slices.DeleteFunc(waiting, func(i tracker.Item) bool {
		return issueflow.WaitsForFeature(&i) != feature || !p.standby.Waits(i.Repo)
	})
}

// LeaseNeeds are the live devkube leases on the cluster's kube context: a holder, not stale, not past the lease age.
func (p *Patrol) LeaseNeeds(ctx context.Context, cluster string) []string {
	if p.sessions == nil || p.tasks == nil {
		return nil
	}

	list, stale, err := p.liveLeases(ctx, devkube.NewLeases(p.db, p.devkube))
	if err != nil {
		return nil
	}

	var out []string

	for i := range list {
		l := &list[i]
		if l.Context != "kind-"+cluster || l.Task == "" || stale(*l) != "" || time.Since(time.Unix(l.StartedAt, 0)) > p.devkube.MaxAge() {
			continue
		}

		out = append(out, "devkube "+l.Namespace)
	}

	return out
}

package dashboard

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"patrol/internal/cmux"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/logs"
	"patrol/internal/mrwatch"
	"patrol/internal/preview"
	"patrol/internal/release"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/usage"
	build "patrol/internal/version"
	"patrol/internal/web"
)

// Action states a sidebar command passes through.
const (
	ActionQueued  = "queued"
	ActionRunning = "running"
	ActionDone    = "done"
	ActionFailed  = "failed"
)

// Board states and the sidebar's error slots, which the jobs' specs name.
const (
	stateIdle     = "idle"
	stateChecking = "checking"
	stateHeld     = "held"
	stateStopping = "stopping"

	SlotTasks   = "tasks"
	SlotReviews = "reviews"
	SlotMRs     = "mrs"
)

const patrolName = "patrol"

type (
	// DiskFree is the free share of the work volume and its warn and stop thresholds, in percent.
	DiskFree struct {
		Percent int `json:"percent"`
		Warn    int `json:"warn"`
		Stop    int `json:"stop"`
	}

	// Board is what patrol knows, saved as patrol.json for the page; the sidebar reads its Sidebar projection.
	Board struct {
		Name  string `json:"name"`
		State string `json:"state"`
		Step  string `json:"step"`
		// Version is the build patrol runs: commit and time, `+` for a dirty tree. Last is the last line it printed.
		Version string `json:"version"`
		Last    string `json:"last"`
		// Now is each row's latest journal event, by row key: a task key, steward or a session name.
		Now map[string]NowLine `json:"now,omitempty"`
		// Beat is the heartbeat, a unix time renewed every heartbeat seconds, so the sidebar can tell a dead patrol.
		Beat int64 `json:"beat"`
		// BeatEvery is the seconds between two beats, published to the sidebar; three missed ones are a dead patrol.
		BeatEvery int64 `json:"beat_every"`
		// Inflight is the sidebar commands running; LastInput is when the last one was read.
		Inflight  int   `json:"inflight"`
		LastInput int64 `json:"last_input"`
		// PublishError is why the last publish failed, until one succeeds.
		PublishError string            `json:"publish_error,omitempty"`
		At           string            `json:"at"`
		Next         string            `json:"next"`
		Errors       map[string]string `json:"errors"`
		// Problems are failures outside the jobs, by what failed; one goes after the problem keep since it last recurred.
		Problems map[string]*Problem  `json:"problems"`
		Jobs     map[string]*JobState `json:"jobs"`
		Tasks    []tasks.Task         `json:"tasks"`
		Reviews  []Review             `json:"reviews"`
		// Plugins are the plugins of the listed marketplaces in each profile, at the clone's version and its origin's.
		Plugins []web.PluginVersion `json:"plugin_versions"`
		Usage   usage.Usage         `json:"usage"`
		Watch   []mrwatch.TaskOut   `json:"watch"`
		MRs     []mrwatch.MROut     `json:"mrs"`
		// Releases are the merged MRs on their way to prod.
		Releases []release.Release `json:"releases"`
		// Running is what each env runs of the services of listed MRs, by service and env.
		Running map[string]map[string][]release.Runs `json:"running"`
		// TaskRuns are the rows of what stage and prod run of each task's services, by task key.
		TaskRuns map[string][]web.RunsRow `json:"task_runs"`
		// Holds are the reasons a release is blocked, by task key, as of the last release check.
		Holds map[string][]string `json:"holds"`
		// Rollouts are the deploys patrol checks: running ones and those finished lately.
		Rollouts []*rollouts.Rollout `json:"rollouts"`
		// RolloutChats are the done or stopped rollouts whose conversation can be resumed.
		RolloutChats map[int64]bool `json:"-"`
		// Actions are the sidebar's last command per target (review id, task key or MR URL), for feedback on its row.
		Actions map[string]Action `json:"actions"`
		// Sessions are the running sessions patrol launched, which the sidebar places by workspace.
		Sessions []session.Session `json:"sessions"`
		// Steward is the work waiting for the steward session.
		Steward *preview.Status `json:"steward,omitempty"`
		// Leaders are the three leaders' intake and load, for their sidebar rows and cards.
		Leaders []SideLeader `json:"leaders,omitempty"`
		// PartAsks are each task's parts waiting for the user: an open ask or a Resume.
		PartAsks map[string]int `json:"part_asks,omitempty"`
		// PartRows are each task's open parts with their step and attention class, by task key.
		PartRows map[string][]SidePart `json:"part_rows,omitempty"`
		// Parked are the chats put away for later.
		Parked []session.Session `json:"parked"`
		// Research are the reports under _work/tasks/research, newest first.
		Research []ResearchReport `json:"research"`
		// AgentChats are the agents whose chat row holds a conversation to continue.
		AgentChats []string `json:"agent_chats,omitempty"`
		// Devkubes are the held devkube namespaces with their queues.
		Devkubes []web.DevkubeRow `json:"devkubes,omitempty"`
		// RepoFacts are the repos as the last repos run read them; only that job sets them.
		RepoFacts []web.RepoFact `json:"repo_facts,omitempty"`
		// BusFailures are the failed delivery and subscription rows the last bus run read.
		BusFailures []BusFailure `json:"bus_failures,omitempty"`
		// ConfigPending are the config.yml keys, section.key, that differ from the running ones.
		ConfigPending []string `json:"config_pending,omitempty"`
		// JobFaults are the agent jobs whose latest run is a fault; patrol syncs them from the job runs.
		JobFaults []JobFault `json:"job_faults,omitempty"`
		// BrokenPins are the pins whose target is gone, as the pins module last read them.
		BrokenPins []BrokenPin `json:"broken_pins,omitempty"`
		// Disk are the file classes of the last disk run, in the order of store.disk_classes.
		Disk []web.DiskClass `json:"disk,omitempty"`
		// DiskFree is the volume's free share as the last disk-free run read it, with the thresholds in percent.
		DiskFree *DiskFree `json:"disk_free,omitempty"`
		// Cleanup are the reclaim classes with what each holds, as the last disk run or clean counted them.
		Cleanup []web.CleanupClass `json:"cleanup,omitempty"`
		// Reset is what a fresh start would drop and keep, counted with Cleanup.
		Reset *web.ResetPlan `json:"reset,omitempty"`
		// Awake is what keeps the Mac awake, as the last awake run read it.
		Awake *web.AwakeView `json:"awake,omitempty"`
		// Mac is what the heroes say of the Mac, nil with nothing to say.
		Mac *web.MacView `json:"mac,omitempty"`
		// Checks are the periodic checks' states.
		Checks []web.CheckRow `json:"checks,omitempty"`
		// Features are the states of patrol, issues, tasks and reviews.
		Features []web.FeatureRow `json:"features,omitempty"`
		// Accounts are the Claude accounts' usage by profile, as the last usage feed read them.
		Accounts []web.AccountUsage `json:"accounts,omitempty"`
		// Stop is set while patrol's stop waits for the sessions; StopAfter is when the sidebar offers to force one.
		Stop      *StopState `json:"stop,omitempty"`
		StopAfter int64      `json:"stop_after"`
		// Dashboard is the URL of patrol's page, which shows all of this.
		Dashboard string `json:"dashboard,omitempty"`
		// Browse is the Jira issue link prefix of a task row's menu, empty while Jira has no site.
		Browse string `json:"-"`
		// Surface is patrol's own terminal tab.
		Surface string `json:"surface,omitempty"`
		// NoDockPage is set when the right sidebar is not the Dock or the Dock lacks patrol's page.
		NoDockPage bool `json:"no_dock_page,omitempty"`
		// Page is the route the Dock or Bridge tab reports it shows; unlike focus, it asks the page for nothing.
		Page string `json:"page,omitempty"`
		// BridgeTab is set while patrol's workspace holds the Bridge tab; with NoDockPage it means Bridge is on.
		BridgeTab bool `json:"bridge_tab,omitempty"`
		// BridgeSurface is the Bridge tab's surface id; empty until cmux lists the tab.
		BridgeSurface string `json:"bridge_surface,omitempty"`
		// Stale is set when main moved app/ since this build, so the sidebar offers a reload.
		Stale bool `json:"stale,omitempty"`
		// Ahead lists the commits touching reloadPaths that main has beyond this build; empty unless Stale.
		Ahead []web.AheadCommit `json:"-"`
		// Reload is the reload a land left pending; nil when none.
		Reload *web.PendingReload `json:"reload,omitempty"`
		// Files counts the proposals that wait for the user's Apply or Reject.
		Files int `json:"files,omitempty"`
		// Statuses are the Jira workflow names; they say whether a done task still waits for its release.
		Statuses tasktracker.Statuses `json:"statuses"`
		// scanned is the last scanJobs pass, which measures the awake time between passes.
		scanned time.Time
		// schedHeld and released are the scheduler's hold state as the last summarize read it.
		schedHeld bool
		released  time.Time
		// jobs are the specs of every job in start order; the board never encodes them.
		jobs []features.JobSpec
		man  *features.Manifest
		// playbook is the table of the causes' known fixes; nil: the shipped one.
		playbook map[string]playbookEntry
	}

	// ResearchReport is a _work/tasks/research/SLUG dir: its title, report time and the files the page can open.
	ResearchReport struct {
		Slug  string   `json:"slug"`
		Title string   `json:"title"`
		At    int64    `json:"at"`
		Files []string `json:"files"`
		// Continue: the conversation that wrote it can be resumed.
		Continue bool `json:"continue,omitempty"`
	}

	Problem struct {
		Text  string `json:"text"`
		At    int64  `json:"at"`
		Count int    `json:"count"`
		// Alert marks a normal state shown to the user, which is no Garage cause.
		Alert bool `json:"alert,omitempty"`
	}

	StopState struct {
		Since int64 `json:"since"`
	}

	// Action is a sidebar command's progress: queued (read, waiting for its target's lock), running, done or failed.
	Action struct {
		Cmd   string `json:"cmd"`
		State string `json:"state"`
		Error string `json:"error,omitempty"`
		At    int64  `json:"at"`
		// Refused marks a failure that is a routine refusal: shown with the page's command errors, never a cause.
		Refused bool `json:"refused,omitempty"`
		// SHA is the MR head when the command started; see held.
		SHA string `json:"sha,omitempty"`
		// Detail is what a running command waits for.
		Detail string `json:"detail,omitempty"`
	}

	JobState struct {
		Owner   string `json:"-"` // the agent row that owns the job, from the config's jobs
		Every   string `json:"every"`
		Running bool   `json:"running"`
		// Overdue: the next run is late by more than one period; the row shows it, no cause follows.
		Overdue bool   `json:"overdue,omitempty"`
		Paused  bool   `json:"paused,omitempty"`
		Error   string `json:"error"`

		at, next time.Time
		// late is the awake time past next and the last scheduler hold; stuck: late passed 3 periods, so the job is a cause.
		late  time.Duration
		stuck bool
	}

	Keeper struct {
		mu         sync.Mutex
		b          Board
		saved      string
		publishErr string
		// slowSince is when the running streak of timed-out publishes began, slowRaised whether it was raised; the publish pass owns both.
		slowSince  time.Time
		slowRaised bool
		dirty      chan struct{}
		// urgent skips the publish throttle: a page change shows at once.
		urgent    chan struct{}
		inflight  atomic.Int32
		lastInput atomic.Int64
		onChange  func(...features.Topic)
		describe  func(context.Context, string) error
		throttle  time.Duration
		lim       Limits
		// sidebarRows is the modules' sidebar rows source; nil: none.
		sidebarRows func(context.Context) []features.SidebarRow
		// garageLink gives a Dashboard of the board's causes the page's verdicts and groups; nil: the rules' alone.
		garageLink func(context.Context, *web.Dashboard) error
		// jobHold is the scheduler's hold state; nil: never held.
		jobHold func() (held bool, released time.Time)
		// jobSkipped is the scheduler's next tick after a dropped stale one; nil: none dropped.
		jobSkipped func(id string) time.Time
		// lastSaid is the latest Sayf line; logger takes the records, nil: slog's default.
		lastSaid atomic.Value
		logger   atomic.Pointer[slog.Logger]
		// schemaMute drops schema errors from the log, the journal and the problems.
		schemaMute atomic.Bool
		// jr is the journal failures go to; errSeen holds each key and fingerprint pair's newest journal event time.
		jr      store.Querier
		errMu   sync.Mutex
		errSeen map[string]time.Time
		// errPending holds each pair's first record whose journal write failed.
		errPending map[string]pendingError
		// featSaved is the feature rows and beat last written to feature_state.
		featSaved string
	}

	// pendingError is a patrol.error event to write.
	pendingError struct {
		key, fp, text, rule string
		item                int64
		task                string
		overdue             bool
	}
)

// BoardPath is where patrol saves the board under the run dir.
func BoardPath(run string) string { return filepath.Join(run, "patrol.json") }

// FeatureWhy is the check holding the feature back from work by hand in the saved feature states; "" when there are none,
// their beat is older than three heartbeats (patrol is stopped) or the feature takes work by hand.
func FeatureWhy(ctx context.Context, q store.Querier, feature string, now time.Time) string {
	saved, live := LoadFeatureStates(ctx, q, now)
	if !live {
		return ""
	}

	for i := range saved {
		if f := &saved[i]; f.Name == feature && !f.Ready && !f.Hand {
			if f.OffBy != "" {
				return "turned off by you: " + f.OffBy
			}

			if f.Asleep {
				return feature + " asleep"
			}

			return cmp.Or(f.Holder, feature+" is not ready")
		}
	}

	return ""
}

// RunningBuild is the build the saved board says patrol runs; live is false when the file is missing, unreadable or stale.
func RunningBuild(path string, now time.Time) (running string, live bool) {
	data, ok := readLive(path, now)
	if !ok {
		return "", false
	}

	var saved struct {
		Version string `json:"version"`
	}

	if json.Unmarshal(data, &saved) != nil {
		return "", false
	}

	return saved.Version, true
}

// SavedReload is the pending reload the saved board says patrol holds; nil when none or the board is not live.
func SavedReload(path string, now time.Time) *web.PendingReload {
	data, ok := readLive(path, now)
	if !ok {
		return nil
	}

	var saved struct {
		Reload *web.PendingReload `json:"reload"`
	}

	if json.Unmarshal(data, &saved) != nil {
		return nil
	}

	return saved.Reload
}

// readLive reads the saved board unless its beat is older than three heartbeats.
func readLive(path string, now time.Time) (data []byte, live bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}

	var saved struct {
		Beat      int64 `json:"beat"`
		BeatEvery int64 `json:"beat_every"`
	}

	if json.Unmarshal(data, &saved) != nil {
		return nil, false
	}

	every := cmp.Or(time.Duration(saved.BeatEvery)*time.Second, defaultHeartbeat)
	if now.Sub(time.Unix(saved.Beat, 0)) > 3*every {
		return nil, false
	}

	return data, true
}

// heldText names the features taking no work and their checks ("tasks: work-net"), not asleep, page-action or threshold-only ones.
func heldText(rows []web.FeatureRow) string {
	var names, holders []string

	for i := range rows {
		f := &rows[i]
		if f.Ready || f.Hand || f.Asleep || f.OffBy != "" || f.Action != "" {
			continue
		}

		names = append(names, f.Name)
		holders = appendNew(holders, f.Holder)
	}

	if len(names) == 0 {
		return ""
	}

	text := strings.Join(names, ", ")
	if len(holders) > 0 {
		text += ": " + strings.Join(holders, ", ")
	}

	return text
}

// appendNew adds s to list unless s is empty or already there.
func appendNew(list []string, s string) []string {
	if s == "" || slices.Contains(list, s) {
		return list
	}

	return append(list, s)
}

// NewKeeper is the board saved at saved, with a state for each scheduled job of jobs, which are in start order.
func NewKeeper(saved string, man *features.Manifest, jobs []features.JobSpec) *Keeper {
	b := &Keeper{saved: saved, dirty: make(chan struct{}, 1), urgent: make(chan struct{}, 1), describe: cmux.SetDescription, b: Board{
		Statuses: defaultStatuses(),
		Name:     patrolName, Version: build.String(), State: stateIdle, Problems: map[string]*Problem{},
		Errors: map[string]string{SlotTasks: "", SlotReviews: "", SlotMRs: ""},
		Jobs:   map[string]*JobState{}, Tasks: []tasks.Task{}, Reviews: []Review{}, Plugins: []web.PluginVersion{},
		Watch: []mrwatch.TaskOut{}, MRs: []mrwatch.MROut{}, Releases: []release.Release{}, Actions: map[string]Action{},
		Sessions: []session.Session{}, Parked: []session.Session{}, Research: []ResearchReport{}, jobs: slices.Clone(jobs), man: man}}

	b.lim = DefaultLimits()
	b.throttle = b.lim.PublishThrottle
	b.b.BeatEvery = int64(b.lim.Heartbeat / time.Second)

	for i := range jobs {
		if jobs[i].Scheduled() {
			b.b.Jobs[jobs[i].ID] = &JobState{}
		}
	}

	return b
}

// Load restores the last published lists, so the sidebar is not empty until the first checks finish; it returns the
// version that published them.
func (b *Keeper) Load() (string, bool) {
	data, err := os.ReadFile(b.saved)
	if err != nil {
		return "", false
	}

	var prev Board
	if json.Unmarshal(data, &prev) != nil || prev.Name != patrolName {
		return "", false
	}

	b.Update(func(n *Board) {
		n.Tasks, n.Reviews, n.Watch, n.MRs, n.Plugins = prev.Tasks, prev.Reviews, prev.Watch, prev.MRs, prev.Plugins
		n.Releases, n.Disk, n.Cleanup, n.Reset = prev.Releases, prev.Disk, prev.Cleanup, prev.Reset
		n.BusFailures = prev.BusFailures
	})

	return prev.Version, true
}

// OnChange is called after every update; set it before the board is shared.
func (b *Keeper) OnChange(fn func(...features.Topic)) { b.onChange = fn }

// Update changes the board and moves every Keeper section.
func (b *Keeper) Update(fn func(*Board)) { b.update(fn) }

// UpdateOf is Update for a change that only moves the sections reading topic.
func (b *Keeper) UpdateOf(topic features.Topic, fn func(*Board)) { b.update(fn, topic) }

// Republish has the sidebar sent again, moving no Keeper section.
func (b *Keeper) Republish() {
	select {
	case b.dirty <- struct{}{}:
	default:
	}
}

func (b *Keeper) View(fn func(*Board)) {
	b.mu.Lock()
	defer b.mu.Unlock()

	fn(&b.b)
}

// MRTitle is the cached title of the MR at url, "" when unknown.
func (b *Keeper) MRTitle(url string) (title string) {
	b.View(func(n *Board) {
		if i := slices.IndexFunc(n.MRs, func(m mrwatch.MROut) bool { return m.URL == url }); i >= 0 {
			title = n.MRs[i].Title
		}
	})

	return title
}

const (
	publishRetry = 2 * time.Second
	// publishGrace is how long publishes may keep timing out before it is a failure.
	publishGrace = time.Minute
	// stuckPeriods is how many periods a job runs late, awake, before it is a cause; a scan gap over as many heartbeats is no awake time.
	stuckPeriods = 3
	// notifyTimeout bounds a failure's cmux notification, which outlives its caller.
	notifyTimeout = 5 * time.Second
)

// Action records a sidebar command's progress on target; err fills a failed state's reason.
func (b *Keeper) Action(target, cmd, state string, err error) {
	b.record(target, cmd, state, err, false)
}

// Refuse records a command's routine refusal on target as a failed action that raises no cause.
func (b *Keeper) Refuse(target, cmd string, err error) {
	b.record(target, cmd, ActionFailed, err, true)
}

// ActionDetail sets the detail of target's action while it runs.
func (b *Keeper) ActionDetail(target, detail string) {
	b.Update(func(n *Board) {
		if a, ok := n.Actions[target]; ok && a.State == ActionRunning && a.Detail != detail {
			a.Detail = detail
			n.Actions[target] = a
		}
	})
}

// ForgetFailed removes target's action when it is a failed cmd, and says whether it did.
func (b *Keeper) ForgetFailed(target, cmd string) bool {
	forgot := false

	b.Update(func(n *Board) {
		if a, ok := n.Actions[target]; ok && a.Cmd == cmd && a.State == ActionFailed {
			delete(n.Actions, target)

			forgot = true
		}
	})

	return forgot
}

// Input notes a command line read; begin and end count the commands running.
func (b *Keeper) Input() {
	b.lastInput.Store(time.Now().Unix())
	b.Update(func(*Board) {})
}

func (b *Keeper) Begin() {
	b.inflight.Add(1)
	b.Update(func(*Board) {})
}

func (b *Keeper) End() {
	b.inflight.Add(-1)
	b.Update(func(*Board) {})
}

// EventError is the journal event of a failure: payload key and fingerprint, text the failure.
const EventError = "patrol.error"

const errorSeenQuery = `SELECT at FROM event WHERE kind = ? AND json_extract(payload, '$.key') = ?
	AND json_extract(payload, '$.fingerprint') = ? ORDER BY seq DESC LIMIT 1`

// SetJournal has Failf and Errorf record each new failure in q's journal; set it before the board is shared.
func (b *Keeper) SetJournal(q store.Querier) { b.jr = q }

// MuteSchema turns on or off the drop of the errors a database ahead of this build raises.
func (b *Keeper) MuteSchema(on bool) { b.schemaMute.Store(on) }

// Errorf logs a failure as an error record and journals it under key, without a problem or banner.
func (b *Keeper) Errorf(ctx context.Context, key, format string, args ...any) {
	text := strings.TrimSpace(fmt.Sprintf(format, args...))

	said(b, text)
	emit(b, slog.LevelError, text, errAttrs(key, 0, "")...)
	b.recordError(ctx, key, text, "", 0, "", false)
}

// pageIdentityCap keeps the fingerprint clear of web's detail cap, which cuts a long stack where the leading lines end.
const pageIdentityCap = 3000

// PageError is Errorf for the page's report; detail's leading `route:`, `measured:` and `commits:` lines stay out of the fingerprint.
func (b *Keeper) PageError(ctx context.Context, key, message, detail string) {
	stack := detail
	for _, prefix := range []string{"route: ", "measured: ", "commits: "} {
		if strings.HasPrefix(stack, prefix) {
			_, stack, _ = strings.Cut(stack, "\n")
		}
	}

	text := strings.TrimSpace("page: " + message + "\n" + detail)

	said(b, text)
	emit(b, slog.LevelError, text, errAttrs(key, 0, "")...)
	b.recordErrorAs(ctx, key, text, "page: "+message+"\n"+stack[:min(len(stack), pageIdentityCap)], "", 0, "", false)
}

// ErrorfFor is Errorf for a failure of item (0: none) and its task, which the record and event carry.
//
//nolint:goprintffuncname // the name is the plan's, and #1267 reads it
func (b *Keeper) ErrorfFor(ctx context.Context, key string, item int64, task, format string, args ...any) {
	text := strings.TrimSpace(fmt.Sprintf(format, args...))

	said(b, text)
	emit(b, slog.LevelError, text, errAttrs(key, item, task)...)
	b.recordError(ctx, key, text, "", item, task, false)
}

// ErrorfForAs is ErrorfFor with the fingerprint taken of identity instead of the text.
//
//nolint:goprintffuncname // named like ErrorfFor
func (b *Keeper) ErrorfForAs(ctx context.Context, key, identity string, item int64, task, format string, args ...any) {
	text := strings.TrimSpace(fmt.Sprintf(format, args...))

	said(b, text)
	emit(b, slog.LevelError, text, errAttrs(key, item, task)...)
	b.recordErrorAs(ctx, key, text, identity, "", item, task, false)
}

// WarnfFor logs a warning record under key for item (0: none) and its task; it journals nothing.
//
//nolint:goprintffuncname // named like ErrorfFor
func (b *Keeper) WarnfFor(key string, item int64, task, format string, args ...any) {
	text := strings.TrimSpace(fmt.Sprintf(format, args...))

	said(b, text)
	emit(b, slog.LevelWarn, text, errAttrs(key, item, task)...)
}

func errAttrs(key string, item int64, task string) []slog.Attr {
	attrs := []slog.Attr{slog.String("key", key)}

	if item != 0 {
		attrs = append(attrs, slog.Int64("item", item))
	}

	if task != "" {
		attrs = append(attrs, slog.String("task", task))
	}

	return attrs
}

// Failf logs an error record, journals it and lists it under key; a key new to the list also shows a banner.
func (b *Keeper) Failf(ctx context.Context, key, format string, args ...any) {
	text := strings.TrimSpace(fmt.Sprintf(format, args...))

	if b.muted(text) {
		return
	}

	said(b, text)
	emit(b, slog.LevelError, text, slog.String("key", key))

	// The publish pass journals a check problem no check claims.
	if !strings.HasPrefix(key, checkPrefix) {
		b.recordError(ctx, key, text, "", 0, "", false)
	}

	b.list(ctx, key, text, false)
}

// Alertf is Failf for a normal state the user must see: a warn record, never journaled.
func (b *Keeper) Alertf(ctx context.Context, key, format string, args ...any) {
	text := strings.TrimSpace(fmt.Sprintf(format, args...))

	if b.muted(text) {
		return
	}

	said(b, text)
	emit(b, slog.LevelWarn, text, slog.String("key", key))
	b.list(ctx, key, text, true)
}

// BusFailure is a failed row of Table, delivery or subscription, with the `what` and `why` the Garage shows.
type BusFailure struct {
	Table string `json:"table"`
	ID    int64  `json:"id"`
	At    int64  `json:"at"`
	What  string `json:"what"`
	Why   string `json:"why"`
}

// SetBusFailures records the failed delivery and subscription rows; a repeat publishes nothing.
func (b *Keeper) SetBusFailures(list []BusFailure) {
	same := false

	b.View(func(v *Board) { same = slices.Equal(v.BusFailures, list) })

	if !same {
		b.Update(func(v *Board) { v.BusFailures = list })
	}
}

// SetConfigPending records the config.yml keys that wait for a reload; a repeat publishes nothing.
func (b *Keeper) SetConfigPending(keys []string) {
	same := false

	b.View(func(v *Board) { same = slices.Equal(v.ConfigPending, keys) })

	if !same {
		b.Update(func(v *Board) { v.ConfigPending = keys })
	}
}

// JobFault is an agent job whose latest run is a fault, with the run's time and the reason.
type JobFault struct {
	Job     string `json:"job"`
	Label   string `json:"label"`
	Owner   string `json:"owner"`
	Feature string `json:"feature,omitempty"`
	Every   string `json:"every,omitempty"`
	Why     string `json:"why"`
	At      int64  `json:"at"`
}

// SetJobFaults records the jobs whose latest run is a fault; a repeat publishes nothing.
func (b *Keeper) SetJobFaults(list []JobFault) {
	same := false

	b.View(func(v *Board) { same = slices.Equal(v.JobFaults, list) })

	if !same {
		b.Update(func(v *Board) { v.JobFaults = list })
	}
}

// BrokenPin is a pin whose target is gone, with the reason.
type BrokenPin struct {
	ID    int64  `json:"id"`
	Route string `json:"route"`
	Why   string `json:"why"`
	// Feature is the feature whose module found the pin broken.
	Feature string `json:"feature,omitempty"`
}

// SetBrokenPins records the pins whose target is gone; a repeat publishes nothing.
func (b *Keeper) SetBrokenPins(list []BrokenPin) {
	same := false

	b.View(func(v *Board) { same = slices.Equal(v.BrokenPins, list) })

	if !same {
		b.Update(func(v *Board) { v.BrokenPins = list })
	}
}

// SetFiles records the count of open proposals; a repeat publishes nothing.
func (b *Keeper) SetFiles(n int) {
	same := false

	b.View(func(v *Board) { same = v.Files == n })

	if !same {
		b.Update(func(v *Board) { v.Files = n })
	}
}

// SetPage records the route the page shows; a repeat publishes nothing.
func (b *Keeper) SetPage(route string) {
	same := false

	b.View(func(n *Board) { same = n.Page == route })

	if !same {
		b.Update(func(n *Board) { n.Page = route })

		select {
		case b.urgent <- struct{}{}:
		default:
		}
	}
}

func (b *Keeper) Dismiss(key string) {
	present := false

	b.View(func(n *Board) { _, present = n.Problems[key] })

	if present {
		b.Update(func(n *Board) { delete(n.Problems, key) })
	}
}

// pausedJob says a network or gated job waits for its feature, which is not live; a feature without a row counts as live.
func pausedJob(n *Board, spec *JobSpec) bool {
	if spec.Class != JobClassNetwork && !spec.Gated {
		return false
	}

	feature := n.man.OwnerOfJob(spec.ID)

	return slices.ContainsFunc(n.Features, func(f web.FeatureRow) bool { return f.Name == feature && !f.Live })
}

// Started marks a job running; only a network job's start redraws the board, as a local job reads patrol's own state.
func (b *Keeper) Started(name string) {
	if spec := b.spec(name); spec.Class != JobClassNetwork {
		b.mu.Lock()
		b.b.Jobs[name].Running = true
		b.mu.Unlock()

		return
	}

	b.UpdateOf(features.TopicJobs, func(n *Board) { n.Jobs[name].Running = true })
}

// SetSidebarRows sets where the sidebar's feature rows come from.
func (b *Keeper) SetSidebarRows(rows func(context.Context) []features.SidebarRow) {
	b.mu.Lock()
	b.sidebarRows = rows
	b.mu.Unlock()
}

// SetGarageLink sets how the sidebar's Garage counts get the page's verdicts, groups and seen drops.
func (b *Keeper) SetGarageLink(link func(context.Context, *web.Dashboard) error) {
	b.mu.Lock()
	b.garageLink = link
	b.mu.Unlock()
}

// SetJobHold sets where the scheduler's hold state comes from; state is called under the board's lock.
func (b *Keeper) SetJobHold(state func() (held bool, released time.Time)) {
	b.mu.Lock()
	b.jobHold = state
	b.mu.Unlock()
}

// SetJobSkipped sets where a job's next tick after a dropped one comes from; skipped is called under the board's lock.
func (b *Keeper) SetJobSkipped(skipped func(id string) time.Time) {
	b.mu.Lock()
	b.jobSkipped = skipped
	b.mu.Unlock()
}

// SetJobOwners sets the owner each scheduled job's page row names.
func (b *Keeper) SetJobOwners(owners map[string]string) {
	b.UpdateOf(features.TopicJobs, func(n *Board) {
		for id, owner := range owners {
			if s := n.Jobs[id]; s != nil {
				s.Owner = owner
			}
		}
	})
}

// AddJobs enters jobs that start after NewKeeper, a scheduled one with an empty state; a job already entered stays.
func (b *Keeper) AddJobs(specs []features.JobSpec) {
	b.UpdateOf(features.TopicJobs, func(n *Board) {
		for i := range specs {
			id := specs[i].ID

			if !slices.ContainsFunc(n.jobs, func(s features.JobSpec) bool { return s.ID == id }) {
				n.jobs = append(n.jobs, specs[i])
			}

			if specs[i].Scheduled() && n.Jobs[id] == nil {
				n.Jobs[id] = &JobState{}
			}
		}
	})
}

func (b *Keeper) Finished(name string, err error, every time.Duration) {
	now := time.Now()

	b.UpdateOf(features.TopicJobs, func(n *Board) {
		s := n.Jobs[name]
		s.Running, s.at, s.next = false, now, now.Add(every)
		s.late, s.stuck = 0, false
		s.Every = every.Round(time.Second).String()
		s.Error = ""

		if err != nil {
			s.Error = Truncate(err.Error())
		}

		if spec := b.spec(name); spec.Slot != "" {
			n.Errors[spec.Slot] = ""

			for i := range n.jobs {
				if n.jobs[i].Slot == spec.Slot && n.Jobs[n.jobs[i].ID].Error != "" {
					n.Errors[spec.Slot] = n.Jobs[n.jobs[i].ID].Error
				}
			}
		}
	})
}

// held says a successful command stays, and its button hidden, while its row still shows the state it changed.
func held(a *Action, url string, n *Board) bool {
	if a.State != ActionDone {
		return false
	}

	switch a.Cmd {
	case dispatch.CmdStage, dispatch.CmdRebase, dispatch.CmdMerge:
		return a.SHA != "" && slices.ContainsFunc(n.MRs, func(m mrwatch.MROut) bool { return m.URL == url && m.SHA == a.SHA })
	case dispatch.CmdTag:
		return slices.ContainsFunc(n.Releases, func(r release.Release) bool { return r.URL == url && r.Tag == "" })
	case dispatch.CmdProd:
		return slices.ContainsFunc(n.Releases, func(r release.Release) bool { return r.URL == url && r.Prod == release.ProdManual })
	}

	return false
}

// markJob flags a job paused or overdue; one held by a feature that is not live, a stop (DuringStop jobs excepted) or a
// scheduler hold is not late, and after a scheduler hold lateness restarts. step is the awake time since the last scan.
func markJob(n *Board, spec *JobSpec, s *JobState, now time.Time, step time.Duration) {
	s.Paused = pausedJob(n, spec)
	held := s.Paused || n.schedHeld || n.Stop != nil && !spec.DuringStop
	period := max(jobEvery(s), time.Minute)

	anchor := s.next
	if n.released.After(anchor) {
		anchor = n.released
	}

	waiting := !held && !s.Running && !s.next.IsZero()
	s.Overdue = waiting && now.Sub(anchor) > period

	if waiting && now.After(anchor) {
		s.late = min(s.late+step, now.Sub(anchor))
	} else {
		s.late = 0
	}

	s.stuck = s.late > stuckPeriods*period
}

// scanStep is the awake time since the last scan; a gap over three heartbeats (sleep or a stopped loop) counts as none.
func scanStep(n *Board, now time.Time) time.Duration {
	step := now.Sub(n.scanned)
	if n.scanned.IsZero() || step < 0 || step > stuckPeriods*cmp.Or(time.Duration(n.BeatEvery)*time.Second, defaultHeartbeat) {
		step = 0
	}

	n.scanned = now

	return step
}

func jobEvery(s *JobState) time.Duration {
	every, _ := time.ParseDuration(s.Every)

	return every
}

// dropOld removes finished actions and problems past their keep.
func dropOld(n *Board, now time.Time, lim *Limits) {
	for k, a := range n.Actions {
		kept := lim.ActionKept
		if a.State == ActionFailed {
			kept = lim.FailedKept
		}

		if a.State != ActionRunning && a.State != ActionQueued && now.Sub(time.Unix(a.At, 0)) > kept && !held(&a, k, n) {
			delete(n.Actions, k)
		}
	}

	for k, p := range n.Problems {
		if now.Sub(time.Unix(p.At, 0)) > lim.ProblemKept {
			delete(n.Problems, k)
		}
	}
}

// followSkipped moves each scheduled job's next run forward past the ticks the scheduler dropped.
func followSkipped(n *Board, skipped func(id string) time.Time) {
	for i := range n.jobs {
		if !n.jobs[i].Scheduled() {
			continue
		}

		s := n.Jobs[n.jobs[i].ID]
		if at := skipped(n.jobs[i].ID); at.After(s.next) {
			s.next = at
		}
	}
}

// scanJobs marks paused and overdue jobs and returns the labels of the running network ones, the last network
// refresh and the next one.
func scanJobs(n *Board, now time.Time) (running []string, at, next time.Time) {
	step := scanStep(n, now)

	for i := range n.jobs {
		spec := &n.jobs[i]
		if !spec.Scheduled() {
			continue
		}

		s := n.Jobs[spec.ID]

		if s.Running && spec.Class == JobClassNetwork {
			running = append(running, spec.Label)
		}

		markJob(n, spec, s, now, step)

		if spec.Class != JobClassNetwork || s.at.IsZero() {
			continue
		}

		if s.at.After(at) {
			at = s.at
		}

		if next.IsZero() || s.next.Before(next) {
			next = s.next
		}
	}

	return running, at, next
}

// Publish writes the description whenever the board changed and on every heartbeat, never the same bytes twice.
func (b *Keeper) Publish(ctx context.Context) {
	tick := time.NewTicker(b.throttle)
	defer tick.Stop()

	beat := time.NewTicker(b.lim.Heartbeat)
	defer beat.Stop()

	last, lastFull, beatAt := "", "", time.Now().Unix()

	for {
		select {
		case <-ctx.Done():
			return
		case <-b.dirty:
		case <-b.urgent:
		case <-beat.C:
			beatAt = time.Now().Unix()

			b.retryErrors() //nolint:contextcheck // the write takes its own context
		}

		last, lastFull = b.publishOnce(ctx, beatAt, last, lastFull)

		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-b.urgent:
		}
	}
}

// Truncate cuts an error text to 200 bytes on a rune boundary.
func Truncate(s string) string {
	n := 200
	if len(s) <= n {
		return s
	}

	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}

	return s[:n]
}

// SetLogger sets the logger the board's records go to; unset, they go to slog's default.
func (b *Keeper) SetLogger(l *slog.Logger) { b.logger.Store(l) }

// SetLog logs the board's records as JSON lines to the rolling file path.
func (b *Keeper) SetLog(path string) {
	b.SetLogger(slog.New(logs.NewHandler(logs.NewFile(path), slog.LevelDebug)))
}

// callerSkip is the frames from runtime.Callers to the caller of the Keeper method that called emit.
const callerSkip = 3

// emit logs one record whose source is the caller of the Keeper method that called it; a nil b logs to slog's default.
func emit(b *Keeper, level slog.Level, msg string, attrs ...slog.Attr) {
	if b.muted(msg) {
		return
	}

	l := slog.Default()

	if b != nil {
		if x := b.logger.Load(); x != nil {
			l = x
		}
	}

	var pcs [1]uintptr

	runtime.Callers(callerSkip, pcs[:])

	r := slog.NewRecord(time.Now(), level, msg, pcs[0])
	r.AddAttrs(attrs...)

	handle(l.Handler(), &r)
}

// handle writes r to h when h takes its level.
//
//nolint:contextcheck,nolintlint // its callers Sayf and Warnf take no ctx; contextcheck reads this itself
func handle(h slog.Handler, r *slog.Record) {
	ctx := context.Background()
	if h.Enabled(ctx, r.Level) {
		_ = h.Handle(ctx, *r)
	}
}

// said keeps msg as the board's last line.
func said(b *Keeper, msg string) {
	if b != nil {
		b.lastSaid.Store(time.Now().Format("15:04:05") + " " + msg)
	}
}

// Sayf logs an info record; the board keeps the line for LastSaid.
func (b *Keeper) Sayf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)

	said(b, msg)
	emit(b, slog.LevelInfo, strings.TrimSpace(msg))
}

// SayFor is Sayf for a line about item.
//
//nolint:goprintffuncname // the name is the plan's, beside Sayf
func (b *Keeper) SayFor(item int64, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)

	said(b, msg)
	emit(b, slog.LevelInfo, strings.TrimSpace(msg), slog.Int64("item", item))
}

// Warnf logs a warn record.
func (b *Keeper) Warnf(format string, args ...any) {
	emit(b, slog.LevelWarn, strings.TrimSpace(fmt.Sprintf(format, args...)))
}

// Terminalf prints a timestamped line to patrol's terminal, the loop's only terminal writer.
func (b *Keeper) Terminalf(format string, args ...any) {
	fmt.Println(time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, args...)) //nolint:forbidigo // the terminal line
}

func (b *Keeper) LastSaid() string {
	s, _ := b.lastSaid.Load().(string)

	return s
}

const clearTimeout = 3 * time.Second

// Clear empties the workspace description, so the sidebar sees a stopped patrol; a closed workspace's error is dropped.
func (b *Keeper) Clear(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, clearTimeout)
	defer cancel()

	_ = b.describe(ctx, "")
}

// SetDescribe replaces the function that writes the workspace description; for tests.
func (b *Keeper) SetDescribe(fn func(context.Context, string) error) { b.describe = fn }

// list puts text under key among the problems; a key new to the list also shows a banner.
func (b *Keeper) list(ctx context.Context, key, text string, alert bool) {
	b.mu.Lock()

	p, seen := b.b.Problems[key]
	if !seen {
		p = &Problem{}
		b.b.Problems[key] = p
	}

	p.Text, p.At, p.Count, p.Alert = text, time.Now().Unix(), p.Count+1, alert
	b.mu.Unlock()

	// A repeat goes out with the next publish: signalling it would loop a failing publish.
	if seen {
		return
	}

	b.Update(func(*Board) {})

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notifyTimeout)
	defer cancel()

	_ = cmux.Notify(ctx, patrolName, key, text, "")
}

// muted says text is a schema error to drop; a nil b drops nothing.
func (b *Keeper) muted(text string) bool {
	return b != nil && b.schemaMute.Load() && (strings.Contains(text, "no such column") || strings.Contains(text, "no such table"))
}

func (b *Keeper) update(fn func(*Board), topics ...features.Topic) {
	b.mu.Lock()
	fn(&b.b)
	b.mu.Unlock()

	select {
	case b.dirty <- struct{}{}:
	default:
	}

	if b.onChange != nil {
		b.onChange(topics...)
	}
}

// spec is the job's spec, the zero one for a name no job has; the specs never change after NewKeeper.
func (b *Keeper) spec(name string) features.JobSpec {
	i := slices.IndexFunc(b.b.jobs, func(s features.JobSpec) bool { return s.ID == name })
	if i < 0 {
		return features.JobSpec{}
	}

	return b.b.jobs[i]
}

func (b *Keeper) record(target, cmd, state string, err error, refused bool) {
	now := time.Now()

	b.Update(func(n *Board) {
		a := Action{Cmd: cmd, State: state, At: now.Unix(), Refused: refused}

		if prev := n.Actions[target]; prev.Cmd == cmd && state != ActionQueued {
			a.SHA = prev.SHA
		}

		switch {
		case state == ActionQueued:
			for i := range n.MRs {
				m := &n.MRs[i]

				if m.URL == target {
					a.SHA = m.SHA
				}
			}
		case err != nil:
			a.Error = err.Error()
		}

		n.Actions[target] = a
	})
}

// recordError journals text once per key and fingerprint within the seen window, across restarts, with the rule answering it.
func (b *Keeper) recordError(ctx context.Context, key, text, rule string, item int64, task string, overdue bool) {
	b.recordErrorAs(ctx, key, text, text, rule, item, task, overdue)
}

// recordErrorAs is recordError with the fingerprint taken of identity instead of text.
func (b *Keeper) recordErrorAs(_ context.Context, key, text, identity, rule string, item int64, task string, overdue bool) {
	if b.jr == nil || b.muted(text) {
		return
	}

	fp := journal.Fingerprint(identity)
	pair := key + "\x00" + fp

	rec := pendingError{key: key, fp: fp, text: text, rule: rule, item: item, task: task, overdue: overdue}
	b.attemptError(pair, &rec) //nolint:contextcheck // the write takes its own context
}

// retryErrors writes the pending events, stopping at the first failure so a held writer costs one notifyTimeout.
func (b *Keeper) retryErrors() {
	b.errMu.Lock()
	pending := maps.Clone(b.errPending)
	b.errMu.Unlock()

	for pair := range pending {
		rec := pending[pair]
		if !b.attemptError(pair, &rec) {
			return
		}
	}
}

// attemptError writes the pair's pending event, else rec, unless the pair is seen or being written; false: the write failed.
func (b *Keeper) attemptError(pair string, next *pendingError) bool {
	b.errMu.Lock()

	if at, done := b.errSeen[pair]; done && time.Since(at) < b.lim.SeenFor {
		b.errMu.Unlock()

		return true
	}

	if b.errSeen == nil {
		b.errSeen, b.errPending = map[string]time.Time{}, map[string]pendingError{}
	}

	rec, ok := b.errPending[pair]
	if !ok {
		rec = *next
	}

	b.errSeen[pair] = time.Now()
	b.errMu.Unlock()

	// A fresh context: the caller's may hold a transaction, which a query on the DB must not join.
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()

	at, err := b.writeError(ctx, rec.key, rec.fp, rec.text, rec.rule, rec.item, rec.task, rec.overdue)

	b.errMu.Lock()

	if err == nil {
		b.errSeen[pair] = at
		delete(b.errPending, pair)
	} else {
		delete(b.errSeen, pair)
		b.errPending[pair] = rec
	}

	b.errMu.Unlock()

	if err != nil {
		emit(b, slog.LevelWarn, fmt.Sprintf("journal %s of %s: %v", EventError, rec.key, err), slog.String("key", rec.key))
	}

	return err == nil
}

// writeError returns the pair's newest event time; past the seen window it records a new event with `previous`.
func (b *Keeper) writeError(ctx context.Context, key, fp, text, rule string, item int64, task string, overdue bool) (time.Time, error) {
	last, err := store.One(ctx, b.jr, func(s store.Scanner) (int64, error) {
		var at int64

		err := s.Scan(&at)

		return at, err
	}, errorSeenQuery, EventError, key, fp)

	payload := map[string]any{"key": key, "fingerprint": fp, "rule": rule}
	if overdue {
		payload["overdue"] = true
	}

	switch {
	case err == nil:
		if time.Since(time.Unix(last, 0)) < b.lim.SeenFor {
			return time.Unix(last, 0), nil
		}

		payload["previous"] = last
	case !errors.Is(err, store.ErrNotFound):
		return time.Time{}, fmt.Errorf("look up: %w", err)
	}

	now := time.Now()

	_, err = journal.Record(ctx, b.jr, &journal.Event{
		Kind: EventError, Actor: patrolName, Text: text, At: now.Unix(), Item: item, Task: task,
		Payload: journal.JSON(payload),
	})

	return now, err
}

func defaultStatuses() tasktracker.Statuses {
	var s tasktracker.Statuses

	s.Defaults()

	return s
}

// ResearchReports lists the reports under work/tasks/research, newest first; a dir without report.md is skipped.
func ResearchReports(work string) []ResearchReport {
	reports := []ResearchReport{}

	found, _ := filepath.Glob(filepath.Join(work, "tasks", "research", "*", "report.md"))
	for _, f := range found {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}

		dir := filepath.Dir(f)
		slug := filepath.Base(dir)
		files := []string{"report.md"}

		notes, _ := filepath.Glob(filepath.Join(dir, "notes-*.md"))
		for _, n := range notes {
			files = append(files, filepath.Base(n))
		}

		reports = append(reports, ResearchReport{Slug: slug, Title: cmp.Or(reportTitle(f), slug), At: info.ModTime().Unix(), Files: files})
	}

	slices.SortStableFunc(reports, func(x, y ResearchReport) int {
		return cmp.Or(cmp.Compare(y.At, x.At), strings.Compare(x.Slug, y.Slug))
	})

	return reports
}

// titleScan is how much of a report's start is searched for its heading.
const titleScan = 1 << 14

// reportTitle is the first `# ` heading of a markdown file, or "".
func reportTitle(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	head, _ := io.ReadAll(io.LimitReader(f, titleScan))

	for l := range strings.SplitSeq(string(head), "\n") {
		if t, ok := strings.CutPrefix(l, "# "); ok {
			return strings.TrimSpace(t)
		}
	}

	return ""
}

// ShortTarget is an MR URL as its project's last segment and number; anything else is itself.
func ShortTarget(key string) string {
	project, n, ok := strings.Cut(key, "/-/merge_requests/")
	if !ok {
		return key
	}

	return project[strings.LastIndex(project, "/")+1:] + "!" + n
}

// summarize fills the header: what runs now, the last and next network refreshes; old finished actions go.
func (b *Keeper) summarize(n *Board) {
	now := time.Now()
	n.Last, _ = b.lastSaid.Load().(string)
	n.Inflight, n.LastInput, n.PublishError = int(b.inflight.Load()), b.lastInput.Load(), b.publishErr

	dropOld(n, now, &b.lim)

	if b.jobHold != nil {
		n.schedHeld, n.released = b.jobHold()
	}

	if b.jobSkipped != nil {
		followSkipped(n, b.jobSkipped)
	}

	running, at, next := scanJobs(n, now)

	n.Step, n.State = "", stateIdle

	switch {
	case n.Stop != nil:
		n.State, n.Step = stateChecking, stateStopping
	case heldText(n.Features) != "":
		n.State = stateHeld
	case len(running) > 0:
		n.State, n.Step = stateChecking, strings.Join(running, ", ")+"…"
	}

	if !at.IsZero() {
		n.At, n.Next = at.Format("15:04"), next.Format("15:04")
	}
}

// describeSide publishes the sidebar's bytes and returns what was published: none after a failure, so the same bytes
// go again after a pause rather than wait for the next change. A failure is raised at once, a socket timeout only
// once its streak lasts publishGrace.
func (b *Keeper) describeSide(ctx context.Context, side string) string {
	began := time.Now()

	err := b.describe(ctx, side)
	if err != nil {
		b.setPublishError(err.Error())
		b.publishFailed(ctx, began, err)
		time.AfterFunc(publishRetry, func() { b.Update(func(*Board) {}) })

		return ""
	}

	b.slowSince, b.slowRaised = time.Time{}, false
	b.setPublishError("")

	return side
}

// publishFailed logs or raises the failure of the publish attempt that began at began; a raised streak only
// refreshes its problem, so it stays listed without a second error record.
func (b *Keeper) publishFailed(ctx context.Context, began time.Time, err error) {
	text := fmt.Sprintf("publish: %v", err)

	if !errors.Is(err, os.ErrDeadlineExceeded) {
		b.Failf(ctx, "publish", "%s", text)

		return
	}

	if b.slowSince.IsZero() {
		b.slowSince = began
	}

	if !b.slowRaised && time.Since(b.slowSince) >= publishGrace {
		b.slowRaised = true
		b.Failf(ctx, "publish", "%s", text)

		return
	}

	b.WarnfFor("publish", 0, "", "%s", text)

	if b.slowRaised {
		b.list(ctx, "publish", text, false)
	}
}

// publishOnce sends the sidebar's part and saves the board, each only when it differs from the last.
func (b *Keeper) publishOnce(ctx context.Context, beatAt int64, last, lastFull string) (side, full string) {
	var (
		data, sideData []byte
		causes         []journalCause
	)

	b.mu.Lock()
	source, link := b.sidebarRows, b.garageLink
	b.mu.Unlock()

	var rows []features.SidebarRow
	if source != nil {
		rows = source(ctx)
	}

	var raw []web.Cause

	b.View(func(n *Board) { raw = causesOf(n, jobRows(n)) })

	b.saveFeatures(ctx, beatAt)

	d := &web.Dashboard{Causes: raw}

	if link != nil {
		d.Causes = slices.Clone(raw)

		if link(ctx, d) != nil {
			d = &web.Dashboard{Causes: raw}
		}
	}

	b.View(func(n *Board) {
		n.Beat = beatAt
		b.summarize(n)
		data, _ = json.Marshal(n)
		s := sidebarOf(n)
		s.Features = shownRows(n, rows, s.Page)
		s.Garage = GarageCounts(d)
		sideData, _ = json.Marshal(s)
		causes = journaledCauses(n, jobRows(n))
	})

	for _, c := range causes {
		b.recordError(ctx, c.key, c.text, c.rule, 0, "", c.overdue)
	}

	if string(sideData) != last {
		last = b.describeSide(ctx, string(sideData))
	}

	if string(data) != lastFull {
		lastFull = string(data)

		if os.WriteFile(b.saved+".tmp", data, 0o600) == nil {
			_ = os.Rename(b.saved+".tmp", b.saved)
		}
	}

	return last, lastFull
}

// saveFeatures writes the feature rows to feature_state when they or the beat changed since the last write.
func (b *Keeper) saveFeatures(ctx context.Context, beatAt int64) {
	b.mu.Lock()
	jr := b.jr
	every := b.lim.Heartbeat
	b.mu.Unlock()

	if jr == nil {
		return
	}

	var (
		rows []web.FeatureRow
		chk  []web.CheckRow
	)

	b.View(func(n *Board) { rows, chk = slices.Clone(n.Features), slices.Clone(n.Checks) })

	data, err := json.Marshal([]any{rows, chk})
	if err != nil {
		b.Failf(ctx, "feature state", "%v", err)

		return
	}

	key := fmt.Sprintf("%d %s", beatAt, data)

	b.mu.Lock()
	same := b.featSaved == key
	b.mu.Unlock()

	if same {
		return
	}

	if err := errors.Join(SaveFeatureStates(ctx, jr, rows, beatAt, every), SaveCheckStates(ctx, jr, chk)); err != nil {
		b.Failf(ctx, "feature state", "%v", err)

		return
	}

	b.mu.Lock()
	b.featSaved = key
	b.mu.Unlock()
}

// setPublishError records why the board did not reach cmux without marking the board dirty, which would loop.
func (b *Keeper) setPublishError(msg string) {
	b.mu.Lock()
	b.publishErr = Truncate(msg)
	b.mu.Unlock()
}

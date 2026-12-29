package patrol

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sync/singleflight"

	"patrol/internal/area"
	"patrol/internal/areaboard"
	"patrol/internal/areachat"
	"patrol/internal/areamsg"
	"patrol/internal/areaout"
	"patrol/internal/autopilot"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/checks"
	"patrol/internal/clusters"
	"patrol/internal/cmux"
	"patrol/internal/config"
	"patrol/internal/containers"
	"patrol/internal/dashboard"
	"patrol/internal/devkube"
	"patrol/internal/dispatch"
	"patrol/internal/expert"
	"patrol/internal/features"
	forgepkg "patrol/internal/forge"
	"patrol/internal/gate"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/kube"
	"patrol/internal/lang"
	"patrol/internal/logs"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/profile"
	"patrol/internal/proposal"
	"patrol/internal/release"
	"patrol/internal/reviews"
	"patrol/internal/rollouts"
	"patrol/internal/roster"
	"patrol/internal/scheduler"
	"patrol/internal/session"
	"patrol/internal/settingrows"
	"patrol/internal/sock"
	"patrol/internal/standby"
	"patrol/internal/store"
	"patrol/internal/supervise"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	build "patrol/internal/version"
	"patrol/internal/vitals"
	"patrol/internal/web"
)

const (
	patrolName = "patrol"
	// The names the profiler and the runtime reader give the database pools.
	poolWriter = "writer"
	poolRead   = "read"
)

var (
	ErrNotInCmux = errors.New("run it inside cmux")
	ErrRunning   = errors.New("already running")
	ErrStopping  = errors.New("patrol is stopping")
	ErrOffline   = errors.New("feature held: starting a task or a review needs Jira and GitLab")

	errPanic       = errors.New("panic")
	errConfigCheck = errors.New("the new build refuses config.yml")
)

// A feature page's Recent lists at most featureEndedLimit sessions that ended within the ended span.
const featureEndedLimit = 20

type (
	Patrol struct {
		cfg      *Config
		manifest *features.Manifest
		kube     *kube.Config
		checks   *checks.Config
		standby  *standby.Config
		devkube  *devkube.Config

		// containers, cluster and taskTracker are set by SetProviders; nil answers with their package's ErrConfig.
		containers  containers.Runtime
		cluster     clusters.Cluster
		taskTracker tasktracker.Tracker

		// decks keeps the members' idle lines for a minute; tips are the commands' help lines they draw one from.
		decks dashboard.DeckCache
		tips  []string
		// log takes the warning lines; nil writes os.Stderr.
		log *logs.Logger

		commandCheck area.CommandCheck // refuses a command block an agent files; nil checks nothing
		// commandRefusal is the call of a command an agent's area run may not run; nil refuses nothing.
		commandRefusal func(agent, command string) string
		// commandAgentRun says agent's area run may run all of command; nil routes no step ask to an agent.
		commandAgentRun func(agent, command string) bool

		proposals     *proposal.Store
		proposalHooks func(*proposal.Proposal) proposal.Hooks
		patches       patchCache
		settings      settingrows.Reader
		buildCheck    func(ctx context.Context, appDir string, data []byte) error // nil: config.BuildCheck
		runningCheck  func(ctx context.Context, data []byte) error                // nil: config.CheckWith of bin/patrol
		// gateBuild and gateJudge replace config.Build and the `audit judge` run of the gate replay; tests set them.
		gateBuild func(ctx context.Context, appDir, bin string) error
		gateJudge func(ctx context.Context, bin string, from config.Origin, calls []gate.Call, settings string) ([]gate.Verdict, error)
		// fileState replaces version.FileState of bin/patrol; tests set it.
		fileState func(path string) (rev string, dirty bool, err error)
		// pollAt and pollErr cache the poll checks for a minute, so the network jobs share one run.
		// cfgMu is held over a whole config-check pass and guards cfgSeen, config.yml's stamp at the last one, and running.
		cfgMu       sync.Mutex
		cfgSeen     *cfgStamp
		configCheck func(ctx context.Context) (string, error) // nil runs this binary's
		// runningView and diskView are config.yml as loaded and as on disk; running is the settings in effect: the loaded
		// ones with each live key as the last applied edit has it.
		runningView  func() (*web.ConfigView, error)
		diskView     func() (*web.ConfigView, error)
		liveConfig   liveConfig
		running      []tracker.Setting
		pollMu       sync.Mutex
		pollAt       time.Time
		pollErr      error
		paths        *paths.Paths
		db           *sql.DB
		tasks        *tasks.Tasks
		cards        *card.Cards
		sessions     *session.Sessions
		gate         *gate.Config
		reviews      *reviews.Reviews
		web          *web.Server
		rollouts     *rollouts.Repository
		pilot        *autopilot.Autopilot
		previews     *preview.Host
		tracker      *tracker.Store
		runner       *issueflow.Runner
		instructions *instruction.Instructions
		gitlab       forgepkg.Forge
		watcher      *mrwatch.Watcher
		sched        *scheduler.Scheduler
		board        *dashboard.Keeper
		release      *release.Releaser
		// publishRollouts puts the rollouts on the board; the rollouts feature sets it.
		publishRollouts func(context.Context) error
		// say replaces sessions.Say for the steward ping; tests set it.
		say func(ctx context.Context, target, sender, text string) (bool, error)
		// askClose replaces sessions.AskToClose; tests set it.
		askClose func(ctx context.Context, name string, wait time.Duration) (bool, error)
		// startCall replaces tasks.Call; tests set it.
		startCall func(ctx context.Context, key string) error
		// reloadSidebar replaces cmux.ReloadSidebar; tests set it.
		reloadSidebar func(context.Context) error
		// scriptNow is the clock of the agents' job scripts; nil means time.Now, tests set it.
		scriptNow func() time.Time

		workspace string
		jobs      map[string]*scheduledJob
		// mods is the module registry, made on first use; outer are the modules Use gave.
		mods    *features.Registry
		modOnce sync.Once
		outer   []features.Module

		// localOff is the off local features' whys, localHeld the Hold's, localWaiting those with no answer yet; under localMu.
		localMu      sync.Mutex
		localOff     map[string]string
		localHeld    map[string]string
		localWaiting map[string]bool

		// lacks replaces roles.Lacks when set.
		lacks func() []features.Lack

		// started is when Run began, which a reload's exec resets; vitalsAt reads the runtime for the page and the CLI, made on first use.
		started    time.Time
		vitalsAt   *vitals.Sampler
		vitalsOnce sync.Once
		// vitalsDay keeps a day of the runtime's minute readings across reloads.
		vitalsDay   *vitals.History
		historyOnce sync.Once

		// profiles saves the runtime captures, nil until the page is wired.
		profiles *profile.Capturer
		captures captureGate

		// sup is the root of every goroutine the loop starts; loops and inflight are its children.
		sup     supervise.Node
		loops   supervise.Node
		known   bool
		pauseMu sync.Mutex
		// feat is each feature's state from the checks; a feature it lacks counts as live and ready. Under pauseMu.
		feat map[string]featureState
		// featSince is when each feature's live or ready last changed, Unix seconds. Under pauseMu.
		featSince map[string]int64
		// heldJobs marks the jobs jobHeld held for their feature, until they run or takeHeld takes them. Under pauseMu.
		heldJobs map[string]bool
		// reg holds the periodic checks' states; forceChecks makes watchChecks' next pass cover them all, checksWake wakes it.
		reg         *checks.Registry
		forceChecks atomic.Bool
		checksWake  chan struct{}
		// holdPrint is the last sessions run's card and rollout fingerprint per releasable task; only refreshHolds touches it.
		holdPrint map[string]string
		// actMu keeps a chat's acts and the settle of its run one at a time.
		actMu sync.Mutex
		// judging are the ids of the deputy verdicts whose runs this process waits for.
		judging sync.Map
		// deputyDueMu guards deputyDue, the timer that wakes the deputy when its pause for the user ends.
		deputyDueMu sync.Mutex
		deputyDue   *time.Timer
		// summing are the ids of the deputy's summaries whose runs this process waits for.
		summing sync.Map
		// landedMu is held while an expert call has the landed pages.
		landedMu sync.Mutex
		// landedDial and landedStart replace the landed socket's dial and startLanded; tests set them.
		landedDial  func(ctx context.Context) (net.Conn, error)
		landedStart func(ctx context.Context, i *tracker.Item) (LandedReply, func(), error)
		// queuedMu guards inferred, the busy_at that came from a cmux record, by session.
		queuedMu sync.Mutex
		inferred map[string]int64
		// staleAt and staleHead are when behind last ran and the HEAD log mtime it saw.
		staleAt, staleHead atomic.Int64
		// buildRev replaces the binary's own commit; tests set it.
		buildRev string
		// ancestors is runsLanded's merge-base answers by commit and build; a short sha misses proc's cache.
		ancestors sync.Map
		// rolledBack is why this start runs bin/patrol.prev, "" for a start of the build itself.
		rolledBack string

		stopping atomic.Bool
		quitting atomic.Bool
		// reloading is set while a reload builds or waits; a second one is dropped.
		reloading atomic.Bool
		// exclusiveCmd is the reload or reset that is running, nil when none.
		exclusiveCmd atomic.Pointer[string]
		// waitMu guards waitDetail, the last reason the reload or reset logged as waiting.
		waitMu     sync.Mutex
		waitDetail string
		// schemaBase is the migration ids beyond this build seen at start, under schemaMu like the schema reload's state.
		schemaMu    sync.Mutex
		schemaBase  []string
		schemaWant  []string
		schemaNext  time.Time
		schemaDelay time.Duration
		schemaRetry time.Duration
		// execFn, handPoll and buildFn replace syscall.Exec, the reload's poll and its build to tmp; tests set them.
		execFn   func(string, []string, []string) error
		handPoll time.Duration
		buildFn  func(ctx context.Context, tmp string) error
		// lookPath replaces exec.LookPath for start's needs; tests set it.
		lookPath func(string) (string, error)
		// sysctl replaces the command that reads the Mac's size for start's advice; tests set it.
		sysctl func(ctx context.Context, name string, args ...string) ([]byte, error)
		// buildMu guards the build tree under issues/build.
		buildMu sync.Mutex
		// focus is the page route to show, focusSeq counts its changes, focusExact marks an explicit show.
		focusMu    sync.Mutex
		focus      string
		focusSeq   int64
		focusExact bool
		boardOnce  sync.Once
		areaBd     *areaboard.Board
		filerOnce  sync.Once
		filer      *areaout.Filer
		chatsOnce  sync.Once
		chats      *areachat.Chats
		msgsOnce   sync.Once
		msgs       *areamsg.Messages
		// readErrs is the last error of each board read by key, for the alerts.
		readMu    sync.Mutex
		readErrs  map[string]error
		halted    chan error
		lastSweep atomic.Int64
		unclaim   func()
		handover  AuthHandover
		text      *lang.Config
		// alive replaces Session.Alive for the runner's steps; tests set it.
		alive func(*session.Session) bool
		// newChat is Sessions.NewChatFor; tests replace it.
		newChat func(ctx context.Context, pick session.ChatPick, prompt string, hold func(name string) error) (string, error)
		// previewStart and previewStop replace the design step's previews; tests set them.
		previewStart func(ctx context.Context, lane string, beside bool) (url, besideURL string, err error)
		previewStop  func(ctx context.Context, lane string, beside bool)
		// dumpMainStart and dumpMainStop replace main's page on a dump in the designer's deep pass; tests set them.
		dumpMainStart func(ctx context.Context, dump string) (string, error)
		dumpMainStop  func(ctx context.Context)
		// dumpBoard replaces the page's dump, dumpLaneStart a lane's page on it; tests set them.
		dumpBoard     func(ctx context.Context) (*web.Dump, error)
		dumpFlight    singleflight.Group
		dumpLaneStart func(ctx context.Context, lane, dump string) (string, error)
		// devPreview replaces the steward's detached dev page for a sketch; tests set it.
		devPreview func(ctx context.Context, lane string) (string, error)
		// ask replaces Ask for the steward's sage calls; tests set it.
		ask func(ctx context.Context, caller *expert.Caller, agent, repo, question string) (*expert.Call, error)
		// inflight counts the sidebar commands running; locks serialises those on one target.
		inflight supervise.Node
		locks    sync.Map
		// userMu guards userCmds, the user's commands running now (a reload waits for them), by `cmd target`, and userClosed.
		userMu     sync.Mutex
		userCmds   map[string]int
		userClosed bool
		// pendingReload is the reload a land left for the user's Update; a fresh process starts with none.
		pendingReload atomic.Pointer[web.PendingReload]
		// reloadFailed says no reload is expected until a retry or a later land.
		reloadFailed atomic.Bool
		// mainHead caches main's commit for the issue cards.
		mainHead headCache
		// ro is the read pool and boardTracker the tracker on it, with its own settled cache; the board build reads on them.
		ro           *sql.DB
		boardTracker *tracker.Store
		// boardLimit is the time limit of one board build, zero meaning notifyTimeout; only tests set it.
		boardLimit time.Duration
	}

	scheduledJob struct {
		name  string
		every atomic.Int64
		run   func(ctx context.Context) error
		// force lets the next run through a not-live feature, once.
		force atomic.Bool
	}
)

// interval is read at each scheduling, so a run may change it.
func (s *scheduledJob) interval() time.Duration { return time.Duration(s.every.Load()) }

func New(cfg *Config, p *paths.Paths, db, ro *sql.DB, t *tasks.Tasks, c *card.Cards, s *session.Sessions, g *gate.Config,
	r *reviews.Reviews, ws *web.Server, w *mrwatch.Watcher, ap *autopilot.Autopilot, gl forgepkg.Forge,
	sched *scheduler.Scheduler, sw *preview.Host, tr *tracker.Store, wh *instruction.Instructions, k *kube.Config,
	tx *lang.Config,
) *Patrol {
	w.SetPilot(ap)

	if ws != nil {
		sw.SetPages(ws.Addr(), web.Offset(ws.Addr(), web.DevPort), web.Offset)
	}

	pt := &Patrol{
		text: tx, cfg: cfg, manifest: cfg.Manifest, kube: k, paths: p, db: db, tasks: t, cards: c, sessions: s, gate: g, reviews: r, web: ws,
		rollouts: rollouts.NewRepository(db), pilot: ap, previews: sw, tracker: tr, instructions: wh, gitlab: gl, watcher: w, sched: sched,
		board:  dashboard.NewKeeper(dashboard.BoardPath(p.Run), cfg.Manifest, jobSpecsOf(cfg.Manifest, cfg.Outer)),
		jobs:   map[string]*scheduledJob{},
		halted: make(chan error, 1), checksWake: make(chan struct{}, 1), standby: standby.DefaultConfig(), devkube: devkube.DefaultConfig(),
		newChat: s.NewChatFor,
	}
	limits := pt.boardLimits()
	pt.board.SetLimits(&limits)

	if ro != nil {
		pt.ro, pt.boardTracker = ro, tracker.New(ro)
		tr.OnReadDB(ro)
	}

	pt.release = release.New(cfg.releaseConfig(), releaseHost{pt}, k, p, c, t, s, gl, w, pt.rollouts)
	pt.release.SetNoReview(pt.noReview)
	tr.SetNoReview(pt.noReview)
	w.SetNoReview(pt.noReview)

	pt.runner = pt.newRunner()
	pt.superviseAll()

	if ws != nil {
		ws.SetReviews(reviewDesk{pt})
	}

	if ap != nil {
		ap.SetParts(pt.runner)
	}

	if ws != nil {
		pt.board.OnChange(ws.KeeperMoved)
	}

	ap.SetSay(pt.board.Sayf, pt.board.Failf)
	pt.board.Update(func(n *dashboard.Board) {
		n.StopAfter, n.Statuses, n.Browse = int64(cfg.Sessions.StopTimeout.Seconds()), c.Tracker().Statuses, c.BrowseURL()
	})

	if db != nil {
		pt.board.SetJournal(db)
	}

	pt.board.SetJobOwners(cfg.jobOwners())

	reg, err := Registry(cfg.Manifest, cfg.Outer...)
	if err != nil {
		panic("modules: " + err.Error()) // a build defect every test hits
	}

	pt.setTargets(reg)

	scheduled := reg.ScheduledJobs()

	for i := range scheduled {
		id := scheduled[i].ID
		s := &scheduledJob{name: id, run: scheduled[i].Run}
		s.every.Store(int64(cfg.Jobs[id].Every))
		pt.jobs[id] = s
	}

	return pt
}

// SetChecks sets the checks the network jobs run first and builds the registry of the periodic ones.
func (p *Patrol) SetChecks(c *checks.Config) {
	p.checks = c
	p.reg = checks.NewRegistry(c, p.paths.Root)
}

// SetStandby sets the docker section.
func (p *Patrol) SetStandby(c *standby.Config) { p.standby = c }

// SetTips sets the command help lines the members' decks draw their tip of the day from; call it before Run.
func (p *Patrol) SetTips(tips []string) { p.tips = tips }

// SetLog sends the warning lines to l; call it before Run.
func (p *Patrol) SetLog(l *logs.Logger) { p.log = l }

// SetCommandCheck sets the check the asks' and checks' commands pass before they are written; call it before Run.
func (p *Patrol) SetCommandCheck(f area.CommandCheck) { p.commandCheck = f }

// SetCommandRefusal sets the call of a command an agent's area run may not run; call it before Run.
func (p *Patrol) SetCommandRefusal(f func(agent, command string) string) { p.commandRefusal = f }

// SetCommandAgentRun sets whether an agent's area run may run all of a command; call it before Run.
func (p *Patrol) SetCommandAgentRun(f func(agent, command string) bool) { p.commandAgentRun = f }

// SetDevkube sets the devkube section the runner's test steps run with.
func (p *Patrol) SetDevkube(c *devkube.Config) { *p.devkube = *c }

// SetProviders sets the container runtime, the cluster and the task tracker the runner and the Jira reads go through.
func (p *Patrol) SetProviders(rt containers.Runtime, cl clusters.Cluster, tt tasktracker.Tracker) {
	p.containers, p.cluster, p.taskTracker = rt, cl, tt
}

// LostConversation notes in the patrol log and the task's journal that a stored conversation was not found.
func (p *Patrol) LostConversation(ctx context.Context, s *session.Session, oldID, path string) {
	text := fmt.Sprintf("conversation %s of %s not found at %s; a new one started", oldID, s.Name, path)

	p.board.Sayf("  %s", text)

	if s.Task == "" {
		return
	}

	if err := p.tasks.Log(ctx, s.Task, tasks.KindSession, text); err != nil {
		p.board.Errorf(ctx, "lost-conversation", "  lost conversation not journaled: %s: %v", s.Name, err)
	}
}

// Run serves until `stop`, `quit` or ctx; it claims patrol.pid, so a second patrol closes its own workspace.
func (p *Patrol) Run(ctx context.Context) error {
	defer p.board.Clear(context.WithoutCancel(ctx)) // a reload's exec runs no defers and keeps the description

	p.started = time.Now()

	rolledBack, err := p.startCheck()
	if err != nil {
		return err
	}

	p.rolledBack = rolledBack

	unclaim, err := p.claimStore(ctx)
	if err != nil {
		return err
	}
	defer unclaim()

	p.unclaim = unclaim

	crashed := p.takeCrash(ctx)

	mux := cmux.From(ctx)
	mux.OnFailure(p.reportCmux(ctx))
	mux.SetLimits(cmux.Limits{CLITimeout: p.cfg.CLITimeout, SocketTimeout: p.cfg.SocketTimeout, EventsTimeout: p.cfg.EventsTimeout,
		Retries: p.cfg.Retries})

	p.titleTab(ctx)

	ctx, cancel := context.WithCancel(ctx)
	defer p.endRun(ctx, cancel)

	was, err := p.recordStart(ctx, rolledBack)
	if err != nil {
		return err
	}

	p.startLoops(ctx)

	p.wireWeb(ctx)

	p.takeEnv(ctx)
	p.reportCrash(ctx, crashed)

	p.board.Update(func(n *dashboard.Board) { n.Dashboard, n.Surface = p.web.DashboardURL(), os.Getenv("CMUX_SURFACE_ID") })
	p.rekeyOnReady(ctx)

	p.startPage(ctx)
	p.startModules(ctx)

	if err = p.resumeStops(ctx); err != nil {
		p.board.Failf(ctx, "stop-marks", "stop marks: %v", err)
	}

	p.recoverRuns(ctx)
	p.reportRollback(ctx)
	p.adoptScripts(ctx)

	p.beginChecks(ctx)

	err = p.startJobs(ctx)
	if err != nil {
		return err
	}

	p.refreshSidebar(ctx)
	p.loops.Go("warm build tree", supervise.Loop, func() {
		p.warmBuildTree(ctx)
		p.warmPreviewBinary(ctx)
	})
	p.loops.Go("watch writer", supervise.Loop, func() { store.WatchWriter(ctx, p.db) })
	p.loops.Go("record vitals", supervise.Loop, func() { p.recordVitals(ctx) })
	p.ensureLocalLinks()
	p.greet(ctx, was)

	done := make(chan error, 1)

	p.sup.Go("commands loop", supervise.Loop, func() {
		done <- recovering(func() error { return p.commands(ctx) })
	})

	select {
	case <-ctx.Done():
		return p.closeHungUp(ctx)
	case err = <-done:
		p.noteCrash(err)
		p.waitJobs(ctx)

		return err
	case err = <-p.halted:
		p.noteCrash(err)
		p.waitJobs(ctx)
		p.stopChecks(ctx)

		return errors.Join(err, p.closeOwn(ctx))
	}
}

// ServeRuntimeReads answers each connection on the runtime socket with one Reading as JSON until ctx ends.
func (p *Patrol) ServeRuntimeReads(ctx context.Context) error {
	path, err := RuntimeSocket()
	if err != nil {
		return err
	}

	l, err := sock.Listen(ctx, path)
	if err != nil {
		return fmt.Errorf("runtime socket: %w", err)
	}

	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()

	for {
		conn, aerr := l.Accept()
		if aerr != nil {
			if ctx.Err() != nil {
				return nil
			}

			return fmt.Errorf("runtime socket: %w", aerr)
		}

		_ = conn.SetDeadline(time.Now().Add(p.cfg.RuntimeReplyWait))

		if eerr := json.NewEncoder(conn).Encode(p.runtimeReading()); eerr != nil {
			fmt.Fprintln(p.log, "patrol: runtime read:", eerr)
		}

		_ = conn.Close()
	}
}

// Records reads the tables of patrol.db from the read connection.
func (p *Patrol) Records() dashboard.RecordLog {
	return dashboard.RecordLog{DB: p.readDB(), Owner: p.modules().TableOwner, Window: p.window(),
		// argv of every process on the Mac, unmasked: sessions must not read it; a device token's hash names the device; a
		// push endpoint, its keys and the VAPID key together send to the phone; the user answers an ask before they read its
		// approvers' verdicts.
		Deny: map[string][]string{"machine_proc": {"command"}, "remote_devices": {"token_hash"},
			"remote_push": {"endpoint", "p256dh", "auth"}, "remote_push_key": {"private_key"},
			"deputy_verdict": {"result", "pick", "action", "note", "decides", "reason", "facts", "end_why"}}}
}

// setTargets hands the targets the modules declare to the instructions.
func (p *Patrol) setTargets(reg *features.Registry) {
	if p.instructions != nil {
		p.instructions.SetTargets(reg.Targets())
	}
}

// startPage runs the page's server and its read-only view as loops; a failure that keeps the page down also reaches the
// terminal.
func (p *Patrol) startPage(ctx context.Context) {
	serve, _ := p.modules().Job(dispatch.JobWeb)
	if serve.Run == nil {
		return
	}

	p.startPageView(ctx)

	p.startLoop(ctx, dispatch.JobWeb, func() error {
		err := serve.Run(ctx)
		if err != nil && ctx.Err() == nil {
			p.board.Terminalf("page down: %v", err)
		}

		return err
	})
}

// waitJobs holds the scheduler and waits for the running jobs up to JobHandoverWait before a stop returns; the scripts
// among them keep running past it. A quit or an ended ctx, a hang-up, has no time to wait.
func (p *Patrol) waitJobs(ctx context.Context) {
	if p.quitting.Load() || ctx.Err() != nil {
		return
	}

	_ = p.holdJobs(context.WithoutCancel(ctx), nil) // no stop func and an uncancelled ctx: it cannot fail
}

// runtimeReading is a Reading with the page streams' rates and the board build times.
func (p *Patrol) runtimeReading() vitals.Reading {
	r := p.sampler().Read()
	if p.web != nil {
		r.Streams = p.web.StreamRates()
		r.StreamPerMin = vitals.StreamPerMin(r.Streams, r.UptimeS)
		r.Builds = p.web.BuildTimes()
	}

	return r
}

// sampler is the runtime reader over the writer and read pools, its uptime counting from the start of Run.
func (p *Patrol) sampler() *vitals.Sampler {
	p.vitalsOnce.Do(func() {
		started := p.started
		if started.IsZero() {
			started = time.Now()
		}

		p.vitalsAt = vitals.New(vitals.Sources{
			DBs:    map[string]*sql.DB{poolWriter: p.db, poolRead: p.readDB()},
			Writer: p.db,
			Busy: func() []string {
				if p.sched == nil {
					return nil
				}

				return p.sched.Busy()
			},
			Started: started,
		})
	})

	return p.vitalsAt
}

// history is the day of minute readings, kept in .run/vitals.json.
func (p *Patrol) history() *vitals.History {
	p.historyOnce.Do(func() {
		p.vitalsDay = vitals.OpenHistory(filepath.Join(p.paths.Run, "vitals.json"), time.Now())
	})

	return p.vitalsDay
}

// recordVitals adds a minute's reading to the history until ctx ends.
func (p *Patrol) recordVitals(ctx context.Context) {
	h := p.history()
	t := time.NewTicker(vitals.Every)

	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r := p.sampler().Read()
			h.Record(&r)
		}
	}
}

// preflight refuses a run outside cmux or with an agent whose files are missing.
func (p *Patrol) preflight() error {
	p.workspace = os.Getenv("CMUX_WORKSPACE_ID")
	if p.workspace == "" {
		return ErrNotInCmux
	}

	return p.cfg.Areas.CheckFiles(p.paths.Root)
}

// startCheck is preflight, but a reloaded build failing the areas check execs bin/patrol.prev, which passes the reason on.
func (p *Patrol) startCheck() (rolledBack string, err error) {
	rolledBack = os.Getenv(rolledBackEnv)
	_ = os.Unsetenv(rolledBackEnv)

	err = p.preflight()
	if !errors.Is(err, area.ErrAreas) {
		return rolledBack, err
	}

	if rolledBack != "" {
		return rolledBack, nil
	}

	prev := filepath.Join(p.paths.Root, "bin", "patrol.prev")

	if _, serr := os.Stat(prev); os.Getenv(reloadedEnv) == "" || serr != nil {
		return "", err
	}

	env := append(os.Environ(), rolledBackEnv+"="+err.Error())

	if xerr := p.execFunc()(prev, append([]string{prev}, os.Args[1:]...), env); xerr != nil {
		return "", errors.Join(err, fmt.Errorf("roll back: exec %s: %w", prev, xerr))
	}

	return "", err
}

// reportRollback sends the landed breakages back to the steward when this start runs bin/patrol.prev.
func (p *Patrol) reportRollback(ctx context.Context) {
	if p.rolledBack != "" && p.runner != nil {
		p.runner.ReloadFailed(ctx, "the new build was rolled back to the previous one: "+p.rolledBack)
	}
}

func (p *Patrol) noteRollback(ctx context.Context, reason string) {
	if reason != "" {
		p.board.Failf(ctx, failUpdate, "update rolled back to the previous build: %s", reason)
		p.board.Terminalf("update rolled back to the previous build: %s", reason)
	}
}

// superviseAll puts the nodes of the loops, the commands, the runner, the scheduler, the sessions and the page under sup.
func (p *Patrol) superviseAll() {
	p.sup.Adopt("loops", &p.loops)
	p.sup.Adopt("commands", &p.inflight)

	if p.runner != nil {
		p.sup.Adopt("runner", p.runner.Flights())
	}

	if p.sched != nil {
		p.sup.Adopt("jobs", p.sched.Supervisor())
	}

	if p.sessions != nil {
		p.sessions.Sup = p.sup.Child("sessions")
	}

	if p.web != nil {
		p.web.Sup = p.sup.Child("web")
	}
}

// goGuarded starts fn on node under name, a panic turned into a problem.
func (p *Patrol) goGuarded(ctx context.Context, node *supervise.Node, name string, class supervise.Class, fn func()) {
	node.Go(name, class, func() { p.guard(ctx, name, fn) })
}

// rekeyOnReady gives the page tabs open across a restart a new key once the page listens, and every page tab one after
// a Dock or Bridge page is refused.
func (p *Patrol) rekeyOnReady(ctx context.Context) {
	p.web.OnTabRefused(func() {
		p.goGuarded(ctx, &p.sup, "rekey refused", supervise.Cut, func() {
			if err := cmux.Rekey(ctx, p.log, p.pageBases(), p.web.KeyURL); err != nil {
				fmt.Fprintln(p.log, "patrol: rekey refused tabs:", err)
			}
		})
	})
	p.web.OnReady(func() {
		p.goGuarded(ctx, &p.sup, "rekey", supervise.Cut, func() {
			if err := cmux.Rekey(ctx, p.log, p.pageBases(), p.web.KeyURL); err != nil {
				fmt.Fprintln(p.log, "patrol: rekey tabs:", err)
			}
		})
	})
}

// pageBases are the URLs under which a tab is the page.
func (p *Patrol) pageBases() []string {
	return []string{p.web.DashboardURL()}
}

// keyedLink is link keyed when it is a page of patrol, else unchanged.
func (p *Patrol) keyedLink(link string) string {
	for _, b := range p.pageBases() {
		if rest, ok := strings.CutPrefix(link, b); ok && (rest == "" || strings.ContainsAny(rest[:1], "/?#")) {
			return p.web.KeyURL(link)
		}
	}

	return link
}

// jobRunLog serves the page's job-runs route from the read connection; a deep job's runs name the area run each started.
type jobRunLog struct {
	scripts *jobrun.Scripts
	db      *sql.DB
}

func (l jobRunLog) JobRuns(ctx context.Context, job string, before int64) (*jobrun.Page, error) {
	page, err := l.scripts.History(ctx, job, before, web.JobRunsPage)
	if err != nil || !strings.HasSuffix(job, "/"+area.DeepJob) {
		return page, err
	}

	ids := make([]int64, len(page.Runs))
	for i := range page.Runs {
		ids[i] = page.Runs[i].ID
	}

	takers, err := bus.DeepTakers(ctx, l.db, ids)
	if err != nil {
		return nil, err
	}

	for i := range page.Runs {
		page.Runs[i].AreaRun = takers[page.Runs[i].ID]
	}

	return page, nil
}

// wireWeb hands the page's desk and commands to patrol.
func (p *Patrol) wireWeb(ctx context.Context) {
	p.web.OnDesk(desk{p})
	p.web.OnTeam(p.paths.Root, roster.Team(p.paths.Root, p.sessions.Models(), p.cfg.Areas))
	p.web.OnJournal(bus.Journal{DB: p.db})
	p.web.OnReadJournal(bus.Journal{DB: p.readDB()})
	p.web.OnDeliveries(dashboard.DeliveryLog{DB: p.readDB(), Limit: p.cfg.DeliveryAttempts, Work: p.paths.Work, Settled: p.cfg.SettledWindow,
		Live: p.cfg.LiveResult, Held: p.deliveryHeld})
	p.web.OnSubscriptions(dashboard.SubscriptionLog{DB: p.readDB(), Closed: p.cfg.ClosedWindow})
	records := p.Records()
	p.web.OnRecords(records)
	p.web.OnTables(records)
	p.web.OnCalls(dashboard.CallLog{DB: p.readDB()})
	p.web.OnPlans(p)
	p.web.OnJobRuns(jobRunLog{&jobrun.Scripts{DB: p.readDB()}, p.readDB()})
	p.web.OnCheckRuns(dashboard.CheckRunLog{DB: p.readDB()})
	p.web.OnFeatureSessions(dashboard.FeatureEnded{DB: p.readDB(), Span: p.cfg.EndedSpan, Limit: featureEndedLimit,
		Manifest: p.manifest})
	p.web.OnSay(p.board.Sayf)
	p.web.OnSectionErr(func(key string, err error) { p.sectionErr("section_"+key, labeled("board block "+key, err)) })
	p.web.OnHere(func() { p.userHere(ctx) })
	p.web.OnRuntime(func(context.Context) vitals.Reading { return p.runtimeReading() })
	p.web.OnRuntimeHistory(func() vitals.Day { return p.history().Day() })
	p.web.OnProfiles(profile.Store(profile.Dir(p.paths.Run)))

	profile.Enable()

	p.profiles = profile.New(profile.Dir(p.paths.Run), map[string]*sql.DB{poolWriter: p.db, poolRead: p.readDB()},
		p.cfg.ProfileSpan, p.cfg.ProfileGap)
	p.sup.Adopt("profile", p.profiles.Supervisor())
	p.web.OnSlow(func() { p.profiles.Capture("slow-board") })
	p.web.SetModules(p.modules().PageCommands(), p.boardSections())
	p.web.OnSettings(p.settingsView)
	p.board.SetSidebarRows(p.sidebarRows)
	p.board.SetGarageLink(p.garageLink)

	if p.sched != nil {
		p.board.SetJobHold(p.sched.HoldState)
		p.board.SetJobSkipped(p.sched.Skipped)
	}

	run := func(ctx context.Context, cmd, arg, id string) {
		p.board.Input()

		cctx := withCommandID(ctx, id)

		if exclusive(cmd, arg) {
			p.sup.Go(cmd, supervise.Cut, func() { p.startExclusive(cctx, cmd, arg) })

			return
		}

		p.background(cctx, cmd, arg)
	}
	p.web.OnDashboard(func(want web.Want) web.Dashboard { return p.dashboard(ctx, want) },
		func(cmd, arg, id string) { run(ctx, cmd, arg, id) })
	p.web.OnPhoneRun(func(cmd, arg, id string) { run(session.FromPhone(ctx), cmd, arg, id) })
	p.web.OnRefused(func(cmd, text string) { p.board.Errorf(ctx, "page-command:"+cmd, "page: %s", text) })
	proc.From(ctx).OnFailure(func(ctx context.Context, key, text string) { p.board.Errorf(ctx, key, "exec: %s", text) })
	p.web.OnPageError(func(message, text string) {
		detail := strings.TrimPrefix(strings.TrimPrefix(text, message), "\n")
		p.board.PageError(ctx, "page:"+journal.Fingerprint(message), message, detail)
	})
}

// takeEnv warms main and acknowledges the reload that started this process: the one that ran it published no result.
func (p *Patrol) takeEnv(ctx context.Context) {
	if p.runner != nil {
		p.runner.WarmMain(ctx)
	}

	if os.Getenv(reloadedEnv) == "" {
		return
	}

	_ = os.Unsetenv(reloadedEnv)

	p.board.Action(dispatch.CmdReload, dispatch.CmdReload, dashboard.ActionDone, nil)
}

// schedule adds every scheduled job and agent job to the scheduler and runs each job once but `areas`.
func (p *Patrol) schedule() error {
	scheduled := p.modules().ScheduledJobs()

	for i := range scheduled {
		id := scheduled[i].ID

		err := p.sched.Add(id, p.jobs[id].interval, p.job(p.jobs[id]))
		if err != nil {
			return fmt.Errorf("schedule %s: %w", id, err)
		}
	}

	if err := p.scheduleAgentJobs(); err != nil {
		return err
	}

	// Table order: sessions before mrs, as dispatching MR events needs to know which HQs run.
	p.runStaggered(startOrder(scheduled))

	return nil
}

// startOrder is the ids of the jobs that run at start, in table order: every one but `areas`.
func startOrder(scheduled []features.Job) []string {
	ids := make([]string, 0, len(scheduled))

	for i := range scheduled {
		if id := scheduled[i].ID; id != dispatch.JobAreas {
			ids = append(ids, id)
		}
	}

	return ids
}

// runStaggered starts each job once, in order, the start gap apart and at most the start limit running, so their first
// writes do not queue at the writer.
func (p *Patrol) runStaggered(ids []string) {
	_ = p.sched.RunEach(ids, p.cfg.StartGap, p.cfg.StartLimit)
}

func (p *Patrol) greet(ctx context.Context, was string) {
	v := build.String()

	if was != v {
		if err := p.tracker.Restarted(ctx, v, was); err != nil {
			p.board.Errorf(ctx, "restart-feed", "restart feed entry: %v", err)
		}

		if err := p.armReload(ctx); err != nil {
			p.board.Errorf(ctx, "arm-reload", "arm the after:reload checks: %v", err)
		}
	}

	line := strings.TrimSpace("patrol " + v + " up at " + p.PageURL())
	if was != "" && was != v {
		line += ", was " + was
	}

	p.board.Sayf("%s", line)
	p.board.Terminalf("%s", line)
}

func (p *Patrol) titleTab(ctx context.Context) {
	if surface := os.Getenv("CMUX_SURFACE_ID"); surface != "" {
		_ = cmux.RenameTab(ctx, p.workspace, surface, patrolName)
	}
}

func (p *Patrol) claim(ctx context.Context) (func(), error) {
	pidfile := p.paths.RunPath("patrol.pid")

	if err := os.MkdirAll(p.paths.Run, 0o750); err != nil {
		return nil, fmt.Errorf("create %s: %w", p.paths.Run, err)
	}

	f, err := os.OpenFile(pidfile, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open pidfile: %w", err)
	}

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		data, _ := os.ReadFile(pidfile)
		_ = f.Close()

		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("lock pidfile: %w", err)
		}

		pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		// A second start from the sidebar would leave a hidden workspace behind.
		p.closeSelfIfPatrol(ctx)

		return nil, fmt.Errorf("%w (pid %d)", ErrRunning, pid)
	}

	err = f.Truncate(0)
	if err == nil {
		_, err = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}

	if err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("write pidfile: %w", err)
	}

	var once sync.Once

	return func() {
		once.Do(func() { proc.UnlockClose(f) })
	}, nil
}

// claimStore claims the pid flock, then migrates the database after a fresh backup; the loop is the only process that migrates.
func (p *Patrol) claimStore(ctx context.Context) (func(), error) {
	unclaim, err := p.claim(ctx)
	if err != nil {
		return nil, err
	}

	err = store.Migrate(ctx, p.paths, p.backupDir(), time.Now().Format("2006-01-02"))
	if err != nil {
		unclaim()

		return nil, fmt.Errorf("migrate database: %w", err)
	}

	return unclaim, nil
}

// recovering turns a panic in fn into its error.
func recovering(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v\n%s", errPanic, r, debug.Stack())
		}
	}()

	return fn()
}

// guard runs fn in the caller's goroutine, turning a panic into a problem instead of taking patrol down.
func (p *Patrol) guard(ctx context.Context, name string, fn func()) {
	err := recovering(func() error {
		fn()

		return nil
	})
	if err != nil {
		p.board.Failf(ctx, "panic:"+name, "%s: %v", name, err)
	}
}

// startLoops starts the loops that carry a run, in start order; Web starts after the page is wired.
func (p *Patrol) startLoops(ctx context.Context) {
	for _, id := range p.modules().LoopIDs() {
		if j, _ := p.modules().Job(id); id != dispatch.JobWeb && j.Run != nil {
			p.startLoop(ctx, id, func() error { return j.Run(ctx) })
		}
	}
}

// startLoop runs the loop job id in its own goroutine, which endLoops waits for.
func (p *Patrol) startLoop(ctx context.Context, id string, fn func() error) {
	name := id
	if p.manifest != nil {
		if owner := p.manifest.OwnerOfJob(id); owner != "" {
			name = owner + "/" + id
		}
	}

	p.loops.Go(name, supervise.Loop, func() { p.runLoop(ctx, id, fn) })
}

// reportCmux is the reporter of failed cmux calls; a hang-up after run was cancelled is the stop itself, and so is a
// refused workspace description while patrol stops, quits or run is cancelled: cmux may have closed the window.
func (p *Patrol) reportCmux(run context.Context) func(method string, err error) {
	ctx := context.WithoutCancel(run)

	return func(method string, err error) {
		if errors.Is(err, cmux.ErrHungUp) && run.Err() != nil {
			return
		}

		if method == "workspace.action" && (p.stopping.Load() || p.quitting.Load() || run.Err() != nil) {
			return
		}

		p.board.Errorf(ctx, "cmux:"+method, "%v", err)
	}
}

// endRun is Run's deferred end: the checks first, which a terminal's hang-up no longer reaches, then the loops.
func (p *Patrol) endRun(ctx context.Context, cancel context.CancelFunc) {
	p.stopChecks(ctx)
	p.endLoops(ctx, cancel)
}

// closeHungUp ends a run whose ctx ended: a closed patrol workspace or cmux quit leaves no time to wait.
func (p *Patrol) closeHungUp(ctx context.Context) error {
	p.stopChecks(ctx)

	// quit leaves the sessions running.
	if p.quitting.Load() {
		return nil
	}

	sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), p.cfg.ShutdownWait)
	defer scancel()

	return p.fastStop(sctx)
}

// endLoops cancels the loops' ctx and waits for them up to the loops wait, so their rows close before the database does.
func (p *Patrol) endLoops(ctx context.Context, cancel context.CancelFunc) {
	cancel()

	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), p.cfg.LoopsWait)
	defer stop()

	_ = p.loops.WaitCtx(ctx)
}

// runLoop runs the loop job id to its end and records it as one job run; a panic is a problem and a failed run.
func (p *Patrol) runLoop(ctx context.Context, id string, fn func() error) {
	declared, _ := p.modules().Job(id)
	started := time.Now()
	row := p.openRun(ctx, &declared.JobSpec)

	var returned bool

	err := recovering(func() error {
		e := fn()
		returned = true

		return e
	})
	if err != nil && !returned {
		p.board.Failf(ctx, "panic:"+id, "%s: %v", id, err)
	}

	p.closeRun(ctx, row, &declared.JobSpec, started, err)
}

// markLost ends the job runs the previous process left open: after a reload the loop rows end as done, the rest as lost.
func (p *Patrol) markLost(ctx context.Context) {
	if p.db == nil {
		return
	}

	repo, now := jobrun.NewRepository(p.db), time.Now()

	if os.Getenv(reloadedEnv) != "" {
		if _, err := repo.CloseRunning(ctx, p.modules().LoopIDs(), now); err != nil {
			p.board.Errorf(ctx, "job-run:lost", "  %v", err)
		}
	}

	n, err := repo.MarkLost(ctx, now)

	switch {
	case err != nil:
		p.board.Errorf(ctx, "job-run:lost", "  %v", err)
	case n > 0:
		p.board.Sayf("  %d job runs of the last process lost", n)
	}
}

func (p *Patrol) ensureLocalLinks() {
	for _, line := range paths.EnsureLocalLinks(p.paths.Root) {
		p.board.Sayf("%s", line)
	}
}

// refreshSidebar reinstalls cmux's sidebar copy when it came from this checkout.
func (p *Patrol) refreshSidebar(ctx context.Context) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}

	p.buildMu.Lock()
	changed, err := cmux.RefreshSidebar(home, p.paths.Root, p.sidebarSource(ctx))
	p.buildMu.Unlock()

	switch {
	case err != nil:
		p.board.Errorf(ctx, "sidebar", "  sidebar: %v", err)
	case changed:
		reload := p.reloadSidebar
		if reload == nil {
			reload = cmux.ReloadSidebar
		}

		if err := reload(ctx); err != nil {
			p.board.Errorf(ctx, "sidebar-reload", "  sidebar refreshed, reload failed: %v", err)

			return
		}

		p.board.Sayf("sidebar reloaded")
	}
}

// recordStart loads the saved board, whose description it returns, and notes what the start found: a rollback, the lost
// sessions, the local and the new features and the schema.
func (p *Patrol) recordStart(ctx context.Context, rolledBack string) (was string, err error) {
	was, p.known = p.board.Load()

	p.noteRollback(ctx, rolledBack)
	p.markLost(ctx)
	p.loadLocal(ctx)
	p.noteSchemaAtStart(ctx)
	p.reportLacks(ctx)
	p.noteSettings(ctx)

	return was, p.syncKnown(ctx)
}

// Package app builds patrol's parts from the config in dependency order.
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	appfeature "patrol/features/app"
	"patrol/features/autorebase"
	busfeature "patrol/features/bus"
	claudefeature "patrol/features/claude"
	cmuxfeature "patrol/features/cmux"
	dbfeature "patrol/features/db"
	"patrol/features/docker"
	errorsfeature "patrol/features/errors"
	"patrol/features/events"
	gitlabfeature "patrol/features/gitlab"
	issuesfeature "patrol/features/issues"
	jirafeature "patrol/features/jira"
	"patrol/features/kind"
	machinefeature "patrol/features/machine"
	netfeature "patrol/features/net"
	osfeature "patrol/features/os"
	"patrol/features/page"
	"patrol/features/pins"
	"patrol/features/plugins"
	"patrol/features/prompts"
	remotefeature "patrol/features/remote"
	"patrol/features/repositories"
	reviewsfeature "patrol/features/reviews"
	rolloutsfeature "patrol/features/rollouts"
	securityfeature "patrol/features/security"
	sessionsfeature "patrol/features/sessions"
	storefeature "patrol/features/store"
	tasksfeature "patrol/features/tasks"
	teamfeature "patrol/features/team"
	"patrol/features/usage"
	"patrol/internal/autopilot"
	"patrol/internal/card"
	"patrol/internal/checks"
	"patrol/internal/clusters"
	"patrol/internal/config"
	"patrol/internal/containers"
	"patrol/internal/devkube"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/dockercli"
	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/gate"
	"patrol/internal/gitlab"
	"patrol/internal/instruction"
	"patrol/internal/jira"
	"patrol/internal/kindcli"
	"patrol/internal/kube"
	"patrol/internal/lang"
	"patrol/internal/leader"
	"patrol/internal/logs"
	"patrol/internal/mrwatch"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/queue"
	"patrol/internal/repocfg"
	"patrol/internal/reviews"
	"patrol/internal/roles"
	"patrol/internal/rollouts"
	"patrol/internal/scheduler"
	"patrol/internal/security"
	"patrol/internal/session"
	"patrol/internal/settingrows"
	"patrol/internal/standby"
	"patrol/internal/store"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
	"patrol/internal/web"
	sdkmachine "patrol/sdk/machine"
)

// Base is what every command needs: the config, the paths and the database.
type Base struct {
	Config config.Parser
	Paths  *paths.Paths
	DB     *sql.DB
	Read   *sql.DB
}

// OpenBase reads the paths from cfg and opens the database, which store.Open refuses while it is behind this build.
func OpenBase(root string, cfg config.Parser) (*Base, error) {
	return openBase(root, cfg, store.Open)
}

func openBase(root string, cfg config.Parser, open func(*paths.Paths) (*sql.DB, error)) (*Base, error) {
	pc, err := config.ReadOptional(cfg, "app:paths", paths.DefaultConfig())
	if err != nil {
		return nil, err
	}

	p, err := paths.New(paths.Root(root), pc)
	if err != nil {
		return nil, err
	}

	db, err := open(p)
	if err != nil {
		return nil, err
	}

	ro, err := store.OpenRead(p)
	if err != nil {
		_ = db.Close()

		return nil, err
	}

	return &Base{Config: cfg, Paths: p, DB: db, Read: ro}, nil
}

func (b *Base) Close() error {
	var rerr error
	if b.Read != nil {
		rerr = b.Read.Close()
	}

	err := b.DB.Close()
	if err != nil {
		return fmt.Errorf("close database: %w", err)
	}

	if rerr != nil {
		return fmt.Errorf("close read database: %w", rerr)
	}

	return nil
}

// App is every part of patrol, wired.
type App struct {
	*Base

	// Proc is the process state of the ctx New got.
	Proc *proc.Host
	// Log is the process's log level and stderr writer.
	Log *logs.Logger
	// Language is the patrol profile's language.
	Language *lang.Profile

	Text     *lang.Config
	Kube     *kube.Config
	Gate     *gate.Config
	Checks   *checks.Config
	Security *security.Config
	Devkube  *devkube.Config
	Standby  *standby.Config
	// Kind is the kind section, nil while the site sets none.
	Kind *standby.Kind
	// Features are patrol's features, docker's power filled from the docker section and kind's cluster from Kind.
	Features map[string]patrol.Feature
	// DiskFreeStop is store.disk_free_stop: the free share in percent below which builds and devkube are refused.
	DiskFreeStop int

	Audit        *gate.Audit
	Cards        *card.Cards
	GitLab       *gitlab.Client
	Sessions     *session.Sessions
	Tasks        *tasks.Tasks
	Instructions *instruction.Instructions
	Proposals    *proposal.Store
	Watcher      *mrwatch.Watcher
	Reviews      *reviews.Reviews
	Rollouts     *rollouts.Repository
	Previews     *preview.Host
	Tracker      *tracker.Store
	Web          *web.Server
	Scheduler    *scheduler.Scheduler
	Patrol       *patrol.Patrol
	// Manifest is the features' owners every part reads.
	Manifest *features.Manifest
	// Roles is the grant table of the compiled features every launch and the gate read.
	Roles *roles.Table

	Containers  containers.Runtime
	Cluster     clusters.Cluster
	TaskTracker tasktracker.Tracker

	// auth seeds the Jira client; "": it runs the credential commands.
	auth string
}

// Option sets what New does not read from the config.
type Option func(*App)

// WithAuth seeds the Jira client with the auth TakeHandover returned.
func WithAuth(auth string) Option { return func(a *App) { a.auth = auth } }

// WithLog sets the Logger the app levels and its parts write to; nil keeps a new one, which writes os.Stderr.
func WithLog(l *logs.Logger) Option {
	return func(a *App) {
		if l != nil {
			a.Log = l
		}
	}
}

// New opens the base and builds every part on it; Close undoes it.
func New(ctx context.Context, root string, cfg config.Parser, bundle iofs.FS, opts ...Option) (*App, error) {
	return newApp(ctx, root, cfg, bundle, store.Open, opts...)
}

// NewLoop is New on a database that may be behind this build: Patrol.Run migrates it after claiming the pid flock.
func NewLoop(ctx context.Context, root string, cfg config.Parser, bundle iofs.FS, opts ...Option) (*App, error) {
	return newApp(ctx, root, cfg, bundle, store.OpenUnmigrated, opts...)
}

func newApp(ctx context.Context, root string, cfg config.Parser, bundle iofs.FS,
	open func(*paths.Paths) (*sql.DB, error), opts ...Option,
) (*App, error) {
	b, err := openBase(root, cfg, open)
	if err != nil {
		return nil, err
	}

	a := &App{Base: b, Proc: proc.From(ctx), Log: new(logs.Logger), Language: new(lang.Profile)}
	for _, o := range opts {
		o(a)
	}

	err = a.build(ctx, bundle)
	if err != nil {
		_ = b.Close()

		return nil, err
	}

	a.Scheduler.Start()

	return a, nil
}

// Close stops the scheduler, draining its jobs, and closes the database.
func (a *App) Close(ctx context.Context) error {
	if err := a.Scheduler.Stop(ctx); err != nil {
		slog.Error("scheduler: stop did not drain", "err", err)
	}

	return a.Base.Close()
}

// sections are the config sections only one part reads.
type sections struct {
	man      *features.Manifest
	card     *card.Config
	jira     *jira.Config
	gitlab   *gitlab.Config
	team     *gitlab.Team
	agents   *session.AgentModels
	profiles *session.Profiles
	worktree *tasks.WorktreeConfig
	plugins  *plugins.Config
	patrol   *patrol.Config
	secs     *patrol.Sections
}

// readFolders reads the folders section and hands it to the profiles, unless those failed to read.
func readFolders(p config.Parser, profiles *session.Profiles, profilesErr error) error {
	folders, err := config.ReadOptional(p, "claude:folders", new([]session.Folder))
	if err != nil || profilesErr != nil {
		return err
	}

	return profiles.SetFolders(*folders)
}

// readJira reads the jira section and the card settings it gives.
func (s *sections) readJira(p config.Parser) error {
	sec, err := config.ReadOptional(p, "jira", new(jiraSection))
	if err != nil {
		return err
	}

	s.jira = &sec.Config
	s.jira.Defaults()
	s.card = &card.Config{Tracker: s.jira.Settings()}

	return nil
}

// readGitlab reads the gitlab section: the client's keys with the team.
func (s *sections) readGitlab(p config.Parser) error {
	sec, err := config.ReadOptional(p, "gitlab", new(gitlabSection))
	if err != nil {
		return err
	}

	s.gitlab, s.team = &sec.Config, &sec.Team
	s.gitlab.Team = sec.Team

	return nil
}

// readSections reads every section, so a broken config reports all its errors at once.
func readSections(p config.Parser) (*sections, error) {
	return readSectionsWith(p, patrol.ReadConfig)
}

// readSectionsWith is readSections with patrol's sections read by read.
func readSectionsWith(
	p config.Parser, read func(config.Parser, *features.Manifest, ...features.Module) (*patrol.Config, error),
) (*sections, error) {
	var (
		s    sections
		errs [8]error
	)

	man, err := NewManifest()
	if err != nil {
		return nil, err
	}

	s.man = man

	errs[0], errs[1] = s.readJira(p), s.readGitlab(p)
	s.profiles, errs[3] = config.ReadOptional(p, "claude:profiles", new(session.Profiles))
	s.worktree, errs[4] = config.ReadOptional(p, "repositories:worktree", tasks.DefaultWorktree())
	s.patrol, errs[5] = read(p, man, featurelist.Declarations()...)
	s.secs, _ = patrol.ReadSections(man, p)
	s.plugins, errs[6] = plugins.ReadConfig(p)
	errs[7] = readFolders(p, s.profiles, errs[3])

	if s.patrol != nil && errs[5] == nil {
		if chk, cerr := patrol.ReadChecks(man, p); cerr == nil {
			errs[5] = docker.NeedChecks(p, s.patrol.Features, chk)
		}
	}

	if errs[3] == nil && errs[5] == nil {
		s.profiles.WorkAgents = s.patrol.WorkAgents()
	}

	if s.patrol != nil {
		s.agents = &s.patrol.Agents
	}

	return &s, errors.Join(errs[:]...)
}

// WallSettingChanges are the last limit changes of the settings that move checks wall times, newest first.
func (a *App) WallSettingChanges(ctx context.Context, limit int) ([]tracker.SettingChange, error) {
	changes, err := a.Tracker.SettingChanges(ctx, []string{issuesfeature.Name, machinefeature.Name}, limit)
	if err != nil {
		return nil, fmt.Errorf("wall settings: %w", err)
	}

	return changes, nil
}

// useRoles builds the grant table of the compiled features and hands it to the page's config.
func (a *App) useRoles(s *sections) (err error) {
	if a.Roles, err = roles.New(s.man); err != nil {
		return fmt.Errorf("grants: %w", err)
	}

	s.patrol.UI.Roles = a.Roles

	return nil
}

func (a *App) build(ctx context.Context, bundle iofs.FS) error {
	sh, err := readShared(a.Config, a.Log)
	if err != nil {
		return err
	}

	a.Log.Set(sh.logger)

	a.Text, a.Kube, a.Gate, a.Checks, a.Security, a.Devkube = sh.text, sh.kube, sh.gate, sh.checks, sh.security, sh.devkube
	a.Standby, a.Kind = sh.docker, sh.kind

	s, err := readSections(a.Config)
	if err != nil {
		return err
	}

	if rerr := a.useRoles(s); rerr != nil {
		return rerr
	}

	if ferr := errors.Join(s.man.SetSubs(withAccounts(sh, s)), fitChecks(sh, s)); ferr != nil {
		return ferr
	}

	s.patrol.Features = plugins.WithChecks(s.patrol.Features, s.plugins, *sh.checks)
	s.patrol.Features = docker.WithPower(s.patrol.Features, sh.docker, sh.kind)
	a.Features, a.DiskFreeStop, s.patrol.UI.Page, a.Manifest = s.patrol.Features, s.patrol.DiskFreeStop, bundle, s.man

	p, db := a.Paths, a.DB

	a.buildParts(s)
	a.Tracker = newTracker(db, s.man, a.Sessions.Models().Bounds(), a.Language.UserLanguage)
	a.Scheduler = scheduler.New(ctx)
	a.tune(sh, s)

	a.Web, err = web.New(&s.patrol.UI, nil)
	if err != nil {
		return err
	}

	view := a.view(sh, s)
	a.Web.OnConfig(view)

	pilot := autopilot.New(p, db, a.Cards, a.Tasks, a.Sessions, a.GitLab, a.Instructions)
	pilot.SetInfraReasons(s.patrol.InfraReasons)
	a.Patrol = patrol.New(s.patrol, p, db, a.Read, a.Tasks, a.Cards, a.Sessions, a.Gate, a.Reviews, a.Web, a.Watcher, pilot, a.GitLab,
		a.Scheduler, a.Previews, a.Tracker, a.Instructions, a.Kube, a.Text)
	a.setLog()
	a.Patrol.SetChecks(a.Checks)
	a.Patrol.SetStandby(a.Standby)
	a.useModules(s)
	a.setConfigViews(view)
	a.Patrol.SetDevkube(a.Devkube)
	a.Patrol.SetProposals(a.Proposals, a.ProposalHooks)
	a.Sessions.OnLost = a.Patrol.LostConversation
	a.Sessions.HandInSchema = a.Patrol.ChatSchema
	a.Sessions.OnLimits = a.Patrol.NoteLimits

	setGitLabHost(a.GitLab.Host())

	a.setProviders(setJira(s.jira, a.auth))

	return nil
}

// setConfigViews gives patrol the loaded config.yml and the file as it is now, both read the same way, and what puts the
// file's live keys in effect; loaded is the page's view of this start.
func (a *App) setConfigViews(loaded *web.ConfigView) {
	y, ok := a.Config.(*config.YAML)
	if !ok {
		return
	}

	load := config.Load(config.File(a.Paths.Root))

	a.Patrol.SetConfigViews(
		func() (*web.ConfigView, error) { return ConfigViewOf(y) },
		func() (*web.ConfigView, error) {
			disk, err := load()
			if err != nil {
				return nil, fmt.Errorf("config view: %w", err)
			}

			return ConfigViewOf(disk)
		})

	secrets := sync.OnceValues(secretKeys)

	a.Patrol.SetSettingReads(settingrows.SettingReads{
		View: func(data []byte) (*web.ConfigView, error) {
			doc, err := config.Bytes(data)
			if err != nil {
				return nil, fmt.Errorf("config view: %w", err)
			}

			return ConfigViewOf(doc)
		},
		Secret: func(key string) bool {
			keys, err := secrets()

			return err != nil || holdsSecret(key, keys)
		},
		Mask: func(data []byte) ([]byte, error) {
			keys, err := secrets()
			if err != nil {
				return nil, err
			}

			return maskSecrets(data, keys)
		},
	})
	a.Patrol.SetLiveConfig(
		func() (*queue.Config, *leader.Config, error) {
			disk, err := load()
			if err != nil {
				return nil, nil, fmt.Errorf("config limits: %w", err)
			}

			issues, err := patrol.ReadIssues(a.Manifest, disk)
			if err != nil {
				return nil, nil, err
			}

			leaders, err := patrol.ReadLeaders(a.Manifest, disk)

			return issues, leaders, err
		},
		a.Manifest.Live,
		func(disk *web.ConfigView) { a.Web.OnConfig(liveView(loaded, disk, a.Manifest.Live)) })
}

// buildParts makes the stores and clients the config sets up, from the paths and database.
func (a *App) buildParts(s *sections) {
	p, db := a.Paths, a.DB

	a.Audit = gate.NewAudit(db)
	a.Cards = card.New(s.card, p, db)
	a.GitLab = gitlab.New(s.gitlab)
	a.Sessions = session.NewWith(p, db, a.Roles, s.patrol.Sessions.Models(*s.agents), s.profiles)
	a.Sessions.Configure(&s.patrol.Sessions)

	setGit(a.Proc, p, s.patrol)

	a.Tasks = tasks.New(p, db, a.Sessions, a.GitLab, a.Cards)
	a.Instructions = instruction.New(p, db, a.Sessions)
	a.Instructions.SetGuideAfter(s.patrol.GuideAfter)
	a.Proposals = proposal.New(db)
	a.Watcher = mrwatch.New(p, a.Cards, a.GitLab, mrwatch.NewRepository(db), db)
	a.Reviews = reviews.New(p, a.GitLab)
	a.Rollouts = rollouts.NewRepository(db)
	a.Previews = preview.New(p, db, a.Sessions)
}

// setProviders makes the docker and kind providers, keeps them and the jira client, and hands all three to their readers.
func (a *App) setProviders(client *jira.Client) {
	a.Containers, a.Cluster, a.TaskTracker = dockercli.Runtime{}, kindcli.Cluster{}, client
	a.Tasks.SetTaskTracker(client)
	a.Patrol.SetProviders(a.Containers, a.Cluster, client)
	a.Patrol.SetAuthHandover(patrol.AuthHandover{Env: jira.HandoverEnv, Auth: client.Auth})
}

// setLog sends the parts' warning lines to a.Log.
func (a *App) setLog() {
	a.Tasks.SetLog(a.Log)
	a.Instructions.SetLog(a.Log)
	a.Previews.SetLog(a.Log)
	a.Web.SetLog(a.Log)
	a.Patrol.SetLog(a.Log)
}

// tune gives the parts the waits and caps the config sets, and the language its profile's dir.
func (a *App) tune(sh *shared, s *sections) {
	a.Language.SetSettingsDir(s.profiles.Dir(session.RoutePatrol))
	a.Tasks.SetWorktree(s.worktree)
	a.Tasks.SetRepositories(sh.gate.Repositories)
	a.Tasks.SetTimes(s.patrol.EmptyKeep, s.patrol.RefreshTimeout)
	a.Tasks.SetChecks(a.Checks)
	a.Security.ProbeTimeout, a.Security.ReplTimeout = s.patrol.ProbeTimeout, s.patrol.ReplTimeout
	a.Watcher.Tune(s.patrol.EventKeep, s.patrol.GoneGrace, s.patrol.PilotTimeout)
	a.Reviews.SetModulesTimeout(s.patrol.ModulesTimeout)
	a.Previews.SetPreviewTimes(s.patrol.PreviewLife, s.patrol.PreviewReadyWait)
	a.Tracker.SetWatchLongRun(s.patrol.WatchLongRun)
	a.Scheduler.SetStale(s.patrol.TickStaleAfter)
}

// newTracker is the tracker over db with the config's bounds, the built-in rows' icons and the user's language.
func newTracker(db *sql.DB, man *features.Manifest, bounds tracker.Bounds, language func() string) *tracker.Store {
	t := tracker.New(db)
	t.SetBounds(bounds)
	t.UseIcons(func() (taken, free []string) { return features.IconUse(man.Builtin()) })
	t.UseLanguage(language)

	return t
}

// TakeHandover reads the auth a reloading patrol handed over; it runs before any child is spawned.
func TakeHandover() string { return jira.TakeHandover() }

// ForgeHost is the forge host the config names, gitlab.com by default.
func ForgeHost(p config.Parser) (string, error) {
	gsec, err := config.ReadOptional(p, "gitlab", new(gitlabSection))
	if err != nil {
		return "", err
	}

	gc := &gsec.Config

	return gc.Host, nil
}

// RemoteGate is the tailnet entry's ts.net host, "" while it has none, the loopback addr serve forwards it to and the LAN
// entry's port.
func RemoteGate(p config.Parser) (host, addr string, lanPort int, err error) {
	sec, err := config.ReadOptional(p, remotefeature.Name, remotefeature.DefaultSection())
	if err != nil {
		return "", "", 0, err
	}

	return sec.Host, sec.Addr, sec.LANPort, nil
}

// Shim runs the docker shim when argv[0] is named docker; ok is false for any other call.
func Shim(argv []string) (code int, ok bool) {
	if len(argv) == 0 || filepath.Base(argv[0]) != "docker" {
		return 0, false
	}

	return dockercli.Shim(argv[1:]), true
}

// setJira is a jira client seeded with the auth a reload handed over.
func setJira(jc *jira.Config, auth string) *jira.Client {
	client := jira.New(jc)

	if auth != "" {
		client.SetAuth(auth)
	}

	return client
}

// useModules has patrol use every feature's declaration, then the modules whose runs need the app's parts, which replace theirs by name.
func (a *App) useModules(s *sections) {
	mods := featurelist.Declarations()
	for i := range mods {
		a.Patrol.Use(mods[i])
	}

	a.Patrol.Use(claudefeature.New(a.Patrol).Module())
	a.Patrol.Use(docker.New(a.Patrol, docker.Config{Standby: a.Standby, Kind: a.Kind}).Module())
	a.Patrol.Use(pins.New(a.Patrol).Module())
	a.Patrol.Use(usage.New(a.Patrol, &usage.Config{ProbeTimeout: s.patrol.UsageProbeTimeout, ProbeAttempts: s.patrol.UsageProbeAttempts},
		usage.Deps{Sessions: a.Sessions, Note: a.Patrol.NoteLimits}).Module())
	a.Patrol.Use(plugins.New(a.Patrol, s.plugins, plugins.Deps{Root: a.Paths.Root, Sessions: a.Sessions}).Module())
	a.Patrol.Use(repositories.New(a.Patrol,
		repositories.Config{Paths: a.Paths, Tracker: a.Tracker, Tasks: a.Tasks, Reviews: a.Reviews}).Module())
	a.Patrol.Use(kind.New(a.Patrol).Module())
	a.Patrol.Use(machinefeature.New(a.Patrol, machinefeature.Config{CPUStop: s.patrol.MachineCPUStop,
		SwapStop: s.patrol.MachineSwapStop, PressureStop: s.patrol.MachinePressureStop, TempStop: s.patrol.MachineTempStop,
		SampleKeep: s.patrol.MachineSampleKeep, MacmonTimeout: s.patrol.MacmonTimeout},
		machinefeature.Deps{}).Module())
	a.Patrol.Use(netfeature.Declaration())
	a.Patrol.Use(osfeature.New(a.Patrol, osfeature.Config{Hold: sdkmachine.NewUserHold(sdkmachine.HoldMode)}).Module())
	a.Patrol.Use(jirafeature.New(a.Patrol, jirafeature.Config{Tasks: a.Tasks, Socket: patrol.JiraSocket}).Module())

	mrs := s.patrol.Jobs[dispatch.JobMRFlows]
	a.Patrol.Use(gitlabfeature.New(a.Patrol, gitlabfeature.Config{Tasks: a.Tasks, Every: mrs.Every, Busy: mrs.Busy, Quiet: mrs.Quiet,
		PaintTimeout: s.patrol.UI.PaintTimeout, CIGrace: s.patrol.CIGrace, EventKeep: s.patrol.EventKeep,
		GoneGrace: s.patrol.GoneGrace, EntriesFile: filepath.Join(a.Paths.Local, repocfg.EntriesFile)}).Module())
	a.Patrol.Use(rolloutsfeature.New(a.Patrol, rolloutsfeature.Config{Rollouts: a.Rollouts}).Module())
	a.Patrol.Use(autorebase.New(a.Patrol, autorebase.Config{Tracker: a.Tracker, Tasks: a.Tasks,
		Every: s.patrol.Jobs[dispatch.JobAutoRebase].Every}).Module())
	a.Patrol.Use(prompts.New(a.Patrol, a.Paths.Root).Module())
	a.Patrol.Use(securityfeature.New(a.Patrol, securityfeature.Deps{Proposals: a.Proposals, Hooks: a.ProposalHooks}).Module())
	a.Patrol.Use(events.New(a.Patrol, events.Config{JournalKeep: s.patrol.JournalKeep, ChatterKeep: s.patrol.ChatterKeep}).Module())
	a.Patrol.Use(busfeature.New(a.Patrol, busfeature.Config{Work: a.Paths.Work, Attempts: s.patrol.DeliveryAttempts,
		DeliveryKeep: s.patrol.DeliveryKeep, DeliveryFailedKeep: s.patrol.DeliveryFailedKeep, ActionTTL: s.patrol.ActionTTL,
		CallTTL: s.patrol.Experts.Timeout + time.Minute}).Module())
	a.Previews.DiskStop = a.DiskFreeStop
	a.Patrol.Use(storefeature.New(a.Patrol, &storefeature.Config{Paths: a.Paths, DBOpen: s.patrol.UI.DBOpen,
		DiskClasses: s.patrol.DiskClasses, MakeKeep: s.patrol.Retention(diskuse.ClassMake), CallKeep: s.patrol.CallKeep,
		DiskFreeWarn: s.patrol.DiskFreeWarn, DiskFreeStop: s.patrol.DiskFreeStop, DiskSampleKeep: s.patrol.DiskSampleKeep,
		VacuumFree: s.patrol.VacuumFree, LooseMaxKiB: s.patrol.WorkLooseMax, BackupKeep: s.patrol.BackupKeep}).Module())
	a.Patrol.Use(errorsfeature.New(a.Patrol, errorsfeature.Config{Root: a.Paths.Root, Lines: s.patrol.HuntLines}).Module())
	a.Patrol.Use(sessionsfeature.New(a.Patrol, sessionsfeature.Config{Work: a.Paths.Work, Run: a.Paths.Run,
		ContextSave: s.patrol.Sessions.ContextSave, LaunchKeep: s.patrol.Retention(diskuse.ClassLaunch),
		StatuslineKeep: s.patrol.StatuslineKeep, LaunchRowKeep: s.patrol.LaunchRowKeep}).Module())
	a.Patrol.Use(teamfeature.New(a.Patrol, &teamfeature.Config{Work: a.Paths.Work, Run: a.Paths.Run,
		ItemsTimeout: s.patrol.Jobs[dispatch.JobItemSteps].Timeout, StepLogKeep: s.patrol.StepLogKeep, JobRunKeep: s.patrol.JobRunKeep,
		AreaLogKeep: s.patrol.Retention(diskuse.ClassAreaLogs),
		AskLogKeep:  s.patrol.Retention(diskuse.ClassAskLogs), ShotKeep: s.patrol.Retention(diskuse.ClassAreaShots)}).Module())
	a.Patrol.Use(issuesfeature.New(a.Patrol, issuesfeature.Config{Work: a.Paths.Work, Root: a.Paths.Root,
		IssueKeep: s.patrol.IssueKeep}).Module())
	a.Patrol.Use(reviewsfeature.New(a.Patrol, reviewsfeature.Config{Work: a.Paths.Work, IssueKeep: s.patrol.IssueKeep}).Module())
	a.Patrol.Use(tasksfeature.New(a.Patrol, tasksfeature.Config{Work: a.Paths.Work, Run: a.Paths.Run, Tasks: a.Tasks, Rollouts: a.Rollouts,
		RolloutKeep: s.patrol.Release.Rollout.Keep, MarkKeep: s.patrol.MarkKeep}).Module())

	cm := cmuxfeature.New(a.Patrol,
		cmuxfeature.Config{Hooks: s.patrol.UI.CmuxHooks, EventsRetry: s.patrol.EventsRetry, DockEvery: s.patrol.DockEvery})
	cm.OnSettled(func() { a.Patrol.RunNow(dispatch.JobSessionUpkeep) })
	a.Patrol.Use(cm.Module())
	pg := page.New(a.Patrol, cm)
	a.Patrol.Use(pg.Module())

	rsec, _ := s.secs.Section(remotefeature.Name).(*remotefeature.Section)
	a.Patrol.Use(remotefeature.New(a.Patrol, rsec, a.Paths.Run).Module())

	dsec, _ := s.secs.Section(dbfeature.Name).(*dbfeature.Section)
	a.Patrol.Use(dbfeature.New(a.Patrol, dsec, patrol.DBSocket).Module())
	a.Patrol.Use(appfeature.New(a.Patrol).Module())
}

// shared is the logger and the sections several parts read.
type shared struct {
	logger   *logs.Config
	paths    *paths.Config
	text     *lang.Config
	kube     *kube.Config
	gate     *gate.Config
	checks   *checks.Config
	security *security.Config
	devkube  *devkube.Config
	docker   *standby.Config
	kind     *standby.Kind
}

// setGit gives the repo syncs their parallelism and every git call its default timeout.
func setGit(h *proc.Host, p *paths.Paths, c *patrol.Config) {
	p.SyncParallel = c.SyncParallel

	h.SetGitTimeout(c.GitTimeout)
}

// readShared reads the logger and the shared sections, so a broken config reports all its errors at once; the
// languages section's warnings go to w.
func readShared(p config.Parser, w io.Writer) (*shared, error) {
	var (
		s    shared
		errs [10]error
	)

	s.logger, errs[0] = config.ReadOptional(p, "app:log", new(logs.Config))
	s.paths, errs[1] = config.ReadOptional(p, "app:paths", paths.DefaultConfig())
	s.text, errs[2] = lang.ReadConfig(p, w)
	s.kube, errs[3] = config.ReadOptional(p, "rollouts:kube", kube.DefaultConfig())

	if errs[3] == nil {
		s.gate, errs[4] = gate.NewConfig(p, s.kube)
	}

	man, merr := NewManifest()
	if merr != nil {
		errs[5] = merr
	} else {
		s.checks, errs[5] = patrol.ReadChecks(man, p)
	}

	s.security, errs[6] = config.ReadOptional(p, "security:sandbox", new(security.Config))

	ksec, kerr := config.ReadOptional(p, kind.Name, kind.DefaultSection())
	if kerr == nil {
		s.devkube = &ksec.Devkube
		if verr := s.devkube.Validate(); verr != nil {
			kerr = fmt.Errorf("config %s.devkube: %w", kind.Name, verr)
		}
	}

	errs[7] = kerr

	dsec, derr := config.ReadOptional(p, docker.Name, docker.DefaultSection())
	if derr == nil {
		s.docker = &dsec.Config
	}

	errs[8] = derr

	if errs[8] == nil {
		s.fillDocker(man, errs[4] == nil, errs[5] == nil)
	}

	if kerr == nil {
		s.kind, errs[9] = kindOf(p, &ksec.Kind)
	}

	if errs[9] == nil && errs[4] == nil {
		errs[9] = s.fillKind()
	}

	return &s, errors.Join(errs[:]...)
}

// kindKey says the key of the kind section sets the cluster: it is neither a common block nor devkube.
func kindKey(key string) bool {
	return key != "devkube" && !slices.Contains([]string{"needs", "live", "ready", "power", "what", "icon", "jobs", "checks"}, key)
}

// kindOf is the kind cluster section k, nil while the section is absent or holds only blocks and devkube; written empty it is set.
func kindOf(p config.Parser, k *standby.Kind) (*standby.Kind, error) {
	set, err := config.FeatureKeys(p, kind.Name)
	if err != nil {
		if errors.Is(err, config.ErrNotFound) {
			return nil, nil //nolint:nilnil // no section is no kind cluster
		}

		return nil, err
	}

	if len(set) > 0 && !slices.ContainsFunc(slices.Collect(maps.Keys(set)), kindKey) {
		return nil, nil //nolint:nilnil // the section holds only blocks and devkube: no cluster
	}

	return k, nil
}

// fillDocker gives the docker section the gate's repositories, and the built-in docker check its status.
func (s *shared) fillDocker(man *features.Manifest, gateRead, checksRead bool) {
	if checksRead {
		docker.CheckStatus(s.checks, patrol.DefaultChecks(man), s.docker)
	}

	if gateRead {
		s.docker.Repositories = s.gate.Repositories
	}
}

// fillKind gives a kind section without a cluster the first kind-* kube context's.
func (s *shared) fillKind() error {
	if s.kind == nil || s.kind.Cluster != "" {
		return nil
	}

	var err error

	if s.kind.Cluster, err = kindcli.KindCluster(s.gate.Contexts); err != nil {
		return fmt.Errorf("config kind: cluster: %w", err)
	}

	return nil
}

// Check reads every section of p without opening the database or setting the logger: what New would refuse.
func Check(p config.Parser) error {
	if y, ok := p.(*config.YAML); ok {
		if err := config.CheckMoved(y, config.Moved()); err != nil {
			return err
		}
	}

	sh, sharedErr := readShared(p, os.Stderr)
	s, sectionsErr := readSections(p)

	err := errors.Join(sharedErr, sectionsErr)
	if err == nil {
		err = errors.Join(fitChecks(sh, s), checkNeeds(s))
	}

	return err
}

// checkNeeds refuses a feature needing a name that is neither a feature nor a profile's claude/ sub-feature; start holds it instead.
func checkNeeds(s *sections) error {
	known := maps.Clone(s.patrol.Features)

	for _, name := range s.profiles.Names() {
		known["claude/"+name] = features.Feature{}
	}

	for _, name := range slices.Sorted(maps.Keys(s.patrol.Features)) {
		for _, need := range s.patrol.Features[name].Needs {
			if _, ok := known[need]; !ok {
				return fmt.Errorf("%w: %s.needs names the unknown feature %q", patrol.ErrConfig, name, need)
			}
		}
	}

	return nil
}

// Warnings lists a line for each gate lacking its folder's profile need; Check refuses nothing.
func Warnings(y *config.YAML) ([]string, error) {
	sh, err := readShared(y, os.Stderr)
	if err != nil {
		return nil, err
	}

	s, err := readSections(y)
	if err != nil {
		return nil, err
	}

	var out []string

	if root, aerr := filepath.Abs(filepath.Dir(y.Path)); aerr == nil {
		if p, perr := paths.New(paths.Root(root), sh.paths); perr == nil {
			s.profiles.Root, s.profiles.Repos = p.Root, p.Repos
			out = append(out, profileNeedWarnings(s)...)
		}
	}

	return out, nil
}

// profileNeedWarnings lists a line for each gate whose needs lack the claude/PROFILE of its folder: issues follow this
// repo's folder, tasks and reviews the repos folder. s.profiles.Root and Repos must be set.
func profileNeedWarnings(s *sections) []string {
	gates := []struct{ name, dir string }{
		{issuesfeature.Name, s.profiles.Root}, {tasksfeature.Name, s.profiles.Repos}, {reviewsfeature.Name, s.profiles.Repos},
	}

	var out []string

	for _, g := range gates {
		profile := s.profiles.FolderProfile(g.dir)
		if !slices.Contains(s.patrol.Features[g.name].Needs, "claude/"+profile) {
			out = append(out, fmt.Sprintf("warning: %s.needs lacks claude/%s: its folder runs on %s", g.name, profile, profile))
		}
	}

	return out
}

// withAccounts adds the sub-feature and checks of each profile to s and sh, and returns the sub-features.
func withAccounts(sh *shared, s *sections) features.Set {
	fs, cs, subs := patrol.WithAccounts(s.patrol.Features, *sh.checks, s.profiles.Names(), s.patrol.UsageThreshold)
	s.patrol.Features, *sh.checks = fs, cs

	return subs
}

// fitChecks refuses periodic checks that may outlast the checks pass and a site feature naming a check that is not listed.
func fitChecks(sh *shared, s *sections) error {
	if err := sh.checks.Fit(patrol.ChecksTimeout); err != nil {
		return err
	}

	builtin := patrol.DefaultFeatures(s.man)

	for _, name := range slices.Sorted(maps.Keys(s.patrol.Features)) {
		f := s.patrol.Features[name]
		// An unchanged built-in feature may name work-net or kind, which only the site's checks add.
		if reflect.DeepEqual(f, builtin[name]) {
			continue
		}

		for _, check := range append(slices.Clone(f.Live), f.Ready...) {
			if _, ok := (*sh.checks)[check]; !ok {
				return fmt.Errorf("%w: %s names the check %q, which no checks block lists", checks.ErrConfig,
					name, check)
			}
		}
	}

	if sh.text == nil {
		return nil
	}

	return sh.text.CheckProfiles(s.profiles.Known)
}

// setGitLabHost gives the glab children patrol runs the configured host unless the caller set one.
func setGitLabHost(host string) {
	if os.Getenv("GITLAB_HOST") == "" {
		_ = os.Setenv("GITLAB_HOST", host)
	}
}

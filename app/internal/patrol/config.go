package patrol

import (
	"bytes"
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/engine"
	"patrol/internal/expert"
	"patrol/internal/features"
	"patrol/internal/flow"
	"patrol/internal/issueflow"
	"patrol/internal/leader"
	"patrol/internal/localfeatures"
	"patrol/internal/queue"
	"patrol/internal/release"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

type (
	// Config is the sections patrol reads; Areas and Leaders are the built-ins with the agents rows applied.
	Config struct {
		Tuning

		Features      features.Set         // what the checks gate, by name
		LocalFeatures []localfeatures.Row  // the local features the build adds
		Jobs          map[string]JobConfig // by job id
		Agents        session.AgentModels
		Release       release.Settings
		Sessions      session.Config
		Leaders       leader.Config
		Experts       expert.Config
		Flow          flow.Config
		Issues        queue.Config // the issues section: slots, steps, levels and their queue order
		UI            web.Config
		Areas         area.Areas
		Outer         []features.Module // the modules declared outside the core, whose jobs the jobs rows may name
		Manifest      *features.Manifest

		caches string // the caches root of the disk classes, set by ReadConfig only so tests measure none
		sample bool   // set by ReadSampleConfig: no local factory is asked
	}

	// Builtin is tuning.yml and the checks feature packages declare: the knobs, and the checks config.yml's rows override by name.
	Builtin struct {
		Tuning `yaml:",inline"`

		Checks checks.Config `yaml:"checks"`
	}

	// Tuning is the tuning section, patrol's internal knobs.
	Tuning struct {
		RolloutPing          time.Duration   `yaml:"rollout_ping"          doc:"rollout reminder gap after a change; unchanged repeats daily"`
		QueuedGrace          time.Duration   `yaml:"queued_grace"          doc:"how long a delivered message may go unacked before a nudge"`
		CIGrace              time.Duration   `yaml:"ci_grace"              doc:"how long a ci step waits for an MR head's pipeline"`
		EventKeep            time.Duration   `yaml:"event_keep"            doc:"how long a seen MR event stays"`
		GoneGrace            time.Duration   `yaml:"gone_grace"            doc:"how long the events of a task with no row yet stay"`
		PilotTimeout         time.Duration   `yaml:"pilot_timeout"         doc:"how long the follow-up of one MR event may run"`
		ModulesTimeout       time.Duration   `yaml:"modules_timeout"       doc:"how long a review's go mod download may run"`
		PlannerTimeout       time.Duration   `yaml:"planner_timeout"       doc:"how long a planner may leave a note unacked"`
		DeliveryAttempts     int             `yaml:"delivery_attempts"     doc:"redeliveries a message gets before it fails"`
		DeliveryKeep         time.Duration   `yaml:"delivery_keep"         doc:"how long a settled delivery of no item or task stays"`
		DeliveryFailedKeep   time.Duration   `yaml:"delivery_failed_keep"  doc:"how long a failed delivery of no item or task stays"`
		ActionTTL            time.Duration   `yaml:"action_ttl"            doc:"how long a read session action may stay unanswered"`
		SubscriptionFailures int             `yaml:"subscription_failures" doc:"failed deliveries in a row that end a subscription as failed"`
		ErrorRepeat          int             `yaml:"error_repeat"          doc:"recurrences in a week before an issue asks to ignore or fix"`
		IssueKeep            time.Duration   `yaml:"issue_keep"            doc:"how long a closed issue stays on the page before it is deleted"`
		DiskClasses          []diskuse.Class `yaml:"disk_classes"          doc:"the file classes patrol measures, the first glob match wins"`
		DiskFreeWarn         int             `yaml:"disk_free_warn"        doc:"the free disk share in percent below which the page warns"`
		DiskFreeStop         int             `yaml:"disk_free_stop"        doc:"the free disk share in percent below which new work stops"`
		MachineCPUStop       int             `yaml:"machine_cpu_stop"      doc:"the busy percent of all CPU cores that overloads the Mac"`
		MachineSwapStop      int             `yaml:"machine_swap_stop"     doc:"swap GiB overloading the Mac; a larger footprint marks its row"`
		MachinePressureStop  int             `yaml:"machine_pressure_stop" doc:"the memory pressure in percent above which the Mac is overloaded"`
		MachineTempStop      int             `yaml:"machine_temp_stop"     doc:"the hottest CPU sensor's °C above which the Mac is overloaded"`
		MachineSampleKeep    time.Duration   `yaml:"machine_sample_keep"   doc:"how long a Mac sample and its processes stay"`
		MacmonTimeout        time.Duration   `yaml:"macmon_timeout"        doc:"how long macmon may take before the sample goes on without it"`
		UsageProbeTimeout    time.Duration   `yaml:"usage_probe_timeout"   doc:"how long one /usage read of an account may take"`
		UsageProbeAttempts   int             `yaml:"usage_probe_attempts"  doc:"how many times a failed /usage read of an account is tried"`
		ProfileSpan          time.Duration   `yaml:"profile_span"          doc:"how long a slow-board capture records the CPU profile"`
		ProfileGap           time.Duration   `yaml:"profile_gap"           doc:"the least time between the starts of two slow-board captures"`
		ProfileCommandSpan   time.Duration   `yaml:"profile_command_span"  doc:"how long a user's capture records the CPU profile"`
		StatuslineKeep       time.Duration   `yaml:"statusline_keep"       doc:"how long a session's saved statusline reading stays"`
		LaunchRowKeep        time.Duration   `yaml:"launch_row_keep"       doc:"how long a finished launch row stays"`
		StepLogKeep          time.Duration   `yaml:"step_log_keep"         doc:"how long a closed item's step logs stay whole"`
		JobRunKeep           time.Duration   `yaml:"job_run_keep"          doc:"how long a finished job run stays recorded"`
		JournalKeep          time.Duration   `yaml:"journal_keep"          doc:"how long a settled item's or task's journal line stays"`
		ChatterKeep          time.Duration   `yaml:"chatter_keep"          doc:"how long a chatter line stays"`
		CallKeep             time.Duration   `yaml:"call_keep"             doc:"how long a call row stays"`
		DiskSampleKeep       time.Duration   `yaml:"disk_sample_keep"      doc:"how long a disk sample stays"`
		VacuumFree           float64         `yaml:"vacuum_free"           doc:"the share of free pages from which the prune job vacuums"`
		WorkLooseMax         int64           `yaml:"work_loose_max"        doc:"the KiB of loose objects from which the prune job repacks"`
		BackupKeep           int             `yaml:"backup_keep"           doc:"how many dated database copies stay"`
		JobOutput            int             `yaml:"job_output"            doc:"the bytes of a job script's output kept"`
		JobHandoverWait      time.Duration   `yaml:"job_handover_wait"     doc:"how long a reload or stop waits for running jobs"`
		AreaParallel         int             `yaml:"area_parallel"         doc:"deep passes running at once"`
		AreaTimeout          time.Duration   `yaml:"area_timeout"          doc:"an agent run that runs longer is stopped"`
		ShipTimeout          time.Duration   `yaml:"ship_timeout" doc:"how long a ship or post may run; it may wait for a signing prompt"`
		PreviewBuildTimeout  time.Duration   `yaml:"preview_build_timeout" doc:"how long a preview's page and Go build may run"`
		IdleAfter            time.Duration   `yaml:"idle_after"            doc:"how long an issue may stand with no step before the log says why"`
		LandRetryFirst       time.Duration   `yaml:"land_retry_first" doc:"the wait after a land failed for no conflict, doubled per failure"`
		LandRetryMax         time.Duration   `yaml:"land_retry_max"        doc:"the longest wait between two tries of a failing land"`
		LocalGitTimeout      time.Duration   `yaml:"local_git_timeout"     doc:"how long one git call on the live local repo may run"`
		FullOutputBytes      int             `yaml:"full_output_bytes"     doc:"the bytes of a failed check's whole output that are saved"`
		LocalPatchCap        int             `yaml:"local_patch_cap"       doc:"the bytes of the local/ patch a review prompt carries"`
		LayoutRules          []string        `yaml:"layout_rules" doc:"title, target, fade, row, separator: sent to the coder, not only noted"`
		LimitGrace           time.Duration   `yaml:"limit_grace"         doc:"how long a step whose rejected limit names no reset time is held"`
		WatchLongRun         time.Duration   `yaml:"watch_long_run"        doc:"how long a step may run before the task watch calls it long"`
		EmptyKeep            time.Duration   `yaml:"empty_keep"            doc:"how long a task dir stays empty before it is dropped"`
		RefreshTimeout       time.Duration   `yaml:"refresh_timeout"       doc:"how long one refresh command of a repo's worktree may run"`
		SyncParallel         int             `yaml:"sync_parallel"         doc:"how many checkouts a repos sync fetches at once"`
		GitTimeout           time.Duration   `yaml:"git_timeout"           doc:"how long a git call without a deadline of its own may run"`
		InfraReasons         []string        `yaml:"infra_reasons" doc:"the GitLab failure reasons that mean a retry"`
		BuildTimeout         time.Duration   `yaml:"build_timeout" doc:"how long a reload's build may run"`
		RuntimeReplyWait     time.Duration   `yaml:"runtime_reply_wait" doc:"how long one answer on the runtime socket may take"`
		StartGap             time.Duration   `yaml:"start_gap" doc:"the delay between the starts of jobs run together"`
		StartLimit           int             `yaml:"start_limit" doc:"the most jobs of one batch running at once"`
		ShutdownWait         time.Duration   `yaml:"shutdown_wait" doc:"how long a stop, a reload and a chat's close wait for what still runs"`
		LoopsWait            time.Duration   `yaml:"loops_wait" doc:"how long a returning run waits for the loops to close their rows"`
		SchemaRetryBase      time.Duration   `yaml:"schema_retry_base" doc:"the first pause before a reload retries a database past this build"`
		SchemaRetryMax       time.Duration   `yaml:"schema_retry_max" doc:"the longest pause before that retry"`
		DumpTimeout          time.Duration   `yaml:"dump_timeout" doc:"how long the board dump of a page error may take"`
		DumpRetryTimeout     time.Duration   `yaml:"dump_retry_timeout" doc:"how long the dump's retry may take"`
		WarmTimeout          time.Duration   `yaml:"warm_timeout" doc:"how long the warm of a new build tree may run"`
		RunRowTimeout        time.Duration   `yaml:"run_row_timeout" doc:"how long the opening write of a job run's row may take"`
		LateRowTimeout       time.Duration   `yaml:"late_row_timeout" doc:"how long the write that ends a job run's row may take"`
		LocalEvery           time.Duration   `yaml:"local_every" doc:"how often the local features are read again"`
		InboxEvery           time.Duration   `yaml:"inbox_every" doc:"how often the inbox of messages is polled"`
		MaxPatch             int             `yaml:"max_patch" doc:"the largest patch of a proposal the page carries, in bytes"`
		NotifyTimeout        time.Duration   `yaml:"notify_timeout" doc:"how long a cmux notification may take"`
		EndedSpan            time.Duration   `yaml:"ended_span" doc:"how long an ended session stays under its feature"`
		LandFilesWait        time.Duration   `yaml:"land_files_wait" doc:"how long the writes of a land's files may take"`
		HeadTTL              time.Duration   `yaml:"head_ttl" doc:"the oldest main head the cards compare with"`
		CallTimeout          time.Duration   `yaml:"call_timeout" doc:"how long a redelivery pass may take"`
		MarkKeep             time.Duration   `yaml:"mark_keep" doc:"how long a retry, refusal or CI mark stays"`
		GuideAfter           time.Duration   `yaml:"guide_after" doc:"how long a design guide stays untaken before the foreman offers it"`
		MarkGrace            time.Duration   `yaml:"mark_grace" doc:"how long an MR's marks stay after no part has the MR"`
		StallAfter           time.Duration   `yaml:"stall_after" doc:"how long a step with no output may stand before it counts as stalled"`
		LeaderDaily          time.Duration   `yaml:"leader_daily" doc:"the gap between the leaders' daily passes"`
		BatchQuiet           time.Duration   `yaml:"batch_quiet" doc:"how long a leader's messages are quiet before they go out together"`
		BatchMax             time.Duration   `yaml:"batch_max" doc:"the longest a leader holds a message for batching"`
		NeedsQuiet           time.Duration   `yaml:"needs_quiet" doc:"batch_quiet once the set holds a needs-you message"`
		NeedsMax             time.Duration   `yaml:"needs_max" doc:"batch_max once the set holds a needs-you message"`
		MaxRefusals          int             `yaml:"max_refusals" doc:"the refused calls an agent run's issue body lists"`
		FirstRecheck         time.Duration   `yaml:"first_recheck" doc:"how long after landing the steward first rechecks an issue"`
		QualityWindow        time.Duration   `yaml:"quality_window" doc:"how far back the supervisor's digest reads"`
		DumpKeep             time.Duration   `yaml:"dump_keep" doc:"how long a page error's board dump stays"`
		RolloutRepeat        time.Duration   `yaml:"rollout_repeat" doc:"how often the reminder of an unchanged rollout state repeats"`
		UsageThreshold       int             `yaml:"usage_threshold" doc:"the percent of a window at which an account counts as limited"`
		SeenFor              time.Duration   `yaml:"seen_for" doc:"how long an error key and fingerprint count as seen after the newest event"`
		HuntLines            int             `yaml:"hunt_lines" doc:"the most lines one weekly bug hunt of the mechanic reads"`
		HuntModel            string          `yaml:"hunt_model" doc:"the model of a bug hunt; the mechanic's other runs keep their own"`
		SettledWindow        time.Duration   `yaml:"settled_window" doc:"how far back the bus page lists settled deliveries"`
		LiveResult           time.Duration   `yaml:"live_result" doc:"how long a read or failed delivery stays on the board"`
		ClosedWindow         time.Duration   `yaml:"closed_window" doc:"how far back the bus page lists closed subscriptions"`
		ProbeTimeout         time.Duration   `yaml:"probe_timeout" doc:"how long the security check's page request may take"`
		ReplTimeout          time.Duration   `yaml:"repl_timeout" doc:"how long the security check's read of cmux's REPL scope may take"`
		PreviewLife          time.Duration   `yaml:"preview_life" doc:"life of a hand-started lane preview; a step's serve till it ends"`
		PreviewReadyWait     time.Duration   `yaml:"preview_ready_wait" doc:"how long a started preview may take to serve its page"`
		TickStaleAfter       time.Duration   `yaml:"tick_stale_after" doc:"how late a job's tick may fire, as after a sleep, and still run"`
		ChecksTimeout        time.Duration   `yaml:"checks_timeout" doc:"default check timeout; tcp, http and periodic cmd have shorter ones"`
		CLITimeout           time.Duration   `yaml:"cli_timeout" doc:"how long a cmux command with no deadline of its own may run"`
		Retries              int             `yaml:"retries" doc:"how often an overloaded or withdrawn cmux request is sent again"`
		SocketTimeout        time.Duration   `yaml:"socket_timeout" doc:"how long one request on the cmux socket may take"`
		EventsTimeout        time.Duration   `yaml:"events_timeout" doc:"how long one read of cmux's events may take"`
		EventsRetry          time.Duration   `yaml:"events_retry" doc:"the pause before the cmux event stream reconnects"`
		DockEvery            time.Duration   `yaml:"dock_every" doc:"the longest the Dock flag goes unchecked without a cmux event"`
	}

	Feature = features.Feature

	// JobConfig is one job's row; a row sets only the fields it names.
	JobConfig = features.JobRow
)

var ErrConfig = release.ErrConfig

//go:embed tuning.yml
var tuningYAML []byte

// defaults is tuning.yml; it panics on a bad key or check: a build defect.
func defaults() Builtin {
	var b Builtin

	dec := yaml.NewDecoder(bytes.NewReader(tuningYAML))
	dec.KnownFields(true)

	if err := dec.Decode(&b); err != nil {
		panic(fmt.Sprintf("tuning.yml: %v", err))
	}

	if b.Checks == nil {
		b.Checks = checks.Config{}
	}

	if err := b.Checks.Validate(); err != nil {
		panic(fmt.Sprintf("tuning.yml: %v", err))
	}

	return b
}

// withDeclared adds the Go-declared rows to base; a name in both panics.
func withDeclared(base, declared checks.Config) checks.Config {
	for name := range declared {
		if _, ok := base[name]; ok {
			panic(fmt.Sprintf("check %s declared in Go and in tuning.yml", name))
		}

		base[name] = declared[name]
	}

	return base
}

// DefaultTuning is what the tuning section decodes over.
func DefaultTuning() *Tuning {
	b := defaults()

	return &b.Tuning
}

// DefaultFeatures are the built-in features, which the features section merges into by field.
func DefaultFeatures(man *features.Manifest) features.Set { return man.Builtin() }

// DefaultJobs are the jobs the core and the outer modules declare with their pace, which the jobs section changes by name;
// a loop has an owner only. It panics when the modules do not join: a build defect.
func DefaultJobs(man *features.Manifest, outer ...features.Module) map[string]JobConfig {
	reg, err := Registry(man, outer...)
	if err != nil {
		panic("modules: " + err.Error())
	}

	jobs := reg.Jobs()
	out := make(map[string]JobConfig, len(jobs))

	for i := range jobs {
		j := &jobs[i]
		out[j.ID] = JobConfig{Owner: patrolName, Every: j.Every, Timeout: j.Timeout, Busy: j.Busy, Quiet: j.Quiet}
	}

	return out
}

// DefaultChecks are the built-in checks, which the checks section replaces by name; it panics when a name is declared in
// Go and in tuning.yml, a build defect.
func DefaultChecks(man *features.Manifest) *checks.Config {
	b := defaults()
	declared := man.CheckRows()

	if err := declared.Validate(); err != nil {
		panic(fmt.Sprintf("declared checks: %v", err))
	}

	b.Checks = withDeclared(b.Checks, declared)

	return &b.Checks
}

// BuiltinAreas are the agents of the registry that have an area role, each with the jobs and deep pass of the features it
// is Expert of.
func BuiltinAreas(man *features.Manifest) area.Areas {
	areas, err := area.Builtin().WithFeatures(man.Builtin())
	if err != nil {
		panic("areas: " + err.Error())
	}

	return areas
}

// NewConfig is the config of a site that sets nothing; outer are the modules declared outside the core.
func NewConfig(man *features.Manifest, outer ...features.Module) *Config {
	rel := release.DefaultSettings()
	_ = rel.Compile()

	ui := web.DefaultConfig()
	_ = ui.Initialize()

	fs, _, _ := WithAccounts(DefaultFeatures(man), nil, (*session.Profiles)(nil).Names(), DefaultTuning().UsageThreshold)

	return &Config{Tuning: *DefaultTuning(), Features: fs, Jobs: DefaultJobs(man, outer...), Outer: outer, Manifest: man,
		Agents:  session.DefaultAgents(),
		Release: *rel, Sessions: *session.DefaultConfig(), Leaders: *leader.DefaultConfig(), Experts: *expert.DefaultConfig(),
		Flow: *flow.DefaultConfig(), UI: *ui, Areas: BuiltinAreas(man)}
}

// ReadConfig reads patrol's sections of p, reporting every refused one at once; outer are the modules declared outside the core.
func ReadConfig(p config.Parser, man *features.Manifest, outer ...features.Module) (*Config, error) {
	return readConfig(p, man, false, outer)
}

// ReadSampleConfig is ReadConfig for a sample site: its local rows carry no options, so no local factory is asked.
func ReadSampleConfig(p config.Parser, man *features.Manifest, outer ...features.Module) (*Config, error) {
	return readConfig(p, man, true, outer)
}

func readConfig(p config.Parser, man *features.Manifest, sample bool, outer []features.Module) (*Config, error) {
	var (
		errs  [5]error
		am    = session.DefaultAgents()
		feats features.Set
		jobs  map[string]JobConfig
	)

	secs, err := ReadSections(man, p)
	if err != nil {
		return nil, err
	}

	feats, errs[0] = secs.Features(DefaultFeatures(man))
	jobs, errs[1] = secs.Jobs()
	_, errs[2] = config.ReadOptional(p, "team:agents", &am)
	ses, ui, iss := secs.Session(), secs.Web(), secs.queue()
	fl, rows := secs.flow(), secs.leaderRows()

	errs[3] = fl.Validate()

	if errs[4] = errors.Join(errs[:4]...); errs[4] != nil {
		return nil, errs[4]
	}

	rel, err := config.ReadOptional(p, "rollouts:release", release.DefaultSettings())
	if err != nil {
		return nil, err
	}

	ex, err := config.ReadOptional(p, "team:experts", expert.DefaultConfig())
	if err != nil {
		return nil, err
	}

	areas, err := BuiltinAreas(man).With(am.Settings())
	if err != nil {
		return nil, fmt.Errorf("config agents: %w", err)
	}

	ld := leader.DefaultConfig()
	if err = ld.With(rows); err != nil {
		return nil, fmt.Errorf("config leaders: %w", err)
	}

	c := Config{Tuning: *secs.Tuning(), Features: feats, LocalFeatures: secs.locals, Jobs: jobs, Agents: am, Release: *rel,
		Sessions: *ses, Leaders: *ld, Experts: *ex, Flow: *fl, Issues: *iss, UI: *ui, Areas: areas, Outer: outer, Manifest: man, sample: sample}

	if home, herr := os.UserHomeDir(); herr == nil {
		c.caches = filepath.Join(home, "Library", "Caches")
	}

	if ierr := c.Initialize(); ierr != nil {
		return nil, ierr
	}

	// A row may need claude/NAME, a sub-feature WithAccounts adds later.
	profiles, _ := config.ReadOptional(p, "claude:profiles", new(session.Profiles))
	checked := c
	checked.Features, _, _ = WithAccounts(c.Features, nil, profiles.Names(), c.UsageThreshold)

	if verr := checked.Validate(); verr != nil {
		return &c, verr
	}

	return &c, featurelessChecks(man, p, c.Features)
}

// featurelessChecks refuses a periodic check that no feature names in live or ready: the page shows a check on its feature's page.
func featurelessChecks(man *features.Manifest, p config.Parser, fs map[string]Feature) error {
	chk, err := ReadChecks(man, p)
	if err != nil {
		return nil //nolint:nilerr // the checks section reports its own error
	}

	named := map[string]bool{}

	for fname := range fs {
		for _, name := range slices.Concat(fs[fname].Live, fs[fname].Ready) {
			named[name] = true
		}
	}

	var errs []error

	for _, name := range slices.Sorted(maps.Keys(*chk)) {
		if k := (*chk)[name]; k.Periodic() && !named[name] {
			errs = append(errs, fmt.Errorf("%w: checks.%s is periodic but no feature names it in live or ready; "+
				"add it to a feature's live or ready", ErrConfig, name))
		}
	}

	return errors.Join(errs...)
}

// limits are the runner's limits in effect, nil before it is built.
func (p *Patrol) limits() *engine.Running {
	if p.runner == nil || p.runner.Engine == nil {
		return nil
	}

	return p.runner.Running()
}

// reviewSlots is reviews.slots in effect.
func (p *Patrol) reviewSlots() int {
	if l := p.limits(); l != nil && l.Slots[tracker.KindReview] > 0 {
		return l.Slots[tracker.KindReview]
	}

	return p.cfg.Leaders.Inspector.Slots
}

// levels is the issues section in effect: the runner's, before it is built the config's, the built-in one without levels.
func (p *Patrol) levels() *queue.Config {
	if p.limits() != nil {
		return p.runner.Levels()
	}

	if len(p.cfg.Issues.Levels) == 0 {
		return queue.Default()
	}

	return &p.cfg.Issues
}

// ReadIssues reads the issues section over queue.Default.
func ReadIssues(man *features.Manifest, p config.Parser) (*queue.Config, error) {
	secs, err := ReadSections(man, p)
	if err != nil {
		return nil, err
	}

	return secs.queue(), nil
}

// ReadLeaders reads the leaders' limits of the tasks and reviews sections over leader.DefaultConfig.
func ReadLeaders(man *features.Manifest, p config.Parser) (*leader.Config, error) {
	secs, err := ReadSections(man, p)
	if err != nil {
		return nil, err
	}

	c := leader.DefaultConfig()

	err = c.With(secs.leaderRows())

	return c, err
}

// ReadFlow reads the limits of the issues and tasks sections.
func ReadFlow(man *features.Manifest, p config.Parser) (*flow.Config, error) {
	secs, err := ReadSections(man, p)
	if err != nil {
		return nil, err
	}

	fl := secs.flow()
	err = fl.Validate()

	return fl, err
}

// Initialize fills what a job row leaves unset from the built-in row: a tuned job decodes whole.
func (c *Config) Initialize() error {
	if c.Jobs == nil {
		c.Jobs = map[string]JobConfig{}
	}

	for name, d := range DefaultJobs(c.Manifest, c.Outer...) {
		s := c.Jobs[name]
		s.Owner = cmp.Or(s.Owner, d.Owner)
		s.Every, s.Timeout = cmp.Or(s.Every, d.Every), cmp.Or(s.Timeout, d.Timeout)
		s.Busy, s.Quiet = cmp.Or(s.Busy, d.Busy), cmp.Or(s.Quiet, d.Quiet)
		c.Jobs[name] = s
	}

	return nil
}

func (c *Config) Validate() error {
	for _, check := range []func() error{c.validateJobs, c.validateLeaders, c.validateAreas, c.validateRequired,
		c.validateWaits, c.validateDiskClasses, c.validateDiskFree, c.validateStoreKeys, c.validateMachineLimits, c.validateFeatures,
		c.validateLocalFeatures, c.validateHuntModel, c.validateLayoutRules} {
		if err := check(); err != nil {
			return err
		}
	}

	return nil
}

// WorkAgents are the agents scoped to the repos, whose runs run on the work profile.
func (c *Config) WorkAgents() []string {
	var out []string

	for i := range c.Areas {
		if c.Areas[i].Scope == area.ScopeRepos {
			out = append(out, c.Areas[i].Agent)
		}
	}

	return out
}

// Retention is the age from which the prune jobs remove the named disk class's entries, 0 for a class without one.
func (c *Config) Retention(class string) time.Duration {
	for i := range c.DiskClasses {
		if c.DiskClasses[i].Name == class {
			return c.DiskClasses[i].Retention
		}
	}

	return 0
}

func (c *Config) validateJobs() error {
	reg, err := Registry(c.Manifest, c.Outer...)
	if err != nil {
		return err
	}

	for _, name := range slices.Sorted(maps.Keys(c.Jobs)) {
		if err := checkJobRow(reg, name, c.Jobs[name]); err != nil {
			return err
		}
	}

	scheduled := reg.ScheduledJobs()

	for i := range scheduled {
		if err := checkPace(&scheduled[i].JobSpec, c.Jobs[scheduled[i].ID]); err != nil {
			return err
		}
	}

	return nil
}

// checkJobRow refuses a row of no job, a pace on a loop and an owner the agent registry lacks.
func checkJobRow(reg *features.Registry, name string, j JobConfig) error {
	spec, ok := reg.Job(name)

	switch {
	case !ok:
		return fmt.Errorf("%w: jobs.%s is not a job", ErrConfig, name)
	case !spec.Scheduled() && (j.Every != 0 || j.Timeout != 0 || j.Busy != 0 || j.Quiet != 0):
		return fmt.Errorf("%w: jobs.%s is a loop and takes no pace", ErrConfig, name)
	case agents.Of(j.Owner).Name == "":
		return fmt.Errorf("%w: jobs.%s.owner %q is no agent", ErrConfig, name, j.Owner)
	}

	return nil
}

// checkPace refuses a scheduled job without every and timeout, or with a busy or quiet it needs and lacks or ignores.
func checkPace(spec *dashboard.JobSpec, j JobConfig) error {
	if j.Every <= 0 || j.Timeout <= 0 {
		return fmt.Errorf("%w: jobs.%s needs every and timeout", ErrConfig, spec.ID)
	}

	if err := interval(spec.ID, "busy", spec.Busy > 0, j.Busy); err != nil {
		return err
	}

	return interval(spec.ID, "quiet", spec.Quiet > 0, j.Quiet)
}

// interval refuses a busy or quiet value the job needs and lacks, or has and ignores.
func interval(job, key string, takes bool, value time.Duration) error {
	switch {
	case takes && value <= 0:
		return fmt.Errorf("%w: jobs.%s.%s must be above 0", ErrConfig, job, key)
	case !takes && value != 0:
		return fmt.Errorf("%w: jobs.%s.%s: the %s job takes no %s", ErrConfig, job, key, job, key)
	}

	return nil
}

func (c *Config) validateLeaders() error {
	for _, l := range leader.Leaders() {
		if _, ok := c.Areas.Get(l); !ok {
			return fmt.Errorf("%w: agents.%s needs an area, for patrol hands it what needs it", ErrConfig, l)
		}
	}

	return nil
}

func (c *Config) validateAreas() error {
	if c.JobOutput <= 0 || c.AreaParallel <= 0 || c.AreaTimeout <= 0 {
		return fmt.Errorf("%w: app.job_output, team.area_parallel and team.area_timeout must be above 0", ErrConfig)
	}

	if err := c.Areas.Check(); err != nil {
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}

	return nil
}

// validateFeatures refuses a missing built-in feature, a needs cycle, a bad setting or power block; an unknown need passes.
func (c *Config) validateFeatures() error {
	for _, name := range c.Manifest.Names() {
		if _, ok := c.Features[name]; !ok {
			return fmt.Errorf("%w: features needs the %s feature", ErrConfig, name)
		}
	}

	for _, name := range slices.Sorted(maps.Keys(c.Features)) {
		f := c.Features[name]

		if err := c.checkFeature(name, &f); err != nil {
			return err
		}
	}

	for _, name := range slices.Sorted(maps.Keys(c.Features)) {
		if chain := c.needsCycle(name, nil); chain != nil {
			return fmt.Errorf("%w: features: needs cycle %s", ErrConfig, strings.Join(chain, " → "))
		}
	}

	return nil
}

// checkFeature refuses a setting that is no tuning key and a power block that does not validate.
func (c *Config) checkFeature(name string, f *Feature) error {
	for _, key := range f.Settings {
		if !slices.Contains(TuningKeys(), key) {
			return fmt.Errorf("%w: features.%s settings %q is no tuning key", ErrConfig, name, key)
		}
	}

	if f.Power != nil {
		if err := f.Power.Validate(); err != nil {
			return fmt.Errorf("features.%s: %w", name, err)
		}
	}

	return nil
}

// needsCycle is the chain of needs from name back to a feature already walked, ending in that feature; nil when there is none.
func (c *Config) needsCycle(name string, walked []string) []string {
	if i := slices.Index(walked, name); i >= 0 {
		return append(slices.Clone(walked[i:]), name)
	}

	walked = append(walked, name)

	for _, need := range c.Features[name].Needs {
		if chain := c.needsCycle(need, walked); chain != nil {
			return chain
		}
	}

	return nil
}

// TuningKeys are the yaml keys of Tuning.
func TuningKeys() []string {
	var keys []string

	for f := range reflect.TypeFor[Tuning]().Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("yaml"), ","); name != "" && name != "-" {
			keys = append(keys, name)
		}
	}

	return keys
}

// validateLocalFeatures refuses a row CheckRows refuses and options a compiled-in factory refuses; a disabled row is not asked.
func (c *Config) validateLocalFeatures() error {
	if err := localfeatures.CheckRows(c.LocalFeatures, c.Manifest.Names()); err != nil {
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}

	if c.sample {
		return nil
	}

	factories := localfeatures.Registered()

	for i := range c.LocalFeatures {
		row := &c.LocalFeatures[i]
		if !row.Enable || factories[row.Name] == nil {
			continue
		}

		if _, err := callFactory(factories[row.Name], row, checkHost{}); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrConfig, row.Name, err)
		}
	}

	return nil
}

func (c *Config) validateRequired() error {
	spans := []time.Duration{c.RolloutPing, c.QueuedGrace, c.CIGrace, c.EventKeep, c.GoneGrace, c.PilotTimeout, c.ModulesTimeout,
		c.PlannerTimeout, c.IssueKeep, c.StepLogKeep, c.JobRunKeep,
		c.JournalKeep, c.ChatterKeep, c.CallKeep, c.DeliveryKeep, c.DeliveryFailedKeep, c.ActionTTL, c.JobHandoverWait}

	if slices.Min(spans) <= 0 || c.DeliveryAttempts <= 0 || c.SubscriptionFailures <= 0 || c.ErrorRepeat <= 0 {
		return fmt.Errorf("%w: rollouts.rollout_ping, bus.queued_grace, gitlab.ci_grace, gitlab.event_keep, gitlab.gone_grace, "+
			"gitlab.pilot_timeout, reviews.modules_timeout, tasks.planner_timeout, bus.delivery_attempts, "+
			"bus.subscription_failures, errors.error_repeat, issues.issue_keep, team.step_log_keep, app.job_run_keep, events.journal_keep, "+
			"events.chatter_keep, store.call_keep, bus.delivery_keep, bus.delivery_failed_keep, bus.action_ttl and "+
			"app.job_handover_wait must be above 0", ErrConfig)
	}

	return nil
}

// validateWaits refuses a wait, window or cap that is not above 0: a zero would end each wait at once.
func (c *Config) validateWaits() error {
	waits := map[string]time.Duration{"app.build_timeout": c.BuildTimeout, "app.runtime_reply_wait": c.RuntimeReplyWait,
		"app.start_gap": c.StartGap, "app.shutdown_wait": c.ShutdownWait, "app.loops_wait": c.LoopsWait,
		"app.schema_retry_base": c.SchemaRetryBase, "app.schema_retry_max": c.SchemaRetryMax, "app.dump_timeout": c.DumpTimeout,
		"app.dump_retry_timeout": c.DumpRetryTimeout, "app.warm_timeout": c.WarmTimeout, "app.run_row_timeout": c.RunRowTimeout,
		"app.late_row_timeout": c.LateRowTimeout, "app.local_every": c.LocalEvery, "app.inbox_every": c.InboxEvery,
		"cmux.notify_timeout": c.NotifyTimeout, "cmux.cli_timeout": c.CLITimeout, "cmux.socket_timeout": c.SocketTimeout,
		"cmux.events_timeout": c.EventsTimeout, "cmux.events_retry": c.EventsRetry, "cmux.dock_every": c.DockEvery,
		"sessions.ended_span": c.EndedSpan, "issues.land_files_wait": c.LandFilesWait,
		"issues.head_ttl": c.HeadTTL, "tasks.call_timeout": c.CallTimeout, "tasks.mark_keep": c.MarkKeep,
		"tasks.guide_after": c.GuideAfter,
		"tasks.mark_grace":  c.MarkGrace, "tasks.stall_after": c.StallAfter, "team.leader_daily": c.LeaderDaily,
		"team.batch_quiet": c.BatchQuiet, "team.batch_max": c.BatchMax, "team.needs_quiet": c.NeedsQuiet,
		"team.needs_max": c.NeedsMax, "team.first_recheck": c.FirstRecheck, "team.quality_window": c.QualityWindow,
		"team.dump_keep": c.DumpKeep, "rollouts.rollout_repeat": c.RolloutRepeat, "errors.seen_for": c.SeenFor,
		"bus.settled_window": c.SettledWindow, "bus.live_result": c.LiveResult, "bus.closed_window": c.ClosedWindow,
		"tasks.ship_timeout": c.ShipTimeout, "issues.preview_build_timeout": c.PreviewBuildTimeout, "issues.idle_after": c.IdleAfter,
		"issues.land_retry_first": c.LandRetryFirst, "issues.land_retry_max": c.LandRetryMax,
		"issues.local_git_timeout": c.LocalGitTimeout, "sessions.limit_grace": c.LimitGrace, "tasks.watch_long_run": c.WatchLongRun,
		"tasks.empty_keep": c.EmptyKeep, "repositories.refresh_timeout": c.RefreshTimeout, "repositories.git_timeout": c.GitTimeout,
		"security.probe_timeout": c.ProbeTimeout, "security.repl_timeout": c.ReplTimeout, "issues.preview_life": c.PreviewLife,
		"issues.preview_ready_wait": c.PreviewReadyWait, "app.tick_stale_after": c.TickStaleAfter, "app.checks_timeout": c.ChecksTimeout,
		"store.disk_sample_keep": c.DiskSampleKeep, "machine.machine_sample_keep": c.MachineSampleKeep,
		"machine.macmon_timeout": c.MacmonTimeout, "usage.usage_probe_timeout": c.UsageProbeTimeout, "app.profile_span": c.ProfileSpan,
		"app.profile_gap": c.ProfileGap, "app.profile_command_span": c.ProfileCommandSpan,
		"sessions.statusline_keep": c.StatuslineKeep, "sessions.launch_row_keep": c.LaunchRowKeep}
	counts := map[string]int{"repositories.sync_parallel": c.SyncParallel, "app.start_limit": c.StartLimit, "app.max_patch": c.MaxPatch,
		"team.max_refusals": c.MaxRefusals, "claude.usage_threshold": c.UsageThreshold, "issues.full_output_bytes": c.FullOutputBytes,
		"cmux.retries": c.Retries, "issues.local_patch_cap": c.LocalPatchCap, "errors.hunt_lines": c.HuntLines,
		"store.backup_keep": c.BackupKeep, "store.work_loose_max": int(c.WorkLooseMax), "usage.usage_probe_attempts": c.UsageProbeAttempts}

	var bad []string

	for _, k := range slices.Sorted(maps.Keys(waits)) {
		if waits[k] <= 0 {
			bad = append(bad, k)
		}
	}

	for _, k := range slices.Sorted(maps.Keys(counts)) {
		if counts[k] <= 0 {
			bad = append(bad, k)
		}
	}

	if len(bad) > 0 {
		return fmt.Errorf("%w: %s must be above 0", ErrConfig, strings.Join(slices.Sorted(slices.Values(bad)), ", "))
	}

	return nil
}

// validateDiskClasses refuses a class list the scan or the prune jobs cannot work from.
func (c *Config) validateDiskClasses() error {
	seen := map[string]bool{}

	for i := range c.DiskClasses {
		d := &c.DiskClasses[i]

		if err := checkDiskClass(d); err != nil {
			return fmt.Errorf("%w: store.disk_classes[%d] %q: %w", ErrConfig, i, d.Name, err)
		}

		if seen[d.Name] {
			return fmt.Errorf("%w: store.disk_classes: %q is listed twice", ErrConfig, d.Name)
		}

		seen[d.Name] = true
	}

	for _, name := range []string{diskuse.ClassLaunch, diskuse.ClassAreaLogs, diskuse.ClassAreaShots, diskuse.ClassAskLogs,
		diskuse.ClassMake} {
		if c.Retention(name) <= 0 {
			return fmt.Errorf("%w: store.disk_classes needs a %s class with a retention, which the prune jobs remove by",
				ErrConfig, name)
		}
	}

	return nil
}

// validateStoreKeys refuses a vacuum share outside 0 to 1.
func (c *Config) validateStoreKeys() error {
	if c.VacuumFree <= 0 || c.VacuumFree >= 1 {
		return fmt.Errorf("%w: store.vacuum_free %g must be above 0 and below 1", ErrConfig, c.VacuumFree)
	}

	return nil
}

func (c *Config) validateHuntModel() error {
	if !slices.Contains(tracker.Models(), c.HuntModel) {
		return fmt.Errorf("%w: errors.hunt_model %q must be one of %s", ErrConfig, c.HuntModel, strings.Join(tracker.Models(), ", "))
	}

	return nil
}

func (c *Config) validateLayoutRules() error {
	for _, rule := range c.LayoutRules {
		if !slices.Contains(issueflow.LayoutRules(), rule) {
			return fmt.Errorf("%w: issues.layout_rules %q must be one of %s", ErrConfig, rule, strings.Join(issueflow.LayoutRules(), ", "))
		}
	}

	return nil
}

func (c *Config) validateDiskFree() error {
	if c.DiskFreeStop <= 0 || c.DiskFreeStop >= c.DiskFreeWarn || c.DiskFreeWarn >= 100 {
		return fmt.Errorf("%w: store.disk_free_stop %d and store.disk_free_warn %d must keep 0 < stop < warn < 100",
			ErrConfig, c.DiskFreeStop, c.DiskFreeWarn)
	}

	return nil
}

func (c *Config) validateMachineLimits() error {
	const full = 100

	if min(c.MachineCPUStop, c.MachineSwapStop, c.MachinePressureStop, c.MachineTempStop) <= 0 ||
		max(c.MachineCPUStop, c.MachinePressureStop) > full {
		return fmt.Errorf("%w: machine.machine_cpu_stop %d, machine.machine_swap_stop %d, machine.machine_pressure_stop %d and "+
			"machine.machine_temp_stop %d must be above 0, the cpu and pressure percents at most 100", ErrConfig,
			c.MachineCPUStop, c.MachineSwapStop, c.MachinePressureStop, c.MachineTempStop)
	}

	return nil
}

var (
	errClassRoot    = errors.New("root must be work, repos, transcripts or caches")
	errClassClean   = errors.New("report_only class takes no clean")
	errClassGlob    = errors.New("needs a glob")
	errClassPattern = errors.New("glob is not a valid pattern")
	errClassOwner   = errors.New("needs an owner")
	errClassBudget  = errors.New("budget must be above 0")
	errClassReport  = errors.New("report_only class takes no retention")
	errClassTrim    = errors.New("trim takes no clean or report_only and is at least 2h")
)

func checkDiskClass(d *diskuse.Class) error {
	switch {
	case !slices.Contains([]string{diskuse.RootWork, diskuse.RootRun, diskuse.RootRepos, diskuse.RootTranscripts, diskuse.RootCaches}, d.Root):
		return errClassRoot
	case d.ReportOnly && len(d.Clean) > 0:
		return errClassClean
	case d.Owner == "":
		return errClassOwner
	case d.Budget <= 0:
		return errClassBudget
	}

	return errors.Join(checkGlobs(d.Globs), checkRetention(d), checkTrim(d))
}

// minTrim is Go's own refresh interval of a cache entry's mtime.
const minTrim = 2 * time.Hour

func checkTrim(d *diskuse.Class) error {
	if d.Trim != 0 && (d.Trim < minTrim || d.ReportOnly || len(d.Clean) > 0) {
		return errClassTrim
	}

	return nil
}

func checkGlobs(globs []string) error {
	if len(globs) == 0 {
		return errClassGlob
	}

	for _, g := range globs {
		if _, err := path.Match(g, ""); err != nil {
			return fmt.Errorf("%w: %q", errClassPattern, g)
		}
	}

	return nil
}

func checkRetention(d *diskuse.Class) error {
	if d.ReportOnly && d.Retention != 0 {
		return errClassReport
	}

	return nil
}

// jobOwners are the owners of the jobs rows, by job id.
func (c *Config) jobOwners() map[string]string {
	out := make(map[string]string, len(c.Jobs))

	for id, j := range c.Jobs {
		out[id] = j.Owner
	}

	return out
}

// releaseConfig is what the releases read of c; Release is copied, so it must be compiled first.
func (c *Config) releaseConfig() *release.Config {
	rc := c.Release.Config()
	rc.MRsQuiet = c.Jobs[dispatch.JobMRFlows].Quiet
	rc.RolloutPace = release.Pace{Every: c.Jobs[dispatch.JobRolloutChecks].Every, Quiet: c.Jobs[dispatch.JobRolloutChecks].Quiet}

	return rc
}

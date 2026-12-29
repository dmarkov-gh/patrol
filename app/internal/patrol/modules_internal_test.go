package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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
	pagefeature "patrol/features/page"
	"patrol/features/pins"
	"patrol/features/plugins"
	"patrol/features/prompts"
	remotefeature "patrol/features/remote"
	"patrol/features/repositories"
	reviewsfeature "patrol/features/reviews"
	rolloutsfeature "patrol/features/rollouts"
	"patrol/features/security"
	sessionsfeature "patrol/features/sessions"
	storefeature "patrol/features/store"
	tasksfeature "patrol/features/tasks"
	teamfeature "patrol/features/team"
	"patrol/features/usage"
	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/release"
	"patrol/internal/repocfg"
	"patrol/internal/repotest"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// testRegistry is the core's modules with the outer modules declared, without runs.
func testRegistry(t *testing.T) *features.Registry {
	t.Helper()

	reg, err := Registry(testManifest(), featurelist.Declarations()...)
	if err != nil {
		t.Fatal(err)
	}

	return reg
}

func newTestConfig() *Config { return NewConfig(testManifest(), featurelist.Declarations()...) }

// testSpecs are the specs of every job in start order, the outer modules' included.
func testSpecs() []features.JobSpec { return jobSpecsOf(testManifest(), featurelist.Declarations()) }

// scheduledSpecs are the specs of the jobs that run on a period, in start order.
func scheduledSpecs() []features.JobSpec {
	all := testSpecs()
	out := make([]features.JobSpec, 0, len(all))

	for i := range all {
		if all[i].Scheduled() {
			out = append(out, all[i])
		}
	}

	return out
}

func scheduledIDs() []string {
	specs := scheduledSpecs()
	out := make([]string, 0, len(specs))

	for i := range specs {
		out = append(out, specs[i].ID)
	}

	return out
}

func specOf(id string) (features.JobSpec, bool) {
	i := slices.IndexFunc(testSpecs(), func(s features.JobSpec) bool { return s.ID == id })
	if i < 0 {
		return features.JobSpec{}, false
	}

	return testSpecs()[i], true
}

func loopIDs() []string {
	var out []string

	specs := testSpecs()

	for i := range specs {
		if !specs[i].Scheduled() {
			out = append(out, specs[i].ID)
		}
	}

	return out
}

func networkIDs() []string {
	var out []string

	specs := testSpecs()

	for i := range specs {
		if specs[i].Class == features.JobClassNetwork {
			out = append(out, specs[i].ID)
		}
	}

	return out
}

// pageCmd is the page command name.
func pageCmd(t *testing.T, name string) *features.Command {
	t.Helper()

	for _, c := range testRegistry(t).PageCommands() {
		if c.Name == name {
			return &c
		}
	}

	t.Fatalf("%s is no page command", name)

	return nil
}

// pageLine is the line the page command renders from the JSON args, ok false when it refuses them.
func pageLine(t *testing.T, cmds map[string]features.Command, name, args string) (string, bool) {
	t.Helper()

	c, page := cmds[name]
	if !page {
		return "", false
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &fields); err != nil {
		t.Fatalf("%s args %s: %v", name, args, err)
	}

	line, err := c.Line(fields)

	return line, err == nil
}

func golden(t *testing.T, name string) string {
	t.Helper()

	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestRegistryJobsMatchGolden(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	var b strings.Builder

	for _, j := range testRegistry(t).Jobs() {
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s|refresh=%t stop=%t busy=%t quiet=%t own=%t gated=%t|%s\n", j.ID, j.Class, j.Label, j.Service,
			j.Slot, j.Refresh, j.DuringStop, j.Busy > 0, j.Quiet > 0, j.OwnDeadline, j.Gated, strings.Join(j.Does, "; "))
	}

	if want := golden(t, "jobs.golden"); b.String() != want {
		t.Errorf("the jobs differ from testdata/jobs.golden:\n%s\nwant\n%s", b.String(), want)
	}
}

func TestDefaultJobsMatchGolden(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	jobs := DefaultJobs(testManifest(), featurelist.Declarations()...)

	var b strings.Builder

	for _, id := range slices.Sorted(maps.Keys(jobs)) {
		j := jobs[id]
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%s\n", id, j.Owner, j.Every, j.Timeout, j.Busy, j.Quiet)
	}

	if want := golden(t, "paces.golden"); b.String() != want {
		t.Errorf("the paces differ from testdata/paces.golden:\n%s\nwant\n%s", b.String(), want)
	}
}

func TestPageCommandsMatchGolden(t *testing.T) {
	t.Parallel()

	cmds := testRegistry(t).PageCommands()
	lines := make([]string, 0, len(cmds))

	for _, c := range cmds {
		fields := []string{c.Name}

		for _, a := range c.Args {
			f := a.Name + ":" + string(a.Kind)
			if len(a.Values) > 0 {
				f += "[" + strings.Join(a.Values, "|") + "]"
			}

			if a.Optional {
				f += "?"
			}

			fields = append(fields, f)
		}

		lines = append(lines, strings.Join(fields, " "))
	}

	slices.Sort(lines)

	if got, want := strings.Join(lines, "\n")+"\n", golden(t, "page-commands.golden"); got != want {
		t.Errorf("the page commands differ from testdata/page-commands.golden:\n%s\nwant\n%s", got, want)
	}
}

func TestEveryPageCommandNamesAnEntry(t *testing.T) {
	t.Parallel()

	for _, c := range testRegistry(t).PageCommands() {
		if len(c.Entries) == 0 {
			t.Errorf("%s names no entry point", c.Name)
		}
	}
}

// argSample is a JSON value of a's kind that its shape takes.
func argSample(t *testing.T, a *features.Arg) string {
	t.Helper()

	if len(a.Values) > 0 {
		return strconv.Quote(a.Values[len(a.Values)-1])
	}

	sample, ok := map[features.ArgKind]string{
		features.ArgID: `7`, features.ArgIDs: `[7,8]`, features.ArgItem: `"DEMO-1"`, features.ArgName: `"keeper"`,
		features.ArgTask: `"DEMO-1"`, features.ArgMR: `"https://gitlab.example/g/x/-/merge_requests/7"`, features.ArgFlag: `true`,
		features.ArgPick: `"opus"`, features.ArgSHA: strconv.Quote(strings.Repeat("a", 40)), features.ArgDigest: `"-"`,
		features.ArgVersion: `"v1.2.3"`, features.ArgDurations: `["0m","1h"]`, features.ArgJobs: `["items","keeper/db"]`,
		features.ArgRoute: `"patrol/feature/docker"`, features.ArgURL: `"https://example.com/x"`, features.ArgPath: `"g/svc"`,
		features.ArgPaths: `["g/a","g/b"]`, features.ArgRepo: `"g/svc"`, features.ArgAbsPath: `"/r/g/svc"`, features.ArgBranch: `"fix-x"`,
		features.ArgSlug: `"docker"`, features.ArgWord: `"a,b"`, features.ArgToken: `"x.json"`, features.ArgText: `"why not"`,
		features.ArgLine: `"say hi"`,
	}[a.Kind]
	if !ok {
		t.Fatalf("no sample for kind %s", a.Kind)
	}

	return sample
}

// TestAcceptsRendersRoundTrip: each page command's line from every field set is one its sidebar grammar accepts.
func TestAcceptsRendersRoundTrip(t *testing.T) {
	t.Parallel()

	for _, c := range testRegistry(t).PageCommands() {
		fields := map[string]json.RawMessage{}
		for i := range c.Args {
			fields[c.Args[i].Name] = json.RawMessage(argSample(t, &c.Args[i]))
		}

		line, err := c.Line(fields)
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)

			continue
		}

		if !c.Accepts(line) {
			t.Errorf("%s does not accept its own line %q", c.Name, line)
		}
	}
}

// useOuter has p use the outer modules, with no parts behind them.
func useOuter(p *Patrol) {
	p.Use(busfeature.New(p, busfeature.Config{}).Module())
	p.Use(claudefeature.New(p).Module())
	p.Use(docker.New(p, docker.Config{}).Module())
	p.Use(errorsfeature.New(p, errorsfeature.Config{}).Module())
	p.Use(events.New(p, events.Config{}).Module())
	p.Use(kind.New(p).Module())
	p.Use(machinefeature.New(p, machinefeature.Config{}, machinefeature.Deps{}).Module())
	p.Use(pins.New(p).Module())
	p.Use(plugins.New(p, &plugins.Config{}, plugins.Deps{}).Module())
	p.Use(prompts.New(p, "").Module())
	p.Use(repositories.New(p, repositories.Config{}).Module())
	p.Use(security.New(p, security.Deps{}).Module())
	p.Use(sessionsfeature.New(p, sessionsfeature.Config{}).Module())
	p.Use(storefeature.New(p, &storefeature.Config{}).Module())
	p.Use(usage.New(p, &usage.Config{}, usage.Deps{}).Module())
	useTeam(p)
	useWork(p)
	useLoop(p, "")
}

// useMoved has p use the moved modules over its config and paths; call it before the modules are read.
func useMoved(p *Patrol) {
	p.Use(events.New(p, events.Config{JournalKeep: p.cfg.JournalKeep, ChatterKeep: p.cfg.ChatterKeep}).Module())
	p.Use(busfeature.New(p, busfeature.Config{Work: p.paths.Work, DeliveryKeep: p.cfg.DeliveryKeep,
		DeliveryFailedKeep: p.cfg.DeliveryFailedKeep}).Module())
	p.Use(storefeature.New(p, &storefeature.Config{Paths: p.paths, DBOpen: p.cfg.UI.DBOpen, DiskClasses: p.cfg.DiskClasses,
		MakeKeep: p.cfg.Retention(diskuse.ClassMake), CallKeep: p.cfg.CallKeep}).Module())
	p.Use(errorsfeature.New(p, errorsfeature.Config{}).Module())
	p.Use(repositories.New(p, repositories.Config{}).Module())
	useSessions(p)
	useTeam(p)
	useWork(p)
	useLoop(p, p.cfg.UI.CmuxHooks)
}

// useWork has p use the issues, reviews and tasks modules over its config and paths, and the declarations whose jobs
// the core runs.
func useWork(p *Patrol) {
	cfg, pp := p.reclaimEnv()

	p.Use(netfeature.Declaration())
	p.Use(osfeature.New(p, osfeature.Config{}).Module())
	p.Use(jirafeature.New(p, jirafeature.Config{Tasks: p.tasks, Socket: JiraSocket}).Module())
	p.Use(gitlabModule(p))
	p.Use(rolloutsfeature.New(p, rolloutsfeature.Config{Rollouts: p.rollouts}).Module())
	p.Use(autorebase.New(p, autorebase.Config{Tracker: p.tracker, Tasks: p.tasks,
		Every: cfg.Jobs[dispatch.JobAutoRebase].Every}).Module())

	p.Use(issuesfeature.New(p, issuesfeature.Config{Work: pp.Work, IssueKeep: cfg.IssueKeep}).Module())
	p.Use(reviewsfeature.New(p, reviewsfeature.Config{Work: pp.Work, IssueKeep: cfg.IssueKeep}).Module())
	p.Use(tasksfeature.New(p, tasksfeature.Config{Work: pp.Work, Run: pp.Run, Tasks: p.tasks, Rollouts: p.rollouts,
		RolloutKeep: cfg.Release.Rollout.Keep, MarkKeep: cfg.MarkKeep}).Module())
}

// gitlabModule is the gitlab module over p's config and paths.
func gitlabModule(p *Patrol) features.Module {
	cfg, pp := p.reclaimEnv()
	mrs := cfg.Jobs[dispatch.JobMRFlows]

	return gitlabfeature.New(p, gitlabfeature.Config{Tasks: p.tasks, Every: mrs.Every, Busy: mrs.Busy, Quiet: mrs.Quiet,
		PaintTimeout: cfg.UI.PaintTimeout, CIGrace: cfg.CIGrace, EventKeep: cfg.EventKeep, GoneGrace: cfg.GoneGrace,
		EntriesFile: filepath.Join(pp.Local, repocfg.EntriesFile)}).Module()
}

// teamModule is the team module over p's config and paths, an empty config where it has none.
func teamModule(p *Patrol) features.Module {
	cfg, pp := p.reclaimEnv()

	return teamfeature.New(p, &teamfeature.Config{Work: pp.Work, Run: pp.Run, ItemsTimeout: cfg.Jobs[dispatch.JobItemSteps].Timeout,
		StepLogKeep: cfg.StepLogKeep, JobRunKeep: cfg.JobRunKeep, AreaLogKeep: cfg.Retention(diskuse.ClassAreaLogs),
		AskLogKeep: cfg.Retention(diskuse.ClassAskLogs), ShotKeep: cfg.Retention(diskuse.ClassAreaShots)}).Module()
}

// useTeam has p use the team module over its config and paths.
func useTeam(p *Patrol) { p.Use(teamModule(p)) }

// teamRun is the bound run of the team job id over p's config.
func teamRun(t *testing.T, p *Patrol, id string) func(context.Context) error {
	t.Helper()

	jobs := teamModule(p).Jobs

	for i := range jobs {
		if j := &jobs[i]; j.ID == id {
			return j.Run
		}
	}

	t.Fatalf("the team module has no job %s", id)

	return nil
}

// useSessions has p use the sessions module over its config and paths.
func useSessions(p *Patrol) {
	p.Use(sessionsfeature.New(p, sessionsfeature.Config{Work: p.paths.Work, Run: p.paths.Run, ContextSave: p.cfg.Sessions.ContextSave,
		LaunchKeep: p.cfg.Retention(diskuse.ClassLaunch)}).Module())
}

// useLoop has p use the cmux, page, remote, db and app modules, the cmux one reading the hook log at hooks.
func useLoop(p *Patrol, hooks string) {
	_, pp := p.reclaimEnv()
	cm := cmuxfeature.New(p, cmuxfeature.Config{Hooks: hooks})
	p.Use(cm.Module())
	p.Use(pagefeature.New(p, cm).Module())
	p.Use(remotefeature.New(p, nil, pp.Run).Module())
	p.Use(dbfeature.New(p, nil, DBSocket).Module())
	p.Use(appfeature.New(p).Module())
}

// usedRegistry is the core's modules with the outer modules used by p, their runs and builds set.
func usedRegistry(t *testing.T, p *Patrol) *features.Registry {
	t.Helper()

	useOuter(p)

	reg, err := Registry(testManifest(), p.outer...)
	if err != nil {
		t.Fatal(err)
	}

	return reg
}

// wantModuleRuns fails for a command of names that has no run in reg.
func wantModuleRuns(t *testing.T, reg *features.Registry, names ...string) {
	t.Helper()

	for _, name := range names {
		if c, ok := reg.Command(name); !ok || c.Run == nil {
			t.Errorf("the command %s %+v has no run from its module", name, c)
		}
	}
}

func TestEveryDeclarationHasRun(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}

	for _, m := range featurelist.Declarations() {
		p.Use(m)
	}

	reg := usedRegistry(t, p)
	if err := reg.CheckRuns(); err != nil {
		t.Fatal(err)
	}

	if _, ok := reg.Command(dispatch.CmdQuit); !ok {
		t.Error("quit is declared nowhere")
	}

	if c, ok := reg.Command(docker.CmdPower); !ok || c.Run == nil {
		t.Errorf("the power command %+v has no run from the docker module", c)
	}

	wantModuleRuns(t, reg, "proposal-apply", "proposal-reject", "issue-delete", "review-take",
		remotefeature.CmdLANMake, remotefeature.CmdLANRemove, remotefeature.CmdLANCheck, remotefeature.CmdLANOn,
		remotefeature.CmdLANOff, dispatch.CmdAwakeMode)

	if key, lock := actionKey(dispatch.CmdAwakeMode, "system 1"); key != dispatch.CmdAwakeMode || lock {
		t.Errorf("actionKey(%s) = %q, %v", dispatch.CmdAwakeMode, key, lock)
	}

	if err := testRegistry(t).CheckRuns(); !errors.Is(err, features.ErrModule) {
		t.Errorf("the declarations alone: got %v, want ErrModule", err)
	}
}

func TestOuterLoopsCarryRuns(t *testing.T) {
	t.Parallel()

	reg := usedRegistry(t, &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}})

	outer := []string{"publish", "inbox", "events", "journal", dispatch.JobWeb}

	want := append(slices.Insert(slices.Clone(outer), len(outer)-1, jirafeature.JobRead, "runtime-read",
		"agent-act", "landed-pages"), remotefeature.JobRemote, dbfeature.JobQueries, repositories.JobRepoWatch)
	if got := reg.LoopIDs(); !slices.Equal(got, want) {
		t.Fatalf("loops %v, want %v", got, want)
	}

	for _, id := range outer {
		if j, _ := reg.Job(id); j.Run == nil {
			t.Errorf("the loop %s has no run from its module", id)
		}
	}
}

func TestPatrolErrorMarksAreasSections(t *testing.T) {
	t.Parallel()

	byKey := map[string]features.BoardSection{}
	for _, s := range areaPatrol(t).boardSections() {
		byKey[s.Key] = s
	}

	for _, key := range []string{keyAreas, keyMechanicRun, keyCauses, keyErrors} {
		s := byKey[key]
		if !s.MovedBy("patrol.error") || !s.MovedBy("garage.seen") {
			t.Errorf("the %s section is not moved by a patrol.error or garage.seen event: %v", key, s.Kinds)
		}
	}

	for key, keeper := range map[string]bool{keyCauses: true, keyErrors: true, keyOtherJobs: true, keyAreas: false, keyMechanicRun: false} {
		if got := byKey[key].Keeper; got != keeper {
			t.Errorf("the %s section Keeper = %v, want %v", key, got, keeper)
		}
	}
}

func TestBoardSectionsJobMoveSkipsLeaders(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	p.modOnce.Do(func() { p.mods = testRegistry(t) })

	byKey := map[string]features.BoardSection{}
	for _, s := range p.boardSections() {
		byKey[s.Key] = s
	}

	jobs := []features.Topic{features.TopicJobs}

	for _, key := range []string{"leaders", "tasks", "groups"} {
		s, ok := byKey[key]
		if !ok {
			t.Fatalf("no %s section", key)
		}

		if s.MovedByTopics(jobs) {
			t.Errorf("a jobs move marks %s", key)
		}

		if !s.MovedByTopics(nil) {
			t.Errorf("an update naming no topic leaves %s unmarked", key)
		}
	}

	for _, key := range []string{"jobs", keyOtherJobs, keyCauses, keyErrors} {
		if s, ok := byKey[key]; !ok || !s.MovedByTopics(jobs) {
			t.Errorf("a jobs move leaves %s unmarked (section found: %v)", key, ok)
		}
	}
}

func TestBoardSectionsDeliveriesMREvents(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	p.modOnce.Do(func() { p.mods = testRegistry(t) })

	want := map[string]features.BoardSection{
		"deliveries": {Key: "deliveries", Routes: []string{"patrol"}, Kinds: []string{"say", "say.*"}},
		"mrevents":   {Key: "mrevents", Routes: []string{"patrol", "tasks"}, Kinds: []string{"mr", "autopilot", "follow"}},
	}

	got := map[string]int{}

	for _, s := range p.boardSections() {
		w, ok := want[s.Key]
		if !ok {
			continue
		}

		got[s.Key]++

		if !slices.Equal(s.Routes, w.Routes) || !slices.Equal(s.Kinds, w.Kinds) || s.Keeper {
			t.Errorf("section %+v, want %+v", s, w)
		}
	}

	for key := range want {
		if got[key] != 1 {
			t.Errorf("%s is claimed %d times, want once", key, got[key])
		}
	}
}

func TestBoardSectionsDecks(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	p.modOnce.Do(func() { p.mods = testRegistry(t) })

	var got []features.BoardSection

	for _, s := range p.boardSections() {
		if s.Key == "decks" {
			got = append(got, s)
		}
	}

	if len(got) != 1 {
		t.Fatalf("decks is claimed %d times, want once", len(got))
	}

	routes := []string{"patrol", "issues", "tasks", "reviews"}
	kinds := []string{"item.*", "step.*", "session.*", "say", "say.*"}

	if !slices.Equal(got[0].Routes, routes) || !slices.Equal(got[0].Kinds, kinds) || got[0].Keeper {
		t.Errorf("section %+v, want routes %v, kinds %v, no keeper", got[0], routes, kinds)
	}
}

// markedBy lists the Keeper sections a board update that moved topics marks.
func markedBy(t *testing.T, topics ...features.Topic) []string {
	t.Helper()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	p.modOnce.Do(func() { p.mods = testRegistry(t) })

	var keys []string

	secs := p.boardSections()
	for i := range secs {
		s := &secs[i]
		if s.MovedByTopics(topics) {
			keys = append(keys, s.Key)
		}
	}

	return keys
}

// recordTopics returns the topics of each board update of p from now on.
func recordTopics(p *Patrol) *[][]features.Topic {
	var calls [][]features.Topic

	p.board.OnChange(func(topics ...features.Topic) { calls = append(calls, topics) })

	return &calls
}

func TestUpkeepUnchangedMarksNothing(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	seedMerged(t, p, "DEMO-1")

	calls := recordTopics(p)

	_, err := p.publishTasks(ctx)
	noErr(t, err)

	if len(*calls) != 1 || !slices.Equal((*calls)[0], []features.Topic{features.TopicTasks}) {
		t.Fatalf("the first publish made updates %v, want one of the tasks topic", *calls)
	}

	*calls = nil

	_, err = p.publishTasks(ctx)
	noErr(t, err)

	if len(*calls) != 0 {
		t.Errorf("an unchanged second publish made updates %v", *calls)
	}

	_, err = p.db.ExecContext(ctx, `UPDATE jira_issue SET summary = 'changed' WHERE key = 'DEMO-1'`)
	noErr(t, err)

	_, err = p.publishTasks(ctx)
	noErr(t, err)

	if len(*calls) != 1 || !slices.Equal((*calls)[0], []features.Topic{features.TopicTasks}) {
		t.Fatalf("a changed task made updates %v, want one of the tasks topic", *calls)
	}

	marked := markedBy(t, (*calls)[0]...)
	for _, key := range []string{"leaders", "tasks", "groups"} {
		if !slices.Contains(marked, key) {
			t.Errorf("a changed task leaves %s unmarked (marked %v)", key, marked)
		}
	}
}

func TestUpkeepAskingTaskSkips(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	ctx := t.Context()

	seedMerged(t, p, "DEMO-1")

	_, err := p.tasks.Ask(ctx, "DEMO-1", "Which one?", []tracker.Option{{Key: "a", Label: "A"}})
	noErr(t, err)

	_, err = p.publishTasks(ctx)
	noErr(t, err)

	_, err = p.userMoves(ctx)
	noErr(t, err)

	calls := recordTopics(p)

	_, err = p.publishTasks(ctx)
	noErr(t, err)

	if len(*calls) != 0 {
		t.Errorf("a task with an open question made updates %v on an unchanged publish", *calls)
	}

	p.board.View(func(n *dashboard.Board) {
		if len(n.Tasks) != 1 || !n.Tasks[0].Asks {
			t.Errorf("board tasks %+v, want DEMO-1 still asking", n.Tasks)
		}
	})
}

func TestUnchangedRefreshesSkipUpdate(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	ctx := t.Context()

	held := func(context.Context, time.Time, time.Duration) (features.Held, error) {
		return features.Held{Count: 3, Bytes: 9}, nil
	}

	reg, err := features.NewRegistry(testManifest(), []features.Module{{
		Name:    "repositories",
		Reclaim: []features.Reclaim{{Class: "stub", What: "a stub class", Held: held}},
	}}, nil)
	noErr(t, err)

	p.modOnce.Do(func() { p.mods = reg })

	var releases func(context.Context) error

	jobs := gitlabModule(p).Jobs
	for i := range jobs {
		if jobs[i].ID == dispatch.JobReleaseRows {
			releases = jobs[i].Run
		}
	}

	for _, c := range []struct {
		name   string
		run    func() error
		change func(*dashboard.Board)
	}{
		{"reviews", func() error {
			p.publishReviews(ctx)

			return nil
		}, func(n *dashboard.Board) { n.Reviews = []dashboard.Review{{ID: "1"}} }},
		{"releases", func() error { return releases(ctx) },
			func(n *dashboard.Board) { n.Releases = []release.Release{{Name: "svc"}} }},
		{"holds", func() error { return releases(ctx) },
			func(n *dashboard.Board) { n.Holds = map[string][]string{"DEMO-1": {"svc"}} }},
		{"cleanup", func() error { return p.refreshCleanup(ctx) },
			func(n *dashboard.Board) { n.Cleanup = []web.CleanupClass{{Class: "other"}} }},
	} {
		noErr(t, c.run())

		calls := recordTopics(p)

		noErr(t, c.run())

		if len(*calls) != 0 {
			t.Errorf("an unchanged %s refresh made updates %v", c.name, *calls)
		}

		p.board.Update(c.change)

		*calls = nil

		noErr(t, c.run())

		if len(*calls) != 1 {
			t.Errorf("a changed %s refresh made updates %v, want one", c.name, *calls)
		}
	}
}

func TestTopicsMarkSections(t *testing.T) {
	t.Parallel()

	byTopic := map[features.Topic]struct{ marked, unmarked []string }{
		features.TopicTasks:    {[]string{"leaders", "tasks", "groups"}, []string{"sessions", "chats", "research"}},
		features.TopicSessions: {[]string{"sessions", "chats", "research", "tasks", "groups"}, []string{"leaders"}},
		features.TopicDevkubes: {nil, []string{"leaders", "tasks", "groups", "sessions", "chats", "research"}},
		features.TopicRepos:    {[]string{"repo_facts", "repos"}, []string{"leaders", "tasks", "groups", "sessions", "chats", "research"}},
	}

	for topic, want := range byTopic {
		got := markedBy(t, topic)

		for _, key := range want.marked {
			if !slices.Contains(got, key) {
				t.Errorf("topic %s leaves %s unmarked (marked %v)", topic, key, got)
			}
		}

		for _, key := range want.unmarked {
			if slices.Contains(got, key) {
				t.Errorf("topic %s marks %s", topic, key)
			}
		}
	}

	if got := markedBy(t); !slices.Contains(got, "leaders") || !slices.Contains(got, "chats") {
		t.Errorf("an update naming no topic marks only %v", got)
	}
}

func TestModuleHooks(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	started, switched := 0, 0
	refused := errors.New("refused")
	m := osfeature.New(p, osfeature.Config{}).Module()
	m.Start = func(context.Context) { started++ }
	m.Switched = func(context.Context) error {
		switched++

		return refused
	}
	p.Use(m)
	p.cfg.Features = map[string]Feature{m.Name: {}}

	p.startModules(t.Context())

	if err := p.Switch(t.Context(), "off "+m.Name); !errors.Is(err, refused) {
		t.Errorf("switch: %v, want the hook's error", err)
	}

	p.beginChecks(t.Context())

	if started != 1 || switched != 2 {
		t.Errorf("%d starts, want 1; %d switches, want 2", started, switched)
	}

	p.board.View(func(n *dashboard.Board) {
		if _, ok := n.Problems[m.Name]; !ok {
			t.Errorf("problems %v, want one under %s", n.Problems, m.Name)
		}
	})
}

func TestCoreDeclaresNoMovedFeature(t *testing.T) {
	t.Parallel()

	reg, err := Registry(testManifest())
	if err != nil {
		t.Fatal(err)
	}

	for _, m := range reg.Modules() {
		if slices.Contains([]string{"store", "errors", "events", "bus", "cmux", "page", "app", "sessions", "team", "issues", "reviews",
			"net", "os", "jira", "gitlab", "rollouts"}, m.Name) {
			t.Errorf("the core declares %s", m.Name)
		}
	}

	if _, ok := reg.Class(gitlabfeature.ClassMREvents); ok {
		t.Errorf("the core declares the class %s", gitlabfeature.ClassMREvents)
	}

	for _, id := range []string{dispatch.JobAwake, dispatch.JobJiraTasks, jirafeature.JobRead,
		dispatch.JobMRFlows, dispatch.JobReleaseRows, dispatch.JobRolloutChecks, dispatch.JobDeployedRefs, "journal-prune", "bus", "bus-prune", "store-prune", "backup", "disk",
		"publish", "inbox", "journal", dispatch.JobWorkspacesDock, "turns",
		"layout", "events", dispatch.JobWeb, dispatch.JobSessionUpkeep, "context",
		"session-prune", dispatch.JobItemSteps, "team-prune", "rule-cites", dispatch.JobAreas} {
		if _, ok := reg.Job(id); ok {
			t.Errorf("the core declares the job %s", id)
		}
	}

	for _, name := range []string{dispatch.CmdDB, dispatch.CmdDismiss, dispatch.CmdCauseSeen, dispatch.CmdError, dispatch.CmdBridge,
		dispatch.CmdShow, dispatch.CmdBrowse, dispatch.CmdRefresh, dispatch.CmdQuit, dispatch.CmdLog, dispatch.CmdFocus,
		dispatch.CmdPark, dispatch.CmdResume, "delete", dispatch.CmdChat, sessionsfeature.CmdStop,
		dispatch.CmdAreaAsk, dispatch.CmdAreaClear, dispatch.CmdAreaDeep, dispatch.CmdAgentChat, dispatch.CmdAgentSketch,
		dispatch.CmdIntake, teamfeature.CmdItemResume, teamfeature.CmdItemAccept, teamfeature.CmdItemStart, teamfeature.CmdItemStop, teamfeature.CmdItemAuto} {
		if _, ok := reg.Command(name); ok {
			t.Errorf("the core declares the command %s", name)
		}
	}
}

// dashboardKeys are the JSON keys of the board's own fields.
func dashboardKeys() map[string]bool {
	keys := map[string]bool{}

	for field := range reflect.TypeFor[web.Dashboard]().Fields() {
		if key, _, _ := strings.Cut(field.Tag.Get("json"), ","); key != "" && key != "-" {
			keys[key] = true
		}
	}

	return keys
}

// sectionClaims are how many sections claim each key, the core's and the used modules', and which keys a section builds.
func sectionClaims(t *testing.T) (claimed map[string]int, built map[string]bool) {
	t.Helper()

	claimed, built = map[string]int{}, map[string]bool{}

	secs := slices.Concat(web.CoreSections(), usedRegistry(t, &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}).Sections())
	for i := range secs {
		claimed[secs[i].Key]++

		built[secs[i].Key] = secs[i].Build != nil
	}

	return claimed, built
}

func TestEveryBoardKeyHasOneSection(t *testing.T) {
	t.Parallel()

	claimed, built := sectionClaims(t)
	keys := dashboardKeys()

	for key := range keys {
		if claimed[key] != 1 || built[key] {
			t.Errorf("board key %q has %d sections, built %v, want one without a build", key, claimed[key], built[key])
		}
	}

	for key, n := range claimed {
		if n != 1 || !keys[key] && !built[key] {
			t.Errorf("section %q has %d claims and names no board key or build", key, n)
		}
	}

	secs := usedRegistry(t, &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}).Sections()
	for i := range secs {
		if secs[i].Build != nil && secs[i].View == nil {
			t.Errorf("section %q builds its value and declares no View", secs[i].Key)
		}
	}
}

func TestSectionsSayWhatMovesThem(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	p.modOnce.Do(func() { p.mods = testRegistry(t) })

	secs := p.boardSections()
	if len(secs) == 0 {
		t.Fatal("no sections")
	}

	for i := range secs {
		if s := &secs[i]; len(s.Kinds) == 0 && !s.Keeper && s.Stamp == nil {
			t.Errorf("section %q names no kinds, no keeper move and no stamp", s.Key)
		}
	}
}

func TestDockerKeysAreBuiltNotHeld(t *testing.T) {
	t.Parallel()

	_, built := sectionClaims(t)
	keys := dashboardKeys()

	for _, key := range []string{docker.KeyPower, docker.KeyUsage, docker.KeyDisk} {
		if keys[key] || !built[key] {
			t.Errorf("docker key %q is held by the board %v or has no build %v", key, keys[key], built[key])
		}
	}
}

// pageRig is a patrol whose page command runs a stub that notes its arguments.
func pageRig(t *testing.T) (p *Patrol, ran *[]string) {
	t.Helper()

	p, ran = &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, board: dashboard.NewKeeper("", testManifest(), testSpecs())}, new([]string)
	useOuter(p)

	stubbed := false

	for i := range p.outer {
		cmds := slices.Clone(p.outer[i].Commands)

		for k := range cmds {
			if cmds[k].Name == dispatch.CmdPage {
				cmds[k].Run = func(_ context.Context, arg string) (bool, error) {
					*ran = append(*ran, arg)

					return false, nil
				}
				p.outer[i].Commands, stubbed = cmds, true
			}
		}
	}

	if !stubbed {
		t.Fatalf("no used module has the command %s", dispatch.CmdPage)
	}

	return p, ran
}

func TestCommandDispatchesToModule(t *testing.T) {
	t.Parallel()

	p, ran := pageRig(t)
	ctx := t.Context()

	if _, err := p.command(ctx, dispatch.CmdPage, "tasks"); err != nil || !slices.Equal(*ran, []string{"tasks"}) {
		t.Errorf("page ran %q: %v", *ran, err)
	}

	p.stopping.Store(true)

	if _, err := p.command(ctx, dispatch.CmdPage, "tasks"); !errors.Is(err, ErrStopping) || len(*ran) != 1 {
		t.Errorf("a command while stopping: %v, ran %q", err, *ran)
	}
}

func TestUnknownCommandSaysUsage(t *testing.T) {
	t.Parallel()

	p, ran := pageRig(t)

	if exit, err := p.command(t.Context(), "no-such-command", "x"); exit || err != nil || len(*ran) != 0 {
		t.Errorf("an unknown command: exit %v, %v, page ran %q", exit, err, *ran)
	}

	if said := p.board.LastSaid(); !strings.Contains(said, "unknown command") || !strings.Contains(said, usageLine[:20]) {
		t.Errorf("an unknown command said %q", said)
	}
}

func TestOpenCommandArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "open")

	for arg, ok := range map[string]bool{
		"https://gitlab.example/x/-/merge_requests/1": true,
		"file:///etc/passwd":                          false,
		"javascript:alert(1)":                         false,
		"https://a b":                                 false,
		"https://":                                    false,
	} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestLogPageCommandTakesNoArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "log")

	for arg, ok := range map[string]bool{"": true, "x": false, " ": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestIssueDeleteArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "issue-delete")

	for arg, ok := range map[string]bool{"12": true, "": false, "1 2": false, "all": false, "-1": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestRepoAnalyzeArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "repo-analyze")

	for arg, ok := range map[string]bool{"group/svc": true, "patrol": true, "a.b/c_d-e": true, "": false, "a b": false,
		"..": false, "a/../b": false, "/a": false, "a/": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestPageCommandsRepoSync(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "repo-sync")

	for arg, ok := range map[string]bool{"/r/grp/svc": true, "/r/grp/svc/.claude/worktrees/x": true, "": false, "r/grp": false,
		"/r/with space": false, "/": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestPageCommandsRefresh(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "refresh")

	for arg, ok := range map[string]bool{"": true, "items": true, "team-prune": true, "store/db-integrity": true,
		"docker-disk items": true, "Team": false, "a//b": false, "/x": false, "x;y": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("refresh %q: want %v", arg, ok)
		}
	}
}

func TestRolloutPickPageCommands(t *testing.T) {
	t.Parallel()

	run, skip := pageCmd(t, "rollout-run"), pageCmd(t, "rollout-skip")

	for arg, ok := range map[string]bool{"5 0m 30m": true, "5 4h": true, "12 0m 30m 1h 24h": true, "5": false, "5 ": false,
		"5 soon": false, "5 30": false, "5 0m;ls": false, "x 0m": false, "": false} {
		if run.Accepts(arg) != ok {
			t.Errorf("rollout-run %q: want %v", arg, ok)
		}
	}

	for arg, ok := range map[string]bool{"5": true, "5 0m": false, "": false, "x": false} {
		if skip.Accepts(arg) != ok {
			t.Errorf("rollout-skip %q: want %v", arg, ok)
		}
	}
}

func TestSeenArgs(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"review-seen", "cause-seen"} {
		re := pageCmd(t, name)

		for arg, ok := range map[string]bool{"7": true, "7 8": true, "": false, "x": false, "7 ": false, "7 x": false} {
			if re.Accepts(arg) != ok {
				t.Errorf("%s %q: want %v", name, arg, ok)
			}
		}
	}
}

func TestPartSkipArgument(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "part-skip")

	for arg, ok := range map[string]bool{
		"5 review -- not needed": true, "5 make -- x": true, "5 ci -- x": true, "5 team-review -- x y": true,
		"5 test -- x": true, "5 rollout -- why": true, "5 rollout": false, "5 rollout -- ": false, "5 rollout --": false, "5 code -- why": false,
		"5 ship -- why": false, "5 design -- why": false, "5 draft -- why": false, "x rollout -- why": false,
		"5 rollout -- a\nb": false, "5 rollout -- a\x7f": false, "": false,
	} {
		if re.Accepts(arg) != ok {
			t.Errorf("part-skip %q: want %v", arg, ok)
		}
	}

	for _, step := range tracker.PartSkipSteps() {
		if !re.Accepts("5 " + step + " -- why") {
			t.Errorf("part-skip step %q rejected", step)
		}
	}
}

func TestPanelArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "panel")

	for arg, ok := range map[string]bool{"dock": true, "hide": true, "planner": false, "": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestPageArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "page")

	for arg, ok := range map[string]bool{"tasks": true, "task/DEMO-7": true, "": true, "a b": false, "tasks#x": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestKitArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "kit")

	for arg, ok := range map[string]bool{
		"patrol/feature/page/ui-kit": true, "patrol/feature/page/ui-kit/components/rows": true,
		"patrol/feature/page/ui-kit/a b": false, "patrol/feature/page/ui-kit?x": false,
	} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestResearchDeleteArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "research-delete")

	for arg, ok := range map[string]bool{"mimic-stub-form": true, "x1": true, "../x": false, "A B": false, "": false, "-x": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

func TestResultChatArg(t *testing.T) {
	t.Parallel()

	re := pageCmd(t, "result-chat")

	for arg, ok := range map[string]bool{"queue-lag research": true, "8 rollout session=new": true, "area:keeper:12 deep": true,
		"queue-lag epic": false, "queue-lag": false, "8 rollout session=old": false} {
		if re.Accepts(arg) != ok {
			t.Errorf("%q: want %v", arg, ok)
		}
	}
}

// TestPageCommandArguments: the page's commands accept and refuse these arguments, and the commands the page may not post
// are no page commands.
func TestPageCommandArguments(t *testing.T) {
	t.Parallel()

	mr, sha := `"https://gitlab.example/g/pictures/-/merge_requests/7"`, `"`+strings.Repeat("a", 40)+`"`
	pages := map[string]features.Command{}

	for _, c := range testRegistry(t).PageCommands() {
		pages[c.Name] = c
	}

	for _, tc := range []struct {
		cmd, args, line string // line "": refused
	}{
		{"intake", `{"leader":"steward","state":"on"}`, "steward on"}, {"intake", `{"leader":"foreman","state":"off"}`, "foreman off"},
		{"intake", `{"leader":"steward","state":"resume"}`, ""}, {"intake", `{"leader":"lead","state":"on"}`, ""},
		{"power", `{"action":"on","feature":"docker"}`, "on docker"}, {"power", `{"action":"stop","feature":"kind"}`, "stop kind"},
		{"power", `{"action":"start"}`, ""}, {"power", `{"feature":"docker"}`, ""},
		{"power", `{"action":"restart","feature":"docker"}`, ""}, {"power", `{"action":"stop","feature":"Docker"}`, ""},
		{"standby", `{}`, ""},
		{"area-clear", `{"name":"keeper"}`, "keeper"}, {"area-clear", `{}`, ""}, {"area-clear", `{"name":"keeper x"}`, ""},
		{"area-clear", `{"name":"../x"}`, ""}, {"area-clear", `{"name":"1;2"}`, ""}, {"area-clear", `{"name":"keeper","x":1}`, ""},
		{"area-deep", `{"name":"keeper"}`, "keeper"}, {"area-deep", `{"name":7}`, ""},
		{"area-ask", `{"id":3,"answer":"done"}`, "3 done"}, {"area-ask", `{"id":3,"answer":"reply","text":"not now"}`, "3 reply -- not now"},
		{"area-ask", `{"id":3,"answer":"reply","text":" "}`, "3 reply"}, {"area-ask", `{"id":3}`, ""},
		{"area-ask", `{"id":"x","answer":"done"}`, ""}, {"area-ask", `{"id":3,"answer":"maybe"}`, ""},
		{"area-ask", `{"id":3,"answer":"reply","text":"a\nb"}`, ""}, {"area-ask", `{"id":-3,"answer":"done"}`, ""},
		{"area-ask", `{"id":3,"answer":"reply","text":"` + strings.Repeat("a", 8001) + `"}`, ""},
		{"design-approve", `{"task":"DEMO-1"}`, "DEMO-1"}, {"design-approve", `{"task":"x y"}`, ""},
		{"design-approve", `{"task":"DEMO-1","hash":"` + strings.Repeat("0a", 32) + `"}`, "DEMO-1 " + strings.Repeat("0a", 32)},
		{"design-approve", `{"task":"DEMO-1","hash":"latest"}`, ""},
		{"request-start", `{"id":3}`, "3"}, {"request-decline", `{"id":3,"text":"not now"}`, "3 -- not now"},
		{"card", `{"task":"NOTASK-x-1"}`, "NOTASK-x-1"},
		{"merge", `{"mr":` + mr + `,"sha":` + sha + `,"minor":true}`, mr[1:len(mr)-1] + " " + sha[1:41] + " minor"},
		{"merge", `{"mr":` + mr + `,"sha":` + sha + `,"minor":false}`, mr[1:len(mr)-1] + " " + sha[1:41]},
		{"merge", `{"mr":` + mr + `,"sha":` + sha + `,"tag":"v1.2.3"}`, mr[1:len(mr)-1] + " " + sha[1:41] + " v1.2.3"},
		{"tag", `{"mr":` + mr + `,"tag":"v1.3.0"}`, mr[1:len(mr)-1] + " v1.3.0"},
		{"merge", `{"mr":"DEMO-1","sha":` + sha + `}`, ""}, {"merge", `{"mr":` + mr + `,"minor":"yes","sha":` + sha + `}`, ""},
		{"prod", `{"mr":` + mr + `,"version":"v1.2.3"}`, mr[1:len(mr)-1] + " v1.2.3"}, {"prod", `{"mr":` + mr + `,"version":"latest"}`, ""},
		{"untrack", `{"mr":` + mr + `}`, mr[1 : len(mr)-1]}, {"untrack", `{"mr":` + mr + `,"minor":true}`, ""},
		{"delete", `{"name":"chat-0102-1504"}`, "chat-0102-1504"}, {"forget", `{"name":"chat-0102-1504"}`, ""},
		{"stop", `{}`, ""}, {"stop", `{"task":"DEMO-1"}`, "DEMO-1"}, {"quit", `{}`, ""}, {"copy", `{}`, ""}, {"review-post", `{"id":1}`, ""},
		{"start", `{"task":"DEMO-1; rm"}`, ""}, {"start", `{"task":"DEMO-1","text":"a\nb"}`, ""}, {"start", `{}`, ""},
		{"start", `{"task":"DEMO-1","text":"go"}`, "DEMO-1 -- go"},
		{"rollout-run", `{"id":5,"durations":["0m","30m"]}`, "5 0m 30m"}, {"rollout-run", `{"id":5,"durations":["soon"]}`, ""},
		{"review-seen", `{"ids":[7,8]}`, "7 8"}, {"review-seen", `{"ids":"7 8"}`, ""},
		{"task-chat", `{"task":"DEMO-1","model":"opus","browser":"cmux"}`, "DEMO-1 model=opus browser=cmux"},
		{"task-chat", `{"task":"DEMO-1","browser":"safari"}`, ""},
		{"agent-chat", `{"name":"keeper","effort":"high","session":"new","text":"hi"}`, "keeper effort=high session=new -- hi"},
		{"chat", `{"model":"opus","text":"a\nb"}`, "model=opus a\nb"},
		{"worktree-chat", `{"branch":"fix-x","browser":"none"}`, "fix-x browser=none"},
		{"repos-chat", `{"repos":["g/a","g/b"],"branch":"x","effort":"low"}`, "g/a,g/b x effort=low"},
		{"item-start", `{"item":"DEMO-1"}`, "DEMO-1"}, {"item-start", `{"item":12}`, "12"}, {"item-start", `{"item":"x"}`, ""},
	} {
		if line, ok := pageLine(t, pages, tc.cmd, tc.args); ok != (tc.line != "") || line != tc.line {
			t.Errorf("%s %s rendered %q (ok %v), want %q", tc.cmd, tc.args, line, ok, tc.line)
		}
	}
}

func TestJobLabelsAreUnique(t *testing.T) {
	t.Parallel()

	labels := map[string]bool{}

	for _, spec := range testSpecs() {
		if labels[spec.Label] {
			t.Errorf("label %q is shared by two jobs", spec.Label)
		}

		labels[spec.Label] = true
	}
}

func TestJobsHaveNoLooseEnds(t *testing.T) {
	t.Parallel()

	for _, spec := range testSpecs() {
		if spec.Label == "" || spec.Class == "" {
			t.Errorf("job %+v lacks a label or class", spec)
		}
	}
}

func TestJobsNameFeatureAndKeepLoopsLast(t *testing.T) {
	t.Parallel()

	for i, spec := range testSpecs() {
		if testManifest().OwnerOfJob(spec.ID) == "" {
			t.Errorf("job %q lacks a feature", spec.ID)
		}

		if spec.Scheduled() != (i < len(scheduledIDs())) {
			t.Errorf("job %q breaks the scheduled prefix of the start order", spec.ID)
		}
	}
}

func TestJobDoesFitsTheMeta(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	for _, spec := range testSpecs() {
		if len(spec.Does) < 2 {
			t.Errorf("job %q has %d does fragments; a meta line needs at least two", spec.ID, len(spec.Does))
		}

		for _, d := range spec.Does {
			if n := utf8.RuneCountInString(d); n == 0 || n > 32 {
				t.Errorf("job %q fragment %q is %d characters; at most 32", spec.ID, d, n)
			}
		}
	}
}

func TestEverySectionNamesItsRoutes(t *testing.T) {
	t.Parallel()

	for _, s := range testRegistry(t).Sections() {
		if len(s.Routes) == 0 {
			t.Errorf("board key %q names no route", s.Key)
		}

		// The Instructions address streams the patrol route alone.
		if slices.Contains(s.Routes, "instructions") && !slices.Contains(s.Routes, "patrol") {
			t.Errorf("board key %q reaches instructions but not patrol, whose stream the Instructions page reads", s.Key)
		}
	}
}

// reclaimEnv is the config and paths the classes read at registration; a patrol without them keeps zero ones.
func (p *Patrol) reclaimEnv() (*Config, *paths.Paths) {
	cfg, pp := p.cfg, p.paths
	if cfg == nil {
		cfg = &Config{Tuning: *DefaultTuning()}
	}

	if pp == nil {
		pp = &paths.Paths{}
	}

	return cfg, pp
}

// jobSpecs are the specs of every job the registry without outer modules declares, for the board.
func jobSpecs() []features.JobSpec { return jobSpecsOf(testManifest(), nil) }

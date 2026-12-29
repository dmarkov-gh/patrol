package patrol

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/area"
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/featurelist"
	"patrol/internal/issueflow"
	"patrol/internal/localfeatures"
	"patrol/internal/queue"
	"patrol/internal/repotest"
	"patrol/internal/tracker"
)

func TestDeclaredChecksMatchBuiltin(t *testing.T) {
	t.Parallel()

	want := map[string]checks.Check{
		"unlocked": {Type: "cmd", Run: []string{"scripts/unlocked"}, Every: time.Minute, Timeout: 5 * time.Second},
		"internet": {Type: "tcp", Target: "api.anthropic.com:443", Every: 30 * time.Second, FailAfter: 3, PassAfter: 2},
		"claude":   {Type: "cmd", Run: []string{"claude", "--version"}, Every: 5 * time.Minute},
		"failing":  {Type: "jobs", FailAfter: 3, Hold: time.Minute, HoldMax: 15 * time.Minute},
	}
	got := *DefaultChecks(testManifest())

	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("check %s missing", name)

			continue
		}

		g.Name, g.OnFail, g.Attempts, g.Before = "", "", 0, nil

		if w.Timeout == 0 {
			w.Timeout = g.Timeout
		}

		for _, n := range []*int{&w.FailAfter, &w.PassAfter} {
			*n = max(*n, 1)
		}

		if !reflect.DeepEqual(g, w) {
			t.Errorf("check %s = %+v, want %+v", name, g, w)
		}
	}

	for _, name := range []string{"docker", "plugins", "disk-free"} {
		if _, ok := got[name]; !ok {
			t.Errorf("tuning.yml check %s missing", name)
		}
	}
}

func TestDeclaredCheckNamedInTuningPanics(t *testing.T) {
	t.Parallel()

	defer func() {
		if recover() == nil {
			t.Error("a check declared in Go and in tuning.yml did not panic")
		}
	}()

	withDeclared(checks.Config{"docker": {}}, checks.Config{"docker": {}})
}

func read(t *testing.T, data string) (*Config, error) {
	t.Helper()

	return ReadConfig(&config.YAML{Strict: true, Data: []byte(data)}, testManifest(), featurelist.Declarations()...)
}

func TestReadConfigProfileNeeds(t *testing.T) {
	t.Parallel()

	if _, err := read(t, "issues: {needs: [claude/patrol]}\n"); err != nil {
		t.Errorf("a known profile: %v", err)
	}

	c, err := read(t, "issues: {needs: [claude/nope]}\n")
	if err != nil {
		t.Fatalf("an unknown profile: %v", err)
	}

	if s := featureStates(c.Features, nil, nil, nil, nil)["issues"]; s.Live || s.Holder != "config: unknown need claude/nope" {
		t.Errorf("issues %+v, want held by the unknown need", s)
	}
}

func TestBuiltinAreas(t *testing.T) {
	t.Parallel()

	want := []string{"steward", "foreman", "inspector", "designer", "renovator", "mechanic", "guard", "keeper",
		"curator", "treasurer", "scribe", "supervisor"}
	if got := BuiltinAreas(testManifest()).Agents(); !slices.Equal(got, want) {
		t.Errorf("areas %v, want %v", got, want)
	}

	for _, x := range BuiltinAreas(testManifest()) {
		if x.Name == "" || x.Critter.Kind == "" {
			t.Errorf("area %s has no nick or kind", x.Agent)
		}
	}

	if x, _ := BuiltinAreas(testManifest()).Get("guard"); x.Critter.Name != "security" || x.Deep != 168*time.Hour ||
		x.DeepJobID() != "security/deep" || len(x.JobIDs()) != 3 {
		t.Errorf("guard: %+v", x)
	}
}

// A feature's jobs and deep pass go to the agent that is its Expert: swapping the Expert moves them.
func TestFeatureJobsFollowExpert(t *testing.T) {
	t.Parallel()

	set := testManifest().Builtin()
	f := set["security"]
	f.Expert = "curator"
	set["security"] = f

	if _, err := area.Builtin().WithFeatures(set); err == nil {
		t.Fatal("two deep passes of one agent passed")
	}

	f.Deep = 0
	set["security"] = f

	areas, err := area.Builtin().WithFeatures(set)
	if err != nil {
		t.Fatal(err)
	}

	guard, _ := areas.Get("guard")
	curator, _ := areas.Get("curator")

	if len(guard.Jobs) != 0 || guard.Deep != 0 || !slices.Contains(curator.JobIDs(), "security/security") {
		t.Errorf("guard %+v curator %+v, want the security jobs with curator", guard, curator)
	}
}

func TestAreasOverride(t *testing.T) {
	t.Parallel()

	c, err := read(t, "team: {agents: {guard: {deep: 2h, subscriptions: false}}}\n")
	if err != nil {
		t.Fatal(err)
	}

	if x, _ := c.Areas.Get("guard"); x.Deep != 2*time.Hour || !x.NoSubscriptions {
		t.Errorf("guard override not applied: %+v", x)
	}

	if _, err = read(t, "team: {agents: {nobody: {deep: 2h}}}\n"); err == nil {
		t.Error("an unknown agent passed")
	}
}

func TestTuning(t *testing.T) {
	t.Parallel()

	c, err := read(t, "team: {area_parallel: 2}\njira: {jobs: {jira: {every: 1h}}}\nissues: {parallel: 3}\n")
	if err != nil {
		t.Fatal(err)
	}

	if c.AreaParallel != 2 || c.Issues.Slots() != 3 || c.Leaders.Foreman.Slots != 4 ||
		c.Jobs[dispatch.JobJiraTasks].Every != time.Hour || c.Jobs[dispatch.JobJiraTasks].Timeout != 90*time.Second ||
		c.Jobs[dispatch.JobMRFlows].Busy != time.Minute {
		t.Errorf("tuned %+v", c.Tuning)
	}
}

func TestTuningReliabilityWaits(t *testing.T) {
	t.Parallel()

	def, err := read(t, "")
	if err != nil {
		t.Fatal(err)
	}

	set, err := read(t, "security: {probe_timeout: 4s, repl_timeout: 21s}\nissues: {preview_life: 16m, preview_ready_wait: 22s}\n"+
		"app: {tick_stale_after: 31s, checks_timeout: 23s}\n")
	if err != nil {
		t.Fatal(err)
	}

	s, m := time.Second, time.Minute

	for name, c := range map[string]struct{ got, want [6]time.Duration }{
		"defaults": {waits(def), [6]time.Duration{3 * s, 20 * s, 15 * m, 20 * s, 30 * s, 20 * s}},
		"set":      {waits(set), [6]time.Duration{4 * s, 21 * s, 16 * m, 22 * s, 31 * s, 23 * s}},
	} {
		if c.got != c.want {
			t.Errorf("%s: %v, want %v", name, c.got, c.want)
		}
	}
}

func waits(c *Config) [6]time.Duration {
	return [6]time.Duration{c.ProbeTimeout, c.ReplTimeout, c.PreviewLife, c.PreviewReadyWait, c.TickStaleAfter, c.ChecksTimeout}
}

func TestFeatureOverride(t *testing.T) {
	t.Parallel()

	c, err := read(t, "work-net: {needs: [os], live: [internet, unlocked]}\n")
	if err != nil {
		t.Fatal(err)
	}

	built := DefaultFeatures(testManifest())

	got := c.Features["work-net"]
	if !slices.Equal(got.Needs, []string{"net", "os"}) || !slices.Equal(got.Live, []string{"work-net", "failing", "internet", "unlocked"}) {
		t.Errorf("work-net %+v, want the site's needs and live added to the built-in", got)
	}

	if got.What != built["work-net"].What || !slices.Equal(got.Checks, built["work-net"].Checks) {
		t.Errorf("work-net %+v, want the built-in what and checks", got)
	}

	for _, name := range testManifest().Names() {
		if got, want := c.Features[name], built[name]; name != "work-net" && !featuresEqual(&got, &want) {
			t.Errorf("%s changed: %+v, want %+v", name, got, want)
		}
	}
}

func TestSiteRowLiveOnlyKeepsBuiltin(t *testing.T) {
	t.Parallel()

	c, err := read(t, "kind: {live: [internet]}\n")
	if err != nil {
		t.Fatal(err)
	}

	got, want := c.Features["kind"], DefaultFeatures(testManifest())["kind"]

	if !slices.Equal(got.Live, []string{"internet"}) || got.What != want.What || !slices.Equal(got.Needs, want.Needs) ||
		!slices.Equal(got.Ready, want.Ready) || got.Power == nil || !reflect.DeepEqual(got.Power, want.Power) {
		t.Errorf("kind %+v, want live [internet] over the built-in %+v", got, want)
	}
}

func TestSiteRowAddsFeature(t *testing.T) {
	t.Parallel()

	c, err := read(t, "extra: {enable: false, what: mine, live: [internet]}\n")
	if err != nil {
		t.Fatal(err)
	}

	want := Feature{What: "mine", Live: []string{"internet"}}
	if got := c.Features["extra"]; !reflect.DeepEqual(got, want) {
		t.Errorf("extra %+v, want %+v", got, want)
	}

	if len(c.Features) != len(DefaultFeatures(testManifest()))+1 {
		t.Errorf("%d features, want the built-in ones and extra", len(c.Features))
	}
}

func TestFeaturelessChecks(t *testing.T) {
	t.Parallel()

	const (
		tcp  = "app: {checks: {a: {type: tcp, target: 'h:22', every: 1m}}}\n"
		site = "app: {checks: {work-net: {type: tcp, target: 'h:443', every: 30s}, " +
			"kind: {type: cmd, run: [kubectl, get, nodes], every: 1m}}}\n"
	)

	for name, c := range map[string]struct{ data, want string }{
		"periodic site check no feature names": {tcp, "checks.a"},
		"usage check without every":            {"app: {checks: {usage-x: {type: usage, profile: x}}}\n", "checks.usage-x"},
		"work-net and kind of the site":        {site, ""},
		"before only":                          {"app: {checks: {a: {type: tcp, target: 'h:22', before: [poll]}}}\n", ""},
		"a features row names it":              {"tasks: {ready: [a]}\n" + tcp, ""},
	} {
		_, err := read(t, c.data)

		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case c.want != "" && (!errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want an ErrConfig naming %q", name, err, c.want)
		}
	}
}

func TestMergeDoesNotAliasBuiltin(t *testing.T) {
	t.Parallel()

	c, err := read(t, "kind: {live: [internet]}\ntasks: {live: [internet]}\nwork-net: {live: [internet]}\n")
	if err != nil {
		t.Fatal(err)
	}

	c.Features["tasks"].Needs[0] = "changed"
	c.Features["work-net"].Live[0] = "changed"
	c.Features["kind"].Power.Idle = 9 * time.Minute

	built := DefaultFeatures(testManifest())

	if built["tasks"].Needs[0] != "claude" || built["work-net"].Live[0] != "work-net" || built["kind"].Power.Idle == 9*time.Minute {
		t.Errorf("the built-in features changed: %+v", built)
	}
}

func TestFeatureSettingsAreTuningKeys(t *testing.T) {
	t.Parallel()

	c := NewConfig(testManifest())

	if err := c.Validate(); err != nil {
		t.Fatalf("the built-in features: %v", err)
	}

	f := c.Features["issues"]
	f.Settings = []string{"issue_keep", "nothing"}
	c.Features["issues"] = f

	if err := c.Validate(); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), `"nothing"`) {
		t.Errorf("a setting that is no tuning key: %v", err)
	}
}

func featuresEqual(a, b *Feature) bool {
	return a.What == b.What && slices.Equal(a.Needs, b.Needs) && slices.Equal(a.Live, b.Live) && slices.Equal(a.Ready, b.Ready)
}

func TestBuiltinFeaturesHaveWhat(t *testing.T) {
	t.Parallel()

	for name, f := range DefaultFeatures(testManifest()) {
		if f.What == "" {
			t.Errorf("feature %s has no what", name)
		}
	}
}

func TestReadConfigKeepsBuiltinWhat(t *testing.T) {
	t.Parallel()

	c, err := read(t, "kind: {ready: [kind]}\ndocker: {what: mine, ready: [docker]}\n")
	if err != nil {
		t.Fatal(err)
	}

	built := DefaultFeatures(testManifest())

	if got := c.Features["kind"].What; got == "" || got != built["kind"].What {
		t.Errorf("kind what %q, want the built-in %q", got, built["kind"].What)
	}

	if got := c.Features["docker"].What; got != "mine" {
		t.Errorf("docker what %q, want the config's", got)
	}
}

func TestJobOverride(t *testing.T) {
	t.Parallel()

	c, err := read(t, "jira: {jobs: {jira: {every: 1h}}}\ngitlab: {jobs: {mrs: {busy: 30s}}}\n")
	if err != nil {
		t.Fatal(err)
	}

	built := DefaultJobs(testManifest(), featurelist.Declarations()...)

	if got, def := c.Jobs[dispatch.JobJiraTasks], built[dispatch.JobJiraTasks]; got.Every != time.Hour || got.Timeout != def.Timeout ||
		got.Owner != "patrol" {
		t.Errorf("jira %+v, want every 1h over the built-in timeout and owner %+v", got, def)
	}

	if got, def := c.Jobs[dispatch.JobMRFlows], built[dispatch.JobMRFlows]; got.Busy != 30*time.Second || got.Quiet != def.Quiet ||
		got.Every != def.Every {
		t.Errorf("mrs %+v, want busy 30s over %+v", got, def)
	}

	if got := c.Jobs[dispatch.JobWeb]; got != (JobConfig{Owner: "patrol"}) {
		t.Errorf("the web loop %+v, want an owner and no pace", got)
	}
}

func TestJobOwnerOverride(t *testing.T) {
	t.Parallel()

	c, err := read(t, "jira: {jobs: {jira: {owner: steward}}}\n")
	if err != nil {
		t.Fatal(err)
	}

	if got := c.Jobs[dispatch.JobJiraTasks]; got.Owner != "steward" || got.Every != 15*time.Minute {
		t.Errorf("owner override: %+v", got)
	}

	if owners := c.jobOwners(); owners[dispatch.JobJiraTasks] != "steward" || owners[dispatch.JobWeb] != "patrol" {
		t.Errorf("job owners %v", owners)
	}
}

func TestSiteRowCannotMovePageRoute(t *testing.T) {
	t.Parallel()

	_, err := read(t, "page: {route: patrol}\n")
	if err == nil || !strings.Contains(err.Error(), "page.route is fixed: the declaration of page owns it") {
		t.Errorf("page route row: %v, want the ownership error", err)
	}
}

func TestJobConfigRefused(t *testing.T) {
	t.Parallel()

	for data, want := range map[string]string{
		"app: {jobs: {nothing: {every: 1m, timeout: 1s}}}\n": "jobs.nothing",
		"jira: {jobs: {jira: {busy: 1m}}}\n":                 "jobs.jira.busy",
		"rollouts: {jobs: {rollouts: {busy: 1m}}}\n":         "jobs.rollouts.busy",
		"page: {jobs: {web: {every: 1m, timeout: 1s}}}\n":    "jobs.web is a loop",
		"jira: {jobs: {jira: {owner: nobody}}}\n":            "jobs.jira.owner",
		"team: {jobs: {areas: {every: 10s, timeout: 1s}}}\n": "",
		"app: {job_run_keep: 0s}\n":                          "job_run_keep",
		"app: {job_handover_wait: 0s}\n":                     "job_handover_wait",
		"errors: {error_repeat: 0}\n":                        "error_repeat",
		"errors: {hunt_lines: 0}\n":                          "errors.hunt_lines",
		"errors: {hunt_model: nomodel}\n":                    "errors.hunt_model",
	} {
		_, err := read(t, data)

		switch {
		case want == "" && err != nil:
			t.Errorf("%q refused: %v", data, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%q: %v, want %q", data, err, want)
		}
	}
}

func TestEffectiveJobsShowNoZeroRows(t *testing.T) {
	t.Parallel()

	out, err := yaml.Marshal(NewConfig(testManifest()).Jobs)
	if err != nil {
		t.Fatal(err)
	}

	for _, gone := range []string{"busy: 0s", "quiet: 0s", "every: 0s", "timeout: 0s"} {
		if strings.Contains(string(out), gone) {
			t.Errorf("the effective jobs show %q:\n%s", gone, out)
		}
	}
}

func TestAgentRowOverrides(t *testing.T) {
	t.Parallel()

	c, err := read(t, "team:\n  agents:\n    guard: {model: opus, effort: high, deep: 48h, subscriptions: false,\n"+
		"      jobs: {security: {every: 12h, timeout: 2m}}}\n")
	if err != nil {
		t.Fatal(err)
	}

	guard, _ := c.Areas.Get("guard")

	if m := c.Agents["guard"]; m.Model.Model != "opus" || m.Effort != "high" {
		t.Errorf("guard model %+v", m)
	}

	if guard.Deep != 48*time.Hour || !guard.NoSubscriptions {
		t.Errorf("guard %+v", guard)
	}

	if j := jobOf(&guard, "security"); j.Every != 12*time.Hour || j.Timeout != 2*time.Minute {
		t.Errorf("guard jobs %+v", guard.Jobs)
	}
}

func TestAgentRowLeaderSettings(t *testing.T) {
	t.Parallel()

	c, err := read(t, "tasks: {slots: 2, stuck_after: 3h}\n")
	if err != nil {
		t.Fatal(err)
	}

	if f := c.Leaders.Foreman; f.Slots != 2 || f.StuckAfter != 3*time.Hour || f.PartParallel != 6 {
		t.Errorf("leaders %+v", c.Leaders)
	}
}

func jobOf(x *area.Area, name string) area.AgentJob {
	i := slices.IndexFunc(x.Jobs, func(j area.AgentJob) bool { return j.Name == name })
	if i < 0 {
		return area.AgentJob{}
	}

	return x.Jobs[i]
}

func TestAgentRowKeepsOtherAgents(t *testing.T) {
	t.Parallel()

	c, err := read(t, "team: {agents: {guard: {model: opus, deep: 48h, subscriptions: false}}}\n")
	if err != nil {
		t.Fatal(err)
	}

	keeper, _ := c.Areas.Get("keeper")

	if keeper.Deep != 168*time.Hour || keeper.NoSubscriptions || c.Agents["keeper"].Model.Model != "sonnet" {
		t.Errorf("keeper %+v kept no built-in: %+v", keeper, c.Agents["keeper"])
	}

	if !slices.Equal(c.WorkAgents(), []string{"foreman", "inspector"}) {
		t.Errorf("work agents %v", c.WorkAgents())
	}
}

func TestAgentRowSubscriptions(t *testing.T) {
	t.Parallel()

	c, err := read(t, "team: {agents: {guard: {subscriptions: false}, designer: {subscriptions: true}}}\n")
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]bool{"guard": true, "designer": false, "keeper": false, "steward": false} {
		if a, _ := c.Areas.Get(name); a.NoSubscriptions != want {
			t.Errorf("%s: NoSubscriptions %t, want %t", name, a.NoSubscriptions, want)
		}
	}
}

func TestAgentRowRefused(t *testing.T) {
	t.Parallel()

	for data, want := range map[string]string{
		"team: {agents: {foreman: {slot: 1}}}\n":                      "unknown key team.agents.foreman.slot",
		"team: {agents: {foreman: {parallel: 1}}}\n":                  "agents.foreman.parallel",
		"team: {agents: {coder: {parallel: 1}}}\n":                    "agents.coder.parallel",
		"team: {agents: {nobody: {effort: low}}}\n":                   "agents.nobody: no such agent",
		"team: {agents: {coder: {deep: 1h}}}\n":                       "agents.coder: no such area",
		"team: {agents: {guard: {jobs: {x: {every: 1h}}}}}\n":         "agents.guard.jobs.x: no such job",
		"team: {agents: {guard: {jobs: {security: {every: 0s}}}}}\n":  "only an interval above 0",
		"team: {agents: {steward: {parallel: 0}}}\n":                  "unknown key team.agents.steward.parallel",
		"reviews: {stale_after: 0s}\n":                                "reviews.stale_after",
		"tasks: {steps: {ship: {parallel: 1}}}\n":                     "tasks.steps.ship",
		"tasks: {steps: {test: {slot: false}}}\n":                     "slot",
		"reviews: {steps: {review: {parallel: -1}}}\n":                "reviews.steps.review.parallel",
		"team: {experts: {timeout: 12m}}\n":                           "under 10m",
		"sessions: {context_save: 0}\n":                               "context_save",
		"rollouts: {release: {rollout: {checks: {tag: []}}}}\n":       "rollout.checks.tag",
		"app: {steward_pings: 1m}\n":                                  "unknown key app.steward_pings",
		"app: {issue_parallel: 2}\n":                                  "unknown key app.issue_parallel",
		"issues: {needs: [issues]}\n":                                 "features: needs cycle",
		"jira: {jobs: {jira: {every: 1h, timeout: 1h, sleep: 1h}}}\n": "unknown key jira.jobs.jira.sleep",
	} {
		if _, err := read(t, data); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", data, err, want)
		}
	}
}

func TestStewardSlotsAreIssuesParallel(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		data         string
		slots, steps int
	}{
		{"", 4, 2},
		{"issues: {parallel: 5, steps: {checks: {parallel: 3}}}\n", 5, 3},
	} {
		c, err := read(t, tc.data)
		if err != nil {
			t.Fatal(err)
		}

		if got, limit := c.Issues.Slots(), c.Issues.StepLimit("checks"); got != tc.slots || limit != tc.steps {
			t.Errorf("%q: slots %d, checks %d; want %d and %d", tc.data, got, limit, tc.slots, tc.steps)
		}
	}
}

func TestLandStepRead(t *testing.T) {
	t.Parallel()

	for data, want := range map[string]int{
		"": 1,
		"issues: {steps: {checks: {parallel: 1}}}\n": 1,
		"issues: {steps: {land: {parallel: 0}}}\n":   0,
	} {
		c, err := read(t, data)
		if err != nil {
			t.Fatal(err)
		}

		if got := c.Issues.StepLimit(queue.StepLand); got != want {
			t.Errorf("%q: land %d, want %d", data, got, want)
		}
	}

	if _, err := read(t, "issues: {steps: {land: {parallel: 2}}}\n"); !errors.Is(err, queue.ErrConfig) {
		t.Errorf("land 2: %v, want %v", err, queue.ErrConfig)
	}

	for data, want := range map[string]int{
		"": 4,
		"issues: {steps: {land: {parallel: 1}}}\n":           4,
		"issues: {steps: {land: {parallel: 1, batch: 1}}}\n": 1,
		"issues: {steps: {land: {batch: 3}}}\n":              3,
	} {
		c, err := read(t, data)
		if err != nil {
			t.Fatal(err)
		}

		if got := c.Issues.LandBatch(); got != want {
			t.Errorf("%q: land batch %d, want %d", data, got, want)
		}
	}

	if _, err := read(t, "issues: {steps: {land: {batch: -1}}}\n"); !errors.Is(err, queue.ErrConfig) {
		t.Errorf("land batch -1: %v, want %v", err, queue.ErrConfig)
	}
}

func TestExampleDiskClasses(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(repotest.Path(config.ExampleName))
	if err != nil {
		t.Fatal(err)
	}

	var example struct {
		Store struct {
			DiskClasses []diskuse.Class `yaml:"disk_classes"`
		} `yaml:"store"`
	}
	if err = yaml.Unmarshal(data, &example); err != nil {
		t.Fatal(err)
	}

	got, want := example.Store.DiskClasses, NewConfig(testManifest()).DiskClasses
	for i := range min(len(got), len(want)) {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("class %d: the example has %+v, tuning.yml %+v", i, got[i], want[i])
		}
	}

	switch n := min(len(got), len(want)); {
	case len(want) > n:
		t.Fatalf("the example lacks class %s", want[n].Name)
	case len(got) > n:
		t.Fatalf("tuning.yml lacks class %s", got[n].Name)
	}
}

func TestBuiltinChecksLintCacheTrims(t *testing.T) {
	t.Parallel()

	classes := NewConfig(testManifest()).DiskClasses
	i := slices.IndexFunc(classes, func(c diskuse.Class) bool { return c.Name == "host-checks-golangci-lint" })

	if i < 0 || classes[i].Trim == 0 || len(classes[i].Clean) != 0 {
		t.Fatalf("host-checks-golangci-lint at %d of %+v, want a trim and no clean", i, classes)
	}
}

func TestDiskClassesAreaShotsBeforeAgents(t *testing.T) {
	t.Parallel()

	classes := NewConfig(testManifest()).DiskClasses
	shots := slices.IndexFunc(classes, func(c diskuse.Class) bool { return c.Name == diskuse.ClassAreaShots })
	agents := slices.IndexFunc(classes, func(c diskuse.Class) bool { return c.Name == "agents" })

	if shots < 0 || agents < 0 || shots > agents {
		t.Fatalf("area-shots at %d, agents at %d", shots, agents)
	}

	if !slices.Equal(classes[shots].Globs, []string{"team/*/runs/*"}) {
		t.Errorf("area-shots globs %v", classes[shots].Globs)
	}
}

func TestDiskClassesClaimAgentFolders(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	for _, f := range []string{
		"team/foreman/notes.md", "team/keeper/chat-result.md", "team/keeper/files/a",
		"team/renovator/plans/p.md", "team/foreman/runs/r/x.png",
	} {
		p := filepath.Join(work, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res, err := diskuse.Scan(t.Context(), NewConfig(testManifest()).DiskClasses, &diskuse.Roots{Work: work})
	if err != nil {
		t.Fatal(err)
	}

	for _, u := range res.Unmatched {
		if strings.HasPrefix(u.Path, "team") {
			t.Errorf("unmatched %s", u.Path)
		}
	}

	files := map[string]int64{}
	for _, u := range res.Classes {
		files[u.Class] = u.Files
	}

	if files[diskuse.ClassAreaShots] != 1 || files["agents"] != 4 {
		t.Errorf("area-shots %d files, agents %d, want 1 and 4", files[diskuse.ClassAreaShots], files["agents"])
	}
}

func TestDiskClassesClaimFinderFiles(t *testing.T) {
	t.Parallel()

	work, run := t.TempDir(), t.TempDir()
	for _, f := range []string{
		".DS_Store", "shared/items/.DS_Store", "launch/.DS_Store", "areas/.DS_Store",
		"asks/.DS_Store", "backup/a", "launch/x.agents.json", "launch/x.instructions.md", "launch/x.settings.json",
	} {
		p := filepath.Join(work, filepath.FromSlash(f))
		if !strings.HasPrefix(f, ".DS") && !strings.HasPrefix(f, "shared/") {
			p = filepath.Join(run, filepath.FromSlash(f))
		}

		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res, err := diskuse.Scan(t.Context(), NewConfig(testManifest()).DiskClasses, &diskuse.Roots{Work: work, Run: run})
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Unmatched) != 0 {
		t.Errorf("unmatched %+v", res.Unmatched)
	}

	files := map[string]int64{}
	for _, u := range res.Classes {
		files[u.Class] = u.Files
	}

	if files["work-misc"] != 2 || files["run-misc"] != 3 || files["backups"] != 1 || files["launch"] != 3 {
		t.Errorf("work-misc %d files, run-misc %d, backups %d, launch %d, want 2, 3, 1 and 3",
			files["work-misc"], files["run-misc"], files["backups"], files["launch"])
	}
}

func TestDiskClassesRefused(t *testing.T) {
	t.Parallel()

	if err := NewConfig(testManifest()).validateDiskClasses(); err != nil {
		t.Fatalf("shipped classes: %v", err)
	}

	for name, c := range map[string]struct {
		change func(c *Config)
		want   string
	}{
		"duplicate name": {func(c *Config) { c.DiskClasses[1].Name = c.DiskClasses[0].Name }, "listed twice"},
		"unknown root":   {func(c *Config) { c.DiskClasses[0].Root = "home" }, "root must be"},
		"no glob":        {func(c *Config) { c.DiskClasses[0].Globs = nil }, "needs a glob"},
		"bad glob":       {func(c *Config) { c.DiskClasses[0].Globs = []string{"a[b"} }, "not a valid pattern"},
		"empty owner":    {func(c *Config) { c.DiskClasses[0].Owner = "" }, "needs an owner"},
		"budget 0":       {func(c *Config) { c.DiskClasses[0].Budget = 0 }, "budget must be above 0"},
		"report only with retention": {func(c *Config) {
			c.DiskClasses[len(c.DiskClasses)-1].Retention = time.Hour
		}, "report_only"},
		"make missing":         {func(c *Config) { c.DiskClasses = slices.DeleteFunc(c.DiskClasses, isClass("make")) }, "needs a make class"},
		"make without keep":    {func(c *Config) { c.DiskClasses[slices.IndexFunc(c.DiskClasses, isClass("make"))].Retention = 0 }, "needs a make class"},
		"launch without keep":  {func(c *Config) { c.DiskClasses[slices.IndexFunc(c.DiskClasses, isClass("launch"))].Retention = 0 }, "needs a launch class"},
		"area shots no keep":   {func(c *Config) { c.DiskClasses[slices.IndexFunc(c.DiskClasses, isClass("area-shots"))].Retention = 0 }, "needs a area-shots class"},
		"area logs not listed": {func(c *Config) { c.DiskClasses = slices.DeleteFunc(c.DiskClasses, isClass("area-logs")) }, "needs a area-logs class"},
		"trim below 2h": {func(c *Config) {
			c.DiskClasses[slices.IndexFunc(c.DiskClasses, isClass("go-build"))].Trim = time.Hour
		}, "trim takes no clean"},
		"trim with clean": {func(c *Config) {
			c.DiskClasses[slices.IndexFunc(c.DiskClasses, isClass("go-build"))].Clean = []string{"true"}
		}, "trim takes no clean"},
		"trim with report only": {func(c *Config) {
			c.DiskClasses[len(c.DiskClasses)-1].Trim = 3 * time.Hour
		}, "trim takes no clean"},
		"report only with clean": {func(c *Config) {
			c.DiskClasses[len(c.DiskClasses)-1].Clean = []string{"true"}
		}, "takes no clean"},
	} {
		cfg := NewConfig(testManifest())
		c.change(cfg)

		if err := cfg.validateDiskClasses(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestDiskFreeThresholdsRefused(t *testing.T) {
	t.Parallel()

	cfg := NewConfig(testManifest())
	if err := cfg.validateDiskFree(); err != nil || cfg.DiskFreeWarn != 33 || cfg.DiskFreeStop != 25 {
		t.Fatalf("shipped %d/%d: %v", cfg.DiskFreeWarn, cfg.DiskFreeStop, err)
	}

	if !slices.ContainsFunc(cfg.DiskClasses, func(c diskuse.Class) bool { return c.Root == diskuse.RootCaches }) {
		t.Error("no class on the caches root")
	}

	for name, set := range map[string][2]int{"stop at warn": {30, 30}, "warn 100": {100, 25}, "stop 0": {33, 0}} {
		c := NewConfig(testManifest())
		c.DiskFreeWarn, c.DiskFreeStop = set[0], set[1]

		if err := c.validateDiskFree(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidateMachineLimits(t *testing.T) {
	t.Parallel()

	cfg := NewConfig(testManifest())
	if err := cfg.validateMachineLimits(); err != nil || cfg.MachineCPUStop != 95 || cfg.MachineSwapStop != 8 ||
		cfg.MachinePressureStop != 70 || cfg.MachineTempStop != 95 {
		t.Fatalf("shipped %d/%d/%d/%d: %v", cfg.MachineCPUStop, cfg.MachineSwapStop, cfg.MachinePressureStop,
			cfg.MachineTempStop, err)
	}

	for name, set := range map[string]func(*Config){
		"cpu 0":         func(c *Config) { c.MachineCPUStop = 0 },
		"swap 0":        func(c *Config) { c.MachineSwapStop = 0 },
		"temp 0":        func(c *Config) { c.MachineTempStop = 0 },
		"cpu over 100":  func(c *Config) { c.MachineCPUStop = 101 },
		"pressure over": func(c *Config) { c.MachinePressureStop = 101 },
	} {
		c := NewConfig(testManifest())
		set(c)

		if err := c.validateMachineLimits(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func isClass(name string) func(diskuse.Class) bool {
	return func(c diskuse.Class) bool { return c.Name == name }
}

func TestReleaseConfig(t *testing.T) {
	t.Parallel()

	c, err := read(t, "rollouts: {release: {tag_prefix: release-, tag_prefixes: {g/x: external/go/v}, title_key: '^([A-Z]+-\\d+):', pipeline_wait: 1h}}\n")
	if err != nil {
		t.Fatal(err)
	}

	if r := &c.Release; !r.IsTag("release-1.2.3") || r.IsTag("v1.2.3") || r.Key("KEY-1: x") != "KEY-1" {
		t.Error("the decoded release config decides a release ref and a title key")
	}

	if r := &c.Release; !r.For("g/x").IsTag("external/go/v1.2.3") || r.IsTag("external/go/v1.2.3") {
		t.Error("a project's tag prefix decides a release ref in that project alone")
	}

	if rc := c.releaseConfig(); rc.PipelineWait != time.Hour || rc.RolloutParallel != 2 || rc.DeployJobs.Stage != "" {
		t.Errorf("release config %+v", rc)
	}
}

func TestShippedAreasHaveTheirFiles(t *testing.T) {
	t.Parallel()

	c := NewConfig(testManifest())
	if err := c.Areas.Check(); err != nil {
		t.Fatal(err)
	}

	// The paths are TestBuiltinAreaPathsExist's: a stat of them here reruns this package on a UI change.
	areas := slices.Clone(c.Areas)
	for i := range areas {
		areas[i].Paths = nil
	}

	if err := areas.CheckFiles(repotest.RootOf(".claude/agents", "scripts/jobs")); err != nil {
		t.Fatal(err)
	}
}

func TestScopeOf(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		scope, repo string
		ok          bool
	}{
		{area.ScopePatrol, "", true}, {area.ScopePatrol, "gitlab/x", false},
		{area.ScopeRepos, "", false}, {area.ScopeRepos, "gitlab/x", true},
		{area.ScopeAny, "", true}, {area.ScopeAny, "gitlab/x", true},
	} {
		if err := scopeOf(&area.Area{Agent: "a", Scope: c.scope}, c.repo); (err == nil) != c.ok {
			t.Errorf("%s %q: %v", c.scope, c.repo, err)
		}
	}
}

func TestStewardAreaIsRequired(t *testing.T) {
	t.Parallel()

	c := NewConfig(testManifest())
	if err := c.validateLeaders(); err != nil {
		t.Fatalf("the shipped areas: %v", err)
	}

	c.Areas = slices.DeleteFunc(slices.Clone(c.Areas), func(a area.Area) bool { return a.Agent == area.Steward })
	if err := c.validateLeaders(); err == nil {
		t.Error("areas without the steward passed")
	}
}

func TestLocalFeaturesConfig(t *testing.T) {
	t.Parallel()
	registerLocal()

	c, err := read(t, "sample: {enable: true, path: ~/src/any, n: 1, any: [x]}\nfailing: {enable: false}\n")
	if err != nil || len(c.LocalFeatures) != 2 {
		t.Fatalf("good rows: %+v, %v", c, err)
	}

	slices.SortFunc(c.LocalFeatures, func(a, b localfeatures.Row) int { return strings.Compare(a.Name, b.Name) })

	if row := c.LocalFeatures[1]; c.LocalFeatures[0].Name != "failing" || row.Name != "sample" || row.Path != "~/src/any" || row.Options["n"] == nil {
		t.Errorf("rows %+v", c.LocalFeatures)
	}

	if _, opt := c.LocalFeatures[1].Options["path"]; opt {
		t.Error("path is an option")
	}

	for why, data := range map[string]string{
		"options the factory refuses": "sample: {enable: true, n: -1}\n",
		"a factory that errs":         "failing: {enable: true}\n",
		"a factory that panics":       "panicking: {enable: true}\n",
		"a root key with no enable":   "sample: {n: 1}\n",
		"a relative path":             "sample: {enable: true, path: elsewhere/sample}\n",
		"a fixed field":               "sample: {enable: true, class: core}\n",
	} {
		if _, err = read(t, data); err == nil {
			t.Errorf("%s: the config passed", why)
		}
	}
}

func TestRunnerLimitsByKind(t *testing.T) {
	t.Parallel()

	c, err := read(t, "issues: {limits: {check_fails: 5}}\n"+
		"tasks: {limits: {check_fails: 1}, steps: {test: {parallel: 1}}}\nreviews: {steps: {review: {parallel: 2}}}\n")
	if err != nil {
		t.Fatal(err)
	}

	p := cleanPatrol(t)
	p.cfg.Flow, p.cfg.Leaders = c.Flow, c.Leaders

	r := p.newRunner()
	if part, review := r.Running().StepLimits[tracker.KindPart][tracker.StepTest],
		r.Running().StepLimits[tracker.KindReview][tracker.StepReview]; part != 1 || review != 2 {
		t.Errorf("step limits: a part's test %d, a review's review %d, want 1 and 2", part, review)
	}

	if got := r.FlowLimits(tracker.KindPart).CheckFails; got != 1 {
		t.Errorf("a part's check_fails %d, want 1", got)
	}

	if got := r.FlowLimits(tracker.KindIssue).CheckFails; got != 5 {
		t.Errorf("an issue's check_fails %d, want 5", got)
	}
}

// cmuxKeys are the cmux keys of c in one comparable value.
type cmuxKeys struct {
	cli     time.Duration
	retries int
	socket  time.Duration
	events  time.Duration
	retry   time.Duration
	dock    time.Duration
}

func cmuxKeysOf(c *Config) cmuxKeys {
	return cmuxKeys{c.CLITimeout, c.Retries, c.SocketTimeout, c.EventsTimeout, c.EventsRetry, c.DockEvery}
}

func TestReadConfigCmuxKeys(t *testing.T) {
	t.Parallel()

	want := cmuxKeys{30 * time.Second, 3, 10 * time.Second, 5 * time.Second, 10 * time.Second, 5 * time.Minute}
	if got := cmuxKeysOf(NewConfig(testManifest())); got != want {
		t.Errorf("defaults %+v, want %+v", got, want)
	}

	c, err := read(t, "cmux: {cli_timeout: 1m, retries: 5, socket_timeout: 7s, events_timeout: 8s, events_retry: 9s, dock_every: 2m}\n")
	if err != nil {
		t.Fatal(err)
	}

	want = cmuxKeys{time.Minute, 5, 7 * time.Second, 8 * time.Second, 9 * time.Second, 2 * time.Minute}
	if got := cmuxKeysOf(c); got != want {
		t.Errorf("read %+v, want %+v", got, want)
	}

	if _, err = read(t, "cmux: {retries: 0}\n"); err == nil {
		t.Error("cmux.retries 0 was accepted")
	}
}

func TestNetTargetSetsTheInternetCheck(t *testing.T) {
	t.Parallel()

	for data, want := range map[string]string{
		"net: {}\n":                       "api.anthropic.com:443",
		"net: {target: \"x.test:443\"}\n": "x.test:443",
		"net: {checks: {internet: {type: tcp, target: \"row.test:1\", every: 30s}}, target: \"x.test:443\"}\n": "row.test:1",
	} {
		chk, err := ReadChecks(testManifest(), &config.YAML{Strict: true, Data: []byte(data)})
		if err != nil {
			t.Fatalf("%s: %v", data, err)
		}

		if got := (*chk)["internet"].Target; got != want {
			t.Errorf("%s: internet target %q, want %q", data, got, want)
		}
	}
}

func TestRunnerTunablesFollowTheConfig(t *testing.T) {
	t.Parallel()

	if got, want := (&Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}).runnerTunables(), issueflow.DefaultTunables(); got != want {
		t.Errorf("the tuning defaults give %+v, the runner's own are %+v", got, want)
	}

	c, err := read(t, "issues: {idle_after: 7m, land_retry_first: 1m, land_retry_max: 9m, local_git_timeout: 40s, preview_build_timeout: 6m, "+
		"full_output_bytes: 1000, local_patch_cap: 2000, limits: {checks_blocked: 3}}\n"+
		"tasks: {ship_timeout: 21m, watch_long_run: 41m, empty_keep: 25h, infra_reasons: [api_failure]}\n"+
		"sessions: {limit_grace: 6m}\nrepositories: {refresh_timeout: 31m}\n")
	if err != nil {
		t.Fatal(err)
	}

	want := issueflow.Tunables{ShipTimeout: 21 * time.Minute, PreviewBuildTimeout: 6 * time.Minute, IdleAfter: 7 * time.Minute,
		LandRetryFirst: time.Minute, LandRetryMax: 9 * time.Minute, LocalGitTimeout: 40 * time.Second, LimitGrace: 6 * time.Minute,
		FullOutputBytes: 1000, LocalPatchCap: 2000}
	if got := (&Patrol{manifest: testManifest(), cfg: c}).runnerTunables(); got != want {
		t.Errorf("tunables %+v, want %+v", got, want)
	}

	if _, err = read(t, "issues: {layout_rules: [title, gap]}\n"); !errors.Is(err, ErrConfig) {
		t.Errorf("an unknown layout rule: %v, want ErrConfig", err)
	}

	if c.WatchLongRun != 41*time.Minute || c.EmptyKeep != 25*time.Hour || c.RefreshTimeout != 31*time.Minute ||
		!slices.Equal(c.InfraReasons, []string{"api_failure"}) || c.Flow.Issues.ChecksBlocked != 3 {
		t.Errorf("tuned %+v, limits %+v", c.Tuning, c.Flow.Issues)
	}
}

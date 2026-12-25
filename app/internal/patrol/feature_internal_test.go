package patrol

import (
	"cmp"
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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/features/docker"
	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/localfeatures"
	"patrol/internal/paths"
	"patrol/internal/release"
	"patrol/internal/repotest"
	"patrol/internal/roles/rolestest"
	"patrol/internal/rollouts"
	"patrol/internal/scheduler"
	"patrol/internal/session"
	"patrol/internal/standby"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func status(name string, state checks.State) checks.Status {
	return checks.Status{Name: name, State: state}
}

func unlocked(state checks.State) checks.Status {
	return checks.Status{Name: "unlocked", Type: checks.TypeCmd, State: state}
}

func usageDown(name string) checks.Status {
	return checks.Status{Name: name, Type: checks.TypeUsage, State: checks.Down}
}

func TestOverloadCheck(t *testing.T) {
	t.Parallel()

	name := testManifest().OwnerOfJob(dispatch.JobMachine)
	cfg := NewConfig(testManifest())
	declared := testManifest().CheckRows()
	ready := cfg.Features[name].Ready

	if err := declared.Validate(); err != nil {
		t.Fatal(err)
	}

	if len(ready) < 2 {
		t.Fatalf("%q has ready checks %v", name, ready)
	}

	p := &Patrol{manifest: testManifest(), cfg: cfg, reg: checks.NewRegistry(&declared, t.TempDir()),
		feat: map[string]featureState{name: {Live: true}}}
	want := func(check string) {
		t.Helper()

		if got := p.overload(); got != check {
			t.Errorf("overload() = %q with %+v, want %q", got, p.feat[name], check)
		}
	}

	want("")

	p.reg.Feed(ready[0], true, "", time.Now())
	want("")

	p.reg.Feed(ready[1], false, "", time.Now())
	want(ready[1])

	for _, s := range []featureState{{}, {Live: true, Asleep: true}} {
		p.feat[name] = s

		want("")
	}
}

func TestFeatureStates(t *testing.T) {
	t.Parallel()

	fs := accountFeatures()
	jobs := checks.Status{Name: "failing", Type: checks.TypeJobs, State: checks.Unknown}
	up := []checks.Status{status("internet", checks.Up), status("claude", checks.Up),
		status("work-net", checks.Up), jobs}

	with := func(over ...checks.Status) []checks.Status {
		out := append([]checks.Status(nil), up...)
		for _, o := range over {
			for i := range out {
				if out[i].Name == o.Name {
					out[i] = o
				}
			}
		}

		return out
	}

	pending := map[string]bool{"internet unknown": true, "an unknown unlocked holds os": true}

	for _, c := range []struct {
		name        string
		sts         []checks.Status
		feature     string
		live, ready bool
		holder      string
	}{
		{"all up", up, "tasks", true, true, ""},
		{"internet down", with(status("internet", checks.Down)), "issues", false, false, "internet"},
		{"internet unknown", with(status("internet", checks.Unknown)), "reviews", false, false, "internet"},
		{"claude down", with(status("claude", checks.Down)), "issues", false, false, "claude"},
		{"work-net down: issues go on", with(status("work-net", checks.Down)), "issues", true, true, ""},
		{"work-net down: tasks stop", with(status("work-net", checks.Down)), "tasks", false, false, "work-net"},
		{"work-net down: reviews stop", with(status("work-net", checks.Down)), "reviews", false, false, "work-net"},
		{"work-net down: jira goes on", with(status("work-net", checks.Down)), "jira", true, true, ""},
		{"work-net down: gitlab stops", with(status("work-net", checks.Down)), "gitlab", false, false, "work-net"},
		{"internet down: jira stops", with(status("internet", checks.Down)), "jira", false, false, "internet"},
		{"a failing jobs check: tasks stop", with(checks.Status{Name: "failing", Type: checks.TypeJobs, State: checks.Down}),
			"tasks", false, false, "failing"},
		{"a failing jobs check: issues go on", with(checks.Status{Name: "failing", Type: checks.TypeJobs, State: checks.Down}),
			"issues", true, true, ""},
		{"locked holds tasks by unlocked", append(slices.Clone(up), unlocked(checks.Down)), "tasks", false, false, "unlocked"},
		{"locked holds reviews by unlocked", append(slices.Clone(up), unlocked(checks.Down)), "reviews", false, false, "unlocked"},
		{"locked holds os by unlocked", append(slices.Clone(up), unlocked(checks.Down)), "os", false, false, "unlocked"},
		{"locked leaves issues", append(slices.Clone(up), unlocked(checks.Down)), "issues", true, true, ""},
		{"locked leaves docker", append(slices.Clone(up), unlocked(checks.Down)), "docker", true, true, ""},
		{"locked keeps a limit rejection: issues stop", append(slices.Clone(up), unlocked(checks.Down), usageDown("limit-patrol")),
			"issues", false, false, "limit-patrol"},
		{"an unknown unlocked holds os", append(slices.Clone(up), unlocked(checks.Unknown)), "os", false, false, "unlocked"},
		{"unlocked up holds nothing", append(slices.Clone(up), unlocked(checks.Up)), "tasks", true, true, ""},
		{"checks the registry lacks", nil, "tasks", true, true, ""},
		{"store needs nothing", with(status("internet", checks.Down)), "store", true, true, ""},
	} {
		got := featureStates(fs, c.sts, nil, nil, nil)[c.feature]
		want := featureState{Live: c.live, Ready: c.ready, Hand: c.ready, Holder: c.holder, Pending: pending[c.name]}

		if got != want {
			t.Errorf("%s: %s is %+v, want %+v", c.name, c.feature, got, want)
		}
	}
}

func TestFeatureStatesPending(t *testing.T) {
	t.Parallel()

	fs := accountFeatures()
	up := []checks.Status{status("internet", checks.Up), status("claude", checks.Up), status("work-net", checks.Up),
		{Name: "failing", Type: checks.TypeJobs, State: checks.Unknown}}

	with := func(over ...checks.Status) []checks.Status {
		out := slices.Clone(up)

		for _, o := range over {
			out = slices.DeleteFunc(out, func(s checks.Status) bool { return s.Name == o.Name })
			out = append(out, o)
		}

		return out
	}

	for _, c := range []struct {
		name    string
		sts     []checks.Status
		feature string
		pending bool
	}{
		{"unknown holder", with(status("internet", checks.Unknown)), "reviews", true},
		{"unknown holder through a need", with(status("work-net", checks.Unknown)), "tasks", true},
		{"down holder", with(status("internet", checks.Down)), "reviews", false},
		{"jobs check unknown", up, "tasks", false},
		{"usage check unknown", with(checks.Status{Name: "limit-patrol", Type: checks.TypeUsage, State: checks.Unknown}),
			"issues", false},
		{"nothing holds", up, "reviews", false},
	} {
		if got := featureStates(fs, c.sts, nil, nil, nil)[c.feature]; got.Pending != c.pending {
			t.Errorf("%s: %s is %+v, want pending %v", c.name, c.feature, got, c.pending)
		}
	}
}

func TestFeatureStatesLeaves(t *testing.T) {
	t.Parallel()

	fs := accountFeatures()
	up := []checks.Status{status("internet", checks.Up), status("claude", checks.Up), status("work-net", checks.Up),
		{Name: "failing", Type: checks.TypeJobs, State: checks.Unknown}}

	with := func(over ...checks.Status) []checks.Status {
		out := slices.Clone(up)

		for _, o := range over {
			if i := slices.IndexFunc(out, func(s checks.Status) bool { return s.Name == o.Name }); i >= 0 {
				out[i] = o
			} else {
				out = append(out, o)
			}
		}

		return out
	}

	failing := checks.Status{Name: "failing", Type: checks.TypeJobs, State: checks.Down}

	for _, c := range []struct {
		name    string
		sts     []checks.Status
		feature string
		want    featureState
	}{
		{"limit-work down: tasks", with(usageDown("limit-work")), "tasks", featureState{Holder: "limit-work"}},
		{"limit-work down: reviews", with(usageDown("limit-work")), "reviews", featureState{Holder: "limit-work"}},
		{"limit-work down: issues", with(usageDown("limit-work")), "issues", featureState{Live: true, Ready: true, Hand: true}},
		{"usage-work down: tasks", with(usageDown("usage-work")), "tasks", featureState{Live: true, Hand: true, Holder: "usage-work"}},
		{"failing and work-net down", with(failing, status("work-net", checks.Down)), "tasks", featureState{Holder: "work-net"}},
		{"internet down: net", with(status("internet", checks.Down)), "net", featureState{Holder: "internet"}},
		{"internet down: work-net", with(status("internet", checks.Down)), "work-net", featureState{Holder: "internet"}},
		{"internet down: issues", with(status("internet", checks.Down)), "issues", featureState{Holder: "internet"}},
		{"work-net down: work-net", with(status("work-net", checks.Down)), "work-net", featureState{Holder: "work-net"}},
		{"failing down: work-net", with(failing), "work-net", featureState{Holder: "failing"}},
		{"limit-work down: claude/work", with(usageDown("limit-work")), "claude/work", featureState{Holder: "limit-work"}},
	} {
		if got := featureStates(fs, c.sts, nil, nil, nil)[c.feature]; got != c.want {
			t.Errorf("%s: %s is %+v, want %+v", c.name, c.feature, got, c.want)
		}
	}
}

func TestFeatureStatesPluginsCheck(t *testing.T) {
	t.Parallel()

	fs := DefaultFeatures(testManifest())
	sts := func(plugins checks.State) []checks.Status {
		return []checks.Status{status("internet", checks.Up), status("claude", checks.Up), status("work-net", checks.Up),
			{Name: "plugins", Type: checks.TypeJob, State: plugins}}
	}

	got := featureStates(fs, sts(checks.Down), nil, nil, nil)
	if want := (featureState{Live: true, Holder: "plugins"}); got["plugins"] != want {
		t.Errorf("plugins is %+v, want live and not ready, held by plugins", got["plugins"])
	}

	for _, f := range []string{"tasks", "reviews", "issues"} {
		if want := (featureState{Live: true, Ready: true, Hand: true}); got[f] != want {
			t.Errorf("%s is %+v with plugins down, want ready", f, got[f])
		}
	}

	if got = featureStates(fs, sts(checks.Unknown), nil, nil, nil); got["plugins"] != (featureState{Live: true, Ready: true, Hand: true}) {
		t.Errorf("plugins is %+v with its check unknown, want ready", got["plugins"])
	}
}

func TestFeatureRowsAction(t *testing.T) {
	t.Parallel()

	fs := map[string]Feature{"plugins": {Ready: []string{"plugins"}}, "tasks": {Ready: []string{"work-net"}}}

	cfg := &Config{Tuning: *DefaultTuning(), Features: fs}

	rows := featureRows(rolestest.Must(), testManifest(), cfg, map[string]featureState{"plugins": {Live: true, Holder: "plugins"}, "tasks": {Live: true, Holder: "work-net"}}, nil)
	if rows[0].Name != "tasks" || rows[0].Action != "" || rows[1].Name != "plugins" || rows[1].Action != dispatch.CmdPlugins {
		t.Errorf("held rows %+v, want the plugins action on plugins alone", rows)
	}

	rows = featureRows(rolestest.Must(), testManifest(), cfg, map[string]featureState{"plugins": {Live: true, Ready: true}}, nil)
	if rows[0].Action != "" {
		t.Errorf("ready row %+v, want no action", rows[0])
	}
}

func TestFeatureStatesNeedsCascade(t *testing.T) {
	t.Parallel()

	fs := map[string]Feature{"base": {Live: []string{"internet"}}, "top": {Needs: []string{"base"}, Ready: []string{"work-net"}}}

	got := featureStates(fs, []checks.Status{status("internet", checks.Down), status("work-net", checks.Up)}, nil, nil, nil)
	if want := (featureState{Holder: "internet"}); got["top"] != want || got["base"] != want {
		t.Errorf("states %+v: a feature whose need is not live is not live, held by the need's check", got)
	}

	got = featureStates(fs, []checks.Status{status("internet", checks.Up), status("work-net", checks.Down)}, nil, nil, nil)
	if want := (featureState{Live: true, Holder: "work-net"}); got["top"] != want || !got["base"].Ready {
		t.Errorf("states %+v, want top live and held by work-net", got)
	}
}

func TestStampFeatures(t *testing.T) {
	t.Parallel()

	t0 := time.Unix(1000, 0)
	t1 := t0.Add(time.Minute)
	t2 := t1.Add(time.Minute)
	ready := featureState{Live: true, Ready: true}
	states := map[string]featureState{"a": ready, "b": ready}

	since := stampFeatures(nil, states, nil, t0)
	if since["a"] != t0.Unix() || since["b"] != t0.Unix() {
		t.Fatalf("stamps %v, want a new feature stamped now", since)
	}

	held := map[string]featureState{"a": {Live: true, Holder: "x"}, "b": {Live: true, Ready: true, Holder: "y"}}
	since = stampFeatures(states, held, since, t1)

	if since["a"] != t1.Unix() || since["b"] != t0.Unix() {
		t.Errorf("stamps %v: a changed ready, b only its holder", since)
	}

	if again := stampFeatures(held, held, since, t2); again["a"] != t1.Unix() || again["b"] != t0.Unix() {
		t.Errorf("stamps %v: a repeat evaluation keeps them", again)
	}

	added := map[string]featureState{"a": held["a"], "c": ready}
	if got := stampFeatures(held, added, since, t2); got["c"] != t2.Unix() || got["a"] != t1.Unix() || len(got) != 2 {
		t.Errorf("stamps %v, want c stamped now and b dropped", got)
	}
}

func TestFeatureRowsCarryNeedsAndChecks(t *testing.T) {
	t.Parallel()

	fs := map[string]Feature{
		"base": {},
		"top":  {What: "The top", Needs: []string{"base"}, Live: []string{"internet"}, Ready: []string{"work-net"}},
	}
	states := map[string]featureState{"base": {Live: true, Ready: true}, "top": {Live: true, Holder: "work-net"}}

	rows := featureRows(rolestest.Must(), testManifest(), &Config{Tuning: *DefaultTuning(), Features: fs}, states, map[string]int64{"base": 10, "top": 20})
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}

	want := web.FeatureRow{
		Name: "top", What: "The top", Live: true, Holder: "work-net",
		Needs: []string{"base"}, LiveChecks: []string{"internet"}, ReadyChecks: []string{"work-net"}, Since: 20, Switch: true,
	}
	if !reflect.DeepEqual(rows[1], want) {
		t.Errorf("row %+v, want %+v", rows[1], want)
	}

	if rows[0].Needs != nil || rows[0].LiveChecks != nil || rows[0].Since != 10 || !slices.Equal(rows[0].NeededBy, []string{"top"}) {
		t.Errorf("row %+v: a feature without needs or checks carries none, and is needed by top", rows[0])
	}
}

func TestFeatureRowsCarryManifest(t *testing.T) {
	t.Parallel()

	cfg := &Config{Features: testManifest().Builtin(), Tuning: *DefaultTuning()}
	states := map[string]featureState{"issues": {}, "plugins": {}}
	got := map[string]web.FeatureRow{}

	for _, r := range featureRows(rolestest.Must(), testManifest(), cfg, states, nil) {
		got[r.Name] = r
	}

	issues, wantPubs := got["issues"], []web.FeatureEvent{{Kind: "issues.pruned"}, {Kind: "patrol.main-checked"}}
	if issues.Route != "issues" || !reflect.DeepEqual(issues.Publishes[:2], wantPubs) ||
		!slices.Contains(issues.Jobs, "issue-prune") {
		t.Errorf("issues row %+v, want its route, events and jobs from the manifest", issues)
	}

	if issues.Icon != "HardHat" {
		t.Errorf("issues icon %q, want HardHat", issues.Icon)
	}

	if len(issues.Settings) == 0 || issues.Settings[0] != (web.FeatureSetting{Key: "issue_keep", Value: "168h"}) {
		t.Errorf("issues settings %+v, want issue_keep 168h first", issues.Settings)
	}

	if parent := got["plugins"].Parent; parent != "deps" {
		t.Errorf("plugins parent %q, want deps", parent)
	}
}

func TestFeatureRowsNeededBy(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	cfg := &Config{Tuning: *DefaultTuning(), Features: testManifest().Builtin()}
	states := map[string]featureState{}

	for _, name := range testManifest().Names() {
		states[name] = featureState{}
	}

	got := map[string]web.FeatureRow{}

	for _, r := range featureRows(rolestest.Must(), testManifest(), cfg, states, nil) {
		got[r.Name] = r
	}

	if want := []string{"work-net", "issues", "jira", "plugins"}; !slices.Equal(got["net"].NeededBy, want) {
		t.Errorf("net needed by %v, want %v", got["net"].NeededBy, want)
	}

	if want := []string{"autorebase"}; !slices.Equal(got["tasks"].NeededBy, want) {
		t.Errorf("tasks needed by %v, want %v", got["tasks"].NeededBy, want)
	}
}

func TestFeatureRowsAgentJobs(t *testing.T) {
	t.Parallel()

	cfg := &Config{Tuning: *DefaultTuning(), Features: testManifest().Builtin(), Areas: area.Areas{
		{Agent: "keeper", Jobs: []area.AgentJob{{Feature: "store", Name: "check-app"}}},
		{Agent: "curator", Jobs: []area.AgentJob{{Feature: "deps", Name: "go-outdated"}}},
		{Agent: "nobody", Jobs: []area.AgentJob{{Feature: "nobody", Name: "x"}}},
	}}
	states := map[string]featureState{"store": {}, "deps": {}}
	got := map[string]web.FeatureRow{}

	for _, r := range featureRows(rolestest.Must(), testManifest(), cfg, states, nil) {
		got[r.Name] = r
	}

	if jobs := got["store"].Jobs; !slices.Contains(jobs, "store/check-app") || !slices.Contains(jobs, "backup") {
		t.Errorf("store jobs %v, want its own jobs and store/check-app", jobs)
	}

	if jobs := got["deps"].Jobs; len(jobs) != len(uniq(jobs)) || !slices.Contains(jobs, "deps/go-outdated") {
		t.Errorf("deps jobs %v, want deps/go-outdated once", jobs)
	}

	if jobs := got["store"].Jobs; slices.Contains(jobs, "deps/go-outdated") {
		t.Errorf("store jobs %v hold a script the manifest gives to deps", jobs)
	}

	for _, r := range got {
		if slices.Contains(r.Jobs, "nobody/x") {
			t.Errorf("%s jobs %v hold the job of an agent no feature owns", r.Name, r.Jobs)
		}
	}
}

func TestFeatureRowsSettingValueFromSite(t *testing.T) {
	t.Parallel()

	tuning := *DefaultTuning()
	tuning.IssueKeep = 48 * time.Hour
	cfg := &Config{Features: testManifest().Builtin(), Tuning: tuning}

	values := tuningValues(&cfg.Tuning)
	if values["issue_keep"] != "48h" {
		t.Errorf("issue_keep %q, want 48h", values["issue_keep"])
	}

	if disk := values["disk_classes"]; !strings.HasPrefix(disk, "[{") || strings.Contains(disk, "\n") {
		t.Errorf("disk_classes %q, want a flow-style list on one line", disk)
	}

	for _, r := range featureRows(rolestest.Must(), testManifest(), cfg, map[string]featureState{"issues": {}, "store": {}}, nil) {
		for _, s := range r.Settings {
			if s.Value == "" {
				t.Errorf("%s setting %s has no value", r.Name, s.Key)
			}

			if r.Name == "issues" && s.Key == "issue_keep" && s.Value != "48h" {
				t.Errorf("issues setting %+v, want the site's 48h", s)
			}
		}
	}
}

func TestFeatureRowsProfile(t *testing.T) {
	t.Parallel()

	p := accountPatrol(t)
	p.cfg.Features = map[string]Feature{
		"gated": {Live: []string{"usage-work"}},
		"later": {Ready: []string{"limit-work"}},
		"plain": {},
	}

	noErr(t, p.setFeatures(t.Context(), nil, nil, time.Now()))

	got := map[string]string{}

	p.board.View(func(n *dashboard.Board) {
		for _, r := range n.Features {
			got[r.Name] = r.Profile
		}
	})

	want := map[string]string{"gated": "work", "later": "work", "plain": ""}
	if !maps.Equal(got, want) {
		t.Errorf("profiles %v, want %v", got, want)
	}
}

func TestFeatureCrewItemFeatures(t *testing.T) {
	t.Parallel()

	cases := []struct {
		feature, lead string
		has, lacks    []string
	}{
		{"issues", tracker.RoleSteward, []string{"lead", "architect", "coder", "reviewer", "designer"},
			[]string{tracker.RoleSteward, tracker.RolePatrol}},
		{"tasks", tracker.RoleForeman, []string{"tester", "editor", "planner"}, []string{tracker.RolePatrol}},
		{"reviews", tracker.RoleInspector, []string{"reviewer", "editor"}, []string{tracker.RolePatrol}},
	}

	crews := crewRows()

	for _, c := range cases {
		lead, team := crews[c.feature].Lead, crews[c.feature].Team
		if lead != c.lead {
			t.Errorf("%s lead %q, want %s", c.feature, lead, c.lead)
		}

		for _, r := range c.has {
			if !slices.Contains(team, r) {
				t.Errorf("%s team %v lacks %s", c.feature, team, r)
			}
		}

		for _, r := range c.lacks {
			if slices.Contains(team, r) {
				t.Errorf("%s team %v holds %s", c.feature, team, r)
			}
		}

		if len(uniq(team)) != len(team) {
			t.Errorf("%s team %v repeats a role", c.feature, team)
		}
	}
}

func TestFeatureCrewDeclared(t *testing.T) {
	t.Parallel()

	crews := crewRows()

	for name, want := range map[string][]string{
		"kind": {"tester"}, "app": {"architect", "coder", "designer", "lead", "reviewer"},
		"docker": nil, "errors": nil, "store": {"lead", "reviewer"},
	} {
		if r := crews[name]; r.Lead != "" || !slices.Equal(slices.Sorted(slices.Values(r.Team)), want) {
			t.Errorf("%s crew %q %v, want no lead and %v", name, r.Lead, r.Team, want)
		}
	}
}

// crewRows are the rows of every built-in feature by name.
func crewRows() map[string]web.FeatureRow {
	man := testManifest()
	states := map[string]featureState{}

	for _, name := range man.Names() {
		states[name] = featureState{}
	}

	cfg := &Config{Tuning: *DefaultTuning(), Features: man.Builtin()}
	out := map[string]web.FeatureRow{}

	rows := featureRows(rolestest.Must(), man, cfg, states, nil)
	for i := range rows {
		out[rows[i].Name] = rows[i]
	}

	return out
}

func TestFeatureRowsDuties(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	row := web.FeatureRow{
		Name:  "tasks",
		Seats: []web.FeatureSeat{{Agent: "coder"}, {Agent: "idle"}, {Agent: "user", Verbs: []string{"a"}}},
	}
	web.FillCrew(testManifest(), &row, area.Areas{{
		Agent: tracker.RoleForeman, Deep: 168 * time.Hour, DeepFeature: "tasks",
		Jobs: []area.AgentJob{{Feature: "tasks", Name: "a"}, {Feature: "store", Name: "b"}},
	}})

	want := []web.FeatureDuty{
		{Agent: tracker.RoleForeman, Text: "leads its parts"},
		{Agent: tracker.RoleForeman, Text: "1 job · deep every 7d", Job: "tasks/a"},
		{Agent: "architect", Text: "plans its parts"},
		{Agent: "coder", Text: "codes its parts"},
		{Agent: "reviewer", Text: "reviews its parts"},
		{Agent: "editor", Text: "drafts its parts"},
		{Agent: "tester", Text: "tests its parts"},
		{Agent: "idle", Text: "seat, no commands", Seat: true},
		{Agent: "user", Text: "uses 1 command", Seat: true},
		{Agent: "planner", Text: "plans its tasks"},
	}
	if !slices.Equal(row.Duties, want) {
		t.Errorf("duties %+v, want %+v", row.Duties, want)
	}

	if !slices.Equal(row.Jobs, []string{"tasks/deep"}) {
		t.Errorf("jobs %v, want the deep job listed", row.Jobs)
	}
}

func TestFeatureRowsCrew(t *testing.T) {
	t.Parallel()

	cfg := &Config{Tuning: *DefaultTuning(), Features: testManifest().Builtin()}

	rows := featureRows(rolestest.Must(), testManifest(), cfg, map[string]featureState{"tasks": {Live: true, Ready: true}}, nil)
	if len(rows) != 1 || rows[0].Lead != tracker.RoleForeman || !slices.Contains(rows[0].Team, "tester") {
		t.Errorf("rows %+v, want the foreman leading tasks with the tester in its team", rows)
	}

	states := map[string]featureState{"events": {}, "deps": {}, "plugins": {},
		"tasks": {}}
	got := map[string]web.FeatureRow{}

	for _, r := range featureRows(rolestest.Must(), testManifest(), cfg, states, nil) {
		got[r.Name] = r
	}

	for name, want := range map[string]string{
		"events": "", "deps": "curator", "plugins": "",
		"tasks": tracker.RoleForeman,
	} {
		if got[name].Expert != want {
			t.Errorf("%s expert %q, want %s", name, got[name].Expert, want)
		}
	}

	if slices.Contains(got["deps"].Team, "curator") {
		t.Errorf("deps team %v holds its expert", got["deps"].Team)
	}
}

func TestFillFeatureWork(t *testing.T) {
	t.Parallel()

	d := web.Dashboard{
		Features: []web.FeatureRow{{Name: "tasks"}, {Name: "issues"}, {Name: "security"}, {Name: "store"}},
		Sessions: []web.SessionRow{
			{Name: "item:5:coder:1", Kind: session.KindStep, State: session.StateRunning, Item: "part"},
			{Name: "item:6:coder:1", Kind: session.KindStep, State: session.StateEnded, Item: "part"},
			{Name: "ask:sage:1", Kind: session.KindStep, State: session.StateRunning},
		},
		OtherJobs: []web.Job{{Name: "security/security", Owner: "guard", State: web.JobStateRunning}, {Name: "security/idle", Owner: "guard", State: web.JobStateOK},
			{Name: "store/cards", Owner: "keeper", State: web.JobStateRunning}},
		Ended: []web.EndedRow{{Name: "area:steward:1", Kind: "step", At: 1}, {Name: "ask:sage:2", Kind: "step", At: 9}},
	}

	for i := int64(2); i < 9; i++ {
		d.Ended = append(d.Ended, web.EndedRow{Name: "area:steward:" + strconv.FormatInt(i, 10), Kind: "step", At: i * 10})
	}

	(&Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}).fillFeatureWork(&d)

	rows := map[string]web.FeatureRow{}
	for _, r := range d.Features {
		rows[r.Name] = r
	}

	if got := rows["tasks"].Now; !slices.Equal(got, []string{"item:5:coder:1"}) {
		t.Errorf("tasks now %v", got)
	}

	if got := rows["store"].Now; !slices.Equal(got, []string{"store/cards"}) {
		t.Errorf("store now %v", got)
	}

	if got := rows["security"].Now; !slices.Equal(got, []string{"security/security"}) {
		t.Errorf("security now %v", got)
	}

	recent := rows["issues"].Recent
	if len(recent) != 5 || recent[0].At != 80 || recent[4].At != 40 {
		t.Errorf("issues recent %v, want the five newest first", recent)
	}
}

func TestFeatureLeadMatchesLeaderOf(t *testing.T) {
	t.Parallel()

	itemFeatures := map[string]bool{}

	for _, kind := range tracker.Kinds() {
		name := testManifest().OfItem(kind)
		itemFeatures[name] = true

		if got := testManifest().LeadOf(name); got != tracker.LeaderOf(kind) {
			t.Errorf("%s lead %q, want %q of kind %s", name, got, tracker.LeaderOf(kind), kind)
		}
	}

	for name := range testManifest().Builtin() {
		if !itemFeatures[name] && testManifest().LeadOf(name) != "" {
			t.Errorf("feature %s has lead %q but no item kind", name, testManifest().LeadOf(name))
		}
	}
}

func TestValidateFeatures(t *testing.T) {
	t.Parallel()

	if err := NewConfig(testManifest()).validateFeatures(); err != nil {
		t.Fatalf("tuning.yml: %v", err)
	}

	built := func(change func(map[string]Feature)) *Config {
		c := NewConfig(testManifest())
		change(c.Features)

		return c
	}

	for name, tu := range map[string]*Config{
		"a missing built-in feature": built(func(fs map[string]Feature) { delete(fs, "reviews") }),
		"a cycle": built(func(fs map[string]Feature) {
			fs["page"], fs["issues"] = Feature{Needs: []string{"issues"}}, Feature{Needs: []string{"page"}}
		}),
		"a self need": built(func(fs map[string]Feature) { fs["issues"] = Feature{Needs: []string{"issues"}} }),
	} {
		if err := tu.validateFeatures(); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v, want a config error", name, err)
		}
	}
}

func TestValidateFeaturesNamesCycle(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		change func(map[string]Feature)
		want   string
	}{
		"two features": {func(fs map[string]Feature) {
			fs["docker"], fs["kind"] = Feature{Needs: []string{"kind"}}, Feature{Needs: []string{"docker"}}
		}, "docker → kind → docker"},
		"three": {func(fs map[string]Feature) {
			fs["page"], fs["tasks"] = Feature{Needs: []string{"tasks"}}, Feature{Needs: []string{"page"}}
		}, "tasks → page → tasks"},
		"a self need": {func(fs map[string]Feature) { fs["issues"] = Feature{Needs: []string{"issues"}} }, "issues → issues"},
	} {
		tu := NewConfig(testManifest())
		c.change(tu.Features)

		if err := tu.validateFeatures(); !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "needs cycle "+c.want) {
			t.Errorf("%s: %v, want a config error naming %q", name, err, c.want)
		}
	}
}

func TestFeatureStatesKindFollowsDocker(t *testing.T) {
	t.Parallel()

	fs := localKindFeatures()
	up := []checks.Status{status("internet", checks.Up), status("claude", checks.Up),
		status("work-net", checks.Up), status("docker", checks.Up), status("kind", checks.Up)}

	got := featureStates(fs, up, nil, nil, nil)
	if !got["docker"].Ready || !got["kind"].Ready {
		t.Fatalf("docker %+v, kind %+v, want both ready", got["docker"], got["kind"])
	}

	down := slices.Clone(up)
	down[3] = status("docker", checks.Down)

	got = featureStates(fs, down, nil, nil, nil)
	if got["docker"] != (featureState{Live: true, Holder: "docker"}) || got["kind"] != (featureState{Live: true, Holder: "docker"}) ||
		!got["tasks"].Ready {
		t.Errorf("docker down: docker %+v, kind %+v, tasks %+v, want kind held by docker and tasks ready", got["docker"], got["kind"], got["tasks"])
	}

	kindDown := slices.Clone(up)
	kindDown[4] = status("kind", checks.Down)

	if got = featureStates(fs, kindDown, nil, nil, nil); !got["docker"].Ready || got["kind"].Holder != "kind" {
		t.Errorf("kind down: docker %+v, kind %+v, want docker ready and kind held by kind", got["docker"], got["kind"])
	}
}

func TestFeatureStatesRoleNeed(t *testing.T) {
	t.Parallel()

	set := func(need string) features.Set {
		s := features.Set{
			"prov": {Role: "tracker", Live: []string{"prov"}, Ready: []string{"prov-ready"}},
			"user": {Needs: []string{need}},
		}
		if err := features.ResolveNeeds(s); err != nil {
			t.Fatal(err)
		}

		return s
	}

	for _, c := range []struct {
		name string
		sts  []checks.Status
	}{
		{"all up", []checks.Status{status("prov", checks.Up), status("prov-ready", checks.Up)}},
		{"live down", []checks.Status{status("prov", checks.Down), status("prov-ready", checks.Up)}},
		{"ready down", []checks.Status{status("prov", checks.Up), status("prov-ready", checks.Down)}},
	} {
		byRole := featureStates(set("tracker"), c.sts, nil, nil, nil)["user"]
		byName := featureStates(set("prov"), c.sts, nil, nil, nil)["user"]

		if byRole != byName {
			t.Errorf("%s: a role need is %+v, the provider's name gives %+v", c.name, byRole, byName)
		}
	}
}

func TestBuiltinKindNeedsDocker(t *testing.T) {
	t.Parallel()

	kind := DefaultFeatures(testManifest())["kind"]
	if !slices.Equal(kind.Needs, []string{"docker"}) || kind.Power == nil {
		t.Errorf("built-in kind %+v, want a power block and docker among its needs", kind)
	}
}

func TestPluginsCheckHoldsItsFeature(t *testing.T) {
	t.Parallel()

	got := featureStates(DefaultFeatures(testManifest()), []checks.Status{status("plugins", checks.Down)}, nil, nil, nil)

	if got["plugins"].Ready || got["plugins"].Holder != dispatch.CheckPlugins {
		t.Errorf("plugins %+v, want not ready, held by the plugins check", got["plugins"])
	}

	if !got["plugins"].Live || !got["tasks"].Ready {
		t.Errorf("a behind plugin stops the plugins job %+v or holds tasks %+v", got["plugins"], got["tasks"])
	}
}

func TestFeatureProfileFollowsNeeds(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	useChecks(t, p, "{usage-work: {type: usage, profile: work}, usage-patrol: {type: usage, profile: patrol}}")
	p.cfg.Features = accountFeatures()

	for feature, want := range map[string]string{
		"tasks": "work", "reviews": "work", "issues": "patrol", "docker": "",
	} {
		if got := p.featureProfile(feature); got != want {
			t.Errorf("featureProfile(%s) = %q, want %q", feature, got, want)
		}
	}

	moved := DefaultFeatures(testManifest())
	for gate, sub := range map[string]string{
		"issues": "claude/patrol", "tasks": "claude/patrol", "reviews": "claude/work",
	} {
		f := moved[gate]
		f.Needs = append(slices.Clone(f.Needs), sub)
		moved[gate] = f
	}

	p.cfg.Features, _, _ = WithAccounts(moved, nil, (*session.Profiles)(nil).Names(), DefaultTuning().UsageThreshold)

	for feature, want := range map[string]string{"tasks": "patrol", "reviews": "work"} {
		if got := p.featureProfile(feature); got != want {
			t.Errorf("after the move featureProfile(%s) = %q, want %q", feature, got, want)
		}
	}

	if got := p.cfg.Features["claude/work"].Ready; !slices.Equal(got, []string{"usage-work"}) {
		t.Errorf("claude/work ready = %v, want usage-work", got)
	}
}

func TestIssuesWaitOnNeededProfile(t *testing.T) {
	t.Parallel()

	fs := DefaultFeatures(testManifest())
	f := fs["issues"]
	f.Needs = append(slices.Clone(f.Needs), "claude/work")
	fs["issues"] = f
	fs, _, _ = WithAccounts(fs, nil, (*session.Profiles)(nil).Names(), DefaultTuning().UsageThreshold)

	up := []checks.Status{status("internet", checks.Up), status("claude", checks.Up)}

	for name, c := range map[string]struct {
		down string
		want bool
	}{
		"limit-work holds":    {"limit-work", false},
		"usage-work holds":    {"usage-work", false},
		"limit-patrol is not": {"limit-patrol", true},
	} {
		sts := append(slices.Clone(up), usageDown(c.down))

		if got := featureStates(fs, sts, nil, nil, nil)["issues"]; got.Live && got.Ready != c.want {
			t.Errorf("%s: issues is %+v, want running %v", name, got, c.want)
		}
	}
}

func TestFeaturePowerValidate(t *testing.T) {
	t.Parallel()

	c := NewConfig(testManifest())
	c.Features["vm"] = Feature{Ready: []string{"docker"}, Power: &standby.Power{Start: []string{"vm", "start"}}}

	if err := c.Validate(); !errors.Is(err, standby.ErrConfig) || !strings.Contains(err.Error(), "features.vm") {
		t.Errorf("a power with start and no stop: %v", err)
	}

	c.Features["vm"] = Feature{Ready: []string{"docker"}, Power: &standby.Power{Start: []string{"vm", "start"}, Stop: []string{"vm", "stop"}}}

	if err := c.Validate(); err != nil || c.Features["vm"].Power.StartWait != 3*time.Minute {
		t.Errorf("a whole power: %v, %+v", err, c.Features["vm"].Power)
	}
}

// The features split out of tasks, named by the tests only.
const (
	featureGitlab   = "gitlab"
	featureRollouts = "rollouts"
)

func TestJobSkipsNotLiveFeature(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		job   string
		down  []string
		force bool
		want  int
		// derived holds the plugins feature with work-net, down, on the marketplace's host.
		derived bool
	}{
		"gitlab job, gitlab not live":        {dispatch.JobMRFlows, []string{featureGitlab}, false, 0, false},
		"gitlab job, tasks not live":         {dispatch.JobMRFlows, []string{"tasks"}, false, 1, false},
		"gitlab job, gitlab live":            {dispatch.JobMRFlows, nil, false, 1, false},
		"gitlab job, forced":                 {dispatch.JobMRFlows, []string{featureGitlab}, true, 1, false},
		"plugins job, plugins not live":      {"plugins", []string{"plugins"}, false, 0, false},
		"plugins job, tasks not live":        {"plugins", []string{"tasks"}, false, 1, false},
		"plugins job, forced":                {"plugins", []string{"plugins"}, true, 1, false},
		"plugins job, marketplace host down": {"plugins", nil, false, 0, true},
		"reviews job, reviews not live":      {dispatch.JobReviewMRs, []string{"reviews"}, false, 0, false},
		"reviews job, tasks not live":        {dispatch.JobReviewMRs, []string{"tasks"}, false, 1, false},
	} {
		var ran int

		s := &scheduledJob{name: c.job, run: func(context.Context) error {
			ran++

			return nil
		}}
		p := &Patrol{
			manifest: testManifest(),
			cfg:      &Config{Tuning: *DefaultTuning(), Jobs: map[string]JobConfig{c.job: {Timeout: time.Second}}},
			board:    dashboard.NewKeeper("", testManifest(), testSpecs()), sched: scheduler.New(t.Context()),
		}
		usedRegistry(t, p)

		p.jobs = map[string]*scheduledJob{c.job: s}
		p.board.Update(func(n *dashboard.Board) { n.Jobs[c.job] = &dashboard.JobState{} })
		s.force.Store(c.force)

		for _, f := range c.down {
			p.feat = map[string]featureState{f: {Holder: "internet"}}
		}

		if c.derived {
			fs := DefaultFeatures(testManifest())
			pf := fs["plugins"]
			pf.Needs = append(slices.Clone(pf.Needs), "work-net")
			fs["plugins"] = pf
			p.feat = featureStates(fs, []checks.Status{status("internet", checks.Up), status("work-net", checks.Down)}, nil, nil, nil)
		}

		_ = p.job(s)(t.Context())

		if ran != c.want {
			t.Errorf("%s: ran %d times, want %d", name, ran, c.want)
		}
	}
}

func TestIntakePausedPerFeature(t *testing.T) {
	t.Parallel()

	p := downPatrol(t)
	ctx := t.Context()

	for _, who := range []string{"steward", "foreman", "inspector"} {
		if _, err := p.runCommand(ctx, dispatch.CmdIntake, who+" on"); err != nil {
			t.Fatal(err)
		}
	}

	for kind, want := range map[tracker.Kind]bool{tracker.KindIssue: false, tracker.KindPart: true, tracker.KindReview: true} {
		if got := p.intakePaused(ctx, kind); got != want {
			t.Errorf("work-net down: %s intake paused %v, want %v", kind, got, want)
		}
	}

	if err := p.refuseOffline(dispatch.CmdStart); !errors.Is(err, ErrOffline) {
		t.Errorf("starting a task while tasks is not ready: %v", err)
	}

	if err := p.refuseOffline(cmdReviewTake); !errors.Is(err, ErrOffline) {
		t.Errorf("taking a review while reviews is not ready: %v", err)
	}
}

// logged is the lines patrol said, from the log file p's board appends to; none when it never wrote one.
func logged(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	return string(data)
}

func TestFeatureTransitions(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	log := filepath.Join(t.TempDir(), "patrol.log")
	p.board.SetLog(log)

	ran := map[string]*atomic.Int64{}

	for _, id := range networkIDs() {
		counter := new(atomic.Int64)
		ran[id] = counter

		noErr(t, p.sched.Add(id, func() time.Duration { return time.Hour }, func(context.Context) error {
			counter.Add(1)

			return nil
		}))
	}

	live := featureState{Live: true, Ready: true}
	states := func(gitlab featureState) map[string]featureState {
		return map[string]featureState{featureGitlab: gitlab, "issues": live}
	}
	down := states(featureState{Holder: checks.WorkNet})
	ctx := t.Context()

	noErr(t, p.sayTransitions(ctx, nil, states(live)))
	noErr(t, p.sayTransitions(ctx, states(live), down))
	noErr(t, p.sayTransitions(ctx, down, down))

	p.pauseMu.Lock()
	p.feat = down
	p.pauseMu.Unlock()

	unheld := firstGitlabJob()

	holdGitlab(t, p, unheld)

	noErr(t, p.sayTransitions(ctx, down, states(live)))
	waitGitlabRan(t, ran, unheld)
	noErr(t, p.sched.Stop(ctx))

	text := logged(t, log)
	if got := strings.Count(text, "gitlab held (work-net)"); got != 1 {
		t.Errorf("held said %d times in\n%s", got, text)
	}

	if got := strings.Count(text, "gitlab back, checking"); got != 1 || strings.Contains(text, "issues") {
		t.Errorf("back said %d times, or issues named, in\n%s", got, text)
	}

	for id, counter := range ran {
		if got, want := counter.Load(), gitlabWant(id, unheld); got != want {
			t.Errorf("%s ran %d times, want %d", id, got, want)
		}
	}
}

// featureEvents are the feature.state payloads of feature, oldest first.
func featureEvents(t *testing.T, p *Patrol, feature string) []map[string]string {
	t.Helper()

	events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{FeatureState},
		Payload: map[string]string{"feature": feature}})
	noErr(t, err)

	out := make([]map[string]string, 0, len(events))

	for i := range events {
		if events[i].Actor != "patrol" {
			t.Errorf("actor = %q, want patrol", events[i].Actor)
		}

		var got map[string]string

		noErr(t, json.Unmarshal(events[i].Payload, &got))

		out = append(out, got)
	}

	return out
}

func TestFeatureStateEvents(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	live := featureState{Live: true, Ready: true}
	states := func(tasks featureState) map[string]featureState {
		return map[string]featureState{"tasks": tasks, "issues": live}
	}
	down := states(featureState{Holder: checks.WorkNet})
	other := states(featureState{Holder: "failing"})
	ctx := t.Context()

	noErr(t, p.sayTransitions(ctx, states(live), down))
	noErr(t, p.sayTransitions(ctx, down, other))
	noErr(t, p.sayTransitions(ctx, other, other))
	noErr(t, p.sayTransitions(ctx, other, states(live)))

	want := []map[string]string{
		{"feature": "tasks", "from": "ready", "to": "off", "check": checks.WorkNet},
		{"feature": "tasks", "from": "off", "to": "ready", "check": ""},
	}

	if got := featureEvents(t, p, "tasks"); !reflect.DeepEqual(got, want) {
		t.Errorf("tasks events = %v, want %v", got, want)
	}

	if got := featureEvents(t, p, "issues"); len(got) != 0 {
		t.Errorf("issues events = %v, want none", got)
	}
}

// waitGitlabRan waits until each of gitlab's jobs in ran but skip has run, as Stop drops the staggered starts not yet made.
func waitGitlabRan(t *testing.T, ran map[string]*atomic.Int64, skip ...string) {
	t.Helper()

	testkit.Eventually(t, "every gitlab job ran", func() bool {
		for id, counter := range ran {
			if spec, _ := specOf(id); testManifest().OwnerOfJob(spec.ID) == featureGitlab && !slices.Contains(skip, id) && counter.Load() == 0 {
				return false
			}
		}

		return true
	})
}

// firstGitlabJob is the first network job of the gitlab feature.
func firstGitlabJob() string {
	for _, id := range networkIDs() {
		if spec, _ := specOf(id); testManifest().OwnerOfJob(spec.ID) == featureGitlab {
			return id
		}
	}

	return ""
}

// holdGitlab has jobHeld hold each of gitlab's network jobs but skip while the feature is not live.
func holdGitlab(t *testing.T, p *Patrol, skip ...string) {
	t.Helper()

	for _, id := range networkIDs() {
		spec, _ := specOf(id)
		if testManifest().OwnerOfJob(spec.ID) != featureGitlab || slices.Contains(skip, id) {
			continue
		}

		if !p.jobHeld(&spec, false) {
			t.Errorf("%s not held while gitlab is not live", id)
		}
	}
}

// gitlabWant is how often a gitlab job ran in a test that held every one of them but skip.
func gitlabWant(id string, skip ...string) int64 {
	if spec, _ := specOf(id); testManifest().OwnerOfJob(spec.ID) == featureGitlab && !slices.Contains(skip, id) {
		return 1
	}

	return 0
}

// gitlabPatrol is a patrol whose gitlab feature waits for work-net, with a counter on each network job and a board log.
func gitlabPatrol(t *testing.T) (p *Patrol, log string, ran map[string]*atomic.Int64) {
	t.Helper()

	p = pauseTestPatrol(t)
	p.cfg.Features = map[string]Feature{featureGitlab: {Live: []string{checks.WorkNet}}}
	log = filepath.Join(t.TempDir(), "patrol.log")
	p.board.SetLog(log)

	ran = map[string]*atomic.Int64{}

	for _, id := range networkIDs() {
		counter := new(atomic.Int64)
		ran[id] = counter

		noErr(t, p.sched.Add(id, func() time.Duration { return time.Hour }, func(context.Context) error {
			counter.Add(1)

			return nil
		}))
	}

	return p, log, ran
}

func TestFeatureStatePendingNoMove(t *testing.T) {
	t.Parallel()

	p, log, _ := gitlabPatrol(t)
	ctx := t.Context()
	now := time.Now()

	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Unknown)}, nil, now))

	if p.live(featureGitlab) || p.ready(featureGitlab) {
		t.Error("gitlab is live or ready while its check has not answered")
	}

	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Up)}, nil, now))

	if !p.live(featureGitlab) || !p.ready(featureGitlab) {
		t.Error("gitlab is not ready once its check is up")
	}

	noErr(t, p.sched.Stop(ctx))

	if got := featureEvents(t, p, featureGitlab); len(got) != 0 {
		t.Errorf("gitlab events = %v, want none", got)
	}

	if text := logged(t, log); strings.Contains(text, "held (") || strings.Contains(text, "back, checking") {
		t.Errorf("board says a move in\n%s", text)
	}
}

func TestFeatureStatePendingThenDown(t *testing.T) {
	t.Parallel()

	p, log, _ := gitlabPatrol(t)
	ctx := t.Context()
	now := time.Now()

	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Unknown)}, nil, now))
	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Down)}, nil, now))
	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Down)}, nil, now))
	noErr(t, p.sched.Stop(ctx))

	want := []map[string]string{{"feature": featureGitlab, "from": "ready", "to": "off", "check": checks.WorkNet}}
	if got := featureEvents(t, p, featureGitlab); !reflect.DeepEqual(got, want) {
		t.Errorf("gitlab events = %v, want %v", got, want)
	}

	if got := strings.Count(logged(t, log), "gitlab held (work-net)"); got != 1 {
		t.Errorf("held said %d times, want 1", got)
	}
}

func TestFeatureStatePendingRunsJobs(t *testing.T) {
	t.Parallel()

	p, log, ran := gitlabPatrol(t)
	ctx := t.Context()
	now := time.Now()

	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Unknown)}, nil, now))
	holdGitlab(t, p)
	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Up)}, nil, now))
	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Up)}, nil, now))
	waitGitlabRan(t, ran)
	noErr(t, p.sched.Stop(ctx))

	for id, counter := range ran {
		if got, want := counter.Load(), gitlabWant(id); got != want {
			t.Errorf("%s ran %d times, want %d", id, got, want)
		}
	}

	if text := logged(t, log); strings.Contains(text, "back, checking") {
		t.Errorf("board says back in\n%s", text)
	}

	if len(p.heldJobs) != 0 {
		t.Errorf("held marks left: %v", p.heldJobs)
	}
}

func TestFeatureStatePendingSkipsRanJobs(t *testing.T) {
	t.Parallel()

	p, _, ran := gitlabPatrol(t)
	ctx := t.Context()
	now := time.Now()

	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Unknown)}, nil, now))
	noErr(t, p.setFeatures(ctx, []checks.Status{status(checks.WorkNet, checks.Up)}, nil, now))
	noErr(t, p.sched.Stop(ctx))

	for id, counter := range ran {
		if got := counter.Load(); got != 0 {
			t.Errorf("%s ran %d times, want 0", id, got)
		}
	}
}

func TestJobHeldMarks(t *testing.T) {
	t.Parallel()

	id := firstGitlabJob()
	spec, _ := specOf(id)
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, feat: map[string]featureState{featureGitlab: {Holder: checks.WorkNet}}}
	marked := func() bool {
		p.pauseMu.Lock()
		defer p.pauseMu.Unlock()

		return p.heldJobs[id]
	}

	if !p.jobHeld(&spec, false) || !marked() {
		t.Fatalf("a job of a not live feature: held, marked = false, %v", marked())
	}

	p.pauseMu.Lock()
	delete(p.heldJobs, id)
	p.pauseMu.Unlock()

	if p.jobHeld(&spec, true) || marked() {
		t.Error("a forced run is held or marks the job")
	}

	p.pauseMu.Lock()
	p.feat = map[string]featureState{featureGitlab: {Live: true, Ready: true}}
	p.pauseMu.Unlock()
	p.stopping.Store(true)

	if !p.jobHeld(&spec, false) || marked() {
		t.Error("a stop holds the job without leaving it unmarked")
	}

	p.stopping.Store(false)

	p.pauseMu.Lock()
	p.heldJobs = map[string]bool{id: true}
	p.pauseMu.Unlock()

	if p.jobHeld(&spec, false) || marked() {
		t.Error("a run of a live feature stays held or marked")
	}
}

func TestFeatureStateRestart(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	live := featureState{Live: true, Ready: true}
	off := map[string]featureState{"tasks": {Holder: checks.WorkNet}, "issues": live}
	ctx := t.Context()

	noErr(t, p.sayTransitions(ctx, nil, off))
	noErr(t, p.sayTransitions(ctx, nil, off))

	want := make([]map[string]string, 0, 2)
	want = append(want, map[string]string{"feature": "tasks", "from": "ready", "to": "off", "check": checks.WorkNet})

	if got := featureEvents(t, p, "tasks"); !reflect.DeepEqual(got, want) {
		t.Errorf("after two restarts off: %v, want %v", got, want)
	}

	noErr(t, p.sayTransitions(ctx, nil, map[string]featureState{"tasks": live, "issues": live}))

	want = append(want, map[string]string{"feature": "tasks", "from": "off", "to": "ready", "check": ""})
	if got := featureEvents(t, p, "tasks"); !reflect.DeepEqual(got, want) {
		t.Errorf("after restart ready: %v, want %v", got, want)
	}

	if got := featureEvents(t, p, "issues"); len(got) != 0 {
		t.Errorf("issues events = %v, want none", got)
	}
}

func TestFeatureWord(t *testing.T) {
	t.Parallel()

	for want, s := range map[string]featureState{
		"asleep": {Live: true, Asleep: true},
		"ready":  {Live: true, Ready: true},
		"live":   {Live: true, Holder: "failing"},
		"off":    {Holder: checks.WorkNet},
	} {
		if got := featureWord(s); got != want {
			t.Errorf("featureWord(%+v) = %q, want %q", s, got, want)
		}
	}
}

func TestEveryJobHasOwnerAndFeature(t *testing.T) {
	t.Parallel()

	fs, jobs := DefaultFeatures(testManifest()), DefaultJobs(testManifest(), featurelist.Declarations()...)

	for _, spec := range testSpecs() {
		if _, ok := fs[testManifest().OwnerOfJob(spec.ID)]; !ok {
			t.Errorf("job %s names feature %q, which no feature declares", spec.ID, testManifest().OwnerOfJob(spec.ID))
		}

		if owner := jobs[spec.ID].Owner; agents.Of(owner).Name == "" {
			t.Errorf("job %s names owner %q, which the agent registry lacks", spec.ID, owner)
		}
	}

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	usedRegistry(t, p)

	for _, id := range networkIDs() {
		spec, _ := specOf(id)

		if !slices.Contains(p.networkJobsOf(testManifest().OwnerOfJob(spec.ID)), id) {
			t.Errorf("network job %s is not held by its feature %s", id, testManifest().OwnerOfJob(spec.ID))
		}
	}
}

// rolloutPatrol is pauseTestPatrol with sessions and a running rollout whose one check is due.
func rolloutPatrol(t *testing.T) (p *Patrol, id int64) {
	t.Helper()

	p = pauseTestPatrol(t)
	p.sessions = session.New(p.paths, p.db).WithRoles(rolestest.Must())
	p.release = release.New(p.cfg.releaseConfig(), releaseHost{p}, p.kube, p.paths, p.cards, p.tasks, p.sessions, nil, nil, p.rollouts)
	p.jobs = map[string]*scheduledJob{dispatch.JobRolloutChecks: {name: dispatch.JobRolloutChecks}}

	ctx := t.Context()
	at := time.Now().Add(-time.Minute)

	id, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "x/pictures", Service: "pictures", Env: "stage", Ref: "v1", SHA: "abc"}, nil, at)
	noErr(t, err)
	noErr(t, p.rollouts.Wait(ctx, id))
	noErr(t, p.rollouts.Run(ctx, id, at, []rollouts.Offset{{Name: "smoke"}}))

	return p, id
}

// checkOf is the one check of rollout id.
func checkOf(t *testing.T, p *Patrol, id int64) rollouts.Check {
	t.Helper()

	o, err := p.rollouts.Get(t.Context(), id)
	noErr(t, err)

	return o.Checks[0]
}

func TestFeatureDownRequeuesRolloutChecks(t *testing.T) {
	t.Parallel()

	p, id := rolloutPatrol(t)
	ctx := t.Context()
	live := featureState{Live: true, Ready: true}
	down := featureState{Holder: checks.WorkNet}
	states := func(rollouts, issues, reviews featureState) map[string]featureState {
		return map[string]featureState{featureRollouts: rollouts, "issues": issues, "reviews": reviews}
	}
	start := func() {
		t.Helper()
		noErr(t, p.rollouts.Start(ctx, id, "smoke", time.Now()))
	}

	start()
	noErr(t, p.sayTransitions(ctx, states(live, live, live), states(live, down, down)))

	if c := checkOf(t, p, id); c.StartedAt == 0 {
		t.Error("issues and reviews going down requeued the rollout check")
	}

	noErr(t, p.sayTransitions(ctx, states(live, down, down), states(down, down, down)))

	if c := checkOf(t, p, id); c.StartedAt != 0 || c.Attempts != 0 {
		t.Errorf("rollouts going down left the rollout check %+v", c)
	}

	start()
	noErr(t, p.sayTransitions(ctx, states(down, down, down), states(down, down, down)))

	if c := checkOf(t, p, id); c.StartedAt == 0 {
		t.Error("rollouts staying down requeued the rollout check again")
	}

	noErr(t, p.sayTransitions(ctx, nil, states(down, live, live)))

	if c := checkOf(t, p, id); c.StartedAt != 0 {
		t.Errorf("a startup with rollouts down left the rollout check %+v", c)
	}
}

func TestRolloutChecksWaitForTasks(t *testing.T) {
	t.Parallel()

	p, id := rolloutPatrol(t)
	ctx := t.Context()

	p.feat = map[string]featureState{featureRollouts: {Holder: checks.WorkNet}}
	noErr(t, p.refreshRolloutChecks(ctx))

	if c := checkOf(t, p, id); c.Attempts != 0 {
		t.Fatalf("a check started while rollouts was not live: %+v", c)
	}

	p.feat = map[string]featureState{featureRollouts: {Live: true, Ready: true}}
	_ = p.refreshRolloutChecks(ctx)

	if c := checkOf(t, p, id); c.Attempts != 1 {
		t.Errorf("no check started while rollouts was live: %+v", c)
	}
}

func TestAutostartWaitsForTasks(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	log := filepath.Join(t.TempDir(), "patrol.log")
	p.board.SetLog(log)

	var startable string

	p.board.View(func(n *dashboard.Board) { startable = n.Statuses.Startable[0] })

	_, err := p.db.ExecContext(t.Context(), `INSERT INTO jira_issue (key, status, summary, open) VALUES ('DEMO-9', ?, 's', 1)`, startable)
	noErr(t, err)

	// A task-start check that fails makes a try visible without launching a session.
	gate, err := config.ReadOptional(&config.YAML{Strict: true, Data: []byte(
		"checks: {gate: {type: cmd, run: ['false'], before: [task-start], on_fail: stop}}\n")}, "checks", new(checks.Config))
	noErr(t, err)
	p.tasks.SetChecks(gate)

	_, err = p.runCommand(t.Context(), dispatch.CmdIntake, "foreman on")
	noErr(t, err)

	p.feat = map[string]featureState{"tasks": {Live: true, Holder: checks.WorkNet}}
	p.autostart(t.Context())

	if _, err = os.Stat(log); err == nil && strings.Contains(logged(t, log), "foreman") {
		t.Errorf("autostart took work while tasks was not ready\n%s", logged(t, log))
	}

	p.feat = map[string]featureState{"tasks": {Live: true, Ready: true}}
	p.autostart(t.Context())

	if !strings.Contains(logged(t, log), "foreman") {
		t.Error("autostart did not try while tasks was ready")
	}
}

func TestOffLocalFeatureHolder(t *testing.T) {
	t.Parallel()

	fs := DefaultFeatures(testManifest())
	fs["sample"] = Feature{}
	fs["dependent"] = Feature{Needs: []string{"sample"}}

	got := featureStates(fs, nil, nil, map[string]string{"sample": "build: undefined: x"}, nil)

	want := featureState{Holder: "build: undefined: x"}
	if got["sample"] != want || got["dependent"] != (featureState{Holder: want.Holder}) {
		t.Errorf("sample = %+v, dependent = %+v; want both held by the why", got["sample"], got["dependent"])
	}

	if got["tasks"].Holder != "" || !got["tasks"].Live {
		t.Errorf("a built-in feature is held: %+v", got["tasks"])
	}
}

func TestFeatureStatesLocalUnready(t *testing.T) {
	t.Parallel()

	fs := DefaultFeatures(testManifest())
	fs["sample"] = Feature{}
	fs["dependent"] = Feature{Needs: []string{"sample"}}

	got := featureStates(fs, nil, nil, nil, map[string]string{"sample": "drift"})

	if want := (featureState{Live: true, Holder: "drift"}); got["sample"] != want {
		t.Errorf("sample = %+v, want %+v", got["sample"], want)
	}

	if want := (featureState{Live: true, Holder: "drift"}); got["dependent"] != want {
		t.Errorf("dependent = %+v, want %+v", got["dependent"], want)
	}

	if !got["tasks"].Ready || got["tasks"].Holder != "" {
		t.Errorf("a built-in feature is held: %+v", got["tasks"])
	}

	got = featureStates(fs, nil, nil, map[string]string{"sample": "build failed"}, map[string]string{"sample": "drift"})

	if want := (featureState{Holder: "build failed"}); got["sample"] != want {
		t.Errorf("an off why must win: sample = %+v, want %+v", got["sample"], want)
	}
}

// localFactories registers the test factories once: sample works, failing errs, refused returns an entry SetLocal refuses.
var localFactories sync.Once

func registerLocal() {
	localFactories.Do(func() {
		localfeatures.Register("sample", func(opts *yaml.Node, host localfeatures.Host) (*localfeatures.Feature, error) {
			var o struct {
				N int `yaml:"n"`
			}

			if err := opts.Decode(&o); err != nil || o.N < 0 {
				return nil, errLocalOptions
			}

			sampleHold = host.Hold

			return &localfeatures.Feature{
				Entry: features.Feature{What: "a sample", Jobs: []string{"sample/tick", "sample/idle"}},
				Module: features.Module{
					Jobs: []features.Job{
						{ID: "sample/tick", Class: features.JobClassLocal, Label: "Sample", Run: func(context.Context) error { return nil }},
						{ID: "sample/idle", Class: features.JobClassLocal, Label: "Idle", Run: func(context.Context) error { return nil }},
					},
					Commands: []features.Command{{Name: "sample-ping", Run: func(context.Context, string) (bool, error) { return false, nil }}},
					Sections: []features.BoardSection{features.PageSection("sample", func(context.Context) []features.PageRow {
						return []features.PageRow{sampleRow}
					})},
					Sidebar: func(context.Context) []features.SidebarRow {
						sampleSidebarCalls.Add(1)

						return []features.SidebarRow{{Tone: features.ToneWork, Text: "sample", Command: "sample-ping"}}
					},
				},
				Paces: map[string]localfeatures.Pace{"sample/tick": {Every: time.Minute, Timeout: 10 * time.Second}},
			}, nil
		})
		localfeatures.Register("breaking", func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) {
			return &localfeatures.Feature{
				Entry: features.Feature{What: "jobs that break", Jobs: []string{"breaking/fails", "breaking/panics"}},
				Module: features.Module{Jobs: []features.Job{
					{ID: "breaking/fails", Class: features.JobClassLocal, Label: "Fails", Run: func(context.Context) error { return errLocalOptions }},
					{ID: "breaking/panics", Class: features.JobClassLocal, Label: "Panics", Run: func(context.Context) error { panic("boom") }},
				}},
				Paces: map[string]localfeatures.Pace{
					"breaking/fails":  {Every: time.Minute, Timeout: 10 * time.Second},
					"breaking/panics": {Every: time.Minute, Timeout: 10 * time.Second},
				},
			}, nil
		})
		localfeatures.Register("failing", func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) {
			return nil, errLocalOptions
		})
		localfeatures.Register("refused", func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) {
			return &localfeatures.Feature{Entry: features.Feature{Expert: "guard"}}, nil
		})
		localfeatures.Register("panicking", func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) {
			panic("boom")
		})
		localfeatures.Register("empty", func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) {
			return nil, nil //nolint:nilnil // the case under test: no feature and no error
		})
		localfeatures.Register("bare", func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) {
			return &localfeatures.Feature{Entry: features.Feature{What: "no jobs"}}, nil
		})
		localfeatures.Register("granted", func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) {
			send := features.PageCommand("granted-send", features.Field("what", features.ArgWord))
			send.Run = func(_ context.Context, arg string) (bool, error) {
				return false, fmt.Errorf("%w: sent %s", errLocalOptions, arg)
			}

			return &localfeatures.Feature{
				Entry: features.Feature{What: "sends", Caps: []features.Capability{features.CapGitPush}},
				Module: features.Module{
					Commands: []features.Command{send, {Name: "granted-all", Run: func(context.Context, string) (bool, error) { return false, nil }}},
					Pins: []features.Pin{{
						Name: "outbox", Sizes: []string{"1x1"},
						Build: func(context.Context, string) (features.PinBody, error) { return features.PinBody{}, nil },
					}},
					Sidebar: func(context.Context) []features.SidebarRow {
						return []features.SidebarRow{{Text: "send all", Command: "granted-all"}}
					},
				},
			}, nil
		})
	})
}

// grantedPatrol is a patrol with the local feature granted loaded from the config text.
func grantedPatrol(t *testing.T, text string) *Patrol {
	t.Helper()

	p := localPatrol(t)

	cfg, err := read(t, text)
	if err != nil {
		t.Fatal(err)
	}

	p.cfg = cfg
	p.loadLocal(t.Context())

	if !p.manifest.IsLocal("granted") {
		t.Fatalf("granted did not join: %v", p.offLocal())
	}

	return p
}

func TestLocalAllowReachesEntry(t *testing.T) { //nolint:paralleltest // the local factories are process-wide
	p := grantedPatrol(t, "granted: {enable: true, allow: [git.push]}\n")

	if got := p.cfg.Features["granted"].Allowed; !slices.Equal(got, []features.Capability{features.CapGitPush}) {
		t.Errorf("allowed = %v, want git.push", got)
	}

	if why, ok := p.offLocal()["granted"]; ok {
		t.Errorf("off: %s", why)
	}

	if _, ok := p.Pin("granted", "outbox"); !ok || len(p.manifest.WidgetsOf("granted")) != 1 {
		t.Error("the feature's own pin did not join")
	}
}

func TestRunCommandNeedsGrant(t *testing.T) { //nolint:paralleltest // the local factories are process-wide
	args := map[string]any{"what": "x"}

	for _, c := range []struct{ text, off, why string }{
		{text: "granted: {enable: true, allow: [git.push]}\n"},
		{text: "granted: {enable: true}\n", why: "granted lacks git.push: allow it in config.yml under granted.allow"},
		{text: "granted: {enable: true, allow: [git.push]}\n", off: "granted", why: "turned off by you: granted"},
	} {
		p := grantedPatrol(t, c.text)
		p.feat = map[string]featureState{"granted": {OffBy: c.off}}

		if got := p.CommandWhy("granted", "granted-send", args); got != c.why {
			t.Errorf("why = %q, want %q", got, c.why)
		}

		if rows := p.sidebarRows(t.Context()); (len(rows) == 1) != (c.why == "") {
			t.Errorf("sidebar rows %+v while the command's why is %q", rows, c.why)
		}

		_, err := p.runCommand(t.Context(), "granted-send", "x")

		want := cmp.Or(c.why, "refused the options: sent x")
		if err == nil || err.Error() != want {
			t.Errorf("run = %v, want %q", err, want)
		}

		if c.why != "" {
			continue
		}

		for _, bad := range []struct {
			cmd  string
			args map[string]any
		}{{"granted-send", nil}, {"granted-all", nil}, {"feature", args}, {"nothing", nil}} {
			if got := p.CommandWhy("granted", bad.cmd, bad.args); got == "" {
				t.Errorf("%s %v may run from a pin of granted", bad.cmd, bad.args)
			}
		}
	}
}

var errLocalOptions = errors.New("refused the options")

// sampleRow is the one row of the sample feature's page section.
var sampleRow = features.PageRow{Tone: features.ToneWork, Text: "sample row", Link: "https://example.test/s", Detail: "detail"}

// sampleSidebarCalls counts the sample feature's own Sidebar calls.
var sampleSidebarCalls atomic.Int32

// sampleHold is the Hold the last sample factory call received.
var sampleHold func(why string)

// localPatrol is a patrol over the rows, which test factories answer; the test's end clears the local set.
func localPatrol(t *testing.T, rows ...localfeatures.Row) *Patrol {
	t.Helper()
	registerLocal()

	cfg := NewConfig(testManifest())
	cfg.LocalFeatures = rows

	p := &Patrol{
		manifest: testManifest(),
		cfg:      cfg,
		paths:    &paths.Paths{Root: t.TempDir()},
		sessions: session.New(nil, nil).WithRoles(rolestest.Must()),
		board:    dashboard.NewKeeper("", testManifest(), jobSpecs()), jobs: map[string]*scheduledJob{},
	}

	return p
}

func localRow(name string, enable bool) localfeatures.Row {
	return localfeatures.Row{Enable: enable, Name: name, Options: map[string]any{"n": 1}}
}

func TestLoadLocalJoinsPatrol(t *testing.T) { //nolint:paralleltest // the sample factory and its Hold are process-wide
	p := localPatrol(t, localRow("sample", true), localRow("failing", false))
	p.loadLocal(t.Context())

	checkLocalSet(t, p)
	checkLocalJob(t, p)
	checkLocalSidebar(t, p)
	checkLocalSection(t, p)

	if got := p.manifest.OwnerOfEvent("sample.x"); got != "sample" {
		t.Errorf("the feature's events are owned by %q", got)
	}

	if off := p.offLocal(); len(off) != 0 {
		t.Errorf("off = %v, want none: a disabled row is not loaded", off)
	}
}

func TestLocalHoldReachesFeatureState(t *testing.T) { //nolint:paralleltest // the sample factory and its Hold are process-wide
	p := localPatrol(t, localRow("sample", true))
	p.loadLocal(t.Context())

	if sampleHold == nil {
		t.Fatal("the factory got no Hold")
	}

	sampleHold("drift line\nsecond line")

	got := featureStates(p.cfg.Features, nil, nil, p.offLocal(), p.heldLocal())["sample"]
	if want := (featureState{Live: true, Holder: "drift line"}); got != want {
		t.Errorf("held: sample = %+v, want %+v", got, want)
	}

	sampleHold("")

	got = featureStates(p.cfg.Features, nil, nil, p.offLocal(), p.heldLocal())["sample"]
	if !got.Live || !got.Ready || got.Holder != "" {
		t.Errorf("cleared: sample = %+v, want live and ready", got)
	}
}

// liveLocalPatrol is a patrol with a journal over the local rows, loaded, whose journal says feature name is live.
func liveLocalPatrol(t *testing.T, name string, rows ...localfeatures.Row) *Patrol {
	t.Helper()
	registerLocal()

	p := pauseTestPatrol(t)
	p.cfg.LocalFeatures = rows
	p.jobs = map[string]*scheduledJob{}

	p.loadLocal(t.Context())

	_, err := journal.Record(t.Context(), p.db, &journal.Event{Kind: FeatureState, Actor: "patrol",
		Payload: journal.JSON(featureMove{Feature: name, From: wordReady, To: wordLive})})
	noErr(t, err)

	return p
}

// localPending is the Pending flag of the feature's state after one setFeatures.
func localPending(t *testing.T, p *Patrol, name string) bool {
	t.Helper()

	noErr(t, p.setFeatures(t.Context(), nil, nil, time.Now()))

	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	return p.feat[name].Pending
}

func TestLocalPendingUntilHold(t *testing.T) { //nolint:paralleltest // the sample factory and its Hold are process-wide
	p := liveLocalPatrol(t, "sample", localRow("sample", true))

	if !localPending(t, p, "sample") {
		t.Error("sample is not pending before its Hold answered")
	}

	if got := featureEvents(t, p, "sample"); len(got) != 1 {
		t.Fatalf("events before Hold = %v, want only the seeded one", got)
	}

	sampleHold("drift")

	if localPending(t, p, "sample") {
		t.Error("sample is still pending after its Hold answered")
	}

	if got := featureEvents(t, p, "sample"); len(got) != 1 {
		t.Errorf("events after Hold = %v, want only the seeded one", got)
	}
}

func TestLocalPendingClearHoldJournals(t *testing.T) { //nolint:paralleltest // the sample factory and its Hold are process-wide
	p := liveLocalPatrol(t, "sample", localRow("sample", true))

	if !localPending(t, p, "sample") {
		t.Error("sample is not pending before its Hold answered")
	}

	sampleHold("")

	if localPending(t, p, "sample") {
		t.Error("sample is still pending after an empty Hold")
	}

	got := featureEvents(t, p, "sample")
	if len(got) != 2 || got[1]["from"] != wordLive || got[1]["to"] != wordReady {
		t.Errorf("events = %v, want the seeded one and one live to ready", got)
	}
}

func TestLocalPendingEndsAfterFirstJobRun(t *testing.T) { //nolint:paralleltest // the sample factory and its Hold are process-wide
	p := liveLocalPatrol(t, "sample", localRow("sample", true))

	if !localPending(t, p, "sample") {
		t.Error("sample is not pending before its first job run")
	}

	p.runScheduledJob(t.Context(), p.jobs["sample/tick"], false)

	if localPending(t, p, "sample") {
		t.Error("sample is still pending after its first job run")
	}
}

func TestLocalJobFailureJournals(t *testing.T) {
	p := liveLocalPatrol(t, "breaking", localRow("breaking", true))
	p.board.SetJournal(p.db)
	p.board.SetDescribe(func(context.Context, string) error { return nil })
	t.Chdir(t.TempDir()) // the test board has no status path, so Publish writes into the cwd

	p.runScheduledJob(t.Context(), p.jobs["breaking/fails"], false)
	p.runScheduledJob(t.Context(), p.jobs["breaking/panics"], false)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		p.board.Publish(ctx)
	}()

	defer func() {
		cancel()
		<-done
	}()

	testkit.Eventually(t, "a patrol.error for each breaking job", func() bool {
		events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{dashboard.EventError}})
		noErr(t, err)

		keys := map[string]bool{}

		for i := range events {
			var e struct {
				Key string `json:"key"`
			}

			noErr(t, json.Unmarshal(events[i].Payload, &e))
			keys[e.Key] = true
		}

		return keys["job:breaking/fails"] && keys["job:breaking/panics"]
	})
}

func TestPinPushReachesSidebar(t *testing.T) {
	t.Parallel()

	p := &Patrol{board: dashboard.NewKeeper(filepath.Join(t.TempDir(), "patrol.json"), testManifest(), nil)}

	var word, sent atomic.Value

	word.Store("before the push")
	sent.Store("")
	p.board.SetDescribe(func(_ context.Context, d string) error {
		sent.Store(d)

		return nil
	})
	p.board.SetSidebarRows(func(context.Context) []features.SidebarRow {
		text, _ := word.Load().(string)

		return []features.SidebarRow{{Feature: "docker", Text: text, Route: "patrol/feature/docker", Entry: true}}
	})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		p.board.Publish(ctx)
	}()

	defer func() {
		cancel()
		<-done
	}()

	published := func(want string) {
		t.Helper()

		testkit.Eventually(t, "a sidebar with "+want, func() bool {
			got, _ := sent.Load().(string)

			return strings.Contains(got, want)
		})
	}

	p.board.Republish()
	published("before the push")
	word.Store("after the push")
	p.Push(features.KeyPins, features.KeyPinCatalog)
	published("after the push")
}

func TestLocalWithoutJobsNotPending(t *testing.T) { //nolint:paralleltest // the sample factory and its Hold are process-wide
	p := liveLocalPatrol(t, "bare", localRow("bare", true))

	if w := p.waitingLocal(); len(w) != 0 {
		t.Errorf("waiting = %v, want none", w)
	}

	if localPending(t, p, "bare") {
		t.Error("a local feature without jobs is pending")
	}
}

func TestLoadLocalOffWhys(t *testing.T) { //nolint:paralleltest // the sample factory and its Hold are process-wide
	localfeatures.MarkOff("marked", "marked.go:3: undefined: x")

	p := localPatrol(t, localRow("marked", true), localRow("unregistered", true), localRow("failing", true), localRow("refused", true),
		localRow("panicking", true), localRow("empty", true))
	p.loadLocal(t.Context())

	off := p.offLocal()

	for name, want := range map[string]string{
		"marked": "undefined: x", "unregistered": "not compiled", "failing": "refused the options", "refused": "built-in manifest",
		"panicking": "boom", "empty": "returned no feature",
	} {
		if !strings.Contains(off[name], want) {
			t.Errorf("%s: why %q lacks %q", name, off[name], want)
		}

		if _, ok := p.modules().Job(name + "/tick"); ok || p.manifest.OwnerOfEvent(name+".x") != "" {
			t.Errorf("%s joined although it is off", name)
		}

		if s := featureStates(p.cfg.Features, nil, nil, off, nil)[name]; s.Live || s.Holder != off[name] {
			t.Errorf("%s: state %+v, want not live, held by its why", name, s)
		}
	}

	if len(p.manifest.LocalNames()) != 0 {
		t.Errorf("local names %v, want none", p.manifest.LocalNames())
	}
}

// checkLocalSet expects the sample in the manifest set and the registry.
func checkLocalSet(t *testing.T, p *Patrol) {
	t.Helper()

	if _, ok := p.cfg.Features["sample"]; !ok || !slices.Equal(p.manifest.LocalNames(), []string{"sample"}) {
		t.Errorf("sample is not in the manifest set: %v", p.manifest.LocalNames())
	}

	if j, ok := p.modules().Job("sample/tick"); !ok || p.manifest.OwnerOfJob(j.ID) != "sample" {
		t.Errorf("the registry lacks sample/tick: %+v", j)
	}

	if _, ok := p.modules().Command("sample-ping"); !ok {
		t.Error("the registry lacks sample-ping")
	}
}

// checkLocalSidebar expects the sample's row from one direct, in-process Sidebar call per SidebarRows call.
func checkLocalSidebar(t *testing.T, p *Patrol) {
	t.Helper()

	sampleSidebarCalls.Store(0)

	want := features.SidebarRow{Feature: "sample", Key: "f:sample:#0", Tone: features.ToneWork, Text: "sample", Command: "sample-ping"}

	for i := 1; i <= 2; i++ {
		if rows := p.sidebarRows(t.Context()); !reflect.DeepEqual(rows, []features.SidebarRow{want}) {
			t.Errorf("call %d: sidebar rows = %+v, want %+v", i, rows, want)
		}

		if got := sampleSidebarCalls.Load(); int(got) != i {
			t.Errorf("after %d SidebarRows calls the feature's Sidebar ran %d times", i, got)
		}
	}
}

// checkLocalSection expects the sample's page section under local_sample on the patrol route, building the sample row.
func checkLocalSection(t *testing.T, p *Patrol) {
	t.Helper()

	secs := p.modules().Sections()
	for i := range secs {
		s := &secs[i]
		if s.Key != "local_sample" {
			continue
		}

		got, err := s.Build(t.Context())
		if rows, ok := got.([]features.PageRow); err != nil || !ok || !slices.Equal(rows, []features.PageRow{sampleRow}) || !slices.Equal(s.Routes, []string{"patrol"}) {
			t.Errorf("section local_sample: routes %v, rows %+v, err %v", s.Routes, got, err)
		}

		return
	}

	t.Error("the registry lacks the section local_sample")
}

// checkLocalJob expects the sample's job in the job table and on the board, paced as its factory said.
func checkLocalJob(t *testing.T, p *Patrol) {
	t.Helper()

	if job := p.jobs["sample/tick"]; job == nil || job.interval() != time.Minute || p.cfg.Jobs["sample/tick"].Timeout != 10*time.Second {
		t.Errorf("sample/tick is not paced as its factory said: %+v", p.cfg.Jobs["sample/tick"])
	}

	if job := p.jobs["sample/idle"]; job == nil || job.interval() != DefaultTuning().LocalEvery || p.cfg.Jobs["sample/idle"].Timeout != localTimeout {
		t.Errorf("sample/idle, with no pace, is not 10m and 1m: %+v", p.cfg.Jobs["sample/idle"])
	}

	p.board.View(func(n *dashboard.Board) {
		if n.Jobs["sample/tick"] == nil || n.Jobs["sample/tick"].Owner != patrolName {
			t.Errorf("the board lacks the job: %+v", n.Jobs["sample/tick"])
		}
	})
}

func TestLoadLocalRefusesConfigName(t *testing.T) { //nolint:paralleltest // the sample factory and its Hold are process-wide
	p := localPatrol(t, localRow("sample", true))
	p.cfg.Features["sample"] = Feature{What: "from config"}

	p.loadLocal(t.Context())

	if why := p.offLocal()["sample"]; !strings.Contains(why, "already has a feature") {
		t.Errorf("why = %q", why)
	}

	if p.cfg.Features["sample"].What != "from config" || len(p.manifest.LocalNames()) != 0 {
		t.Errorf("config's feature changed: %+v, local %v", p.cfg.Features["sample"], p.manifest.LocalNames())
	}
}

func TestFeatureUnknownNeedHeld(t *testing.T) {
	t.Parallel()

	fs := map[string]Feature{
		"orphan": {Needs: []string{"nosuch"}},
		"child":  {Needs: []string{"orphan"}},
		"plain":  {},
	}
	want := featureState{Holder: "config: unknown need nosuch"}

	got := featureStates(fs, nil, nil, nil, nil)
	if got["orphan"] != want || got["child"] != want {
		t.Errorf("orphan %+v, child %+v, want both %+v", got["orphan"], got["child"], want)
	}

	if !got["plain"].Live {
		t.Errorf("plain %+v, want live", got["plain"])
	}
}

func TestUnknownNeedJournalsOnce(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)
	p.cfg = NewConfig(testManifest())
	p.cfg.Features = map[string]Feature{"orphan": {Needs: []string{"nosuch"}}}

	for range 2 {
		noErr(t, p.setFeatures(t.Context(), nil, nil, time.Now()))
	}

	got := events()
	if len(got) != 1 || got[0].Text != "config: unknown need nosuch" {
		t.Fatalf("events %+v, want one for the unknown need", got)
	}

	p.board.View(func(n *dashboard.Board) {
		if n.Problems["feature-need:nosuch"] == nil {
			t.Errorf("problems %v lack the unknown need", n.Problems)
		}
	})

	p.cfg.Features = map[string]Feature{"orphan": {}}
	noErr(t, p.setFeatures(t.Context(), nil, nil, time.Now()))

	p.board.View(func(n *dashboard.Board) {
		if n.Problems["feature-need:nosuch"] != nil {
			t.Errorf("problems %v keep the dropped need", n.Problems)
		}
	})
}

func TestSwitchedFeatureHoldsItsJobs(t *testing.T) {
	t.Parallel()

	id := firstGitlabJob()
	spec, _ := specOf(id)
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, feat: map[string]featureState{featureGitlab: {OffBy: featureGitlab}}}

	if !p.jobHeld(&spec, true) {
		t.Error("a forced run of a switched-off feature's job passes")
	}

	p.pauseMu.Lock()
	marked := p.heldJobs[id]
	p.pauseMu.Unlock()

	if !marked {
		t.Error("a switched-off feature's job is not marked held, so turning it on cannot run it")
	}
}

func TestSwitchedOffFeatureRefusesItsCommandsAndAutoRuns(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	agent := p.cfg.Areas[0].Agent
	owner := testManifest().OwnerOfAgent(agent)

	if p.areaRunner().AutoRunHeld(agent, area.KindDeep) {
		t.Fatal("a run is held with the feature on")
	}

	p.feat = map[string]featureState{owner: {OffBy: owner}}

	if !p.areaRunner().AutoRunHeld(agent, area.KindDeep) || !p.areaRunner().AutoRunHeld(agent, area.KindCall) || p.areaRunner().AutoRunHeld(agent, area.KindMessage) {
		t.Error("a switched-off feature holds the auto runs of its agent, not a message to it")
	}

	p2 := p
	p2.modOnce.Do(func() { p2.mods = testRegistry(t) })
	p2.feat = map[string]featureState{docker.Name: {OffBy: docker.Name}}

	if _, rerr := p2.runCommand(ctx, docker.CmdPower, "on docker"); rerr == nil || !strings.Contains(rerr.Error(), "turned off by you: docker") {
		t.Errorf("a command of a switched-off feature: %v", rerr)
	}
}

func TestLacksHoldFeature(t *testing.T) {
	t.Parallel()

	p := &Patrol{manifest: testManifest(), cfg: &Config{Features: map[string]features.Feature{"a": {}, "b": {}}}}
	p.lacks = func() []features.Lack {
		return []features.Lack{{Feature: "a", Verb: "issue add", By: "session:rollout"}}
	}

	got := featureStates(p.cfg.Features, nil, nil, p.offLocal(), p.heldLocal())
	if a := got["a"]; a.Live || !strings.Contains(a.Holder, "issue add") || !strings.Contains(a.Holder, "session:rollout") {
		t.Errorf("a = %+v, want not live and a holder naming verb and grantee", a)
	}

	if !got["b"].Live {
		t.Errorf("b = %+v, want live", got["b"])
	}
}

func TestLocalLacksHoldFeature(t *testing.T) {
	t.Parallel()

	entry := features.Feature{
		What: "x", Jobs: []string{"mine/tick"}, Publishes: features.Kinds("mine.*"),
		Requires: []features.Require{{Verb: "no such verb", By: "session:rollout"}},
	}
	p, events := sidebarErrorPatrol(t)

	if err := p.manifest.SetLocal(features.Set{"mine": entry}); err != nil {
		t.Fatal(err)
	}

	p.cfg.Features = map[string]features.Feature{"mine": entry}

	off := p.offLocal()["mine"]
	if !strings.HasPrefix(off, "access:") || !strings.Contains(off, "no such verb") || !strings.Contains(off, "session:rollout") {
		t.Errorf("offLocal = %q, want an access reason naming verb and grantee", off)
	}

	p.reportLacks(t.Context())

	if list := events(); len(list) != 1 || !strings.Contains(list[0].Text, "no such verb") || !strings.Contains(list[0].Text, "feature mine") {
		t.Errorf("events = %+v, want one error naming the verb and feature", list)
	}

	if _, ok := p.board.Cause("access:mine:no such verb"); !ok {
		t.Error("the lack is not among the Garage causes")
	}
}

func TestReportLacksRecordsError(t *testing.T) {
	t.Parallel()

	p, events := sidebarErrorPatrol(t)
	p.lacks = func() []features.Lack {
		return []features.Lack{{Feature: "a", Verb: "issue add", By: "session:rollout"}}
	}

	p.reportLacks(t.Context())

	list := events()
	if len(list) != 1 || !strings.Contains(list[0].Text, "issue add") || !strings.Contains(list[0].Text, "feature a") {
		t.Errorf("events = %+v, want one error naming the verb and feature", list)
	}

	if _, ok := p.board.Cause("access:a:issue add"); !ok {
		t.Error("the lack is not among the Garage causes")
	}
}

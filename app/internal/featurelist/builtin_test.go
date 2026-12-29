package featurelist_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"patrol/internal/agents"
	"patrol/internal/dashboard"
	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/icon"
	"patrol/internal/jobrun"
	"patrol/internal/patrol"
	"patrol/internal/repotest"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

// scriptIDs are the FEATURE/NAME of every script under scripts/jobs.
func scriptIDs(t *testing.T) []string {
	t.Helper()

	root := repotest.Path("scripts", "jobs")

	dirs, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}

	var ids []string

	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}

		files, err := os.ReadDir(filepath.Join(root, dir.Name()))
		if err != nil {
			t.Fatal(err)
		}

		for _, file := range files {
			if !file.IsDir() {
				ids = append(ids, dir.Name()+"/"+file.Name())
			}
		}
	}

	if len(ids) == 0 {
		t.Fatal("scripts/jobs holds no script")
	}

	return ids
}

type ownership struct {
	kind  string
	list  func(*features.Feature) []string
	owned []string // each has exactly one owner
	known []string // each a feature lists is one of these
	owner func(string) string
	match func(entry, name string) bool // nil: equal
}

func (o *ownership) checkOwned(t *testing.T, name string, got []string) {
	t.Helper()

	switch {
	case len(got) != 1:
		t.Errorf("%s %s is owned by %v, want exactly one feature", o.kind, name, got)
	case o.owner != nil && o.owner(name) != got[0]:
		t.Errorf("%s %s: lookup says %q, manifest says %q", o.kind, name, o.owner(name), got[0])
	}
}

func (o *ownership) matcher() func(entry, name string) bool {
	if o.match == nil {
		return func(entry, name string) bool { return entry == name }
	}

	return o.match
}

func (o *ownership) ownersOf(set features.Set, name string) []string {
	var out []string

	match := o.matcher()

	for _, feature := range slices.Sorted(maps.Keys(set)) {
		f := set[feature]
		if slices.ContainsFunc(o.list(&f), func(entry string) bool { return match(entry, name) }) {
			out = append(out, feature)
		}
	}

	return out
}

func (o *ownership) check(t *testing.T, set features.Set) {
	t.Helper()

	match := o.matcher()

	for _, name := range o.owned {
		o.checkOwned(t, name, o.ownersOf(set, name))
	}

	for feature := range set {
		f := set[feature]

		for _, name := range o.list(&f) {
			if name != "" && !slices.ContainsFunc(o.known, func(known string) bool { return match(name, known) }) {
				t.Errorf("feature %s lists %s %q, which is unknown", feature, o.kind, name)
			}
		}
	}
}

// ownerOfSetting is the first built-in feature by name that lists the tuning key, or "".
func ownerOfSetting(man *features.Manifest) func(string) string {
	return func(key string) string { return settingOwner(man, key) }
}

func settingOwner(man *features.Manifest, key string) string {
	set := man.Builtin()

	for _, name := range slices.Sorted(maps.Keys(set)) {
		if slices.Contains(set[name].Settings, key) {
			return name
		}
	}

	return ""
}

func TestOwnership(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	reg, err := patrol.Registry(man, featurelist.Declarations()...)
	if err != nil {
		t.Fatal(err)
	}

	jobIDs := make([]string, 0, len(reg.Jobs()))

	for _, j := range reg.Jobs() {
		jobIDs = append(jobIDs, j.ID)
	}

	scripts := scriptIDs(t)
	jobsAndScripts := slices.Concat(jobIDs, scripts)

	checkIDs := patrol.DefaultChecks(man).Names()

	siteChecks := checkIDs

	for _, f := range man.Builtin() {
		siteChecks = slices.Concat(siteChecks, f.Live, f.Ready)
	}

	tuning, kinds := patrol.TuningKeys(), writtenKinds(t)
	cases := []ownership{
		{"job", func(f *features.Feature) []string { return f.Jobs }, jobsAndScripts, jobsAndScripts, man.OwnerOfJob, nil},
		{"check", func(f *features.Feature) []string { return f.Checks }, checkIDs, siteChecks, man.OwnerOfCheck, nil},
		{"setting", func(f *features.Feature) []string { return f.Settings }, tuning, tuning, ownerOfSetting(man), nil},
		{"event", func(f *features.Feature) []string { return f.EventKinds() }, kinds, kinds, man.OwnerOfEvent, features.EventMatches},
	}

	for i := range cases {
		cases[i].check(t, man.Builtin())
	}
}

func TestHearsMatchSubscriptions(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	reg, err := patrol.Registry(man, featurelist.Declarations()...)
	if err != nil {
		t.Fatal(err)
	}

	hear := func(by, kind string, match []string) string {
		return by + " " + kind + " " + strings.Join(slices.Sorted(slices.Values(match)), ",")
	}

	var hears, agentHears []string

	subs := make([]string, 0, len(reg.Subscriptions()))
	for _, s := range reg.Subscriptions() {
		subs = append(subs, hear(s.Name, s.Kind, slices.Collect(maps.Keys(s.Match))))
	}

	set := man.Builtin()
	for _, name := range slices.Sorted(maps.Keys(set)) {
		for _, h := range set[name].Hears {
			if h.By == features.HearAgents {
				agentHears = append(agentHears, hear(h.By, h.Kind, h.Match))
			} else {
				hears = append(hears, hear(h.By, h.Kind, h.Match))
			}
		}
	}

	slices.Sort(subs)
	slices.Sort(hears)

	if !slices.Equal(subs, hears) {
		t.Errorf("hears %q, want the module subscriptions %q", hears, subs)
	}

	if want := hear(features.HearAgents, jobrun.EventFailed, []string{"owner"}); !slices.Equal(agentHears, []string{want}) {
		t.Errorf("agents' hears %q, want the one %q EnsureJobFailed seeds", agentHears, want)
	}
}

// rowFaults lists each feature of set without an icon of its own or a what, or whose area-agent expert does not match
// its scripts and deep pass: one if and only if it has either.
func rowFaults(set features.Set) []string {
	area := map[string]bool{}

	all := agents.All()
	for i := range all {
		area[all[i].Name] = all[i].Area != nil
	}

	var out []string

	seen := map[icon.Icon]string{}

	for _, name := range slices.Sorted(maps.Keys(set)) {
		f := set[name]

		switch other, dup := seen[f.Icon]; {
		case f.Icon == "":
			out = append(out, name+" has no icon")
		case dup:
			out = append(out, name+" shares its icon with "+other)
		default:
			seen[f.Icon] = name
		}

		if f.What == "" {
			out = append(out, name+" has no what")
		}

		switch works := len(f.Scripts) > 0 || f.Deep > 0; {
		case works && !area[f.Expert]:
			out = append(out, name+" has no area agent as expert")
		case !works && f.Expert != "":
			out = append(out, name+" has an expert with no scripts or deep pass")
		}
	}

	return out
}

func TestBuiltinRowsComplete(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	for _, fault := range rowFaults(set) {
		t.Error(fault)
	}

	for label, c := range map[string]struct {
		feature string
		change  func(*features.Feature)
	}{
		"drops icon":   {"issues", func(f *features.Feature) { f.Icon = "" }},
		"drops what":   {"issues", func(f *features.Feature) { f.What = "" }},
		"drops expert": {"issues", func(f *features.Feature) { f.Expert = "" }},
		"adds expert":  {"docker", func(f *features.Feature) { f.Expert = "keeper" }},
	} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()

			changed := maps.Clone(set)
			f := changed[c.feature]
			c.change(&f)
			changed[c.feature] = f

			if got := rowFaults(changed); len(got) != 1 {
				t.Errorf("rowFaults = %q, want one fault", got)
			}
		})
	}
}

func TestManifestExpertsAndLeads(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	leaders := []string{tracker.RoleSteward, tracker.RoleForeman, tracker.RoleInspector}

	for name, f := range man.Builtin() {
		if f.Lead != "" && !slices.Contains(leaders, f.Lead) {
			t.Errorf("feature %s lead %q is no leader", name, f.Lead)
		}
	}

	for name, want := range map[string]string{"issues": "steward", "tasks": "foreman", "reviews": "inspector"} {
		if got := man.LeadOf(name); got != want {
			t.Errorf("%s lead %q, want %s", name, got, want)
		}
	}
}

func TestOwnerOfAgentPinned(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	for agent, want := range map[string]string{
		"keeper": "store", "supervisor": "team", "mechanic": "errors", "foreman": "tasks", "treasurer": "usage",
		"designer": "page", "curator": "deps", "steward": "issues",
	} {
		if got := man.OwnerOfAgent(agent); got != want {
			t.Errorf("OwnerOfAgent(%q) = %q, want %q", agent, got, want)
		}
	}
}

func TestExpertFeatures(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	var want []string

	for _, name := range man.Names() {
		if man.Builtin()[name].Expert == "keeper" {
			want = append(want, name)
		}
	}

	got := man.ExpertFeatures("keeper")
	if len(got) == 0 || !slices.Equal(got, want) {
		t.Errorf("keeper features %v, want %v in page order", got, want)
	}

	if got := man.ExpertFeatures("nobody"); got != nil {
		t.Errorf("nobody features %v, want none", got)
	}
}

func TestLiveReadyOneFeature(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	for _, feature := range slices.Sorted(maps.Keys(set)) {
		f := set[feature]

		for _, name := range slices.Concat(f.Live, f.Ready) {
			if !slices.Contains(f.Checks, name) {
				t.Errorf("feature %s has live or ready check %s, which its checks do not list", feature, name)
			}

			for _, other := range slices.Sorted(maps.Keys(set)) {
				o := set[other]
				if other > feature && (slices.Contains(o.Live, name) || slices.Contains(o.Ready, name)) {
					t.Errorf("check %s is listed by %s and %s", name, feature, other)
				}
			}
		}
	}
}

func TestNoPatrolFeature(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	if _, ok := set["patrol"]; ok {
		t.Error("the manifest has a feature named patrol")
	}

	for name, f := range set {
		if slices.Contains(f.Needs, "patrol") {
			t.Errorf("feature %s needs patrol", name)
		}
	}
}

func TestPruneJobsListTheirEvents(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	for _, id := range dashboard.PruneJobs(man) {
		feature := man.OwnerOfJob(id)
		f := set[feature]

		if kind := dashboard.PrunedKind(feature); !slices.Contains(f.EventKinds(), kind) {
			t.Errorf("prune job %s: feature %q lists events %v, want %s", id, feature, f.EventKinds(), kind)
		}
	}
}

func TestPluginsBelongToDeps(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	if set["plugins"].Parent != "deps" || man.ExpertOf("deps") != "curator" || man.OwnerOfAgent("curator") != "deps" {
		t.Errorf("plugins parent %q, deps expert %q, curator at %q", set["plugins"].Parent, man.ExpertOf("deps"),
			man.OwnerOfAgent("curator"))
	}
}

func TestWorkNetIsNetChild(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	if set["work-net"].Parent != "net" || !slices.Equal(set["work-net"].Needs, []string{"net"}) {
		t.Errorf("work-net parent %q needs %v, want net and [net]", set["work-net"].Parent, set["work-net"].Needs)
	}

	if slices.Contains(set["issues"].Needs, "work-net") {
		t.Errorf("issues needs %v, want no work-net", set["issues"].Needs)
	}
}

func TestNamesFollowManifest(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	names := man.Names()

	if got, want := slices.Sorted(slices.Values(names)), slices.Sorted(maps.Keys(man.Builtin())); !slices.Equal(got, want) {
		t.Errorf("Names() %v, want each key of the manifest once: %v", got, want)
	}

	want := []string{
		"os", "machine", "net", "claude", "work-net", "events", "bus", "sessions", "cmux", "app", "page", "remote", "pins", "store", "db", "team",
		"errors", "security", "usage", "deps", "prompts", "roadmap", "issues", "jira", "gitlab",
		"rollouts", "tasks", "autorebase", "reviews", "docker", "kind", "plugins", "repositories",
	}
	if !slices.Equal(names, want) {
		t.Errorf("Names() %v, want the page order %v", names, want)
	}

	names[0] = "changed"

	if man.Names()[0] == "changed" {
		t.Error("Names() returns its own slice")
	}
}

func TestBuiltinRoleProviders(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	for role, want := range map[string]string{
		features.RoleTracker: "jira", features.RoleForge: "gitlab", features.RoleRuntime: "docker",
		features.RoleCluster: "kind", features.RoleTerminal: "cmux", features.RoleModel: "claude",
	} {
		if got := man.OfRole(role); got != want {
			t.Errorf("OfRole(%q) = %q, want %q", role, got, want)
		}
	}
}

func TestDockerOwnsPower(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	if got := man.OwnerOfJob("power"); got != "docker" {
		t.Errorf("job power is owned by %q, want docker", got)
	}

	if !slices.Equal(set["docker"].Jobs, []string{"power", "docker-usage", "docker-disk"}) || slices.Contains(set["app"].Jobs, "power") {
		t.Errorf("docker jobs %v, app jobs %v, want power among docker's", set["docker"].Jobs, set["app"].Jobs)
	}

	if !slices.Equal(set["kind"].Needs, []string{"docker"}) {
		t.Errorf("kind needs %v, want docker", set["kind"].Needs)
	}
}

func TestAppOwnsShell(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	if got := man.ExpertOf("app"); got != "" {
		t.Errorf("app expert %q, want none", got)
	}

	if set["app"].Route != "patrol" || set["page"].Parent != "app" {
		t.Errorf("app route %q, page parent %q", set["app"].Route, set["page"].Parent)
	}
}

func TestPagesOwnTheKit(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	page := man.Builtin()["page"]

	if page.Route != "" || !slices.Equal(page.Pages, []string{"ui-kit"}) {
		t.Errorf("page route %q pages %v, want no route and the ui-kit page", page.Route, page.Pages)
	}
}

// TestPageCommandsMacOnly: a paired phone posts every page command but those that manage phone access.
func TestPageCommandsMacOnly(t *testing.T) {
	t.Parallel()

	var got []string

	for _, m := range featurelist.Declarations() {
		for _, c := range m.Commands {
			if c.Page && !c.Entries.Serves(features.EntryTailnet) {
				got = append(got, c.Name)
			}
		}
	}

	slices.Sort(got)

	want := []string{"remote-lan-check", "remote-lan-make", "remote-lan-off", "remote-lan-on", "remote-lan-remove",
		"remote-tailnet-off", "remote-tailnet-on"}
	if !slices.Equal(got, want) {
		t.Errorf("the page commands off the tailnet entry are %q, want %q", got, want)
	}
}

// TestFeatureChecksGate: the page's featureChecks reads only live and ready, so a listed check outside both is not shown.
func TestFeatureChecksGate(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	for name, f := range man.Builtin() {
		for _, check := range f.Checks {
			if !slices.Contains(f.Live, check) && !slices.Contains(f.Ready, check) {
				t.Errorf("feature %s lists check %s, which is in neither its live nor its ready", name, check)
			}
		}
	}
}

func TestTasksSplitFeatures(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	set := man.Builtin()

	wants := map[string][]string{
		"jira":     {"os", "net"},
		"rollouts": {"os", "work-net"},
		"gitlab":   {"work-net"},
	}

	for name, want := range wants {
		if !slices.Equal(set[name].Needs, want) {
			t.Errorf("%s needs %v, want %v", name, set[name].Needs, want)
		}
	}

	if !slices.Contains(set["plugins"].Needs, "os") {
		t.Errorf("plugins needs %v, want os", set["plugins"].Needs)
	}

	for _, name := range []string{"jira", "gitlab", "rollouts"} {
		if !slices.Contains(set["tasks"].Needs, name) {
			t.Errorf("tasks does not need %s", name)
		}
	}

	if !slices.Contains(set["reviews"].Needs, "gitlab") {
		t.Errorf("reviews needs %v, want gitlab", set["reviews"].Needs)
	}

	owners := map[string]map[string]string{
		"job": {"jira": "jira", "mrs": "gitlab", "releases": "gitlab", "rollouts": "rollouts", "deployed": "rollouts",
			"task-prune": "tasks"},
		"event": {"jira": "jira", "mr": "gitlab", "mr.x": "gitlab", "push": "gitlab", "follow": "gitlab", "squash": "gitlab",
			"rebase": "gitlab", "undrafted": "gitlab", "wasready": "gitlab", "rollout": "rollouts", "rollout.x": "rollouts",
			"deploy": "rollouts", "card": "tasks"},
		"setting": {"ci_grace": "gitlab", "rollout_ping": "rollouts", "planner_timeout": "tasks"},
	}
	owner := map[string]func(string) string{
		"job": man.OwnerOfJob, "event": man.OwnerOfEvent, "setting": ownerOfSetting(man),
	}

	for kind, names := range owners {
		for name, want := range names {
			if got := owner[kind](name); got != want {
				t.Errorf("%s %s owned by %q, want %q", kind, name, got, want)
			}
		}
	}
}

func TestJiraNeedsOverride(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	merged := man.Builtin()

	var row yaml.Node
	if err := yaml.Unmarshal([]byte("{jira: {needs: [work-net]}}"), &row); err != nil {
		t.Fatal(err)
	}

	if err := row.Content[0].Decode(&merged); err != nil {
		t.Fatal(err)
	}

	got := merged["jira"]
	if !slices.Equal(got.Needs, []string{"os", "net", "work-net"}) {
		t.Errorf("jira needs %v, want [os net work-net]", got.Needs)
	}

	if !slices.Equal(got.Jobs, []string{"jira", "jira-read"}) || !slices.Equal(got.EventKinds(), []string{"jira"}) {
		t.Errorf("jira jobs %v events %v, want [jira jira-read] and [jira]", got.Jobs, got.EventKinds())
	}
}

func TestBuiltinRoleNeeds(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	m := man.Builtin()

	for _, c := range []struct{ feature, provider, role string }{
		{"tasks", "jira", "tracker"}, {"tasks", "gitlab", "forge"}, {"reviews", "gitlab", "forge"}, {"kind", "docker", "runtime"},
	} {
		f := m[c.feature]
		if !slices.Contains(f.Needs, c.provider) || f.Via[c.provider] != c.role {
			t.Errorf("%s needs %v via %v, want %s as %s", c.feature, f.Needs, f.Via, c.provider, c.role)
		}
	}
}

func TestBuiltinManifestDecodes(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	got := man.Builtin()

	want := []string{"app", "autorebase", "bus", "claude", "cmux", "db", "deps", "docker", "errors", "events", "gitlab", "issues",
		"jira", "kind", "machine", "net", "os", "page", "pins", "plugins", "prompts", "remote", "repositories", "reviews", "roadmap", "rollouts", "security",
		"sessions", "store", "tasks", "team", "usage", "work-net"}
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, want) {
		t.Fatalf("features %v, want %v", names, want)
	}

	for _, name := range []string{"docker", "kind"} {
		if got[name].Power == nil {
			t.Errorf("%s has no power", name)
		}
	}

	if len(got["issues"].Settings) == 0 || got["issues"].Settings[0] != "issue_keep" {
		t.Errorf("issues settings %v, want issue_keep first", got["issues"].Settings)
	}
}

func TestLedBy(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	for name, f := range man.Builtin() {
		if f.Lead != "" && man.LedBy(f.Lead) != name {
			t.Errorf("LedBy(%q) = %q, want %q", f.Lead, man.LedBy(f.Lead), name)
		}
	}

	for _, none := range []string{"", "keeper", "nobody"} {
		if got := man.LedBy(none); got != "" {
			t.Errorf("LedBy(%q) = %q, want none", none, got)
		}
	}
}

func TestManifestClasses(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	core := []string{"app", "page", "events", "bus", "sessions", "team", "store", "errors"}
	wantRoles := map[string]string{"jira": "tracker", "gitlab": "forge", "docker": "runtime", "kind": "cluster", "cmux": "terminal", "claude": "model"}

	for name, f := range man.Builtin() {
		wantClass := ""
		if slices.Contains(core, name) {
			wantClass = features.ClassCore
		}

		if f.Class != wantClass || f.Role != wantRoles[name] {
			t.Errorf("%s: class %q role %q, want %q %q", name, f.Class, f.Role, wantClass, wantRoles[name])
		}
	}
}

func TestBuiltinAccountWidgets(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	ws := man.WidgetsOf("claude")
	if len(ws) != 1 || ws[0].Name != "account" ||
		!slices.Equal(ws[0].Sizes, []string{"2x1", "4x1", "4x2"}) {
		t.Fatalf("claude widgets = %+v, want one account widget of 2x1 4x1 4x2", ws)
	}

	if len(ws[0].Jobs) != 0 {
		t.Errorf("claude widget jobs = %v, want none", ws[0].Jobs)
	}
}

// TestAdvisedSwitchesStayTheUsers: agents may recommend these switches alone, and no grant holds a command that sets one.
func TestAdvisedSwitchesStayTheUsers(t *testing.T) {
	t.Parallel()

	man := newManifest(t)

	table, err := roles.New(man)
	if err != nil {
		t.Fatal(err)
	}

	var keys, commands []string

	for _, m := range featurelist.Declarations() {
		for _, s := range m.Switches {
			if !s.Advised {
				continue
			}

			keys = append(keys, s.Key)

			for _, c := range s.Values {
				commands = append(commands, c.Command)
			}
		}
	}

	slices.Sort(keys)

	want := []string{"docker-power", "foreman-intake", "inspector-intake", "kind-power", "steward-intake"}
	if !slices.Equal(keys, want) || len(man.AdvisedSwitches()) != len(want) {
		t.Errorf("open to advice: %v and %v in the manifest, want %v", keys, man.AdvisedSwitches(), want)
	}

	for _, cmd := range commands {
		if !slices.Contains(table.UserTaps(), cmd) {
			t.Errorf("%s is not among the commands only the user's tap sends", cmd)
		}
	}

	for name, f := range man.Builtin() {
		for _, g := range f.Grants {
			words := strings.Fields(strings.TrimPrefix(g.Verb, "send "))
			if len(words) > 0 && slices.Contains(commands, words[0]) {
				t.Errorf("%s grants %q to %v", name, g.Verb, g.To)
			}
		}
	}
}

// newManifest is a manifest of the built-in features.
func newManifest(tb testing.TB) *features.Manifest {
	tb.Helper()

	man, err := featurelist.Manifest(nil)
	if err != nil {
		tb.Fatal(err)
	}

	return man
}

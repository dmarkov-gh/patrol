package features_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/checks"
	"patrol/internal/features"
	"patrol/internal/icon"
	"patrol/internal/standby"
)

func TestIconUse(t *testing.T) {
	t.Parallel()

	taken, free := features.IconUse(features.Set{
		"zeta":  {Icon: icon.IconActivity},
		"alpha": {Icon: icon.IconWifi},
		"bare":  {},
	})

	if want := []string{"Wifi (alpha)", "Activity (zeta)"}; !slices.Equal(taken, want) {
		t.Errorf("taken %v, want %v", taken, want)
	}

	var want []string

	for _, i := range icon.All {
		if i != icon.IconActivity && i != icon.IconWifi {
			want = append(want, string(i))
		}
	}

	if !slices.Equal(free, want) {
		t.Errorf("free %v, want %v", free, want)
	}
}

func TestMergeDoesNotAliasBase(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	base := man.Builtin()
	merged := maps.Clone(base)

	var row yaml.Node
	if err := yaml.Unmarshal([]byte("{tasks: {live: [x]}, kind: {live: [x]}}"), &row); err != nil {
		t.Fatal(err)
	}

	if err := row.Content[0].Decode(&merged); err != nil {
		t.Fatal(err)
	}

	merged["tasks"].Needs[0] = "changed"
	merged["kind"].Power.Idle = 9 * time.Minute

	if base["tasks"].Needs[0] != "os" || base["kind"].Power.Idle == 9*time.Minute {
		t.Errorf("the merge wrote through to the base: %+v", base)
	}
}

func TestAddedNeeds(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	if got := man.AddedNeeds("jira", []string{"os", "net", "work-net"}); !slices.Equal(got, []string{"work-net"}) {
		t.Errorf("added %v, want [work-net]", got)
	}

	if got := man.AddedNeeds("jira", man.Builtin()["jira"].Needs); got != nil {
		t.Errorf("built-in needs added %v, want none", got)
	}

	if got := man.AddedNeeds("no-such-feature", []string{"net"}); got != nil {
		t.Errorf("unknown feature added %v, want none", got)
	}
}

func TestOfRole(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for role, want := range map[string]string{
		features.RoleTracker: "jira", features.RoleForge: "gitlab", features.RoleRuntime: "docker",
		"nosuch": "", "": "",
	} {
		if got := man.OfRole(role); got != want {
			t.Errorf("OfRole(%q) = %q, want %q", role, got, want)
		}
	}

	set := features.Set{"a": {Role: features.RoleCluster}, "b": {Role: features.RoleRuntime}, "c": {Role: features.RoleRuntime}}
	if got := features.OfRoleIn(set, features.RoleCluster); got != "a" {
		t.Errorf("OfRoleIn cluster = %q, want a", got)
	}

	if got := features.OfRoleIn(set, features.RoleModel); got != "" {
		t.Errorf("OfRoleIn model = %q, want none", got)
	}

	if got := features.OfRoleIn(set, features.RoleRuntime); got != "" {
		t.Errorf("OfRoleIn runtime = %q, want none for two providers", got)
	}
}

func TestIconRefusesUnknown(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	var n yaml.Node
	if err := yaml.Unmarshal([]byte("{tasks: {icon: NoSuchIcon}}"), &n); err != nil {
		t.Fatal(err)
	}

	merged := maps.Clone(man.Builtin())
	if err := n.Content[0].Decode(&merged); !errors.Is(err, icon.ErrIcon) {
		t.Errorf("site row with an unknown icon: %v, want ErrIcon", err)
	}
}

func TestOwnerOfScriptFallsBack(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for _, c := range []struct{ owner, id, want string }{
		{"keeper", "keeper/cards", "tasks"},
		{"keeper", "keeper/nope", man.OwnerOfAgent("keeper")},
		{"nobody", "nobody/x", ""},
	} {
		if got := man.OwnerOfScript(c.owner, c.id); got != c.want {
			t.Errorf("OwnerOfScript(%q, %q) = %q, want %q", c.owner, c.id, got, c.want)
		}
	}
}

func TestSiteRowKeepsOwnership(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for _, row := range []string{"{tasks: {jobs: [x]}}", "{tasks: {checks: [x]}}", "{tasks: {route: x}}",
		"{tasks: {pages: [x]}}", "{tasks: {expert: x}}", "{tasks: {lead: x}}", "{tasks: {class: core}}", "{tasks: {role: tracker}}",
		"{jira: {role: forge}}"} {
		merged := maps.Clone(man.Builtin())

		var n yaml.Node
		if err := yaml.Unmarshal([]byte(row), &n); err != nil {
			t.Fatal(err)
		}

		if err := n.Content[0].Decode(&merged); err == nil {
			t.Errorf("site row %s was merged, want it refused", row)
		}
	}

	merged := maps.Clone(man.Builtin())

	var n yaml.Node
	if err := yaml.Unmarshal([]byte("{tasks: {live: [x]}}"), &n); err != nil {
		t.Fatal(err)
	}

	if err := n.Content[0].Decode(&merged); err != nil || !slices.Equal(merged["tasks"].Live, []string{"x"}) {
		t.Errorf("a live-only row: %v, live %v", err, merged["tasks"].Live)
	}
}

func TestResolveNeedsRoleToProvider(t *testing.T) {
	t.Parallel()

	set := features.Set{
		"prov": {Role: "tracker"},
		"user": {Needs: []string{"tracker", "os", "prov"}},
		"os":   {},
	}

	if err := features.ResolveNeeds(set); err != nil {
		t.Fatal(err)
	}

	if got := set["user"]; !slices.Equal(got.Needs, []string{"prov", "os"}) || got.Via["prov"] != "tracker" {
		t.Errorf("user needs %v via %v, want [prov os] via prov=tracker", got.Needs, got.Via)
	}
}

func TestResolveNeedsNoProvider(t *testing.T) {
	t.Parallel()

	err := features.ResolveNeeds(features.Set{"user": {Needs: []string{"forge"}}})
	if !errors.Is(err, features.ErrRole) || !strings.Contains(err.Error(), "user") || !strings.Contains(err.Error(), "forge") {
		t.Errorf("got %v, want ErrRole naming user and forge", err)
	}
}

func TestResolveNeedsTwoProviders(t *testing.T) {
	t.Parallel()

	err := features.ResolveNeeds(features.Set{
		"a": {Role: "forge"}, "b": {Role: "forge"}, "user": {Needs: []string{"forge"}},
	})
	if !errors.Is(err, features.ErrRole) {
		t.Errorf("got %v, want ErrRole", err)
	}
}

func TestSiteRowRoleNeed(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	merged := man.Builtin()

	var row yaml.Node
	if err := yaml.Unmarshal([]byte("{issues: {needs: [forge]}}"), &row); err != nil {
		t.Fatal(err)
	}

	if err := row.Content[0].Decode(&merged); err != nil {
		t.Fatal(err)
	}

	if got := merged["issues"]; !slices.Equal(got.Needs, []string{"net", "claude", "store", "gitlab"}) ||
		got.Via["gitlab"] != "forge" {
		t.Errorf("issues needs %v via %v, want [net claude store gitlab] via gitlab=forge", got.Needs, got.Via)
	}

	f := sampleFeature()
	f.Needs = []string{"tracker"}

	if err := man.SetLocal(features.Set{"sample": f}); err != nil {
		t.Errorf("a local feature needing the tracker role: %v", err)
	}

	f.Needs = []string{"cluster-less"}

	if err := man.SetLocal(features.Set{"sample": f}); err == nil {
		t.Errorf("an unknown need: got %v, want a refusal", err)
	}
}

func decodeRow(t *testing.T, row string) (features.Set, error) {
	t.Helper()

	merged := manifestFixture(t).Builtin()

	var n yaml.Node
	if err := yaml.Unmarshal([]byte(row), &n); err != nil {
		t.Fatal(err)
	}

	err := n.Content[0].Decode(&merged)

	return merged, err
}

func TestSiteRowOwnedFields(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ row, field string }{
		{"{jira: {parent: net}}", "parent"},
		{"{jira: {settings: [x]}}", "settings"},
		{"{jira: {events: [x]}}", "events"},
		{"{events: {needs: [net]}}", "needs"},
		{"{events: {live: [claude]}}", "live"},
		{"{events: {ready: [claude]}}", "ready"},
	} {
		_, err := decodeRow(t, c.row)
		if err == nil || !strings.Contains(err.Error(), c.field+":") {
			t.Errorf("%s: got %v, want a refusal naming %s", c.row, err, c.field)
		}
	}

	if _, err := decodeRow(t, "{site-only: {what: x, parent: net, settings: [x], events: [x]}}"); err != nil {
		t.Errorf("a site-only feature: %v", err)
	}
}

func TestSiteRowLiveReadyUnion(t *testing.T) {
	t.Parallel()

	merged, err := decodeRow(t, "{kind: {needs: [docker], ready: [kind, extra]}, claude: {live: [claude, extra]}}")
	if err != nil {
		t.Fatal(err)
	}

	if got := merged["kind"]; !slices.Equal(got.Needs, []string{"docker"}) || !slices.Equal(got.Ready, []string{"kind", "extra"}) ||
		got.Via["docker"] != "runtime" {
		t.Errorf("kind needs %v ready %v via %v, want [docker] [kind extra] via docker=runtime", got.Needs, got.Ready, got.Via)
	}

	if got := merged["claude"].Live; !slices.Equal(got, []string{"claude", "extra"}) {
		t.Errorf("claude live %v, want [claude extra]", got)
	}
}

func TestOfSession(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for _, c := range []struct{ name, kind, task, item, want string }{
		{"item:7:coder:1", "step", "", "part", "tasks"},
		{"item:7:coder:1", "step", "", "issue", "issues"},
		{"item:7:coder:1", "step", "", "review", "reviews"},
		{"item:7:coder:1", "step", "", "", ""},
		{"area:steward:3", "step", "", "", "issues"},
		{"area:keeper:3", "step", "", "", "store"},
		{"ask:sage:1", "step", "", "", ""},
		{"DEMO-1", "planner", "DEMO-1", "", "tasks"},
		{"rollout:svc:env:ref", "rollout", "", "", "tasks"},
		{"chat-DEMO-1", "chat", "DEMO-1", "", "tasks"},
		{"chat-1", "chat", "", "", ""},
	} {
		if got := man.OfSession(c.name, c.kind, c.task, c.item); got != c.want {
			t.Errorf("OfSession(%q, %q, %q, %q) = %q, want %q", c.name, c.kind, c.task, c.item, got, c.want)
		}
	}
}

func TestOfJob(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for _, c := range []struct{ owner, name, want string }{
		{"patrol", "online", "net"},
		{"", "online", "net"},
		{"keeper", "keeper/check-app", "store"},
		{"keeper", "keeper/cards", "tasks"},
		{"keeper", "keeper/check-ui", "page"},
		{"treasurer", "treasurer/issue-tokens", "issues"},
		{"steward", "steward/x", "issues"},
		{"patrol", "no-such-job", ""},
		{"nobody", "nobody/x", ""},
	} {
		if got := man.OfJob(c.owner, c.name); got != c.want {
			t.Errorf("OfJob(%q, %q) = %q, want %q", c.owner, c.name, got, c.want)
		}
	}
}

// useLocal sets the local features and resets them when the test ends; the tests that call it run one after another.
func sampleFeature() features.Feature {
	return features.Feature{What: "x", Jobs: []string{"sample/tick"}, Publishes: features.Kinds("sample.*")}
}

func TestIsLocal(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	if err := man.SetLocal(features.Set{"sample": sampleFeature()}); err != nil {
		t.Fatal(err)
	}

	if !man.IsLocal("sample") || man.IsLocal("tasks") || man.IsLocal("nothing") {
		t.Error("IsLocal: want true for sample only")
	}
}

func TestSetLocalOwnership(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	if err := man.SetLocal(features.Set{"sample": sampleFeature()}); err != nil {
		t.Fatal(err)
	}

	if got := man.OwnerOfJob("sample/tick"); got != "sample" {
		t.Errorf("OwnerOfJob = %q, want sample", got)
	}

	if got := man.OwnerOfEvent("sample.ticked"); got != "sample" {
		t.Errorf("OwnerOfEvent = %q, want sample", got)
	}

	if got := man.OfJob("patrol", "sample/tick"); got != "sample" {
		t.Errorf("OfJob = %q, want sample", got)
	}

	if slices.Contains(man.Names(), "sample") || !slices.Equal(man.LocalNames(), []string{"sample"}) {
		t.Errorf("Names %v and LocalNames %v: the local feature belongs to LocalNames alone", man.Names(), man.LocalNames())
	}

	if got := man.OwnerOfJob("jira"); got != "jira" {
		t.Errorf("a built-in job: OwnerOfJob = %q, want jira", got)
	}
}

func TestPublished(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	if err := man.SetLocal(features.Set{"sample": sampleFeature()}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		kind string
		keys []string
		ok   bool
	}{
		{"item.state", []string{"from", "to"}, true},
		{"step.ended", nil, true},
		{"sample.ticked", nil, true},
		{"item.*", nil, true},
		{"sample.x.*", nil, true},
		{"nothing.happened", nil, false},
		{"nothing.*", nil, false},
	} {
		if keys, ok := man.Published(c.kind); ok != c.ok || !slices.Equal(keys, c.keys) {
			t.Errorf("Published(%q) = %v, %v; want %v, %v", c.kind, keys, ok, c.keys, c.ok)
		}
	}
}

func TestPublishDecodesScalar(t *testing.T) {
	t.Parallel()

	var f features.Feature
	if err := yaml.Unmarshal([]byte("events: [x.*, {kind: x.done, keys: [id]}]"), &f); err != nil {
		t.Fatal(err)
	}

	want := []features.Publish{{Kind: "x.*"}, {Kind: "x.done", Keys: []string{"id"}}}
	if !slices.EqualFunc(f.Publishes, want, func(a, b features.Publish) bool { return a.Kind == b.Kind && slices.Equal(a.Keys, b.Keys) }) {
		t.Errorf("publishes %+v, want %+v", f.Publishes, want)
	}
}

func TestOwnerOfJobAllocatesNothing(t *testing.T) { //nolint:paralleltest // AllocsPerRun counts the whole process
	man := manifestFixture(t)

	if got := testing.AllocsPerRun(100, func() { _ = man.OwnerOfJob("jira") }); got != 0 {
		t.Errorf("OwnerOfJob allocates %v times per call, want 0", got)
	}
}

func TestOwnerIndexFollowsSetLocal(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	if err := man.SetLocal(features.Set{"sample": sampleFeature()}); err != nil {
		t.Fatal(err)
	}

	if got := man.OwnerOfJob("sample/tick"); got != "sample" {
		t.Errorf("after SetLocal: OwnerOfJob = %q, want sample", got)
	}

	if err := man.SetLocal(nil); err != nil {
		t.Fatal(err)
	}

	if got := man.OwnerOfJob("sample/tick"); got != "" {
		t.Errorf("after SetLocal(nil): OwnerOfJob = %q, want empty", got)
	}

	if got := man.OwnerOfJob("jira"); got != "jira" {
		t.Errorf("a built-in job: OwnerOfJob = %q, want jira", got)
	}
}

func TestSetLocalRefuses(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for _, c := range []struct {
		why, name string
		change    func(*features.Feature)
	}{
		{"a built-in name", "tasks", func(*features.Feature) {}},
		{"a bad name", "Bad_Name", func(*features.Feature) {}},
		{"events a built-in feature lists", "item", func(f *features.Feature) { f.Jobs, f.Publishes = nil, nil }},
		{"checks", "sample", func(f *features.Feature) { f.Checks = []string{"x"} }},
		{"settings", "sample", func(f *features.Feature) { f.Settings = []string{"x"} }},
		{"pages", "sample", func(f *features.Feature) { f.Pages = []string{"x"} }},
		{"grants", "sample", func(f *features.Feature) { f.Grants = []features.Grant{{Verb: "issue add"}} }},
		{"controls", "sample", func(f *features.Feature) { f.Controls = []features.Control{{Name: "x"}} }},
		{"an expert", "sample", func(f *features.Feature) { f.Expert = "guard" }},
		{"a lead", "sample", func(f *features.Feature) { f.Lead = "steward" }},
		{"a class", "sample", func(f *features.Feature) { f.Class = features.ClassCore }},
		{"a role", "sample", func(f *features.Feature) { f.Role = "tracker" }},
		{"a power", "sample", func(f *features.Feature) { f.Power = &standby.Power{} }},
		{"a job without the prefix", "sample", func(f *features.Feature) { f.Jobs = []string{"tick"} }},
		{"another feature's job", "sample", func(f *features.Feature) { f.Jobs = []string{"other/tick"} }},
		{"events outside the name", "sample", func(f *features.Feature) { f.Publishes = features.Kinds("other.*") }},
		{"a manifest route", "sample", func(f *features.Feature) { f.Route = "patrol" }},
		{"an unknown need", "sample", func(f *features.Feature) { f.Needs = []string{"nothing"} }},
	} {
		f := sampleFeature()
		c.change(&f)

		if err := man.SetLocal(features.Set{c.name: f}); err == nil {
			t.Errorf("%s: got %v, want a refusal", c.why, err)
		}

		if got := man.LocalNames(); len(got) != 0 {
			t.Errorf("%s: a refused set left %v", c.why, got)
		}
	}
}

func TestLocalWidgets(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)
	own := features.Widget{Name: "open-findings", Sizes: []string{"1x1", "2x1"}, Jobs: []string{"sample/tick"}}

	set := func(ws ...features.Widget) error {
		f := sampleFeature()
		f.Widgets = ws

		return man.SetLocal(features.Set{"sample": f})
	}

	if err := set(own, features.Widget{Name: "last-check", Sizes: []string{"4x2"}}); err != nil {
		t.Fatal(err)
	}

	if got := man.WidgetsOf("sample"); len(got) != 2 || got[0].Name != own.Name {
		t.Errorf("widgets = %+v, want both in order", got)
	}

	for why, w := range map[string]features.Widget{
		"a core widget's name":  {Name: features.PinFeature, Sizes: []string{"1x1"}},
		"no sizes":              {Name: "a"},
		"a name of two words":   {Name: "open findings", Sizes: []string{"1x1"}},
		"a built-in job":        {Name: "a", Sizes: []string{"1x1"}, Jobs: []string{"jira"}},
		"a job it does not own": {Name: "a", Sizes: []string{"1x1"}, Jobs: []string{"sample/other"}},
	} {
		if err := set(w); !errors.Is(err, features.ErrWidget) {
			t.Errorf("%s: err = %v, want ErrWidget", why, err)
		}
	}
}

func TestSetSubs(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	t.Cleanup(func() { _ = man.SetSubs(nil) })

	sub := features.Feature{What: "a", Parent: "claude", Needs: []string{"claude"}, Checks: []string{"usage-x"}}

	if err := man.SetSubs(features.Set{"claude/x": sub}); err != nil {
		t.Fatal(err)
	}

	if !man.Has("claude/x") || man.OwnerOfCheck("usage-x") != "claude/x" {
		t.Errorf("Has %v, owner of usage-x %q, want the sub-feature", man.Has("claude/x"), man.OwnerOfCheck("usage-x"))
	}

	if got := man.AddedNeeds("tasks", []string{"claude", "claude/x", "extra"}); !slices.Equal(got, []string{"extra"}) {
		t.Errorf("AddedNeeds = %v, want [extra]", got)
	}

	if err := man.SetLocal(features.Set{"sample": sampleFeature()}); err != nil {
		t.Fatal(err)
	}

	if !man.Has("claude/x") || !man.Has("sample") {
		t.Errorf("SetLocal dropped a feature: claude/x %v, sample %v", man.Has("claude/x"), man.Has("sample"))
	}

	for why, set := range map[string]features.Set{
		"no manifest parent": {"nobody/x": {Parent: "nobody"}},
		"uppercase word":     {"claude/X": {Parent: "claude"}},
		"wrong parent":       {"claude/y": {Parent: "net"}},
		"no slash":           {"claudex": {Parent: "claude"}},
	} {
		if err := man.SetSubs(set); err == nil {
			t.Errorf("%s: got %v, want a refusal", why, err)
		}
	}
}

func TestWidgetsRefused(t *testing.T) {
	t.Parallel()

	ok := features.Widget{Name: "a", Sizes: []string{"1x1", "4x2"}}

	if err := features.CheckWidgets("f", []features.Widget{ok, {Name: "b", Sizes: []string{"2x1"}}}); err != nil {
		t.Fatalf("good widgets: %v", err)
	}

	for why, ws := range map[string][]features.Widget{
		"no name":       {{Sizes: []string{"1x1"}}},
		"no sizes":      {{Name: "a"}},
		"repeated name": {ok, ok},
		"not COLSxROWS": {{Name: "a", Sizes: []string{"big"}}},
		"too wide":      {{Name: "a", Sizes: []string{"5x1"}}},
		"too tall":      {{Name: "a", Sizes: []string{"1x3"}}},
		"zero":          {{Name: "a", Sizes: []string{"0x1"}}},

		"empty command":    {{Name: "a", Sizes: []string{"1x1"}, Commands: []string{""}}},
		"repeated command": {{Name: "a", Sizes: []string{"1x1"}, Commands: []string{"x", "x"}}},
		"empty job":        {{Name: "a", Sizes: []string{"1x1"}, Jobs: []string{""}}},
		"repeated job":     {{Name: "a", Sizes: []string{"1x1"}, Jobs: []string{"j", "j"}}},
	} {
		if err := features.CheckWidgets("f", ws); !errors.Is(err, features.ErrWidget) {
			t.Errorf("%s: err = %v, want ErrWidget", why, err)
		}
	}

	var set features.Set

	if err := yaml.Unmarshal([]byte("site:\n  widgets:\n    - name: a\n      sizes: [1x1]\n"), &set); err == nil {
		t.Error("a site row with widgets: no error")
	}
}

func TestNewManifestRefusesACheckRowTwoFeaturesDeclare(t *testing.T) {
	t.Parallel()

	check := checks.Check{Type: "cmd", Run: []string{"true"}}
	rows := features.Set{
		"a": {CheckRows: map[string]checks.Check{"probe": check}},
		"b": {CheckRows: map[string]checks.Check{"probe": check}},
	}

	if _, err := features.NewManifest(rows, nil); !errors.Is(err, features.ErrModule) {
		t.Fatalf("got %v, want ErrModule", err)
	}

	delete(rows["b"].CheckRows, "probe")

	man, err := features.NewManifest(rows, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := man.CheckRows()["probe"]; !ok {
		t.Errorf("check rows %v lack probe", man.CheckRows())
	}
}

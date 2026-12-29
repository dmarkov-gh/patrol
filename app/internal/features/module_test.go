package features_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/store"
	"patrol/internal/tracker"
)

func spec(id string, class features.JobClass) features.Job {
	return features.Job{ID: id, Class: class, Label: id}
}

// copiesRun is the run of the fixture's class.
func copiesRun() features.Reclaim {
	return features.Reclaim{Keep: time.Hour,
		Held: func(context.Context, time.Time, time.Duration) (features.Held, error) { return features.Held{}, nil },
		Drop: func(context.Context, time.Time, time.Duration) (string, error) { return "", nil }}
}

func emptyPin(context.Context, string) (features.PinBody, error) { return features.PinBody{}, nil }

// fixture is two modules over the fixture rows store and docker, and the start order of their jobs.
func fixture() (mods []features.Module, order []string) {
	mods = []features.Module{
		{
			Name:     "docker",
			Jobs:     []features.Job{spec("docker-usage", features.JobClassLocal), spec("docker-disk", features.JobClassLocal)},
			Commands: []features.Command{features.PageCommand("usage")},
			Sections: []features.BoardSection{{Key: "docker_usage", Routes: []string{"patrol"}}},
			Pins:     []features.Pin{{Name: "images", Sizes: []string{"1x1"}, Build: emptyPin}},
		},
		{
			Name:     "store",
			Jobs:     []features.Job{spec("backup", features.JobClassLocal), spec("disk", features.JobClassLoop)},
			Commands: []features.Command{{Name: "dump"}},
			Reclaim:  []features.Reclaim{{Class: "copies", What: "copies kept", OnRequest: true}},
			Sections: []features.BoardSection{{Key: "disk", Routes: []string{"disk"}}, {Key: "token", Routes: []string{features.AllRoutes}}},
		},
	}

	return mods, []string{"backup", "docker-usage", "disk", "docker-disk"}
}

func TestRegistryOrdersByManifest(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	mods, order := fixture()

	reg, err := features.NewRegistry(man, mods, order)
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(reg.Modules()))
	for _, m := range reg.Modules() {
		names = append(names, m.Name)
	}

	manifest := man.Names()
	if !slices.Equal(names, []string{"store", "docker"}) || slices.Index(manifest, "store") > slices.Index(manifest, "docker") {
		t.Errorf("modules %v do not follow the manifest %v", names, manifest)
	}

	if m := reg.Modules()[0]; m.Feature.Jobs == nil {
		t.Errorf("module %s is not linked to its manifest entry", m.Name)
	}
}

// sidebarBase reads the published rows of docker, store and the local sample, which names store, the owner of quit, as its
// parent; its argument is the feature whose commands do not run.
func sidebarBase(t *testing.T, rows map[string][]features.SidebarRow,
	entries ...map[string][]features.SidebarRow) func(off string) []features.SidebarRow {
	t.Helper()

	man := manifestFixture(t)
	sample := sampleFeature()
	sample.Parent = "store"

	if err := errors.Join(man.SetSubs(features.Set{"docker/hub": {Parent: "docker"}}), man.SetLocal(features.Set{"sample": sample})); err != nil {
		t.Fatal(err)
	}

	local := localModule()
	mods, order := fixture()
	mods[0].Commands = append(mods[0].Commands, features.PageCommand("trim", features.Enum("state", "on", "off")).SentBy("sample"),
		features.PageCommand("sweep").SentBy("store"))
	mods[1].Commands = append(mods[1].Commands, features.Command{Name: "quit"})

	for _, m := range []*features.Module{&mods[0], &mods[1], &local} {
		if own, ok := rows[m.Name]; ok {
			m.Sidebar = func(context.Context) []features.SidebarRow { return own }
		}

		for _, set := range entries {
			if own, ok := set[m.Name]; ok {
				m.SidebarEntries = func(context.Context) []features.SidebarRow { return own }
			}
		}
	}

	base, err := features.NewRegistry(man, mods, order)
	if err != nil {
		t.Fatal(err)
	}

	reg, err := base.With([]features.Module{local})
	if err != nil {
		t.Fatal(err)
	}

	return func(off string) []features.SidebarRow {
		return reg.SidebarRows(t.Context(), func(feature string) string {
			if feature == off && off != "" {
				return "off"
			}

			return ""
		})
	}
}

func TestRegistrySidebarRows(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("w", 30)
	got := sidebarBase(t, map[string][]features.SidebarRow{
		"store": {
			{Tone: features.ToneDone, Text: "arg", Command: "dump now"},
			{Tone: features.ToneWork, Text: "ok", Command: "dump"},
			{Feature: "docker/hub", Key: "r:1", Tone: features.ToneTeam, Text: "hub", Command: "usage"},
			{Feature: "docker/hub", Key: "r:2", Tone: features.ToneTeam, Text: "hub's store", Command: "dump"},
			{Key: "head", Shape: features.RowLeader, Text: "head", Route: "tasks",
				Signs:     []features.SidebarSign{{Kind: features.SignHeld, Count: 2}, {Kind: "bogus"}, {Kind: features.SignPaused}},
				Menu:      []features.SidebarAction{{Label: "go", Icon: features.ActionPlay, Command: "dump"}, {Label: "odd", Icon: "bogus", Copy: "x"}},
				Workspace: &features.SidebarWorkspace{ID: "W1", Mode: "bogus", Stop: "A-1"}},
			{Key: "odd", Shape: "bogus", Text: "odd", Route: "tasks"},
			{Key: "ws", Text: "ws", Workspace: &features.SidebarWorkspace{ID: "W2", Mode: features.WorkspaceRow}},
			{Key: "ws page", Text: "ws page", Route: "tasks", Workspace: &features.SidebarWorkspace{ID: "W2", Mode: features.WorkspaceRow}},
			{Key: "ws command", Text: "gone", Command: "dump", Workspace: &features.SidebarWorkspace{ID: "W2", Mode: features.WorkspaceRow}},
			{Key: "ws without an id", Text: "gone", Workspace: &features.SidebarWorkspace{Mode: features.WorkspaceRow}},
			{Key: "bell", Text: "gone", Workspace: &features.SidebarWorkspace{ID: "W2", Mode: features.WorkspaceBell}},
		},
		"docker": {{Tone: "bogus", Text: " first\nsecond", Command: "usage"}},
		"sample": {
			{Feature: "docker", Key: "k", Tone: features.ToneClaude, Text: "full", Level: 1, Sub: "a\nb", Status: long,
				Marks: []features.Mark{features.CountMark(3, "bogus"), {Kind: features.PartDots}, features.FailMark(0)},
				Right: []features.SidebarWord{{Text: "word", Tone: features.ToneYou}},
				Route: "patrol/feature/sample", Lit: []string{"patrol/feature/sample"},
				Menu: []features.SidebarAction{{Label: "copy", Copy: "x y"}, {Copy: "no label"}, {Label: "none"}, {Label: "quit", Command: "quit"}}},
			{Key: "k", Text: "same key", Route: "tasks", Entry: true},
			{Key: "#0", Text: "reserved key", Route: "tasks"},
		},
	}, map[string][]features.SidebarRow{
		"store":  {{Feature: "docker", Key: "pin:1", Tone: features.ToneDone, Text: "docker", Route: "patrol/feature/docker"}},
		"sample": {{Key: "pin:2", Text: "a local module's entry", Route: "tasks"}},
	})("")

	want := []features.SidebarRow{
		{Feature: "store", Key: "f:store:#1", Tone: features.ToneWork, Text: "ok", Command: "dump"},
		{Feature: "docker/hub", Key: "r:1", Tone: features.ToneTeam, Text: "hub", Command: "usage"},
		{Feature: "store", Key: "head", Shape: features.RowLeader, Tone: features.ToneIdle, Text: "head", Route: "tasks",
			Signs:     []features.SidebarSign{{Kind: features.SignHeld, Count: 2}, {Kind: features.SignPaused}},
			Menu:      []features.SidebarAction{{Label: "go", Icon: features.ActionPlay, Command: "dump"}, {Label: "odd", Copy: "x"}},
			Workspace: &features.SidebarWorkspace{ID: "W1", Stop: "A-1"}},
		{Feature: "store", Key: "odd", Tone: features.ToneIdle, Text: "odd", Route: "tasks"},
		{Feature: "store", Key: "ws", Tone: features.ToneIdle, Text: "ws",
			Workspace: &features.SidebarWorkspace{ID: "W2", Mode: features.WorkspaceRow}},
		{Feature: "store", Key: "ws page", Tone: features.ToneIdle, Text: "ws page", Route: "tasks",
			Workspace: &features.SidebarWorkspace{ID: "W2", Mode: features.WorkspaceRow}},
		{Feature: "docker", Key: "pin:1", Tone: features.ToneDone, Text: "docker", Route: "patrol/feature/docker", Entry: true},
		{Feature: "docker", Key: "f:docker:#0", Tone: features.ToneIdle, Text: "first", Command: "usage"},
		{Feature: "sample", Key: "f:sample:k", Tone: features.ToneClaude, Text: "full", Level: 1, Sub: "a", Status: long[:19] + "…",
			Marks: []features.Mark{features.CountMark(3, features.ToneIdle), features.FailMark(0)},
			Right: []features.SidebarWord{{Text: "word", Tone: features.ToneYou}},
			Route: "patrol/feature/sample", Menu: []features.SidebarAction{{Label: "copy", Copy: "x y"}}},
		{Feature: "sample", Key: "f:sample:#1", Tone: features.ToneIdle, Text: "same key", Route: "tasks"},
		{Feature: "sample", Key: "f:sample:#2", Tone: features.ToneIdle, Text: "reserved key", Route: "tasks"},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows\n got %+v\nwant %+v", got, want)
	}
}

func TestPinEntry(t *testing.T) {
	t.Parallel()

	line := features.PinLine(features.PinSpan{Text: "live · "}, features.PinSpan{Text: "ready", Tone: features.ToneDone})
	own := &features.PinSidebar{Text: "own words", Sub: "second"}

	for name, c := range map[string]struct {
		body features.PinBody
		want features.PinEntry
		no   bool
	}{
		"count after the drawings": {
			body: features.PinBody{Tone: features.ToneWork, Head: features.PinHead{Title: "title"}, Parts: []features.PinPart{
				features.PinDots(), features.PinCount(3, features.ToneYou, "open").InPeek(), features.PinCount(2, features.ToneYou, "open"), line}},
			want: features.PinEntry{Tone: features.ToneWork, Text: "title", Mark: &features.Mark{Kind: features.PartCount,
				Tone: features.ToneYou, Count: 2}},
		},
		"mark": {
			body: features.PinBody{Parts: []features.PinPart{features.PinFail("broken")}},
			want: features.PinEntry{Tone: features.ToneIdle, Text: "name", Mark: &features.Mark{Kind: features.PartMark, Tone: features.ToneFail}},
		},
		"line past an empty one": {
			body: features.PinBody{Tone: features.ToneDone, Parts: []features.PinPart{features.PinText(""), line}},
			want: features.PinEntry{Tone: features.ToneDone, Text: "name", Word: &features.PinSpan{Text: "live · ready", Tone: features.ToneDone}},
		},
		"own words drop a line": {
			body: features.PinBody{Sidebar: own, Parts: []features.PinPart{line}},
			want: features.PinEntry{Tone: features.ToneIdle, Text: "own words", Sub: "second"},
		},
		"own words keep a count": {
			body: features.PinBody{Sidebar: own, Parts: []features.PinPart{features.PinCount(1, "", "")}},
			want: features.PinEntry{Tone: features.ToneIdle, Text: "own words", Sub: "second",
				Mark: &features.Mark{Kind: features.PartCount, Tone: features.ToneIdle, Count: 1}},
		},
		"drawings alone": {
			body: features.PinBody{Parts: []features.PinPart{features.PinDots(), features.PinRings(), features.PinMeter(features.PinGauge{}),
				features.PinCritter("kind", "name"), features.PinText("in the Peek").InPeek()}},
			want: features.PinEntry{Tone: features.ToneIdle, Text: "name"},
			no:   true,
		},
	} {
		if got, ok := c.body.Entry("name"); ok == c.no || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: entry = %+v, %v; want %+v, %v", name, got, ok, c.want, !c.no)
		}
	}
}

func TestSidebarRowActions(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		act  features.SidebarAction
		off  string
		runs bool
	}{
		"own command":           {act: features.SidebarAction{Command: "sample-ping"}, runs: true},
		"own command, off":      {act: features.SidebarAction{Command: "sample-ping"}, off: "sample"},
		"own command, extra":    {act: features.SidebarAction{Command: "sample-ping extra"}},
		"foreign page command":  {act: features.SidebarAction{Command: "usage"}},
		"a named sender's":      {act: features.SidebarAction{Command: "trim on"}, runs: true},
		"a sender's bad arg":    {act: features.SidebarAction{Command: "trim now"}},
		"a sender's, off":       {act: features.SidebarAction{Command: "trim on"}, off: "sample"},
		"a sender's, owner off": {act: features.SidebarAction{Command: "trim on"}, off: "docker"},
		"another sender's":      {act: features.SidebarAction{Command: "sweep"}},
		"a built-in parent's":   {act: features.SidebarAction{Command: "dump"}},
		"quit":                  {act: features.SidebarAction{Command: "quit"}},
		"unknown command":       {act: features.SidebarAction{Command: "nothing"}},
		"page":                  {act: features.SidebarAction{Command: "page patrol/feature/x"}, runs: true},
		"page, off":             {act: features.SidebarAction{Command: "page patrol/feature/x"}, off: "sample", runs: true},
		"show":                  {act: features.SidebarAction{Command: "show patrol/feature/x"}, runs: true},
		"page of two words":     {act: features.SidebarAction{Command: "page tasks quit"}},
		"route":                 {act: features.SidebarAction{Route: "patrol/feature/x"}, runs: true},
		"route with a space":    {act: features.SidebarAction{Route: "tasks quit"}},
		"copy":                  {act: features.SidebarAction{Copy: "a b"}, runs: true},
		"url":                   {act: features.SidebarAction{URL: "https://example.test/x"}, runs: true},
		"url of another scheme": {act: features.SidebarAction{URL: "file:///etc/hosts"}},
		"line break in command": {act: features.SidebarAction{Command: "sample-ping\rquit"}},
		"line break in route":   {act: features.SidebarAction{Route: "tasks\nquit"}},
		"line break in copy":    {act: features.SidebarAction{Copy: "a\rquit"}},
		"line break in url":     {act: features.SidebarAction{URL: "https://example.test/\rquit"}},
		"two actions":           {act: features.SidebarAction{Copy: "a", Route: "tasks"}},
		"none":                  {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			item := c.act
			item.Label = "item"
			rows := sidebarBase(t, map[string][]features.SidebarRow{"sample": {
				{Key: "row", Command: c.act.Command, Route: c.act.Route, Copy: c.act.Copy, URL: c.act.URL},
				{Key: "menu", Route: "tasks", Menu: []features.SidebarAction{item}},
			}})(c.off)

			if got := len(rows) == 2 && rows[0].Key == "f:sample:row"; got != c.runs {
				t.Errorf("row shown %v, want %v: %+v", got, c.runs, rows)
			}

			if got := len(rows[len(rows)-1].Menu) == 1; got != c.runs {
				t.Errorf("menu item shown %v, want %v", got, c.runs)
			}
		})
	}
}

func TestPrunedText(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		ids        []int64
		what, want string
	}{
		"none":   {nil, "closed issue", ""},
		"issue":  {[]int64{81}, "closed issue", "pruned closed issue #81"},
		"issues": {[]int64{81, 82, 84}, "closed issue", "pruned 3 closed issues (#81, #82, #84)"},
		"review": {[]int64{5}, "settled review", "pruned settled review #5"},
	} {
		if got := features.PrunedText(c.ids, c.what); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestPageSection(t *testing.T) {
	t.Parallel()

	sec := features.PageSection("demo", func(context.Context) []features.PageRow {
		return []features.PageRow{
			{Tone: "bogus", Text: " first\nsecond", Link: "javascript:alert(1)", Detail: "d"},
			{Tone: features.ToneWork, Text: "web", Link: "https://example.test/x"},
			{Tone: features.ToneDone, Text: "route", Link: "#/tasks"},
			{Tone: features.ToneClaude, Text: "sidebar tone"},
		}
	})

	if sec.Key != "local_demo" || !slices.Equal(sec.Routes, []string{"patrol"}) || sec.Key != features.LocalKey("demo") {
		t.Fatalf("section %q on %v", sec.Key, sec.Routes)
	}

	got, err := sec.Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []features.PageRow{
		{Tone: features.ToneIdle, Text: "first", Detail: "d"},
		{Tone: features.ToneWork, Text: "web", Link: "https://example.test/x"},
		{Tone: features.ToneDone, Text: "route", Link: "#/tasks"},
		{Tone: features.ToneIdle, Text: "sidebar tone"},
	}

	if rows, ok := got.([]features.PageRow); !ok || !slices.Equal(rows, want) {
		t.Errorf("rows %+v, want %+v", got, want)
	}

	checkEmptyPage(t, nil)
	checkEmptyPage(t, func(context.Context) []features.PageRow { return nil })
}

// checkEmptyPage expects a section over rows that give nothing to build a non-nil empty list.
func checkEmptyPage(t *testing.T, rows func(context.Context) []features.PageRow) {
	t.Helper()

	empty, err := features.PageSection("demo", rows).Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if r, ok := empty.([]features.PageRow); !ok || r == nil || len(r) != 0 {
		t.Errorf("empty build = %#v, want a non-nil empty list", empty)
	}
}

func TestRegistryRefusesUnknownFeature(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	mods, order := fixture()
	mods[0].Name = "nothing"

	if _, err := features.NewRegistry(man, mods, order); !errors.Is(err, features.ErrModule) {
		t.Fatalf("got %v, want ErrModule", err)
	}
}

func TestRegistryRefusesDuplicateKeys(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	cases := map[string]func(mods []features.Module){
		"job":     func(m []features.Module) { m[0].Jobs[1] = spec("backup", features.JobClassLocal) },
		"command": func(m []features.Module) { m[1].Commands = append(m[1].Commands, features.Command{Name: "usage"}) },
		"section": func(m []features.Module) { m[0].Sections = append(m[0].Sections, features.BoardSection{Key: "disk"}) },
		"class":   func(m []features.Module) { m[0].Reclaim = []features.Reclaim{{Class: "copies"}} },
		"unknown sender": func(m []features.Module) {
			m[0].Commands = append(m[0].Commands, features.PageCommand("trim").SentBy("store", "nothing"))
		},
	}

	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mods, order := fixture()
			change(mods)

			if _, err := features.NewRegistry(man, mods, order); !errors.Is(err, features.ErrModule) {
				t.Fatalf("got %v, want ErrModule", err)
			}
		})
	}
}

// goodTarget is a target of feature with one reader at a step, one in an area run and the deputy.
func goodTarget(feature string) features.Target {
	return features.Target{ID: feature + ".rule", Title: "Rule", Does: "the reviewer reads it",
		Repos: features.ReposOptional, Lifecycle: features.LifecycleStanding, Proposers: []string{"steward"},
		Readers: []features.TargetReader{{Agent: "reviewer", Kind: tracker.KindPart, Step: tracker.StepReview},
			{Agent: "foreman", Run: features.RunDeep}, {Agent: tracker.AuthorDeputy}}}
}

func TestRegistryRefusesTargets(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for why, change := range map[string]func(*features.Target){
		"":                      func(*features.Target) {},
		"an id twice":           func(x *features.Target) { x.ID = "store.taken" },
		"an id outside":         func(x *features.Target) { x.ID = "docker.rule" },
		"an id without a name":  func(x *features.Target) { x.ID = "store." },
		"no title":              func(x *features.Target) { x.Title = " " },
		"no description":        func(x *features.Target) { x.Does = "" },
		"unknown repos":         func(x *features.Target) { x.Repos = "some" },
		"unknown lifecycle":     func(x *features.Target) { x.Lifecycle = "" },
		"no reader":             func(x *features.Target) { x.Readers = nil },
		"an unknown agent":      func(x *features.Target) { x.Readers[0].Agent = "nobody" },
		"an unknown proposer":   func(x *features.Target) { x.Proposers = []string{"nobody"} },
		"an unknown step":       func(x *features.Target) { x.Readers[0].Step = "nap" },
		"a step of other items": func(x *features.Target) { x.Readers[0].Step = tracker.StepTriage },
		"an unknown run":        func(x *features.Target) { x.Readers[1].Run = "nap" },
		"a run and a step":      func(x *features.Target) { x.Readers[0].Run = features.RunDeep },
		"the deputy at a step":  func(x *features.Target) { x.Readers[0].Agent = tracker.AuthorDeputy },
		"the deputy in a run":   func(x *features.Target) { x.Readers[2].Run = features.RunDeep },
	} {
		mods, order := fixture()
		taken, x := goodTarget("store"), goodTarget("store")
		taken.ID = "store.taken"

		change(&x)

		mods[1].Targets = []features.Target{taken, x}

		if _, err := features.NewRegistry(man, mods, order); errors.Is(err, features.ErrModule) != (why != "") {
			t.Errorf("%q: got %v", why, err)
		}
	}
}

func TestRegistryKeepsTargets(t *testing.T) {
	t.Parallel()

	ids := func(reg *features.Registry) []string {
		list := reg.Targets()

		out := make([]string, len(list))
		for i := range list {
			out[i] = list[i].ID
		}

		return out
	}

	base := localBase(t)

	local := localModule()
	local.Targets = []features.Target{goodTarget("sample")}

	reg, err := base.With([]features.Module{local})
	if err != nil {
		t.Fatal(err)
	}

	if got := ids(reg); !slices.Equal(got, []string{"sample.rule"}) || len(ids(base)) != 0 {
		t.Errorf("targets with the local feature %q, before it %q", got, ids(base))
	}

	local.Targets = append(local.Targets, goodTarget("sample"))

	if _, err = base.With([]features.Module{local}); !errors.Is(err, features.ErrModule) {
		t.Errorf("a local target twice: got %v, want ErrModule", err)
	}
}

func TestRegistryUnowned(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	mods, order := fixture()
	mods[0].Keeps = features.Owned{Tables: []string{"power"}, Entries: []string{".run/refresh-*.log", "[A-Z]*-[0-9]*"}}
	mods[1].Reclaim[0].Owns = features.Owned{Tables: []string{"disk_sample"}, Entries: []string{"shared/make"}}

	reg, err := features.NewRegistry(man, mods, order)
	if err != nil {
		t.Fatal(err)
	}

	got := reg.Unowned([]string{"power", "disk_sample", "stray_table"}, []string{"shared/make", ".run/refresh-a.log", "DEMO-1", ".run/stray.txt"})
	if !slices.Equal(got.Tables, []string{"stray_table"}) || !slices.Equal(got.Entries, []string{".run/stray.txt"}) {
		t.Errorf("unowned %+v, want the stray table and entry alone", got)
	}
}

func TestTableOwner(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	mods, order := fixture()
	mods[0].Keeps = features.Owned{Tables: []string{"power"}}
	mods[1].Reclaim[0].Owns = features.Owned{Tables: []string{"disk_sample"}}

	reg, err := features.NewRegistry(man, mods, order)
	if err != nil {
		t.Fatal(err)
	}

	for table, want := range map[string]string{"power": mods[0].Name, "disk_sample": mods[1].Name, "stray_table": ""} {
		if got := reg.TableOwner(table); got != want {
			t.Errorf("TableOwner(%q) = %q, want %q", table, got, want)
		}
	}
}

func TestNewRegistryRefusesBadArgs(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	text := features.Field("text", features.ArgText)
	withArgs := func(args ...features.Arg) func(m []features.Module) {
		return func(m []features.Module) { m[0].Commands[0].Args = args }
	}

	cases := map[string]func(mods []features.Module){
		"keeps":             func(m []features.Module) { m[0].Keeps.Entries = []string{".run/[a"} },
		"owns":              func(m []features.Module) { m[1].Reclaim[0].Owns.Entries = []string{"shared/make/[a"} },
		"text not last":     withArgs(text, features.Field("id", features.ArgID)),
		"enum no values":    withArgs(features.Enum("step")),
		"duplicate field":   withArgs(features.Field("id", features.ArgID), features.Field("id", features.ArgIDs)),
		"unknown kind":      withArgs(features.Field("id", "bogus")),
		"fields not a page": func(m []features.Module) { m[1].Commands[0].Args = []features.Arg{text} },
	}

	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mods, order := fixture()
			change(mods)

			if _, err := features.NewRegistry(man, mods, order); !errors.Is(err, features.ErrModule) {
				t.Fatalf("got %v, want ErrModule", err)
			}
		})
	}
}

func TestCheckWidgetCommands(t *testing.T) {
	t.Parallel()

	cmds := []features.Command{features.PageCommand("usage"), features.PageCommand("power", features.Enum("action", "on", "off")),
		{Name: "post"}}
	widget := func(names ...string) []features.Widget {
		return []features.Widget{{Name: "w", Sizes: []string{"1x1"}, Commands: names}}
	}

	if err := features.CheckWidgetCommands("f", widget("usage"), cmds); err != nil {
		t.Fatalf("good command: %v", err)
	}

	for why, ws := range map[string][]features.Widget{
		"not in the module":    widget("nosuch"),
		"needs an argument":    widget("power"),
		"not postable (empty)": widget("post"),
	} {
		if err := features.CheckWidgetCommands("f", ws, cmds); !errors.Is(err, features.ErrModule) {
			t.Errorf("%s: err = %v, want ErrModule", why, err)
		}
	}

	if err := features.CheckWidgetCommands("f", widget("usage"), nil); !errors.Is(err, features.ErrModule) {
		t.Errorf("no module: err = %v, want ErrModule", err)
	}
}

func TestRegistryRefusesJobOutsideManifest(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	cases := map[string]func(mods []features.Module){
		"job": func(m []features.Module) { m[0].Jobs = append(m[0].Jobs, spec("backup-more", features.JobClassLocal)) },
	}

	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			mods, order := fixture()
			change(mods)

			if _, err := features.NewRegistry(man, mods, append(order, "backup-more")); !errors.Is(err, features.ErrModule) {
				t.Fatalf("got %v, want ErrModule", err)
			}
		})
	}
}

func TestRegistryRefusesUnknownRoute(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	mods, order := fixture()
	mods[0].Sections[0].Routes = []string{"nowhere"}

	if _, err := features.NewRegistry(man, mods, order); !errors.Is(err, features.ErrModule) {
		t.Fatalf("got %v, want ErrModule", err)
	}
}

func TestRegistryJobOrder(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	mods, order := fixture()

	reg, err := features.NewRegistry(man, mods, order)
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, 0, len(order))
	for _, j := range reg.Jobs() {
		got = append(got, j.ID)
	}

	if !slices.Equal(got, order) {
		t.Errorf("jobs %v, want %v", got, order)
	}

	for name, bad := range map[string][]string{
		"misses":  order[:3],
		"repeats": {"backup", "backup", "docker-usage", "disk"},
		"unknown": {"backup", "docker-usage", "disk", "elsewhere"},
	} {
		if _, err := features.NewRegistry(man, mods, bad); !errors.Is(err, features.ErrModule) {
			t.Errorf("an order that %s: got %v, want ErrModule", name, err)
		}
	}
}

// runFixture is the fixture with every run but the loop's.
func runFixture() (mods []features.Module, order []string) {
	mods, order = fixture()

	for i := range mods {
		for k := range mods[i].Jobs {
			if j := &mods[i].Jobs[k]; j.Scheduled() {
				j.Run = func(context.Context) error { return nil }
			}
		}

		for k := range mods[i].Commands {
			mods[i].Commands[k].Run = func(context.Context, string) (bool, error) { return false, nil }
		}

		for k := range mods[i].Reclaim {
			c, run := &mods[i].Reclaim[k], copiesRun()
			c.Keep, c.Held, c.Drop = run.Keep, run.Held, run.Drop
		}
	}

	return mods, order
}

// wantNoRun fails unless err is ErrModule naming the module and the id.
func wantNoRun(t *testing.T, err error, module, id string) {
	t.Helper()

	if !errors.Is(err, features.ErrModule) || !strings.Contains(err.Error(), module) || !strings.Contains(err.Error(), strconv.Quote(id)) {
		t.Errorf("got %v, want ErrModule naming %s and %s", err, module, id)
	}
}

func TestCheckRunsRefusesMissingRun(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	check := func(change func([]features.Module)) error {
		mods, order := runFixture()
		change(mods)

		reg, err := features.NewRegistry(man, mods, order)
		if err != nil {
			t.Fatal(err)
		}

		if got := reg.PageCommands(); len(got) != 1 || got[0].Name != "usage" {
			t.Errorf("page commands %v, want usage alone: dump has no pattern", got)
		}

		return reg.CheckRuns()
	}

	if err := check(func([]features.Module) {}); err != nil {
		t.Fatalf("a run for every job but the loop: %v", err)
	}

	wantNoRun(t, check(func(m []features.Module) { m[1].Jobs[0].Run = nil }), "store", "backup")
	wantNoRun(t, check(func(m []features.Module) { m[1].Commands[0].Run = nil }), "store", "dump")
	wantNoRun(t, check(func(m []features.Module) { m[1].Switches = []features.Switch{goodSwitch("copies")} }), "store", "copies")

	noEffect := goodSwitch("advised")
	noEffect.Advised, noEffect.IsSet = true, func(context.Context) (bool, error) { return false, nil }

	wantNoRun(t, check(func(m []features.Module) { m[1].Switches = []features.Switch{noEffect} }), "store", "advised")
}

func goodSwitch(key string) features.Switch {
	return features.Switch{Key: key, Doc: "what it does", Default: "off", Store: "patrol.db: x",
		Values: features.Choices("usage", "state", nil, "on", "off")}
}

func TestRegistryRefusesBadSwitch(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for why, change := range map[string]func(s *features.Switch, l *features.SettingLink){
		"good": func(*features.Switch, *features.SettingLink) {},
		"good, an empty default no command sets": func(s *features.Switch, _ *features.SettingLink) {
			s.Default, s.Values = "", append(s.Values, features.Choice{})
		},
		"good, open to advice":        func(s *features.Switch, _ *features.SettingLink) { s.Advised = true },
		"advice on a dotted key":      func(s *features.Switch, _ *features.SettingLink) { s.Key, s.Advised = "a.b", true },
		"no key":                      func(s *features.Switch, _ *features.SettingLink) { s.Key = "" },
		"no description":              func(s *features.Switch, _ *features.SettingLink) { s.Doc = "" },
		"no store":                    func(s *features.Switch, _ *features.SettingLink) { s.Store = "" },
		"no values":                   func(s *features.Switch, _ *features.SettingLink) { s.Values = nil },
		"an empty default not listed": func(s *features.Switch, _ *features.SettingLink) { s.Default = "" },
		"a value without a command":   func(s *features.Switch, _ *features.SettingLink) { s.Values[0].Command = "" },
		"another module's key":        func(s *features.Switch, _ *features.SettingLink) { s.Key = "taken" },
		"the key of patrol's switch":  func(s *features.Switch, _ *features.SettingLink) { s.Key = features.SwitchEnable },
		"a link with a switch's key":  func(_ *features.Switch, l *features.SettingLink) { l.Key = "taken" },
		"a link without description":  func(_ *features.Switch, l *features.SettingLink) { l.Doc = "" },
		"a link without target":       func(_ *features.Switch, l *features.SettingLink) { l.To = "" },
	} {
		mods, order := fixture()
		s, l := goodSwitch("own"), features.SettingLink{Key: "rules", Doc: "the rules", To: "#/disk"}

		change(&s, &l)

		mods[0].Switches, mods[0].Links = []features.Switch{s}, []features.SettingLink{l}
		mods[1].Switches = []features.Switch{goodSwitch("taken")}

		if _, err := features.NewRegistry(man, mods, order); errors.Is(err, features.ErrModule) == strings.HasPrefix(why, "good") {
			t.Errorf("%q: got %v", why, err)
		}
	}

	base := localBase(t)

	for range 2 { // a refused With leaves the key free in base
		local := localModule()
		local.Switches = []features.Switch{goodSwitch("own"), goodSwitch("own")}

		if _, err := base.With([]features.Module{local}); !errors.Is(err, features.ErrModule) {
			t.Errorf("a local switch twice: got %v, want ErrModule", err)
		}
	}

	local, advised := localModule(), goodSwitch("own")
	advised.Advised = true
	local.Switches = []features.Switch{advised}

	if _, err := base.With([]features.Module{local}); !errors.Is(err, features.ErrModule) || !strings.Contains(err.Error(), "local") {
		t.Errorf("a local switch open to advice: got %v, want ErrModule", err)
	}
}

func TestRegistrySubscriptionChecks(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	run := func(context.Context, store.Querier, *journal.Event) error { return nil }
	sub := func(name, kind string, match ...string) features.Subscription {
		s := features.Subscription{Name: name, Kind: kind, Run: run}
		for _, k := range match {
			s.Match = map[string][]string{k: {"x"}}
		}

		return s
	}

	// subs are the subscriptions of the modules of jira, issues and reviews, whose rows hear a, b and c.
	type subs struct{ jira, issues, reviews []features.Subscription }

	registry := func(s subs) (*features.Registry, error) {
		mods, order := fixture()

		for name, list := range map[string][]features.Subscription{"jira": s.jira, "issues": s.issues, "reviews": s.reviews} {
			if list != nil {
				mods = append(mods, features.Module{Name: name, Subscriptions: list})
			}
		}

		return features.NewRegistry(man, mods, order)
	}

	one := func(s features.Subscription) []features.Subscription { return []features.Subscription{s} }
	heardA, heardB := sub("a", "item.state", "to"), sub("b", "step.ended")

	reg, err := registry(subs{jira: one(heardA), issues: one(heardB)})
	if err != nil {
		t.Fatalf("item.state and step.ended are in the manifest's events and hears: %v", err)
	}

	if got := reg.Subscriptions(); len(got) != 2 || got[0].Name != "b" || got[1].Name != "a" {
		t.Errorf("subscriptions %+v, want the modules' in manifest order", got)
	}

	refuse := func(what string, s subs) {
		t.Helper()

		if _, rerr := registry(s); !errors.Is(rerr, features.ErrModule) {
			t.Errorf("%s: got %v, want ErrModule", what, rerr)
		}
	}

	refuse("a name twice", subs{issues: one(heardB), jira: one(sub("b", "item.state", "to"))})
	refuse("a kind twice", subs{issues: one(heardB), jira: one(sub("a", "step.ended"))})
	refuse("a kind twice in one module", subs{issues: []features.Subscription{heardB, sub("c", "step.ended")}})
	refuse("a kind no feature lists", subs{jira: one(sub("a", "nothing.happened"))})
	refuse("no name", subs{jira: one(sub("", "item.state", "to"))})
	refuse("no kind", subs{jira: one(sub("a", ""))})
	refuse("a subscription its feature does not hear", subs{jira: one(sub("d", "item.state", "to"))})
	refuse("other match keys than its hear", subs{jira: one(sub("a", "item.state", "from"))})
	refuse("a hear with no subscription", subs{jira: []features.Subscription{}})
	refuse("a match key outside the kind's keys", subs{reviews: one(sub("c", "item.state", "nope"))})
}

func TestSubscriptionNeedsRun(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	mods, order := runFixture()
	mods = append(mods, features.Module{Name: "jira",
		Subscriptions: []features.Subscription{{Name: "a", Kind: "item.state", Match: map[string][]string{"to": {"x"}}}}})

	reg, err := features.NewRegistry(man, mods, order)
	if err != nil {
		t.Fatalf("a declaration has no run yet: %v", err)
	}

	wantNoRun(t, reg.CheckRuns(), "jira", "a")

	mods, order = fixture()

	if reg, err = features.NewRegistry(man, mods, order); err != nil {
		t.Fatal(err)
	}

	late := features.Module{Name: "jira",
		Subscriptions: []features.Subscription{{Name: "a", Kind: "item.state", Match: map[string][]string{"to": {"x"}}}}}

	if _, err = reg.With([]features.Module{late}); !errors.Is(err, features.ErrModule) {
		t.Errorf("With a subscription without a run: got %v, want ErrModule", err)
	}

	late.Subscriptions[0].Run = func(context.Context, store.Querier, *journal.Event) error { return nil }

	with, err := reg.With([]features.Module{late})
	if err != nil {
		t.Fatal(err)
	}

	if got := with.Subscriptions(); len(got) != 1 || got[0].Run == nil {
		t.Errorf("With: subscriptions %+v, want the one with its run", got)
	}
}

func TestBindRefusesClassRuns(t *testing.T) {
	t.Parallel()

	man := manifestFixture(t)

	for name, change := range map[string]func(*features.Reclaim){
		"a class without held": func(c *features.Reclaim) { c.Held = nil },
		"a class without drop": func(c *features.Reclaim) { c.Drop = nil },
	} {
		mods, order := runFixture()
		change(&mods[1].Reclaim[0])

		reg, err := features.NewRegistry(man, mods, order)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		wantNoRun(t, reg.CheckRuns(), "store", "copies")
	}

	mods, _ := fixture()

	reg, err := features.NewRegistry(man, mods[:1], []string{"docker-usage", "docker-disk"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = reg.With([]features.Module{{Name: "store", Reclaim: []features.Reclaim{{Class: "copies"}}}})
	wantNoRun(t, err, "store", "copies")
}

func localModule() features.Module {
	run := func(context.Context) error { return nil }

	return features.Module{
		Name:     "sample",
		Jobs:     []features.Job{{ID: "sample/tick", Class: features.JobClassLocal, Label: "Tick", Run: run}},
		Commands: []features.Command{{Name: "sample-ping", Page: true, Run: func(context.Context, string) (bool, error) { return false, nil }}},
		Sections: []features.BoardSection{{Key: "sample", Routes: []string{"patrol"}}},
		Pins:     []features.Pin{{Name: "links", Sizes: []string{"1x1"}, Build: emptyPin}},
	}
}

// localBase is the fixture's registry with the sample feature in the local set and docker/hub under docker.
func localBase(t *testing.T) *features.Registry {
	t.Helper()

	man := manifestFixture(t)

	if err := man.SetSubs(features.Set{"docker/hub": {Parent: "docker"}}); err != nil {
		t.Fatal(err)
	}

	if err := man.SetLocal(features.Set{"sample": sampleFeature()}); err != nil {
		t.Fatal(err)
	}

	mods, order := fixture()

	base, err := features.NewRegistry(man, mods, order)
	if err != nil {
		t.Fatal(err)
	}

	return base
}

func TestRegistryWithLocalModule(t *testing.T) {
	t.Parallel()

	base := localBase(t)

	reg, err := base.With([]features.Module{localModule()})
	if err != nil {
		t.Fatal(err)
	}

	sched := reg.ScheduledJobs()
	if _, ok := reg.Job("sample/tick"); !ok || sched[len(sched)-1].ID != "sample/tick" {
		t.Errorf("the local job is not last in the start order: %v", sched)
	}

	if _, ok := reg.Command("sample-ping"); !ok || len(reg.PageCommands()) != 2 || len(reg.Sections()) != 4 {
		t.Errorf("commands %v and sections %v lack the local feature's", reg.PageCommands(), reg.Sections())
	}

	if _, ok := base.Job("sample/tick"); ok || len(base.Modules()) != 2 {
		t.Error("With changed the registry it was called on")
	}

	if pin, ok := reg.Pin("sample", "links"); !ok || pin.Build == nil {
		t.Errorf("the local pin = %+v, %v", pin, ok)
	}

	if _, ok := reg.Pin("docker", "links"); ok {
		t.Error("docker has the sample's pin")
	}

	if pin, ok := reg.Pin("docker/hub", "images"); !ok || pin.Name != "images" {
		t.Errorf("the pin docker/hub has of its parent = %+v, %v", pin, ok)
	}
}

func TestRegistryWithRefuses(t *testing.T) {
	t.Parallel()

	base := localBase(t)

	reg, err := base.With([]features.Module{localModule()})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = reg.With([]features.Module{localModule()}); !errors.Is(err, features.ErrModule) {
		t.Errorf("a module twice: got %v, want ErrModule", err)
	}

	for why, change := range map[string]func(*features.Module){
		"a job missing from its entry": func(m *features.Module) { m.Jobs[0].ID = "sample/other" },
		"a duplicate board key":        func(m *features.Module) { m.Sections[0].Key = "disk" },
		"an unknown route":             func(m *features.Module) { m.Sections[0].Routes = []string{"nowhere"} },
		"a scheduled job without run":  func(m *features.Module) { m.Jobs[0].Run = nil },
		"a command without a run":      func(m *features.Module) { m.Commands[0].Run = nil },
		"a pin without a build":        func(m *features.Module) { m.Pins[0].Build = nil },
		"a duplicate command":          func(m *features.Module) { m.Commands[0].Name = "usage" },
		"an unknown feature":           func(m *features.Module) { m.Name = "nothing" },
	} {
		m := localModule()
		change(&m)

		if _, err = base.With([]features.Module{m}); !errors.Is(err, features.ErrModule) {
			t.Errorf("%s: got %v, want ErrModule", why, err)
		}
	}
}

func TestNewRegistryWidgetCommands(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		feature string // the feature whose widget offers the command
		cmd     string
		module  []features.Command // docker's commands
		wantErr bool
	}{
		{"offered by the module", "docker", "usage", []features.Command{features.PageCommand("usage", features.Field("jobs", features.ArgJobs).Opt())}, false},
		{"not in the module", "docker", "nosuch", []features.Command{features.PageCommand("usage")}, true},
		{"needs an argument", "docker", "power", []features.Command{features.PageCommand("power", features.Enum("action", "on", "off"))}, true},
		{"not the page's", "docker", "usage", []features.Command{{Name: "usage"}}, true},
		{"feature without a module", "store", "usage", nil, true},
	}

	for _, c := range cases {
		rows := fixtureRows()
		f := rows[c.feature]
		f.Widgets = []features.Widget{{Name: "w", Sizes: []string{"1x1"}, Commands: []string{c.cmd}}}
		rows[c.feature] = f

		man, err := features.NewManifest(rows, nil)
		if err != nil {
			t.Fatal(err)
		}

		for i := range c.module {
			c.module[i].Run = func(context.Context, string) (bool, error) { return false, nil }
		}

		mods := []features.Module{{Name: "docker", Commands: c.module}}

		_, err = features.NewRegistry(man, mods, nil)
		if c.wantErr != errors.Is(err, features.ErrModule) || (!c.wantErr && err != nil) {
			t.Errorf("%s: err = %v, want ErrModule %v", c.name, err, c.wantErr)
		}
	}
}

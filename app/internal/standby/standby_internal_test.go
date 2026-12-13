package standby

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/repocfg"
	"patrol/internal/store/storetest"
)

var t0 = time.Unix(1_000_000, 0)

const (
	docker = "docker"
	kind   = "kind"
)

// opt edits a node of a Moves case.
type opt func(*Node)

func needing(n *Node)   { n.Need = []string{"part x"} }
func off(n *Node)       { n.On = false }
func kept(n *Node)      { n.Kept = true }
func unmanaged(n *Node) { n.Power = Power{} }

func tapped(verb string) opt { return func(n *Node) { n.On, n.Row.Requested = false, verb } }

func failedAgo(ago time.Duration) opt {
	return func(n *Node) { n.Row.Error, n.Row.TriedAt = "boom", t0.Add(-ago) }
}

// nodeOf is a node with its switch on, up or down, needed last ago before t0.
func nodeOf(name string, pw *Power, up bool, ago time.Duration, needs []string, opts []opt) Node {
	n := Node{Name: name, Needs: needs, Power: *pw, On: true, Up: up, Row: Row{NeededAt: t0.Add(-ago)}}
	for _, o := range opts {
		o(&n)
	}

	return n
}

func dockerNode(up bool, ago time.Duration, opts ...opt) Node {
	pw := Power{Start: []string{"vm", "start"}, Stop: []string{"vm", "stop"}, Idle: 30 * time.Minute, Retry: 5 * time.Minute}

	return nodeOf(docker, &pw, up, ago, nil, opts)
}

func kindNode(up bool, ago time.Duration, opts ...opt) Node {
	pw := Power{Start: []string{"kind", "start"}, Stop: []string{"kind", "stop"}, Cluster: "dev", Idle: 10 * time.Minute,
		Retry: 5 * time.Minute}

	return nodeOf(kind, &pw, up, ago, []string{docker}, opts)
}

func TestMoves(t *testing.T) {
	t.Parallel()

	dockerStart := Move{Feature: docker, Verb: VerbStart}
	dockerStop := Move{Feature: docker, Verb: VerbStop}
	kindStart := Move{Feature: kind, Verb: VerbStart}
	kindStop := Move{Feature: kind, Verb: VerbStop}
	recently, longAgo := failedAgo(time.Minute), failedAgo(10*time.Minute)

	cases := []struct {
		name  string
		nodes []Node
		want  []Move
	}{
		{"needed docker down starts", []Node{dockerNode(false, 0, needing), kindNode(false, 0)}, []Move{dockerStart}},
		{"kind need starts docker then kind", []Node{dockerNode(false, 0), kindNode(false, 0, needing)}, []Move{dockerStart, kindStart}},
		{"kind listed first still waits for docker", []Node{kindNode(false, 0, needing), dockerNode(false, 0)},
			[]Move{dockerStart, kindStart}},
		{"kind starts once docker is up", []Node{dockerNode(true, 0), kindNode(false, 0, needing)}, []Move{kindStart}},
		{"up and needed does nothing", []Node{dockerNode(true, 0), kindNode(true, 0, needing)}, nil},
		{"docker idle stops", []Node{dockerNode(true, 31*time.Minute), kindNode(false, 0)}, []Move{dockerStop}},
		{"docker not idle long enough", []Node{dockerNode(true, 29*time.Minute), kindNode(false, 0)}, nil},
		{"docker waits for kind to go", []Node{dockerNode(true, time.Hour), kindNode(true, time.Hour)}, []Move{kindStop}},
		{"kind idle clock is its own", []Node{dockerNode(true, time.Hour), kindNode(true, 5*time.Minute)}, nil},
		{"kind stops after its idle", []Node{dockerNode(true, 0, needing), kindNode(true, 11*time.Minute)}, []Move{kindStop}},
		{"keep holds docker", []Node{dockerNode(true, time.Hour, kept), kindNode(false, 0)}, nil},
		{"docker unmanaged never stops", []Node{dockerNode(true, time.Hour, unmanaged), kindNode(false, 0)}, nil},
		{"docker unmanaged down holds kind", []Node{dockerNode(false, 0, unmanaged), kindNode(false, 0, needing)}, nil},
		{"unmanaged docker never starts", []Node{dockerNode(false, 0, needing, unmanaged)}, nil},
		{"kind unmanaged lets docker stop", []Node{dockerNode(true, time.Hour), kindNode(true, time.Hour, unmanaged)}, []Move{dockerStop}},
		{"failed start waits for retry", []Node{dockerNode(false, 0, needing, recently)}, nil},
		{"failed start retries after the wait", []Node{dockerNode(false, 0, needing, longAgo)}, []Move{dockerStart}},
		{"failed docker start holds kind", []Node{dockerNode(false, 0, recently), kindNode(false, 0, needing)}, nil},
		{"failed stop waits for retry", []Node{dockerNode(true, time.Hour, recently)}, nil},
		{"switch off runs nothing", []Node{dockerNode(false, 0, needing, off), kindNode(false, 0, needing, off)}, nil},
		{"switch off idle stops nothing", []Node{dockerNode(true, time.Hour, off)}, nil},
		{"each switch is its own", []Node{dockerNode(true, time.Hour, off), kindNode(true, time.Hour)}, []Move{kindStop}},
		{"kind's switch off holds no docker stop", []Node{dockerNode(true, time.Hour), kindNode(true, time.Hour, off)}, nil},
		{"tapped docker start", []Node{dockerNode(false, 0, tapped(VerbStart)), kindNode(false, 0)}, []Move{dockerStart}},
		{"tapped start of an up feature is nothing", []Node{dockerNode(true, 0, tapped(VerbStart))}, nil},
		{"tapped kind start brings docker first", []Node{dockerNode(false, 0, off), kindNode(false, 0, tapped(VerbStart))},
			[]Move{{Feature: docker, Verb: VerbStart, For: kind}, kindStart}},
		{"tapped kind start with docker up", []Node{dockerNode(true, 0), kindNode(false, 0, tapped(VerbStart))}, []Move{kindStart}},
		{"tapped docker stop takes kind first", []Node{dockerNode(true, 0, tapped(VerbStop)), kindNode(true, 0)},
			[]Move{{Feature: kind, Verb: VerbStop, For: docker}, dockerStop}},
		{"tapped docker stop with kind down", []Node{dockerNode(true, 0, tapped(VerbStop)), kindNode(false, 0)}, []Move{dockerStop}},
		{"tapped kind stop", []Node{dockerNode(true, 0), kindNode(true, 0, tapped(VerbStop))}, []Move{kindStop}},
		{"tap ignores retry", []Node{dockerNode(false, 0, recently, tapped(VerbStart))}, []Move{dockerStart}},
		{"tap of an unmanaged feature", []Node{dockerNode(false, 0, unmanaged, tapped(VerbStart))}, nil},
		{"tap with the switch on is nothing", []Node{dockerNode(false, 0, func(n *Node) { n.Row.Requested = VerbStart })}, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := Moves(tc.nodes, t0); !slices.Equal(got, tc.want) {
				t.Errorf("moves %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestNeeded(t *testing.T) {
	t.Parallel()

	nodes := []Node{
		{Name: "vm"},
		{Name: docker, Needs: []string{"vm"}},
		{Name: kind, Needs: []string{docker}, Need: []string{"devkube core"}},
		{Name: "other", Needs: []string{"vm"}},
	}

	want := map[string][]string{"vm": {docker}, docker: {kind}, kind: {"devkube core"}, "other": nil}
	if got := Needed(nodes); !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("needed %v, want %v", got, want)
	}

	nodes[2].Need = nil
	nodes[1].Need = []string{"T-1"}

	want = map[string][]string{"vm": {docker}, docker: {"T-1"}, kind: nil, "other": nil}
	if got := Needed(nodes); !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("needed %v, want %v", got, want)
	}
}

func TestPowerValidate(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		p    Power
		ok   bool
	}{
		{"empty", Power{}, true},
		{"both commands", Power{Start: []string{"a"}, Stop: []string{"b"}}, true},
		{"only start", Power{Start: []string{"a"}}, false},
		{"only stop", Power{Stop: []string{"a"}}, false},
		{"switch", Power{Switch: true}, true},
		{"switch with start and stop", Power{Switch: true, Start: []string{"a"}, Stop: []string{"b"}}, false},
		{"negative idle", Power{Idle: -time.Second}, false},
		{"negative start_wait", Power{StartWait: -time.Second}, false},
		{"negative retry", Power{Retry: -time.Second}, false},
	} {
		err := tc.p.Validate()
		if tc.ok != (err == nil) || err != nil && !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v, want ok=%v", tc.name, err, tc.ok)
		}
	}
}

func TestPowerDefaults(t *testing.T) {
	t.Parallel()

	p := Power{Idle: time.Minute}
	if err := p.Validate(); err != nil || p.Idle != time.Minute || p.StartWait != 3*time.Minute || p.Retry != 5*time.Minute {
		t.Errorf("defaults: %+v, %v", p, err)
	}

	if (&Power{}).Managed() || (&Power{Cluster: "dev"}).Managed() || !(&Power{Start: []string{"a"}, Stop: []string{"b"}}).Managed() {
		t.Error("managed: want start and stop, a cluster alone is not")
	}
}

func TestConfigPower(t *testing.T) {
	t.Parallel()

	var none *Config

	if none.DockerPower() != nil {
		t.Fatal("a nil config has a power")
	}

	c := DefaultConfig()
	c.Start, c.Stop, c.Idle = []string{"vm", "start"}, []string{"vm", "stop"}, time.Hour

	want := &Power{Start: c.Start, Stop: c.Stop, Keep: c.Containers, Idle: time.Hour, StartWait: c.StartWait, Retry: c.Retry}
	if d := c.DockerPower(); !samePower(d, want) {
		t.Errorf("docker power %+v, want %+v", d, want)
	}
}

func samePower(a, b *Power) bool {
	return slices.Equal(a.Start, b.Start) && slices.Equal(a.Stop, b.Stop) && slices.Equal(a.Keep, b.Keep) &&
		a.Idle == b.Idle && a.StartWait == b.StartWait && a.Retry == b.Retry && a.Cluster == b.Cluster
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		edit func(*Config)
		ok   bool
	}{
		{"defaults", func(*Config) {}, true},
		{"both commands", func(c *Config) { c.Start, c.Stop = []string{"a"}, []string{"b"} }, true},
		{"only start", func(c *Config) { c.Start = []string{"a"} }, false},
		{"only stop", func(c *Config) { c.Stop = []string{"a"} }, false},
		{"empty status", func(c *Config) { c.Status = nil }, false},
		{"empty containers", func(c *Config) { c.Containers = nil }, false},
		{"zero idle", func(c *Config) { c.Idle = 0 }, false},
		{"negative start_wait", func(c *Config) { c.StartWait = -time.Second }, false},
		{"zero retry", func(c *Config) { c.Retry = 0 }, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c := DefaultConfig()
			tc.edit(c)

			err := c.Validate()
			if tc.ok != (err == nil) {
				t.Errorf("validate: %v, want ok=%v", err, tc.ok)
			}

			if err != nil && !errors.Is(err, ErrConfig) {
				t.Errorf("error %v is not ErrConfig", err)
			}
		})
	}
}

func TestWaits(t *testing.T) {
	t.Parallel()

	c := DefaultConfig()
	c.Repositories = repocfg.Config{
		"group/skip":  {Docker: repocfg.Docker{Without: true}},
		"group/other": {Make: repocfg.Make{Targets: []string{"check"}}},
	}

	if c.Waits("group/skip") || c.Waits("group/skip/") {
		t.Error("a repo with docker.without waits")
	}

	if !c.Waits("group/other") || !c.Waits("") {
		t.Error("a repo without docker.without does not wait")
	}

	var nilConfig *Config

	if !nilConfig.Waits("any") {
		t.Error("a nil config does not wait")
	}
}

func openStore(t *testing.T, root string) *Store {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), DB: filepath.Join(root, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return NewStore(db)
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func rowOf(t *testing.T, s *Store, feature string) Row {
	t.Helper()

	rows, err := s.Rows(t.Context(), []string{docker, kind})
	noErr(t, err)

	return rows[feature]
}

func TestStoreSwitchPerFeature(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := openStore(t, t.TempDir())
	now := t0

	s.Now = func() time.Time { return now }

	if w, err := s.Get(ctx, docker); err != nil || w.On {
		t.Fatalf("a fresh switch is %+v, %v, want off", w, err)
	}

	noErr(t, s.Request(ctx, docker, VerbStart))
	noErr(t, s.Request(ctx, kind, VerbStart))
	noErr(t, s.Set(ctx, docker, true, "user"))

	if r := rowOf(t, s, docker); r.Requested != "" || !r.NeededAt.Equal(t0) || !r.On || r.By != "user" {
		t.Errorf("docker after turning on: %+v, want on, no request and needed_at %v", r, t0)
	}

	if r := rowOf(t, s, kind); r.Requested != VerbStart || !r.NeededAt.IsZero() || s.On(ctx, kind) {
		t.Errorf("kind after docker's switch: %+v, want its tap and clock left alone", r)
	}

	checkIdleClock(t, s, func(at time.Time) { now = at })
}

// checkIdleClock: turning docker's switch on again keeps its idle clock, off and on restarts it.
func checkIdleClock(t *testing.T, s *Store, setNow func(time.Time)) {
	t.Helper()

	ctx, later := t.Context(), t0.Add(time.Hour)
	setNow(later)

	noErr(t, s.Set(ctx, docker, true, "user"))

	if r := rowOf(t, s, docker); !r.NeededAt.Equal(t0) {
		t.Errorf("turning on twice moved the idle clock: %+v", r)
	}

	noErr(t, s.Set(ctx, docker, false, "user"))
	noErr(t, s.Set(ctx, docker, true, "user"))

	if r := rowOf(t, s, docker); !r.NeededAt.Equal(later) {
		t.Errorf("turning on again kept the old clock: %+v", r)
	}
}

func TestStoreSwitchSurvivesReopen(t *testing.T) {
	t.Parallel()

	ctx, root := t.Context(), t.TempDir()
	p := &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), DB: filepath.Join(root, "patrol.db")}

	db, err := storetest.Open(t, p)
	noErr(t, err)
	noErr(t, NewStore(db).Set(ctx, kind, true, "user"))
	noErr(t, db.Close())

	again, err := storetest.Open(t, p)
	noErr(t, err)

	if w, gerr := NewStore(again).Get(ctx, kind); gerr != nil || !w.On || w.By != "user" {
		t.Errorf("after a reopen the switch is %+v, %v, want on by user", w, gerr)
	}
}

func TestStoreRequest(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := openStore(t, t.TempDir())

	if err := s.Request(ctx, kind, "restart"); !errors.Is(err, ErrConfig) {
		t.Errorf("an unknown verb: %v", err)
	}

	noErr(t, s.Request(ctx, kind, VerbStop))

	if r := rowOf(t, s, kind); r.Requested != VerbStop {
		t.Errorf("request not stored: %+v", r)
	}

	noErr(t, s.Set(ctx, docker, true, "user"))

	if err := s.Request(ctx, docker, VerbStart); !errors.Is(err, ErrAuto) {
		t.Errorf("a tap with the feature's switch on: %v", err)
	}

	if err := s.Request(ctx, kind, VerbStart); err != nil {
		t.Errorf("a tap with another feature's switch on: %v", err)
	}
}

func TestStoreMarks(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := openStore(t, t.TempDir())

	noErr(t, s.Failed(ctx, docker, t0, "boom"))
	noErr(t, s.Want(ctx, kind))
	noErr(t, s.Slept(ctx, kind, t0))

	rows, err := s.Rows(ctx, []string{docker, kind, "vm"})
	noErr(t, err)

	if d, k := rows[docker], rows[kind]; d.Error != "boom" || !d.TriedAt.Equal(t0) || k.WantedAt.IsZero() || !k.SleptAt.Equal(t0) {
		t.Fatalf("rows %+v", rows)
	}

	if rows["vm"].Feature != "vm" {
		t.Errorf("a feature with no row: %+v", rows["vm"])
	}

	if only, oerr := s.Rows(ctx, []string{kind}); oerr != nil || len(only) != 1 {
		t.Errorf("rows of kind alone: %+v %v", only, oerr)
	}

	noErr(t, s.Succeeded(ctx, docker))
	noErr(t, s.Slept(ctx, kind, time.Time{}))

	if r := rowOf(t, s, docker); r.Error != "" {
		t.Errorf("error kept: %+v", r)
	}

	if r := rowOf(t, s, kind); !r.SleptAt.IsZero() {
		t.Errorf("sleep kept: %+v", r)
	}
}

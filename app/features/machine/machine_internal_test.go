package machine

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/sdk"
	"patrol/sdk/machine"
	"patrol/sdk/sdktest"
)

// host is a Host over one database and a registry; the rest of the interface is nil.
type host struct {
	sdk.CoreHost

	db      *sql.DB
	owners  map[int]machine.Owner
	reg     *checks.Registry
	applied int
	pushed  []string
}

func (h *host) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore("test", h.db)
}
func (h *host) CheckRegistry() *checks.Registry { return h.reg }

func (h *host) Push(keys ...string) { h.pushed = append(h.pushed, keys...) }

func (h *host) ApplyChecks(context.Context, time.Time) error {
	h.applied++

	return nil
}

func (h *host) MachineOwners(context.Context) (map[int]machine.Owner, error) {
	return h.owners, nil
}

// newHost is a host whose registry holds the feature's declared checks.
func newHost(t *testing.T, db *sql.DB) *host {
	t.Helper()

	declared := checks.Config(Row().CheckRows)
	if err := declared.Validate(); err != nil {
		t.Fatal(err)
	}

	return &host{db: db, reg: checks.NewRegistry(&declared, t.TempDir())}
}

func (h *host) state(name string) checks.State {
	statuses := h.reg.Statuses()
	for i := range statuses {
		if statuses[i].Name == name {
			return statuses[i].State
		}
	}

	return ""
}

func (h *host) output(name string) string {
	statuses := h.reg.Statuses()
	for i := range statuses {
		if statuses[i].Name == name {
			return statuses[i].Output
		}
	}

	return ""
}

var errFailed = errors.New("failed")

// testSampleKeep and testMacmon are the sample retention and the macmon bound a test site sets.
const (
	testSampleKeep = 7 * 24 * time.Hour
	testMacmon     = 5 * time.Second
)

func testLimits() Config {
	return Config{CPUStop: 95, SwapStop: 8, PressureStop: 70, TempStop: 95, SampleKeep: testSampleKeep, MacmonTimeout: testMacmon}
}

// calm is a host under every limit.
func calm() *machine.Host {
	return &machine.Host{Tiers: []machine.Tier{{Label: "S", Cores: 6, ActiveRatio: 0.5}, {Label: "P", Cores: 12, ActiveRatio: 0.1}},
		CPUTemp: 60, SwapUsed: gib, MemPressure: new(20)}
}

// feeder feeds m times samples, over's when it is not nil, and wants check in state want with the others up.
func feeder(t *testing.T, h *host, check string) func(over func(*machine.Host), times int, want checks.State) {
	t.Helper()

	m := New(h, testLimits(), Deps{})

	return func(over func(*machine.Host), times int, want checks.State) {
		t.Helper()

		for range times {
			s := calm()
			if over != nil {
				over(s)
			}

			if err := m.judge(t.Context(), s, time.Now()); err != nil {
				t.Fatal(err)
			}
		}

		for _, name := range checkNames() {
			expect := checks.Up
			if name == check {
				expect = want
			}

			if got := h.state(name); got != expect {
				t.Fatalf("%s is %s after %d more samples, want %s", name, got, times, expect)
			}
		}
	}
}

func TestOverloadChecksHysteresis(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, check string
		over        func(*machine.Host)
		// out is the down check's output, unchecked when empty.
		out string
	}{
		{"all cores", checkCPU, func(s *machine.Host) { s.Tiers[0].ActiveRatio, s.Tiers[1].ActiveRatio = 0.99, 0.98 },
			"98% of all cores active, limit 95%: S cluster 99%, P cluster 98%"},
		{"swap alone", checkMemory, func(s *machine.Host) { s.SwapUsed, s.MemPressure = 9*gib, nil }, ""},
		{"pressure alone", checkMemory, func(s *machine.Host) { s.MemPressure = new(71) }, ""},
		{"thermal", checkThermal, func(s *machine.Host) { s.CPUTemp = 96 }, ""},
		{"hottest sensor over a cool average", checkThermal, func(s *machine.Host) { s.CPUMax = 96 }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, nil)
			feed := feeder(t, h, tc.check)

			feed(tc.over, 1, checks.Up)
			feed(tc.over, 1, checks.Up)
			feed(tc.over, 1, checks.Down)

			if got := h.output(tc.check); tc.out != "" && got != tc.out {
				t.Errorf("%s says %q, want %q", tc.check, got, tc.out)
			}

			feed(nil, 2, checks.Down)
			feed(nil, 1, checks.Up)

			if h.applied == 0 {
				t.Error("the checks were never applied")
			}
		})
	}
}

func TestOneBusyClusterKeepsCPUUp(t *testing.T) {
	t.Parallel()

	feed := feeder(t, newHost(t, nil), checkCPU)
	feed(func(s *machine.Host) { s.Tiers[0].ActiveRatio = 0.99 }, samplesToFlip, checks.Up)
}

func TestSampleJob(t *testing.T) {
	t.Parallel()

	reply, err := os.ReadFile("../../internal/machine/testdata/macmon.json")
	if err != nil {
		t.Fatal(err)
	}

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	repo := machine.NewRepository(sdktest.OwnStore("machine", db).Write())
	now := time.Now()

	for _, ago := range []time.Duration{testSampleKeep + time.Hour, testSampleKeep - time.Hour} {
		if err = repo.Insert(ctx, &machine.Sample{At: now.Add(-ago),
			Procs: []machine.Proc{{PID: 1, Command: "old"}}}); err != nil {
			t.Fatal(err)
		}
	}

	owner := machine.Owner{Name: "checks", Item: 7, Step: "checks"}
	tools := &fakeTools{t: t, reply: reply}
	h := newHost(t, db)
	h.owners = map[int]machine.Owner{5: owner}
	// One sample leaves cpu up, and a failed macmon counts for neither.
	run := New(h, testLimits(), Deps{Run: tools.run, CPUMax: tools.cpuMax}).Module().Jobs[0].Run

	if err = run(ctx); err != nil {
		t.Fatal(err)
	}

	if want := []string{toolMacmon, toolPS, toolTop}; !slices.Equal(tools.ran, want) {
		t.Errorf("ran %v, want %v", tools.ran, want)
	}

	wantSample(t, latest(t, repo), owner)

	if got := latest(t, repo).Host.CPUMax; got != testCPUMax {
		t.Errorf("the hottest sensor is stored as %v, want %v", got, testCPUMax)
	}

	if !slices.Equal(h.pushed, []string{KeyMachine, sdk.KeyPins, sdk.KeyPinCatalog}) {
		t.Errorf("pushed %v after one sample, want the machine and pin keys", h.pushed)
	}

	wantRows(t, db, `SELECT count(*) FROM machine_sample`, 2)
	wantRows(t, db, `SELECT count(*) FROM machine_proc`, 2)

	for range samplesToFlip {
		wantFailing(t, repo, run, tools, toolMacmon, false, 1)
	}

	if got := h.state(checkCPU); got != checks.Up {
		t.Errorf("cpu is %s after samples without a host, want up", got)
	}

	wantFailing(t, repo, run, tools, toolTop, true, 1)

	if got := latest(t, repo).Procs[0]; got.Footprint != nil || got.RSS == 0 {
		t.Errorf("process with top failing = %+v, want its ps row with no footprint", got)
	}

	wantFailing(t, repo, run, tools, toolPS, true, 0)
	wantFailing(t, repo, run, tools, toolSMC, true, 1)

	if got := latest(t, repo).Host; got.CPUMax != 0 || got.CPUTemp == 0 {
		t.Errorf("host with the SMC failing = %+v, want the average alone", got)
	}
}

// wantSample fails unless s has both tiers and one process of owner with its footprint.
func wantSample(t *testing.T, s *machine.Sample, owner machine.Owner) {
	t.Helper()

	if s.Host == nil || len(s.Host.Tiers) != 2 || len(s.Procs) != 1 || s.Procs[0].Owner != owner {
		t.Fatalf("sample = %+v, host %+v", s, s.Host)
	}

	if f := s.Procs[0].Footprint; f == nil || *f != 12<<20 {
		t.Errorf("footprint = %v, want 12 MiB", f)
	}
}

// wantFailing runs the job with the tool failing: it errors and still stores what the other tool read.
func wantFailing(t *testing.T, repo *machine.Repository, run func(context.Context) error, tools *fakeTools,
	failing string, host bool, procs int,
) {
	t.Helper()

	// A sample's key is its millisecond.
	time.Sleep(2 * time.Millisecond)

	tools.failing = failing
	if err := run(t.Context()); !errors.Is(err, errFailed) {
		t.Errorf("run with %s failing = %v", failing, err)
	}

	if last := latest(t, repo); (last.Host != nil) != host || len(last.Procs) != procs {
		t.Errorf("sample with %s failing = %+v, host %+v", failing, last, last.Host)
	}
}

const (
	toolMacmon = "macmon"
	toolPS     = "ps"
	toolSMC    = "smc"

	testCPUMax = 90.5
)

// fakeTools is macmon, ps, top and the SMC, the one named failing in error.
type fakeTools struct {
	t       *testing.T
	reply   []byte
	failing string
	ran     []string
	// left is the time macmon had when it was called.
	left time.Duration
	// lowPower is the mode script's reply, "" for a failed read.
	lowPower string
}

func (f *fakeTools) cpuMax(context.Context) (float64, error) {
	if f.failing == toolSMC {
		return 0, errFailed
	}

	return testCPUMax, nil
}

func (f *fakeTools) run(ctx context.Context, env []string, name string, _ ...string) ([]byte, error) {
	// The mode is read beside the others, so it stays out of ran.
	if name == "osascript" {
		if f.lowPower == "" {
			return nil, errFailed
		}

		return []byte(f.lowPower + "\n"), nil
	}

	if at, ok := ctx.Deadline(); ok && name == toolMacmon {
		f.left = time.Until(at)
	}

	if !slices.Contains(env, "LC_ALL=C") {
		f.t.Errorf("%s runs without the C locale", name)
	}

	f.ran = append(f.ran, name)

	switch name {
	case f.failing:
		return nil, errFailed
	case toolMacmon:
		return f.reply, nil
	case toolTop:
		return []byte("PID MEM\n5 12M\n"), nil
	}

	return []byte("5 1 80.0 100 00:09 31 go test ./...\n"), nil
}

func wantRows(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()

	var n int
	if err := db.QueryRowContext(t.Context(), query).Scan(&n); err != nil || n != want {
		t.Errorf("%s = %d, %v, want %d", query, n, err, want)
	}
}

func latest(t *testing.T, repo *machine.Repository) *machine.Sample {
	t.Helper()

	s, err := repo.Latest(t.Context())
	if err != nil || s == nil {
		t.Fatalf("latest sample = %v, %v", s, err)
	}

	return s
}

func TestSampleLowPower(t *testing.T) {
	t.Parallel()

	reply, err := os.ReadFile("../../internal/machine/testdata/macmon.json")
	if err != nil {
		t.Fatal(err)
	}

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	tools := &fakeTools{t: t, reply: reply}
	run := New(newHost(t, db), testLimits(), Deps{Run: tools.run, CPUMax: tools.cpuMax}).Module().Jobs[0].Run
	repo := machine.NewRepository(sdktest.OwnStore("machine", db).Write())

	for _, c := range []struct {
		reply string
		want  *bool
	}{{"true", new(true)}, {"false", new(false)}, {"", nil}} {
		// A sample's key is its millisecond.
		time.Sleep(2 * time.Millisecond)

		tools.lowPower = c.reply
		if err = run(t.Context()); err != nil {
			t.Fatalf("reply %q: %v", c.reply, err)
		}

		if got := latest(t, repo).LowPower; !reflect.DeepEqual(got, c.want) {
			t.Errorf("reply %q: stored %v, want %v", c.reply, got, c.want)
		}
	}

	wantRows(t, db, `SELECT count(*) FROM machine_sample WHERE low_power IS NULL`, 1)
	wantRows(t, db, `SELECT count(*) FROM event WHERE kind = 'machine.low_power' AND payload ->> 'on' = 1`, 1)
	wantRows(t, db, `SELECT count(*) FROM event WHERE kind = 'machine.low_power' AND payload ->> 'on' = 0`, 1)
}

func TestSampleKeepAndMacmonTimeoutAreConfigured(t *testing.T) {
	t.Parallel()

	reply, err := os.ReadFile("../../internal/machine/testdata/macmon.json")
	if err != nil {
		t.Fatal(err)
	}

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	c := testLimits()
	c.SampleKeep, c.MacmonTimeout = 48*time.Hour, 40*time.Second

	tools := &fakeTools{t: t, reply: reply}
	m := New(newHost(t, db), c, Deps{Run: tools.run, CPUMax: tools.cpuMax}).Module()

	if m.Reclaim[0].Keep != 48*time.Hour {
		t.Errorf("the samples class keeps %v, want 48h", m.Reclaim[0].Keep)
	}

	repo := machine.NewRepository(sdktest.OwnStore("machine", db).Write())
	if err = repo.Insert(t.Context(), &machine.Sample{At: time.Now().Add(-72 * time.Hour)}); err != nil {
		t.Fatal(err)
	}

	if err = m.Jobs[0].Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if tools.left < 30*time.Second || tools.left > 40*time.Second {
		t.Errorf("macmon had %v, want the configured 40s", tools.left)
	}

	got, err := repo.Recent(t.Context(), 10)
	if err != nil || len(got) != 1 {
		t.Errorf("%d samples after the job, %v; want the 72h-old one pruned past a 48h keep", len(got), err)
	}
}

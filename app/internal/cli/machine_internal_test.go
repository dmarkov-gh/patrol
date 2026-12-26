package cli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/config"
	"patrol/internal/fsevents"
	"patrol/internal/machine"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

const testSwapStop = 8

func TestMachineTop(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	repo := machine.NewRepository(db)
	printed := func(top bool) string {
		t.Helper()

		var out strings.Builder

		if rerr := (&MachineCmd{Top: top}).run(t.Context(), &out, repo, testSwapStop); rerr != nil {
			t.Fatal(rerr)
		}

		return out.String()
	}

	for _, top := range []bool{false, true} {
		if got := printed(top); !strings.Contains(got, "no samples yet") {
			t.Errorf("without samples, top %v: %q", top, got)
		}
	}

	// A stored sample reads back in the local zone.
	at := time.UnixMilli(1_767_323_045_000)
	seedMachine(t, repo, at)

	lines := strings.Split(strings.TrimSpace(printed(true)), "\n")
	wantTop(t, lines, at)
	wantStoredPRI(t, repo)

	list := printed(false)
	for _, part := range []string{at.Add(-time.Minute).Format(machineTime) + "  no host reading",
		at.Format(machineTime) + "  cpu 50%", "P×12 25% @4380 MHz", "  pressure 26%",
		"hottest 99°C avg 70°C"} {
		if !strings.Contains(list, part) {
			t.Errorf("samples lack %q: %s", part, list)
		}
	}
}

func TestMachineFsevents(t *testing.T) {
	t.Parallel()

	minute, zero, negative := time.Minute, time.Duration(0), -time.Second
	for _, c := range []MachineCmd{
		{Fsevents: &minute, Top: true}, {Fsevents: &minute, Since: "1h"}, {Fsevents: &zero}, {Fsevents: &negative},
	} {
		if err := c.Run(&Ctx{}); !errors.Is(err, errUsage) {
			t.Errorf("%+v: %v, want a usage error", c, err)
		}
	}

	trees := []fsevents.Tree{{Name: "lanes", Dirs: []string{"/w/_work/issues/lanes"}}, {Name: ".run", Dirs: []string{"/w/.run"}},
		{Name: "tmp", Dirs: []string{"/tmpd"}, Split: true}}

	var watched string

	fake := func(ctx context.Context, path string, sink func(string, uint32)) error {
		watched = path

		if _, ok := ctx.Deadline(); !ok {
			t.Error("the watch has no deadline")
		}

		for _, p := range []string{"/w/_work/issues/lanes/i1/a", "/w/_work/issues/lanes/i2/b", "/u/x/y/f", "/tmpd/TestA12/f"} {
			sink(p, 0)
		}

		sink("/u/x/y/g", fsevents.FlagUserDropped)

		return nil
	}

	first, second := fseventsdPair()

	var out strings.Builder

	err := (&MachineCmd{Fsevents: &minute}).countEvents(t.Context(), &out, trees, fake, fseventsdReader(nil, first, second))
	if err != nil {
		t.Fatal(err)
	}

	for _, part := range []string{"30s in 1m0s, 50.0%", "start: RSS 10.0 MiB, footprint 20.0 MiB",
		"end: RSS 11.0 MiB, footprint unreadable"} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("fseventsd lacks %q: %s", part, out.String())
		}
	}

	if watched != "/" {
		t.Errorf("watched %q, want /", watched)
	}

	rows := map[string]string{}

	for line := range strings.SplitSeq(out.String(), "\n") {
		if f := strings.Fields(line); len(f) == 3 {
			rows[f[0]] = f[1]
		}
	}

	for name, want := range map[string]string{"lanes": "2", ".run": "0", "rest": "2", "/u/x/y": "2", "TestA": "1"} {
		if rows[name] != want {
			t.Errorf("%s = %q, want %s: %s", name, rows[name], want, out.String())
		}
	}

	if got := out.String(); !strings.Contains(got, ": 5, ") || !strings.Contains(got, "user dropped 1,") {
		t.Errorf("total or lost counts missing: %s", got)
	}

	wantNoCPUTime(t, trees, fake)

	fail := func(context.Context, string, func(string, uint32)) error { return errors.ErrUnsupported }

	err = (&MachineCmd{Fsevents: &minute}).countEvents(t.Context(), &out, trees, fail, fseventsdReader(errors.ErrUnsupported))
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("watcher error: %v", err)
	}
}

// fseventsdPair are two readings a minute and 30s of CPU time apart, the second without a footprint.
func fseventsdPair() (first, second fseventsdReading) {
	at := time.UnixMilli(1_767_323_045_000)

	return fseventsdReading{PID: 9, CPUTime: time.Hour, RSS: 10 << 20, At: at, Footprint: new(int64(20 << 20))},
		fseventsdReading{PID: 9, CPUTime: time.Hour + 30*time.Second, RSS: 11 << 20, At: at.Add(time.Minute),
			FootprintErr: errors.ErrUnsupported}
}

// fseventsdReader gives the readings of list in turn, or rerr.
func fseventsdReader(rerr error, list ...fseventsdReading) func(context.Context) (fseventsdReading, error) {
	return func(context.Context) (fseventsdReading, error) {
		if rerr != nil {
			return fseventsdReading{}, rerr
		}

		r := list[0]
		list = list[1:]

		return r, nil
	}
}

const (
	smallMacReply = "10\n17179869184\n"
	bigMacReply   = "18\n25769803776\n"
)

func strainStart() []string { return []string{"reviews.slots=1", "issues.steps.checks.memory=4"} }

// strainOut is the output of `machine --strain`, which exits 1 exactly when it prints.
func strainOut(t *testing.T, repo *machine.Repository, cfg, reply string) string {
	t.Helper()

	var out strings.Builder

	lim := strainLimits{cpu: 80, swap: 8, pressure: 70, temp: 95}
	err := (&MachineCmd{Strain: true, Start: strainStart()}).strain(t.Context(), &out, repo,
		&config.YAML{Data: []byte(cfg)}, lim,
		func(context.Context, string, ...string) ([]byte, error) { return []byte(reply), nil })

	if ee, ok := errors.AsType[exitError](err); (out.Len() > 0) != (ok && ee.code == 1) || !ok && err != nil {
		t.Fatalf("strain: %v after %q", err, out.String())
	}

	return out.String()
}

// sampledRepo holds n recent samples of h.
func sampledRepo(t *testing.T, n int, h *machine.Host) *machine.Repository {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	repo := machine.NewRepository(db)
	now := time.Now()

	for i := range n {
		insertSample(t, repo, &machine.Sample{At: now.Add(-time.Duration(i+1) * time.Second), Host: h})
	}

	return repo
}

func TestMachineStrainSize(t *testing.T) {
	t.Parallel()

	repo := sampledRepo(t, 0, &machine.Host{})

	got := strainOut(t, repo, "reviews: {}\n", smallMacReply)
	for _, part := range []string{"10 cores", "16 GB", strings.Join(strainStart(), ", ")} {
		if !strings.Contains(got, part) {
			t.Errorf("small lacks %q: %q", part, got)
		}
	}

	for _, cfg := range []string{"reviews:\n  slots: 2\n", "issues:\n  steps:\n    checks:\n      memory: 6\n"} {
		if got = strainOut(t, repo, cfg, smallMacReply); got != "" {
			t.Errorf("written %q: %q", cfg, got)
		}
	}

	if got = strainOut(t, repo, "{}\n", bigMacReply); got != "" {
		t.Errorf("a big Mac: %q", got)
	}

	if got = strainOut(t, repo, "{}\n", "?"); !strings.Contains(got, "cannot be read") {
		t.Errorf("unreadable size: %q", got)
	}
}

func TestMachineStrain(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		host machine.Host
		n    int
		want string
	}{
		{"cpu", machine.Host{Tiers: []machine.Tier{{Cores: 10, ActiveRatio: 0.9}}}, 360, "CPU"},
		{"cpu short", machine.Host{Tiers: []machine.Tier{{Cores: 10, ActiveRatio: 0.9}}}, 359, ""},
		{"memory", machine.Host{SwapUsed: 9 << 30}, 60, "memory"},
		{"pressure short", machine.Host{MemPressure: new(71)}, 59, ""},
		{"temperature", machine.Host{CPUMax: 99}, 60, "temperature"},
		{"temperature short", machine.Host{CPUMax: 99}, 59, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			repo := sampledRepo(t, c.n, &c.host)

			got := strainOut(t, repo, "{}\n", bigMacReply)
			if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
				t.Fatalf("%q, want %q", got, c.want)
			}

			c.host.CPUMax *= 1.01
			insertSample(t, repo, &machine.Sample{At: time.Now(), Host: &c.host})

			if again := strainOut(t, repo, "{}\n", bigMacReply); c.want != "" && again != got {
				t.Errorf("another sample changed %q to %q", got, again)
			}
		})
	}

	over := &machine.Host{CPUMax: 99}
	for _, c := range []struct {
		on   *bool
		want bool
	}{{new(true), false}, {new(false), true}, {nil, true}} {
		repo := sampledRepo(t, 0, over)
		for i := range strainHeldSamples {
			insertSample(t, repo, &machine.Sample{At: time.Now().Add(-time.Duration(i+1) * time.Second), Host: over, LowPower: c.on})
		}

		if got := strainOut(t, repo, "{}\n", bigMacReply); (got != "") != c.want {
			t.Errorf("low power %v: %q, want overload %v", c.on, got, c.want)
		}
	}

	for _, c := range []MachineCmd{
		{Strain: true, Top: true}, {Strain: true, Since: "1h"}, {Start: strainStart()},
		{Strain: true, Start: []string{"reviews.slots"}},
	} {
		if err := c.Run(&Ctx{}); !errors.Is(err, errUsage) {
			t.Errorf("%+v: %v, want a usage error", c, err)
		}
	}
}

// wantNoCPUTime checks an unreadable and a restarted fseventsd: the counts print, a CPU time does not.
func wantNoCPUTime(t *testing.T, trees []fsevents.Tree, watch watchFunc) {
	t.Helper()

	minute := time.Minute
	first, restarted := fseventsdPair()
	restarted.PID = 10

	for part, read := range map[string]func(context.Context) (fseventsdReading, error){
		"cannot be read: " + errors.ErrUnsupported.Error(): fseventsdReader(errors.ErrUnsupported),
		"restarted (pid 9, then 10)":                       fseventsdReader(nil, first, restarted),
	} {
		var out strings.Builder
		if err := (&MachineCmd{Fsevents: &minute}).countEvents(t.Context(), &out, trees, watch, read); err != nil {
			t.Fatal(err)
		}

		if got := out.String(); !strings.Contains(got, part) || !strings.Contains(got, ": 5, ") || strings.Contains(got, "of one core") {
			t.Errorf("want %q with the counts and no CPU time: %s", part, got)
		}
	}
}

// wantTop checks the --top lines of seedMachine's sample at at.
func wantTop(t *testing.T, lines []string, at time.Time) {
	t.Helper()

	if len(lines) != 6 || lines[0] != "sample of "+at.Format(machineTime)+"  low power unread" || lines[1] != priLegend ||
		!strings.Contains(lines[2], "machine_swap_stop, 8 GiB") || !strings.Contains(strings.Join(strings.Fields(lines[3]), "|"), "FOOTPRINT|MiB|RSS|MiB") {
		t.Fatalf("--top = %q", lines)
	}

	want := []string{"250.5", "16", "19456", "!", "2560", "1m30s", "#7", "code", "item:7:coder:3", "node", "vitest"}
	if got := strings.Fields(lines[4]); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("top process = %q, want %q", got, want)
	}

	if got := strings.Fields(lines[5]); len(got) < 4 || got[1] != "-" || got[2] != "unreadable" || got[3] != "1" {
		t.Errorf("process without a priority or footprint = %q, want - as PRI and unreadable beside RSS", got)
	}
}

func wantStoredPRI(t *testing.T, repo *machine.Repository) {
	t.Helper()

	s, err := repo.Latest(t.Context())
	if err != nil || s == nil || len(s.Procs) != 2 || s.Procs[0].PRI != 16 || s.Procs[1].PRI != 0 {
		t.Fatalf("latest sample = %+v, %v, want PRI 16 and 0", s, err)
	}

	if f := s.Procs[0].Footprint; f == nil || *f != 19<<30 || s.Procs[1].Footprint != nil {
		t.Errorf("footprints = %v, %v, want 19 GiB and NULL", f, s.Procs[1].Footprint)
	}
}

// seedMachine stores a sample without a host a minute before one at at.
func seedMachine(t *testing.T, repo *machine.Repository, at time.Time) {
	t.Helper()

	owner := machine.Owner{Name: "item:7:coder:3", Item: 7, Step: "code", Session: "item:7:coder:3"}

	for _, s := range []machine.Sample{
		{At: at.Add(-time.Minute)},
		{At: at,
			Host: &machine.Host{CPUUsage: 0.5, MemPressure: new(26), CPUTemp: 70, CPUMax: 99,
				Tiers: []machine.Tier{{Label: "P", Cores: 12, ActiveRatio: 0.25, FreqMHz: 4380}}},
			Procs: []machine.Proc{
				{PID: 2, CPU: 1, RSS: 1 << 20, Command: "idle thing"},
				{PID: 3, CPU: 250.5, RSS: 2560 << 20, Footprint: new(int64(19 << 30)), Elapsed: 90, PRI: 16,
					Command: "node vitest", Owner: owner},
			}},
	} {
		if err := repo.Insert(t.Context(), &s); err != nil {
			t.Fatal(err)
		}
	}
}

// sinceOut is the output of `machine --since` on repo.
func sinceOut(t *testing.T, repo *machine.Repository, since string) string {
	t.Helper()

	var out strings.Builder
	if err := (&MachineCmd{Since: since}).run(t.Context(), &out, repo, testSwapStop); err != nil {
		t.Fatal(err)
	}

	return out.String()
}

func insertSample(t *testing.T, repo *machine.Repository, s *machine.Sample) {
	t.Helper()

	if err := repo.Insert(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

func TestMachineSince(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	repo := machine.NewRepository(db)
	now := time.Now().Truncate(time.Second)

	for i, cpu := range []float64{0.1, 0.2, 0.9, 0.4} {
		s := machine.Sample{At: now.Add(-time.Duration(i) * time.Minute), Host: &machine.Host{CPUUsage: cpu, CPUTemp: 70, CPUMax: 99}}
		if i == 0 {
			s.Host.CPUMax = 0
		}

		if i == 1 {
			s.Host = nil
		}

		insertSample(t, repo, &s)
	}

	insertSample(t, repo, &machine.Sample{At: now.Add(-48 * time.Hour), Host: &machine.Host{CPUUsage: 1}})

	got := sinceOut(t, repo, "1h")
	for _, part := range []string{"4 samples, 1 without a host reading", "cpu %"} {
		if !strings.Contains(got, part) {
			t.Errorf("summary lacks %q: %s", part, got)
		}
	}

	for _, part := range []string{"cpu % 10.0 40.0 90.0", "cpu temp avg C 70.0 70.0 70.0", "cpu temp hottest C 99.0 99.0 99.0"} {
		if !strings.Contains(strings.Join(strings.Fields(got), " "), part) {
			t.Errorf("odd median lacks %q: %s", part, got)
		}
	}

	insertSample(t, repo, &machine.Sample{At: now.Add(-time.Second), Host: &machine.Host{CPUUsage: 0.3}, LowPower: new(true)})

	for _, part := range []string{"1 in Low Power Mode", "4 with the mode unread"} {
		if marked := sinceOut(t, repo, "1h"); !strings.Contains(marked, part) {
			t.Errorf("summary lacks %q: %s", part, marked)
		}
	}

	var listed strings.Builder
	if err = (&MachineCmd{}).run(t.Context(), &listed, repo, testSwapStop); err != nil {
		t.Fatal(err)
	}

	insertSample(t, repo, &machine.Sample{At: now.Add(time.Second), LowPower: new(false)})

	var top strings.Builder
	if err = (&MachineCmd{Top: true}).run(t.Context(), &top, repo, testSwapStop); err != nil {
		t.Fatal(err)
	}

	if got := listed.String(); strings.Count(got, "  low power\n") != 1 || strings.Count(got, "  low power unread\n") != 5 {
		t.Errorf("listing marks: %s", got)
	}

	if strings.Contains(top.String(), "low power") {
		t.Errorf("--top marks a sample with the mode off: %s", top.String())
	}

	if even := sinceOut(t, repo, "1h"); !strings.Contains(strings.Join(strings.Fields(even), " "), "cpu % 10.0 35.0 90.0") {
		t.Errorf("even median: %s", even)
	}

	if empty := sinceOut(t, repo, "2100-01-01 00:00"); !strings.Contains(empty, "no samples since") {
		t.Errorf("empty period: %q", empty)
	}

	var out strings.Builder
	if err = (&MachineCmd{Since: "1h", Top: true}).run(t.Context(), &out, repo, testSwapStop); !errors.Is(err, errUsage) {
		t.Errorf("--since with --top: %v", err)
	}
}

package machine

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

func TestSizeSmall(t *testing.T) {
	t.Parallel()

	read := func(out string) (Size, error) {
		return ReadSize(t.Context(), func(context.Context, string, ...string) ([]byte, error) { return []byte(out), nil })
	}

	for reply, small := range map[string]bool{
		"10\n17179869184\n": true, "18\n25769803776\n": false, "10\n68719476736\n": true, "18\n17179869184\n": true,
	} {
		if s, err := read(reply); err != nil || s.Small() != small {
			t.Errorf("%q: %+v small %v, %v; want %v", reply, s, s.Small(), err, small)
		}
	}

	for _, reply := range []string{"", "18\n", "x\n25769803776\n", "18\n0\n"} {
		if s, err := read(reply); err == nil {
			t.Errorf("%q read as %+v", reply, s)
		}
	}
}

func TestParsePS(t *testing.T) {
	t.Parallel()

	got, err := ParsePS([]byte("    1     0   0.0   2048 02-03:04:05 31 /sbin/launchd\n" +
		"  420     1  97.5 524288    01:02:03  16 node /w/node_modules/.bin/vitest run  --reporter=json\n" +
		"  421   420  12.0     16       00:07  20 sh -c 'echo  a'\n"))
	if err != nil {
		t.Fatal(err)
	}

	want := []Proc{
		{PID: 1, RSS: 2048 * 1024, Elapsed: 2*86400 + 3*3600 + 4*60 + 5, PRI: 31, Command: "/sbin/launchd"},
		{PID: 420, PPID: 1, CPU: 97.5, RSS: 524288 * 1024, Elapsed: 3723, PRI: 16,
			Command: "node /w/node_modules/.bin/vitest run  --reporter=json"},
		{PID: 421, PPID: 420, CPU: 12, RSS: 16 * 1024, Elapsed: 7, PRI: 20, Command: "sh -c 'echo  a'"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePS = %+v, want %+v", got, want)
	}

	for _, bad := range []string{
		"x 1 0.0 1 00:01 31 a", "1 0 0,5 1 00:01 31 a", "1 0 0.0 big 00:01 31 a", "1 0 0.0 1 07 31 a",
		"1 0 0.0 1 x-00:01 31 a", "1 0 0.0 1 00:01 31", "1 0 0.0 1 00:01 high a", "1 0 0.0 1 00:01 a b",
		"1 0 0.0 1 00:01 a",
	} {
		if list, perr := ParsePS([]byte(bad + "\n")); perr == nil {
			t.Errorf("ParsePS(%q) = %+v, want an error", bad, list)
		}
	}
}

func TestParseTop(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("testdata/top.txt")
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseTop(data)
	if err != nil {
		t.Fatal(err)
	}

	want := map[int]int64{419: 626 << 20, 0: 110 << 20, 77890: 43 << 20, 500: 9312 << 10, 23861: 4560 << 10, 588: 912 << 10}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseTop = %v, want %v", got, want)
	}

	got, err = ParseTop([]byte("PID MEM\n1 2G\n2 3T\n3 7B\n4 N/A\n5 0K\n6 -1M\n7 12\n8 K\nx 1K\n"))
	if want = map[int]int64{1: 2 << 30, 2: 3 << 40, 3: 7}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ParseTop = %v, %v, want %v", got, err, want)
	}

	if got, err = ParseTop([]byte("top: not permitted\n1 2K\n")); err == nil {
		t.Errorf("ParseTop without a header = %v, want an error", got)
	}
}

func TestParseFSEventsD(t *testing.T) {
	t.Parallel()

	const path = "/System/Library/Frameworks/CoreServices.framework/Versions/A/Support/fseventsd"

	got, err := ParseFSEventsD([]byte("    1   0:01.00   2048 /sbin/launchd\n  321 754:03.25  4096 " + path + "\n"))
	if want := (Usage{PID: 321, CPUTime: 754*time.Minute + 3250*time.Millisecond, RSS: 4096 * 1024}); err != nil || got != want {
		t.Errorf("ParseFSEventsD = %+v, %v, want %+v", got, err, want)
	}

	got, err = ParseFSEventsD([]byte("7 1-02:03:04 1 fseventsd\n"))
	if want := 26*time.Hour + 3*time.Minute + 4*time.Second; err != nil || got.CPUTime != want {
		t.Errorf("ParseFSEventsD with days = %+v, %v, want %s", got, err, want)
	}

	for _, bad := range []string{"1 0:01.00 2048 /sbin/launchd", "321 x 4096 " + path, "321 0:01.x 4096 " + path, ""} {
		if u, perr := ParseFSEventsD([]byte(bad + "\n")); perr == nil {
			t.Errorf("ParseFSEventsD(%q) = %+v, want an error", bad, u)
		}
	}
}

func TestParseHost(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("testdata/macmon.json")
	if err != nil {
		t.Fatal(err)
	}

	got, err := ParseHost(data)
	if err != nil {
		t.Fatal(err)
	}

	want := Host{
		Tiers: []Tier{
			{Label: "P", Cores: 12, FreqMHz: 4380, ActiveRatio: 0.999932, ScaledRatio: 0.999932},
			{Label: "S", Cores: 6, FreqMHz: 4608, ActiveRatio: 1, ScaledRatio: 1},
		},
		CPUUsage: 0.999955, AllPower: 58.457722, CPUPower: 48.51516, GPUPower: 0.558399, RAMPower: 2.626565,
		SysPower: 96.418396, CPUTemp: 81.291359, GPUTemp: 67.771202,
		RAMUsed: 13854736384, RAMTotal: 25769803776, SwapUsed: 719650816, SwapTotal: 2147483648, MemPressure: new(26),
		Fans: []Fan{{Name: "fan0", RPM: 3414, MaxRPM: 5349}, {Name: "fan1", RPM: 3696, MaxRPM: 5777}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseHost = %+v, want %+v", got, want)
	}

	without := strings.Replace(string(data), `"pressure_percent":`, `"no_pressure_percent":`, 1)
	if h, perr := ParseHost([]byte(without)); perr != nil || h.MemPressure != nil {
		t.Errorf("ParseHost without pressure_percent = %v, %v, want no pressure", h.MemPressure, perr)
	}

	without = strings.Replace(string(data), `"fans":`, `"no_fans":`, 1)
	if h, perr := ParseHost([]byte(without)); perr != nil || h.Fans != nil {
		t.Errorf("ParseHost without fans = %v, %v, want none", h.Fans, perr)
	}

	for _, key := range []string{"cpu_tiers", "memory", "temp"} {
		without := strings.Replace(string(data), `"`+key+`":`, `"no_`+key+`":`, 1)
		if h, perr := ParseHost([]byte(without)); perr == nil {
			t.Errorf("ParseHost without %s = %+v, want an error", key, h)
		}
	}

	if _, err = ParseHost([]byte("Error: IOReport")); err == nil {
		t.Error("ParseHost of a text = nil, want an error")
	}
}

func TestRepositoryPressure(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	repo := NewRepository(db)

	fans := [][]Fan{{{Name: "fan0", RPM: 1200, MaxRPM: 5000}}, nil}

	hot := []float64{99.5, 0}

	for i, want := range []*int{new(41), nil} {
		s := &Sample{At: time.UnixMilli(int64(i + 1)), Host: &Host{MemPressure: want, Fans: fans[i], CPUTemp: 70, CPUMax: hot[i]}}
		if err = repo.Insert(t.Context(), s); err != nil {
			t.Fatal(err)
		}

		got, lerr := repo.Latest(t.Context())
		if lerr != nil || got.Host == nil || !reflect.DeepEqual(got.Host.MemPressure, want) {
			t.Errorf("pressure %v reads back as %+v, %v", want, got, lerr)
		} else if !reflect.DeepEqual(got.Host.Fans, fans[i]) {
			t.Errorf("fans %v read back as %v", fans[i], got.Host.Fans)
		} else if got.Host.CPUMax != hot[i] || got.Host.CPUTemp != 70 {
			t.Errorf("CPU %v°C over 70°C reads back as %v over %v", hot[i], got.Host.CPUMax, got.Host.CPUTemp)
		}
	}
}

func TestHottestCPU(t *testing.T) {
	t.Parallel()

	for key, want := range map[string]bool{"Tp01": true, "Te05": true, "Ts0S": true, "Ts0P": false, "Tg0f": false, "TB1T": false,
		"PSTR": false} {
		if got := isCPUKey(key); got != want {
			t.Errorf("isCPUKey(%s) = %v, want %v", key, got, want)
		}
	}

	odd := []float64{math.NaN(), math.Inf(1), -5, 0, 10, 150.5}
	if got, err := hottest(append(odd, 70, 99.5, 81)); err != nil || got != 99.5 {
		t.Errorf("hottest = %v, %v, want 99.5", got, err)
	}

	if got, err := hottest(odd); err == nil {
		t.Errorf("hottest without a plausible value = %v, want an error", got)
	}

	for _, tc := range []struct {
		host Host
		want float64
	}{{Host{CPUTemp: 70, CPUMax: 99}, 99}, {Host{CPUTemp: 70}, 70}} {
		if got := tc.host.Hottest(); got != tc.want {
			t.Errorf("Hottest of %v over %v = %v, want %v", tc.host.CPUMax, tc.host.CPUTemp, got, tc.want)
		}
	}
}

func TestAttribute(t *testing.T) {
	t.Parallel()

	procs := []Proc{
		{PID: 10, PPID: 1, Command: "patrol run"},
		{PID: 20, PPID: 10, Command: "claude"},
		{PID: 21, PPID: 20, Command: "zsh"},
		{PID: 22, PPID: 21, Command: "node"},
		{PID: 30, PPID: 10, Command: "make check"},
		{PID: 31, PPID: 30, Command: "go test"},
		{PID: 40, PPID: 1, Command: "patrol make W vendor"},
		{PID: 41, PPID: 40, Command: "docker build"},
		{PID: 50, PPID: 10, Command: "git status"},
		{PID: 60, PPID: 1, Command: "/Applications/Browser"},
		{PID: 70, PPID: 71, Command: "a"},
		{PID: 71, PPID: 70, Command: "b"},
	}
	session := Owner{Name: "item:7:coder:3", Item: 7, Step: "code", Session: "item:7:coder:3"}
	checks := Owner{Name: "checks", Item: 8, Step: "checks"}
	mk := Owner{Name: "make vendor", Item: 9, Step: "make"}
	self := Owner{Name: SelfOwner}

	got := Attribute(procs, map[int]Owner{10: self, 20: session, 30: checks, 40: mk})

	want := []Owner{self, session, session, session, checks, checks, mk, mk, self, {}, {}, {}}
	for i := range got {
		if got[i].Owner != want[i] || got[i].Command != procs[i].Command {
			t.Errorf("pid %d: %+v %q, want %+v %q", got[i].PID, got[i].Owner, got[i].Command, want[i], procs[i].Command)
		}
	}

	if procs[1].Owner != (Owner{}) {
		t.Error("Attribute changed its argument")
	}
}

func TestHeavy(t *testing.T) {
	t.Parallel()

	const pairs = 8

	sampler := "ps " + strings.Join(PSArgs(), " ")

	procs := make([]Proc, 0, 3+2*pairs)
	procs = append(procs,
		Proc{PID: 1, CPU: 99, Command: sampler, Owner: Owner{Name: SelfOwner}},
		Proc{PID: 2, CPU: 98, Command: sampler},
		Proc{PID: 100, RSS: 900, Command: strings.Repeat("я", 300)},
	)

	for i := range pairs {
		procs = append(procs, Proc{PID: 10 + i, CPU: float64(50 - i), RSS: 1, Command: "cpu"},
			Proc{PID: 20 + i, RSS: int64(800 - i), Command: "mem"})
	}

	got := Heavy(procs)

	if want := []int{2, 10, 11, 12, 13, 100, 20, 21, 22, 23}; !slices.Equal(pidsOf(got), want) {
		t.Fatalf("Heavy = %v, want %v", pidsOf(got), want)
	}

	if n := len([]rune(got[5].Command)); n != 200 {
		t.Errorf("command of %d runes, want 200", n)
	}

	if len([]rune(procs[2].Command)) != 300 {
		t.Error("Heavy changed its argument")
	}

	// Idle processes below both tops: only an item owner's tree roots stay.
	session := Owner{Name: "item:7:coder:3", Item: 7, Step: "code", Session: "item:7:coder:3"}
	checks := Owner{Name: "checks", Item: 8, Step: "checks"}

	got = Heavy(append(procs,
		Proc{PID: 200, PPID: 999, Owner: session},
		Proc{PID: 201, PPID: 200, Owner: session},
		Proc{PID: 202, PPID: 201, Owner: checks},
		Proc{PID: 203, PPID: 202, Owner: checks},
		Proc{PID: 204, PPID: 999, Owner: Owner{Name: SelfOwner}},
		Proc{PID: 205, PPID: 999},
	))

	if want := []int{2, 10, 11, 12, 13, 100, 20, 21, 22, 23, 200, 202}; !slices.Equal(pidsOf(got), want) {
		t.Errorf("Heavy with idle roots = %v, want %v", pidsOf(got), want)
	}

	// 300 is heavy by footprint alone; no other process has one.
	got = Heavy(WithFootprints(append(procs, Proc{PID: 300}), map[int]int64{300: 1 << 30, 999: 1}))

	if want := []int{2, 10, 11, 12, 13, 100, 20, 21, 22, 23, 300}; !slices.Equal(pidsOf(got), want) {
		t.Errorf("Heavy with a footprint = %v, want %v", pidsOf(got), want)
	}
}

func pidsOf(procs []Proc) []int {
	pids := make([]int, len(procs))
	for i := range procs {
		pids[i] = procs[i].PID
	}

	return pids
}

func TestRepositorySince(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	repo := NewRepository(db)

	for _, s := range []*Sample{
		{At: time.UnixMilli(1000), Host: &Host{}, Procs: []Proc{{PID: 1, CPU: 1, Command: "a"}}},
		{At: time.UnixMilli(3000)},
		{At: time.UnixMilli(2000), Host: &Host{}, Procs: []Proc{{PID: 2, CPU: 5, Command: "b"}, {PID: 3, CPU: 9, Command: "c"}}},
	} {
		if err = repo.Insert(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}

	got, err := repo.Since(t.Context(), time.UnixMilli(2000))
	if err != nil || len(got) != 2 || got[0].At.UnixMilli() != 2000 || got[1].At.UnixMilli() != 3000 || got[1].Host != nil {
		t.Fatalf("Since = %+v, %v; want 2000 then the hostless 3000", got, err)
	}

	checkProcsOf(t, repo)
}

// checkProcsOf wants the one sample with processes among the given times, most CPU first.
func checkProcsOf(t *testing.T, repo *Repository) {
	t.Helper()

	procs, err := repo.Procs(t.Context(), []time.Time{time.UnixMilli(2000), time.UnixMilli(3000), time.UnixMilli(9)})
	if err != nil || len(procs) != 1 || len(procs[0].Procs) != 2 || procs[0].Procs[0].PID != 3 {
		t.Fatalf("Procs = %+v, %v; want the one sample with its processes, most CPU first", procs, err)
	}
}

func TestHeavyMasksSecrets(t *testing.T) {
	t.Parallel()

	key := "glpat" + "-abcdef"
	got := Heavy([]Proc{
		{PID: 1, CPU: 3, Command: "curl --token " + key},
		{PID: 2, CPU: 2, Command: strings.Repeat("x", 250) + " " + key},
		{PID: 3, CPU: 1, Command: strings.Repeat("y", 250)},
	})

	if got[0].Command != "[redacted]" || got[1].Command != "[redacted]" || len([]rune(got[2].Command)) != 200 {
		t.Errorf("commands %q", []string{got[0].Command, got[1].Command, got[2].Command})
	}
}

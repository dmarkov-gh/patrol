package machine

import (
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/sdk/machine"
	"patrol/sdk/sdktest"
)

func TestLoadView(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 1, 1, 12, 30, 30, 0, time.UTC)

	const swapStop = 8

	empty, err := loadView(t.Context(), sdktest.OwnStore("machine", db).Read(), now, swapStop)
	if err != nil || len(empty.Samples) != 0 || empty.Worst != nil || len(empty.Now) != 0 {
		t.Fatalf("empty view = %+v, %v", empty, err)
	}

	repo := machine.NewRepository(sdktest.OwnStore("machine", db).Write())
	host := func(cpu float64) *machine.Host {
		return &machine.Host{CPUUsage: cpu, Tiers: []machine.Tier{{Label: "P", ActiveRatio: cpu}}}
	}
	proc := func(pid int, cpu float64, cmd string) machine.Proc {
		return machine.Proc{PID: pid, CPU: cpu, RSS: int64(pid), Command: cmd}
	}

	sized := func(p machine.Proc, gibs int64) machine.Proc {
		p.Footprint = new(gibs * gib)

		return p
	}
	// b has the least CPU of more processes than the worst minute keeps.
	first := make([]machine.Proc, 0, 2+loadTopWorst)
	first = append(first, sized(proc(1, 50, "a"), 2), sized(proc(2, 5, "b"), 9))

	for i := range loadTopWorst {
		first = append(first, proc(100+i, 20, "filler"))
	}

	for _, s := range []*machine.Sample{
		{At: now.Add(-2 * time.Hour), Host: host(1)},
		{At: time.Date(2026, 1, 1, 12, 10, 5, 0, time.UTC), Host: host(0.9), Procs: first},
		{At: time.Date(2026, 1, 1, 12, 10, 35, 0, time.UTC), Host: host(0.7),
			Procs: []machine.Proc{proc(1, 70, "a"), sized(proc(2, 4, "b"), 1)}},
		{At: time.Date(2026, 1, 1, 12, 20, 0, 0, time.UTC), Procs: []machine.Proc{proc(9, 99, "hostless")}},
		{At: time.Date(2026, 1, 1, 12, 30, 0, 0, time.UTC), Host: host(0.2),
			Procs: []machine.Proc{proc(4, 50, "d"), sized(proc(5, 2, "e"), swapStop), sized(proc(6, 1, "f"), swapStop+1)}},
	} {
		if err = repo.Insert(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}

	v, err := loadView(t.Context(), sdktest.OwnStore("machine", db).Read(), now, swapStop)
	if err != nil {
		t.Fatal(err)
	}

	wantSamples(t, v)
	wantWorst(t, v.Worst)
}

func wantSamples(t *testing.T, v *MachineView) {
	t.Helper()

	if len(v.Samples) != 4 || v.Samples[2].Host || v.Samples[3].Tiers[0].Label != "P" {
		t.Errorf("samples = %+v, want the last hour with the hostless one as a gap", v.Samples)
	}

	if len(v.Now) != 3 || v.Now[0].Command != "f" || !v.Now[0].Over || v.Now[1].Command != "d" ||
		v.Now[1].Footprint != nil || v.Now[1].Over || v.Now[2].Over {
		t.Errorf("now = %+v, want the row over the limit first, then d unread and e at the limit", v.Now)
	}
}

func wantWorst(t *testing.T, w *WorstMinute) {
	t.Helper()

	if w == nil || w.At != time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC).Unix() || w.CPU < 79.9 || w.CPU > 80.1 {
		t.Fatalf("worst = %+v, want minute 12:10 at 80%%", w)
	}

	if len(w.Procs) != loadTopWorst {
		t.Fatalf("worst procs = %+v, want %d", w.Procs, loadTopWorst)
	}

	b, a := w.Procs[0], w.Procs[1]
	if b.Command != "b" || !b.Over || b.Footprint == nil || *b.Footprint != 9*gib {
		t.Errorf("first = %+v, want b over the limit with its highest footprint", b)
	}

	if a.Command != "a" || a.CPU != 70 || a.Over || a.Footprint == nil || *a.Footprint != 2*gib {
		t.Errorf("second = %+v, want a merged: CPU 70 and the footprint one sample read", a)
	}
}

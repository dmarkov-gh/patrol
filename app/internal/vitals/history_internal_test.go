package vitals

import (
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryKeepsADayAcrossReopen(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "vitals.json")
	now := time.Now()

	h := OpenHistory(path, now.Add(-30*time.Hour))
	h.Record(&Reading{At: now.Add(-25 * time.Hour), Goroutines: 1})
	h.Record(&Reading{At: now.Add(-2 * time.Hour), Goroutines: 2, HeapLive: 10,
		Pools: map[string]Pool{"w": {Waits: 3}, "r": {Waits: 4}}, Writer: []Hold{{AgeMS: 40}, {AgeMS: 90}}})

	again := OpenHistory(path, now)
	d := again.Day()

	if len(d.Points) != 1 || d.Points[0].Goroutines != 2 || d.Points[0].PoolWaits != 7 || d.Points[0].LongestHoldMS != 90 {
		t.Fatalf("points after reopen: %+v", d.Points)
	}

	if len(d.Starts) != 1 || d.Starts[0] != now.Unix() {
		t.Errorf("starts %v, want the old start dropped and this one kept", d.Starts)
	}

	again.Record(&Reading{At: now, Goroutines: 3})

	if got := again.Day().Points; len(got) != 2 || got[1].Goroutines != 3 {
		t.Errorf("points %+v, want the new one last", got)
	}
}

func TestHistoryFromNothing(t *testing.T) {
	t.Parallel()

	h := OpenHistory(filepath.Join(t.TempDir(), "gone", "vitals.json"), time.Now())
	h.Record(&Reading{At: time.Now()})

	if d := h.Day(); len(d.Points) != 1 || d.Starts == nil {
		t.Errorf("%+v", d)
	}
}

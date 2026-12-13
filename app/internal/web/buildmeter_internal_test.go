package web

import (
	"slices"
	"testing"
	"time"

	"patrol/internal/vitals"
)

func TestBuildMeterHourWindow(t *testing.T) {
	t.Parallel()

	var m buildMeter

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	secs := []Section{{Name: "a", Took: time.Millisecond}, {Name: "b", Took: 3 * time.Millisecond}, {Name: "a", Took: 4 * time.Millisecond}}

	m.add(50*time.Millisecond, start, nil)
	m.add(300*time.Millisecond, start.Add(time.Minute), secs)
	m.add(20*time.Millisecond, start.Add(2*time.Minute), nil)

	got := m.read(start.Add(3 * time.Minute))
	if got.Count != 3 || got.Last == nil || got.Last.TookUS != 20_000 || got.Worst == nil || got.Worst.TookUS != 300_000 {
		t.Fatalf("read = %+v", got)
	}

	want := []vitals.BuildSection{{Name: "a", TookUS: 5_000}, {Name: "b", TookUS: 3_000}}
	if !slices.Equal(got.Worst.Sections, want) {
		t.Errorf("sections = %v, want %v", got.Worst.Sections, want)
	}

	got = m.read(start.Add(61 * time.Minute))
	if got.Count != 1 || got.Worst == nil || got.Worst.TookUS != 20_000 || got.Last == nil || got.Last.TookUS != 20_000 {
		t.Errorf("after the worst's hour: %+v", got)
	}

	got = m.read(start.Add(3 * time.Hour))
	if got.Count != 0 || got.Worst != nil || got.Last == nil {
		t.Errorf("after all builds' hour: %+v", got)
	}
}

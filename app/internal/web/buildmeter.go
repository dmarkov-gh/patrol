package web

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"patrol/internal/vitals"
)

type buildMinute struct {
	min   int64
	count int64
	worst vitals.Build
}

// buildMeter keeps the last board build, and the count and worst build of each minute of the last hour.
type buildMeter struct {
	mu      sync.Mutex
	last    *vitals.Build
	minutes [meterMinutes]buildMinute
}

func (m *buildMeter) add(took time.Duration, at time.Time, secs []Section) {
	m.mu.Lock()
	defer m.mu.Unlock()

	build := vitals.Build{TookUS: took.Microseconds(), At: at}
	m.last = &build

	minute := minuteOf(at)

	b := &m.minutes[minute%meterMinutes]
	if b.min != minute {
		*b = buildMinute{min: minute}
	}

	b.count++

	if b.count == 1 || build.TookUS > b.worst.TookUS {
		b.worst = build
		b.worst.Sections = buildSections(secs)
	}
}

// buildSections sums the repeated names of secs, longest first.
func buildSections(secs []Section) []vitals.BuildSection {
	sums := map[string]time.Duration{}
	for _, s := range secs {
		sums[s.Name] += s.Took
	}

	out := make([]vitals.BuildSection, 0, len(sums))
	for name, took := range sums {
		out = append(out, vitals.BuildSection{Name: name, TookUS: took.Microseconds()})
	}

	slices.SortFunc(out, func(a, b vitals.BuildSection) int {
		return cmp.Or(cmp.Compare(b.TookUS, a.TookUS), cmp.Compare(a.Name, b.Name))
	})

	return out
}

func (m *buildMeter) read(now time.Time) vitals.Builds {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out vitals.Builds

	if m.last != nil {
		last := *m.last
		out.Last = &last
	}

	for i := range m.minutes {
		b := &m.minutes[i]
		if b.count == 0 || b.min < windowStart(now) {
			continue
		}

		out.Count += b.count

		if out.Worst == nil || b.worst.TookUS > out.Worst.TookUS {
			worst := b.worst
			worst.Sections = slices.Clone(worst.Sections)
			out.Worst = &worst
		}
	}

	return out
}

// BuildTimes is the last board build and those of the last hour.
func (s *Server) BuildTimes() vitals.Builds {
	if s.hub == nil {
		return vitals.Builds{}
	}

	return s.hub.builds.read(s.hub.now())
}

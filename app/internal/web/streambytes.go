package web

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"patrol/internal/features"
	"patrol/internal/vitals"
)

const (
	meterMinutes     = 60
	secondsPerMinute = int64(time.Minute / time.Second)
)

type meterMinute struct {
	min   int64
	bytes int64
	open  time.Duration
}

type meterSet struct {
	routes []string
	open   int
	// at is how far the open time of the open streams is counted.
	at      time.Time
	minutes [meterMinutes]meterMinute
}

func (m *meterSet) bucket(minute int64) *meterMinute {
	b := &m.minutes[minute%meterMinutes]
	if b.min != minute {
		*b = meterMinute{min: minute}
	}

	return b
}

func minuteOf(t time.Time) int64 { return t.Unix() / secondsPerMinute }

func windowStart(now time.Time) int64 { return minuteOf(now) - meterMinutes + 1 }

func (m *meterSet) accrue(now time.Time) {
	from := m.at
	if start := time.Unix(windowStart(now)*secondsPerMinute, 0); from.Before(start) {
		from = start
	}

	for m.open > 0 && from.Before(now) {
		minute := minuteOf(from)

		to := time.Unix((minute+1)*secondsPerMinute, 0)
		if to.After(now) {
			to = now
		}

		m.bucket(minute).open += time.Duration(m.open) * to.Sub(from)
		from = to
	}

	if now.After(m.at) {
		m.at = now
	}
}

// streamMeter counts the bytes and the open time of the page streams of the last hour, by route set.
type streamMeter struct {
	mu   sync.Mutex
	sets map[string]*meterSet
}

// set is the accrued counter of routes in any order; mu is held.
func (s *streamMeter) set(routes []string, now time.Time) *meterSet {
	sorted := slices.Sorted(slices.Values(routesOrAll(routes)))
	key := strings.Join(sorted, "\x00")

	m := s.sets[key]
	if m == nil {
		if s.sets == nil {
			s.sets = map[string]*meterSet{}
		}

		m = &meterSet{routes: sorted, at: now}
		s.sets[key] = m
	}

	m.accrue(now)

	return m
}

func (s *streamMeter) open(routes []string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.set(routes, now).open++
}

func (s *streamMeter) close(routes []string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.set(routes, now).open--
}

func (s *streamMeter) add(routes []string, n int, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.set(routes, now).bucket(minuteOf(now)).bytes += int64(n)
}

// rates is a row per route set, the full board first; a set with no open stream and nothing in the hour is dropped.
func (s *streamMeter) rates(now time.Time) []vitals.StreamRate {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows := []vitals.StreamRate{}

	for key, m := range s.sets {
		m.accrue(now)

		var (
			sum  int64
			open time.Duration
		)

		for _, b := range &m.minutes {
			if b.min >= windowStart(now) {
				sum += b.bytes
				open += b.open
			}
		}

		if m.open == 0 && sum == 0 && open == 0 {
			delete(s.sets, key)

			continue
		}

		openS := int64(open / time.Second)
		rows = append(rows, vitals.StreamRate{
			Routes: m.routes, Open: m.open, Bytes: sum, OpenS: openS, PerMin: sum * secondsPerMinute / max(openS, secondsPerMinute),
		})
	}

	full := []string{features.AllRoutes}

	slices.SortFunc(rows, func(a, b vitals.StreamRate) int {
		switch af, bf := slices.Equal(a.Routes, full), slices.Equal(b.Routes, full); {
		case af && !bf:
			return -1
		case bf && !af:
			return 1
		}

		return cmp.Compare(strings.Join(a.Routes, "\x00"), strings.Join(b.Routes, "\x00"))
	})

	return rows
}

// meteredWriter counts what it writes into the meter's set of routes.
type meteredWriter struct {
	http.ResponseWriter

	meter  *streamMeter
	routes []string
	now    func() time.Time
}

func (w *meteredWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.meter.add(w.routes, n, w.now())

	return n, err //nolint:wrapcheck // the writer's own error, passed through
}

// StreamRates is what the page streams received in the last hour, by route set; never nil.
func (s *Server) StreamRates() []vitals.StreamRate {
	if s.hub == nil {
		return []vitals.StreamRate{}
	}

	return s.hub.meter.rates(s.hub.now())
}

package web

import (
	"cmp"
	"compress/gzip"
	"fmt"
	"maps"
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
	topKeys          = 5
	topWireKeys      = 10
	// maxWireKeys caps a bucket's distinct wire keys; the rest add up under otherWireKey.
	maxWireKeys  = 256
	otherWireKey = "(other)"
)

type meterMinute struct {
	min   int64
	bytes int64
	open  time.Duration
	opens int
	// first is the part of bytes that sent first whole boards.
	first int64
	// patchedOpens are the opens that started with a patch, patched the part of bytes that sent those first patches.
	patchedOpens int
	patched      int64
	// keys is the raw patch bytes by folded key.
	keys map[string]int64
	// wire is the raw patch bytes and sends by whole wire key.
	wire map[string]vitals.WireKey
}

func (b *meterMinute) countWire(key string, n int) {
	w, ok := b.wire[key]
	if !ok && len(b.wire) >= maxWireKeys {
		key = otherWireKey
		w = b.wire[key]
	}

	w.Key = key
	w.Bytes += int64(n)
	w.Sends++
	b.wire[key] = w
}

type meterKey struct {
	routes string
	phone  bool
}

type meterSet struct {
	routes []string
	phone  bool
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

// streamMeter counts what the page streams of the last hour sent and how long they were open, by route set, the
// paired phones apart.
type streamMeter struct {
	mu   sync.Mutex
	sets map[meterKey]*meterSet
}

// set is the accrued counter of routes in any order; mu is held.
func (s *streamMeter) set(routes []string, phone bool, now time.Time) *meterSet {
	sorted := slices.Sorted(slices.Values(routesOrAll(routes)))
	key := meterKey{routes: strings.Join(sorted, "\x00"), phone: phone}

	m := s.sets[key]
	if m == nil {
		if s.sets == nil {
			s.sets = map[meterKey]*meterSet{}
		}

		m = &meterSet{routes: sorted, phone: phone, at: now}
		s.sets[key] = m
	}

	m.accrue(now)

	return m
}

func (s *streamMeter) open(routes []string, phone bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	m := s.set(routes, phone, now)
	m.open++
	m.bucket(minuteOf(now)).opens++
}

func (s *streamMeter) close(routes []string, phone bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.set(routes, phone, now).open--
}

func (s *streamMeter) add(routes []string, phone bool, n int, first bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	b := s.set(routes, phone, now).bucket(minuteOf(now))
	b.bytes += int64(n)

	if first {
		b.first += int64(n)
	}
}

// patchedOpen counts a stream that started with a patch of n sent bytes.
func (s *streamMeter) patchedOpen(routes []string, phone bool, n int, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	b := s.set(routes, phone, now).bucket(minuteOf(now))
	b.patchedOpens++
	b.patched += int64(n)
}

// patch counts the values of a sent patch's keys, before any compression.
func (s *streamMeter) patch(routes []string, phone bool, set boardKeys, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	b := s.set(routes, phone, now).bucket(minuteOf(now))
	if b.keys == nil {
		b.keys = map[string]int64{}
		b.wire = map[string]vitals.WireKey{}
	}

	// Largest first, so a full bucket drops the small keys.
	names := slices.SortedFunc(maps.Keys(set), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(set[b]), len(set[a])), cmp.Compare(a, b))
	})

	for _, k := range names {
		b.keys[foldKey(k)] += int64(len(set[k]))
		b.countWire(k, len(set[k]))
	}
}

// foldKey counts a split key and its element keys (wireKeys) as one.
func foldKey(key string) string {
	name, _, _ := strings.Cut(key, "/")

	return name
}

// sum is the set's row over the buckets of the hour that ends at now.
func (m *meterSet) sum(now time.Time) vitals.StreamRate {
	row := vitals.StreamRate{Routes: m.routes, Phone: m.phone, Open: m.open}

	var open time.Duration

	keys := map[string]int64{}
	wire := map[string]vitals.WireKey{}

	for _, b := range &m.minutes {
		if b.min < windowStart(now) {
			continue
		}

		row.Bytes += b.bytes
		row.FirstBytes += b.first
		row.Opens += b.opens
		row.PatchedOpens += b.patchedOpens
		row.PatchedBytes += b.patched
		open += b.open

		for k, n := range b.keys {
			keys[k] += n
			row.PatchBytes += n
		}

		for k, w := range b.wire {
			total := wire[k]
			total.Key = k
			total.Bytes += w.Bytes
			total.Sends += w.Sends
			wire[k] = total
		}
	}

	row.OpenS = int64(open / time.Second)
	row.PerMin = (row.Bytes - row.FirstBytes - row.PatchedBytes) * secondsPerMinute / max(row.OpenS, secondsPerMinute)
	row.Keys = heaviestKeys(keys)
	row.Wire = heaviestWireKeys(wire)

	return row
}

// heaviestWireKeys are the topWireKeys of keys by bytes, then name; never nil.
func heaviestWireKeys(keys map[string]vitals.WireKey) []vitals.WireKey {
	all := slices.AppendSeq(make([]vitals.WireKey, 0, len(keys)), maps.Values(keys))

	slices.SortFunc(all, func(a, b vitals.WireKey) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Key, b.Key))
	})

	return all[:min(len(all), topWireKeys)]
}

// heaviestKeys are the topKeys of keys by bytes, then name; never nil.
func heaviestKeys(keys map[string]int64) []vitals.KeyBytes {
	all := make([]vitals.KeyBytes, 0, len(keys))
	for k, n := range keys {
		all = append(all, vitals.KeyBytes{Key: k, Bytes: n})
	}

	slices.SortFunc(all, func(a, b vitals.KeyBytes) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Key, b.Key))
	})

	return all[:min(len(all), topKeys)]
}

// rates is a row per route set, the full board first and a phone's after the rest's; a set with no open stream and
// nothing in the hour is dropped.
func (s *streamMeter) rates(now time.Time) []vitals.StreamRate {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows := []vitals.StreamRate{}

	for key, m := range s.sets {
		m.accrue(now)

		row := m.sum(now)
		if m.open == 0 && row.Opens == 0 && row.Bytes == 0 && row.OpenS == 0 {
			delete(s.sets, key)

			continue
		}

		rows = append(rows, row)
	}

	full := []string{features.AllRoutes}

	slices.SortFunc(rows, func(a, b vitals.StreamRate) int {
		switch af, bf := slices.Equal(a.Routes, full), slices.Equal(b.Routes, full); {
		case af && !bf:
			return -1
		case bf && !af:
			return 1
		}

		if c := cmp.Compare(strings.Join(a.Routes, "\x00"), strings.Join(b.Routes, "\x00")); c != 0 || a.Phone == b.Phone {
			return c
		}

		if a.Phone {
			return 1
		}

		return -1
	})

	return rows
}

// meteredWriter counts what it writes into the meter's set of routes.
type meteredWriter struct {
	http.ResponseWriter

	meter  *streamMeter
	routes []string
	phone  bool
	now    func() time.Time
	// first marks what is written as the stream's first whole board.
	first bool
	// sent is every byte written.
	sent int
}

func (w *meteredWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.sent += n
	w.meter.add(w.routes, w.phone, n, w.first, w.now())

	return n, err //nolint:wrapcheck // the writer's own error, passed through
}

// sendBoard sends cur through out, which writes into w, and counts it as the first board, the first patch or by its
// patch's keys.
func (w *meteredWriter) sendBoard(out http.ResponseWriter, fl http.Flusher, last, cur boardKeys, first bool,
	name func() string,
) bool {
	before := w.sent
	w.first = last == nil
	set, wrote, ok := sendBoard(out, fl, last, cur, first, name)
	w.first = false

	switch {
	case first && last != nil:
		if wrote {
			w.meter.patchedOpen(w.routes, w.phone, w.sent-before, w.now())
		}
	case len(set) > 0:
		w.meter.patch(w.routes, w.phone, set, w.now())
	}

	return ok
}

// gzipStream compresses a stream; Flush sends all written so far, so the client can decode it at once.
type gzipStream struct {
	http.ResponseWriter

	zw *gzip.Writer
	fl http.Flusher
}

func newGzipStream(w http.ResponseWriter, fl http.Flusher) *gzipStream {
	return &gzipStream{ResponseWriter: w, zw: gzip.NewWriter(w), fl: fl}
}

func (w *gzipStream) Write(b []byte) (int, error) {
	n, err := w.zw.Write(b)
	if err != nil {
		return n, fmt.Errorf("gzip stream: %w", err)
	}

	return n, nil
}

func (w *gzipStream) Flush() {
	// gzip keeps a failed flush's error for the next Write.
	_ = w.zw.Flush()

	w.fl.Flush()
}

// StreamRates is what the page streams received in the last hour, by route set; never nil.
func (s *Server) StreamRates() []vitals.StreamRate {
	if s.hub == nil {
		return []vitals.StreamRate{}
	}

	return s.hub.meter.rates(s.hub.now())
}

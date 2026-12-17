package vitals

import (
	"bytes"
	"cmp"
	"database/sql"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"time"

	"patrol/internal/profile"
	"patrol/internal/store"
)

const (
	// stackStart is the first goroutine dump buffer, which stackGrow times grows until the dump fits.
	stackStart = 1 << 20
	stackGrow  = 2

	topQueries = 15

	metricHeap     = "/memory/classes/heap/objects:bytes"
	metricAllocs   = "/gc/heap/allocs:bytes"
	metricGCCPU    = "/cpu/classes/gc/total:cpu-seconds"
	metricTotalCPU = "/cpu/classes/total:cpu-seconds"
)

type (
	// Sources is what a Sampler reads: the named pools, the writer pool, the busy jobs and the loop's start.
	Sources struct {
		DBs     map[string]*sql.DB
		Writer  *sql.DB
		Busy    func() []string
		Started time.Time
	}

	// Sampler reads Sources on request and remembers the previous Read for rates.
	Sampler struct {
		src Sources

		mu       sync.Mutex
		lastAt   time.Time
		lastAllo uint64
		lastGC   float64
		lastCPU  float64
	}
)

// New returns a Sampler over s.
func New(s Sources) *Sampler {
	return &Sampler{src: s, lastAt: s.Started}
}

// Read takes one Reading now.
func (m *Sampler) Read() Reading {
	now := time.Now()

	samples := []metrics.Sample{{Name: metricHeap}, {Name: metricAllocs}, {Name: metricGCCPU}, {Name: metricTotalCPU}}
	metrics.Read(samples)

	allocs, gc, cpu := samples[1].Value.Uint64(), samples[2].Value.Float64(), samples[3].Value.Float64()

	r := Reading{
		At:       now,
		UptimeS:  int64(now.Sub(m.src.Started).Seconds()),
		HeapLive: samples[0].Value.Uint64(),
		Pools:    map[string]Pool{},
		Queries:  map[string][]Query{},
		Busy:     []string{},
		Writer:   []Hold{},
	}

	m.mu.Lock()
	if dt := now.Sub(m.lastAt).Seconds(); dt > 0 {
		r.AllocRate = float64(allocs-m.lastAllo) / dt
	}

	if dcpu := cpu - m.lastCPU; dcpu > 0 {
		r.GCCPU = (gc - m.lastGC) / dcpu
	}

	m.lastAt, m.lastAllo, m.lastGC, m.lastCPU = now, allocs, gc, cpu
	m.mu.Unlock()

	r.Goroutines, r.Funcs, r.Features = goroutines()

	for name, db := range m.src.DBs {
		if db == nil {
			continue
		}

		s := db.Stats()
		r.Pools[name] = Pool{
			Max: s.MaxOpenConnections, Open: s.OpenConnections, InUse: s.InUse, Idle: s.Idle,
			Waits: s.WaitCount, WaitMS: s.WaitDuration.Milliseconds(),
		}
		r.Queries[name] = queries(db)
	}

	if m.src.Busy != nil {
		if busy := m.src.Busy(); busy != nil {
			r.Busy = busy
		}
	}

	if m.src.Writer != nil {
		for _, h := range store.WriterHolds(m.src.Writer) {
			r.Writer = append(r.Writer, Hold{Label: h.Label, AgeMS: h.Took.Milliseconds(), At: h.At, Open: h.Open})
		}
	}

	return r
}

// queries is the topQueries callers of db by total statement time.
func queries(db *sql.DB) []Query {
	stats := store.Queries(db, topQueries)
	out := make([]Query, 0, len(stats))

	for _, s := range stats {
		out = append(out, Query{
			Label: s.Label, Count: s.Count, TotalUS: s.Total.Microseconds(), LongestUS: s.Longest.Microseconds(),
		})
	}

	return out
}

// goroutines is the goroutine total, the entry functions and the features counted, the biggest first.
func goroutines() (total int, funcs []Func, features []Feature) {
	buf := make([]byte, stackStart)

	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]

			break
		}

		buf = make([]byte, stackGrow*len(buf))
	}

	all := profile.Groups(string(bytes.TrimSpace(buf)))
	byFunc, byFeature := map[string]int{}, map[string]int{}

	for _, g := range all {
		total += g.Count
		byFunc[entry(g.Stack)] += g.Count
		byFeature[featureOf(g.Task)] += g.Count
	}

	features = make([]Feature, 0, len(byFeature))
	for name, n := range byFeature {
		features = append(features, Feature{Name: name, Goroutines: n})
	}

	slices.SortFunc(features, func(a, b Feature) int {
		return cmp.Or(cmp.Compare(b.Goroutines, a.Goroutines), strings.Compare(a.Name, b.Name))
	})

	for name, n := range byFunc {
		funcs = append(funcs, Func{Name: name, Count: n})
	}

	slices.SortFunc(funcs, func(a, b Func) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Name, b.Name))
	})

	return total, funcs, features
}

// featureOf is the feature a task label belongs to: OWNER of "loops/OWNER/ID", else the label's first segment ("loops"
// for an ownerless loop), "-" for none.
func featureOf(task string) string {
	if task == "" {
		return "-"
	}

	parts := strings.Split(task, "/")
	if parts[0] == "loops" && len(parts) > 2 && parts[1] != "" {
		return parts[1]
	}

	return parts[0]
}

// entry is the function a goroutine started in: the outermost frame of its stack past the supervisor's and a
// WaitGroup's wrappers, without patrol's module path.
func entry(stack []string) string {
	name, outer := "?", "?"

	for _, l := range stack {
		if strings.HasPrefix(l, "\t") || strings.HasPrefix(l, "created by ") {
			continue
		}

		outer = l
		if !strings.HasPrefix(l, "patrol/internal/supervise.") && !strings.HasPrefix(l, "sync.(*WaitGroup).Go") {
			name = l
		}
	}

	if name == "?" {
		name = outer
	}

	return strings.TrimPrefix(name, "patrol/internal/")
}

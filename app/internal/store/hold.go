package store

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	callerDepth = 32
	callerSkip  = 2 // runtime.Callers and caller itself
)

// waitTop is how many callers a writer wait line names.
const waitTop = 3

type holdTimings struct {
	holdLog      time.Duration // the writer hold that logs a line
	holdLogEvery time.Duration // the least gap between those lines
	waitLog      time.Duration // the writer watcher's wait before it logs who holds the writer
	waitPause    time.Duration // the watcher's pause between takes
}

// poolState is the records and settings of one pool.
type poolState struct {
	conn    *holdConnector
	timings holdTimings

	querySample int // one statement in querySample is counted, scaled back up; 1 counts every statement
	sampleTick  atomic.Int64

	censusMu sync.Mutex
	census   map[string]*QueryStat // by caller

	holdMu  sync.Mutex
	longest longest // the longest Tx hold since the last WriterHeld
	open    map[*open]struct{}
	ring    []Hold // the last finished Tx holds of at least holdKeep, oldest first

	log        *slog.Logger // nil is slog.Default()
	migrations func() ([]migration, error)
}

// poolDriver is the sqlite driver as a pool's Driver, carrying the pool's state.
type poolDriver struct {
	driver.Driver

	state *poolState
}

// stateOf is the state of a pool this package opened, else nil.
func stateOf(db *sql.DB) *poolState {
	if db == nil {
		return nil
	}

	d, ok := db.Driver().(poolDriver)
	if !ok {
		return nil
	}

	return d.state
}

func (s *poolState) logger() *slog.Logger {
	return cmp.Or(s.log, slog.Default())
}

// WatchWriter takes and returns db's writer connection until ctx ends; a take that waits past waitLog logs the open
// hold and the top holders, whatever the limit of the `writer held` lines.
func WatchWriter(ctx context.Context, db *sql.DB) {
	s := stateOf(db)
	if s == nil {
		return
	}

	for ctx.Err() == nil {
		takeWriter(ctx, db, s)

		select {
		case <-ctx.Done():
			return
		case <-time.After(s.timings.waitPause):
		}
	}
}

func takeWriter(ctx context.Context, db *sql.DB, s *poolState) {
	began, before := time.Now(), tally(db)
	timer := time.AfterFunc(s.timings.waitLog, func() { s.logger().Warn(waitLine(db, began, before)) })

	conn, err := db.Conn(ctx)

	timer.Stop()

	if err == nil {
		_ = conn.Close()
	}
}

// tally is the time and count of the statements of each caller of db so far.
func tally(db *sql.DB) map[string]QueryStat {
	out := map[string]QueryStat{}

	for _, s := range Queries(db, int(^uint(0)>>1)) {
		out[s.Label] = s
	}

	return out
}

// waitLine words a wait for the writer since began: the oldest hold open now, and the top callers by the time they held
// the writer since before, the open hold's time since began included.
func waitLine(db *sql.DB, began time.Time, before map[string]QueryStat) string {
	now := time.Now()
	totals, counts := map[string]time.Duration{}, map[string]int64{}

	for _, s := range Queries(db, int(^uint(0)>>1)) {
		totals[s.Label], counts[s.Label] = s.Total-before[s.Label].Total, s.Count-before[s.Label].Count
	}

	var b strings.Builder

	fmt.Fprintf(&b, "writer wait %s", now.Sub(began).Round(holdRound))

	if s := stateOf(db); s != nil {
		if label, age, open := s.conn.oldestOpen(now); open {
			fmt.Fprintf(&b, ", held now by %s for %s", label, age.Round(holdRound))

			totals[label] += min(age, now.Sub(began))
			counts[label]++
		}
	}

	labels := make([]string, 0, len(totals))

	for label, total := range totals {
		if total > 0 {
			labels = append(labels, label)
		}
	}

	slices.SortFunc(labels, func(a, c string) int { return cmp.Or(cmp.Compare(totals[c], totals[a]), strings.Compare(a, c)) })

	for k, label := range labels[:min(waitTop, len(labels))] {
		sep := ", most: "
		if k > 0 {
			sep = "; "
		}

		fmt.Fprintf(&b, "%s%s %s in %d", sep, label, totals[label].Round(holdRound), counts[label])
	}

	return b.String()
}

type longest struct {
	label string
	took  time.Duration
}

// WriterHeld is the longest Tx hold on db since the last call, with the function that took it; the record then resets.
func WriterHeld(db *sql.DB) (label string, took time.Duration) {
	s := stateOf(db)
	if s == nil {
		return "", 0
	}

	s.holdMu.Lock()
	defer s.holdMu.Unlock()

	h := s.longest
	s.longest = longest{}

	return h.label, h.took
}

func noteHold(db *sql.DB, label string, took time.Duration) {
	s := stateOf(db)
	if s == nil {
		return
	}

	s.holdMu.Lock()
	defer s.holdMu.Unlock()

	if took > s.longest.took {
		s.longest = longest{label: label, took: took}
	}
}

type open struct {
	label string
	began time.Time
}

// Hold is one Tx hold on a pool: Took is its age while Open, else its whole length.
type Hold struct {
	Label string
	Took  time.Duration
	At    time.Time
	Open  bool
}

const (
	holdKeep = 100 * time.Millisecond
	holdRing = 50
)

// WriterHolds is the Tx holds on db: open ones oldest first, then the last finished ones newest first. It resets nothing.
func WriterHolds(db *sql.DB) []Hold {
	s := stateOf(db)
	if s == nil {
		return []Hold{}
	}

	s.holdMu.Lock()
	defer s.holdMu.Unlock()

	now := time.Now()
	out := make([]Hold, 0, len(s.open)+len(s.ring))

	for o := range s.open {
		out = append(out, Hold{Label: o.label, Took: now.Sub(o.began), At: o.began, Open: true})
	}

	slices.SortFunc(out, func(a, b Hold) int { return a.At.Compare(b.At) })

	for _, h := range slices.Backward(s.ring) {
		out = append(out, h)
	}

	return out
}

// noteOpen records a Tx begun on db; the returned func clears it and keeps it in the ring when long enough.
func noteOpen(db *sql.DB, label string, began time.Time) (done func()) {
	s := stateOf(db)
	if s == nil {
		return func() {}
	}

	o := &open{label: label, began: began}

	s.holdMu.Lock()
	defer s.holdMu.Unlock()

	if s.open == nil {
		s.open = map[*open]struct{}{}
	}

	s.open[o] = struct{}{}

	return func() {
		s.holdMu.Lock()
		defer s.holdMu.Unlock()

		delete(s.open, o)

		if took := time.Since(o.began); took >= holdKeep {
			s.ring = append(s.ring, Hold{Label: o.label, Took: took, At: o.began})
			s.ring = s.ring[max(0, len(s.ring)-holdRing):]
		}
	}
}

// caller names the first function on the stack outside database/sql, patrol/sdk, the feature connections and this package's non-test files.
func caller() string {
	pcs := make([]uintptr, callerDepth)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(callerSkip, pcs)])

	for {
		f, more := frames.Next()

		inStore := strings.Contains(f.Function, "internal/store.") && !strings.HasSuffix(f.File, "_test.go")
		if !inStore && !strings.HasPrefix(f.Function, "database/sql.") && !strings.HasPrefix(f.Function, "patrol/sdk") &&
			!strings.HasPrefix(f.Function, "patrol/internal/features.Conn") {
			return f.Function[strings.LastIndex(f.Function, "/")+1:]
		}

		if !more {
			return "?"
		}
	}
}

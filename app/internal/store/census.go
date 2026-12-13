package store

import (
	"cmp"
	"database/sql"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// QueryStat is the statements one caller sent to a pool since it opened.
type QueryStat struct {
	Label   string
	Count   int64
	Total   time.Duration
	Longest time.Duration
}

// take reports whether this statement of the pool is counted.
func (s *poolState) take() bool {
	return s.querySample <= 1 || s.sampleTick.Add(1)%int64(s.querySample) == 0
}

// noteQuery counts one sampled statement of label on db, standing for the pool's querySample statements.
func noteQuery(db *sql.DB, label string, took time.Duration) {
	s := stateOf(db)
	if s == nil {
		return
	}

	weight := int64(max(s.querySample, 1))

	s.censusMu.Lock()
	defer s.censusMu.Unlock()

	stat := s.census[label]
	if stat == nil {
		stat = &QueryStat{Label: label}
		s.census[label] = stat
	}

	stat.Count += weight
	stat.Total += took * time.Duration(weight)
	stat.Longest = max(stat.Longest, took)
}

// Queries is the n callers of db that spent the most time in statements, the longest total first; never nil.
func Queries(db *sql.DB, n int) []QueryStat {
	s := stateOf(db)
	if s == nil {
		return []QueryStat{}
	}

	s.censusMu.Lock()
	all := make([]QueryStat, 0, len(s.census))

	for _, stat := range s.census {
		all = append(all, *stat)
	}

	s.censusMu.Unlock()

	slices.SortFunc(all, func(a, b QueryStat) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), strings.Compare(a.Label, b.Label))
	})

	return all[:max(0, min(n, len(all)))]
}

// probe times one counted statement.
type probe struct {
	db    *sql.DB
	label string
	start time.Time
	done  atomic.Bool
}

// probe starts the count of a statement, or returns nil when it is not sampled; h is its hold, which already named the caller.
func (c *holdConnector) probe(h *hold) *probe {
	if c.db == nil || !c.state.take() {
		return nil
	}

	if h != nil {
		return &probe{db: c.db, label: h.label, start: time.Now()}
	}

	return &probe{db: c.db, label: caller(), start: time.Now()}
}

// end counts the statement once; a nil probe does nothing.
func (p *probe) end() {
	if p != nil && p.done.CompareAndSwap(false, true) {
		noteQuery(p.db, p.label, time.Since(p.start))
	}
}

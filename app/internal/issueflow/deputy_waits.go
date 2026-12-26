package issueflow

import (
	"cmp"
	"maps"
	"slices"
	"sync"

	"patrol/internal/tracker"
)

// DeputyWait is why no approver's run on an open ask may start yet, Since the unix time the reason was first seen.
type DeputyWait struct {
	Ask, Item, Since int64
	Why              string
}

// deputyWaits are the last pass's waits by ask, the unix times it leaves asks to the user until and, per ask the last
// finished pass listed, whether it is still the deputy's; mu is its own, so the board build never waits for r.mu.
type deputyWaits struct {
	mu   sync.Mutex
	asks map[int64]askWait
	dues map[int64]int64
	kept map[int64]bool
}

// askWait is an ask's wait and every reason said of it.
type askWait struct {
	DeputyWait

	said []string
}

// put replaces the waits with noted, an empty reason keeping the ask's, the due times with dues and the kept asks with
// kept; it returns the waits whose reason is new to the ask.
func (d *deputyWaits) put(noted map[int64]DeputyWait, dues map[int64]int64, kept map[int64]bool, now int64) (fresh []DeputyWait) {
	d.mu.Lock()
	defer d.mu.Unlock()

	next := make(map[int64]askWait, len(noted))

	for ask, n := range noted {
		w, had := d.asks[ask]

		if n.Why == "" {
			if had {
				next[ask] = w
			}

			continue
		}

		if n.Why != w.Why {
			n.Since = now
			w.DeputyWait = n
		}

		if !slices.Contains(w.said, n.Why) {
			w.said = append(w.said, n.Why)
			fresh = append(fresh, w.DeputyWait)
		}

		next[ask] = w
	}

	d.asks, d.dues, d.kept = next, dues, kept

	return fresh
}

// DeputyKept says the last finished pass left the ask to the deputy; seen is false for an ask no pass has listed.
func (r *Runner) DeputyKept(ask int64) (kept, seen bool) {
	r.judgeWaits.mu.Lock()
	defer r.judgeWaits.mu.Unlock()

	kept, seen = r.judgeWaits.kept[ask]

	return kept, seen
}

// dropDues forgets the due times of a pass before one that failed: a past one would wake the next pass at once, again
// and again.
func (d *deputyWaits) dropDues() {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.dues = nil
}

// DeputyWaits are the open asks the last pass could start no run on, by ask.
func (r *Runner) DeputyWaits() []DeputyWait {
	r.judgeWaits.mu.Lock()
	defer r.judgeWaits.mu.Unlock()

	out := make([]DeputyWait, 0, len(r.judgeWaits.asks))
	for _, w := range r.judgeWaits.asks {
		out = append(out, w.DeputyWait)
	}

	slices.SortFunc(out, func(a, b DeputyWait) int { return cmp.Compare(a.Ask, b.Ask) })

	return out
}

// DeputyDues are the unix times the last pass leaves asks to the user until, by ask.
func (r *Runner) DeputyDues() map[int64]int64 {
	r.judgeWaits.mu.Lock()
	defer r.judgeWaits.mu.Unlock()

	return maps.Clone(r.judgeWaits.dues)
}

// pause says the ask still waits for a user who is here, and keeps when that ends.
func (p *deputyPass) pause(a *tracker.Ask) bool {
	due := a.At + int64(tracker.AnswerPause.Seconds())
	if !p.around.Here || p.now.Unix() >= due {
		return false
	}

	p.dues[a.ID] = due

	return true
}

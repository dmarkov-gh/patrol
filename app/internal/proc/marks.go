package proc

import (
	"maps"
	"sync"
)

// Label names what a process of patrol's runs for.
type Label struct {
	Name string
	Item int64
	Step string
}

// markRegistry is the running pids no table holds.
type markRegistry struct {
	mu   sync.Mutex
	pids map[int]*Label
}

// Mark labels pid until release, which leaves a later mark of the same pid.
func (h *Host) Mark(pid int, label Label) (release func()) {
	marks := &h.marks

	marks.mu.Lock()
	defer marks.mu.Unlock()

	if marks.pids == nil {
		marks.pids = map[int]*Label{}
	}

	l := &label
	marks.pids[pid] = l

	return func() {
		marks.mu.Lock()
		defer marks.mu.Unlock()

		maps.DeleteFunc(marks.pids, func(p int, cur *Label) bool { return p == pid && cur == l })
	}
}

// Marks is a copy of the marked pids.
func (h *Host) Marks() map[int]Label {
	marks := &h.marks

	marks.mu.Lock()
	defer marks.mu.Unlock()

	out := make(map[int]Label, len(marks.pids))
	for pid, l := range marks.pids {
		out[pid] = *l
	}

	return out
}

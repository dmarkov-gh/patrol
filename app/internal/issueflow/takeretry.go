package issueflow

import (
	"time"

	"patrol/internal/tracker"
)

const (
	takeRetryFirst = 30 * time.Second
	takeRetryMax   = 10 * time.Minute
)

// delayTake sets when the issue's failed take may run again.
func (r *Runner) delayTake(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	wait := takeRetryFirst
	if d, ok := r.takeDelays[id]; ok {
		wait = min(d.Wait+d.Wait, takeRetryMax)
	}

	r.takeDelays[id] = landDelay{At: r.now().Add(wait), Wait: wait}
}

func (r *Runner) dropTakeDelay(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	delete(r.takeDelays, id)
}

// takeDelayed says the issue, not in work, is being taken, or its take failed and the next is not due yet.
func (r *Runner) takeDelayed(i *tracker.Item) bool {
	if i.State == tracker.StateWorking {
		return false
	}

	if i.Kind == tracker.KindIssue && r.Taken(i.ID) {
		return true
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	d, ok := r.takeDelays[i.ID]

	return ok && r.now().Before(d.At)
}

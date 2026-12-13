package issueflow

import (
	"errors"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

const (
	previewRetryFirst = 30 * time.Second
	previewRetryMax   = 10 * time.Minute
)

// errPreviewFailed is a step that did not start because its preview failed.
var errPreviewFailed = errors.New("preview")

// previewDelay is the pause after a failed preview build or start; it binds only the step, lane state and retry it failed at.
type previewDelay struct {
	step                 string
	at                   builtAt
	retryAfter, retrySeq int64
	until                time.Time
	wait                 time.Duration
}

func previewKey(in *flow.Input, step string) *previewDelay {
	return &previewDelay{step: step, at: builtAt{tree: in.Tree, base: in.Base}, retryAfter: in.RetriedAfter, retrySeq: in.RetrySeq}
}

func (d *previewDelay) same(o *previewDelay) bool {
	return d.step == o.step && d.at == o.at && d.retryAfter == o.retryAfter && d.retrySeq == o.retrySeq
}

// previewDelayed says the issue's preview for step failed and its next attempt is not due yet.
func (r *Runner) previewDelayed(in *flow.Input, step string) bool {
	if in.Item.Kind != tracker.KindIssue || step != tracker.StepDesign && step != tracker.StepMockup {
		return false
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	d, ok := r.previewDelays[in.Item.ID]

	return ok && d.same(previewKey(in, step)) && r.now().Before(d.until)
}

// delayPreview sets the issue's next preview attempt after a failure at key.
func (r *Runner) delayPreview(id int64, key *previewDelay) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	next := *key

	next.wait = previewRetryFirst
	if d, ok := r.previewDelays[id]; ok && d.same(key) {
		next.wait = min(d.wait+d.wait, previewRetryMax)
	}

	next.until = r.now().Add(next.wait)
	r.previewDelays[id] = next
}

func (r *Runner) dropPreviewDelay(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	delete(r.previewDelays, id)
}

// notePreview books what the start of step says about the issue's preview.
func (r *Runner) notePreview(in *flow.Input, step string, started error) {
	switch {
	case errors.Is(started, errPreviewFailed):
		r.delayPreview(in.Item.ID, previewKey(in, step))
	case step == tracker.StepDesign || step == tracker.StepMockup:
		r.dropPreviewDelay(in.Item.ID)
	}
}

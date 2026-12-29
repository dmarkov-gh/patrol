package issueflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

const (
	previewRetryFirst = 30 * time.Second
	previewRetryMax   = 10 * time.Minute
	// previewRetryLimit is how many failures at one state stop the retries.
	previewRetryLimit = 5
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
	tries                int
	onto                 string
}

func previewKey(in *flow.Input, step string) *previewDelay {
	return &previewDelay{step: step, at: builtAt{tree: in.Tree, base: in.Base}, retryAfter: in.RetriedAfter, retrySeq: in.RetrySeq}
}

func (d *previewDelay) same(o *previewDelay) bool {
	return d.step == o.step && d.at == o.at && d.retryAfter == o.retryAfter && d.retrySeq == o.retrySeq
}

// pageFailed says the design step's preview failed at the lane state of in.
func (r *Runner) pageFailed(in *flow.Input) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	d, ok := r.previewDelays[in.Item.ID]

	return ok && d.same(previewKey(in, tracker.StepDesign))
}

// previewHolds says f's move waits after its failed preview: for the pause, or for good at previewRetryLimit failures.
// With main past the lane's base it has the move refresh the lane instead.
func (r *Runner) previewHolds(ctx context.Context, in *flow.Input, f *flow.Final) bool {
	id, step := in.Item.ID, f.Move.Step
	if in.Item.Kind != tracker.KindIssue || step != tracker.StepDesign && step != tracker.StepMockup {
		return false
	}

	r.toldMu.Lock()
	d, ok := r.previewDelays[id]
	r.toldMu.Unlock()

	if !ok || !d.same(previewKey(in, step)) {
		return false
	}

	stopped := d.tries >= previewRetryLimit
	if !stopped {
		r.forgetTold(ctx, id, stoppedText(step))
	}

	if len(in.Conflict) == 0 {
		if main, err := r.mainHead(ctx); err == nil && main != in.Base && main != d.onto {
			f.Move.Refresh = true

			return false
		}
	}

	if !stopped && !r.now().Before(d.until) {
		return false
	}

	if in.Item.State == tracker.StateWorking {
		r.unseat(id)
	}

	// A comment's hand-over hides the flagged failure; the wait is still a problem.
	f.Reason = tracker.ReasonProblem + cmp.Or(r.flaggedProblem(id), "the "+step+" step waits to retry its failed preview")

	if stopped {
		text := stoppedText(step)
		f.Reason += "; " + text
		r.Notify(ctx, id, text, ": retry the "+step+" step to try again")
	}

	return true
}

func stoppedText(step string) string {
	return fmt.Sprintf("the preview of the %s step failed %d times; patrol stopped retrying", step, previewRetryLimit)
}

// forgetTold drops the mark that the leader was told reason, so the next Notify of it is sent.
func (r *Runner) forgetTold(ctx context.Context, id int64, reason string) {
	r.restoreNotices(ctx)

	r.toldMu.Lock()

	was := r.told[id] == reason
	if was {
		delete(r.told, id)
	}
	r.toldMu.Unlock()

	if was {
		r.dropNotices(ctx, id, tracker.NoticeTold)
	}
}

// previewMoved records the main head the lane started to move onto, so a failed move is not started again for it.
func (r *Runner) previewMoved(id int64, main string) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if d, ok := r.previewDelays[id]; ok {
		d.onto = main
		r.previewDelays[id] = d
	}
}

// delayPreview sets the issue's next preview attempt after a failure at key.
func (r *Runner) delayPreview(id int64, key *previewDelay) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	next := *key

	next.wait, next.tries = previewRetryFirst, 1
	if d, ok := r.previewDelays[id]; ok && d.same(key) {
		next.wait, next.tries = min(d.wait+d.wait, previewRetryMax), d.tries+1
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

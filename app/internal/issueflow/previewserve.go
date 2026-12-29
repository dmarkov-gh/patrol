package issueflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/internal/cmux"
	"patrol/internal/engine"
	"patrol/internal/tracker"
)

// probeSession is the browser REPL session that asks whether cmux answers.
const probeSession = "patrol-probe"

// extra is servePreview on the tick: a failure ends the preview.
func (r *Runner) extra(ctx context.Context, id int64, step string) (string, error) {
	if !engine.IsDesign(step) || !r.previews.Serves() {
		return "", nil
	}

	defer r.TickStage("preview", time.Now())

	out, err := r.servePreview(ctx, id, step)
	if err != nil {
		free := context.WithoutCancel(ctx)
		r.previews.End(free, Lane(id), r.lastDesign(free, 0))

		return "", fmt.Errorf("%w: %w", errPreviewFailed, err)
	}

	return out, nil
}

// servePreview serves what a step's prompt adds before the brief: the preview pages a designer looks at and, on a design
// step, the lane's change. It is safe off the tick.
func (r *Runner) servePreview(ctx context.Context, id int64, step string) (string, error) {
	if !engine.IsDesign(step) || !r.previews.Serves() {
		return "", nil
	}

	var out string

	err := cmux.LockPage(ctx, probeSession, "", nil)
	if errors.Is(err, cmux.ErrUnavailable) {
		err = fmt.Errorf("cmux is unavailable: %w", err)
	} else {
		out, err = r.previews.Preview(ctx, Lane(id), step == tracker.StepMockup)
	}

	if err != nil {
		return "", err
	}

	if step == tracker.StepDesign {
		out += r.lanePrompt(ctx, r.Worktree(id))
	}

	return out, nil
}

// takeServed is what was served for the issue's step outside the tick; false for any other step or none stored.
func (r *Runner) takeServed(id int64, step string) (servedPreview, bool) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	s, ok := r.served[id]
	if !ok || s.step != step {
		return servedPreview{}, false
	}

	delete(r.served, id)

	return s, true
}

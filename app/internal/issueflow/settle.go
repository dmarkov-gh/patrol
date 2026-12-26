package issueflow

import (
	"context"
	"os"

	"patrol/internal/engine"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

type (
	stepEnd  = engine.StepEnd
	endFound = engine.EndFound
)

// heldRead is endReader holding an issue lane's index while it reads.
func (r *Runner) heldRead(ctx context.Context, st *tracker.Step, i *tracker.Item, stop bool) endFound {
	release := r.laneHold(i)
	defer release()

	return r.endReader(ctx, st, i, stop)
}

// laneHold waits for an issue lane's running read and keeps the lane's index to the caller until release.
func (r *Runner) laneHold(i *tracker.Item) (release func()) {
	if i.Kind != tracker.KindIssue {
		return func() {}
	}

	id, rd := i.ID, &laneReading{done: make(chan struct{})}

	for {
		r.toldMu.Lock()

		if running := r.reads[id]; running != nil {
			r.toldMu.Unlock()
			<-running.done

			continue
		}

		r.reads[id] = rd
		r.toldMu.Unlock()

		return func() {
			r.toldMu.Lock()
			if r.reads[id] == rd {
				delete(r.reads, id)
			}
			r.toldMu.Unlock()
			close(rd.done)
		}
	}
}

// readEnd is the engine's ReadEnd with an issue lane's base, a code step's lane settled and a review round's reviewed
// commit.
func (r *Runner) readEnd(ctx context.Context, st *tracker.Step, i *tracker.Item, stop bool) endFound {
	return r.ReadEnd(ctx, st, i, stop, func(ctx context.Context, f *endFound) {
		if i.Kind == tracker.KindIssue {
			if b, err := r.laneBase(ctx, r.checkout(i.Kind).Dir(i)); err == nil {
				f.Base = b
			}
		}

		r.settleCode(ctx, st, i, f)
		r.ReadReviewed(ctx, st, i, f)
	})
}

func (r *Runner) endPending(id int64) bool { return r.EndPending(id) }
func (r *Runner) waitEnd(id int64)         { r.WaitEnd(id) }

// settleCode settles an answered issue code step's lane with applyCode, re-reading tree and base when that may have
// moved it; a step a usage limit cut records no end, so its lane stays.
func (r *Runner) settleCode(ctx context.Context, st *tracker.Step, i *tracker.Item, f *endFound) {
	if i.Kind != tracker.KindIssue || st.Step != tracker.StepCode || f.Log.Answer == nil || f.Log.Limits.Rejected ||
		!r.settlesCode(ctx, i.ID, f.Log.Answer.Result) {
		return
	}

	f.Settled = &tracker.End{Result: f.Log.Answer.Result}
	f.SettleErr = r.applyCode(ctx, i.ID, f.Settled)

	if f.SettleErr != nil || len(f.Settled.Output.Conflict) > 0 || r.codeMoved(ctx, i.ID) {
		f.Tree, f.Base, _ = r.treeAndBase(ctx, i)
	}
}

// codeMoved says applyCode without a conflict may have changed the lane: a proposed file or a migration to restamp.
func (r *Runner) codeMoved(ctx context.Context, id int64) bool {
	if r.addsMigration(r.Worktree(id)) {
		return true
	}

	if _, err := os.Stat(r.proposedLocalDir(id)); err == nil {
		return true
	}

	if r.proposals == nil {
		return false
	}

	for _, target := range []proposal.Target{proposal.Lane, proposal.Local} {
		if files, err := r.proposals.Files(ctx, id, target); err != nil || len(files) > 0 {
			return true
		}
	}

	return false
}

// takeSettled puts into end what the end flight settled a conflict into.
func takeSettled(f *endFound, end *tracker.End) error {
	if f.SettleErr != nil {
		return f.SettleErr
	}

	if s := f.Settled; s != nil && len(s.Output.Conflict) > 0 {
		end.Result, end.Output.Conflict = s.Result, s.Output.Conflict
		end.Output.SetAside, end.Output.Repatched = s.Output.SetAside, s.Output.Repatched
	}

	return nil
}

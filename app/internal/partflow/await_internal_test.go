package partflow

import (
	"context"
	"errors"
	"testing"

	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// noProposals fails the first read only the part's full input makes.
type noProposals struct{ Host }

func (noProposals) Proposals(context.Context, proposal.Filter) ([]*proposal.Proposal, error) {
	return nil, errors.New("full read")
}

// A CI pass arrives while ReadyLinked's Ready call is still running.
func TestMarkReadySkipsReadyInFlight(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	ff.noCI = true

	tap(t, r, id, tracker.ActShip, "")
	r.Ticks(t, 2)
	noErr(t, r.T.SetMR(t.Context(), id, "patrol", testMR))

	hold := make(chan struct{})
	ff.readyHold, ff.entered = hold, make(chan struct{}, 1)

	r.Tick(r.HostCtx(t))
	<-ff.entered
	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	close(hold)
	r.Ticks(t, 2)

	i, err := r.T.Get(t.Context(), id)
	noErr(t, err)

	if got := forgeCalls(ff, "ready "); got != 1 || !i.Extra.Ready {
		t.Errorf("ready %v after %d calls, want true after 1: %v", i.Extra.Ready, got, ff.calls)
	}
}

func TestAwaitingPartSkipsFullRead(t *testing.T) {
	t.Parallel()

	r, id := shipPart(t, false)
	shipped(t, r, id)

	host := r.f.h
	r.f.h = noProposals{host}

	r.Ticks(t, 1)

	d, _, err := r.T.Decision(t.Context(), id)
	noErr(t, err)

	if p := r.E.FlaggedProblem(id); p != "" || d.Reason != "waiting for "+tracker.StepCI {
		t.Fatalf("decision %q, problem %q, want the CI wait without a full read", d.Reason, p)
	}

	r.f.h = host

	r.MREvent(r.HostCtx(t), testMR, EventCIPassed, "")
	r.Ticks(t, 1)

	if got := openStep(t, r, id); got != tracker.StepMerged {
		t.Errorf("open step %q after CI passed, want %s", got, tracker.StepMerged)
	}
}

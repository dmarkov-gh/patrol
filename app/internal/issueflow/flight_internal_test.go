package issueflow

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/testkit"
)

func TestLaneFlightRefusesAnotherProcessesFlight(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)

	noErr(t, r.laneFlight(t.Context(), id))

	noErr(t, r.t.HoldFlight(t.Context(), id, flightLand, os.Getpid()))
	noErr(t, r.laneFlight(t.Context(), id))

	noErr(t, r.t.HoldFlight(t.Context(), id, flightLand, os.Getppid()))

	if err := r.laneFlight(t.Context(), id); !errors.Is(err, ErrFlight) {
		t.Errorf("flight of a live process: %v, want ErrFlight", err)
	}

	gone := exec.CommandContext(t.Context(), "true")
	noErr(t, gone.Run())
	noErr(t, r.t.HoldFlight(t.Context(), id, flightMove, gone.Process.Pid))
	noErr(t, r.laneFlight(t.Context(), id))

	noErr(t, r.t.HoldFlight(t.Context(), id, flightMove, os.Getppid()))
	noErr(t, r.t.DropFlight(t.Context(), id))
	noErr(t, r.laneFlight(t.Context(), id))
}

func TestStopWaitsForAHeldLane(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := queuedLane(t, r, "docs/one.md")
	gate, reading := make(chan struct{}), make(chan struct{})

	var read, freed atomic.Bool

	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		close(reading)
		<-gate

		defer read.Store(true)

		return r.readLane(ctx, in)
	}

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)
	r.dropLane(id)

	input, held := make(chan error, 1), make(chan func())

	go func() {
		_, ierr := r.Input(hostCtx(t, r), &i)
		input <- ierr
	}()

	<-reading

	go func() { held <- r.holdLane(id) }()

	close(gate)

	free := <-held

	noErr(t, <-input)

	if !read.Load() {
		t.Error("the lane was held during its read")
	}

	r.toldMu.Lock()
	gen := r.laneGen[id]
	r.toldMu.Unlock()

	stopped := make(chan error)

	go func() {
		serr := r.StopIssue(t.Context(), id, "")
		if !freed.Load() {
			t.Error("the stop did not wait for the held lane")
		}

		stopped <- serr
	}()

	testkit.Eventually(t, "the stop reaches the lane", func() bool {
		r.toldMu.Lock()
		defer r.toldMu.Unlock()

		return r.laneGen[id] != gen
	})

	freed.Store(true)
	free()
	noErr(t, <-stopped)
}

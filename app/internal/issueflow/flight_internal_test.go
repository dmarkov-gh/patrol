package issueflow

import (
	"errors"
	"os"
	"os/exec"
	"testing"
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

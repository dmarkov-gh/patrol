package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// sleepFloor is the shortest sleep taken as the cause of a failed eval.
	sleepFloor   = 5 * time.Second
	replTimedOut = "REPL evaluation timed out"
)

var (
	errSlept    = errors.New("the Mac slept")
	errEvalHung = errors.New("the eval hung past its")
)

// sleepGauge is how long the Mac slept since start; nil is sleptSince.
type sleepGauge func(start time.Time) time.Duration

func (g sleepGauge) since(start time.Time) time.Duration {
	if g == nil {
		return sleptSince(start)
	}

	return g(start)
}

// sleptSince is the wall time since start less the monotonic one, which stops while the Mac sleeps.
func sleptSince(start time.Time) time.Duration {
	return time.Now().Round(0).Sub(start.Round(0)) - time.Since(start)
}

// evalCause names why an eval failed: a sleep, else a run past diffTimeout, else err as it is.
func evalCause(err error, slept time.Duration) error {
	switch {
	case slept >= sleepFloor:
		return fmt.Errorf("%w for %s during the eval: %w", errSlept, slept.Round(time.Second), err)
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), replTimedOut):
		return fmt.Errorf("%w %s limit: %w", errEvalHung, diffTimeout, err)
	default:
		return err
	}
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"patrol/internal/macsleep"
)

const replTimedOut = "REPL evaluation timed out"

var (
	errSlept    = errors.New("the Mac slept")
	errEvalHung = errors.New("the eval hung past its")
)

// sleepGauge is how long the Mac slept since start; nil is macsleep.Since.
type sleepGauge func(start time.Time) time.Duration

func (g sleepGauge) since(start time.Time) time.Duration {
	if g == nil {
		return macsleep.Since(start)
	}

	return g(start)
}

// evalCause names why an eval failed: a sleep, else a run past diffTimeout, else err as it is.
func evalCause(err error, slept time.Duration) error {
	switch {
	case slept >= macsleep.Floor:
		return fmt.Errorf("%w for %s during the eval: %w", errSlept, slept.Round(time.Second), err)
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), replTimedOut):
		return fmt.Errorf("%w %s limit: %w", errEvalHung, diffTimeout, err)
	default:
		return err
	}
}

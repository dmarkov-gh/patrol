package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"patrol/internal/cmux"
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

// evalCause names why an eval failed: a sleep, else a run past diffTimeout, else err as it is. answers is asked only
// for the latter: whether the session still runs an eval.
func evalCause(err error, slept time.Duration, answers func() bool) error {
	switch {
	case slept >= macsleep.Floor:
		return fmt.Errorf("%w for %s during the eval: %w", errSlept, slept.Round(time.Second), err)
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), replTimedOut):
		state := "answers"
		if !answers() {
			state = "does not answer"
		}

		return fmt.Errorf("%w %s limit: a stuck cmux call, the session %s a trivial eval: %w", errEvalHung, diffTimeout, state, err)
	default:
		return err
	}
}

// answersEval is whether the session runs a trivial eval.
func answersEval(ctx context.Context, repl string) bool {
	ctx, cancel := context.WithTimeout(ctx, closeTimeout)
	defer cancel()

	_, err := cmux.ReplEval(ctx, &cmux.Repl{Session: repl, Code: "console.log(1)", Timeout: closeTimeout, MaxOutput: diffMaxOutput})

	return err == nil
}

// hungEval is a route that hung: past the eval limit, given up by its script, or in a page load.
func hungEval(err error) bool {
	return err != nil && (errors.Is(err, errEvalHung) || strings.Contains(err.Error(), "gave up on ") ||
		strings.Contains(err.Error(), "exceeded while navigating to"))
}

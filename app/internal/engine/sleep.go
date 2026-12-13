package engine

import (
	"context"
	"fmt"
	"time"

	"patrol/internal/tracker"
)

// minSleep is the least gap between the clocks counted as sleep; a smaller one is a clock adjustment.
const minSleep = 10 * time.Second

// ClockReading is the wall time and the uptime, which on darwin stops while the Mac sleeps.
type ClockReading struct {
	Wall time.Time
	Up   time.Duration
}

func (r *Engine) Reading() ClockReading { return r.ReadClock() }

// wallReading is Reading outside tests.
func (r *Engine) wallReading() ClockReading {
	now := time.Now()

	return ClockReading{Wall: now.Round(0), Up: now.Sub(r.Started)}
}

// CreditSleep takes a reading and credits the sleep since the last one to the open agent steps; a credit it fails to
// put on a step stays in step_sleep for the next reading.
func (r *Engine) CreditSleep(ctx context.Context) (ClockReading, error) {
	now := r.Reading()

	if gap := now.Wall.Sub(r.LastRead.Wall) - (now.Up - r.LastRead.Up); gap >= minSleep {
		if err := r.oweSleep(ctx, now.Wall, gap); err != nil {
			return now, fmt.Errorf("credit sleep: %w", err)
		}
	}

	r.LastRead = now

	if err := r.t.CreditOwedSleep(ctx); err != nil {
		r.Errorf(ctx, "runner-step", err, "runner: %v", err)
	}

	return now, nil
}

// oweSleep stores the share of a sleep ending at now that each open agent step ran through.
func (r *Engine) oweSleep(ctx context.Context, now time.Time, gap time.Duration) error {
	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return err
	}

	owed := map[int64]int64{}

	for k := range open {
		st := &open[k]
		if st.Role == tracker.RolePatrol {
			continue
		}

		if secs := int64(min(gap, now.Sub(time.Unix(st.Started, 0))) / time.Second); secs > 0 {
			owed[st.ID] = secs
		}
	}

	if len(owed) == 0 {
		return nil
	}

	return r.t.OweSleep(ctx, owed)
}

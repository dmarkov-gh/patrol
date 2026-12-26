package issueflow

import (
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

func TestTunablesTakeDefaults(t *testing.T) {
	t.Parallel()

	var zero Tunables

	d := DefaultTunables()
	if got := zero.WithDefaults(&d); got != d {
		t.Errorf("zero tunables give %+v, want the defaults %+v", got, d)
	}

	own := Tunables{ShipTimeout: time.Second, FullOutputBytes: 7}

	set := own.WithDefaults(&d)
	if set.ShipTimeout != time.Second || set.FullOutputBytes != 7 || set.IdleAfter != idleAfter {
		t.Errorf("a set value is not kept beside the defaults: %+v", set)
	}
}

func TestShipTimeoutIsTheConfiguredOne(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	if got := r.OwnTimeout(); got != engine.FlightTimeout {
		t.Errorf("default own timeout %v, want %v", got, engine.FlightTimeout)
	}

	r.tun.ShipTimeout = 3 * time.Minute

	if got := r.OwnTimeout(); got != 3*time.Minute {
		t.Errorf("own timeout %v, want the configured 3m", got)
	}
}

func TestLandRetryFollowsTheConfig(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.tun.LandRetryFirst, r.tun.LandRetryMax = 7*time.Second, 20*time.Second

	for _, want := range []time.Duration{7 * time.Second, 14 * time.Second, 20 * time.Second, 20 * time.Second} {
		r.land.DelayLand(5)

		if got := r.land.Seam().Delays[5].Wait; got != want {
			t.Fatalf("land delay %v, want %v", got, want)
		}
	}

	if got := (landDelay{}).Next(3*time.Second, 5*time.Second).Wait; got != 3*time.Second {
		t.Errorf("first batch delay %v, want 3s", got)
	}

	if got := (landDelay{Wait: 3 * time.Second}).Next(3*time.Second, 5*time.Second).Wait; got != 5*time.Second {
		t.Errorf("second batch delay %v, want the 5s cap", got)
	}
}

func TestLocalGitTimeoutIsConfigured(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.tun.LocalGitTimeout = time.Nanosecond

	if _, err := r.rawGit(t.Context(), t.TempDir(), 0, "status"); err == nil {
		t.Error("a git call ran past a 1ns timeout")
	}
}

func TestLimitGraceIsConfigured(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	r.tun.LimitGrace = time.Hour
	ctx := t.Context()

	put(t, r.stepLog(&st), apiErrorLog)
	ageLog(t, r.stepLog(&st), 30*time.Minute)

	r.settle(ctx, false)

	if len(f.ran) != 0 {
		t.Fatalf("ran %v: a log aged 30m is still inside a 1h grace", f.ran)
	}
}

func TestIdleAfterIsConfigured(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	lines, later := idleLines(r)
	r.tun.IdleAfter = 3 * time.Hour
	r.Running().Slots[tracker.KindIssue] = 1

	busy := takeLane(t, r)
	st, err := r.t.StartStep(t.Context(), busy, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)
	r.seated(busy)

	f.rows = stepRow(&st, session.StateRunning, 1, time.Now())
	f.live = true
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{})

	findingsLane(t, r)

	later()
	ticks(t, r, 3)

	if len(*lines) != 0 {
		t.Errorf("lines %q: the issue stood 6m, inside a 3h idle_after", *lines)
	}
}

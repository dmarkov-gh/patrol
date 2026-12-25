package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func interval(d time.Duration) func() time.Duration { return func() time.Duration { return d } }

// gated adds job "a" whose first run blocks until release is closed; started gets each run's number.
type gated struct {
	s                *Scheduler
	started, release chan int32
	runs, inflight   atomic.Int32
	overlap          atomic.Bool
	panicFirst       bool
}

func newGated(t *testing.T, panicFirst bool) *gated {
	t.Helper()

	g := &gated{s: New(t.Context()), started: make(chan int32, 8), release: make(chan int32), panicFirst: panicFirst}

	if err := g.s.Add("a", interval(time.Hour), func(context.Context) error {
		n := g.runs.Add(1)
		if g.inflight.Add(1) > 1 {
			g.overlap.Store(true)
		}

		defer g.inflight.Add(-1)

		g.started <- n

		if n == 1 {
			<-g.release
		}

		if n == 1 && g.panicFirst {
			panic("boom")
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return g
}

func (g *gated) runNow(t *testing.T) {
	t.Helper()

	if err := g.s.RunNow("a"); err != nil {
		t.Fatal(err)
	}
}

// firstRunning starts the job and returns once its first run is blocked.
func (g *gated) firstRunning(t *testing.T) {
	t.Helper()

	g.runNow(t)
	<-g.started
}

func TestJobCtxKeepsBaseValues(t *testing.T) {
	t.Parallel()

	type key struct{}

	base, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, "base"))
	cancel()

	s := New(base)
	got := make(chan error, 1)

	var value any

	if err := s.Add("a", interval(time.Hour), func(ctx context.Context) error {
		value = ctx.Value(key{})
		got <- ctx.Err()

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := s.RunNow("a"); err != nil {
		t.Fatal(err)
	}

	if err := <-got; err != nil || value != "base" {
		t.Errorf("a job's ctx: value %v, err %v; want the base's value and no cancel", value, err)
	}
}

func TestRunNowDuringRunReruns(t *testing.T) {
	t.Parallel()

	g := newGated(t, false)
	g.firstRunning(t)

	for range 3 {
		g.runNow(t)
	}

	close(g.release)
	g.s.running.Wait()

	if g.runs.Load() != 2 || g.overlap.Load() {
		t.Errorf("runs %d, overlap %v; want 2 runs one after the other", g.runs.Load(), g.overlap.Load())
	}
}

func TestRunNowAfterRunNoRerun(t *testing.T) {
	t.Parallel()

	g := newGated(t, false)
	close(g.release)
	g.runNow(t)
	g.s.running.Wait()

	g.s.mu.Lock()
	defer g.s.mu.Unlock()

	if j := g.s.jobs[0]; g.runs.Load() != 1 || j.busy || j.pending {
		t.Errorf("runs %d, busy %v, pending %v", g.runs.Load(), j.busy, j.pending)
	}
}

func TestTickOverlappingRunDropped(t *testing.T) {
	t.Parallel()

	g := newGated(t, false)
	g.firstRunning(t)

	g.s.jobs[0].next = now() - int64(time.Second)
	g.s.fire()

	close(g.release)
	g.s.running.Wait()

	if g.runs.Load() != 1 {
		t.Errorf("runs %d, want the overlapping tick dropped", g.runs.Load())
	}
}

func TestStopDuringRunNoRerun(t *testing.T) {
	t.Parallel()

	g := newGated(t, false)
	g.firstRunning(t)
	g.runNow(t)

	stopped := make(chan error, 1)

	go func() { stopped <- g.s.Stop(t.Context()) }()

	<-g.s.ctx.Done()
	close(g.release)

	if err := <-stopped; err != nil {
		t.Fatal(err)
	}

	if g.runs.Load() != 1 {
		t.Errorf("runs %d, want no rerun after stop", g.runs.Load())
	}
}

func TestRerunAfterPanic(t *testing.T) {
	t.Parallel()

	g := newGated(t, true)
	g.firstRunning(t)
	g.runNow(t)

	close(g.release)
	g.s.running.Wait()

	if g.runs.Load() != 2 {
		t.Errorf("runs %d, want the pending rerun after a panic", g.runs.Load())
	}
}

// batch adds jobs ids whose runs send their id to started, then block until release yields.
type batch struct {
	s        *Scheduler
	started  chan string
	release  chan struct{}
	inflight atomic.Int32
	most     atomic.Int32
}

func newBatch(t *testing.T, ids ...string) *batch {
	t.Helper()

	b := &batch{s: New(t.Context()), started: make(chan string, len(ids)), release: make(chan struct{})}

	for _, id := range ids {
		if err := b.s.Add(id, interval(time.Hour), func(context.Context) error {
			n := b.inflight.Add(1)
			defer b.inflight.Add(-1)

			for m := b.most.Load(); n > m; m = b.most.Load() {
				if b.most.CompareAndSwap(m, n) {
					break
				}
			}

			b.started <- id

			<-b.release

			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	return b
}

func (b *batch) next(t *testing.T) string {
	t.Helper()

	select {
	case id := <-b.started:
		return id
	case <-time.After(5 * time.Second):
		t.Fatal("no run started")

		return ""
	}
}

func (b *batch) none(t *testing.T, d time.Duration) {
	t.Helper()

	select {
	case id := <-b.started:
		t.Fatalf("%s started", id)
	case <-time.After(d):
	}
}

func TestRunEachOrderAndGap(t *testing.T) {
	t.Parallel()

	const gap = 80 * time.Millisecond

	b := newBatch(t, "a", "b", "c")
	close(b.release)

	if err := b.s.RunEach([]string{"c", "a", "b"}, gap, 0); err != nil {
		t.Fatal(err)
	}

	var last time.Time

	for i, want := range []string{"c", "a", "b"} {
		if got := b.next(t); got != want {
			t.Fatalf("start %d is %s, want %s", i, got, want)
		}

		at := time.Now()
		if i > 0 && at.Sub(last) < gap*3/4 {
			t.Errorf("%s started %v after the previous, want %v", want, at.Sub(last), gap)
		}

		last = at
	}

	b.s.running.Wait()
}

func TestRunEachLimit(t *testing.T) {
	t.Parallel()

	b := newBatch(t, "a", "b", "c", "d")

	if err := b.s.RunEach([]string{"a", "b", "c", "d"}, 0, 2); err != nil {
		t.Fatal(err)
	}

	b.next(t)
	b.next(t)
	b.none(t, 50*time.Millisecond)

	b.release <- struct{}{}

	if got := b.next(t); got != "c" {
		t.Errorf("after one ended %s started, want c", got)
	}

	close(b.release)
	b.next(t)
	b.s.running.Wait()

	if got := b.most.Load(); got > 2 {
		t.Errorf("%d ran at once, want at most 2", got)
	}
}

func TestRunEachUnknownAndStopped(t *testing.T) {
	t.Parallel()

	b := newBatch(t, "a")

	if err := b.s.RunEach([]string{"a", "x"}, 0, 0); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown: %v", err)
	}

	b.none(t, 50*time.Millisecond)

	if err := b.s.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := b.s.RunEach([]string{"a"}, 0, 0); !errors.Is(err, ErrStopped) {
		t.Errorf("after stop: %v", err)
	}
}

func TestRunEachStopDropsRest(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		gap   time.Duration
		limit int
	}{"gap": {time.Hour, 0}, "limit": {0, 1}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b := newBatch(t, "a", "b", "c")

			if err := b.s.RunEach([]string{"a", "b", "c"}, tc.gap, tc.limit); err != nil {
				t.Fatal(err)
			}

			b.next(t)

			stopped := make(chan error, 1)

			go func() { stopped <- b.s.Stop(t.Context()) }()

			select {
			case err := <-stopped:
				t.Fatalf("Stop returned while a ran: %v", err)
			case <-time.After(50 * time.Millisecond):
			}

			close(b.release)

			select {
			case err := <-stopped:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Stop did not return once a ended")
			}

			if len(b.started) != 0 {
				t.Errorf("%s started after Stop", <-b.started)
			}
		})
	}
}

func TestRunEachBusyJob(t *testing.T) {
	t.Parallel()

	g := newGated(t, false)
	g.firstRunning(t)

	if err := g.s.RunEach([]string{"a"}, 0, 3); err != nil {
		t.Fatal(err)
	}

	for pending := false; !pending; {
		g.s.mu.Lock()
		pending = g.s.jobs[0].pending
		g.s.mu.Unlock()
	}

	close(g.release)
	g.s.running.Wait()

	if g.runs.Load() != 2 || g.overlap.Load() {
		t.Errorf("runs %d, overlap %v, want one pending rerun", g.runs.Load(), g.overlap.Load())
	}
}

func TestStoppedRejectsRunNowAndAdd(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	_ = s.Add("a", interval(time.Hour), func(context.Context) error { return nil })
	_ = s.Stop(t.Context())

	if err := s.RunNow("a"); !errors.Is(err, ErrStopped) {
		t.Errorf("after stop: %v", err)
	}

	if err := s.Add("b", interval(time.Hour), func(context.Context) error { return nil }); !errors.Is(err, ErrStopped) {
		t.Errorf("add after stop: %v", err)
	}
}

func TestRunNowUnknownAndDuplicate(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	if err := s.RunNow("a"); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown: %v", err)
	}

	if err := s.Reset("a"); !errors.Is(err, ErrUnknown) {
		t.Errorf("reset unknown: %v", err)
	}

	run := func(context.Context) error { return nil }
	if err := s.Add("a", interval(time.Hour), run); err != nil {
		t.Fatal(err)
	}

	if err := s.Add("a", interval(time.Hour), run); !errors.Is(err, ErrDuplicate) {
		t.Errorf("duplicate: %v", err)
	}
}

func TestIntervalRuns(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	ran := make(chan struct{}, 10)

	if err := s.Add("a", interval(10*time.Millisecond), func(context.Context) error {
		ran <- struct{}{}

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	s.Start()
	defer func() { _ = s.Stop(t.Context()) }()

	for range 2 {
		select {
		case <-ran:
		case <-time.After(time.Second):
			t.Fatal("interval job did not run")
		}
	}
}

func TestStopCancelsAndWaits(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	started, finished := make(chan struct{}), make(chan struct{})

	_ = s.Add("a", interval(time.Hour), func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		close(finished)

		return nil
	})
	_ = s.RunNow("a")

	<-started

	if err := s.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	select {
	case <-finished:
	default:
		t.Error("stop returned before the run ended")
	}
}

func TestStopTimesOut(t *testing.T) {
	t.Parallel()

	s := New(t.Context())

	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)

	_ = s.Add("a", interval(time.Hour), func(context.Context) error {
		close(started)
		<-release

		return nil
	})
	_ = s.RunNow("a")

	<-started

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	if err := s.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

func TestPanicFreesJob(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	ran := make(chan struct{}, 2)

	_ = s.Add("a", interval(time.Hour), func(context.Context) error { ran <- struct{}{}; panic("boom") })
	_ = s.RunNow("a")
	s.running.Wait()
	<-ran

	_ = s.RunNow("a")

	select {
	case <-ran:
	case <-time.After(time.Second):
		t.Error("a panicked job stayed busy")
	}

	_ = s.Stop(t.Context())
}

func TestFireSkipsStale(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	ran := make(chan struct{}, 1)

	_ = s.Add("a", interval(time.Minute), func(context.Context) error {
		ran <- struct{}{}

		return nil
	})

	t0 := now()
	s.jobs[0].next = t0 - int64(time.Hour)
	s.fire()
	s.running.Wait()

	if len(ran) != 0 {
		t.Error("a stale tick ran")
	}

	if next := s.jobs[0].next; next < t0+int64(time.Minute) {
		t.Errorf("stale tick not re-anchored at now: %d", next-t0)
	}

	if got := s.Skipped("a").UnixNano(); got != s.jobs[0].next {
		t.Errorf("skipped %d, want the re-anchored next %d", got, s.jobs[0].next)
	}

	_ = s.Reset("a")

	if got := s.Skipped("a"); !got.IsZero() {
		t.Errorf("skipped %v after a reset, want zero", got)
	}
}

func TestSetStaleKeepsLateTick(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	s.SetStale(2 * time.Hour)

	ran := make(chan struct{}, 1)

	_ = s.Add("a", interval(time.Minute), func(context.Context) error {
		ran <- struct{}{}

		return nil
	})

	s.jobs[0].next = now() - int64(time.Hour)
	s.fire()
	s.running.Wait()

	if len(ran) != 1 {
		t.Error("a tick inside the set stale span did not run")
	}
}

func TestFireCatchUpRunsStale(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	ran := make(chan struct{}, 2)

	_ = s.Add("a", interval(time.Minute), func(context.Context) error {
		ran <- struct{}{}

		return nil
	})

	if err := s.CatchUp("a"); err != nil {
		t.Fatal(err)
	}

	if err := s.CatchUp("none"); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown job: %v", err)
	}

	t0 := now()
	s.jobs[0].next = t0 - int64(time.Hour)
	s.fire()
	s.running.Wait()

	if len(ran) != 1 {
		t.Errorf("a stale catch-up tick ran %d times", len(ran))
	}

	if next := s.jobs[0].next; next < t0+int64(time.Minute) {
		t.Errorf("stale tick not re-anchored at now: %d", next-t0)
	}
}

func TestHoldStartsNoneAndKeepsRunning(t *testing.T) {
	t.Parallel()

	g := newGated(t, false)
	g.firstRunning(t)

	g.s.Hold()

	if busy := g.s.Busy(); len(busy) != 1 || busy[0] != "a" {
		t.Fatalf("busy %v, want a", busy)
	}

	g.runNow(t)

	g.s.jobs[0].next = now() - int64(time.Second)
	g.s.fire()

	close(g.release)
	g.s.running.Wait()

	if g.runs.Load() != 1 || len(g.s.Busy()) != 0 {
		t.Errorf("runs %d, busy %v: a hold must start no run and leave the running one alone", g.runs.Load(), g.s.Busy())
	}

	g.runNow(t)
	g.s.running.Wait()

	if g.runs.Load() != 1 {
		t.Errorf("runs %d after RunNow in a hold", g.runs.Load())
	}
}

func TestRunThroughPassesHold(t *testing.T) {
	t.Parallel()

	through := func(g *gated) {
		t.Helper()

		if err := g.s.RunThrough("a"); err != nil {
			t.Fatal(err)
		}
	}

	g := newGated(t, false)
	g.firstRunning(t)
	// A rerun queued before the hold.
	g.runNow(t)
	g.s.Hold()
	through(g)

	if got := g.s.Through(); len(got) != 1 || got[0] != "a" {
		t.Fatalf("through %v, want a", got)
	}

	close(g.release)
	g.s.running.Wait()

	if g.runs.Load() != 2 || len(g.s.Through()) != 0 {
		t.Fatalf("runs %d, through %v: want one rerun under the hold", g.runs.Load(), g.s.Through())
	}

	through(g)
	g.s.running.Wait()
	g.runNow(t)
	g.s.jobs[0].next = now() - int64(time.Second)
	g.s.fire()
	g.s.running.Wait()

	if g.runs.Load() != 3 {
		t.Errorf("runs %d: want the idle start only, RunNow and ticks held", g.runs.Load())
	}
}

func TestReleaseResumesTheSchedule(t *testing.T) {
	t.Parallel()

	g := newGated(t, false)
	close(g.release)

	g.s.Hold()
	g.runNow(t)
	g.s.Release()
	g.runNow(t)
	<-g.started
	g.s.running.Wait()

	g.s.jobs[0].next = now() - int64(time.Second)
	g.s.fire()
	<-g.started
	g.s.running.Wait()

	if g.runs.Load() != 2 {
		t.Errorf("runs %d, want the RunNow and the tick after Release", g.runs.Load())
	}
}

func TestHoldState(t *testing.T) {
	t.Parallel()

	s := New(t.Context())

	s.Release()

	if held, released := s.HoldState(); held || !released.IsZero() {
		t.Fatalf("a release without a hold: held %v, released %v", held, released)
	}

	s.Hold()

	if held, released := s.HoldState(); !held || !released.IsZero() {
		t.Fatalf("in a hold: held %v, released %v", held, released)
	}

	before := time.Now()

	s.Release()

	held, released := s.HoldState()
	if held || released.Before(before) || released.After(time.Now()) {
		t.Fatalf("after the release: held %v, released %v", held, released)
	}

	s.Release()

	if _, again := s.HoldState(); !again.Equal(released) {
		t.Errorf("a release without a hold moved the time from %v to %v", released, again)
	}
}

func TestFireRunsDueAndReset(t *testing.T) {
	t.Parallel()

	s := New(t.Context())
	ran := make(chan struct{}, 1)

	_ = s.Add("a", interval(time.Minute), func(context.Context) error {
		ran <- struct{}{}

		return nil
	})

	due := now() - int64(time.Second)
	s.jobs[0].next = due
	s.fire()
	s.running.Wait()

	if len(ran) != 1 {
		t.Fatal("a due tick did not run")
	}

	if got := s.jobs[0].next; got != due+int64(time.Minute) {
		t.Errorf("next %d, want the previous tick plus the interval", got-due)
	}

	t0 := now()
	_ = s.Reset("a")

	if got := s.jobs[0].next; got < t0+int64(time.Minute) {
		t.Errorf("reset next %d", got-t0)
	}
}

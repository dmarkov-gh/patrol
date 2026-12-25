// Package scheduler runs jobs at intervals, each at most once at a time.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"patrol/internal/supervise"
)

// defaultStale is the staleAfter of a scheduler that SetStale never set.
const defaultStale = 30 * time.Second

var (
	ErrStopped   = errors.New("scheduler stopped")
	ErrDuplicate = errors.New("job already added")
	ErrUnknown   = errors.New("no such job")
)

type (
	Scheduler struct {
		mu   sync.Mutex
		jobs []*job
		wake chan struct{}
		// ctx is every run's context; Stop cancels it.
		ctx     context.Context //nolint:containedctx // the scheduler's lifetime
		cancel  context.CancelFunc
		running supervise.Node
		start   sync.Once
		// held starts no run; guarded by mu.
		held bool
		// released is when the last hold ended; guarded by mu.
		released time.Time
		// staleAfter is how late a tick may fire, as after a sleep, and still run; a later one is skipped.
		staleAfter time.Duration
		// idle wakes RunEach when a run ends or Stop comes; L is &mu.
		idle *sync.Cond
	}

	job struct {
		id    string
		every func() time.Duration
		run   func(context.Context) error
		// next is wall-clock Unix nanoseconds, so a sleep counts towards staleAfter.
		next int64
		// busy and pending are guarded by Scheduler.mu: a run is going, and a RunNow came during it.
		busy, pending bool
		// through has the current or pending run pass a hold; guarded by Scheduler.mu.
		through bool
		// catchUp has a stale tick run once instead of being skipped.
		catchUp bool
		// skipped is the next tick set when the last stale one was dropped; guarded by Scheduler.mu.
		skipped int64
	}
)

// now reads the wall clock: a time.Time comparison would use the monotonic one.
func now() int64 { return time.Now().UnixNano() }

// New is a Scheduler whose runs get the values of base, and not its cancel.
func New(base context.Context) *Scheduler {
	ctx, cancel := context.WithCancel(context.WithoutCancel(base))

	s := &Scheduler{wake: make(chan struct{}, 1), ctx: ctx, cancel: cancel, staleAfter: defaultStale}
	s.idle = sync.NewCond(&s.mu)

	return s
}

// SetStale sets how late a tick may fire and still run; call it before Start.
func (s *Scheduler) SetStale(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.staleAfter = d
}

// Add schedules run every every() from now; every is read again at each scheduling.
func (s *Scheduler) Add(id string, every func() time.Duration, run func(context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ctx.Err() != nil {
		return fmt.Errorf("add %s: %w", id, ErrStopped)
	}

	if s.find(id) != nil {
		return fmt.Errorf("add %s: %w", id, ErrDuplicate)
	}

	s.jobs = append(s.jobs, &job{id: id, every: every, run: run, next: now() + int64(every())})
	s.notify()

	return nil
}

// Reset moves the job's next run to one interval from now.
func (s *Scheduler) Reset(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	j := s.find(id)
	if j == nil {
		return fmt.Errorf("reset %s: %w", id, ErrUnknown)
	}

	j.next = now() + int64(j.every())
	j.skipped = 0

	s.notify()

	return nil
}

// CatchUp has a tick of the job that comes later than staleAfter, as after a sleep, run once instead of being skipped.
func (s *Scheduler) CatchUp(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	j := s.find(id)
	if j == nil {
		return fmt.Errorf("catch up %s: %w", id, ErrUnknown)
	}

	j.catchUp = true

	return nil
}

// RunNow starts the job without moving its next run; requests during a run make one more run right after it.
func (s *Scheduler) RunNow(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	j, err := s.runnable(id)
	if err != nil {
		return err
	}

	s.execute(j, true)

	return nil
}

// RunThrough is RunNow that also starts, or reruns, the job under a hold.
func (s *Scheduler) RunThrough(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	j, err := s.runnable(id)
	if err != nil {
		return err
	}

	j.through = true
	s.launch(j, true)

	return nil
}

// Through lists the busy jobs whose run passes a hold.
func (s *Scheduler) Through() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	var ids []string

	for _, j := range s.jobs {
		if j.busy && j.through {
			ids = append(ids, j.id)
		}
	}

	return ids
}

// RunEach starts each job once as RunNow does, in order, each at least gap after the previous and never while limit
// of them run; limit below 1 caps nothing. An unknown id starts none; Stop drops the starts not yet made.
func (s *Scheduler) RunEach(ids []string, gap time.Duration, limit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ctx.Err() != nil {
		return fmt.Errorf("run each: %w", ErrStopped)
	}

	batch := make([]*job, 0, len(ids))

	for _, id := range ids {
		j := s.find(id)
		if j == nil {
			return fmt.Errorf("run %s: %w", id, ErrUnknown)
		}

		batch = append(batch, j)
	}

	s.running.Go("start each", supervise.Cut, func() { s.startEach(batch, gap, limit) })

	return nil
}

// busyOf counts the batch's jobs with a run going. Callers hold s.mu.
func busyOf(batch []*job) int {
	n := 0

	for _, j := range batch {
		if j.busy {
			n++
		}
	}

	return n
}

func (s *Scheduler) Start() {
	s.start.Do(func() { s.running.Child("loop").Go("scheduler", supervise.Loop, s.loop) })
}

// Hold starts no run but RunThrough's until Release, and cancels none.
func (s *Scheduler) Hold() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.held = true
}

// Release lets runs start again.
func (s *Scheduler) Release() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.held {
		s.released = time.Now()
	}

	s.held = false
}

// HoldState says whether a hold is on and when the last one ended, zero before the first.
func (s *Scheduler) HoldState() (held bool, released time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.held, s.released
}

// Next is when the job's next tick comes; false for an unknown job.
func (s *Scheduler) Next(id string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	j := s.find(id)
	if j == nil {
		return time.Time{}, false
	}

	return time.Unix(0, j.next), true
}

// Skipped is the next tick set when the job's last stale one was dropped; zero if none was or the job is unknown.
func (s *Scheduler) Skipped(id string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()

	j := s.find(id)
	if j == nil || j.skipped == 0 {
		return time.Time{}
	}

	return time.Unix(0, j.skipped)
}

// Busy lists the jobs with a run going.
func (s *Scheduler) Busy() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	var ids []string

	for _, j := range s.jobs {
		if j.busy {
			ids = append(ids, j.id)
		}
	}

	return ids
}

// Stop cancels the runs' context and waits for them until ctx ends.
func (s *Scheduler) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.cancel()
	s.idle.Broadcast()
	s.mu.Unlock()

	if err := s.running.WaitCtx(ctx); err != nil {
		return fmt.Errorf("scheduler: runs still going: %w", err)
	}

	return nil
}

// Supervisor is the node of the scheduler's runs.
func (s *Scheduler) Supervisor() *supervise.Node { return &s.running }

func (s *Scheduler) startEach(batch []*job, gap time.Duration, limit int) {
	var last time.Time

	for i, j := range batch {
		if i > 0 && !s.sleep(time.Until(last.Add(gap))) {
			return
		}

		s.mu.Lock()

		for s.ctx.Err() == nil && limit > 0 && busyOf(batch) >= limit {
			s.idle.Wait()
		}

		if s.ctx.Err() != nil {
			s.mu.Unlock()

			return
		}

		s.execute(j, true)
		s.mu.Unlock()

		last = time.Now()
	}
}

// runnable is the job RunNow and RunThrough start. Callers hold s.mu.
func (s *Scheduler) runnable(id string) (*job, error) {
	if s.ctx.Err() != nil {
		return nil, fmt.Errorf("run %s: %w", id, ErrStopped)
	}

	j := s.find(id)
	if j == nil {
		return nil, fmt.Errorf("run %s: %w", id, ErrUnknown)
	}

	return j, nil
}

// sleep waits d, false when Stop came first.
func (s *Scheduler) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-t.C:
		return true
	case <-s.ctx.Done():
		return false
	}
}

func (s *Scheduler) loop() {
	for s.ctx.Err() == nil {
		s.mu.Lock()
		wait, ok := s.untilNext()
		s.mu.Unlock()

		var (
			t    *time.Timer
			tick <-chan time.Time
		)

		if ok {
			t = time.NewTimer(wait)
			tick = t.C
		}

		select {
		case <-tick:
			s.fire()
		case <-s.wake:
		case <-s.ctx.Done():
		}

		if t != nil {
			t.Stop()
		}
	}
}

// untilNext is the wait for the earliest job, false without jobs. Callers hold s.mu.
func (s *Scheduler) untilNext() (time.Duration, bool) {
	if len(s.jobs) == 0 {
		return 0, false
	}

	next := s.jobs[0].next
	for _, j := range s.jobs[1:] {
		next = min(next, j.next)
	}

	return time.Duration(max(next-now(), 0)), true
}

// fire runs the due jobs; a stale one is skipped, unless it catches up, and re-anchored at now rather than replayed.
func (s *Scheduler) fire() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.ctx.Err() != nil {
		return
	}

	t := now()

	for _, j := range s.jobs {
		if j.next > t {
			continue
		}

		anchor := j.next
		stale := anchor < t-int64(s.staleAfter)

		if stale {
			anchor = t
		}

		if !stale || j.catchUp {
			s.execute(j, false)
		}

		j.next = anchor + int64(j.every())

		if stale && !j.catchUp {
			j.skipped = j.next
		}
	}
}

// execute runs j in a goroutine Stop waits for, or while j runs queues one rerun if asked. Callers hold s.mu.
func (s *Scheduler) execute(j *job, rerun bool) {
	if s.ctx.Err() != nil || s.held {
		return
	}

	s.launch(j, rerun)
}

// launch is execute past a hold. Callers hold s.mu.
func (s *Scheduler) launch(j *job, rerun bool) {
	if j.busy {
		j.pending = j.pending || rerun

		return
	}

	j.busy = true
	j.skipped = 0

	s.running.Go(j.id, supervise.Cut, func() {
		for {
			s.runOnce(j)

			s.mu.Lock()

			if j.pending && s.ctx.Err() == nil && (!s.held || j.through) {
				j.pending = false

				s.mu.Unlock()

				continue
			}

			j.busy = false
			j.pending = false
			j.through = false

			s.idle.Broadcast()
			s.mu.Unlock()

			return
		}
	})
}

// runOnce runs j once; a panic or an error is logged and ends only this run.
func (s *Scheduler) runOnce(j *job) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("scheduler: job panicked", "job", j.id, "panic", r)
		}
	}()

	if err := j.run(s.ctx); err != nil {
		slog.Error("scheduler: job failed", "job", j.id, "err", err)
	}
}

func (s *Scheduler) find(id string) *job {
	for _, j := range s.jobs {
		if j.id == id {
			return j
		}
	}

	return nil
}

// notify wakes the loop to re-read the earliest job; a pending wake already does.
func (s *Scheduler) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"patrol/internal/devkube"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// ErrHeld refuses a step an update's hold keeps from opening.
var ErrHeld = errors.New("an update holds patrol's own steps")

// CheckWaitDelay bounds the wait for the pipes of a check that exited or was killed.
const CheckWaitDelay = 3 * time.Second

// stopChecksWait bounds StopChecks' wait for the stopped commands, past their wait delays.
const stopChecksWait = max(CheckWaitDelay, proc.HeldWaitDelay) + 2*time.Second

var ErrStopping = errors.New("patrol is stopping its checks")

// checkStop is the check commands StopChecks kills.
type checkStop struct {
	mu      sync.Mutex
	stopped bool
	last    int
	running map[int]context.CancelCauseFunc
	wg      *sync.WaitGroup // of the commands since the last resume
}

// enter registers a command to run under cctx, which a stop cancels; done follows its return.
func (s *checkStop) enter(ctx context.Context) (cctx context.Context, done func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.stopped {
		return nil, nil, ErrStopping
	}

	if s.running == nil {
		s.running = map[int]context.CancelCauseFunc{}
	}

	if s.wg == nil {
		s.wg = new(sync.WaitGroup)
	}

	cctx, cancel := context.WithCancelCause(ctx)

	s.last++
	id, wg := s.last, s.wg
	s.running[id] = cancel

	wg.Add(1)

	return cctx, func() {
		s.mu.Lock()
		delete(s.running, id)
		s.mu.Unlock()

		cancel(nil)
		wg.Done()
	}, nil
}

// stop refuses new commands, cancels the running ones and returns their group, nil when none ran since the last resume.
func (s *checkStop) stop() *sync.WaitGroup {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stopped = true

	for _, cancel := range s.running {
		cancel(ErrStopping)
	}

	return s.wg
}

func (s *checkStop) resume() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stopped, s.wg = false, nil
}

func (s *checkStop) isStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.stopped
}

// cutKey is the ctx key of the flag a stop sets when it refuses or kills a check command run under the ctx.
type cutKey struct{}

func WithCut(ctx context.Context) (context.Context, *atomic.Bool) {
	flag := new(atomic.Bool)

	return context.WithValue(ctx, cutKey{}, flag), flag
}

func MarkCut(ctx context.Context) {
	if flag, ok := ctx.Value(cutKey{}).(*atomic.Bool); ok {
		flag.Store(true)
	}
}

// WasCut says a stop cut a check run under ctx, so what it returned is no verdict.
func WasCut(ctx context.Context) bool {
	flag, ok := ctx.Value(cutKey{}).(*atomic.Bool)

	return ok && flag.Load()
}

// Stoppable runs run under a ctx StopChecks cancels, and marks ctx cut when the stop refused or ended it.
func (r *Engine) Stoppable(ctx context.Context, run func(ctx context.Context) error) error {
	cctx, done, err := r.checks.enter(ctx)
	if err != nil {
		MarkCut(ctx)

		return err
	}
	defer done()

	err = run(cctx)
	if err != nil && errors.Is(context.Cause(cctx), ErrStopping) {
		MarkCut(ctx)
	}

	return err
}

// cutEnd is the end a resume gives a step StopChecks cut.
func cutEnd(name string, minutes int) tracker.End {
	return tracker.End{Result: tracker.ResLost, Minutes: minutes,
		Output: tracker.Output{Report: "patrol stopped during the " + name}}
}

// StopChecks ends every running check, make, node modules install and devkube down with its process group, waits a
// bounded time and refuses new ones until resume. A step it cuts stays open, for the next start to mark lost.
func (r *Engine) StopChecks(ctx context.Context) (resume func()) {
	if wg := r.checks.stop(); wg != nil {
		done := make(chan struct{})

		go func() {
			wg.Wait()
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(stopChecksWait):
		}
	}

	return func() { r.ResumeChecks(ctx) }
}

// ResumeChecks ends the cut steps lost, as settle skips patrol's own steps.
func (r *Engine) ResumeChecks(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)

	r.mu.Lock()
	r.checks.resume()

	cut, err := r.t.TakeCutSteps(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "steward: cut steps: %v", err)
	}

	for k := range cut {
		c := &cut[k]
		delete(r.inflight, c.Item)

		end := cutEnd(c.Name, c.Minutes)
		if _, err := r.t.EndStep(ctx, c.Step, &end); err != nil {
			r.Problem(ctx, c.Item, c.Name+": "+err.Error())
		}
	}

	for k := range r.cutDowns {
		r.Parts().DropDown(&r.cutDowns[k])
	}

	r.cutDowns = nil

	r.mu.Unlock()

	r.Wake()
}

// KeepCut makes the end of a cut step lost; true keeps the step open, as the checks are still stopped. Under mu.
func (r *Engine) KeepCut(ctx context.Context, cut *atomic.Bool, item, step int64, name string, end *tracker.End) bool {
	if !cut.Load() {
		return false
	}

	*end = cutEnd(name, end.Minutes)

	if !r.checks.isStopped() {
		return false
	}

	c := tracker.CutStep{Item: item, Step: step, Name: name, Minutes: end.Minutes}
	if err := r.t.AddCutStep(context.WithoutCancel(ctx), c); err != nil {
		r.Errorf(ctx, "runner-tick", err, "steward: #%d cut step %d: %v", item, step, err)

		return false
	}

	return true
}

// Hold keeps flyFor from opening a make or checks step, and a take, land, land batch or prepAway flight from starting,
// until Release; a Tick running now finishes first.
func (r *Engine) Hold() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.holding = true
}

func (r *Engine) Release() {
	r.mu.Lock()
	r.holding = false
	r.mu.Unlock()

	r.Wake()
}

func (r *Engine) Holding() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.holding
}

// QuietUnless holds every tick from opening a step until Unquiet, only while no step is open and busy says no other
// work of patrol runs.
func (r *Engine) QuietUnless(ctx context.Context, busy func() bool) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return false, err
	}

	if len(open) > 0 || busy() {
		return false, nil
	}

	r.quiet = true

	return true, nil
}

// Quieted says a cache clean holds the ticks; under mu.
func (r *Engine) Quieted() bool { return r.quiet }

func (r *Engine) Unquiet() {
	r.mu.Lock()
	r.quiet = false
	r.mu.Unlock()

	r.Wake()
}

// OwnOpen names the open steps and flights patrol runs inside its own process, as `#ID step`.
func (r *Engine) OwnOpen(ctx context.Context) ([]string, error) {
	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return nil, err
	}

	var names []string

	for k := range open {
		if s := &open[k]; OwnStep(s) || FlightStep(s.Step) {
			names = append(names, fmt.Sprintf("#%d %s", s.Item, s.Step))
		}
	}

	return names, nil
}

// OwnStep is a step patrol runs inside its own process, which a restart cuts and which reruns.
func OwnStep(s *tracker.Step) bool {
	return s.Step == tracker.StepMake ||
		s.Role == tracker.RolePatrol && (s.Step == tracker.StepChecks || s.Step == tracker.StepCode)
}

// HeldOK drops ErrHeld: the step opens on a tick after the hold ends.
func HeldOK(err error) error {
	if errors.Is(err, ErrHeld) {
		return nil
	}

	return err
}

// FlightStep says step is a ship or post patrol flies itself.
func FlightStep(step string) bool { return step == tracker.StepShip || step == tracker.StepPost }

// HeldStep says the hold keeps step from opening; under mu.
func (r *Engine) HeldStep(step string) bool {
	return r.FlightsHeld() && (step == tracker.StepMake || step == tracker.StepChecks || FlightStep(step))
}

// FlightsHeld says the hold keeps the take, land, land batch and prepAway flights from starting; under mu.
func (r *Engine) FlightsHeld() bool { return r.holding }

// ChecksStopped says a stop of the checks holds.
func (r *Engine) ChecksStopped() bool { return r.checks.isStopped() }

// EnterCheck registers a check command to run under cctx, which StopChecks cancels; done follows its return.
func (r *Engine) EnterCheck(ctx context.Context) (cctx context.Context, done func(), err error) {
	return r.checks.enter(ctx)
}

// CutDown keeps the lease of a down StopChecks cut for the resume; under mu.
func (r *Engine) CutDown(l *devkube.Lease) { r.cutDowns = append(r.cutDowns, *l) }

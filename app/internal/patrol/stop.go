package patrol

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/session"
	"patrol/internal/supervise"
)

// beginStop has every task and review save and end in the background, or end at once when forced; patrol exits after.
func (p *Patrol) beginStop(ctx context.Context, force bool) {
	if p.stopping.Swap(true) {
		return
	}

	p.board.Update(func(n *dashboard.Board) { n.Stop = &dashboard.StopState{Since: time.Now().Unix()} })

	stop := p.windDown
	if force {
		stop = p.fastStop
	}

	p.sup.Go("stop", supervise.Cut, func() { p.halted <- recovering(func() error { return stop(ctx) }) })
}

// stopSteps stops the running steward flow steps; a headless step takes no save message, and a restart reruns it.
func (p *Patrol) stopSteps(ctx context.Context) error {
	steps, err := p.sessions.List(ctx, `kind = ? AND state = ?`, session.KindStep, session.StateRunning)
	if err != nil {
		return err
	}

	var errs []error

	for i := range steps {
		errs = append(errs, p.sessions.Stop(ctx, steps[i].Name))
	}

	return errors.Join(errs...)
}

func (p *Patrol) windDown(ctx context.Context) error {
	serr := p.stopSteps(ctx)

	list, err := p.stoppable(ctx)
	if err != nil {
		return errors.Join(serr, err)
	}

	names := make([]string, len(list))
	for i := range list {
		s := &list[i]

		names[i] = s.Name
	}

	p.board.Sayf("stopping %d sessions; `stop force` ends the ones still saving", len(names))

	err = p.sessions.Wind(ctx, names, p.ended(ctx))
	if err == nil {
		p.board.Sayf("stopped")
	}

	return errors.Join(serr, err)
}

// stoppable are what a patrol stop ends; chats, shells and rollout checks keep running.
func (p *Patrol) stoppable(ctx context.Context) ([]session.Session, error) {
	return p.sessions.List(ctx, `kind = ? AND state = ?`, session.KindPlanner, session.StateRunning)
}

func (p *Patrol) ended(ctx context.Context) func(session.Session, bool) {
	log := p.tasks.Ended(ctx)

	return func(s session.Session, midTurn bool) {
		p.board.Sayf("  %s ended", s.Name)
		log(s, midTurn)
	}
}

// forceStop has the running stops end every session they hold now.
func (p *Patrol) forceStop(ctx context.Context) error {
	list, err := p.sessions.List(ctx, `wind != ''`)
	if err != nil {
		return err
	}

	names := make([]string, len(list))
	for i := range list {
		s := &list[i]

		names[i] = s.Name
	}

	_, err = p.sessions.Force(ctx, names)

	return err
}

// fastStop ends every stoppable session at once, for a hang-up that leaves no time to wait.
func (p *Patrol) fastStop(ctx context.Context) error {
	serr := p.stopSteps(ctx)

	list, err := p.stoppable(ctx)
	if err != nil {
		return errors.Join(serr, err)
	}

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs = []error{serr}
	)

	log := p.ended(ctx)

	for i := range list {
		s := &list[i]

		if !s.Alive() {
			continue
		}

		wg.Go(func() {
			err := p.sessions.Stop(ctx, s.Name)
			if err == nil {
				log(*s, s.Busy())
			}

			mu.Lock()

			errs = append(errs, err)
			mu.Unlock()
		})
	}

	wg.Wait()

	return errors.Join(errs...)
}

// resumeStops picks up the stops a reload cut: one per task that still holds a session.
func (p *Patrol) resumeStops(ctx context.Context) error {
	held, err := p.sessions.Held(ctx)
	if err != nil {
		return err
	}

	for _, key := range resumed(held) {
		p.resume(ctx, dispatch.CmdStop, key, dispatch.JobSessionUpkeep, func() error { return p.tasks.Stop(ctx, key) })
	}

	return nil
}

// resume runs one cut stop directly, so no command gate refuses it.
func (p *Patrol) resume(ctx context.Context, cmd, target, src string, stop func() error) {
	p.board.Sayf("resuming %s %s", cmd, target)
	p.board.Action(target, cmd, dashboard.ActionRunning, nil)
	p.inflight.Go(cmd+" "+target, supervise.Drain, func() {
		p.guard(ctx, cmd, func() {
			err := stop()
			if err != nil {
				p.board.Sayf("%s %s: %v", cmd, target, err)
				p.board.Action(target, cmd, dashboard.ActionFailed, err)
			} else {
				p.board.Action(target, cmd, dashboard.ActionDone, nil)
			}

			_ = p.after(nil, src)
		})
	})
}

// resumed is the tasks whose held sessions a stop continues.
func resumed(held []session.Session) []string {
	var keys []string

	for i := range held {
		if s := &held[i]; s.Task != "" && !slices.Contains(keys, s.Task) {
			keys = append(keys, s.Task)
		}
	}

	return keys
}

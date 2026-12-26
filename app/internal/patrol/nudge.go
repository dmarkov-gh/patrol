package patrol

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"patrol/internal/bus"
	"patrol/internal/cmux"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

const nudgeText = "patrol: messages sent to you waited in the queue; they are delivered now, act on them."

// queuedFor reports whether m waits for s: its tab when both name one, else its workspace.
func queuedFor(m *cmux.QueuedMessage, s *session.Session) bool {
	if m.Surface != "" && s.Surface != "" {
		return m.Surface == s.Surface
	}

	return m.Workspace == s.Workspace
}

// redeliver is one pass over the session channel's open messages: nudges idle sessions, queues a gone session's
// messages again and starts a planner for what `reopen` keeps. A message out of attempts waits for the bus job to fail it.
func (p *Patrol) redeliver(ctx context.Context) error {
	if p.stopping.Load() {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.cfg.CallTimeout)
	defer cancel()

	now, ierr := p.interrupted(ctx)

	open, err := p.sessions.Open(ctx)
	if err != nil {
		return errors.Join(ierr, err)
	}

	var names []string

	byName := map[string][]session.Event{}

	for i := range open {
		e := &open[i]

		if _, ok := byName[e.Target]; !ok {
			names = append(names, e.Target)
		}

		byName[e.Target] = append(byName[e.Target], *e)
	}

	errs := []error{ierr}
	for _, name := range names {
		errs = append(errs, p.redeliverTo(ctx, name, byName[name], now[name]))
	}

	return errors.Join(errs...)
}

// interrupted closes, for patrol, the turns an Esc ended without a Stop hook, and names the sessions whose messages
// are due now: a message listed queued in cmux, or a stop, waits for a prompt that no hook will bring.
func (p *Patrol) interrupted(ctx context.Context) (map[string]bool, error) {
	list, err := p.sessions.Interrupted(ctx)
	if err != nil || len(list) == 0 {
		return nil, err
	}

	queued, qerr := cmux.Queued(ctx)
	errs := []error{qerr}
	now := map[string]bool{}

	for i := range list {
		s := &list[i]

		p.board.Sayf("  %s: turn interrupted, no Stop hook", s.Name)

		if s.Wind == "" && !slices.ContainsFunc(queued, func(m cmux.QueuedMessage) bool { return queuedFor(&m, s) }) {
			continue
		}

		if s.Wind != "" {
			errs = append(errs, p.windMessage(ctx, s))
		}

		now[s.Name] = true
	}

	return now, errors.Join(errs...)
}

// windMessage gives a stopping session without a delivered message one, so the nudge has something to redeliver.
func (p *Patrol) windMessage(ctx context.Context, s *session.Session) error {
	open, err := p.sessions.Open(ctx)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(open, func(e session.Event) bool { return e.Target == s.Name && e.Transport == bus.TransportDelivered }) {
		p.sessions.Sent(ctx, s.Name, patrolName, nudgeText)
	}

	return nil
}

// redeliverTo handles one recipient's open messages; now makes them due whatever their timeout.
func (p *Patrol) redeliverTo(ctx context.Context, name string, rows []session.Event, now bool) error {
	s, err := p.sessions.Get(ctx, name)
	if err != nil || s == nil {
		return err
	}

	// A nudge or reopen counts an attempt, which a session refused by its limit cannot use.
	if _, rejected := p.limitRejected(ctx, p.sessions.ProfileOf(ctx, name)); rejected {
		return nil
	}

	switch {
	case s.State != session.StateRunning:
		return p.reopen(ctx, s, rows)
	case s.Workspace == "" || !p.idle(s):
		return nil
	}

	return p.nudge(ctx, s, rows, now)
}

// reopen queues a gone session's rows under the attempt limit again, starts a planner for notes, hand-offs and,
// while its task has an open part, messages of the foreman and another task's sessions.
func (p *Patrol) reopen(ctx context.Context, s *session.Session, rows []session.Event) error {
	if slices.ContainsFunc(rows, func(e session.Event) bool { return e.Transport == bus.TransportDelivered }) {
		if err := p.sessions.Reopen(ctx, s.Name, p.cfg.DeliveryAttempts); err != nil {
			return err
		}
	}

	if s.Kind != session.KindPlanner || p.tasks == nil || !p.ready(p.manifest.OfItem(tracker.KindPart)) {
		return nil
	}

	pending, err := p.sessions.Pending(ctx, s.Name)
	if err != nil {
		return err
	}

	chat := session.TaskChatName(s.Name)

	var notes []session.Event

	for i := range pending {
		call := pending[i].Sender == userName || pending[i].Sender == chat
		if !call {
			if call, err = p.forOpenPart(ctx, s, pending[i].Sender); err != nil {
				return err
			}
		}

		if call {
			notes = append(notes, pending[i])
		}
	}

	if len(notes) > 0 {
		p.callOne(ctx, s.Name, notes)
	}

	return nil
}

// forOpenPart reports whether sender is the foreman or a session of another task while s's task has an open part.
func (p *Patrol) forOpenPart(ctx context.Context, s *session.Session, sender string) (bool, error) {
	if sender != tracker.RoleForeman {
		from, err := p.sessions.Get(ctx, sender)
		if err != nil || from == nil || from.Task == "" || from.Task == s.Task {
			return false, err
		}
	}

	parts, err := p.tracker.Parts(ctx, s.Task)

	return slices.ContainsFunc(parts, func(i tracker.Item) bool { return i.Open() }), err
}

// idle: a hook ended the last turn, or busy_at came from a cmux record, which the next hook overwrites.
func (p *Patrol) idle(s *session.Session) bool {
	p.queuedMu.Lock()
	defer p.queuedMu.Unlock()

	at, ok := p.inferred[s.Name]
	if ok && at != s.BusyAt {
		delete(p.inferred, s.Name)

		ok = false
	}

	return s.BusyAt < s.IdleAt || ok
}

// markInferred records that a cmux record, not a hook, gave the session's busy_at.
func (p *Patrol) markInferred(name string, at int64) {
	p.queuedMu.Lock()
	defer p.queuedMu.Unlock()

	if p.inferred == nil {
		p.inferred = map[string]int64{}
	}

	p.inferred[name] = at
}

// nudge types nudgeText once into the idle session s and counts an attempt on each delivered message past its
// timeout; a message out of attempts is left to the bus job.
func (p *Patrol) nudge(ctx context.Context, s *session.Session, rows []session.Event, now bool) error {
	var ids []int64

	for i := range rows {
		e := &rows[i]

		if e.Transport != bus.TransportDelivered || !now && !p.overdue(e) {
			continue
		}

		if e.Attempts < p.cfg.DeliveryAttempts {
			ids = append(ids, e.ID)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	terr := cmux.Type(ctx, s.Workspace, s.Surface, nudgeText)
	aerr := p.sessions.Attempted(ctx, ids, time.Now().Add(p.cfg.QueuedGrace).Unix())

	if err := errors.Join(terr, aerr); err != nil {
		return err
	}

	p.board.Sayf("  → %s: nudged", s.Name)
	p.journal(ctx, kindSession, s.Task, fmt.Sprintf("nudged %s: %d message(s) not read", s.Name, len(ids)))

	return nil
}

// overdue: the message's timeout has passed, QueuedGrace after its hand-over when it has none.
func (p *Patrol) overdue(e *session.Event) bool {
	due := e.TimeoutAt
	if due == 0 {
		due = e.Delivered + int64(p.cfg.QueuedGrace/time.Second)
	}

	return time.Now().Unix() >= due
}

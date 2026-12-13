package patrol

import (
	"context"
	"errors"
	"time"

	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// callOne starts key's on-call run for the messages in rows past their timeout, counting an attempt on each, and says
// whether it started; a message out of attempts raises an alert. A planner not ended, a stopped task, an open chat or
// tasks not ready holds.
func (p *Patrol) callOne(ctx context.Context, key string, rows []session.Event) bool {
	if p.plannerHeld(ctx, key) {
		return false
	}

	ids := p.callDue(rows)
	if len(ids) == 0 {
		return false
	}

	err := p.runCall(ctx, key)
	if errors.Is(err, tasks.ErrChatOpen) {
		return false
	}

	if aerr := p.sessions.Attempted(ctx, ids, time.Now().Add(p.cfg.PlannerTimeout).Unix()); aerr != nil {
		p.board.Failf(ctx, "redeliver", "  call planner %s: %v", key, aerr)
	}

	if err != nil {
		p.journal(ctx, kindSession, key, "planner on call did not start: "+oneLine(err.Error()))

		return false
	}

	return true
}

func (p *Patrol) plannerHeld(ctx context.Context, key string) bool {
	s, err := p.sessions.Get(ctx, key)

	return err != nil || s == nil || s.Kind != session.KindPlanner || s.State != session.StateEnded || p.taskStopped(ctx, key) ||
		p.chatHolds(ctx, key) || !p.ready(p.manifest.OfItem(tracker.KindPart))
}

// callDue returns the ids of the messages past their timeout with attempts left; the bus job fails the others.
func (p *Patrol) callDue(rows []session.Event) []int64 {
	var ids []int64

	for i := range rows {
		if e := &rows[i]; e.TimeoutAt <= time.Now().Unix() && e.Attempts < p.cfg.DeliveryAttempts {
			ids = append(ids, e.ID)
		}
	}

	return ids
}

// chatHolds: the task's research chat is open, so nothing starts and nothing fails; the note waits for its close.
func (p *Patrol) chatHolds(ctx context.Context, key string) bool {
	open, err := p.tasks.ChatOpen(ctx, key)

	return err != nil || open
}

func (p *Patrol) runCall(ctx context.Context, key string) error {
	if p.startCall != nil {
		return p.startCall(ctx, key)
	}

	return p.tasks.Call(ctx, key, p.cfg.Sessions.ContextSave)
}

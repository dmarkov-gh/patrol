package patrol

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/card"
	"patrol/internal/dashboard"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

const (
	tidyPrefix = "tidy:"
	// tidyTag starts the message that asks the planner to close the task's items; Pending finds it by this.
	tidyTag = "Next items:"

	tidySaid    = "said"
	tidyStarted = "started"
)

// tidyItems messages the planner of a done task or one whose Jira status is done, once, to close the Next items that
// name finished work. The mark `tidy:KEY` is `said` once the message is stored and `started` once the planner has it.
func (p *Patrol) tidyItems(ctx context.Context) {
	if p.tasks == nil || p.stopping.Load() || !p.ready(p.manifest.OfItem(tracker.KindPart)) {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.cfg.CallTimeout)
	defer cancel()

	var statuses tasktracker.Statuses

	p.board.View(func(n *dashboard.Board) { statuses = n.Statuses })

	list, err := p.tasks.List(ctx)
	if err != nil {
		p.board.Failf(ctx, "tidy", "  tidy items: %v", err)

		return
	}

	frozen := p.intakeFrozen(ctx, tracker.KindPart)

	for i := range list {
		t := &list[i]

		// An off foreman intake holds an auto task's tidy until it is on again.
		if tidyHeld(t) || frozen && t.Run == tracker.RunAuto {
			continue
		}

		if err = p.tidyOne(ctx, t, &statuses); err != nil {
			p.board.Failf(ctx, "tidy:"+t.Key, "  tidy items %s: %v", t.Key, err)
		}
	}
}

// tidyHeld: the task's planner runs, its research chat is open or the user stopped it.
func tidyHeld(t *tasks.Task) bool {
	hqRuns := t.Planner || slices.ContainsFunc(t.Sessions, func(s session.Session) bool {
		return s.Kind == session.KindPlanner && s.State == session.StateRunning
	})

	return hqRuns || t.Chat != "" || t.Stopped
}

func (p *Patrol) tidyOne(ctx context.Context, t *tasks.Task, st *tasktracker.Statuses) error {
	why, err := p.tidyReason(ctx, t, st)
	if err != nil || why == "" {
		return err
	}

	mark, err := p.mark(ctx, tidyPrefix+t.Key)
	if err != nil || mark == tidyStarted {
		return err
	}

	open, err := p.openItems(ctx, t.Key)
	if err != nil || len(open) == 0 {
		return err
	}

	if mark == "" {
		if serr := p.tidySay(ctx, t.Key, why, open); serr != nil {
			return serr
		}
	}

	return p.tidyStart(ctx, t.Key)
}

// tidyStart starts the planner while the message waits for its next run, and marks the task `started` once it has the message.
func (p *Patrol) tidyStart(ctx context.Context, key string) error {
	row, waits, err := p.tidyWaits(ctx, key)
	if err != nil {
		return err
	}

	if waits && !p.callOne(ctx, key, []session.Event{row}) {
		return nil
	}

	return p.setMark(ctx, tidyPrefix+key, tidyStarted)
}

// tidySay stores the message to the planner and marks the task `said`.
func (p *Patrol) tidySay(ctx context.Context, key, why string, open []taskitem.Item) error {
	if _, err := p.sessions.Say(ctx, key, patrolName, tidyText(key, why, open)); err != nil {
		return err
	}

	p.journal(ctx, kindPatrol, key, "asked the planner to close the Next items: "+why)

	return p.setMark(ctx, tidyPrefix+key, tidySaid)
}

// tidyReason is why the task's items are due: its stage is done with no rollout unfinished, or its Jira status is done.
func (p *Patrol) tidyReason(ctx context.Context, t *tasks.Task, st *tasktracker.Statuses) (string, error) {
	if t.Status != nil && st.IsDone(*t.Status) {
		return "Jira status of " + t.Key + " is now " + *t.Status, nil
	}

	if t.Stage == nil || *t.Stage != tasks.StageDone {
		return "", nil
	}

	unfinished, err := p.rollouts.Unfinished(ctx, t.Key)
	if err != nil || len(unfinished) > 0 {
		return "", err
	}

	return "stage of " + t.Key + " is now done: every part is done and every rollout finished", nil
}

func (p *Patrol) openItems(ctx context.Context, key string) ([]taskitem.Item, error) {
	items, err := p.tasks.Items(ctx, key)
	if err != nil {
		return nil, err
	}

	var open []taskitem.Item

	for i := range items {
		if items[i].State == taskitem.StateOpen {
			open = append(open, items[i])
		}
	}

	return open, nil
}

// tidyWaits: the message to the planner still waits for its next run; row is that message.
func (p *Patrol) tidyWaits(ctx context.Context, key string) (row session.Event, waits bool, err error) {
	pending, err := p.sessions.Pending(ctx, key)
	if err != nil {
		return session.Event{}, false, err
	}

	for _, e := range pending {
		if e.Sender == patrolName && strings.HasPrefix(e.Text, tidyTag) {
			return e, true, nil
		}
	}

	return session.Event{}, false, nil
}

func tidyText(key, why string, open []taskitem.Item) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s %s. Check how the task stands (its parts, MRs, rollouts and what the user decided), then close each "+
		"Next item below that names finished or dropped work with `scripts/patrol task item done|drop %s ID -m WHY`; keep "+
		"a Next item that is still open and say why. Never run `task release` or `task purge`: the user's Release button "+
		"does.\n", tidyTag, why, key)

	for i := range open {
		fmt.Fprintf(&b, "#%d %s\n", open[i].ID, card.ItemLine(&open[i]))
	}

	return strings.TrimRight(b.String(), "\n")
}

package patrol

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"patrol/internal/area"
	"patrol/internal/dashboard"
	"patrol/internal/leader"
	"patrol/internal/preview"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

// publishItemSteps starts the foreman's next tasks and publishes the steward's state, the reviews and the leaders.
func (p *Patrol) publishItemSteps(ctx context.Context) error {
	if !p.stopping.Load() {
		p.checkSchema(ctx)
		p.autostart(ctx)
	}

	// A landing moves HEAD: the arrow turns stale in the push that shows the issue done.
	p.checkStale(ctx)

	st, err := p.previews.Status(ctx)
	if err != nil {
		return err
	}

	held := p.heldByKind(ctx, p.runner.Held())

	st.Held = nil
	for _, s := range held[tracker.KindIssue] {
		st.Held = append(st.Held, s.ID)
	}

	p.board.Update(func(n *dashboard.Board) { n.Steward = &st })
	p.publishReviews(ctx)
	p.publishLeaders(ctx, &st, held)

	return nil
}

// heldByKind sorts the held items by id into their kind's list, reasons uncut; an unreadable item is the steward's.
func (p *Patrol) heldByKind(ctx context.Context, held map[int64]string) map[tracker.Kind][]dashboard.SideStuck {
	out := map[tracker.Kind][]dashboard.SideStuck{}
	if p.tracker == nil {
		return out
	}

	for _, id := range slices.Sorted(maps.Keys(held)) {
		kind := tracker.KindIssue

		if it, err := p.tracker.Get(ctx, id); err == nil {
			kind = it.Kind
		}

		out[kind] = append(out[kind], dashboard.SideStuck{ID: id, Reason: held[id]})
	}

	return out
}

// publishLeaders puts each leader's intake and load and each task's open parts on the board.
func (p *Patrol) publishLeaders(ctx context.Context, st *preview.Status, held map[tracker.Kind][]dashboard.SideStuck) {
	if p.tracker == nil || p.db == nil {
		return
	}

	parts, err := p.tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindPart}})
	if err != nil {
		p.board.Errorf(ctx, "leaders", "  leaders: %v", err)

		return
	}

	var (
		list     []tasks.Task
		reviews  []dashboard.Review
		statuses tasktracker.Statuses
	)

	p.board.View(func(n *dashboard.Board) {
		list, reviews, statuses = append([]tasks.Task{}, n.Tasks...), n.Reviews, n.Statuses
	})

	asks := partAsks(parts)

	rows, err := p.partRows(ctx, parts)
	if err != nil {
		p.board.Errorf(ctx, "leaders", "  leaders: %v", err)
	}

	out := make([]dashboard.SideLeader, 0, len(leader.Leaders()))
	for _, role := range leader.Leaders() {
		out = append(out, p.sideLeader(ctx, role, st, list, reviews, asks, &statuses, held))
	}

	p.board.Update(func(n *dashboard.Board) {
		n.Leaders, n.PartAsks, n.PartRows = out, asks, rows

		for k := range out {
			setStewardLoad(n, &out[k])
		}
	})
}

// setStewardLoad copies the steward row's load to the steward's status, which the steward's card reads.
func setStewardLoad(n *dashboard.Board, l *dashboard.SideLeader) {
	if l.Role == leader.Steward && n.Steward != nil {
		n.Steward.Queued, n.Steward.Running = l.Queued, l.Running
	}
}

// publishLeaderLoad patches each leader's queued messages and open run into the published rows; it reports whether
// a value changed.
func (p *Patrol) publishLeaderLoad(ctx context.Context) bool {
	if p.db == nil {
		return false
	}

	type load struct {
		queued  int
		running bool
	}

	loads := map[string]load{}

	for _, role := range leader.Leaders() {
		q, r := p.areaLoad(ctx, role)
		loads[role] = load{q, r}
	}

	changed := false

	p.board.View(func(n *dashboard.Board) {
		for k := range n.Leaders {
			l := &n.Leaders[k]
			if now, ok := loads[l.Role]; ok && (l.Queued != now.queued || l.Running != now.running) {
				changed = true
			}
		}
	})

	if !changed {
		return false
	}

	p.board.Update(func(n *dashboard.Board) {
		rows := slices.Clone(n.Leaders)

		for k := range rows {
			l := &rows[k]
			if now, ok := loads[l.Role]; ok {
				l.Queued, l.Running = now.queued, now.running
				setStewardLoad(n, l)
			}
		}

		n.Leaders = rows
	})

	return true
}

func (p *Patrol) sideLeader(ctx context.Context, role string, st *preview.Status, list []tasks.Task,
	reviews []dashboard.Review, asks map[string]int, js *tasktracker.Statuses, held map[tracker.Kind][]dashboard.SideStuck,
) dashboard.SideLeader {
	l := dashboard.SideLeader{Role: role, Name: dashboard.RoleName(role), On: p.readIntake().On(ctx, role)}
	l.Slots, l.Busy, _ = p.runner.Slots(tracker.KindOf(role))

	mine := held[tracker.KindOf(role)]
	l.Held = len(mine)

	for _, s := range dashboard.Stuck(mine) {
		l.Stuck = append(l.Stuck, dashboard.NewStuck(s.ID, s.Reason))
	}

	switch role {
	case leader.Steward:
		l.Asking, l.AskingIDs = st.Asking, st.AskingIDs

		for _, id := range p.runner.SlotHolders() {
			l.Holders = append(l.Holders, strconv.FormatInt(id, 10))
		}

		var err error
		if l.Triaging, err = p.tracker.Triaging(ctx, role); err != nil {
			p.board.Errorf(ctx, "leaders", "  leaders: %v", err)
		}
	case leader.Foreman:
		var holds map[string][]string

		p.board.View(func(n *dashboard.Board) { holds = n.Holds })

		l.Slots, l.Asking = p.cfg.Leaders.Foreman.Slots, dashboard.AsksYou(list, p.waitingDesigns(ctx, list), asks, holds, js)
		l.Holders = dashboard.TakenTasks(list)
	case leader.Inspector:
		for k := range reviews {
			if s := reviews[k].Status; s == dashboard.ReviewWorking || s == dashboard.ReviewPick {
				l.Holders = append(l.Holders, reviews[k].ID)
				l.Asking += boolInt(s == dashboard.ReviewPick)
			}
		}
	}

	l.Used = len(l.Holders)

	l.Queued, l.Running = p.areaLoad(ctx, role)

	return l
}

// partRows are each task's open parts with their step and attention class; the step is the one an open ask waits on,
// else the newest.
func (p *Patrol) partRows(ctx context.Context, parts []tracker.Item) (map[string][]dashboard.SidePart, error) {
	steps, err := p.tracker.NewestSteps(ctx)
	asked, askErr := p.tracker.AskedSteps(ctx, parts)
	out := map[string][]dashboard.SidePart{}

	for k := range parts {
		if x := &parts[k]; x.Open() {
			step := steps[x.ID]
			if name := asked[x.ID]; name != "" {
				step.Step = name
			}

			out[x.Task] = append(out[x.Task], dashboard.NewSidePart(x, step, time.Now(), p.boardLimits().StallAfter))
		}
	}

	return out, errors.Join(err, askErr)
}

// partAsks are each task's parts waiting for the user: an open ask, or a wait only the user's Resume ends.
func partAsks(parts []tracker.Item) map[string]int {
	asks := map[string]int{}

	for k := range parts {
		if x := &parts[k]; x.State == tracker.StateAsking ||
			x.State == tracker.StateWaiting && x.Waiting.Reason == tracker.WaitUserAction {
			asks[x.Task]++
		}
	}

	return asks
}

// queuedCountMax is the most queued messages areaLoad and waitingMessages read.
const queuedCountMax = 1000

// areaLoad is the agent's queued messages that need a run and whether a run of it is open.
func (p *Patrol) areaLoad(ctx context.Context, agent string) (queued int, running bool) {
	runs := p.areaRuns()

	if msgs, err := runs.Messages(ctx, agent, queuedCountMax, true); err == nil {
		queued = len(slices.DeleteFunc(msgs, func(m area.Message) bool { return m.ReadsOnly() }))
	}

	if open, err := runs.Open(ctx); err == nil {
		running = slices.ContainsFunc(open, func(r area.Run) bool { return r.Area == agent })
	}

	return queued, running
}

func boolInt(b bool) int {
	if b {
		return 1
	}

	return 0
}

// autostart starts the foreman's next tasks while its intake is on and task slots are free.
func (p *Patrol) autostart(ctx context.Context) {
	if p.tasks == nil || p.db == nil || !p.ready(p.manifest.OfItem(tracker.KindPart)) {
		return
	}

	var st tasktracker.Statuses

	p.board.View(func(n *dashboard.Board) { st = n.Statuses })

	pk := &leader.Picker{DB: p.db, Startable: st.IsStartable, Start: p.tasks.Autostart}

	started, err := pk.Pick(ctx, p.cfg.Leaders.Foreman.Slots)
	for _, key := range started {
		p.board.Sayf("  foreman: started %s", key)
	}

	if err != nil {
		p.board.Failf(ctx, "autostart", "  foreman: %v", err)
	}
}

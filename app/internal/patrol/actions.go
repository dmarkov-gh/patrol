package patrol

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/cmux"
	"patrol/internal/dashboard"
	"patrol/internal/leader"
	"patrol/internal/mrwatch"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
)

const (
	kindPatrol  = "patrol"
	kindSession = tasks.KindSession
)

// journal notes what patrol did to a task in its journal; best effort, skipped without a task.
func (p *Patrol) journal(ctx context.Context, kind, key, text string) {
	if key != "" {
		p.note(ctx, kind, patrolName, key, text)
	}
}

// note journals an act of who; an empty key is a patrol-wide entry that only the Patrol page's Activity shows.
func (p *Patrol) note(ctx context.Context, kind, who, key, text string) {
	if p.tasks != nil {
		_ = p.tasks.LogAs(ctx, key, kind, who, text)
	}
}

// plannerTarget is the message target of the task's running planner.
func (p *Patrol) plannerTarget(ctx context.Context, key string) string {
	s, err := p.sessions.Get(ctx, key)
	if err != nil || s == nil || !s.Alive() || s.Wind != "" {
		return ""
	}

	return s.Target()
}

// dispatch hands the foreman each task's MR events no part took, and its rollout items on a state change, else daily.
func (p *Patrol) dispatch(ctx context.Context, out *mrwatch.Output) error {
	for i := range out.Tasks {
		if err := p.tellForeman(ctx, &out.Tasks[i]); err != nil {
			return err
		}
	}

	return nil
}

func (p *Patrol) tellForeman(ctx context.Context, w *mrwatch.TaskOut) error {
	for _, e := range infoEvents(w) {
		p.journal(ctx, kindPatrol, w.Key, "noted: "+e)
	}

	msgs, err := p.taskMessages(ctx, w)
	if err != nil || len(msgs) == 0 {
		return err
	}

	text := strings.Join(msgs, "; ")

	p.tell(ctx, leader.Foreman, w.Key+": "+text, bus.Topic{})
	p.journal(ctx, kindPatrol, w.Key, "told the foreman: "+text)
	p.board.Sayf("  → %s foreman: %s", w.Key, text)

	return p.watcher.Clear(ctx, w.Key)
}

// infoEvents are the run's events that need no action: journaled, never sent.
func infoEvents(w *mrwatch.TaskOut) []string {
	return slices.DeleteFunc(slices.Clone(w.Events), func(e string) bool { return slices.Contains(w.Pending, e) })
}

// taskMessages are the task's pending action events and the rollout reminder, sent on a state change, else daily.
func (p *Patrol) taskMessages(ctx context.Context, w *mrwatch.TaskOut) ([]string, error) {
	msgs := slices.Clone(w.Pending)

	name := "rollout:" + w.Key

	last, ok, err := p.markTime(ctx, name)
	if err != nil {
		return nil, err
	}

	if !ok {
		return msgs, p.setMark(ctx, name, "")
	}

	if w.Rollout == 0 || time.Since(last) < p.cfg.RolloutPing {
		return msgs, nil
	}

	state, err := p.rolloutState(ctx, w.Key, w.Rollout, time.Now())
	if err != nil {
		return nil, err
	}

	sent, err := p.mark(ctx, name)
	if err != nil {
		return nil, err
	}

	if state == sent && time.Since(last) < p.cfg.RolloutRepeat {
		return msgs, nil
	}

	if err := p.setMark(ctx, name, state); err != nil {
		return nil, err
	}

	return append(msgs, "rollout items wait for a check"), nil
}

// rolloutState is what a rollout reminder is about: the task's open rollout items and its rollouts' checks.
func (p *Patrol) rolloutState(ctx context.Context, key string, count int, now time.Time) (string, error) {
	items, err := taskitem.New(p.db).Rollouts(ctx, key)
	if err != nil {
		return "", fmt.Errorf("rollout state of %s: %w", key, err)
	}

	ids := make([]int64, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}

	slices.Sort(ids)

	list, err := p.rollouts.List(ctx)
	if err != nil {
		return "", fmt.Errorf("rollout state of %s: %w", key, err)
	}

	slices.SortFunc(list, func(a, b *rollouts.Rollout) int { return cmp.Compare(a.ID, b.ID) })

	var s strings.Builder

	fmt.Fprintf(&s, "untracked %d, items %v", count, ids)

	for _, o := range list {
		if !slices.ContainsFunc(o.MRs, func(m rollouts.MR) bool { return m.Key == key }) {
			continue
		}

		fmt.Fprintf(&s, "; #%d %s", o.ID, o.Status)

		slices.SortFunc(o.Checks, func(a, b rollouts.Check) int { return strings.Compare(a.Name, b.Name) })

		for _, c := range o.Checks {
			fmt.Fprintf(&s, ", %s %q due=%t", c.Name, c.Verdict, c.DueAt > 0 && c.DueAt <= now.Unix())
		}
	}

	return s.String(), nil
}

// notifyReviews shows a banner per review no step works on that turned to one of reviewAlerts; none on the first run
// without a saved board.
func (p *Patrol) notifyReviews(ctx context.Context, prev, cur []dashboard.Review) {
	if !p.known {
		p.known = true

		return
	}

	was := map[string]string{}

	for i := range prev {
		r := &prev[i]

		was[r.ID] = r.Status
	}

	for i := range cur {
		r := &cur[i]

		if r.Running || !slices.Contains(reviewAlerts(), r.Status) || was[r.ID] == r.Status {
			continue
		}

		repo := r.Repo[strings.LastIndex(r.Repo, "/")+1:]
		_ = cmux.Notify(ctx, "MR to review · "+r.Status, "!"+r.URL[strings.LastIndex(r.URL, "/")+1:]+" · "+repo+" · "+r.Author, r.Title, "")
	}
}

// purgeDone purges the card of a task released or trashed in Jira once no session runs it; a refusal gets one banner.
func (p *Patrol) purgeDone(ctx context.Context) {
	var statuses tasktracker.Statuses

	p.board.View(func(n *dashboard.Board) { statuses = n.Statuses })

	list, lerr := p.tasks.List(ctx)
	if lerr != nil {
		p.board.Warnf("purge skipped: %s", lerr)

		return
	}

	var keys []string

	for i := range list {
		if purgeable(&list[i], &statuses) {
			keys = append(keys, list[i].Key)
		}
	}

	for _, key := range keys {
		err := p.tasks.Purge(ctx, key, false, false)
		if err == nil {
			p.board.Sayf("  purged %s", key)
			p.board.Update(func(n *dashboard.Board) {
				n.Tasks = slices.DeleteFunc(n.Tasks, func(t tasks.Task) bool { return t.Key == key })
			})

			continue
		}

		if errors.Is(err, tasks.ErrJiraOpen) {
			continue
		}

		name := "refused:" + key
		if _, seen, _ := p.markTime(ctx, name); seen {
			continue
		}

		_ = p.setMark(ctx, name, "")
		lines := strings.Split(err.Error(), "\n")
		why := strings.Join(lines[min(1, len(lines)-1):min(notifyLines, len(lines))], "\n")
		_ = cmux.Notify(ctx, key+" kept", "", why, "")
		p.board.Sayf("  %s kept: %s", key, err)
		p.journal(ctx, kindPatrol, key, "purge refused: "+strings.ReplaceAll(why, "\n", "; "))
	}
}

func purgeable(t *tasks.Task, st *tasktracker.Statuses) bool {
	// An epic with open tasks would cost a Jira read per tick only for Purge to refuse it.
	ledDone := t.Led && (t.Foreign || !slices.ContainsFunc(t.Children, func(c tasks.EpicChild) bool { return !st.IsDone(c.Status) }))

	return (ledDone || !t.Led && t.Card) && !t.Planner && t.Chat == "" && len(t.Steps) == 0 && t.Status != nil && st.IsDone(*t.Status) &&
		!slices.ContainsFunc(t.Sessions, func(s session.Session) bool { return s.Kind == session.KindPlanner && s.Alive() })
}

const (
	notifyLines      = 4
	msPerSecond      = 1000
	secondsPerMinute = 60
)

// reviewAlerts are the review statuses that wait for me.
func reviewAlerts() []string { return []string{dashboard.ReviewNew, dashboard.ReviewPick} }

func (p *Patrol) mark(ctx context.Context, name string) (string, error) {
	var v string

	err := p.db.QueryRowContext(ctx, `SELECT value FROM mark WHERE name = ?`, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("mark %s: %w", name, err)
	}

	return v, nil
}

func (p *Patrol) markTime(ctx context.Context, name string) (time.Time, bool, error) {
	var at int64

	err := p.db.QueryRowContext(ctx, `SELECT at FROM mark WHERE name = ?`, name).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}

	if err != nil {
		return time.Time{}, false, fmt.Errorf("mark %s: %w", name, err)
	}

	return time.Unix(at, 0), true, nil
}

func (p *Patrol) setMark(ctx context.Context, name, value string) error {
	_, err := p.db.ExecContext(ctx, `INSERT OR REPLACE INTO mark (name, value, at) VALUES (?, ?, ?)`, name, value, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("set mark %s: %w", name, err)
	}

	return nil
}

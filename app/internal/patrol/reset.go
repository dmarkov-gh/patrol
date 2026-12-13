package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/web"
)

// resetStays are the counts of open work a fresh start spares.
func resetStays() []struct{ what, query string } {
	const open = `state NOT IN ('done', 'wontfix', 'merged')`

	return []struct{ what, query string }{
		{"open issues", `SELECT count(*) FROM item WHERE kind = 'issue' AND ` + open},
		{"parts not settled", `SELECT count(*) FROM item WHERE kind = 'part' AND ` + open},
		{"open reviews", `SELECT count(*) FROM item WHERE kind = 'review' AND ` + open},
		{"open Next items", `SELECT count(*) FROM task_item WHERE state = 'open'`},
		{"open subscriptions", bus.OpenSubscriptionsCount},
	}
}

// ResetPlan counts what Reset drops from each class, every class at no keep, and what it spares; it changes nothing.
func (p *Patrol) ResetPlan(ctx context.Context) (web.ResetPlan, error) {
	var (
		plan web.ResetPlan
		errs []error
	)

	now := time.Now()

	mods := p.Reclaims()
	for i := range mods {
		for _, c := range mods[i].Reclaim {
			h, err := c.Held(ctx, now, noKeep(&c))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.Class, err))
			}

			plan.Classes = append(plan.Classes, web.CleanupClass{Feature: mods[i].Name, Class: c.Class, What: c.What, Count: h.Count,
				Bytes: h.Bytes, OnRequest: c.OnRequest, Settled: c.Settled})
		}
	}

	tasks, terr := p.keptTasks(ctx)
	plan.Stays = append(plan.Stays, web.ResetStay{What: "tasks", Count: tasks})

	for _, s := range resetStays() {
		var n int
		if err := p.db.QueryRowContext(ctx, s.query).Scan(&n); err != nil {
			errs = append(errs, fmt.Errorf("count %s: %w", s.what, err))

			continue
		}

		plan.Stays = append(plan.Stays, web.ResetStay{What: s.what, Count: n})
	}

	trees, werr := p.keptWorktrees(ctx)
	plan.Stays = append(plan.Stays, web.ResetStay{What: "worktrees of open issues, parts and reviews", Count: trees})

	dir := p.backupDir()
	plan.Snapshot = filepath.Join(dir, "patrol-fresh-"+time.Now().Format("2006-01-02")+".db")

	copies, err := store.Backups(dir)
	plan.Copies = len(copies)

	return plan, errors.Join(append(errs, terr, werr, err)...)
}

// keptWorktrees counts the lane dirs of open issues and the worktrees of open parts and reviews.
func (p *Patrol) keptWorktrees(ctx context.Context) (int, error) {
	var n int
	if err := p.db.QueryRowContext(ctx, `SELECT count(*) FROM item WHERE kind IN ('part', 'review') AND repo <> ''
		AND state NOT IN ('done', 'wontfix', 'merged')`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count worktrees: %w", err)
	}

	entries, err := os.ReadDir(filepath.Join(p.paths.Work, "issues", "lanes"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return n, nil
		}

		return n, fmt.Errorf("list lane dirs: %w", err)
	}

	lanes := 0

	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "i") {
			lanes++
		}
	}

	orphans, err := p.runner.OrphanLanes(ctx)

	for _, id := range orphans {
		if _, serr := os.Stat(p.runner.Worktree(id)); serr == nil {
			lanes--
		}
	}

	return n + max(0, lanes), err
}

// keptTasks counts the tasks a task purge leaves.
func (p *Patrol) keptTasks(ctx context.Context) (int, error) {
	var n int
	if err := p.db.QueryRowContext(ctx, `SELECT count(*) FROM task`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count tasks: %w", err)
	}

	purge, err := p.tasks.Purgeable(ctx)

	return n - len(purge), err
}

func (p *Patrol) backupDir() string { return filepath.Join(filepath.Dir(p.paths.DB), "backup") }

// Reset is the user's fresh start: intakes off, steps, jobs and sessions drained, one snapshot, every class dropped at
// no keep but the open work, the database vacuumed, then patrol restarts as a reload does.
func (p *Patrol) Reset(ctx context.Context) error {
	if p.stopping.Load() {
		return ErrStopping
	}

	for _, who := range leader.Leaders() {
		if err := p.intake().Set(ctx, who, false, userName); err != nil {
			return err
		}
	}

	p.resetStepf("draining")

	if err := p.quiesce(ctx); err != nil {
		return err
	}

	if err := p.resetRun(ctx); err != nil {
		p.releaseHolds()

		return err
	}

	p.resetStepf("restarting")

	return p.execRun(ctx)
}

// resetStepf logs a phase of the reset and shows it as the detail of the `reset` row.
func (p *Patrol) resetStepf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)

	p.board.Sayf("reset: %s", text)
	p.board.ActionDetail(dispatch.CmdReset, text)
}

// resetRun does a fresh start up to the restart.
func (p *Patrol) resetRun(ctx context.Context) error {
	if err := p.windForReset(ctx); err != nil {
		return err
	}

	snapshot, err := store.FreshBackup(ctx, p.paths.DB, p.backupDir(), time.Now().Format("2006-01-02"))
	if err != nil {
		return err
	}

	p.resetStepf("snapshot %s", filepath.Base(snapshot))
	p.resetStepf("dropping classes")

	for _, agent := range p.cfg.Areas.Agents() {
		if cerr := p.areaRuns().Clear(ctx, agent, userName); cerr != nil {
			return cerr
		}
	}

	// Closed a second back: the drop's cutoff is strict.
	closedAt := time.Now().Add(-time.Second).Unix()
	if _, cerr := bus.CloseTo(ctx, p.db, bus.ChannelRun, p.cfg.Areas.Agents(), "fresh start", userName, closedAt); cerr != nil {
		return cerr
	}

	gone, err := p.resetClasses(ctx)

	var size int64

	count := 0

	for i := range gone {
		count += gone[i].Count
		size += gone[i].Bytes
	}

	_, jerr := journal.Record(ctx, p.db, &journal.Event{Kind: dashboard.EventStoreReset, Actor: userName,
		Text:    fmt.Sprintf("fresh start dropped %d entries, %s", count, diskuse.Size(size)),
		Payload: journal.JSON(resetPayload{Classes: gone, Snapshot: filepath.Base(snapshot)})})
	_, _, verr := store.Vacuum(ctx, p.db)

	return errors.Join(err, jerr, verr)
}

// resetPayload is the payload of the `store.reset` journal line.
type resetPayload struct {
	Classes  []web.CleanupClass `json:"classes"`
	Snapshot string             `json:"snapshot"`
}

// windForReset ends the running planners and area sessions at their turn end.
func (p *Patrol) windForReset(ctx context.Context) error {
	list, err := p.sessions.List(ctx, `state = ? AND (kind = ? OR name GLOB 'area:*')`, session.StateRunning, session.KindPlanner)
	if err != nil {
		return err
	}

	names := make([]string, len(list))
	for i := range list {
		names[i] = list[i].Name
	}

	p.resetStepf("ending %d sessions at their turn end", len(names))

	return p.sessions.Wind(ctx, names, p.ended(ctx))
}

// resetPasses bounds the passes of resetClasses: a pass frees one link of a merged or parent chain.
const resetPasses = 64

// resetClasses drops every class at no keep, again until a pass drops nothing; it returns what each held.
func (p *Patrol) resetClasses(ctx context.Context) ([]web.CleanupClass, error) {
	rows := p.cleanupRows()

	names := make([]string, len(rows))
	for i := range rows {
		names[i] = rows[i].Class
	}

	var (
		total []web.CleanupClass
		errs  []error
	)

	for range resetPasses {
		pass, err := p.dropClasses(ctx, names, noKeep)
		errs = append(errs, err)

		dropped := false

		for i := range pass {
			dropped = dropped || pass[i].Count > 0 || pass[i].Bytes > 0

			if k := slices.IndexFunc(total, func(c web.CleanupClass) bool { return c.Class == pass[i].Class }); k >= 0 {
				total[k].Count += pass[i].Count
				total[k].Bytes += pass[i].Bytes
			} else {
				total = append(total, pass[i])
			}
		}

		if !dropped {
			break
		}
	}

	return total, errors.Join(errs...)
}

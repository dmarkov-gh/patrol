package patrol

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// autoRebase rebases each of the board's MRs that may be, each in its own goroutine.
func (p *Patrol) autoRebase(ctx context.Context) error {
	var (
		mrs     []mrwatch.MROut
		actions map[string]dashboard.Action
	)

	p.board.View(func(b *dashboard.Board) { mrs, actions = slices.Clone(b.MRs), maps.Clone(b.Actions) })

	open, err := p.tracker.OpenSteps(ctx)
	if err != nil {
		return err
	}

	parts, err := p.tracker.MRParts(ctx)
	if err != nil {
		return err
	}

	var due []mrwatch.MROut

	for i := range mrs {
		m := &mrs[i]
		a := actions[m.URL]

		// An MR of no card row has no Repo, so its no_rebase is unknown.
		if m.Key == "" || m.Repo == "" || !m.Rebase || m.Draft || m.CIRunning() || parts[m.URL].Rebase ||
			a.State == dashboard.ActionQueued || a.State == dashboard.ActionRunning {
			continue
		}

		ok, err := p.rebaseAllowed(ctx, m, open)
		if err != nil {
			return err
		}

		if ok {
			due = append(due, *m)
		}
	}

	// The job's ctx ends with its run, before a rebase does.
	ctx = context.WithoutCancel(ctx)

	for i := range due {
		m := due[i]

		p.inflight.Go(dispatch.CmdRebase+" "+dashboard.ShortTarget(m.URL), supervise.Drain, func() {
			p.guard(ctx, dispatch.CmdRebase, func() { p.rebaseBehind(ctx, &m) })
		})
	}

	return nil
}

// rebaseAllowed says the repo, task, part and last try of m let patrol rebase it now.
func (p *Patrol) rebaseAllowed(ctx context.Context, m *mrwatch.MROut, open []tracker.Step) (bool, error) {
	if off, err := p.noRebase(m.Repo); err != nil || off {
		return false, err
	}

	if stopped, err := p.tasks.Stopped(ctx, m.Key); err != nil || stopped {
		return false, err
	}

	it, err := p.tracker.ByMR(ctx, m.URL)

	switch {
	case errors.Is(err, tracker.ErrNoItem):
	case err != nil:
		return false, err
	case slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Item == it.ID && s.Role != tracker.RolePatrol }):
		return false, nil
	}

	name := autoRebaseMark(m.URL)

	refused, err := p.mark(ctx, name)
	if err != nil {
		return false, err
	}

	last, seen, err := p.markTime(ctx, name)
	if err != nil {
		return false, err
	}

	// A first sight waits a period, leaving the user time to set no_rebase.
	if !seen {
		return false, p.setMark(ctx, name, "")
	}

	// Re-set so that pruning an MR no part carries keeps the refusal.
	if refused == m.SHA {
		return false, p.setMark(ctx, name, refused)
	}

	return time.Since(last) >= p.cfg.Jobs[dispatch.JobAutoRebase].Every, nil
}

// autoRebaseMark keeps the first sight or last try on the MR, its value the head GitLab refused to rebase.
func autoRebaseMark(url string) string { return dispatch.JobAutoRebase + ":" + url }

// rebaseBehind rebases m as the page's Rebase does, journaling no act of the user.
func (p *Patrol) rebaseBehind(ctx context.Context, m *mrwatch.MROut) {
	name := autoRebaseMark(m.URL)

	// The board may be as old as the last start or outage.
	now, err := p.gitlab.MR(ctx, m.URL)
	if err != nil {
		p.board.Errorf(ctx, dispatch.CmdRebase, "  %s: %v", m.URL, err)

		return
	}

	if now.Draft || now.RebaseWhy() != "" || now.HeadPipeline != nil && (&mrwatch.MROut{Pipeline: &now.HeadPipeline.Status}).CIRunning() {
		return
	}

	if err = p.setMark(ctx, name, ""); err != nil {
		p.board.Errorf(ctx, dispatch.CmdRebase, "  %s: %v", m.URL, err)

		return
	}

	err = p.runWith(ctx, dispatch.CmdRebase, m.URL, func(ctx context.Context) error {
		return p.releaseCommand(ctx, dispatch.CmdRebase, []string{m.URL})
	})
	if !errors.Is(err, release.ErrRebaseRefused) {
		return
	}

	if err = p.setMark(ctx, name, m.SHA); err != nil {
		p.board.Errorf(ctx, dispatch.CmdRebase, "  %s: %v", m.URL, err)
	}
}

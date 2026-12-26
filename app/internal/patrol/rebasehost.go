package patrol

import (
	"context"
	"errors"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/repocfg"
	"patrol/internal/supervise"
)

// NoRebase reads the entries file on each call; a missing entry is false.
func (p *Patrol) NoRebase(repo string) (bool, error) {
	entries, err := repocfg.LoadEntries(p.entriesPath())
	if err != nil {
		return false, err
	}

	e, _ := entries.Of(repo)

	return e.NoRebase, nil
}

// Mark is the value of the mark name, "" when there is none.
func (p *Patrol) Mark(ctx context.Context, name string) (string, error) { return p.mark(ctx, name) }

// MarkTime is when the mark name was last set.
func (p *Patrol) MarkTime(ctx context.Context, name string) (time.Time, bool, error) {
	return p.markTime(ctx, name)
}

// SetMark sets the mark name to value as of now.
func (p *Patrol) SetMark(ctx context.Context, name, value string) error {
	return p.setMark(ctx, name, value)
}

// FreshMR reads the MR from GitLab: its draft and pipeline, and why it cannot be rebased.
func (p *Patrol) FreshMR(ctx context.Context, url string) (mrwatch.MROut, string, error) {
	now, err := p.gitlab.MR(ctx, url)
	if err != nil {
		return mrwatch.MROut{}, "", err
	}

	mr := mrwatch.MROut{URL: url, Draft: now.Draft}
	if now.HeadPipeline != nil {
		mr.Pipeline = &now.HeadPipeline.Status
	}

	return mr, now.RebaseWhy(), nil
}

// RebaseMR rebases as the page's Rebase does, journaled as patrol's act.
func (p *Patrol) RebaseMR(ctx context.Context, url string) (refused bool) {
	err := p.runWith(ctx, dispatch.CmdRebase, url, func(ctx context.Context) error {
		return p.releaseAs(ctx, dispatch.CmdRebase, []string{url}, func(ctx context.Context) {
			p.note(ctx, feedDeploy, patrolName, p.release.TaskOf(ctx, url), "rebased "+mrwatch.NameOf(url))
		})
	})

	return errors.Is(err, release.ErrRebaseRefused)
}

// GoDrained runs fn for cmd on the MR url in a guarded goroutine a reload drains.
func (p *Patrol) GoDrained(ctx context.Context, cmd, url string, fn func()) {
	p.inflight.Go(cmd+" "+dashboard.ShortTarget(url), supervise.Drain, func() { p.guard(ctx, cmd, fn) })
}

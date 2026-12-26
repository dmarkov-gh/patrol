// Package autorebase is the autorebase feature: the periodic rebase of the tasks' MRs that are behind.
package autorebase

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"patrol/sdk"
	"patrol/sdk/page"
	"patrol/sdk/tasks"
	"patrol/sdk/tracker"
)

// Name is the autorebase feature.
const Name = "autorebase"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 245

	return sdk.Entry{
		Order: order,
		What:  "Rebases the tasks' MRs that are behind, drafts aside",
		Icon:  sdk.IconFileDiff,
		Needs: []string{"tasks"},
	}
}

// Host is the facts and actions the module takes from the core.
type Host interface {
	page.Boards
	// NoRebase is the no_rebase of repo's entry.
	NoRebase(repo string) (bool, error)
	Mark(ctx context.Context, name string) (string, error)
	MarkTime(ctx context.Context, name string) (time.Time, bool, error)
	SetMark(ctx context.Context, name, value string) error
	// FreshMR is the MR as the forge has it now, and why it cannot be rebased.
	FreshMR(ctx context.Context, url string) (mr page.MR, rebaseWhy string, err error)
	// RebaseMR rebases as the page's Rebase does; refused means GitLab would not.
	RebaseMR(ctx context.Context, url string) (refused bool)
	// GoDrained runs fn in a goroutine a reload drains.
	GoDrained(ctx context.Context, cmd, url string, fn func())
}

// Config is the parts the module reads.
type Config struct {
	Tracker *tracker.Store
	Tasks   *tasks.Tasks
	// Every is the job's period.
	Every time.Duration
}

// Autorebase is the module over a host.
type Autorebase struct {
	h Host
	c Config
}

// New is the module over h.
func New(h Host, c Config) *Autorebase { return &Autorebase{h: h, c: c} }

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(),
		Jobs: []sdk.Job{
			{ID: sdk.JobAutoRebase, Rank: 90, Class: sdk.JobClassNetwork,
				Every: 30 * time.Minute, Timeout: time.Minute,
				Label: "Auto rebase", Service: sdk.ServiceGitLab,
				Does: []string{"rebases MRs that are behind", "skips drafts and working parts"}},
		},
	}
}

// Module is Declaration with the job's run set.
func (a *Autorebase) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = a.autoRebase

	return m
}

// autoRebase rebases each of the board's MRs that may be, each in its own goroutine.
func (a *Autorebase) autoRebase(ctx context.Context) error {
	var (
		mrs     []page.MR
		actions map[string]page.Action
	)

	a.h.Board().View(func(b *page.Board) { mrs, actions = slices.Clone(b.MRs), maps.Clone(b.Actions) })

	open, err := a.c.Tracker.OpenSteps(ctx)
	if err != nil {
		return err
	}

	parts, err := a.c.Tracker.MRParts(ctx)
	if err != nil {
		return err
	}

	var due []page.MR

	for i := range mrs {
		m := &mrs[i]
		act := actions[m.URL]

		// An MR of no card row has no Repo, so its no_rebase is unknown.
		if m.Key == "" || m.Repo == "" || !m.Rebase || m.Draft || m.CIRunning() || parts[m.URL].Rebase ||
			act.State == page.ActionQueued || act.State == page.ActionRunning {
			continue
		}

		ok, err := a.rebaseAllowed(ctx, m, open)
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

		a.h.GoDrained(ctx, sdk.CmdRebase, m.URL, func() { a.rebaseBehind(ctx, &m) })
	}

	return nil
}

// rebaseAllowed says the repo, task, part and last try of m let patrol rebase it now.
func (a *Autorebase) rebaseAllowed(ctx context.Context, m *page.MR, open []tracker.Step) (bool, error) {
	if off, err := a.h.NoRebase(m.Repo); err != nil || off {
		return false, err
	}

	if stopped, err := a.c.Tasks.Stopped(ctx, m.Key); err != nil || stopped {
		return false, err
	}

	it, err := a.c.Tracker.ByMR(ctx, m.URL)

	switch {
	case errors.Is(err, tracker.ErrNoItem):
	case err != nil:
		return false, err
	case slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Item == it.ID && s.Role != tracker.RolePatrol }):
		return false, nil
	}

	name := autoRebaseMark(m.URL)

	refused, err := a.h.Mark(ctx, name)
	if err != nil {
		return false, err
	}

	last, seen, err := a.h.MarkTime(ctx, name)
	if err != nil {
		return false, err
	}

	// A first sight waits a period, leaving the user time to set no_rebase.
	if !seen {
		return false, a.h.SetMark(ctx, name, "")
	}

	// Re-set so that pruning an MR no part carries keeps the refusal.
	if refused == m.SHA {
		return false, a.h.SetMark(ctx, name, refused)
	}

	return time.Since(last) >= a.c.Every, nil
}

// autoRebaseMark keeps the first sight or last try on the MR, its value the head GitLab refused to rebase.
func autoRebaseMark(url string) string { return sdk.JobAutoRebase + ":" + url }

// rebaseBehind rebases m if the forge still allows it.
func (a *Autorebase) rebaseBehind(ctx context.Context, m *page.MR) {
	name := autoRebaseMark(m.URL)

	// The board may be as old as the last start or outage.
	now, why, err := a.h.FreshMR(ctx, m.URL)
	if err != nil {
		a.h.Board().Errorf(ctx, sdk.CmdRebase, "  %s: %v", m.URL, err)

		return
	}

	if now.Draft || why != "" || now.CIRunning() {
		return
	}

	if err = a.h.SetMark(ctx, name, ""); err != nil {
		a.h.Board().Errorf(ctx, sdk.CmdRebase, "  %s: %v", m.URL, err)

		return
	}

	if !a.h.RebaseMR(ctx, m.URL) {
		return
	}

	if err = a.h.SetMark(ctx, name, m.SHA); err != nil {
		a.h.Board().Errorf(ctx, sdk.CmdRebase, "  %s: %v", m.URL, err)
	}
}

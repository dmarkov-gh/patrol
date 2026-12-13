package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"patrol/internal/card"
	"patrol/internal/cmux"
	"patrol/internal/session"
)

// KindPlannerAnswered is the journal kind of a planner's reply at its turn end.
const KindPlannerAnswered = "planner.answered"

var ErrNoPlannerTab = errors.New("no planner tab")

// ensureTask adds the task's row, which autostart counts.
func (t *Tasks) ensureTask(ctx context.Context, key string) error {
	if _, err := t.db.ExecContext(ctx, `INSERT INTO task (key) VALUES (?) ON CONFLICT (key) DO NOTHING`, key); err != nil {
		return fmt.Errorf("task %s: %w", key, err)
	}

	return nil
}

// hqWorkspace is the workspace of the task's planner while it runs in a tab, else "".
func (t *Tasks) hqWorkspace(ctx context.Context, key string) (string, error) {
	s, err := t.sessions.Get(ctx, key)
	if err != nil || s == nil || s.Kind != session.KindPlanner || s.Workspace == "" || !s.Alive() {
		return "", err
	}

	return s.Workspace, nil
}

// Show selects the planner's workspace; withCard opens the card there, or in fallback without a planner tab.
func (t *Tasks) Show(ctx context.Context, key string, withCard bool, fallback string) error {
	ws, err := t.hqWorkspace(ctx, key)
	if err != nil {
		return err
	}

	if ws == "" && !withCard {
		return fmt.Errorf("%w for %s", ErrNoPlannerTab, key)
	}

	if ws == "" {
		ws = fallback
	}

	if withCard {
		if _, serr := os.Stat(t.cardPath(key)); serr != nil {
			return fmt.Errorf("%w for %s", ErrNoCard, key)
		}

		if err := cmux.OpenFile(ctx, ws, t.cardPath(key)); err != nil {
			return err
		}
	}

	return cmux.Select(ctx, ws)
}

// Browse shows url in the planner's workspace, or in fallback without a planner tab.
func (t *Tasks) Browse(ctx context.Context, key, url, open, fallback string) error {
	ws, err := t.hqWorkspace(ctx, key)
	if err != nil {
		return err
	}

	if ws == "" {
		ws = fallback
	}

	// Selecting after a new tab opened would focus the workspace's last tab again.
	if err := cmux.Select(ctx, ws); err != nil {
		return err
	}

	return cmux.BrowseOpening(ctx, ws, url, open)
}

// Console opens a workspace of its own at one of the task's open worktrees.
func (t *Tasks) Console(ctx context.Context, key, repo, branch string) error {
	c, err := t.cards.Read(ctx, key)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(c.Worktrees, func(r card.Row) bool { return r.Repo == repo && r.Branch == branch }) {
		return fmt.Errorf("%w %s %s in %s", ErrNoTree, repo, branch, key)
	}

	_, err = cmux.Create(ctx, &cmux.NewWorkspace{Name: key + " " + repo, Cwd: t.Worktree(repo, branch), Focus: true})

	return err
}

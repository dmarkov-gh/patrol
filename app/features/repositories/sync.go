package repositories

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"patrol/sdk/page"
)

// syncPath is the sidebar's Sync of one folder the board's repo facts list: a checkout is fetched, fast-forwarded and
// refreshed as `repos-sync` does, a worktree with no owner fetched and set up. Any other path is refused.
func (r *Repositories) syncPath(ctx context.Context, path string) error {
	target, found := r.targetOf(path)
	if !found {
		return fmt.Errorf("%q is neither a checkout nor an unowned worktree", filepath.Clean(path))
	}

	if target.Kind == page.SyncWorktree {
		return r.c.Tasks.SyncUnowned(ctx, target.Path)
	}

	return r.syncCheckout(ctx, target.Repo)
}

// targetOf is the sync target at path among the board's repo facts.
func (r *Repositories) targetOf(path string) (target page.SyncTarget, found bool) {
	path = filepath.Clean(path)

	r.h.Board().View(func(b *page.Board) {
		for _, t := range page.SyncTargets(b.RepoFacts) {
			if filepath.Clean(t.Path) == path {
				target, found = t, true

				return
			}
		}
	})

	return target, found
}

// syncCheckout syncs one checkout; its refresh commands run inline when HEAD moved.
func (r *Repositories) syncCheckout(ctx context.Context, repo string) error {
	lines, moved, _, err := r.c.Paths.Sync(ctx, []string{repo})
	if err != nil {
		return err
	}

	if len(lines) > 0 {
		return fmt.Errorf("%s", strings.Join(lines, "; "))
	}

	if len(moved) == 0 {
		return nil
	}

	dir, err := r.c.Paths.Repo(repo)
	if err != nil || !r.c.Tasks.HasRefresh(dir) {
		return err
	}

	return r.c.Tasks.RefreshCheckout(ctx, repo)
}

package repositories

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"patrol/sdk/page"
)

const watchEvery = 5 * time.Second

// repoWatch is the watcher's memory: the stamp each repo was last read at and the changed one seen once.
type repoWatch struct{ seen, pending map[string]string }

// watch re-reads a repo shortly after its worktrees or fetch stamp change, until ctx ends.
func (r *Repositories) watch(ctx context.Context) error {
	w := &repoWatch{seen: map[string]string{}, pending: map[string]string{}}
	tick := time.NewTicker(watchEvery)

	defer tick.Stop()

	for {
		r.watchStep(ctx, w)

		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// watchStep re-reads each repo whose stamp differs from the last read and held for one step; the first step only
// records the stamps.
func (r *Repositories) watchStep(ctx context.Context, w *repoWatch) {
	if r.c.Paths == nil || !r.h.Ready(Name) {
		return
	}

	type watched struct{ repo, dir string }

	var dirs []watched

	r.h.Board().View(func(b *page.Board) {
		for i := range b.RepoFacts {
			if f := &b.RepoFacts[i]; !f.NoCheckout {
				dirs = append(dirs, watched{f.Repo, f.Path})
			}
		}
	})

	var changed []string

	for _, d := range dirs {
		stamp := fingerprint(d.dir)

		old, known := w.seen[d.repo]

		switch {
		case !known:
			w.seen[d.repo] = stamp
		case stamp == old:
			delete(w.pending, d.repo)
		case w.pending[d.repo] == stamp:
			w.seen[d.repo] = stamp

			delete(w.pending, d.repo)

			changed = append(changed, d.repo)
		default:
			w.pending[d.repo] = stamp
		}
	}

	if len(changed) > 0 {
		_ = r.refreshRepos(ctx, changed...)
	}
}

// fingerprint stamps what a worktree change or a fetch touches in the checkout at dir, with no git: the worktrees'
// entries, FETCH_HEAD and the HEAD log. Not .git itself, which any lock file touches.
func fingerprint(dir string) string {
	git := filepath.Join(dir, ".git")
	files := []string{filepath.Join(git, "worktrees"), filepath.Join(git, "FETCH_HEAD"), filepath.Join(git, "logs", "HEAD")}

	if entries, err := os.ReadDir(filepath.Join(git, "worktrees")); err == nil {
		for _, e := range entries {
			files = append(files, filepath.Join(git, "worktrees", e.Name(), "gitdir"), filepath.Join(git, "worktrees", e.Name(), "HEAD"))
		}
	}

	var b strings.Builder

	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			fmt.Fprintf(&b, "%s:%d:%d;", f, st.ModTime().UnixNano(), st.Size())
		}
	}

	return b.String()
}

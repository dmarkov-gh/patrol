package partflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/internal/devkube"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// claimFresh is how long a claim's read of the worktree and the cluster stands.
const claimFresh = time.Minute

// claimRead is what a part's claim needs from outside the tick.
type claimRead struct {
	at     time.Time
	target DevkubeTarget
	skip   string
	err    error
	svc    string // the service of the part's own worktree, for the step's prompt
	// changed and changedErr are the part's changed files, for the step's prompt.
	changed    []string
	changedErr error
	ns         devkube.NamespaceState
	nsErr      error
	flying     bool
	host       bool // patrol makes, or made, the host or UI worktree of the part's lease
}

// ClaimWaits says ClaimDevkube cannot run yet, and starts the read it needs outside the tick.
func (f *Flow) ClaimWaits(ctx context.Context, i *tracker.Item) bool {
	if r := f.claims[i.ID]; r != nil && (r.flying || time.Since(r.at) < claimFresh) {
		return r.flying
	}

	item := *i

	var got claimRead

	f.claims[item.ID] = &claimRead{flying: true}

	started := f.h.Aside(ctx, fmt.Sprintf("devkube claim #%d", item.ID), func(wctx context.Context) error {
		got.target, got.skip, got.err = f.DevkubeTarget(wctx, &item)
		if got.err == nil && got.skip == "" {
			got.ns, got.nsErr = f.kube.Namespace(wctx, got.target.Kctx, got.target.NS)
			got.svc = f.devkubeService(wctx, got.target.WT)
			got.changed, _, got.changedErr = f.State(wctx, &item)
		}

		return nil
	}, func(context.Context, error) {
		got.at = time.Now()
		f.claims[item.ID] = &got
		f.h.Wake()
	})
	if !started {
		delete(f.claims, item.ID)
	}

	return true
}

// makeUI makes the task's released UI worktree anew in the UI repo, so it stands on origin's default branch; a failure
// leaves none, but a leftover branch with own commits is left as it is, worktree included.
func (f *Flow) makeUI(ctx context.Context, repo, task string) error {
	branch := tracker.HostBranch(task)
	if err := f.ownCommits(ctx, repo, branch); err != nil {
		return err
	}

	if err := f.removeUI(ctx, repo, task); err != nil {
		return err
	}

	_, _, behind, err := f.worktrees.CreateWorktree(ctx, repo, branch)
	if err == nil && behind > 0 {
		err = fmt.Errorf("%w: the branch %s left in %s lacks %d commits of the default branch", devkube.ErrArg, branch, repo, behind)
	}

	if err != nil {
		return errors.Join(err, f.removeUI(context.WithoutCancel(ctx), repo, task))
	}

	return nil
}

// ownCommits refuses a local branch of repo that holds commits the default branch lacks; it must run before removeUI,
// whose `branch -d` deletes a branch merged into its upstream.
func (f *Flow) ownCommits(ctx context.Context, repo, branch string) error {
	repoDir, err := f.h.Paths().Repo(repo)
	if err != nil {
		return err
	}

	ref := "refs/heads/" + branch
	if _, err = proc.Git(ctx, repoDir, "rev-parse", "-q", "--verify", ref); err != nil {
		return nil //nolint:nilerr // no such branch
	}

	n, err := proc.Git(ctx, repoDir, "rev-list", "--count", "refs/remotes/origin/HEAD.."+ref)
	if err != nil {
		return fmt.Errorf("commits of the branch %s in %s: %w", branch, repo, err)
	}

	if n != "0" {
		return fmt.Errorf("%w: the branch %s left in %s holds %s commits the default branch lacks", devkube.ErrArg, branch, repo, n)
	}

	return nil
}

// makeHost makes the released UI or host worktree of the lease the part took, outside the tick.
func (f *Flow) makeHost(ctx context.Context, i *tracker.Item, r *claimRead, stages map[string]string) error {
	id, task, kctx, ns, ui := i.ID, i.Task, r.target.Kctx, r.target.NS, r.target.UI
	repo := cmp.Or(ui, f.devCfg.Hosts[i.Repo].Repo)
	r.flying, r.host = true, true
	f.claims[id] = r

	started := f.h.Aside(ctx, fmt.Sprintf("devkube host #%d", id), func(wctx context.Context) error {
		if ui != "" {
			return f.makeUI(wctx, ui, task)
		}

		_, _, _, err := f.worktrees.CreateWorktree(wctx, repo, tracker.HostBranch(task))

		return err
	}, func(dctx context.Context, cerr error) {
		if cerr == nil {
			r.flying, r.at = false, time.Now()

			f.h.Wake()

			return
		}

		delete(f.claims, id)

		if err := f.hostFailed(dctx, id, task, kctx, ns, fmt.Errorf("%s: %w", repo, cerr)); err != nil {
			f.h.Errorf(dctx, "runner-devkube", err, "runner: %v", err)
		}
	})
	if started {
		return nil
	}

	delete(f.claims, id)

	_, err := f.leases.Release(ctx, kctx, ns, task, id, stages)

	return err
}

// hostFailed frees the lease of a part whose worktree was not made (cerr opens with its repo) and, unless a stop cut
// it, blocks the step.
func (f *Flow) hostFailed(ctx context.Context, id int64, task, kctx, ns string, cerr error) error {
	_, stages, serr := f.kube.LeaseStale(ctx)
	_, rerr := f.leases.Release(ctx, kctx, ns, task, id, stages)
	err := errors.Join(serr, rerr)

	if errors.Is(cerr, proc.ErrStopped) || !f.waitsForDevkube(ctx, id) {
		return err
	}

	i, gerr := f.db().Get(ctx, id)
	if gerr != nil {
		return errors.Join(err, gerr)
	}

	return errors.Join(err, f.endDevkube(ctx, &i, tracker.ResBlocked, "patrol could not make the worktree of "+cerr.Error()))
}

// hostPending says the part's lease waits for its host worktree or for the claim that follows it.
func (f *Flow) hostPending(ctx context.Context, part int64) bool {
	r := f.claims[part]

	return r != nil && r.host && (r.flying || time.Since(r.at) < claimFresh && f.waitsForDevkube(ctx, part))
}

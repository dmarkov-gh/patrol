package land

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/checkout"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

var (
	ErrNotMain    = errors.New("the root checkout is not on main")
	ErrConflict   = errors.New("the issue branch does not rebase onto main")
	ErrMoved      = errors.New("main moved: the issue branch was rebased and needs its checks again")
	ErrNestedRepo = errors.New("the issue branch adds a nested repo as a gitlink")

	// ErrQueued is a land that waits while another issue is on the land path.
	ErrQueued = errors.New("another issue is on the land path")
	// ErrStale is a land of a change or base the checks did not pass on.
	ErrStale = errors.New("the worktree differs from what the checks passed on")
	// ErrHeld is a land of the deputy's Land while a deputy hold is on the issue.
	ErrHeld = errors.New("the deputy's Land is held")
)

// ConflictError is a rebase onto main that left conflict markers in the worktree.
type ConflictError struct{ Files []string }

func (e *ConflictError) Error() string {
	return ErrConflict.Error() + ": " + strings.Join(e.Files, ", ")
}

func (*ConflictError) Unwrap() error { return ErrConflict }

// Commit squashes the worktree onto main, then commits its local/ edits; main having moved it rebases and returns
// ErrMoved, a change or base other than checked's lands nothing: ErrStale, and a held deputy's Land: ErrHeld.
func (r *Land) Commit(ctx context.Context, id int64, subject string, checked *tracker.Step) (string, error) {
	unlock, err := r.host.LockMain()
	if err != nil {
		return "", err
	}
	defer unlock()

	if rerr := r.landReady(ctx, id); rerr != nil {
		return "", rerr
	}

	if cerr := r.checkLandConfig(ctx, id); cerr != nil {
		return "", cerr
	}

	edits, err := r.host.LocalEdits(ctx, id)
	if err != nil {
		return "", err
	}

	empty, err := r.stagedAsChecked(ctx, id, edits, checked)
	if err != nil {
		return "", err
	}

	if uerr := r.checkProposed(ctx, id, nil); uerr != nil {
		return "", uerr
	}

	if herr := r.host.DeputyHeld(ctx, id); herr != nil {
		return "", herr
	}

	switch {
	case len(edits) > 0:
		return r.landBoth(ctx, id, subject, edits, empty)
	case empty:
		return proc.Git(ctx, r.paths.Root, "rev-parse", "--short", mainBranch)
	}

	return r.LandMain(ctx, id, subject)
}

// checkLandConfig runs landCheck; its failure is a ConfigError unless it is ErrStale or ctx ended.
func (r *Land) checkLandConfig(ctx context.Context, id int64) error {
	err := r.lands.Check(ctx, id, r.host.Worktree(id))
	if err != nil && !errors.Is(err, ErrStale) && ctx.Err() == nil {
		return &ConfigError{Err: err}
	}

	return err
}

// stagedAsChecked stages the worktree and returns ErrStale unless its change with edits and its base are those of
// checked; unmerged files are refused unstaged. empty: the worktree's own files change nothing.
func (r *Land) stagedAsChecked(ctx context.Context, id int64, edits []LocalEdit, checked *tracker.Step) (empty bool, err error) {
	wt := r.host.Worktree(id)

	if files := r.Unmerged(ctx, wt); len(files) > 0 {
		return false, fmt.Errorf("%w: unmerged %s", ErrStale, strings.Join(files, ", "))
	}

	files, tree, err := r.host.LaneChange(ctx, wt, edits)
	if err != nil {
		return false, err
	}

	base, err := r.host.LaneBase(ctx, wt)
	if err != nil {
		return false, err
	}

	switch {
	case checked == nil:
		return false, fmt.Errorf("%w: no passed checks step", ErrStale)
	case checked.Tree != tree:
		return false, fmt.Errorf("%w: tree %s, checked %s", ErrStale, tree, checked.Tree)
	case checked.Base != base:
		return false, fmt.Errorf("%w: base %s, checked %s", ErrStale, base, checked.Base)
	}

	return len(files) == 0, nil
}

// landReady refuses a land while another issue holds the land ticket or the root checkout is off main.
func (r *Land) landReady(ctx context.Context, id int64) error {
	if r.Queued(id) {
		return ErrQueued
	}

	branch, err := proc.ShortSymref(ctx, r.paths.Root, "HEAD")
	if err != nil {
		return err
	}

	if branch != mainBranch {
		return fmt.Errorf("%w (%s)", ErrNotMain, branch)
	}

	return nil
}

// landBoth lands the staged worktree on main unless empty, then the local/ edits; the live local/ files are checked first.
func (r *Land) landBoth(ctx context.Context, id int64, subject string, edits []LocalEdit, empty bool) (string, error) {
	if !r.lands.LocalRepo() {
		return "", ErrNoLocalRepo
	}

	if err := r.host.CheckLocalLive(ctx, id, edits); err != nil {
		return "", err
	}

	var sha string

	if !empty {
		var err error
		if sha, err = r.LandMain(ctx, id, subject); err != nil {
			return "", err
		}
	}

	full, err := r.mainLanded(ctx, id)
	if err != nil {
		return "", err
	}

	if sha == "" && full != "" {
		sha = r.shortCommit(ctx, full)
	}

	local, err := r.landLocalResumable(ctx, id, edits, subject)
	if err != nil {
		return "", err
	}

	if serr := r.storeLocalLanded(ctx, id, full, local); serr != nil {
		return "", serr
	}

	if sha == "" && local == "" {
		return r.shortCommit(ctx, mainBranch), nil
	}

	return cmp.Or(sha, engine.LocalSHAPrefix+local), nil
}

// storeLocalLanded stores the land's local/ commit after its main commit full, "" for none.
func (r *Land) storeLocalLanded(ctx context.Context, id int64, full, local string) error {
	if err := r.t.SetLandIntent(ctx, tracker.LandIntent{Item: id, Phase: tracker.LandPhaseLocal, SHA: full, Local: local}); err != nil {
		return err
	}

	return r.fault("land-local")
}

// LandMain commits the worktree's staged change and fast-forwards main, the root being on main under the lock.
func (r *Land) LandMain(ctx context.Context, id int64, subject string) (string, error) {
	wt := r.host.Worktree(id)

	err := r.host.CommitMove(ctx, id, wt, subject)
	if err != nil {
		return "", err
	}

	if _, err = proc.Git(ctx, wt, "merge-base", "--is-ancestor", mainBranch, "HEAD"); err != nil {
		if merr := r.host.RebaseMove(ctx, id, wt); merr != nil {
			return "", merr
		}
	}

	return r.forwardMain(ctx, id)
}

// forwardMain fast-forwards main to the lane's tip, merging the very commit the names check passed.
func (r *Land) forwardMain(ctx context.Context, id int64) (string, error) {
	tip, err := proc.Git(ctx, r.paths.Root, "rev-parse", "--verify", r.host.Branch(id)+"^{commit}")
	if err != nil {
		return "", err
	}

	if gerr := r.refuseGitlinks(ctx, tip); gerr != nil {
		return "", gerr
	}

	if nerr := r.lands.Names(ctx, NamesCommit, tip); nerr != nil {
		return "", nerr
	}

	err = r.t.SetLandMove(ctx, id, "fast-forwarding main")
	if err != nil {
		return "", err
	}

	if merr := r.mergeTip(ctx, id, tip); merr != nil {
		return "", merr
	}

	return proc.Git(ctx, r.paths.Root, "rev-parse", "--short", "HEAD")
}

// mergeTip fast-forwards main to tip, the land intent stored first; a failed merge main lacks the tip of drops it.
func (r *Land) mergeTip(ctx context.Context, id int64, tip string) error {
	if err := r.t.SetLandIntent(ctx, tracker.LandIntent{Item: id, Phase: tracker.LandPhaseMain, SHA: tip}); err != nil {
		return err
	}

	if err := r.clearSentBack(id); err != nil {
		return err
	}

	if err := r.fault("land-forward"); err != nil {
		return err
	}

	if _, err := proc.Git(ctx, r.paths.Root, "merge", "--quiet", "--ff-only", tip); err != nil {
		if in, ierr := r.tipInMain(ctx, tip); ierr == nil && !in {
			err = errors.Join(err, r.t.ClearLandIntent(ctx, id))
		}

		return err
	}

	return r.fault("land-forwarded")
}

// refuseGitlinks refuses a tip that adds or changes a gitlink against main: git run in the root would enter that repo.
func (r *Land) refuseGitlinks(ctx context.Context, tip string) error {
	// The flag overrides .gitmodules and diff.ignoreSubmodules, which can hide a gitlink.
	out, err := proc.Git(ctx, r.paths.Root, "diff-tree", "-r", noRenames, "--ignore-submodules=none", mainBranch, tip)
	if err != nil {
		return err
	}

	var links []string

	// A line is `:OLDMODE NEWMODE OLDSHA NEWSHA STATUS\tPATH`.
	for _, line := range flow.NonEmpty(out) {
		meta, path, _ := strings.Cut(line, "\t")
		if f := strings.Fields(meta); len(f) > 1 && f[1] == "160000" {
			links = append(links, path)
		}
	}

	if len(links) > 0 {
		return fmt.Errorf("%w: %s", ErrNestedRepo, strings.Join(links, ", "))
	}

	return nil
}

// BatchBranch is the branch of the land batch's worktree.
const BatchBranch = "steward-batch"

var errPickMessage = errors.New("a hook rewrote the message of a land batch pick")

// BatchDir is the land batch's worktree.
func BatchDir(work string) string { return filepath.Join(work, "issues", "batch") }

// cutBatch removes a leftover batch worktree and adds a new one at main's head.
func (r *Land) cutBatch(ctx context.Context) (wt, base string, err error) {
	if rerr := r.RemoveBatch(ctx); rerr != nil {
		return "", "", rerr
	}

	wt = BatchDir(r.paths.Work)
	if err = os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		return "", "", fmt.Errorf("batch dir: %w", err)
	}

	if base, err = r.host.MainHead(ctx); err != nil {
		return "", "", err
	}

	if err = checkout.Add(ctx, r.paths.Root, wt, checkout.ResetBranch, BatchBranch, base); err != nil {
		return "", "", fmt.Errorf("batch worktree: %w", err)
	}

	return wt, base, nil
}

// SquashCommit is the lane's change as one commit on its fork from main, made on the lane's branch through the hooks
// with subject; HEAD, index and files end as they were.
func (r *Land) SquashCommit(ctx context.Context, id int64, subject string) (sha, fork string, err error) {
	wt := r.host.Worktree(id)

	env, cleanup, err := engine.ScratchIndex(ctx, wt)
	if err != nil {
		return "", "", err
	}

	defer cleanup()

	// A land batch moves main without land, so its pick refuses here too.
	if uerr := r.checkProposed(ctx, id, env); uerr != nil {
		return "", "", uerr
	}

	if fork, err = r.host.LaneBase(ctx, wt); err != nil {
		return "", "", err
	}

	pull, err := r.host.Pull(ctx, id)
	if err != nil {
		return "", "", err
	}

	head, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}

	defer func() {
		_, rerr := proc.Git(context.WithoutCancel(ctx), wt, "reset", "--quiet", "--soft", head)
		err = errors.Join(err, rerr)
	}()

	if _, err = proc.Git(ctx, wt, "reset", "--quiet", "--soft", fork); err != nil {
		return "", "", err
	}

	// An empty change still commits: its pick fails and it lands alone.
	args := append([]string{"commit", "--quiet", "--allow-empty", "-m", subject}, PullAuthor(pull)...)
	if _, err = proc.GitEnv(ctx, wt, append(proc.Unsigned(), env...), args...); err != nil {
		return "", "", err
	}

	sha, err = proc.Git(ctx, wt, "rev-parse", "HEAD")

	return sha, fork, err
}

// pickInto cherry-picks sha onto the batch worktree; a pick that conflicts or comes out empty is aborted: false. A
// picked message other than sha's is an error.
func pickInto(ctx context.Context, wt, sha string) (bool, error) {
	_, err := proc.GitEnv(ctx, wt, proc.Unsigned(), "cherry-pick", "--no-rerere-autoupdate", sha)
	if err == nil {
		return true, sameMessage(ctx, wt, sha)
	}

	if _, aerr := proc.Git(ctx, wt, "cherry-pick", "--abort"); aerr != nil {
		return false, err
	}

	return false, nil
}

// sameMessage is errPickMessage unless the batch worktree's HEAD has the message of sha.
func sameMessage(ctx context.Context, wt, sha string) error {
	want, err := proc.Git(ctx, wt, "log", "-1", "--format=%B", sha)
	if err != nil {
		return err
	}

	got, err := proc.Git(ctx, wt, "log", "-1", "--format=%B", "HEAD")
	if err != nil {
		return err
	}

	if got != want {
		return fmt.Errorf("%w: %q, want %q", errPickMessage, got, want)
	}

	return nil
}

// forwardBatch fast-forwards main to the batch tip, main being the tip's base under the lock; each member's land move
// says so first.
func (r *Land) forwardBatch(ctx context.Context, b *Batch) error {
	head, err := r.host.MainHead(ctx)
	if err != nil {
		return err
	}

	if head != b.base {
		return fmt.Errorf("%w: main %s, batch base %s", ErrMoved, head, b.base)
	}

	for k := range b.members {
		if merr := r.t.SetLandMove(ctx, b.members[k].in.Item.ID, "fast-forwarding main with its batch"); merr != nil {
			return merr
		}
	}

	if _, err = proc.Git(ctx, r.paths.Root, "merge", "--quiet", "--ff-only", b.tip); err != nil {
		return err
	}

	return r.fault("forwarded")
}

// RemoveBatch removes the batch worktree and branch, whatever is left of them.
func (r *Land) RemoveBatch(ctx context.Context) error {
	wt := BatchDir(r.paths.Work)

	known, err := checkout.Registered(ctx, r.paths.Root, wt)
	if err != nil {
		return err
	}

	if known {
		if err = checkout.Discard(ctx, r.paths.Root, wt); err != nil {
			return fmt.Errorf("batch worktree: %w", err)
		}
	}

	if err = os.RemoveAll(wt); err != nil {
		return fmt.Errorf("batch worktree: %w", err)
	}

	if err = checkout.Prune(ctx, r.paths.Root); err != nil {
		return fmt.Errorf("batch worktree: %w", err)
	}

	if _, err := proc.VerifyRef(ctx, r.paths.Root, "refs/heads/"+BatchBranch); err == nil {
		if _, err = proc.Git(ctx, r.paths.Root, "branch", "-D", BatchBranch); err != nil {
			return fmt.Errorf("batch branch: %w", err)
		}
	}

	return nil
}

func buildFile(p string) bool {
	switch filepath.Base(p) {
	case "go.mod", "go.sum", "Makefile":
		return true
	case "package.json", "package-lock.json":
		return strings.HasPrefix(p, "ui/")
	}

	return false
}

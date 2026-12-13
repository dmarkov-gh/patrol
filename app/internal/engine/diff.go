package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// Lane is the issue's preview and write-gate name: its worktree sits where the coder gate and the previews look.
func Lane(id int64) string { return "i" + strconv.FormatInt(id, 10) }

// ReviewedRef points at a commit of an issue worktree's tree as its newest review round read it.
func ReviewedRef(id int64) string { return "refs/patrol/reviewed/" + Lane(id) }

// PartReviewedRef is a part's ReviewedRef; git drops a per-worktree ref with its worktree.
const PartReviewedRef = "refs/worktree/patrol-reviewed"

func ReviewedRefOf(i *tracker.Item) string {
	if i.Kind == tracker.KindPart {
		return PartReviewedRef
	}

	return ReviewedRef(i.ID)
}

// ReviewedSubject is the subject of the commit the reviewed ref points at, naming the review step.
func ReviewedSubject(step int64) string { return "review #" + strconv.FormatInt(step, 10) }

// ReviewedBy says the item's reviewed ref points at the snapshot of the given review step.
func (r *Engine) ReviewedBy(ctx context.Context, i *tracker.Item, step int64) bool {
	subject, err := proc.Git(ctx, r.Checkout(i.Kind).Dir(i), "log", "-1", "--format=%s", ReviewedRefOf(i))

	return err == nil && subject == ReviewedSubject(step)
}

// ScratchTree is the tree of the worktree as it stands, taken through a copy of its index.
func ScratchTree(ctx context.Context, wt string) (string, error) {
	env, cleanup, err := ScratchIndex(ctx, wt)
	if err != nil {
		return "", err
	}

	defer cleanup()

	return proc.GitEnv(ctx, wt, env, "write-tree")
}

// ScratchIndex is the env naming a copy of the worktree's index with the whole worktree added, until cleanup.
func ScratchIndex(ctx context.Context, wt string) (env []string, cleanup func(), err error) {
	index, err := proc.Git(ctx, wt, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return nil, nil, err
	}

	dir, err := os.MkdirTemp("", "patrol-index-")
	if err != nil {
		return nil, nil, fmt.Errorf("scratch index: %w", err)
	}

	cleanup = func() { _ = os.RemoveAll(dir) }

	scratch := filepath.Join(dir, "index")
	if err = copyKeepingTime(index, scratch); err != nil {
		cleanup()

		return nil, nil, fmt.Errorf("scratch index: %w", err)
	}

	env = []string{"GIT_INDEX_FILE=" + scratch}
	if _, err = proc.GitEnv(ctx, wt, env, "add", "-A"); err != nil {
		cleanup()

		return nil, nil, err
	}

	return env, cleanup, nil
}

// copyKeepingTime keeps the mtime: an index copy newer than its source makes git trust a racily clean entry.
func copyKeepingTime(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err //nolint:wrapcheck // the caller wraps
	}

	data, err := os.ReadFile(from)
	if err != nil {
		return err //nolint:wrapcheck // the caller wraps
	}

	if err := os.WriteFile(to, data, 0o600); err != nil { //nolint:gosec // our own temp dir
		return err //nolint:wrapcheck // the caller wraps
	}

	return os.Chtimes(to, info.ModTime(), info.ModTime()) //nolint:wrapcheck // the caller wraps
}

// MarkReviewed points the item's reviewed ref at a commit of its worktree's tree; a part's index stays as it is.
func (r *Engine) MarkReviewed(ctx context.Context, i *tracker.Item, step int64) error {
	sha, err := r.ReviewedCommit(ctx, i, step)
	if err != nil {
		return err
	}

	return r.PinReviewed(ctx, i, sha)
}

// ReviewedCommit commits the worktree's tree as review step read it, moving no ref; a part's index stays as it is.
func (r *Engine) ReviewedCommit(ctx context.Context, i *tracker.Item, step int64) (string, error) {
	wt := r.Checkout(i.Kind).Dir(i)

	var (
		tree string
		err  error
	)

	if i.Kind == tracker.KindPart {
		tree, err = ScratchTree(ctx, wt)
	} else if _, err = proc.Git(ctx, wt, "add", "-A"); err == nil {
		tree, err = proc.Git(ctx, wt, "write-tree")
	}

	if err != nil {
		return "", err
	}

	return proc.GitEnv(ctx, wt, proc.Unsigned(), "commit-tree", tree, "-m", ReviewedSubject(step))
}

// PinReviewed points the item's reviewed ref at sha.
func (r *Engine) PinReviewed(ctx context.Context, i *tracker.Item, sha string) error {
	_, err := proc.Git(ctx, r.Checkout(i.Kind).Dir(i), "update-ref", ReviewedRefOf(i), sha)

	return err
}

// NoRenames keeps git from pairing a delete and an add as a rename.
const NoRenames = "--no-renames"

// LocalSHAPrefix starts the landed id of a change that made a local/ commit and no patrol one.
const LocalSHAPrefix = "local:"

// ItemDir holds an item's step logs and shots.
func (r *Engine) ItemDir(id int64) string { return tracker.ItemDir(r.paths.Work, id) }

// TreeDiff is the files changed against base and the patch of the change; cached reads the index, else the tree.
func (r *Engine) TreeDiff(ctx context.Context, wt, base string, cached bool) (changed []string, diff string, err error) {
	if !cached {
		return runTreeDiff(ctx, wt, base, false)
	}

	stamp, stamped := proc.IndexStamp(wt)
	if d, ok := r.seenIndexDiff(wt, stamp, base); ok && stamped {
		return slices.Clone(d.changed), d.diff, nil
	}

	if changed, diff, err = runTreeDiff(ctx, wt, base, true); err != nil {
		return nil, "", err
	}

	// An index rewritten while git read it is not cached: the stamp must name what git saw.
	if after, ok := proc.IndexStamp(wt); stamped && ok && after == stamp {
		r.indexDiffs.Store(wt, indexDiff{stamp: stamp, base: base, changed: slices.Clone(changed), diff: diff})
	}

	return changed, diff, nil
}

// RawDiff is the files git diff names for revs, unquoted, and the patch, the one changeHash reads.
func RawDiff(ctx context.Context, wt string, revs ...string) (changed []string, diff string, err error) {
	args := []string{"diff", NoRenames, "--raw", "-z", "-p", "--binary"}

	rest, err := proc.GitRaw(ctx, wt, append(args, revs...)...)
	if err != nil {
		return nil, "", err
	}

	// A NUL ends each :meta and path; an empty field then starts the patch, which may hold NULs of its own.
	for strings.HasPrefix(rest, ":") {
		_, tail, metaOK := strings.Cut(rest, "\x00")
		name, tail, nameOK := strings.Cut(tail, "\x00")

		if !metaOK || !nameOK {
			return nil, "", fmt.Errorf("git diff --raw -z: cut off at %q", rest)
		}

		changed, rest = append(changed, name), tail
	}

	return changed, strings.TrimSpace(strings.TrimPrefix(rest, "\x00")), nil
}

func (r *Engine) seenIndexDiff(wt, stamp, base string) (indexDiff, bool) {
	v, ok := r.indexDiffs.Load(wt)
	if !ok {
		return indexDiff{}, false
	}

	d, ok := v.(indexDiff)

	return d, ok && d.stamp == stamp && d.base == base
}

// indexDiff is what TreeDiff read from an index, as its stamp names it, against base.
type indexDiff struct {
	stamp, base, diff string
	changed           []string
}

func runTreeDiff(ctx context.Context, wt, base string, cached bool) (changed []string, diff string, err error) {
	if cached {
		return RawDiff(ctx, wt, "--cached", base)
	}

	return RawDiff(ctx, wt, base)
}

// Unmerged are the worktree's files the index holds unmerged.
func (r *Engine) Unmerged(ctx context.Context, wt string) []string {
	stamp, stamped := proc.IndexStamp(wt)
	if files, ok := r.seenUnmerged(wt, stamp); ok && stamped {
		return files
	}

	out, err := proc.GitRaw(ctx, wt, "diff", "--name-only", "-z", "--diff-filter=U")
	if err != nil {
		return nil
	}

	var files []string

	for p := range strings.SplitSeq(out, "\x00") {
		if p != "" {
			files = append(files, p)
		}
	}

	// An index rewritten while git read it is not cached: the stamp must name what git saw.
	if after, ok := proc.IndexStamp(wt); stamped && ok && after == stamp {
		r.unmergedSeen.Store(wt, indexFiles{stamp: stamp, files: slices.Clone(files)})
	}

	return files
}

// SeenMerged records that the worktree's index at stamp holds no unmerged file.
func (r *Engine) SeenMerged(wt, stamp string) { r.unmergedSeen.Store(wt, indexFiles{stamp: stamp}) }

func (r *Engine) seenUnmerged(wt, stamp string) ([]string, bool) {
	v, ok := r.unmergedSeen.Load(wt)
	if !ok {
		return nil, false
	}

	seen, ok := v.(indexFiles)
	if !ok || seen.stamp != stamp {
		return nil, false
	}

	return slices.Clone(seen.files), true
}

// indexFiles is what Unmerged found for an index as its stamp names it.
type indexFiles struct {
	stamp string
	files []string
}

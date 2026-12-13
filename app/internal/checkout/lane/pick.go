package lane

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proc"
)

var errCherryConflict = errors.New("cherry-pick left conflicts")

// oneParent is the field count of rev-list --parents for a commit with one parent: its id and the parent's.
const oneParent = 2

// pickFields counts the fields of the log format withoutPaths reads.
const pickFields = 5

// CherryPick applies sha to wt, after the refusals, as one unsigned commit with its author and a trailer naming sha.
// A conflict leaves markers and unmerged index entries without a cherry-pick state.
func CherryPick(ctx context.Context, wt, sha string, skipProtected bool, held func(string) bool) ([]string, error) {
	oid, skipped, err := checkCherryPick(ctx, wt, sha, skipProtected, held)
	if err != nil {
		return nil, err
	}

	root, err := openRealRoot(wt)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	return pickChecked(ctx, root, wt, oid, skipped, held)
}

// pickChecked merges without touching the worktree and checks every written path and parent before any change, then
// writes below root, fills the index and commits unless the merge conflicts.
func pickChecked(ctx context.Context, root *os.Root, wt, oid string, skipped []string, held func(string) bool) ([]string, error) {
	pick, next, notes, err := pickSource(ctx, wt, oid, skipped)
	if err != nil {
		return nil, err
	}

	m, err := mergePick(ctx, wt, pick)
	if err != nil {
		return nil, err
	}

	err = writePick(ctx, root, wt, m, held)
	if err != nil {
		return nil, err
	}

	if len(m.conflicts) > 0 {
		lines := slices.Concat(notes, []string{"conflicts in:"}, m.conflicts, []string{"resolve them, then git add and " + next})

		return lines, fmt.Errorf("%w: %s", errCherryConflict, strings.Join(m.conflicts, ", "))
	}

	err = pickCommit(ctx, wt, pick, len(skipped) == 0)
	if err != nil {
		return nil, err
	}

	head, err := proc.Git(ctx, wt, "log", "-1", "--format=%h %s")
	if err != nil {
		return nil, err
	}

	return append([]string{head}, notes...), nil
}

// pickSource is the commit to merge for oid, the command that finishes a conflicted pick and a line per skipped path.
func pickSource(ctx context.Context, wt, oid string, skipped []string) (pick, next string, notes []string, err error) {
	if len(skipped) == 0 {
		return oid, "git commit", nil, nil
	}

	if pick, err = withoutPaths(ctx, wt, oid, skipped); err != nil {
		return "", "", nil, err
	}

	for _, p := range skipped {
		notes = append(notes, "skipped protected path, left as in HEAD: "+p)
	}

	return pick, "git commit -C " + pick, notes, nil
}

// writePick checks every path m's tree changes and its parents before any change, then writes the changes below root
// and fills the index.
func writePick(ctx context.Context, root *os.Root, wt string, m pickMerge, held func(string) bool) error {
	changes, err := pickChanges(ctx, wt, m.tree)
	if err != nil {
		return err
	}

	err = checkPickPaths(changes, held)
	if err != nil {
		return err
	}

	writes := make([]treeEntry, 0, len(changes))
	gone := map[string]bool{}

	for _, c := range changes {
		if c.new.mode != modeNone {
			writes = append(writes, c.new)
		} else {
			gone[c.path] = true
		}
	}

	data, err := entryBytes(ctx, wt, m.tree, writes)
	if err != nil {
		return err
	}

	for _, c := range changes {
		if err := checkParents(root, c.path, gone); err != nil {
			return err
		}
	}

	if err := applyPick(root, changes, writes, data); err != nil {
		return err
	}

	return pickIndex(ctx, wt, m)
}

// pickMerge is the tree merge-tree wrote for a pick, the stage entries of its conflicts and the conflicted paths.
type pickMerge struct {
	tree      string
	stages    []string
	conflicts []string
}

// mergePick merges pick onto HEAD with pick's parent, or the empty tree, as base; it writes only objects.
func mergePick(ctx context.Context, wt, pick string) (pickMerge, error) {
	var m pickMerge

	base, err := pickBase(ctx, wt, pick)
	if err != nil {
		return m, err
	}

	label, err := proc.Git(ctx, wt, "rev-parse", "--short", pick)
	if err != nil {
		return m, err
	}

	out, code, err := gitIO(ctx, wt, nil, nil, "merge-tree", "--write-tree", "-z", "--no-messages",
		"--merge-base="+base, "HEAD", label)
	if err != nil && code != 1 {
		return m, err
	}

	recs := strings.Split(string(out), "\x00")
	m.tree = recs[0]

	for _, rec := range recs[1:] {
		if _, name, ok := strings.Cut(rec, "\t"); ok {
			m.stages = append(m.stages, rec)

			if !slices.Contains(m.conflicts, name) {
				m.conflicts = append(m.conflicts, name)
			}
		}
	}

	if m.tree == "" || (code == 1) != (len(m.conflicts) > 0) {
		return m, fmt.Errorf("%w: merge-tree of %s: %q", errGitCall, pick, out)
	}

	return m, nil
}

// pickBase is pick's parent, or the empty tree for a root commit.
func pickBase(ctx context.Context, wt, pick string) (string, error) {
	parents, err := proc.Git(ctx, wt, "rev-list", "--parents", "-n1", pick)
	if err != nil {
		return "", err
	}

	if f := strings.Fields(parents); len(f) == oneParent {
		return f[1], nil
	}

	return proc.Git(ctx, wt, "hash-object", "-t", "tree", os.DevNull)
}

// treeChange is one path whose entry differs between HEAD and a tree; an absent side has modeNone.
type treeChange struct {
	path     string
	old, new treeEntry
}

// pickChanges are the paths whose entry tree changes against HEAD, in git's order.
func pickChanges(ctx context.Context, wt, tree string) ([]treeChange, error) {
	out, err := gitRaw(ctx, wt, "diff-tree", "-r", "-z", "--no-renames", "HEAD", tree)
	if err != nil {
		return nil, err
	}

	recs := strings.Split(string(out), "\x00")

	var changes []treeChange

	for i := 0; i+1 < len(recs); i += 2 {
		f := strings.Fields(strings.TrimPrefix(recs[i], ":"))
		if len(f) != diffFields {
			return nil, fmt.Errorf("%w: diff-tree record %q", errGitCall, recs[i])
		}

		p := recs[i+1]
		changes = append(changes, treeChange{path: p, old: treeEntry{p, f[0], f[2]}, new: treeEntry{p, f[1], f[3]}})
	}

	return changes, nil
}

// checkPickPaths refuses a change to a held path or one under .git, renamed paths the merge chose included.
func checkPickPaths(changes []treeChange, held func(string) bool) error {
	for _, c := range changes {
		if held(c.path) || hasDotGit(c.path) {
			return fmt.Errorf("%w: the pick writes protected path %s", ErrUsage, c.path)
		}
	}

	return nil
}

// applyPick deletes the removed entries, deepest first with the parents they empty, then writes each entry of writes.
func applyPick(root *os.Root, changes []treeChange, writes []treeEntry, data [][]byte) error {
	var gone []treeChange

	for _, c := range changes {
		if c.new.mode == modeNone {
			gone = append(gone, c)
		}
	}

	slices.SortStableFunc(gone, func(a, b treeChange) int {
		return strings.Count(b.path, "/") - strings.Count(a.path, "/")
	})

	for i := range gone {
		if err := removeGone(root, &gone[i]); err != nil {
			return err
		}
	}

	for i, e := range writes {
		if err := placeEntry(root, e, data[i]); err != nil {
			return fmt.Errorf("worktree cherry-pick: %w", err)
		}
	}

	return nil
}

// removeGone deletes c's path through its real parents and prunes the parents it empties; a populated gitlink stays.
func removeGone(root *os.Root, c *treeChange) error {
	dir, err := presentParent(root, c.path)
	if err != nil || dir == nil {
		return err
	}

	err = dir.Remove(path.Base(c.path))
	closeParent(root, dir)

	if err != nil && !errors.Is(err, os.ErrNotExist) && c.old.mode != gitModeSub {
		return fmt.Errorf("worktree cherry-pick: %w", err)
	}

	pruneParents(root, c.path)

	return nil
}

// pickIndex gives the index m's tree, each conflicted path at its stages instead.
func pickIndex(ctx context.Context, wt string, m pickMerge) error {
	if _, err := proc.Git(ctx, wt, "read-tree", "-m", "-i", "HEAD", m.tree); err != nil {
		return err
	}

	if len(m.stages) == 0 {
		return nil
	}

	return setIndex(ctx, wt, m.conflicts, nil, m.stages)
}

// pickCommit commits the index unsigned with pick's author and message, given cherry-pick -x's line on trailer;
// commit hooks run as under cherry-pick.
func pickCommit(ctx context.Context, wt, pick string, trailer bool) error {
	meta, err := proc.Git(ctx, wt, "log", "-1", "--date=raw", "--format=%an%x00%ae%x00%ad%x00%B", pick)
	if err != nil {
		return err
	}

	f := strings.SplitN(meta, "\x00", authorFields)
	if len(f) != authorFields {
		return fmt.Errorf("%w for %s: %q", errPickLog, pick, meta)
	}

	msg := strings.TrimRight(f[3], "\n") + "\n"

	if trailer {
		block, _, terr := gitIO(ctx, wt, nil, []byte(msg), "interpret-trailers", "--parse", "--no-divider")
		if terr != nil {
			return terr
		}

		if strings.TrimSpace(string(block)) == "" {
			msg += "\n"
		}

		msg += "(cherry picked from commit " + pick + ")\n"
	}

	env := append(proc.Unsigned(), "GIT_AUTHOR_NAME="+f[0], "GIT_AUTHOR_EMAIL="+f[1], "GIT_AUTHOR_DATE="+f[2])
	_, _, err = gitIO(ctx, wt, env, []byte(msg), "commit", "-q", "--no-verify", "--cleanup=verbatim", "-F", "-")

	return err
}

// authorFields counts the fields of the log format pickCommit reads, diffFields those of a diff-tree record.
const (
	authorFields = 4
	diffFields   = 5
)

// gitIO runs git in dir with env and stdin and returns its untrimmed stdout and exit code, stdout kept on a failed
// exit; without a deadline of ctx, the GitTimeout of ctx's proc.Host bounds it.
func gitIO(ctx context.Context, dir string, env []string, stdin []byte, args ...string) (out []byte, code int, err error) {
	ctx, cancel := proc.GitDeadline(ctx)
	defer cancel()

	if err = proc.CheckConfig(ctx, dir); err != nil {
		return nil, 0, fmt.Errorf("git config of %s: %w", dir, err)
	}

	cmd, cancelCmd := proc.GitCmd(ctx, dir, env, args...)
	defer cancelCmd()

	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	if out, err = cmd.Output(); err == nil {
		return out, 0, nil
	}

	code = -1
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exitErr.ExitCode()
	}

	return out, code, fmt.Errorf("%w: git %s: %s: %w", errGitCall, strings.Join(args, " "), strings.TrimSpace(stderr.String()), err)
}

// withoutPaths writes an unreferenced unsigned commit: oid on its parent, with paths as in that parent.
func withoutPaths(ctx context.Context, wt, oid string, paths []string) (string, error) {
	tmp, err := os.MkdirTemp("", "patrol-pick-")
	if err != nil {
		return "", fmt.Errorf("temp index: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	meta, err := proc.Git(ctx, wt, "log", "-1", "--date=raw", "--format=%P%x00%an%x00%ae%x00%ad%x00%B", oid)
	if err != nil {
		return "", err
	}

	f := strings.SplitN(meta, "\x00", pickFields)
	if len(f) != pickFields {
		return "", fmt.Errorf("%w for %s: %q", errPickLog, oid, meta)
	}

	parent, base := f[0], f[0]
	if parent == "" {
		if base, err = proc.Git(ctx, wt, "hash-object", "-t", "tree", os.DevNull); err != nil {
			return "", err
		}
	}

	env := append(proc.Unsigned(), "GIT_INDEX_FILE="+filepath.Join(tmp, "index"), "GIT_LITERAL_PATHSPECS=1",
		"GIT_AUTHOR_NAME="+f[1], "GIT_AUTHOR_EMAIL="+f[2], "GIT_AUTHOR_DATE="+f[3])

	if _, err = proc.GitEnv(ctx, wt, env, "read-tree", oid); err != nil {
		return "", err
	}

	if _, err = proc.GitEnv(ctx, wt, env, slices.Concat([]string{gitReset, base, argsEnd}, paths)...); err != nil {
		return "", err
	}

	tree, err := proc.GitEnv(ctx, wt, env, "write-tree")
	if err != nil {
		return "", err
	}

	args := []string{"commit-tree", tree, gitMsgArg, strings.TrimSpace(f[4]),
		gitMsgArg, "(cherry picked from commit " + oid + ", protected paths skipped)"}
	if parent != "" {
		args = append(args, "-p", parent)
	}

	return proc.GitEnv(ctx, wt, env, args...)
}

// checkCherryPick refuses what CherryPick must not apply and returns the full id of sha and the paths to skip.
func checkCherryPick(ctx context.Context, wt, sha string, skipProtected bool,
	held func(string) bool,
) (oid string, skipped []string, err error) {
	for _, state := range []string{"CHERRY_PICK_HEAD", "REBASE_HEAD", "MERGE_HEAD", "rebase-merge", "rebase-apply"} {
		p, gerr := proc.Git(ctx, wt, "rev-parse", "--path-format=absolute", "--git-path", state)
		if gerr != nil {
			return "", nil, gerr
		}

		if _, serr := os.Lstat(p); serr == nil {
			return "", nil, fmt.Errorf("%w: a %s is in progress", ErrUsage, state)
		}
	}

	status, err := proc.Git(ctx, wt, "status", "--porcelain")
	if err != nil {
		return "", nil, err
	}

	if status != "" {
		first, _, _ := strings.Cut(status, "\n")

		return "", nil, fmt.Errorf("%w: the worktree is dirty: %s", ErrUsage, first)
	}

	if sha == "" || strings.HasPrefix(sha, "-") {
		return "", nil, fmt.Errorf("%w: %q is not a commit", ErrUsage, sha)
	}

	oid, err = proc.Git(ctx, wt, "rev-parse", "--verify", "--quiet", sha+"^{commit}")
	if err != nil {
		return "", nil, fmt.Errorf("%w: %s is not a commit of this repo", ErrUsage, sha)
	}

	skipped, err = checkPickable(ctx, wt, oid, skipProtected, held)
	if err != nil {
		return "", nil, err
	}

	return oid, skipped, nil
}

// checkPickable refuses a merge commit, one already in HEAD and, without skipProtected, one touching protected paths.
func checkPickable(ctx context.Context, wt, oid string, skipProtected bool, held func(string) bool) ([]string, error) {
	parents, err := proc.Git(ctx, wt, "rev-list", "--parents", "-n1", oid)
	if err != nil {
		return nil, err
	}

	if len(strings.Fields(parents)) > oneParent {
		return nil, fmt.Errorf("%w: %s is a merge commit", ErrUsage, oid)
	}

	_, aerr := proc.Git(ctx, wt, "merge-base", "--is-ancestor", oid, "HEAD")
	if aerr == nil {
		return nil, fmt.Errorf("%w: %s is already in HEAD", ErrUsage, oid)
	}

	if proc.ExitCode(aerr) != 1 {
		return nil, aerr
	}

	return pickSkips(ctx, wt, oid, skipProtected, held)
}

// pickSkips are the paths oid touches that held covers, a usage refusal unless skipProtected leaves other files to apply.
func pickSkips(ctx context.Context, wt, oid string, skipProtected bool, held func(string) bool) ([]string, error) {
	out, err := proc.Git(ctx, wt, "diff-tree", "--no-commit-id", "--name-only", "--no-renames", "-r", "-z", "--root", oid)
	if err != nil {
		return nil, err
	}

	var protected []string

	other := false

	for name := range strings.SplitSeq(out, "\x00") {
		switch {
		case name == "":
		case held(name):
			protected = append(protected, name)
		default:
			other = true
		}
	}

	switch {
	case len(protected) == 0:
		return nil, nil
	case !skipProtected:
		return nil, fmt.Errorf("%w: %s touches protected paths: %s; --skip-protected applies the other files",
			ErrUsage, oid, strings.Join(protected, ", "))
	case !other:
		return nil, fmt.Errorf("%w: %s has nothing to apply, only protected paths: %s", ErrUsage, oid,
			strings.Join(protected, ", "))
	}

	return protected, nil
}

package issueflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/issueflow/land"
	"patrol/internal/proc"
)

// leaveConflict redoes a failed rebase as an uncommitted pick on main, markers kept; the lane commit stays at conflictRef.
func (r *Runner) leaveConflict(ctx context.Context, wt string, id int64, sha, main string, cause error) error {
	_, _ = proc.Git(ctx, wt, "rebase", "--abort")

	if _, err := proc.Git(ctx, wt, "update-ref", conflictRef(id), sha); err != nil {
		return err
	}

	if _, err := proc.Git(ctx, wt, "reset", "--quiet", "--hard", main); err != nil {
		return err
	}

	_, _ = proc.GitEnv(ctx, wt, proc.Unsigned(), "cherry-pick", "--no-commit", sha)
	_, _ = proc.Git(ctx, wt, "cherry-pick", "--quit")

	if files := r.unmerged(ctx, wt); len(files) > 0 {
		if _, err := proc.Git(ctx, wt, "update-ref", conflictMark(id), sha); err != nil {
			return err
		}

		keepMarkers(ctx, wt, id, main, files)

		return &ConflictError{Files: files}
	}

	if _, err := proc.Git(ctx, wt, "reset", "--quiet", "--hard", sha); err != nil {
		return err
	}

	_, _ = proc.Git(ctx, wt, "reset", "--quiet", "--soft", "HEAD~1")
	_, _ = proc.Git(ctx, wt, "update-ref", "-d", conflictRef(id))
	_, _ = proc.Git(ctx, wt, "update-ref", "-d", conflictMark(id))
	_, _ = proc.Git(ctx, wt, "update-ref", "-d", markersRef(id))

	return fmt.Errorf("%w: %w", ErrConflict, cause)
}

// keepMarkers points markersRef at a commit on main of the worktree as the pick left it, markers in, the conflicted
// files its body; a failure drops an older ref, so resolution carries nothing and the review prompt's diff holds main's changes.
func keepMarkers(ctx context.Context, wt string, id int64, main string, files []string) {
	tree, err := scratchTree(ctx, wt)
	if err == nil {
		var commit string

		if commit, err = proc.GitEnv(ctx, wt, proc.Unsigned(), "commit-tree", tree, "-p", main,
			"-m", "conflict markers", "-m", strings.Join(files, "\n")); err == nil {
			_, err = proc.Git(ctx, wt, "update-ref", markersRef(id), commit)
		}
	}

	if err != nil {
		_, _ = proc.Git(ctx, wt, "update-ref", "-d", markersRef(id))
	}
}

// ConflictError is a rebase onto main that left conflict markers in the worktree.
type ConflictError = land.ConflictError

// conflicted are the issue's files still unmerged after a conflicting rebase.
func (r *Runner) conflicted(ctx context.Context, id int64) []string {
	return r.unmerged(ctx, r.Worktree(id))
}

// settleConflict closes an issue lane's conflict that has no file left to resolve; settled says it did.
func (r *Runner) settleConflict(ctx context.Context, id int64) (settled bool, err error) {
	files := r.conflicted(ctx, id)
	if len(files) == 0 {
		return false, nil
	}

	left, err := r.resolveConflict(ctx, id)
	if err != nil || len(left) > 0 {
		return false, err
	}

	r.noteResolved(ctx, id, files)

	err = r.restampCoded(ctx, id)

	return err == nil, err
}

// resolveConflict stages the resolved unmerged files and returns those still in conflict, which stay unmerged; with
// none left it stages the whole worktree, plain edits on main again.
func (r *Runner) resolveConflict(ctx context.Context, id int64) ([]string, error) {
	wt := r.Worktree(id)

	stages, err := stagedBlobs(ctx, wt)
	if err != nil {
		return nil, err
	}

	files := r.unmerged(ctx, wt)
	marked := map[string]bool{}

	var choices []string

	for _, p := range files {
		data, rerr := os.ReadFile(filepath.Join(wt, p))

		switch {
		case errors.Is(rerr, fs.ErrNotExist):
		case rerr != nil:
			return nil, fmt.Errorf("read %s: %w", p, rerr)
		case hasMarkers(data):
			marked[p] = true
		case needsChoice(stages[p], data):
			choices = append(choices, p)
		}
	}

	now, herr := proc.HashFiles(ctx, wt, choices)
	for n, p := range choices {
		marked[p] = herr != nil || asLeft(now[n], stages[p])
	}

	var left, resolved []string

	for _, p := range files {
		if marked[p] {
			left = append(left, p)
		} else {
			resolved = append(resolved, p)
		}
	}

	if len(left) == 0 {
		_, err = proc.Git(ctx, wt, "add", "-A")

		return nil, err
	}

	for _, p := range resolved {
		if _, err = proc.Git(ctx, wt, "--literal-pathspecs", "add", "-A", "--", p); err != nil {
			return nil, err
		}
	}

	return left, nil
}

// choiceFiles are the unmerged files whose conflict writes no markers, so only an edit or a delete settles them.
func (r *Runner) choiceFiles(ctx context.Context, id int64) []string {
	wt := r.Worktree(id)

	stages, err := stagedBlobs(ctx, wt)
	if err != nil {
		return nil
	}

	var out []string

	for _, p := range r.unmerged(ctx, wt) {
		data, _ := os.ReadFile(filepath.Join(wt, p))
		if needsChoice(stages[p], data) {
			out = append(out, p)
		}
	}

	return out
}

// stagedBlobs maps each unmerged path to its blob ids by index stage: 1 base, 2 main, 3 the lane.
func stagedBlobs(ctx context.Context, wt string) (map[string]map[int]string, error) {
	out, err := proc.Git(ctx, wt, "ls-files", "-u", "-z")
	if err != nil {
		return nil, err
	}

	stages := map[string]map[int]string{}

	for entry := range strings.SplitSeq(out, "\x00") {
		meta, p, ok := strings.Cut(entry, "\t")

		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 {
			continue
		}

		if stages[p] == nil {
			stages[p] = map[int]string{}
		}

		stages[p][int(fields[2][0]-'0')] = fields[1]
	}

	return stages, nil
}

// binaryProbe is how much of a file git reads to tell it binary.
const binaryProbe = 8000

// needsChoice is a conflict that writes no markers: a side deleted the file, or it is binary.
func needsChoice(blobs map[int]string, data []byte) bool {
	return blobs[2] == "" || blobs[3] == "" || bytes.IndexByte(data[:min(len(data), binaryProbe)], 0) >= 0
}

// asLeft says the file's blob now is still what the pick left, one side's version.
func asLeft(now string, blobs map[int]string) bool { return now == blobs[2] || now == blobs[3] }

func hasMarkers(data []byte) bool {
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "<<<<<<< ") || strings.HasPrefix(line, ">>>>>>> ") {
			return true
		}
	}

	return false
}

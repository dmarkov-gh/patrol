package issueflow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// unproposedDirName holds, under the issue's proposed dir, what dropUnproposed took out of the lane.
const unproposedDirName = "unproposed"

// dropUnproposed puts each of files back to the fork and returns the note saying so. A regular file's bytes are kept as
// a draft and a directory is moved aside first; one it cannot keep stays. No symlink is followed.
func (r *Runner) dropUnproposed(ctx context.Context, id int64, files []string) string {
	lines := make([]string, 0, len(files))
	restored := make([]string, 0, len(files))

	for _, rel := range files {
		if k := slices.IndexFunc(restored, func(p string) bool { return strings.HasPrefix(rel, p+"/") }); k >= 0 {
			lines = append(lines, "- "+rel+": restored with "+restored[k])

			continue
		}

		said, err := r.dropOne(ctx, id, rel)
		if err != nil {
			r.errorf(ctx, "runner-land", err, "#%d: unproposed %s: %v", id, rel, err)
			said = "left in the worktree, since patrol failed to take it out: " + err.Error()
		} else {
			restored = append(restored, rel)
		}

		lines = append(lines, "- "+rel+": "+said)
	}

	return "Patrol did not land: protected files changed with no waiting proposal:\n" + strings.Join(lines, "\n") +
		"\nThe coder proposes each change again with `scripts/patrol propose`."
}

// dropOne takes the unproposed change of rel out of the lane and says what became of it.
func (r *Runner) dropOne(ctx context.Context, id int64, rel string) (string, error) {
	wt := r.Worktree(id)
	file := filepath.Join(wt, rel)
	said := "restored; the change deleted it"

	fi, err := lstatUnder(wt, rel)

	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	case fi.Mode().IsRegular():
		draft, kerr := r.keepUnproposed(id, rel)
		if kerr != nil {
			return "", kerr
		}

		said = "restored; its bytes are in " + draft
	case fi.Mode()&fs.ModeSymlink != 0:
		target, lerr := os.Readlink(file)
		if lerr != nil {
			return "", fmt.Errorf("read link %s: %w", rel, lerr)
		}

		said = fmt.Sprintf("taken out; it was a symlink to %q", target)
	case fi.IsDir():
		moved, merr := r.moveUnproposed(id, file)
		if merr != nil {
			return "", merr
		}

		said = "taken out; it was a directory, now in " + moved
	default:
		said = "taken out; it was not a regular file"
	}

	return said, restorePath(ctx, wt, rel)
}

// lstatUnder is the info of rel under root, no link followed; fs.ErrNotExist when it is gone or a parent is no dir.
func lstatUnder(root, rel string) (fs.FileInfo, error) {
	parts := strings.Split(rel, "/")
	file := root

	for k, part := range parts {
		file = filepath.Join(file, part)

		fi, err := os.Lstat(file)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", rel, err)
		}

		if k == len(parts)-1 {
			return fi, nil
		}

		if !fi.IsDir() {
			break
		}
	}

	return nil, fmt.Errorf("stat %s: %w", rel, fs.ErrNotExist)
}

// keepUnproposed copies the worktree file rel into a draft under a dir named for its hash and returns the draft's path.
func (r *Runner) keepUnproposed(id int64, rel string) (string, error) {
	data, sum, err := proposal.Current(r.Worktree(id), rel)
	if err != nil {
		return "", err
	}

	dir := r.proposedDir(id)
	if err := notNonDir(dir); err != nil {
		return "", err
	}

	f := proposal.File{Path: filepath.Join(unproposedDirName, sum[:shortSHA], rel), Data: data}
	if err := writeFile(dir, &f); err != nil {
		return "", err
	}

	return filepath.Join(dir, f.Path), nil
}

// moveUnproposed moves the directory whole into a fresh dir under the issue's proposed dir and returns its new path.
func (r *Runner) moveUnproposed(id int64, dir string) (string, error) {
	proposed := r.proposedDir(id)
	kept := filepath.Join(proposed, unproposedDirName)

	if err := errors.Join(notNonDir(proposed), notNonDir(kept)); err != nil {
		return "", err
	}

	if err := os.MkdirAll(kept, exePerm); err != nil {
		return "", fmt.Errorf("keep %s: %w", dir, err)
	}

	tmp, err := os.MkdirTemp(kept, "dir-")
	if err != nil {
		return "", fmt.Errorf("keep %s: %w", dir, err)
	}

	to := filepath.Join(tmp, filepath.Base(dir))
	if err := os.Rename(dir, to); err != nil {
		return "", fmt.Errorf("keep %s: %w", dir, err)
	}

	return to, nil
}

// notNonDir refuses a path that exists as anything but a directory, a symlink included.
func notNonDir(dir string) error {
	if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
		return fmt.Errorf("%w: %s is not a dir", tracker.ErrInvalid, dir)
	}

	return nil
}

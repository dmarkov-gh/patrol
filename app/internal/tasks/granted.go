package tasks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proc"
	"patrol/internal/secret"
)

// ErrBlocked is a granted-doc commit refused for a secret or a site name in its diff; the paths are back at HEAD.
var ErrBlocked = errors.New("doc commit blocked")

// BlockedError says why a diff was refused and shows it masked.
type BlockedError struct {
	Reason, Diff string
}

func (e *BlockedError) Error() string { return ErrBlocked.Error() + ": " + e.Reason }

func (e *BlockedError) Unwrap() error { return ErrBlocked }

const (
	flagCached    = "--cached"
	flagPorcelain = "--porcelain"
	gitDiff       = "diff"
	gitStatus     = "status"
)

type gitFn func(args ...string) (string, error)

// CommitGranted commits the changed files among files in the root repo as one signed commit, never pushed.
// names gives the reason a site name blocks the added lines, "" for none; a block restores files to HEAD.
func (t *Tasks) CommitGranted(ctx context.Context, files []string, subject string,
	names func(ctx context.Context, added string) (string, error),
) (sha, diff string, err error) {
	root := t.paths.Root
	git := func(args ...string) (string, error) {
		return proc.GitEnv(ctx, root, []string{envLiteralPathspecs}, args...)
	}

	for _, f := range files {
		if info, lerr := os.Lstat(filepath.Join(root, f)); lerr == nil && info.Mode()&fs.ModeSymlink != 0 {
			return "", "", fmt.Errorf("%w: %s is a symlink", ErrAgentName, f)
		}
	}

	changed, err := changedAmong(git, files)
	if err != nil || len(changed) == 0 {
		return "", "", err
	}

	if _, err = git(append([]string{gitAdd, flagAll, argsEnd}, changed...)...); err != nil {
		return "", "", err
	}

	diff, err = git(append([]string{gitDiff, flagCached, argsEnd}, changed...)...)
	if err != nil {
		return "", "", errors.Join(err, unstage(git, changed))
	}

	reason := "the diff holds a secret"
	if added := addedLines(diff); !secret.Looks(added) {
		if reason, err = names(ctx, added); err != nil {
			return "", "", errors.Join(err, unstage(git, changed))
		}
	}

	if reason != "" {
		err = errors.Join(unstage(git, changed), restore(git, root, changed))

		return "", "", errors.Join(&BlockedError{Reason: reason, Diff: secret.Redact(diff)}, err)
	}

	if _, err = git(append([]string{gitCommit, flagQuiet, flagMessage, subject, argsEnd}, changed...)...); err != nil {
		return "", "", err
	}

	sha, err = git("rev-parse", "HEAD")

	return strings.TrimSpace(sha), diff, err
}

// changedAmong are the files git status lists as changed.
func changedAmong(git gitFn, files []string) ([]string, error) {
	out, err := git(append([]string{gitStatus, flagPorcelain, "--untracked-files=all", argsEnd}, files...)...)
	if err != nil {
		return nil, err
	}

	var changed []string

	for line := range strings.SplitSeq(out, "\n") {
		if _, file, ok := strings.Cut(strings.TrimSpace(line), " "); ok && slices.Contains(files, strings.TrimSpace(file)) {
			changed = append(changed, strings.TrimSpace(file))
		}
	}

	return changed, nil
}

func addedLines(diff string) string {
	var b strings.Builder

	for line := range strings.SplitSeq(diff, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			b.WriteString(line[1:] + "\n")
		}
	}

	return b.String()
}

func unstage(git gitFn, files []string) error {
	_, err := git(append([]string{"reset", flagQuiet, argsEnd}, files...)...)

	return err
}

// restore puts each file back to HEAD, and removes one HEAD lacks.
func restore(git gitFn, root string, files []string) error {
	var errs []error

	for _, f := range files {
		if _, err := git("cat-file", "-e", "HEAD:"+f); err != nil {
			errs = append(errs, os.Remove(filepath.Join(root, f)))

			continue
		}

		_, err := git("restore", "--worktree", "--source=HEAD", argsEnd, f)
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

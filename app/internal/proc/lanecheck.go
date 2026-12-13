package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	lanesMark = "/_work/issues/lanes/"
	partsMark = "/.claude/worktrees/"
	dotGitDir = ".git"
)

// CheckLane refuses a dir of an issue worktree (under _work/issues/lanes) or a part's (under .claude/worktrees)
// unless git there uses that worktree's own git dir in its checkout; other dirs pass. It reads files only.
func CheckLane(dir string) error {
	abs := dir
	if !filepath.IsAbs(abs) {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("resolve %s: %w", dir, err)
		}

		abs = wd + "/" + dir
	}

	resolved, rerr := realPath(abs)

	for _, p := range []string{filepath.Clean(abs), resolved} {
		if root, rest, found := strings.Cut(p, lanesMark); found {
			name, _, _ := strings.Cut(rest, "/")
			lane := root + lanesMark + name

			err := rerr
			if err == nil {
				err = ownGitDir(root, lane, resolved)
			}

			if err != nil {
				return fmt.Errorf("%w: issue worktree %s: %w", ErrCommonDir, lane, err)
			}
		}

		if repo, rest, found := strings.Cut(p, partsMark); found {
			err := rerr
			if err == nil {
				err = partGitDir(repo, rest, resolved)
			}

			if err != nil {
				return fmt.Errorf("%w: part worktree %s: %w", ErrCommonDir, p, err)
			}
		}
	}

	return nil
}

var errLane = errors.New("refused")

// ownGitDir checks that git started in dir, a resolved path, finds wt's own git dir of root's repo.
func ownGitDir(root, wt, dir string) error {
	top, err := laneTop(wt, dir)
	if err != nil {
		return err
	}

	return linkedTo(filepath.Join(root, dotGitDir), top)
}

// partGitDir is ownGitDir for repo's part worktree: the first dir down rest, under its worktrees, that holds .git, as
// a branch name may contain /.
func partGitDir(repo, rest, dir string) error {
	names := strings.Split(rest, "/")

	for k := range names {
		wt := repo + partsMark + strings.Join(names[:k+1], "/")

		if _, err := lstat(filepath.Join(wt, dotGitDir)); err == nil {
			return ownGitDir(repo, wt, dir)
		}
	}

	return fmt.Errorf("%w: no .git on the way down", errLane)
}

// laneTop is lane resolved, when it is a real directory holding dir with no .git between them.
func laneTop(lane, dir string) (string, error) {
	fi, err := lstat(lane)
	if err != nil {
		return "", fmt.Errorf("stat: %w", err)
	}

	if !fi.IsDir() {
		return "", fmt.Errorf("%w: not a real directory", errLane)
	}

	top, err := resolve(lane)
	if err != nil {
		return "", err
	}

	if rel, rerr := filepath.Rel(top, dir); rerr != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %s leads out of it", errLane, dir)
	}

	for d := dir; d != top; d = filepath.Dir(d) {
		if _, err = lstat(filepath.Join(d, dotGitDir)); !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%w: a nested .git in %s", errLane, d)
		}
	}

	return top, nil
}

// linkedTo checks that the worktree top and a git dir of repo/worktrees name each other, with repo as the common dir.
func linkedTo(repo, top string) error {
	dotGit := filepath.Join(top, dotGitDir)

	fi, err := lstat(dotGit)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}

	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: .git is not a regular file", errLane)
	}

	gitDir, err := pointedAt(top, dotGit, "gitdir: ")
	if err != nil {
		return err
	}

	worktrees, err := resolve(filepath.Join(repo, "worktrees"))
	if err != nil {
		return err
	}

	if filepath.Dir(gitDir) != worktrees {
		return fmt.Errorf("%w: git dir %s is not in %s", errLane, gitDir, worktrees)
	}

	want, err := resolve(repo)
	if err != nil {
		return err
	}

	if err := namesBack(gitDir, "gitdir", dotGit); err != nil {
		return err
	}

	return namesBack(gitDir, "commondir", want)
}

// namesBack checks that the git dir's file name leads to want.
func namesBack(gitDir, name, want string) error {
	got, err := pointedAt(gitDir, filepath.Join(gitDir, name), "")
	if err != nil {
		return err
	}

	if got != want {
		return fmt.Errorf("%w: %s of git dir %s is %s, want %s", errLane, name, gitDir, got, want)
	}

	return nil
}

// pointedAt is the resolved path file names after prefix, read as git reads it and relative to base.
func pointedAt(base, file, prefix string) (string, error) {
	data, err := readFile(file)
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}

	p, ok := strings.CutPrefix(strings.TrimRight(string(data), "\r\n"), prefix)
	if !ok || p == "" {
		return "", fmt.Errorf("%w: %s names no path", errLane, file)
	}

	// filepath.Join would drop ".." before the symlink ahead of it is followed, unlike git.
	if !filepath.IsAbs(p) {
		p = base + "/" + p
	}

	return resolve(p)
}

func resolve(p string) (string, error) {
	r, err := realPath(p)
	if err != nil {
		return "", fmt.Errorf("resolve: %w", err)
	}

	return r, nil
}

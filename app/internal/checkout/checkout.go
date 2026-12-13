// Package checkout is the one place that adds, lists and removes git worktrees, and the file operations a coder's
// sandbox may run on its worktree.
package checkout

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/proc"
)

// Kind is how Add takes the worktree's HEAD.
type Kind int

const (
	// NewBranch cuts a new branch at start.
	NewBranch Kind = iota
	// ResetBranch cuts the branch at start, resetting it when it exists.
	ResetBranch
	// TrackBranch cuts a new branch at start that tracks it.
	TrackBranch
	// ExistingBranch checks out the local branch; start is unused.
	ExistingBranch
	// Detached checks out start with no branch.
	Detached
)

const (
	argsEnd     = "--"
	dotGit      = ".git"
	refHead     = "HEAD"
	flagNot     = "--not"
	flagOneline = "--oneline"
	gitLog      = "log"
	flagRemotes = "--remotes"
)

var errNestedGit = errors.New("nested git dir")

// Add makes the worktree dir of repoDir.
func Add(ctx context.Context, repoDir, dir string, k Kind, branch, start string) error {
	args := []string{"worktree", "add", "-q"}

	switch k {
	case NewBranch:
		args = append(args, "-b", branch, argsEnd, dir, start)
	case ResetBranch:
		args = append(args, "-B", branch, argsEnd, dir, start)
	case TrackBranch:
		args = append(args, "--track", "-b", branch, argsEnd, dir, start)
	case ExistingBranch:
		args = append(args, argsEnd, dir, branch)
	case Detached:
		args = append(args, "--detach", argsEnd, dir, start)
	}

	_, err := proc.Git(ctx, repoDir, args...)

	return err
}

// List is `git worktree list --porcelain` of repoDir.
func List(ctx context.Context, repoDir string) (string, error) {
	return proc.Git(ctx, repoDir, "worktree", "list", "--porcelain")
}

// Prune drops the registrations of repoDir's worktrees whose dir is gone.
func Prune(ctx context.Context, repoDir string) error {
	_, err := proc.Git(ctx, repoDir, "worktree", "prune")

	return err
}

// Registered says git lists dir as a worktree of repoDir.
func Registered(ctx context.Context, repoDir, dir string) (bool, error) {
	out, err := List(ctx, repoDir)
	if err != nil {
		return false, err
	}

	want := RealPath(dir)

	for line := range strings.SplitSeq(out, "\n") {
		if d, ok := strings.CutPrefix(line, "worktree "); ok && RealPath(d) == want {
			return true, nil
		}
	}

	return false, nil
}

// Drop removes dir with its edits through git, or plainly when git does not list it, a failed removal's leftover
// included; a gone dir is no error.
func Drop(ctx context.Context, repoDir, dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return nil //nolint:nilerr // no dir, nothing to remove
	}

	known, err := Registered(ctx, repoDir, dir)
	if err != nil {
		return fmt.Errorf("list worktrees: %w", err)
	}

	var gitErr error

	if known {
		if err = Discard(ctx, repoDir, dir); err == nil {
			return nil
		}

		gitErr = fmt.Errorf("remove worktree: %w", err)

		// A failed removal may already have dropped the registration.
		if still, lerr := Registered(ctx, repoDir, dir); lerr != nil || still {
			return errors.Join(gitErr, lerr)
		}
	}

	if err = os.RemoveAll(dir); err != nil {
		return errors.Join(gitErr, fmt.Errorf("remove dir: %w", err))
	}

	return nil
}

// CheckedOutAt is the path of the checkout of repoDir that has branch as HEAD, "" for none; exceptDir is not counted.
func CheckedOutAt(ctx context.Context, repoDir, branch, exceptDir string) (string, error) {
	out, err := List(ctx, repoDir)
	if err != nil {
		return "", err
	}

	except := RealPath(exceptDir)

	for block := range strings.SplitSeq(out, "\n\n") {
		var dir string

		onBranch := false

		for line := range strings.SplitSeq(block, "\n") {
			if d, ok := strings.CutPrefix(line, "worktree "); ok {
				dir = d
			}

			onBranch = onBranch || line == "branch refs/heads/"+branch
		}

		if onBranch && dir != "" && (except == "" || RealPath(dir) != except) {
			return dir, nil
		}
	}

	return "", nil
}

// RealPath resolves symlinks of p, "" for "", p itself when it cannot be resolved.
func RealPath(p string) string {
	if p == "" {
		return ""
	}

	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}

	return p
}

// Remove removes the worktree wtDir of repoDir; git refuses one with submodules, which goes only while every
// submodule is clean too.
func Remove(ctx context.Context, repoDir, wtDir string) error {
	_, err := proc.Git(ctx, repoDir, "worktree", "remove", argsEnd, wtDir)
	if err == nil || !strings.Contains(err.Error(), "submodules") {
		return err
	}

	out, serr := proc.Git(ctx, wtDir, "status", "--porcelain", "--ignore-submodules=none")
	if serr != nil || out != "" {
		return err
	}

	if !submodulesSafe(ctx, wtDir) {
		return err
	}

	if HasNestedGit(wtDir) {
		return err
	}

	_, err = proc.Git(ctx, repoDir, "worktree", "remove", "--force", argsEnd, wtDir)

	return err
}

// Discard removes the worktree wtDir of repoDir with its uncommitted edits, keeping the branch.
func Discard(ctx context.Context, repoDir, wtDir string) error {
	_, err := proc.Git(ctx, repoDir, "worktree", "remove", "--force", argsEnd, wtDir)

	return err
}

// HasNestedGit tells that a .git directory sits below wtDir, as in a submodule cloned by hand, or that it cannot be
// walked; wtDir/.git is skipped.
func HasNestedGit(wtDir string) bool {
	err := filepath.WalkDir(wtDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.Name() != dotGit || path == filepath.Join(wtDir, dotGit) {
			return nil
		}

		if d.IsDir() {
			return errNestedGit
		}

		return nil
	})

	return err != nil
}

// submodulesSafe tells that no submodule git dir under wtDir's modules dir holds unpushed work; a dir with HEAD and
// objects is one.
func submodulesSafe(ctx context.Context, wtDir string) bool {
	mods, err := modulesDir(ctx, wtDir)
	if err != nil {
		return false
	}

	if _, err := os.Stat(mods); err != nil {
		return os.IsNotExist(err)
	}

	safe := true

	walkErr := filepath.WalkDir(mods, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() || d.Name() != refHead || !isDir(filepath.Join(filepath.Dir(path), "objects")) {
			return nil
		}

		if !moduleClean(ctx, wtDir, filepath.Dir(path)) {
			safe = false

			return filepath.SkipAll
		}

		return nil
	})

	return safe && walkErr == nil
}

// modulesDir is the absolute path of wtDir's submodule git dirs.
func modulesDir(ctx context.Context, wtDir string) (string, error) {
	mods, err := proc.Git(ctx, wtDir, "rev-parse", "--git-path", "modules")
	if err != nil {
		return "", err
	}

	mods = strings.TrimSpace(mods)
	if !filepath.IsAbs(mods) {
		mods = filepath.Join(wtDir, mods)
	}

	return mods, nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)

	return err == nil && fi.IsDir()
}

// moduleClean: the module git dir holds no unpushed branch, stash or detached commit; a git error reads as no.
func moduleClean(ctx context.Context, wtDir, dir string) bool {
	gd := "--git-dir=" + dir

	for _, args := range [][]string{
		{gitLog, flagOneline, "--branches", flagNot, flagRemotes},
		{"stash", "list"},
		{gitLog, flagOneline, "-1", refHead, flagNot, flagRemotes},
	} {
		if out, err := proc.Git(ctx, wtDir, append([]string{gd}, args...)...); err != nil || out != "" {
			return false
		}
	}

	return true
}

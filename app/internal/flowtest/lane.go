package flowtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/checkout"
	"patrol/internal/proc"
)

const (
	dotGit     = ".git"
	configFile = "config"
	mainBranch = "main"
	mainRef    = "refs/heads/" + mainBranch
	laneBranch = "template-lane"
)

// laneTemplate is a worktree git made off the template's main, as the files AddLane copies.
type laneTemplate struct {
	files  string // the checked-out files, without .git
	admin  string // its dir under .git/worktrees
	config []byte // the repo's .git/config
	main   []byte // the ref file of main
	reflog []byte // of the lane's branch
}

// buildLane makes the template lane in a copy of the template's repo, so the repo itself has no worktree.
func buildLane(ctx context.Context, dir string) error {
	repo := filepath.Join(dir, "lane-repo")
	if err := os.CopyFS(repo, os.DirFS(template.Repo)); err != nil {
		return fmt.Errorf("lane template: %w", err)
	}

	l := laneTemplate{files: filepath.Join(dir, "lane"), admin: filepath.Join(repo, dotGit, "worktrees", "lane")}

	if err := checkout.Add(ctx, repo, l.files, checkout.ResetBranch, laneBranch, mainBranch); err != nil {
		return err
	}

	if err := os.Remove(filepath.Join(l.files, dotGit)); err != nil {
		return fmt.Errorf("lane template: %w", err)
	}

	for rel, to := range map[string]*[]byte{
		configFile: &l.config, mainRef: &l.main, "logs/refs/heads/" + laneBranch: &l.reflog,
	} {
		data, err := os.ReadFile(filepath.Join(repo, dotGit, rel))
		if err != nil {
			return fmt.Errorf("lane template: %w", err)
		}

		*to = data
	}

	template.lane = l

	return nil
}

// AddLane is checkout.Add that copies the template's lane when git would make the same one; its index keeps the
// template's stat data, so the first git call there rehashes the files.
func AddLane(ctx context.Context, repoDir, dir string, k checkout.Kind, branch, start string) error {
	if k != checkout.ResetBranch || start != mainBranch || strings.Contains(branch, "/") || !filepath.IsAbs(dir) ||
		!plainGit(ctx) || !template.lane.fits(repoDir, dir, branch) {
		return checkout.Add(ctx, repoDir, dir, k, branch, start)
	}

	if err := template.lane.copyTo(repoDir, dir, branch); err != nil {
		return fmt.Errorf("copy the template lane: %w", err)
	}

	return nil
}

// plainGit says a git call under ctx would run the real git with the test binary's own env.
func plainGit(ctx context.Context) bool {
	return ctx.Err() == nil && len(proc.GitEnvFrom(ctx)) == 0 && proc.Binary(ctx, "git") == "git"
}

// fits says repoDir still has the template's main and config and no hooks, and nothing of the branch or of dir.
func (l *laneTemplate) fits(repoDir, dir, branch string) bool {
	gitDir := filepath.Join(repoDir, dotGit)

	for rel, want := range map[string][]byte{configFile: l.config, mainRef: l.main} {
		if got, err := os.ReadFile(filepath.Join(gitDir, rel)); err != nil || !bytes.Equal(got, want) {
			return false
		}
	}

	for _, path := range []string{
		dir,
		filepath.Join(gitDir, "worktrees", filepath.Base(dir)),
		filepath.Join(gitDir, "hooks"),
		filepath.Join(gitDir, "packed-refs"),
		filepath.Join(gitDir, "refs", "heads", branch),
		filepath.Join(gitDir, "logs", "refs", "heads", branch),
	} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}

	return true
}

// copyTo writes the lane; its admin dir appears whole by a rename, as a prune drops a half-written one.
func (l *laneTemplate) copyTo(repoDir, dir, branch string) error {
	if err := os.CopyFS(dir, os.DirFS(l.files)); err != nil {
		return fmt.Errorf("files: %w", err)
	}

	// git writes resolved paths into .git and gitdir.
	top, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}

	gitDir, err := filepath.EvalSymlinks(filepath.Join(repoDir, dotGit))
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}

	stage, err := os.MkdirTemp(gitDir, "lane-")
	if err != nil {
		return fmt.Errorf("admin dir: %w", err)
	}

	if err = os.CopyFS(stage, os.DirFS(l.admin)); err != nil {
		return fmt.Errorf("admin dir: %w", err)
	}

	admin := filepath.Join(gitDir, "worktrees", filepath.Base(dir))

	for _, f := range []struct {
		path string
		data []byte
	}{
		{filepath.Join(gitDir, "logs", "refs", "heads", branch), l.reflog},
		{filepath.Join(gitDir, "refs", "heads", branch), l.main},
		{filepath.Join(stage, "HEAD"), []byte("ref: refs/heads/" + branch + "\n")},
		{filepath.Join(stage, "gitdir"), []byte(filepath.Join(top, dotGit) + "\n")},
		{filepath.Join(top, dotGit), []byte("gitdir: " + admin + "\n")},
	} {
		if err = os.WriteFile(f.path, f.data, filePerm); err != nil {
			return fmt.Errorf("git files: %w", err)
		}
	}

	if err = os.MkdirAll(filepath.Dir(admin), dirPerm); err != nil {
		return fmt.Errorf("admin dir: %w", err)
	}

	if err = os.Rename(stage, admin); err != nil {
		return fmt.Errorf("admin dir: %w", err)
	}

	return nil
}

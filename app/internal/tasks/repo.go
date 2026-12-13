package tasks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/proc"
)

// workIgnore admits only the card files to the _work repo.
const workIgnore = `*
!*/
!.gitignore
!tasks/*/task.md
!tasks/*/notes-*.md
!tasks/*/spec-*.md
!tasks/epics/*/epic.md
!tasks/research/*/report.md
!tasks/research/*/notes-*.md
!team/*/*.md
!team/*/plans/*.md

/issues/
/shared/
`

const fileGitignore = ".gitignore"

// initRepo makes dir a git repo whose first commit is empty.
func initRepo(ctx context.Context, dir string) error {
	for _, args := range [][]string{
		{"init", flagQuiet, "-b", "main"},
		{gitCommit, flagQuiet, "--allow-empty", flagMessage, "Initialize repository"},
	} {
		if _, err := proc.GitEnv(ctx, dir, proc.Unsigned(), args...); err != nil {
			return err
		}
	}

	return nil
}

// CommitAgent commits an agent's folder in the _work repo, if it changed, once symlinks and git's own files are gone.
func (t *Tasks) CommitAgent(ctx context.Context, agent, subject string) error {
	if agent == "" || agent != filepath.Base(agent) || !filepath.IsLocal(agent) {
		return fmt.Errorf("%w: %q", ErrAgentName, agent)
	}

	if err := t.ensureWork(ctx); err != nil {
		return err
	}

	root := filepath.Join(t.paths.Work, dirAgents)
	if info, err := os.Lstat(root); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s is a symlink", ErrAgentName, root)
	}

	if err := scrubAgent(filepath.Join(root, agent)); err != nil {
		return err
	}

	return commitPaths(ctx, t.paths.Work, []string{dirAgents + "/" + agent}, subject)
}

// ErrAgentName is a name or folder CommitAgent refuses.
var ErrAgentName = errors.New("agent folder")

// scrubAgent walks dir without following links and removes its symlinks and files named like git's own.
func scrubAgent(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("agent folder: %w", err)
	}

	if info.Mode()&fs.ModeSymlink != 0 {
		return wrapAgent(os.Remove(dir))
	}

	doomed, err := scrubbable(dir)
	if err != nil {
		return err
	}

	for _, p := range doomed {
		if err = os.RemoveAll(p); err != nil {
			return wrapAgent(err)
		}
	}

	return nil
}

// scrubbable are the symlinks and git-named entries under dir, found without following links.
func scrubbable(dir string) ([]string, error) {
	var doomed []string

	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		switch {
		case werr != nil:
			return werr
		case p == dir, d.Type()&fs.ModeSymlink == 0 && !slices.Contains(gitNames(), d.Name()):
			return nil
		}

		doomed = append(doomed, p)

		if d.IsDir() {
			return filepath.SkipDir
		}

		return nil
	})

	return doomed, wrapAgent(err)
}

func wrapAgent(err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("agent folder: %w", err)
}

const dirAgents = "team"

func gitNames() []string { return []string{dotGit, fileGitignore, ".gitattributes"} }

// ensureWork makes _work a repo of the card files on first use; without one a card commit lands in no repo.
func (t *Tasks) ensureWork(ctx context.Context) error { return ensureWorkRepo(ctx, t.paths.Work) }

func ensureWorkRepo(ctx context.Context, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, dotGit)); err == nil {
		return nil
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("work: %w", err)
	}

	if err := initRepo(ctx, dir); err != nil {
		return err
	}

	ignore := filepath.Join(dir, fileGitignore)
	if _, err := os.Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte(workIgnore), 0o644); err != nil { //nolint:gosec // a card repo's .gitignore
			return fmt.Errorf("work: %w", err)
		}
	}

	return commitIn(ctx, dir, fileGitignore, "Admit only the card files")
}

package tasks

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"patrol/internal/checks"
	"patrol/internal/repocfg"
)

type (
	// WorktreeConfig is how a new worktree is set up; `repositories` overrides it per repo.
	WorktreeConfig struct {
		WorktreeSetup `yaml:",inline"`
	}

	// WorktreeSetup is the worktree setting of one repo.
	WorktreeSetup = repocfg.Worktree
)

var ErrWorktreeConfig = errors.New("worktree config")

const makeCmd = "make"

// DefaultWorktree is what the worktree section is decoded over.
func DefaultWorktree() *WorktreeConfig {
	c := &WorktreeConfig{}
	c.Copy = []string{fileEnv, dirVendor, fileNpmrc}

	return c
}

func (c *WorktreeConfig) Validate() error {
	if len(c.Refresh) > 0 {
		return fmt.Errorf("%w: refresh is set per repo under repositories", ErrWorktreeConfig)
	}

	if err := c.WorktreeSetup.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrWorktreeConfig, err)
	}

	return nil
}

// HasRefresh reports whether the repo at repoDir has refresh commands set.
func (t *Tasks) HasRefresh(repoDir string) bool { return len(t.worktreeSetup(repoDir).Refresh) > 0 }

// SetChecks sets the checks a start and a push run first.
func (t *Tasks) SetChecks(c *checks.Config) { t.checks = c }

// SetWorktree sets the worktree config; tasks built without one use DefaultWorktree.
func (t *Tasks) SetWorktree(c *WorktreeConfig) { t.worktree = c }

// SetTimes sets how long an empty task dir stays and how long one refresh command may run; 0 keeps the default.
func (t *Tasks) SetTimes(emptyKeep, refreshTimeout time.Duration) {
	t.emptyKeep, t.refreshTimeout = emptyKeep, refreshTimeout
}

// SetRepositories sets the per-repo settings.
func (t *Tasks) SetRepositories(c repocfg.Config) { t.repositories = c }

// WorktreeOverride says which of copy, setup and after a repo's own entry sets.
type WorktreeOverride struct{ Copy, Setup, After bool }

// worktreeSetup is the setup of the repo at repoDir.
func (t *Tasks) worktreeSetup(repoDir string) *WorktreeSetup {
	var rel string

	if t.paths != nil {
		rel, _ = filepath.Rel(t.paths.Repos, repoDir)
	}

	s, _ := t.WorktreeSetupOf(rel)

	return &s
}

// WorktreeSetupOf is the setup of the repo at path repo under the repos dir: its entry, field by field over the default.
func (t *Tasks) WorktreeSetupOf(repo string) (WorktreeSetup, WorktreeOverride) {
	c := t.worktree
	if c == nil {
		c = DefaultWorktree()
	}

	out := c.WorktreeSetup

	var by WorktreeOverride

	if repo == "" {
		return out, by
	}

	r := t.repositories.Of(repo).Worktree

	if r.Copy != nil {
		out.Copy, by.Copy = r.Copy, true
	}

	if r.Setup != nil {
		out.Setup, by.Setup = r.Setup, true
	}

	if r.After != "" {
		out.After, by.After = r.After, true
	}

	if r.Refresh != nil {
		out.Refresh = r.Refresh
	}

	if r.Mirror != nil {
		out.Mirror = r.Mirror
	}

	return out, by
}

func madeFile(s *WorktreeSetup) string {
	if len(s.Setup) == 0 || len(s.Copy) == 0 {
		return ""
	}

	return s.Copy[0]
}

// setupRuns: the setup applies in dir; a make setup only where the Makefile has its target.
func setupRuns(s *WorktreeSetup, dir string) bool {
	if len(s.Setup) == 0 {
		return false
	}

	if s.Setup[0] == makeCmd && len(s.Setup) == 2 && !strings.HasPrefix(s.Setup[1], "-") {
		return hasMakeTarget(dir, s.Setup[1])
	}

	return true
}

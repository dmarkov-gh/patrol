package paths

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/proc"
)

type (
	// Root is the repo root; config paths are relative to it.
	Root string

	Config struct {
		Repos string `yaml:"repos" doc:"the dir holding the work repos, outside this checkout"`
		DB    string `yaml:"db"    doc:"the SQLite database file, relative to the repo root"`
	}

	Paths struct {
		Root  string
		Work  string
		Run   string
		Local string
		Repos string
		DB    string

		SyncParallel int // checkouts Sync fetches at once; 0: DefaultSyncParallel
	}
)

// LocalDir is the gitignored repo under the root that holds what is not published.
const LocalDir = "local"

// WorkDir is the card and state dir under the root; it is not configurable.
const WorkDir = "_work"

// RunDir is the gitignored runtime state dir under the root: database, locks, pid, logs, backups.
const RunDir = ".run"

// TasksName is the _work folder of the tasks feature: cards, epics, research.
const TasksName = "tasks"

// SharedName is the _work folder of what several features write.
const SharedName = "shared"

var ErrEmptyPath = errors.New("empty path")

// DefaultConfig is what the paths section decodes over.
func DefaultConfig() *Config { return &Config{Repos: "../repos", DB: RunDir + "/patrol.db"} }

func (c *Config) Validate() error {
	if c.Repos == "" || c.DB == "" {
		return ErrEmptyPath
	}

	return nil
}

// New refuses a Repos that equals, contains or lies inside the root.
func New(root Root, c *Config) (*Paths, error) {
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}

		return filepath.Join(string(root), p)
	}

	repos := filepath.Clean(abs(c.Repos))
	if r, err := filepath.Abs(string(root)); err != nil || overlaps(r, repos) {
		return nil, fmt.Errorf("%w: repos %s overlaps the root %s", ErrRepo, repos, root)
	}

	return &Paths{Root: string(root), Work: abs(WorkDir), Run: abs(RunDir), Local: abs(LocalDir), Repos: repos, DB: abs(c.DB)}, nil
}

func overlaps(root, repos string) bool {
	within := func(base, p string) bool {
		rel, err := filepath.Rel(base, p)

		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}

	return within(root, repos) || within(repos, root)
}

// Log is the file patrol appends its log to.
func (p *Paths) Log() string { return LogFile(p.Root) }

// LogFile is patrol.log under the repo root.
func LogFile(root string) string { return filepath.Join(root, RunDir, "patrol.log") }

// FeatureDir is the folder of feature under work.
func FeatureDir(work, feature string, rel ...string) string {
	return filepath.Join(append([]string{work, feature}, rel...)...)
}

// IssuesName is the _work folder of the issues feature: lanes, drafts, dumps.
const IssuesName = "issues"

// IssuesDir is rel under the issues folder of work.
func IssuesDir(work string, rel ...string) string { return FeatureDir(work, IssuesName, rel...) }

// Cards is the folder of the task card dirs, epics and research reports.
func (p *Paths) Cards() string { return FeatureDir(p.Work, TasksName) }

// RunOf is the run dir beside the work dir work.
func RunOf(work string) string { return filepath.Join(filepath.Dir(work), RunDir) }

// RunPath is rel under the runtime dir.
func (p *Paths) RunPath(rel ...string) string {
	return filepath.Join(append([]string{p.Run}, rel...)...)
}

var (
	ErrRepo   = errors.New("bad repo")
	ErrBranch = errors.New("bad branch")

	branchName = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// Repo is the checkout of a repo path relative to Repos; it refuses a path outside Repos, or one whose .git is no real
// directory or has a commondir, which would point git at another git dir.
func (p *Paths) Repo(repo string) (string, error) {
	base, err := filepath.Abs(p.Repos)
	if err != nil {
		return "", fmt.Errorf("%w %q: %w", ErrRepo, repo, err)
	}

	abs := filepath.Clean(filepath.Join(base, repo))
	if repo == "" || !strings.HasPrefix(abs, base+string(filepath.Separator)) {
		return "", fmt.Errorf("%w %q", ErrRepo, repo)
	}

	if !ownsGitDir(filepath.Join(abs, ".git")) {
		return "", fmt.Errorf("%w %q: no checkout", ErrRepo, repo)
	}

	return abs, nil
}

func ownsGitDir(dotGit string) bool {
	fi, err := os.Lstat(dotGit)
	if err != nil || !fi.IsDir() {
		return false
	}

	_, err = os.Lstat(filepath.Join(dotGit, "commondir"))

	return errors.Is(err, fs.ErrNotExist)
}

// Resolve is Repo, else the one checkout whose path ends in repo; several matches are an error.
func (p *Paths) Resolve(repo string) (string, error) {
	_, err := p.Repo(repo)
	if err == nil {
		return repo, nil
	}

	if repo == "" || filepath.IsAbs(repo) || slices.Contains(strings.Split(filepath.ToSlash(repo), "/"), "..") {
		return "", err
	}

	all, werr := p.Checkouts()
	if werr != nil {
		return "", werr
	}

	matches := suffixMatches(all, filepath.Clean(repo))

	switch len(matches) {
	case 0:
		return "", err
	case 1:
		return matches[0], nil
	}

	return "", fmt.Errorf("%w %q: matches %s", ErrRepo, repo, strings.Join(matches, ", "))
}

func suffixMatches(all []string, cleaned string) []string {
	var matches []string

	for _, c := range all {
		if c == cleaned || strings.HasSuffix(c, "/"+cleaned) {
			matches = append(matches, c)
		}
	}

	return matches
}

// CheckBranch refuses a name git would read as an option or not take as a branch.
func CheckBranch(ctx context.Context, b string) error {
	if !branchName.MatchString(b) || strings.HasPrefix(b, "-") {
		return fmt.Errorf("%w %q", ErrBranch, b)
	}

	cmd, cancel := proc.GitCmd(ctx, "", nil, "check-ref-format", "--branch", b)
	defer cancel()

	if cmd.Run() != nil {
		return fmt.Errorf("%w %q", ErrBranch, b)
	}

	return nil
}

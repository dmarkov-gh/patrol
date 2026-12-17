package paths

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"patrol/internal/checkout"
	"patrol/internal/proc"
)

// DefaultSyncParallel is how many checkouts Sync fetches at once while Paths.SyncParallel is unset.
const DefaultSyncParallel = 12

// ErrNotCheckout refuses a repo Checkouts does not list.
var ErrNotCheckout = errors.New("not a checkout under the repos dir")

// Listed reports whether repo is one of checkouts.
func Listed(checkouts []string, repo string) bool {
	return slices.Contains(checkouts, filepath.Clean(repo))
}

// Checkout is Repo for a listed checkout only: git on the result runs outside the sandbox, so a worktree or a repo
// nested in one is refused.
func (p *Paths) Checkout(repo string) (string, error) {
	checkouts, err := p.Checkouts()
	if err != nil {
		return "", err
	}

	if !Listed(checkouts, repo) {
		return "", fmt.Errorf("%w: %s", ErrNotCheckout, repo)
	}

	return p.Repo(repo)
}

func (p *Paths) syncLimit() int { return cmp.Or(p.SyncParallel, DefaultSyncParallel) }

// Sync fetches every checkout under Repos (or the listed ones of those given) and fast-forwards those clean on their
// default branch; it returns one line per checkout it could not sync and the checkouts whose HEAD moved.
func (p *Paths) Sync(ctx context.Context, repos []string) (failures, moved []string, checked int, err error) {
	checkouts, err := p.Checkouts()
	if err != nil {
		return nil, nil, 0, err
	}

	if len(repos) == 0 {
		repos = checkouts
	}

	var mu sync.Mutex

	g, gctx := errgroup.WithContext(proc.Utility(ctx))
	g.SetLimit(p.syncLimit())

	for _, r := range repos {
		if !Listed(checkouts, r) {
			mu.Lock()

			failures = append(failures, "bad repo   "+r)
			mu.Unlock()

			continue
		}

		g.Go(func() error {
			msg, did := p.syncOne(gctx, r)

			mu.Lock()
			defer mu.Unlock()

			if msg != "" {
				failures = append(failures, msg)
			}

			if did {
				moved = append(moved, r)
			}

			return nil
		})
	}

	err = g.Wait()

	slices.Sort(failures)
	slices.Sort(moved)

	return failures, moved, len(repos), err
}

// Checkouts lists every checkout under Repos as a path relative to it.
func (p *Paths) Checkouts() ([]string, error) {
	var repos []string

	err := filepath.WalkDir(p.Repos, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil //nolint:nilerr // an unreadable dir is skipped, as find does
		case d.Name() == ".git":
			rel, _ := filepath.Rel(p.Repos, filepath.Dir(path))
			repos = append(repos, rel)

			return fs.SkipDir
		case d.IsDir() && slices.Contains([]string{".claude", "vendor", "node_modules"}, d.Name()):
			return fs.SkipDir
		case d.IsDir() && strings.Count(strings.TrimPrefix(path, p.Repos), string(filepath.Separator)) >= 5:
			return fs.SkipDir
		}

		return nil
	})
	if err != nil {
		return repos, fmt.Errorf("walk repos: %w", err)
	}

	return repos, nil
}

func checkOrigin(git func(...string) (string, error), repo string) string {
	remotes, err := git("remote")
	if err != nil {
		return "git fail   " + repo + ": " + err.Error()
	}

	if !slices.Contains(strings.Fields(remotes), "origin") {
		return "no origin  " + repo
	}

	return ""
}

// refusedLine names a git failure; a directory that is not a repo stays silent.
func refusedLine(repo, msg string, err error) string {
	if errors.Is(err, proc.ErrConfigKey) {
		return "git fail   " + repo + ": " + msg
	}

	if err != nil && !strings.Contains(err.Error(), "not a git repository") {
		return "git fail   " + repo + ": " + err.Error()
	}

	return ""
}

// syncOne syncs one checkout: a failure line, or moved when the fast-forward changed HEAD.
func (p *Paths) syncOne(ctx context.Context, repo string) (line string, moved bool) {
	R, err := p.Repo(repo)
	if err != nil {
		return "bad repo   " + repo, false
	}

	git := func(args ...string) (string, error) { return firstLine(ctx, R, args...) }

	// First, so no other git runs against a git dir that is not the checkout's.
	if cerr := proc.CheckCommonDir(ctx, R, filepath.Join(R, ".git")); cerr != nil {
		return refusedLine(repo, cerr.Error(), cerr), false
	}

	if top, terr := git("rev-parse", "--show-toplevel"); top != R {
		return refusedLine(repo, top, terr), false
	}

	if msg := checkOrigin(git, repo); msg != "" {
		return msg, false
	}

	if out, gerr := git("fetch", "--prune", "--quiet", "origin"); gerr != nil {
		return "fetch fail " + repo + ": " + out, false
	}

	symref := func(ref string) (string, error) { return git("symbolic-ref", "--short", "-q", ref) }

	// A failure keeps the old origin/HEAD.
	_, _ = git("remote", "set-head", "origin", "--auto")

	def := originDefault(symref(originHead))

	head := headBranch(symref("HEAD"))

	if head != def {
		return "off default " + repo + ": " + head + " (default " + def + ")", false
	}

	return fastForward(git, repo, def)
}

// detached is the head branch of a checkout on no branch.
const detached = "DETACHED"

const originHead = "refs/remotes/origin/HEAD"

// originDefault is the default branch in the short name of originHead's target, "" when it is not set.
func originDefault(short string, err error) string {
	if err != nil {
		return ""
	}

	return strings.TrimPrefix(short, "origin/")
}

func headBranch(head string, err error) string {
	if err != nil {
		return detached
	}

	return head
}

type (
	// Checkout is what ReadCheckout finds in a checkout: Default is empty without an origin/HEAD, Behind counts the
	// commits of origin's default branch as of the last fetch that HEAD lacks, Worktrees are the linked ones.
	Checkout struct {
		Default, Head string
		Dirty         bool
		Behind        int
		Worktrees     []Worktree
		Err           string
	}

	// Worktree is a linked worktree of a checkout; Branch is DETACHED on no branch.
	Worktree struct{ Path, Branch string }
)

// ReadCheckout reads the state of the checkout at dir with no fetch and no write; a failure sets Err.
func ReadCheckout(ctx context.Context, dir string) Checkout {
	git := func(args ...string) (string, error) { return firstLine(ctx, dir, args...) }

	// First: it fails on a dir that is no repo and checks the config before any ref is read. status alone takes
	// index.lock, and an env on the other calls would bypass proc's ref caches.
	status, err := firstLineEnv(ctx, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, "status", "--porcelain")
	if err != nil {
		if ctx.Err() != nil {
			return Checkout{Err: ctx.Err().Error()}
		}

		return Checkout{Err: status}
	}

	c := Checkout{
		Default: originDefault(proc.ShortSymref(ctx, dir, originHead)),
		Head:    headBranch(proc.ShortSymref(ctx, dir, "HEAD")),
		Dirty:   status != "",
	}

	if c.Default != "" {
		if n, cerr := git("rev-list", "--count", "HEAD..refs/remotes/origin/"+c.Default); cerr == nil {
			c.Behind, _ = strconv.Atoi(n)
		}
	}

	if ctx.Err() != nil {
		return Checkout{Err: ctx.Err().Error()}
	}

	if !proc.HasLinkedWorktrees(dir) {
		return c
	}

	top, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return Checkout{Err: top}
	}

	list, err := checkout.List(ctx, dir)
	if err != nil {
		return Checkout{Err: err.Error()}
	}

	if ctx.Err() != nil {
		return Checkout{Err: ctx.Err().Error()}
	}

	c.Worktrees = parseWorktrees(list, top)

	return c
}

// parseWorktrees reads `git worktree list --porcelain` without the checkout at top.
func parseWorktrees(list, top string) []Worktree {
	var out []Worktree

	for block := range strings.SplitSeq(list, "\n\n") {
		var w Worktree

		for line := range strings.SplitSeq(block, "\n") {
			switch key, val, _ := strings.Cut(line, " "); key {
			case "worktree":
				w.Path, w.Branch = val, detached
			case "branch":
				w.Branch = strings.TrimPrefix(val, "refs/heads/")
			}
		}

		if w.Path != "" && w.Path != top {
			out = append(out, w)
		}
	}

	return out
}

// fastForward moves a checkout on its default branch to origin's tip unless it is dirty; moved when HEAD changed.
func fastForward(git func(...string) (string, error), repo, def string) (line string, moved bool) {
	if status, _ := git("status", "--porcelain"); status != "" {
		return "dirty      " + repo + ": not fast-forwarded", false
	}

	before, _ := git("rev-parse", "HEAD")

	if out, err := git("merge", "--ff-only", "--quiet", "origin/"+def); err != nil {
		return "ff fail    " + repo + ": " + out, false
	}

	after, _ := git("rev-parse", "HEAD")

	return "", after != "" && after != before
}

// firstLine runs git in dir and returns the first line of its output, or of its error.
func firstLine(ctx context.Context, dir string, args ...string) (string, error) {
	return firstLineEnv(ctx, dir, nil, args...)
}

// firstLineEnv is firstLine with env on top of the process's own.
func firstLineEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	out, err := proc.GitEnv(ctx, dir, env, args...)
	if err != nil {
		out = err.Error()
	}

	out, _, _ = strings.Cut(out, "\n")

	return out, err
}

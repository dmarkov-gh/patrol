package proc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// maxNesting bounds the walk down nested repos.
const maxNesting = 16

// linkList is the gitlinks of an index, as its stamp names it.
type linkList struct {
	stamp string
	paths []string
}

// checkNested checks the config of every populated gitlink of dir's worktree, recursively: status, diff and add run
// git inside one under that config.
func checkNested(ctx context.Context, dir string) error {
	top, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", dir, err)
	}

	// The real path, as git walks up from it.
	if top, err = resolve(top); err != nil {
		return err
	}

	for {
		if _, err = lstat(filepath.Join(top, dotGitDir)); err == nil {
			return checkLinks(ctx, top, 0)
		}

		parent := filepath.Dir(top)
		if parent == top {
			return nil
		}

		top = parent
	}
}

func checkLinks(ctx context.Context, top string, depth int) error {
	links, err := gitlinks(ctx, top)
	if err != nil {
		return err
	}

	for _, link := range links {
		sub := filepath.Join(top, link)

		populated, perr := populatedRepo(sub)
		if perr != nil {
			return perr
		}

		if !populated {
			continue
		}

		if depth >= maxNesting {
			return fmt.Errorf("%w: repos nested too deep at %s", ErrConfigKey, sub)
		}

		if err = checkOnce(ctx, &From(ctx).nestedPassed, sub, ownWorktree(sub)); err != nil {
			return fmt.Errorf("nested repo %s: %w", sub, err)
		}

		if err := checkLinks(ctx, sub, depth+1); err != nil {
			return err
		}
	}

	return nil
}

// populatedRepo says sub is a real directory with a .git entry; git enters no other.
func populatedRepo(sub string) (bool, error) {
	fi, err := lstat(sub)
	if err == nil && fi.IsDir() {
		_, err = lstat(filepath.Join(sub, dotGitDir))
		if err == nil {
			return true, nil
		}
	}

	if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}

	return false, fmt.Errorf("nested repo %s: %w", sub, err)
}

// ownWorktree lets by the core.worktree of sub's git dir that names sub itself, as an absorbed submodule's does.
func ownWorktree(sub string) func(key, value string) bool {
	return func(key, value string) bool {
		gitDir, _, ok := gitDirs(sub)
		if key != "core.worktree" || !ok || value == "" {
			return false
		}

		if !filepath.IsAbs(value) {
			// Not Join, which drops ".." before the symlink ahead of it is followed, unlike git.
			value = gitDir + "/" + value
		}

		got, gerr := resolve(value)
		want, werr := resolve(sub)

		return gerr == nil && werr == nil && got == want
	}
}

// gitlinks are the paths of the gitlinks in the index of the worktree at top, every stage.
func gitlinks(ctx context.Context, top string) ([]string, error) {
	h := From(ctx)
	ctx = With(ctx, h)

	stamp, stamped := IndexStamp(top)
	if v, ok := h.linkLists.Load(top); ok && stamped {
		if l, isList := v.(linkList); isList && l.stamp == stamp {
			return l.paths, nil
		}
	}

	paths, ok := indexGitlinks(top)
	if !ok {
		out, err := listIndex(ctx, top)
		if err != nil {
			return nil, err
		}

		paths = parseGitlinks(out)
	}

	// An index rewritten while git read it is not cached.
	if after, ok := IndexStamp(top); stamped && ok && after == stamp {
		h.linkLists.Store(top, linkList{stamp: stamp, paths: paths})
	}

	return paths, nil
}

const gitlinkMode = "160000"

// parseGitlinks are the gitlink paths of `ls-files --stage -z` output.
func parseGitlinks(out string) []string {
	var paths []string

	for entry := range strings.SplitSeq(out, "\x00") {
		meta, path, ok := strings.Cut(entry, "\t")
		if ok && strings.HasPrefix(meta, gitlinkMode+" ") {
			paths = append(paths, path)
		}
	}

	return paths
}

// listIndex is `ls-files --stage` of the worktree at top.
func listIndex(ctx context.Context, top string) (string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc

		ctx, cancel = context.WithTimeout(ctx, From(ctx).GitTimeout())
		defer cancel()
	}

	// Not Git, which would check again; reading the index runs nothing of a nested repo.
	list := []string{"ls-files", "--stage", dashZ}
	countGit(top, list)

	args := GitArgs(ctx, top, list...)
	cmd := exec.CommandContext(ctx, lookPath("git"), args...) //nolint:gosec,nolintlint // args are our own

	cmd.Env = GitEnviron()

	clamp(ctx, cmd)

	out, err := cmd.Output()
	if err != nil {
		msg := ""
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			msg = strings.TrimSpace(string(ee.Stderr))
		}

		return "", fmt.Errorf("git ls-files in %s: %w: %s", top, err, msg)
	}

	return string(out), nil
}

// Package lane runs the file operations an issue coder's sandbox asks of its worktree: each checks its paths against the
// gate before any change, through handles opened under the worktree root.
package lane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"patrol/internal/gate"
	"patrol/internal/proc"
)

// ErrUsage marks a refusal caused by the caller's arguments.
var ErrUsage = errors.New("usage")

const (
	mainRef    = "refs/heads/main"
	gitLsFiles = "ls-files"
)

var slug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

const (
	argsEnd   = "--"
	gitReset  = "reset"
	gitMsgArg = "-m"
)

// Tree entry modes; modeNone is the side of a change where the path is absent.
const (
	gitModeFile = "100644"
	gitModeExec = "100755"
	gitModeLink = "120000"
	gitModeSub  = "160000"
	modeNone    = "000000"
)

var (
	errPickLog = errors.New("unexpected git log output")
	errGitCall = errors.New("git failed")
)

// openRealRoot opens a root on dir, which must be a real directory and the one opened.
func openRealRoot(dir string) (*os.Root, error) {
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, fmt.Errorf("worktree: %w", err)
	}

	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a real directory", ErrUsage, dir)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("worktree: %w", err)
	}

	got, err := root.Stat(".")
	if err == nil && os.SameFile(fi, got) {
		return root, nil
	}

	_ = root.Close()

	return nil, fmt.Errorf("%w: %s changed while it was opened", ErrUsage, dir)
}

// laneParent opens the parent of rel through real directories only, making missing ones with create.
// The caller closes dir unless it is root.
func laneParent(root *os.Root, rel string, create bool) (dir *os.Root, err error) {
	parent := path.Dir(rel)
	if parent == "." {
		return root, nil
	}

	dir = root

	for name := range strings.SplitSeq(parent, "/") {
		if create {
			if err = dir.Mkdir(name, modeDir); errors.Is(err, os.ErrExist) {
				err = nil
			}
		}

		var next *os.Root

		if err == nil {
			next, err = fmtChild(dir, name)
		}

		if dir != root {
			_ = dir.Close()
		}

		if err != nil {
			return nil, fmt.Errorf("worktree: %s: %w", rel, err)
		}

		if next == nil {
			return nil, fmt.Errorf("%w: %s: %s is not a real directory", ErrUsage, rel, name)
		}

		dir = next
	}

	return dir, nil
}

// closeParent closes the dir laneParent returned for root.
func closeParent(root, dir *os.Root) {
	if dir != nil && dir != root {
		_ = dir.Close()
	}
}

// presentParent is laneParent without create, with a nil dir and no error when a component is simply missing.
func presentParent(root *os.Root, rel string) (*os.Root, error) {
	dir := root
	parent := path.Dir(rel)

	if parent == "." {
		return dir, nil
	}

	for name := range strings.SplitSeq(parent, "/") {
		if _, err := dir.Lstat(name); errors.Is(err, os.ErrNotExist) {
			closeParent(root, dir)

			return nil, nil //nolint:nilnil // nothing is on disk below it
		}

		next, err := fmtChild(dir, name)
		closeParent(root, dir)

		if err != nil {
			return nil, fmt.Errorf("worktree: %s: %w", rel, err)
		}

		if next == nil {
			return nil, fmt.Errorf("%w: %s: %s is not a real directory", ErrUsage, rel, name)
		}

		dir = next
	}

	return dir, nil
}

// openChecked opens name of dir, which must be the regular file fi describes and have no other hard link.
func openChecked(dir *os.Root, name string, fi os.FileInfo) (*os.File, os.FileInfo, error) {
	// O_NONBLOCK keeps a FIFO swapped in after the Lstat from blocking the open.
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open %s: %w", ErrUsage, name, err)
	}

	got, err := f.Stat()
	if err != nil {
		_ = f.Close()

		return nil, nil, fmt.Errorf("worktree: %w", err)
	}

	if !got.Mode().IsRegular() || !os.SameFile(fi, got) {
		_ = f.Close()

		return nil, nil, fmt.Errorf("%w: %s is not a regular file or changed while it was opened", ErrUsage, name)
	}

	if err := soleLink(got, name); err != nil {
		_ = f.Close()

		return nil, nil, err
	}

	return f, got, nil
}

// soleLink refuses the file fi describes when it has another hard link.
func soleLink(fi os.FileInfo, name string) error {
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
		return fmt.Errorf("%w: %s has other hard links", ErrUsage, name)
	}

	return nil
}

// laneOpen opens the file rel of root through laneParent and openChecked.
func laneOpen(root *os.Root, rel string) (*os.File, os.FileInfo, error) {
	dir, err := laneParent(root, rel, false)
	if err != nil {
		return nil, nil, err
	}

	if dir != root {
		defer func() { _ = dir.Close() }()
	}

	name := path.Base(rel)

	fi, err := dir.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: %s is not a regular file", ErrUsage, rel)
	}

	return openChecked(dir, name, fi)
}

// laneReadFile returns the content and permissions of the file laneOpen opens.
func laneReadFile(root *os.Root, rel string) (data []byte, perm os.FileMode, err error) {
	f, fi, err := laneOpen(root, rel)
	if err != nil {
		return nil, 0, err
	}

	defer func() { _ = f.Close() }()

	if data, err = io.ReadAll(f); err != nil {
		return nil, 0, fmt.Errorf("worktree: %s: %w", rel, err)
	}

	return data, fi.Mode().Perm(), nil
}

// hasDotGit says whether a component of the slash path rel is .git in any letter case.
func hasDotGit(rel string) bool {
	return slices.ContainsFunc(strings.Split(rel, "/"), func(c string) bool { return strings.EqualFold(c, ".git") })
}

// Path is laneTarget refusing a protected file.
func Path(g *gate.Config, lane, p string) (string, error) {
	rel, err := laneTarget(lane, p)
	if err != nil {
		return "", err
	}

	if top, _, _ := strings.Cut(rel, "/"); strings.EqualFold(top, "local") || strings.EqualFold(rel, "CLAUDE.local.md") {
		return "", fmt.Errorf("%w: %s is protected: git ignores it, it never lands and patrol deletes no such file; "+
			"change the live file under patrol's root with `scripts/patrol propose PATH -f DRAFT -m WHY`", ErrUsage, rel)
	}

	if g.LaneHeld(rel) {
		return "", fmt.Errorf("%w: %s is protected: delete it with `scripts/patrol propose PATH --delete -m WHY`; "+
			"a new file goes with `scripts/patrol propose NEW -f DRAFT -m WHY`", ErrUsage, rel)
	}

	return rel, nil
}

// laneTarget checks p, absolute inside lane or relative to it, and returns its lane-relative slash path.
func laneTarget(lane, p string) (string, error) {
	rel, err := laneRel(lane, p)
	if err != nil {
		return "", err
	}

	if hasDotGit(rel) {
		return "", fmt.Errorf("%w: %q is under .git", ErrUsage, p)
	}

	if fi, serr := os.Lstat(filepath.Join(lane, filepath.FromSlash(rel))); serr == nil && fi.IsDir() {
		return "", fmt.Errorf("%w: %q is a directory", ErrUsage, p)
	}

	return rel, nil
}

// laneRel is the slash path of p below lane, its parent directories resolved; the file itself may be a symlink or gone.
func laneRel(lane, p string) (string, error) {
	if p == "" || strings.HasPrefix(p, ":") || strings.ContainsAny(p, "*?[\\") {
		return "", fmt.Errorf("%w: %q is not a plain file path", ErrUsage, p)
	}

	full := p
	if !filepath.IsAbs(p) {
		full = filepath.Join(lane, p)
	}

	full = filepath.Clean(full)

	realLane, err := filepath.EvalSymlinks(lane)
	if err != nil {
		return "", fmt.Errorf("worktree: %w", err)
	}

	if full == filepath.Clean(lane) || full == realLane {
		return "", fmt.Errorf("%w: %q is the worktree itself", ErrUsage, p)
	}

	rel, err := filepath.Rel(realLane, filepath.Join(evalPrefix(filepath.Dir(full)), filepath.Base(full)))
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %q is outside your worktree", ErrUsage, p)
	}

	return filepath.ToSlash(rel), nil
}

// evalPrefix resolves symlinks in the longest existing prefix of p.
func evalPrefix(p string) string {
	var tail []string

	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(append([]string{r}, tail...)...)
		}

		parent, base := filepath.Split(p)
		if parent == "" || filepath.Clean(parent) == p {
			return p
		}

		tail = append([]string{base}, tail...)
		p = filepath.Clean(parent)
	}
}

// inIndex says whether the lane's index holds rel.
func inIndex(ctx context.Context, lane, rel string) (bool, error) {
	_, err := proc.Git(ctx, lane, "ls-files", "--error-unmatch", "--", ":(literal)"+rel)
	if err == nil {
		return true, nil
	}

	if proc.ExitCode(err) == 1 {
		return false, nil
	}

	return false, err
}

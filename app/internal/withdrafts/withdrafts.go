// Package withdrafts runs named Go tests of a worktree as if its proposals' drafts were applied: on a copy of the
// worktree with the drafts laid over their files, so the worktree itself is only read.
package withdrafts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/proc"
)

var (
	// ErrArgs is a refused package, test name or draft.
	ErrArgs = errors.New("withdrafts: bad arguments")

	testName = regexp.MustCompile(`^Test[A-Za-z0-9_]*$`)
	pkgName  = regexp.MustCompile(`^\./[A-Za-z0-9_./-]+$`)
)

// Options are the worktree, one package under its app/, the tests to run and the drafts by the file they replace.
type Options struct {
	Lane   string
	Pkg    string
	Tests  []string
	Drafts map[string]string
}

const (
	dirMode  = 0o755
	fileMode = 0o644
)

func (o *Options) check() error {
	if o.Lane == "" || len(o.Tests) == 0 {
		return fmt.Errorf("%w: a worktree and at least one test are required", ErrArgs)
	}

	if !pkgName.MatchString(o.Pkg) || strings.Contains(o.Pkg, "..") || strings.Contains(o.Pkg, "//") {
		return fmt.Errorf("%w: %q is not one package of app/", ErrArgs, o.Pkg)
	}

	if i := slices.IndexFunc(o.Tests, func(t string) bool { return !testName.MatchString(t) }); i >= 0 {
		return fmt.Errorf("%w: %q is not a test name", ErrArgs, o.Tests[i])
	}

	for rel := range o.Drafts {
		if !fs.ValidPath(rel) || rel == "." {
			return fmt.Errorf("%w: %q is not a path inside the worktree", ErrArgs, rel)
		}
	}

	return nil
}

// Run copies the worktree's files into a temp dir, lays each draft over its file, and runs the tests there with output
// to w; nil when they pass. Nothing is written in the worktree, and the temp dir is removed.
func Run(ctx context.Context, o *Options, w io.Writer) error {
	if err := o.check(); err != nil {
		return err
	}

	lane, err := filepath.Abs(o.Lane)
	if err != nil {
		return fmt.Errorf("withdrafts: %w", err)
	}

	drafts := make(map[string][]byte, len(o.Drafts))

	for rel, file := range o.Drafts {
		data, rerr := readRegular(file)
		if rerr != nil {
			return rerr
		}

		drafts[rel] = data
	}

	tmp, err := os.MkdirTemp("", "withdrafts-")
	if err != nil {
		return fmt.Errorf("withdrafts: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	root, err := os.OpenRoot(tmp)
	if err != nil {
		return fmt.Errorf("withdrafts: %w", err)
	}

	defer func() { _ = root.Close() }()

	if cerr := copyTree(ctx, lane, root); cerr != nil {
		return cerr
	}

	for rel, data := range drafts {
		if perr := put(root, rel, data, fileMode); perr != nil {
			return perr
		}

		fmt.Fprintf(w, "draft over %s\n", rel)
	}

	return runTests(ctx, filepath.Join(tmp, "app"), o, w)
}

func readRegular(file string) ([]byte, error) {
	fi, err := os.Lstat(file)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: draft %s is not a readable regular file", ErrArgs, file)
	}

	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("withdrafts: %w", err)
	}

	return data, nil
}

// copyTree copies the worktree's tracked and untracked files that git does not ignore into root, as they are now.
func copyTree(ctx context.Context, lane string, root *os.Root) error {
	cmd, cancel := proc.GitCmd(ctx, lane, nil, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	defer cancel()

	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("withdrafts: list %s: %w", lane, err)
	}

	for rel := range strings.SplitSeq(string(out), "\x00") {
		if rel == "" {
			continue
		}

		if cerr := copyOne(lane, rel, root); cerr != nil {
			return cerr
		}
	}

	return nil
}

// CopyFile copies the worktree's file rel into root as it is now, a link as a link; a file that is gone is skipped.
func CopyFile(lane, rel string, root *os.Root) error { return copyOne(lane, rel, root) }

func copyOne(lane, rel string, root *os.Root) error {
	src := filepath.Join(lane, filepath.FromSlash(rel))

	fi, err := os.Lstat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("withdrafts: %w", err)
	}

	if dir := path.Dir(rel); dir != "." {
		if err = root.MkdirAll(dir, dirMode); err != nil {
			return fmt.Errorf("withdrafts: %w", err)
		}
	}

	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		target, lerr := os.Readlink(src)
		if lerr != nil {
			return fmt.Errorf("withdrafts: %w", lerr)
		}

		if err = root.Symlink(target, rel); err != nil {
			return fmt.Errorf("withdrafts: %w", err)
		}

		return nil
	case !fi.Mode().IsRegular():
		return nil
	}

	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("withdrafts: %w", err)
	}

	return put(root, rel, data, fi.Mode().Perm())
}

func put(root *os.Root, rel string, data []byte, mode fs.FileMode) error {
	if dir := path.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, dirMode); err != nil {
			return fmt.Errorf("withdrafts: %w", err)
		}
	}

	if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("withdrafts: %w", err)
	}

	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("withdrafts: %w", err)
	}

	_, werr := f.Write(data)

	return errors.Join(werr, f.Close())
}

func runTests(ctx context.Context, appDir string, o *Options, w io.Writer) error {
	pattern := "^(" + strings.Join(o.Tests, "|") + ")$"
	//nolint:forbidigo // go test, not git
	cmd := exec.CommandContext(ctx, "go", "test", "-trimpath", proc.TestTags, "-vet=off", "-count=1", "-run", pattern, o.Pkg)
	cmd.Dir, cmd.Stdout, cmd.Stderr = appDir, w, w

	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PATROL_SESSION=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}

	cmd.Env = append(cmd.Env, "GOWORK=off")

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("withdrafts: the tests failed: %w", err)
	}

	return nil
}

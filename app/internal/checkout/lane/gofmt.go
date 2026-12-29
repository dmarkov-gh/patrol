package lane

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"patrol/internal/gate"
	"patrol/internal/proc"
	"patrol/internal/session"
)

// Fmt formats the changed Go files under app/ from a temp dir in scratch and returns those it rewrote.
func Fmt(ctx context.Context, g *gate.Config, lane, scratch string) ([]string, error) {
	root, err := os.OpenRoot(lane)
	if err != nil {
		return nil, fmt.Errorf("worktree fmt: %w", err)
	}

	defer func() { _ = root.Close() }()

	config, err := fmtConfig(root)
	if err != nil {
		return nil, err
	}

	files, err := fmtable(ctx, g, lane)
	if err != nil || len(files) == 0 {
		return nil, err
	}

	runDir, err := fmtRunDir(scratch, config)
	if err != nil {
		return nil, err
	}

	defer func() { _ = os.RemoveAll(runDir) }()

	var changed []string

	for _, rel := range files {
		wrote, err := fmtFile(ctx, root, runDir, rel)
		if err != nil {
			return changed, fmt.Errorf("worktree fmt: %s: %w", rel, err)
		}

		if wrote {
			changed = append(changed, rel)
		}
	}

	return changed, nil
}

// fmtConfig reads the lint config and go.mod of app/ once, by name; anything but a real dir and regular files is refused.
func fmtConfig(root *os.Root) (files map[string][]byte, err error) {
	dir, err := fmtChild(root, "app")
	if err != nil {
		return nil, fmt.Errorf("worktree fmt: %w", err)
	}

	if dir == nil {
		return nil, fmt.Errorf("%w: app is not a directory", ErrUsage)
	}

	defer func() { _ = dir.Close() }()

	files = map[string][]byte{}

	for _, name := range []string{".golangci.yml", "go.mod"} {
		data, _, ok, err := fmtRead(dir, name)
		if err != nil {
			return nil, fmt.Errorf("worktree fmt: app/%s: %w", name, err)
		}

		if !ok {
			return nil, fmt.Errorf("%w: app/%s is not a regular file", ErrUsage, name)
		}

		files[name] = data
	}

	return files, nil
}

// fmtRunDir makes the formatter's cwd in scratch, holding the checked files.
func fmtRunDir(scratch string, files map[string][]byte) (string, error) {
	dir, err := os.MkdirTemp(scratch, "fmt-*")
	if err != nil {
		return "", fmt.Errorf("worktree fmt: %w", err)
	}

	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			_ = os.RemoveAll(dir)

			return "", fmt.Errorf("worktree fmt: %w", err)
		}
	}

	return dir, nil
}

// fmtFile formats one lane file and says whether it was rewritten.
func fmtFile(ctx context.Context, root *os.Root, runDir, rel string) (bool, error) {
	dir, ok, err := fmtParent(root, rel)
	if !ok {
		return false, err
	}

	defer func() { _ = dir.Close() }()

	data, perm, ok, err := fmtRead(dir, path.Base(rel))
	if !ok {
		return false, err
	}

	out, err := fmtBytes(ctx, runDir, rel, data)
	if err != nil || bytes.Equal(out, data) {
		return false, err
	}

	if err := fmtWrite(dir, path.Base(rel), out, perm); err != nil {
		return false, err
	}

	return true, nil
}

// fmtParent opens the parent of rel one real directory at a time, as os.Root follows symlinks that stay inside it.
func fmtParent(root *os.Root, rel string) (dir *os.Root, ok bool, err error) {
	dir = root

	for name := range strings.SplitSeq(path.Dir(rel), "/") {
		next, err := fmtChild(dir, name)
		if dir != root {
			_ = dir.Close()
		}

		if next == nil {
			return nil, false, err
		}

		dir = next
	}

	return dir, true, nil
}

// fmtChild opens the real directory name of dir; a missing one, any other file or a swapped one is nil.
func fmtChild(dir *os.Root, name string) (*os.Root, error) {
	fi, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !fi.IsDir()) {
		return nil, nil //nolint:nilnil // the file is skipped
	}

	if err != nil {
		return nil, fmt.Errorf("parent: %w", err)
	}

	sub, err := dir.OpenRoot(name)
	if err != nil {
		return nil, fmt.Errorf("parent: %w", err)
	}

	got, err := sub.Stat(".")
	if err == nil && os.SameFile(fi, got) {
		return sub, nil
	}

	_ = sub.Close()

	if err != nil {
		return nil, fmt.Errorf("parent: %w", err)
	}

	return nil, nil //nolint:nilnil // a swapped directory is skipped
}

// fmtRead reads the regular file name of dir; ok is false for one to skip, and a hard-linked one is refused.
func fmtRead(dir *os.Root, name string) (data []byte, perm os.FileMode, ok bool, err error) {
	fi, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !fi.Mode().IsRegular()) {
		return nil, 0, false, nil
	}

	if err != nil {
		return nil, 0, false, fmt.Errorf("read: %w", err)
	}

	// O_NONBLOCK keeps a FIFO swapped in after the Lstat from blocking the open.
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, false, fmt.Errorf("read: %w", err)
	}

	defer func() { _ = f.Close() }()

	got, err := f.Stat()
	if err != nil {
		return nil, 0, false, fmt.Errorf("read: %w", err)
	}

	if !got.Mode().IsRegular() || !os.SameFile(fi, got) {
		return nil, 0, false, nil
	}

	if data, err = readSole(f, got, name); err != nil {
		return nil, 0, false, err
	}

	return data, got.Mode().Perm(), true, nil
}

// readSole reads f, which fi describes, unless it has another hard link.
func readSole(f *os.File, fi os.FileInfo, name string) ([]byte, error) {
	if err := soleLink(fi, name); err != nil {
		return nil, err
	}

	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}

	return data, nil
}

// fmtBytes passes data through the formatters; golangci-lint gets no path, so it writes no file.
func fmtBytes(ctx context.Context, runDir, rel string, data []byte) ([]byte, error) {
	//nolint:forbidigo // golangci-lint fmt, not git
	cmd := exec.CommandContext(ctx, proc.Binary(ctx, "golangci-lint"), "fmt", "--config", ".golangci.yml",
		"-E", "gofmt,gci,goimports", "--stdin") // -E replaces the config's list
	cmd.Dir = runDir

	// goimports may run go unsandboxed: these keep it from fetching a toolchain or a module.
	cmd.Env = append(proc.Environ(session.Env),
		"GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOVCS=*:off", "GOFLAGS=-mod=readonly")
	proc.OwnGroup(cmd)

	var stdout, stderr bytes.Buffer

	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), &stdout, &stderr

	err := cmd.Run()
	if err == nil && stdout.Len() == 0 {
		err = errFmtEmpty
	}

	if err != nil {
		return nil, fmt.Errorf("golangci-lint: %w\n%s%s", err, stdout.Bytes(), stderr.Bytes())
	}

	if stderr.Len() > 0 {
		fmt.Fprintf(os.Stderr, "%s: %s", rel, stderr.Bytes())
	}

	return stdout.Bytes(), nil
}

var errFmtEmpty = errors.New("empty output")

// fmtWrite replaces name in dir by rename: it follows no symlink and leaves the old inode's other links unchanged.
func fmtWrite(dir *os.Root, name string, data []byte, perm os.FileMode) error {
	tmp := ".fmt-" + rand.Text()

	// Chmod below sets perm whatever the umask.
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}

	_, werr := f.Write(data)
	cerr := f.Chmod(perm)

	if err = errors.Join(werr, cerr, f.Close()); err == nil {
		err = dir.Rename(tmp, name)
	}

	if err != nil {
		_ = dir.Remove(tmp)

		return fmt.Errorf("write: %w", err)
	}

	return nil
}

// Changed lists the names under dir of lane that differ from the merge-base with main or are untracked.
func Changed(ctx context.Context, lane, dir string) ([]string, error) {
	base, err := proc.Git(ctx, lane, "merge-base", mainRef, "HEAD")
	if err != nil {
		return nil, fmt.Errorf("changed files: %w", err)
	}

	diff, err := proc.Git(ctx, lane, "diff", "--name-only", "--no-renames", "-z", base, argsEnd, dir)
	if err != nil {
		return nil, fmt.Errorf("changed files: %w", err)
	}

	untracked, err := proc.Git(ctx, lane, "ls-files", "--others", "--exclude-standard", "-z", argsEnd, dir)
	if err != nil {
		return nil, fmt.Errorf("changed files: %w", err)
	}

	names := strings.Split(diff+"\x00"+untracked, "\x00")
	slices.Sort(names)

	return slices.DeleteFunc(slices.Compact(names), func(rel string) bool { return rel == "" }), nil
}

// fmtable lists the unprotected .go names of Changed under app/.
func fmtable(ctx context.Context, g *gate.Config, lane string) ([]string, error) {
	names, err := Changed(ctx, lane, "app")
	if err != nil {
		return nil, fmt.Errorf("worktree fmt: %w", err)
	}

	return slices.DeleteFunc(names, func(rel string) bool {
		return !strings.HasSuffix(rel, ".go") || g.ProtectedPath(rel)
	}), nil
}

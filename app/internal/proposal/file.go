package proposal

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"time"

	"patrol/internal/proc"
)

const (
	fileMode = 0o644
	execMode = 0o755
	dirMode  = 0o755
	diffWait = 10 * time.Second
)

// Current is the file's bytes and hash under root, nil and "" when it is missing; a symlink or a non-regular file is
// refused, so a write never follows one.
func Current(root, rel string) (data []byte, sum string, err error) {
	r, err := os.OpenRoot(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}

	if err != nil {
		return nil, "", fmt.Errorf("open %s: %w", root, err)
	}

	defer r.Close()

	fi, err := r.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}

	if err != nil {
		return nil, "", fmt.Errorf("stat %s: %w", rel, err)
	}

	if !fi.Mode().IsRegular() {
		return nil, "", fmt.Errorf("%w: %s", ErrNotFile, rel)
	}

	data, err = r.ReadFile(rel)
	if err != nil {
		return nil, "", fmt.Errorf("read %s: %w", rel, err)
	}

	return data, Sum(data), nil
}

// Moved says the live file holds neither the bytes the proposal was made against nor its own, or cannot be read.
func (p *Proposal) Moved() (bool, error) {
	_, cur, err := Current(p.Root, p.Path)

	return err != nil || p.stale(cur), err
}

func (p *Proposal) stale(cur string) bool { return cur != p.Base && cur != p.SHA }

// write replaces rel under root through a fresh temp file and a rename, keeping the old file's mode; bak keeps the old
// file beside it as rel.bak.
func write(root, rel string, data []byte, executable, bak bool) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("open %s: %w", root, err)
	}

	defer r.Close()

	mode, err := keepOld(r, rel, executable, bak)
	if err != nil {
		return err
	}

	if dir := path.Dir(rel); dir != "." {
		if merr := r.MkdirAll(dir, dirMode); merr != nil {
			return fmt.Errorf("mkdir %s: %w", dir, merr)
		}
	}

	return Replace(r, rel, data, mode)
}

// remove deletes rel under root; bak keeps the file beside it as rel.bak. A missing file is no error.
func remove(root, rel string, bak bool) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("open %s: %w", root, err)
	}

	defer r.Close()

	if _, err = keepOld(r, rel, false, bak); err != nil {
		return err
	}

	if err = r.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", rel, err)
	}

	return nil
}

// keepOld is the mode the new file takes, an existing file's own; bak copies an existing rel to rel.bak first.
func keepOld(r *os.Root, rel string, executable, bak bool) (os.FileMode, error) {
	mode := os.FileMode(fileMode)
	if executable {
		mode = execMode
	}

	old, err := r.Lstat(rel)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return mode, nil
	case err != nil:
		return 0, fmt.Errorf("stat %s: %w", rel, err)
	case !old.Mode().IsRegular():
		return 0, fmt.Errorf("%w: %s", ErrNotFile, rel)
	}

	mode = old.Mode().Perm()

	if !bak {
		return mode, nil
	}

	prev, err := r.ReadFile(rel)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", rel, err)
	}

	return mode, Replace(r, rel+Bak, prev, old.Mode().Perm())
}

// Replace renames a fresh temp file holding data over rel under r, so a hardlink to the old file keeps its bytes.
func Replace(r *os.Root, rel string, data []byte, mode os.FileMode) error {
	var rnd [8]byte

	_, _ = rand.Read(rnd[:])
	tmp := path.Join(path.Dir(rel), "."+path.Base(rel)+".patrol-"+hex.EncodeToString(rnd[:]))

	f, err := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}

	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = r.Chmod(tmp, mode)
	}

	if err == nil {
		err = r.Rename(tmp, rel)
	}

	if err != nil {
		_ = r.Remove(tmp)

		return fmt.Errorf("write %s: %w", rel, err)
	}

	return nil
}

// modeOf is the permission bits of rel under root.
func modeOf(root, rel string) (os.FileMode, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", root, err)
	}
	defer r.Close()

	fi, err := r.Lstat(rel)
	if err != nil {
		return 0, fmt.Errorf("stat %s: %w", rel, err)
	}

	return fi.Mode().Perm(), nil
}

// restore puts back what write replaced: the old bytes under their mode, or no file.
func restore(root, rel string, old []byte, existed bool, mode os.FileMode) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("open %s: %w", root, err)
	}
	defer r.Close()

	if existed {
		if dir := path.Dir(rel); dir != "." {
			if err = r.MkdirAll(dir, dirMode); err != nil {
				return fmt.Errorf("mkdir %s: %w", dir, err)
			}
		}

		return Replace(r, rel, old, mode)
	}

	if err = r.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", rel, err)
	}

	return nil
}

// Label is the path a display name has in a Patch.
func Label(display string) string { return filepath.ToSlash(filepath.Clean("/" + display))[1:] }

// Patch is the unified diff from old (none when !existed) to data, both named label.
func Patch(ctx context.Context, label string, old []byte, existed bool, data []byte, executable bool) (string, error) {
	tmp, err := os.MkdirTemp("", "proposal-diff-")
	if err != nil {
		return "", fmt.Errorf("diff: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	label = Label(label)
	from, to := os.DevNull, filepath.Join("b", label)

	if existed {
		from = filepath.Join("a", label)
		if werr := tempFile(tmp, from, old, false); werr != nil {
			return "", werr
		}
	}

	if werr := tempFile(tmp, to, data, executable && !existed); werr != nil {
		return "", werr
	}

	return diffFiles(ctx, tmp, label, from, to)
}

// DeletePatch is the unified diff from old to no file, named label.
func DeletePatch(ctx context.Context, label string, old []byte) (string, error) {
	tmp, err := os.MkdirTemp("", "proposal-diff-")
	if err != nil {
		return "", fmt.Errorf("diff: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	label = Label(label)
	from := filepath.Join("a", label)

	if werr := tempFile(tmp, from, old, false); werr != nil {
		return "", werr
	}

	return diffFiles(ctx, tmp, label, from, os.DevNull)
}

// diffFiles is `git diff --no-index` of from and to under dir.
func diffFiles(ctx context.Context, dir, label, from, to string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, diffWait)
	defer cancel()

	cmd, cancelCmd := proc.GitCmd(ctx, dir, nil, "diff", "--no-index", "--text", "--no-color", "--no-ext-diff", "--no-prefix", "--",
		from, to)
	defer cancelCmd()

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() == 1 {
		err = nil
	}

	if err != nil {
		return "", fmt.Errorf("diff %s: %w: %s", label, err, bytes.TrimSpace(stderr.Bytes()))
	}

	return string(out), nil
}

func tempFile(dir, rel string, data []byte, executable bool) error {
	p := filepath.Join(dir, rel)

	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("diff: %w", err)
	}

	mode := os.FileMode(fileMode)
	if executable {
		mode = execMode
	}

	if err := os.WriteFile(p, data, 0o600); err != nil {
		return fmt.Errorf("diff: %w", err)
	}

	if err := os.Chmod(p, mode); err != nil {
		return fmt.Errorf("diff: %w", err)
	}

	return nil
}

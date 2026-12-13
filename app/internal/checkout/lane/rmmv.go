package lane

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"patrol/internal/gate"
	"patrol/internal/proc"
)

// Remove checks every path, then deletes the files from lane and from its index.
func Remove(ctx context.Context, g *gate.Config, lane string, paths []string) ([]string, error) {
	files, err := removable(ctx, g, lane, paths)
	if err != nil {
		return nil, err
	}

	root, err := openRealRoot(lane)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	return removeChecked(ctx, root, lane, files)
}

// removeChecked opens every file's parent through real directories before any change, deletes through those handles
// and changes only the index with git.
func removeChecked(ctx context.Context, root *os.Root, lane string, files []laneFileState) ([]string, error) {
	dirs, err := removeParents(root, files)

	defer func() {
		for _, dir := range dirs {
			closeParent(root, dir)
		}
	}()

	if err == nil {
		err = unindex(ctx, lane, files)
	}

	if err != nil {
		return nil, err
	}

	lines, err := removeLeaves(files, dirs)
	if err != nil {
		return lines, err
	}

	for _, f := range files {
		if f.indexed {
			pruneParents(root, f.rel)
		}
	}

	return lines, nil
}

// removeParents is removeParent of each file; on an error it returns those opened so far.
func removeParents(root *os.Root, files []laneFileState) ([]*os.Root, error) {
	dirs := make([]*os.Root, 0, len(files))

	for _, f := range files {
		dir, err := removeParent(root, f)
		if err != nil {
			return dirs, err
		}

		dirs = append(dirs, dir)
	}

	return dirs, nil
}

// unindex removes the indexed files from the index only.
func unindex(ctx context.Context, lane string, files []laneFileState) error {
	var tracked []string

	for _, f := range files {
		if f.indexed {
			tracked = append(tracked, ":(literal)"+f.rel)
		}
	}

	if len(tracked) == 0 {
		return nil
	}

	if _, err := proc.Git(ctx, lane, slices.Insert(tracked, 0, "rm", "--cached", "-q", "-f", argsEnd)...); err != nil {
		return fmt.Errorf("worktree rm: %w", err)
	}

	return nil
}

// removeLeaves deletes each file with a held parent and returns a line for each file.
func removeLeaves(files []laneFileState, dirs []*os.Root) ([]string, error) {
	lines := make([]string, 0, len(files))

	for i, f := range files {
		if dirs[i] != nil {
			if err := dirs[i].Remove(path.Base(f.rel)); err != nil && (!f.indexed || !errors.Is(err, os.ErrNotExist)) {
				return lines, fmt.Errorf("worktree rm: %w", err)
			}
		}

		lines = append(lines, "removed "+f.rel)
	}

	return lines, nil
}

// removeParent is the held parent of f's file, nil when an indexed file has nothing on disk to delete.
func removeParent(root *os.Root, f laneFileState) (*os.Root, error) {
	dir, err := presentParent(root, f.rel)
	if err != nil {
		return nil, err
	}

	if dir != nil {
		fi, lerr := dir.Lstat(path.Base(f.rel))

		switch {
		case lerr == nil && !fi.IsDir():
			return dir, nil
		case lerr == nil:
			err = fmt.Errorf("%w: %s is a directory", ErrUsage, f.rel)
		case !errors.Is(lerr, os.ErrNotExist):
			err = fmt.Errorf("worktree rm: %w", lerr)
		}

		closeParent(root, dir)
	}

	if err == nil && !f.indexed {
		err = fmt.Errorf("%w: %s does not exist", ErrUsage, f.rel)
	}

	return nil, err
}

// pruneParents removes the parents of rel that are empty directories, up to the first that stays.
func pruneParents(root *os.Root, rel string) {
	for p := path.Dir(rel); p != "."; p = path.Dir(p) {
		if !pruneDir(root, p) {
			return
		}
	}
}

func pruneDir(root *os.Root, rel string) bool {
	dir, err := laneParent(root, rel, false)
	if err != nil {
		return false
	}

	defer closeParent(root, dir)

	fi, err := dir.Lstat(path.Base(rel))

	return err == nil && fi.IsDir() && dir.Remove(path.Base(rel)) == nil
}

// laneFileState is a lane file and whether the index holds it.
type laneFileState struct {
	rel     string
	indexed bool
}

// removable checks every path before anything is removed and returns the distinct files, in order.
func removable(ctx context.Context, g *gate.Config, lane string, paths []string) ([]laneFileState, error) {
	var files []laneFileState

	for _, p := range paths {
		rel, err := Path(g, lane, p)
		if err != nil {
			return nil, err
		}

		if slices.ContainsFunc(files, func(f laneFileState) bool { return f.rel == rel }) {
			continue
		}

		in, err := inIndex(ctx, lane, rel)
		if err != nil {
			return nil, err
		}

		if _, serr := os.Lstat(filepath.Join(lane, filepath.FromSlash(rel))); serr != nil && !in {
			return nil, fmt.Errorf("%w: %s does not exist", ErrUsage, rel)
		}

		files = append(files, laneFileState{rel, in})
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("%w: name the files to delete", ErrUsage)
	}

	return files, nil
}

// Move checks both paths, then renames one file of lane, moving its index entry with it.
func Move(ctx context.Context, g *gate.Config, lane, from, to string) ([]string, error) {
	src, dst, err := movable(ctx, g, lane, from, to)
	if err != nil {
		return nil, err
	}

	in, err := inIndex(ctx, lane, src)
	if err != nil {
		return nil, err
	}

	root, err := openRealRoot(lane)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	if err := moveChecked(ctx, root, lane, src, dst, in); err != nil {
		return nil, err
	}

	return []string{"moved " + src + " -> " + dst}, nil
}

// moveChecked renames src to dst between their held parents and changes only the index with git.
func moveChecked(ctx context.Context, root *os.Root, lane, src, dst string, indexed bool) error {
	from, err := moveSource(root, src)
	if err != nil {
		return err
	}

	defer closeParent(root, from)

	var mode, oid string

	if indexed {
		if mode, oid, err = indexEntry(ctx, lane, src); err != nil {
			return err
		}
	}

	to, err := laneParent(root, dst, true)
	if err != nil {
		return err
	}

	defer closeParent(root, to)

	if _, lerr := to.Lstat(path.Base(dst)); !errors.Is(lerr, os.ErrNotExist) {
		return fmt.Errorf("%w: %s exists", ErrUsage, dst)
	}

	return withDirs(from, to, func(fromDir, toDir *os.File) error {
		if err := renameAt(fromDir, path.Base(src), toDir, path.Base(dst)); err != nil || !indexed {
			return err
		}

		err := reindex(ctx, lane, src, dst, mode+","+oid)
		if err != nil {
			return errors.Join(err, renameAt(toDir, path.Base(dst), fromDir, path.Base(src)))
		}

		return nil
	})
}

// moveSource is the held parent of src, which must still be a regular file in it.
func moveSource(root *os.Root, src string) (*os.Root, error) {
	dir, err := laneParent(root, src, false)
	if err != nil {
		return nil, err
	}

	if fi, lerr := dir.Lstat(path.Base(src)); lerr != nil || !fi.Mode().IsRegular() {
		closeParent(root, dir)

		return nil, fmt.Errorf("%w: %s is not a file", ErrUsage, src)
	}

	return dir, nil
}

// reindex moves src's index entry, as modeOid, to dst in one write; unstaged edits stay unstaged.
func reindex(ctx context.Context, lane, src, dst, modeOid string) error {
	if _, err := proc.Git(ctx, lane, "update-index", "--add", "--cacheinfo", modeOid+","+dst,
		"--force-remove", argsEnd, src); err != nil {
		return fmt.Errorf("worktree mv: %w", err)
	}

	return nil
}

// withDirs calls act with the directories of two roots open as files.
func withDirs(from, to *os.Root, act func(fromDir, toDir *os.File) error) error {
	fromDir, err := from.Open(".")
	if err != nil {
		return fmt.Errorf("worktree mv: %w", err)
	}

	defer func() { _ = fromDir.Close() }()

	toDir, err := to.Open(".")
	if err != nil {
		return fmt.Errorf("worktree mv: %w", err)
	}

	defer func() { _ = toDir.Close() }()

	return act(fromDir, toDir)
}

// renameAt renames between two open directories; os.Root.Rename follows symlinks that stay inside the root.
func renameAt(from *os.File, name string, to *os.File, newName string) error {
	if err := unix.Renameat(int(from.Fd()), name, int(to.Fd()), newName); err != nil {
		return fmt.Errorf("worktree mv: rename %s: %w", name, err)
	}

	return nil
}

// indexEntry is the mode and object of rel's index entry, which must be merged.
func indexEntry(ctx context.Context, lane, rel string) (mode, oid string, err error) {
	out, err := proc.Git(ctx, lane, gitLsFiles, "-s", "-z", argsEnd, ":(literal)"+rel)
	if err != nil {
		return "", "", fmt.Errorf("worktree mv: %w", err)
	}

	meta, name, _ := strings.Cut(strings.TrimSuffix(out, "\x00"), "\t")
	f := strings.Fields(meta)

	if name != rel || len(f) != 3 || f[2] != "0" {
		return "", "", fmt.Errorf("%w: %s is unmerged or not one file in the index", ErrUsage, rel)
	}

	return f[0], f[1], nil
}

// movable checks both paths and returns them as lane-relative: from a regular file, to a path that is free.
func movable(ctx context.Context, g *gate.Config, lane, from, to string) (src, dst string, err error) {
	if src, err = Path(g, lane, from); err != nil {
		return "", "", err
	}

	if dst, err = Path(g, lane, to); err != nil {
		return "", "", err
	}

	if fi, serr := os.Lstat(filepath.Join(lane, filepath.FromSlash(src))); serr != nil || !fi.Mode().IsRegular() {
		return "", "", fmt.Errorf("%w: %s is not a file", ErrUsage, src)
	}

	dstFull := filepath.Join(lane, filepath.FromSlash(dst))

	if _, serr := os.Lstat(dstFull); serr == nil {
		return "", "", fmt.Errorf("%w: %s exists", ErrUsage, dst)
	}

	// The index may hold a file or a directory that is missing on disk; the move would replace its entries.
	exact, below, err := gitListed(ctx, lane, dst, gitLsFiles, "-z")
	if err != nil {
		return "", "", fmt.Errorf("worktree mv: %w", err)
	}

	if below {
		return "", "", fmt.Errorf("%w: the index holds files below %s", ErrUsage, dst)
	}

	if exact {
		return "", "", fmt.Errorf("%w: the index holds %s", ErrUsage, dst)
	}

	if err := checkMoveParents(lane, dstFull); err != nil {
		return "", "", err
	}

	return src, dst, checkIndexParents(ctx, lane, dst)
}

// checkIndexParents refuses a destination below a file of the index, which may be missing on disk.
func checkIndexParents(ctx context.Context, lane, dst string) error {
	for d := path.Dir(dst); d != "."; d = path.Dir(d) {
		exact, _, err := gitListed(ctx, lane, d, gitLsFiles, "-z")
		if err != nil {
			return fmt.Errorf("worktree mv: %w", err)
		}

		if exact {
			return fmt.Errorf("%w: the index holds the file %s", ErrUsage, d)
		}
	}

	return nil
}

// checkMoveParents refuses a destination with a file among its existing parent directories.
func checkMoveParents(lane, dstFull string) error {
	for d := filepath.Dir(dstFull); d != filepath.Clean(lane) && strings.HasPrefix(d, filepath.Clean(lane)); d = filepath.Dir(d) {
		fi, err := os.Lstat(d)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			return fmt.Errorf("worktree: %w", err)
		}

		if !fi.IsDir() {
			return fmt.Errorf("%w: %s is not a directory", ErrUsage, d)
		}

		return nil
	}

	return nil
}

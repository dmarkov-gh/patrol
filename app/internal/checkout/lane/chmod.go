package lane

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/gate"
)

// Chmod takes the mode then the paths; it checks every path, then sets mode|0o111 on each regular file.
func Chmod(g *gate.Config, lane string, args []string) ([]string, error) {
	if len(args) == 0 || args[0] != "+x" {
		return nil, fmt.Errorf("%w: only the mode +x is accepted", ErrUsage)
	}

	rels, err := chmodable(g, lane, args[1:])
	if err != nil {
		return nil, err
	}

	root, err := openRealRoot(lane)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	return chmodFiles(root, rels)
}

const (
	execBits os.FileMode = 0o111
	modeDir  os.FileMode = 0o750
)

// chmodFiles opens every file checked before it changes the mode of any, through the open handles.
func chmodFiles(root *os.Root, rels []string) ([]string, error) {
	files := make([]*os.File, 0, len(rels))
	perms := make([]os.FileMode, 0, len(rels))

	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()

	for _, rel := range rels {
		f, fi, err := laneOpen(root, rel)
		if err != nil {
			return nil, err
		}

		files = append(files, f)
		perms = append(perms, fi.Mode().Perm())
	}

	lines := make([]string, 0, len(rels))

	for i, rel := range rels {
		if err := files[i].Chmod(perms[i] | execBits); err != nil {
			return lines, fmt.Errorf("worktree chmod: %w", err)
		}

		lines = append(lines, "chmod +x "+rel)
	}

	return lines, nil
}

// chmodable checks every path and returns the distinct lane-relative regular files, in order.
func chmodable(g *gate.Config, lane string, paths []string) ([]string, error) {
	var rels []string

	for _, p := range paths {
		rel, err := Path(g, lane, p)
		if err != nil {
			return nil, err
		}

		if fi, serr := os.Lstat(filepath.Join(lane, filepath.FromSlash(rel))); serr != nil || !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s is not a regular file", ErrUsage, rel)
		}

		if !slices.Contains(rels, rel) {
			rels = append(rels, rel)
		}
	}

	if len(rels) == 0 {
		return nil, fmt.Errorf("%w: name the files", ErrUsage)
	}

	return rels, nil
}

// replaceFile is a checked lane file with its content.
type replaceFile struct {
	rel  string
	data []byte
	exec bool
}

// Replace checks and reads every file before it writes any, then returns a `path count` line for each.
func Replace(lane, from, to string, paths []string) ([]string, error) {
	if from == "" {
		return nil, fmt.Errorf("%w: the string to replace is empty", ErrUsage)
	}

	root, err := openRealRoot(lane)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	files, err := replaceable(root, lane, paths)
	if err != nil {
		return nil, err
	}

	return replaceWrite(root, files, from, to)
}

// replaceWrite rewrites the read files that hold from and returns a `path count` line for each.
func replaceWrite(root *os.Root, files []replaceFile, from, to string) ([]string, error) {
	lines := make([]string, 0, len(files))

	for _, f := range files {
		n := bytes.Count(f.data, []byte(from))

		if out := bytes.ReplaceAll(f.data, []byte(from), []byte(to)); !bytes.Equal(out, f.data) {
			if err := writeIn(root, f.rel, out, f.exec); err != nil {
				return lines, err
			}
		}

		lines = append(lines, fmt.Sprintf("%s %d", f.rel, n))
	}

	return lines, nil
}

// replaceable checks every path and returns the distinct files, in order.
func replaceable(root *os.Root, lane string, paths []string) ([]replaceFile, error) {
	var files []replaceFile

	for _, p := range paths {
		rel, err := laneRel(lane, p)
		if err != nil {
			return nil, err
		}

		if hasDotGit(rel) {
			return nil, fmt.Errorf("%w: %q is under .git", ErrUsage, p)
		}

		if gate.LaneProtected(rel) {
			return nil, fmt.Errorf("%w: %s is protected: change it with `scripts/patrol propose PATH -f DRAFT -m WHY`",
				ErrUsage, rel)
		}

		if slices.ContainsFunc(files, func(f replaceFile) bool { return f.rel == rel }) {
			continue
		}

		f, err := readReplaceable(root, rel)
		if err != nil {
			return nil, err
		}

		files = append(files, f)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("%w: name the files", ErrUsage)
	}

	return files, nil
}

// readReplaceable reads the regular file rel, spelled as on disk: on a case-insensitive disk the write would rename it.
func readReplaceable(root *os.Root, rel string) (replaceFile, error) {
	if err := checkSpelled(root, rel); err != nil {
		return replaceFile{}, err
	}

	data, perm, err := laneReadFile(root, rel)
	if err != nil {
		return replaceFile{}, err
	}

	return replaceFile{rel: rel, data: data, exec: perm&0o111 != 0}, nil
}

// checkSpelled holds that every component of rel is listed by that name in its open parent.
func checkSpelled(root *os.Root, rel string) error {
	dir := root

	defer func() {
		if dir != root {
			_ = dir.Close()
		}
	}()

	parts := strings.Split(rel, "/")

	for i, c := range parts {
		entries, err := fs.ReadDir(dir.FS(), ".")
		if err != nil || !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == c }) {
			return fmt.Errorf("%w: %s does not exist", ErrUsage, rel)
		}

		if i == len(parts)-1 {
			break
		}

		next, err := laneParent(dir, c+"/"+parts[i+1], false)
		if err != nil {
			return err
		}

		if dir != root {
			_ = dir.Close()
		}

		dir = next
	}

	return nil
}

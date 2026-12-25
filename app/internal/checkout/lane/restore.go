package lane

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/gate"
	"patrol/internal/proc"
)

// Restore checks every path, then returns each file in HEAD to HEAD's content and out of the index; a file
// outside HEAD but in the index is only removed from the index and stays on disk.
func Restore(ctx context.Context, g *gate.Config, lane string, paths []string) ([]string, error) {
	return restore(ctx, lane, paths, g.LaneHeld, "return it to main's with `scripts/patrol worktree restore --main FILE…`; "+
		"it changes otherwise only through `scripts/patrol propose`")
}

// RestorePart is Restore in a part's worktree.
func RestorePart(ctx context.Context, g *gate.Config, wt string, paths []string) ([]string, error) {
	return restore(ctx, wt, paths, g.ProtectedPath, "it changes only through `patrol propose`")
}

// restore refuses a held file with refusal.
func restore(ctx context.Context, lane string, paths []string, held func(rel string) bool, refusal string) ([]string, error) {
	rels, inHead, err := restorable(ctx, lane, paths, held, refusal)
	if err != nil {
		return nil, err
	}

	root, err := openRealRoot(lane)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	if err := restoreChecked(ctx, root, lane, rels, inHead); err != nil {
		return nil, err
	}

	lines := make([]string, 0, len(rels))
	for _, rel := range rels {
		lines = append(lines, "restored "+rel)
	}

	return lines, nil
}

// restoreChecked converts HEAD's entries and checks their parents before any change, then gives rels HEAD's index
// entries, or none, and writes the entries below root.
func restoreChecked(ctx context.Context, root *os.Root, lane string, rels []string, inHead map[string]bool) error {
	var tracked []string

	for _, rel := range rels {
		if inHead[rel] {
			tracked = append(tracked, rel)
		}
	}

	entries, err := headEntries(ctx, lane, "HEAD", tracked)
	if err != nil {
		return fmt.Errorf("worktree restore: %w", err)
	}

	data, err := entryBytes(ctx, lane, "HEAD", entries)
	if err != nil {
		return fmt.Errorf("worktree restore: %w", err)
	}

	for _, e := range entries {
		if err := checkParents(root, e.path, nil); err != nil {
			return err
		}
	}

	if err := setIndex(ctx, lane, rels, entries, nil); err != nil {
		return err
	}

	for i, e := range entries {
		if err := placeEntry(root, e, data[i]); err != nil {
			return fmt.Errorf("worktree restore: %w", err)
		}
	}

	return nil
}

// setIndex drops every index entry of each of drop, its stages included, then adds entries and the stage records
// `mode oid stage<TAB>path`; a new entry has no stat data, so git compares its file by content.
func setIndex(ctx context.Context, wt string, drop []string, entries []treeEntry, stages []string) error {
	zero, err := proc.Git(ctx, wt, "hash-object", "-t", "tree", os.DevNull)
	if err != nil {
		return err
	}

	var info strings.Builder

	for _, p := range drop {
		info.WriteString("0 " + strings.Repeat("0", len(zero)) + "\t" + p + "\x00")
	}

	for _, e := range entries {
		info.WriteString(e.mode + " " + e.oid + "\t" + e.path + "\x00")
	}

	for _, rec := range stages {
		info.WriteString(rec + "\x00")
	}

	if _, _, err = gitIO(ctx, wt, nil, []byte(info.String()), "update-index", "-z", "--index-info"); err != nil {
		return fmt.Errorf("worktree: %w", err)
	}

	return nil
}

// treeEntry is one entry of a git tree.
type treeEntry struct{ path, mode, oid string }

// headEntries are rev's entries for rels, in rev's order.
func headEntries(ctx context.Context, wt, rev string, rels []string) ([]treeEntry, error) {
	if len(rels) == 0 {
		return nil, nil
	}

	specs := make([]string, 0, len(rels))
	for _, rel := range rels {
		specs = append(specs, ":(literal)"+rel)
	}

	out, err := gitRaw(ctx, wt, slices.Concat([]string{"ls-tree", "-r", "-z", rev, argsEnd}, specs)...)
	if err != nil {
		return nil, err
	}

	var entries []treeEntry

	for rec := range strings.SplitSeq(string(out), "\x00") {
		meta, name, ok := strings.Cut(rec, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 && slices.Contains(rels, name) {
			entries = append(entries, treeEntry{path: name, mode: f[0], oid: f[2]})
		}
	}

	return entries, nil
}

// entryBytes are what placeEntry writes for each entry: a file's blob as checkout converts it under attrTree's
// attributes, a symlink's target, nothing for a gitlink.
func entryBytes(ctx context.Context, wt, attrTree string, entries []treeEntry) ([][]byte, error) {
	data := make([][]byte, len(entries))

	for i, e := range entries {
		var err error

		switch e.mode {
		case gitModeFile, gitModeExec:
			data[i], err = gitRaw(ctx, wt, "--attr-source="+attrTree, "cat-file", "--filters", "--path="+e.path, e.oid)
		case gitModeLink:
			data[i], err = gitRaw(ctx, wt, "cat-file", "blob", e.oid)
		case gitModeSub:
		default:
			err = fmt.Errorf("%w: %s has mode %s", ErrUsage, e.path, e.mode)
		}

		if err != nil {
			return nil, err
		}
	}

	return data, nil
}

// checkParents refuses rel when an existing parent of it is not a real directory, unless gone says that parent is
// deleted first.
func checkParents(root *os.Root, rel string, gone map[string]bool) error {
	parent := path.Dir(rel)
	if parent == "." {
		return nil
	}

	dir := root
	defer func() { closeParent(root, dir) }()

	parts := strings.Split(parent, "/")

	for i, name := range parts {
		fi, err := dir.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("worktree: %s: %w", rel, err)
		}

		if !fi.IsDir() && gone[strings.Join(parts[:i+1], "/")] {
			return nil
		}

		next, err := fmtChild(dir, name)
		if err != nil {
			return fmt.Errorf("worktree: %s: %w", rel, err)
		}

		if next == nil {
			return fmt.Errorf("%w: %s: %s is not a real directory", ErrUsage, rel, name)
		}

		closeParent(root, dir)
		dir = next
	}

	return nil
}

// placeEntry writes e below root through real parent directories, made when missing, replacing what is at its path
// without following it; a directory there gives way unless e is a gitlink.
func placeEntry(root *os.Root, e treeEntry, data []byte) error {
	dir, err := laneParent(root, e.path, true)
	if err != nil {
		return err
	}

	defer closeParent(root, dir)

	name := path.Base(e.path)

	switch e.mode {
	case gitModeFile:
		err = clearDir(dir, name, func() error { return fmtWrite(dir, name, data, modeFile) })
	case gitModeExec:
		err = clearDir(dir, name, func() error { return fmtWrite(dir, name, data, modeExec) })
	case gitModeLink:
		err = clearDir(dir, name, func() error { return linkIn(dir, name, string(data)) })
	default:
		err = gitlinkDir(dir, name)
	}

	if err != nil {
		return fmt.Errorf("%s: %w", e.path, err)
	}

	return nil
}

// clearDir removes the directory name of dir, if one is there, then runs write.
func clearDir(dir *os.Root, name string, write func() error) error {
	if fi, lerr := dir.Lstat(name); lerr == nil && fi.IsDir() {
		if err := dir.RemoveAll(name); err != nil {
			return fmt.Errorf("remove: %w", err)
		}
	}

	return write()
}

// linkIn replaces name of dir by rename with a symlink to target.
func linkIn(dir *os.Root, name, target string) error {
	tmp := ".link-" + rand.Text()
	if err := dir.Symlink(target, tmp); err != nil {
		return fmt.Errorf("symlink: %w", err)
	}

	if err := dir.Rename(tmp, name); err != nil {
		_ = dir.Remove(tmp)

		return fmt.Errorf("symlink: %w", err)
	}

	return nil
}

// gitlinkDir makes name of dir a directory, as checkout leaves a gitlink, replacing a file there.
func gitlinkDir(dir *os.Root, name string) error {
	if fi, lerr := dir.Lstat(name); lerr == nil && !fi.IsDir() {
		if err := dir.Remove(name); err != nil {
			return fmt.Errorf("remove: %w", err)
		}
	}

	if err := dir.Mkdir(name, modeDir); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("mkdir: %w", err)
	}

	return nil
}

// RestoreMain checks every path, then gives each protected file main's content in the worktree and the index.
func RestoreMain(ctx context.Context, g *gate.Config, lane string, paths []string) ([]string, error) {
	var (
		entries []importEntry
		lines   []string
	)

	for _, p := range paths {
		e, err := mainRestorable(ctx, g, lane, p)
		if err != nil {
			return nil, err
		}

		if !slices.Contains(entries, e) {
			entries = append(entries, e)
			lines = append(lines, "restored "+e.path)
		}
	}

	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: name the files to restore", ErrUsage)
	}

	root, err := openRealRoot(lane)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }()

	if err := restoreMainChecked(ctx, root, lane, entries); err != nil {
		return nil, err
	}

	return lines, nil
}

// restoreMainChecked reads main's raw blobs and checks their parents before any change, then gives the index main's
// entries and writes the blobs below root.
func restoreMainChecked(ctx context.Context, root *os.Root, lane string, entries []importEntry) error {
	data := make([][]byte, len(entries))
	rels := make([]string, len(entries))
	tree := make([]treeEntry, len(entries))

	for i, e := range entries {
		blob, err := gitRaw(ctx, lane, "cat-file", "blob", e.oid)
		if err != nil {
			return fmt.Errorf("worktree restore: %w", err)
		}

		if err := checkParents(root, e.path, nil); err != nil {
			return err
		}

		data[i] = blob

		rels[i], tree[i] = e.path, treeEntry{path: e.path, mode: gitModeFile, oid: e.oid}
		if e.exec {
			tree[i].mode = gitModeExec
		}
	}

	if err := setIndex(ctx, lane, rels, tree, nil); err != nil {
		return err
	}

	for i, e := range entries {
		if err := writeIn(root, e.path, data[i], e.exec); err != nil {
			return fmt.Errorf("worktree restore: %w", err)
		}
	}

	return nil
}

// mainRestorable checks that p is a protected file of the lane and a regular file in main, and returns main's entry.
func mainRestorable(ctx context.Context, g *gate.Config, lane, p string) (importEntry, error) {
	var none importEntry

	rel, err := laneTarget(lane, p)
	if err != nil {
		return none, err
	}

	if !g.ProtectedPath(rel) && !gate.LaneProtected(rel) {
		return none, fmt.Errorf("%w: %s is not protected: --main takes only protected files", ErrUsage, rel)
	}

	out, err := proc.Git(ctx, lane, "ls-tree", "-r", "-z", "refs/heads/main", argsEnd, ":(literal)"+rel)
	if err != nil {
		return none, fmt.Errorf("worktree restore: %w", err)
	}

	meta, name, _ := strings.Cut(strings.TrimRight(out, "\x00"), "\t")
	f := strings.Fields(meta)

	if name != rel || len(f) != 3 {
		return none, fmt.Errorf("%w: %s is not a file in main", ErrUsage, rel)
	}

	if f[0] != "100644" && f[0] != "100755" {
		return none, fmt.Errorf("%w: %s is mode %s in main, only regular files are restored", ErrUsage, rel, f[0])
	}

	return importEntry{path: rel, oid: f[2], exec: f[0] == "100755"}, checkMoveParents(lane, filepath.Join(lane, filepath.FromSlash(rel)))
}

// restorable checks every path and returns the distinct lane-relative files, in order, and which of them HEAD holds.
func restorable(ctx context.Context, lane string, paths []string, held func(rel string) bool,
	refusal string,
) (rels []string, inHead map[string]bool, err error) {
	inHead = map[string]bool{}

	for _, p := range paths {
		rel, err := laneTarget(lane, p)
		if err != nil {
			return nil, nil, err
		}

		if held(rel) {
			return nil, nil, fmt.Errorf("%w: %s is protected: %s", ErrUsage, rel, refusal)
		}

		if slices.Contains(rels, rel) {
			continue
		}

		if inHead[rel], err = restorableFile(ctx, lane, rel); err != nil {
			return nil, nil, err
		}

		rels = append(rels, rel)
	}

	if len(rels) == 0 {
		return nil, nil, fmt.Errorf("%w: name the files to restore", ErrUsage)
	}

	return rels, inHead, nil
}

// restorableFile refuses rel unless HEAD or the index holds that file and neither holds files below it, and says whether HEAD does.
func restorableFile(ctx context.Context, lane, rel string) (inHead bool, err error) {
	inHead, belowHead, err := gitListed(ctx, lane, rel, "ls-tree", "-r", "-z", "--name-only", "HEAD")
	if err != nil {
		return false, fmt.Errorf("worktree restore: %w", err)
	}

	indexed, belowIndex, err := gitListed(ctx, lane, rel, gitLsFiles, "-z")
	if err != nil {
		return false, fmt.Errorf("worktree restore: %w", err)
	}

	if belowHead || belowIndex {
		return false, fmt.Errorf("%w: %s is a directory in HEAD or the index: name the files", ErrUsage, rel)
	}

	if !inHead && !indexed {
		return false, fmt.Errorf("%w: %s is not in HEAD or the index", ErrUsage, rel)
	}

	return inHead, nil
}

// gitListed says whether the NUL-separated git listing of rel names rel itself, and whether it names any other path.
func gitListed(ctx context.Context, lane, rel string, list ...string) (exact, below bool, err error) {
	out, err := proc.Git(ctx, lane, slices.Concat(list, []string{argsEnd, ":(literal)" + rel})...)
	if err != nil {
		return false, false, err
	}

	for name := range strings.SplitSeq(out, "\x00") {
		switch name {
		case "":
		case rel:
			exact = true
		default:
			below = true
		}
	}

	return exact, below, nil
}

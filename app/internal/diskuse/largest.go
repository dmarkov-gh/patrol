package diskuse

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The breakdown of a class: its largest entries, each with its largest children.
const (
	topEntries  = 5
	topChildren = 3
)

// Largest lists the 5 largest of the claimed entries, each followed by its 3 largest children when it is a dir, by
// size then path. A class of one claimed dir lists what lies inside it. A vanished entry is skipped.
func Largest(ctx context.Context, roots *Roots, claimed []string) ([]Entry, error) {
	level := claimed

	if len(claimed) == 1 {
		if kids, err := children(claimed[0]); err == nil && len(kids) > 0 {
			level = kids
		}
	}

	sc := &scanner{seen: map[inode]bool{}, original: roots.Original}

	top, err := sized(ctx, sc, level)
	if err != nil {
		return nil, err
	}

	var out []Entry

	for _, e := range top[:min(len(top), topEntries)] {
		out = append(out, Entry{Path: relTo(roots, e.Path), Bytes: e.Bytes})

		kids, kerr := children(e.Path)
		if kerr != nil {
			continue
		}

		sub, serr := sized(ctx, &scanner{seen: map[inode]bool{}, original: roots.Original}, kids)
		if serr != nil {
			return nil, serr
		}

		for _, k := range sub[:min(len(sub), topChildren)] {
			out = append(out, Entry{Path: relTo(roots, k.Path), Bytes: k.Bytes})
		}
	}

	return out, nil
}

// children are the full paths of a dir's entries, an error for anything but a dir.
func children(dir string) ([]string, error) {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("not a dir: %s", dir)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}

	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, filepath.Join(dir, e.Name()))
	}

	return out, nil
}

// sized measures each path's tree with sc, largest first; a vanished path is left out.
func sized(ctx context.Context, sc *scanner, paths []string) ([]Entry, error) {
	var out []Entry

	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			continue
		}

		b, _, err := sc.tree(ctx, p)
		if err != nil {
			return nil, err
		}

		out = append(out, Entry{Path: p, Bytes: b})
	}

	slices.SortFunc(out, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), strings.Compare(a.Path, b.Path))
	})

	return out, nil
}

// relTo is p relative to the root dir that holds it; a checkout keeps its base name.
func relTo(roots *Roots, p string) string {
	for _, dirs := range rootDirs(roots) {
		for _, d := range dirs {
			rel, err := filepath.Rel(d, p)
			if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
				continue
			}

			if slices.Contains(roots.Checkouts, d) {
				rel = filepath.Join(filepath.Base(d), rel)
			}

			return filepath.ToSlash(rel)
		}
	}

	return filepath.ToSlash(p)
}

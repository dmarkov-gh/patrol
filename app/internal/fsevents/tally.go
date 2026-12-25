// Package fsevents counts macOS file events by directory tree, through a CoreServices FSEvents stream needing no root.
package fsevents

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Event flags Tally counts as lost: the stream coalesced or dropped events under the path.
const (
	FlagMustScanSubDirs uint32 = 0x1
	FlagUserDropped     uint32 = 0x2
	FlagKernelDropped   uint32 = 0x4
)

const (
	restShown  = 10
	restDepth  = 5
	dataVolume = "/System/Volumes/Data"
	testPrefix = "Test"
)

// Tree is a named set of directories whose events count together.
type Tree struct {
	Name string
	Dirs []string
	// Split also counts the tree's events by the first path element below its directory, trailing digits cut.
	Split bool
}

// Count is the events of a tree or directory.
type Count struct {
	Name   string
	Events int64
}

// Counts is a Tally's snapshot: Trees in NewTally's order, RestDirs and SplitDirs busiest first,
// SplitDirs led by the sum of its Test* entries.
type Counts struct {
	Total, Rest                                 int64
	Trees, RestDirs, SplitDirs                  []Count
	MustScanSubDirs, UserDropped, KernelDropped int64
}

// Tally classifies event paths into trees; safe for concurrent use.
type Tally struct {
	roots []root
	mu    sync.Mutex
	c     Counts
	rest  map[string]int64
	split map[string]int64
}

type root struct {
	dir   string
	tree  int
	split bool
}

// NewTally tallies events into trees, each path into the tree of its longest matching directory.
func NewTally(trees []Tree) *Tally {
	t := &Tally{rest: map[string]int64{}, split: map[string]int64{}}

	for i, tr := range trees {
		t.c.Trees = append(t.c.Trees, Count{Name: tr.Name})

		for _, d := range tr.Dirs {
			t.roots = append(t.roots, root{dir: canon(d), tree: i, split: tr.Split})

			if r, err := filepath.EvalSymlinks(d); err == nil && canon(r) != canon(d) {
				t.roots = append(t.roots, root{dir: canon(r), tree: i, split: tr.Split})
			}
		}
	}

	slices.SortStableFunc(t.roots, func(a, b root) int { return cmp.Compare(len(b.dir), len(a.dir)) })

	return t
}

// Add counts one event.
func (t *Tally) Add(path string, flags uint32) {
	p := canon(path)
	tree, entry := t.treeOf(p)

	t.mu.Lock()
	defer t.mu.Unlock()

	t.c.Total++

	if flags&FlagMustScanSubDirs != 0 {
		t.c.MustScanSubDirs++
	}

	if flags&FlagUserDropped != 0 {
		t.c.UserDropped++
	}

	if flags&FlagKernelDropped != 0 {
		t.c.KernelDropped++
	}

	if tree >= 0 {
		t.c.Trees[tree].Events++

		if entry != "" {
			t.split[entry]++
		}

		return
	}

	t.c.Rest++
	t.rest[restDir(p)]++
}

// Counts returns the counts so far.
func (t *Tally) Counts() Counts {
	t.mu.Lock()
	defer t.mu.Unlock()

	c := t.c
	c.Trees = slices.Clone(t.c.Trees)
	c.RestDirs = busiest(t.rest)
	c.SplitDirs = busiest(t.split)

	tests := Count{Name: testPrefix + "*"}

	for name, n := range t.split {
		if strings.HasPrefix(name, testPrefix) {
			tests.Events += n
		}
	}

	if tests.Events > 0 {
		c.SplitDirs = slices.Insert(c.SplitDirs, 0, tests)
	}

	return c
}

// busiest is the restShown largest counts of m.
func busiest(m map[string]int64) []Count {
	list := make([]Count, 0, len(m))

	for name, n := range m {
		list = append(list, Count{Name: name, Events: n})
	}

	slices.SortFunc(list, func(a, b Count) int {
		return cmp.Or(cmp.Compare(b.Events, a.Events), cmp.Compare(a.Name, b.Name))
	})

	return list[:min(len(list), restShown)]
}

// treeOf is p's tree, -1 for none, and in a split tree p's entry below the matched directory.
func (t *Tally) treeOf(p string) (tree int, entry string) {
	for _, r := range t.roots {
		if p != r.dir && r.dir != "/" && !strings.HasPrefix(p, r.dir+"/") {
			continue
		}

		if r.split && p != r.dir {
			entry = entryName(strings.TrimPrefix(p[len(r.dir):], "/"))
		}

		return r.tree, entry
	}

	return -1, ""
}

// entryName is rel's first element without its trailing digits, unless it is all digits.
func entryName(rel string) string {
	name, _, _ := strings.Cut(rel, "/")

	return cmp.Or(strings.TrimRight(name, "0123456789"), name)
}

// canon is p cleaned and without the data volume's firmlink prefix.
func canon(p string) string {
	p = filepath.Clean(p)

	if rest, ok := strings.CutPrefix(p, dataVolume); ok && (rest == "" || rest[0] == '/') {
		p = "/" + strings.TrimPrefix(rest, "/")
	}

	return p
}

// restDir is p's parent cut to its first restDepth components.
func restDir(p string) string {
	parts := strings.Split(strings.Trim(filepath.Dir(p), "/"), "/")

	return "/" + strings.Join(parts[:min(len(parts), restDepth)], "/")
}

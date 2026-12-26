package errors

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/sdk/proc"
)

const (
	// emptyTree is git's id of a tree without files.
	emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	uiRoot    = "ui/src/features"
	// changeWindow is how far back the changes of a never checked file count.
	changeWindow = 90 * 24 * time.Hour
	// huntPackages are the most packages one hunt reads.
	huntPackages = 2
)

// huntArgs is the git call args over the hunted roots alone.
func huntArgs(args ...string) []string {
	return append(args, "--", "app/internal", "app/features", uiRoot)
}

type (
	source struct {
		path  string
		lines int
	}

	// sourceTree is the source files of the hunted packages at the commit head.
	sourceTree struct {
		head     string
		packages map[string][]source
	}

	// reading is how far the counted hunts read a file: checked is the last whole read's time, next the line a part read stopped before.
	reading struct {
		checked int64
		next    int
	}

	// candidate is a package with the files its next hunt reads, in order.
	candidate struct {
		name  string
		files []source
		fresh bool // it has a never checked file
		score int64
	}
)

// sources are the sources of the checkout's HEAD, listed once per commit.
func (e *Errors) sources(ctx context.Context) (*sourceTree, error) {
	head, err := proc.Git(ctx, e.cfg.Root, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("head: %w", err)
	}

	head = strings.TrimSpace(head)

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.tree != nil && e.tree.head == head {
		return e.tree, nil
	}

	out, err := proc.Git(ctx, e.cfg.Root, huntArgs("diff", "--numstat", "--no-renames", emptyTree, head)...)
	if err != nil {
		return nil, fmt.Errorf("sources: %w", err)
	}

	e.tree = parseSources(head, out)

	return e.tree, nil
}

// parseSources reads the added lines and paths of `git diff --numstat`.
func parseSources(head, numstat string) *sourceTree {
	t := &sourceTree{head: head, packages: map[string][]source{}}

	for line := range strings.Lines(numstat) {
		added, rest, _ := strings.Cut(strings.TrimSpace(line), "\t")
		_, file, _ := strings.Cut(rest, "\t")

		lines, err := strconv.Atoi(added)
		if err != nil || lines == 0 || !isSource(file) {
			continue
		}

		pkg := packageOf(file)
		t.packages[pkg] = append(t.packages[pkg], source{path: file, lines: lines})
	}

	return t
}

func (t *sourceTree) names() []string { return slices.Sorted(maps.Keys(t.packages)) }

// isSource says file is hand-written code: no test, test data or generated file.
func isSource(file string) bool {
	base := path.Base(file)

	if !slices.Contains([]string{".go", ".ts", ".tsx", ".js"}, path.Ext(file)) || strings.HasPrefix(base, "zz_") {
		return false
	}

	return !strings.HasSuffix(base, "_test.go") && !strings.Contains(base, ".test.") && !strings.Contains(file, "/testdata/")
}

// packageOf is the folder of a Go file and the feature's folder of a UI file.
func packageOf(file string) string {
	if rest, ok := strings.CutPrefix(file, uiRoot+"/"); ok {
		if name, _, sub := strings.Cut(rest, "/"); sub {
			return uiRoot + "/" + name
		}
	}

	return path.Dir(file)
}

// changes are the commit times of each source file since the time given.
func (t *sourceTree) changes(ctx context.Context, root string, since time.Time) (map[string][]int64, error) {
	out, err := proc.Git(ctx, root, huntArgs("log", "--format=@%ct", "--name-only", "--no-renames",
		"--since="+since.UTC().Format(time.RFC3339), t.head)...)
	if err != nil {
		return nil, fmt.Errorf("changes: %w", err)
	}

	changes := map[string][]int64{}

	var at int64

	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)

		if stamp, ok := strings.CutPrefix(line, "@"); ok {
			if at, err = strconv.ParseInt(stamp, 10, 64); err != nil {
				return nil, fmt.Errorf("changes: %w", err)
			}
		} else if line != "" {
			changes[line] = append(changes[line], at)
		}
	}

	return changes, nil
}

// changesSince is the start of the changes a pick counts: the window's or the first hunt's, the earlier one.
func changesSince(hunts []hunt, now time.Time) time.Time {
	since := now.Add(-changeWindow)

	if len(hunts) > 0 {
		if first := time.Unix(hunts[0].At, 0); first.Before(since) {
			return first
		}
	}

	return since
}

// readingsOf are the readings of each file the counted hunts read, hunts oldest first.
func readingsOf(hunts []hunt) map[string]reading {
	out := map[string]reading{}

	for i := range hunts {
		h := &hunts[i]
		if !h.counted() {
			continue
		}

		for _, f := range h.files {
			r := out[f.path]

			if f.done {
				r = reading{checked: h.At}
			} else {
				r.next = f.first + f.lines
			}

			out[f.path] = r
		}
	}

	return out
}

// pickHunt is what the next hunt reads, at most limit lines of the first ranked package and of a second one that fits whole.
func pickHunt(t *sourceTree, hunts []hunt, changes map[string][]int64, now time.Time, limit int) []huntFile {
	read := readingsOf(hunts)
	ranked := rankPackages(t, hunts, read, changes, now)

	var out []huntFile

	taken := 0

	for i := range ranked {
		files, whole := cutPackage(&ranked[i], read, limit-linesOf(out))
		if taken > 0 && !whole {
			continue
		}

		out = append(out, files...)

		taken++

		if !whole || taken == huntPackages {
			break
		}
	}

	return out
}

// rankPackages puts packages with a never checked file first, then orders by the changes of the files to read times the
// weeks since the package's last hunt, or since the oldest check of one checked whole.
func rankPackages(
	t *sourceTree, hunts []hunt, read map[string]reading, changes map[string][]int64, now time.Time,
) []candidate {
	windowStart := now.Add(-changeWindow).Unix()
	hunted := map[string]int64{}

	for i := range hunts {
		if hunts[i].counted() {
			for _, p := range hunts[i].Packages {
				hunted[p] = hunts[i].At
			}
		}
	}

	out := make([]candidate, 0, len(t.packages))

	for _, name := range t.names() {
		c := candidate{name: name}

		for _, f := range t.packages[name] {
			if read[f.path].checked == 0 {
				c.files = append(c.files, f)
			}
		}

		last := cmp.Or(hunted[name], windowStart)

		if c.fresh = len(c.files) > 0; !c.fresh {
			c.files = slices.Clone(t.packages[name])
			last = now.Unix()

			for _, f := range c.files {
				last = min(last, read[f.path].checked)
			}
		}

		sortUnread(c.files, read)

		weeks := max(1, (now.Unix()-last)/int64(huntEvery/time.Second))
		c.score = weeks * (1 + changesOf(c.files, read, changes, windowStart))
		out = append(out, c)
	}

	slices.SortStableFunc(out, func(a, b candidate) int {
		if a.fresh != b.fresh {
			if a.fresh {
				return -1
			}

			return 1
		}

		return cmp.Compare(b.score, a.score)
	})

	return out
}

// sortUnread puts a file read in part first, then the longest unchecked, then by path.
func sortUnread(files []source, read map[string]reading) {
	slices.SortFunc(files, func(a, b source) int {
		ra, rb := read[a.path], read[b.path]

		return cmp.Or(-cmp.Compare(min(ra.next, 1), min(rb.next, 1)), cmp.Compare(ra.checked, rb.checked), strings.Compare(a.path, b.path))
	})
}

// changesOf counts the changes of files since each one's check, a never checked file's since windowStart.
func changesOf(files []source, read map[string]reading, changes map[string][]int64, windowStart int64) int64 {
	var n int64

	for _, f := range files {
		since := cmp.Or(read[f.path].checked, windowStart)

		for _, at := range changes[f.path] {
			if at > since {
				n++
			}
		}
	}

	return n
}

// cutPackage takes c's files up to room lines, a range of one longer than room; whole says nothing is left.
func cutPackage(c *candidate, read map[string]reading, room int) (out []huntFile, whole bool) {
	limit := room

	for _, f := range c.files {
		first := read[f.path].next
		if first < 1 || first > f.lines {
			first = 1
		}

		left := f.lines - first + 1

		switch {
		case left <= room:
			out = append(out, huntFile{pkg: c.name, path: f.path, first: first, lines: left, done: true})
			room -= left
		case left > limit && room > 0:
			return append(out, huntFile{pkg: c.name, path: f.path, first: first, lines: room}), false
		default:
			return out, false
		}
	}

	return out, true
}

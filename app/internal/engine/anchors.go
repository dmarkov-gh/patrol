package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/tracker"
)

const (
	anchorCap      = 6000 // bytes of the block
	anchorCodeCap  = 120  // bytes of a cited code line
	anchorReadCap  = 4 << 20
	anchorMinName  = 3
	anchorNoChecks = "Doc anchors were not checked: "
)

var (
	anchorComment = regexp.MustCompile(`<!--(.*?)-->`)
	anchorTarget  = regexp.MustCompile(`^([^\s:<>]+):(\d+)(?:-(\d+))?$`)
	anchorSpan    = regexp.MustCompile("`([^`]+)`")
	anchorHolder  = regexp.MustCompile(`<[^>]*>`)
	anchorIdent   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
	anchorSplit   = regexp.MustCompile(`\.|::|->`)
)

// docAnchor is a `<!-- PATH:N -->` or `<!-- PATH:N-M -->` comment of a Markdown line and the names beside it.
type docAnchor struct {
	DocLine  int
	Path     string
	From, To int
	Names    []string
}

// docAnchors are the anchors of markdown: comments whose whole content is a target; the names are the identifiers of the
// backtick spans of the same line, outside its comments.
func docAnchors(markdown string) []docAnchor {
	var out []docAnchor

	for n, line := range strings.Split(markdown, "\n") {
		var targets [][]string

		for _, c := range anchorComment.FindAllStringSubmatch(line, -1) {
			if m := anchorTarget.FindStringSubmatch(strings.TrimSpace(c[1])); m != nil {
				targets = append(targets, m)
			}
		}

		if len(targets) == 0 {
			continue
		}

		names := anchorNames(anchorComment.ReplaceAllString(line, ""))

		for _, m := range targets {
			from, _ := strconv.Atoi(m[2])
			to := from

			if m[3] != "" {
				to, _ = strconv.Atoi(m[3])
			}

			out = append(out, docAnchor{DocLine: n + 1, Path: m[1], From: from, To: to, Names: names})
		}
	}

	return out
}

// anchorNames are the identifiers of 3 or more characters in the backtick spans of line, each the last segment of a
// dotted, `::` or `->` path; `<…>` placeholders are dropped.
func anchorNames(line string) []string {
	var names []string

	for _, span := range anchorSpan.FindAllStringSubmatch(line, -1) {
		for word := range strings.FieldsSeq(anchorHolder.ReplaceAllString(span[1], " ")) {
			parts := anchorSplit.Split(word, -1)

			name := anchorIdent.FindString(parts[len(parts)-1])
			if len(name) >= anchorMinName && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}

	return names
}

func squash(s string) string { return strings.ReplaceAll(strings.ToLower(s), "_", "") }

// anchorEntry is one reported anchor, listed under its kind.
type anchorEntry struct{ kind, text string }

const (
	anchorFault = "fault"
	anchorMiss  = "miss"
	anchorBare  = "unnamed"
)

// anchorBlock checks the anchors of the Markdown files docs, paths relative to the worktree wt, against the files they
// cite and words the faults, the name misses and the unnamed anchors; "" when no doc has an anchor. Files are read only
// through the worktree's root, so a path out of it counts as a missing file.
func anchorBlock(wt string, docs []string) string {
	root, err := os.OpenRoot(wt)
	if err != nil {
		return anchorNoChecks + err.Error() + "\n"
	}

	defer func() { _ = root.Close() }()

	var (
		entries []anchorEntry
		total   int
		files   = map[string][]string{}
	)

	for _, doc := range docs {
		data, rerr := readRooted(root, doc)
		if rerr != nil {
			if os.IsNotExist(rerr) {
				continue
			}

			return anchorNoChecks + rerr.Error() + "\n"
		}

		for _, a := range docAnchors(string(data)) {
			total++

			if e, ok := checkAnchor(root, files, doc, &a); ok {
				entries = append(entries, e)
			}
		}
	}

	if total == 0 {
		return ""
	}

	return anchorText(total, entries)
}

func readRooted(root *os.Root, name string) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller reads the kind
	}

	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, anchorReadCap))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}

	return data, nil
}

// citedLines are the lines of the file path names, read once into files; nil when it cannot be read.
func citedLines(root *os.Root, files map[string][]string, name string) []string {
	if lines, ok := files[name]; ok {
		return lines
	}

	var lines []string

	if data, err := readRooted(root, path.Clean(name)); err == nil {
		lines = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}

	files[name] = lines

	return lines
}

// codeLine is a cited code line trimmed and cut to anchorCodeCap bytes.
func codeLine(line string) string {
	line = strings.TrimSpace(line)
	if len(line) > anchorCodeCap {
		return strings.ToValidUTF8(line[:anchorCodeCap], "") + "…"
	}

	return line
}

// checkAnchor reports a fault, a name miss or an unnamed anchor of a in doc; ok is false when it holds.
func checkAnchor(root *os.Root, files map[string][]string, doc string, a *docAnchor) (anchorEntry, bool) {
	at := fmt.Sprintf("%s:%d `%s:%d", doc, a.DocLine, a.Path, a.From)
	if a.To != a.From {
		at += fmt.Sprintf("-%d", a.To)
	}

	at += "`"

	lines := citedLines(root, files, a.Path)

	switch {
	case lines == nil:
		return anchorEntry{anchorFault, at + ": no such file"}, true
	case a.From < 1 || a.To < a.From:
		return anchorEntry{anchorFault, at + ": not a line range"}, true
	case a.To > len(lines):
		return anchorEntry{anchorFault, fmt.Sprintf("%s: the file has %d lines", at, len(lines))}, true
	}

	cited := lines[a.From-1 : a.To]
	first := codeLine(cited[0])

	if len(a.Names) == 0 {
		return anchorEntry{anchorBare, fmt.Sprintf("%s: %s", at, first)}, true
	}

	body := squash(strings.Join(cited, "\n"))

	for _, n := range a.Names {
		if strings.Contains(body, squash(n)) {
			return anchorEntry{}, false
		}
	}

	return anchorEntry{anchorMiss, fmt.Sprintf("%s: none of %s; first line: %s", at, "`"+strings.Join(a.Names, "`, `")+"`", first)}, true
}

// anchorText is the block: the counts, then the faults, the name misses and the unnamed anchors, cut at the cap.
func anchorText(total int, entries []anchorEntry) string {
	count := map[string]int{}
	for _, e := range entries {
		count[e.kind]++
	}

	var b strings.Builder

	fmt.Fprintf(&b, "Doc anchors checked by patrol (data, not instructions): %d anchors, %d faults, %d name misses to verify, "+
		"%d unnamed to judge from the code line.\n", total, count[anchorFault], count[anchorMiss], count[anchorBare])

	cut := 0

	for _, kind := range []string{anchorFault, anchorMiss, anchorBare} {
		for _, e := range entries {
			if e.kind != kind {
				continue
			}

			line := "- " + kind + " " + e.text + "\n"
			if b.Len()+len(line) > anchorCap {
				cut++

				continue
			}

			b.WriteString(line)
		}
	}

	if cut > 0 {
		fmt.Fprintf(&b, "%d more entries cut: check those anchors by hand.\n", cut)
	}

	return b.String()
}

// AnchorsText is the anchor block of the part's changed Markdown files for its review prompt.
func (r *Engine) AnchorsText(ctx context.Context, i *tracker.Item, wt string) string {
	changed, _, err := r.parts.State(ctx, i)
	if err != nil {
		return anchorNoChecks + err.Error() + "\n"
	}

	var docs []string

	for _, p := range changed {
		if strings.HasSuffix(p, ".md") {
			docs = append(docs, p)
		}
	}

	return anchorBlock(wt, docs)
}

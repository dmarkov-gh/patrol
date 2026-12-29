package checks

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proc"
)

// skipCalls are the calls that skip a test or a benchmark.
func skipCalls() []string {
	return []string{"t.Skip(", "t.Skipf(", "t.SkipNow(", "b.Skip(", "b.Skipf(", "b.SkipNow("}
}

// TestLossLine tells the reviewer which Go test names the change removed from the packages whose test files it touched
// and which t.Skip it added, or that there are none; "" when no Go test file changed.
func (r *Checks) TestLossLine(ctx context.Context, wt string) string {
	base, err := r.host.LaneBase(ctx, wt)
	if err != nil {
		return ""
	}

	files, err := changedGoTests(ctx, wt, base)
	if err != nil || len(files) == 0 {
		return ""
	}

	var gone, skips []string

	for _, dir := range uniqueDirs(files) {
		was, werr := baseTestNames(ctx, wt, base, dir)
		if werr != nil {
			return ""
		}

		now := nowTestNames(wt, dir)

		for name := range was {
			if _, ok := now[name]; !ok {
				gone = append(gone, dir+": "+name)
			}
		}
	}

	for _, f := range files {
		skips = append(skips, addedSkips(ctx, wt, base, f)...)
	}

	slices.Sort(gone)

	return lossText(gone, skips)
}

// changedGoTests are the sorted _test.go files under app/ the worktree changed against base, untracked ones included.
func changedGoTests(ctx context.Context, wt, base string) ([]string, error) {
	files, err := changedPaths(ctx, wt, base)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(files, func(f string) bool {
		return !strings.HasPrefix(f, "app/") || !strings.HasSuffix(f, "_test.go")
	}), nil
}

// changedPaths are the sorted files the worktree changed against base, untracked ones included.
func changedPaths(ctx context.Context, wt, base string) ([]string, error) {
	changed, err := proc.GitRaw(ctx, wt, "diff", "--name-only", "-z", "--no-renames", base)
	if err != nil {
		return nil, fmt.Errorf("changed files: %w", err)
	}

	others, err := proc.GitRaw(ctx, wt, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("untracked files: %w", err)
	}

	var files []string

	for f := range strings.SplitSeq(changed+others, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}

	slices.Sort(files)

	return slices.Compact(files), nil
}

// lossText words the gone test names and the new skips, or that there are none.
func lossText(gone, skips []string) string {
	if len(gone) == 0 && len(skips) == 0 {
		return "No Go test name is gone from the packages whose test files changed, and no t.Skip is new.\n"
	}

	var b strings.Builder

	if len(gone) > 0 {
		fmt.Fprintf(&b, "Go tests gone from the packages whose test files changed (one moved to another file is not listed):\n- %s\n",
			strings.Join(gone, "\n- "))
	}

	if len(skips) > 0 {
		fmt.Fprintf(&b, "New t.Skip in the change:\n- %s\n", strings.Join(skips, "\n- "))
	}

	return b.String()
}

func uniqueDirs(files []string) []string {
	var dirs []string

	for _, f := range files {
		if d := path.Dir(f); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}

	return dirs
}

// testNames are the top-level Test functions of a Go test file's source, each with its own source.
func testNames(name string, src []byte) map[string]string {
	out := map[string]string{}
	fset := token.NewFileSet()

	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return out
	}

	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") && fn.Name.Name != "TestMain" {
			out[fn.Name.Name] = string(src[fset.Position(fn.Pos()).Offset:fset.Position(fn.End()).Offset])
		}
	}

	return out
}

// baseTestNames are the test names of every _test.go file of dir at base.
func baseTestNames(ctx context.Context, wt, base, dir string) (map[string]string, error) {
	list, err := proc.GitRaw(ctx, wt, "ls-tree", "--name-only", "-z", base, dir+"/")
	if err != nil {
		return nil, fmt.Errorf("base tests: %w", err)
	}

	out := map[string]string{}

	for f := range strings.SplitSeq(list, "\x00") {
		if !strings.HasSuffix(f, "_test.go") {
			continue
		}

		src, gerr := proc.GitRaw(ctx, wt, "show", base+":"+f)
		if gerr != nil {
			return nil, fmt.Errorf("base %s: %w", f, gerr)
		}

		maps.Copy(out, testNames(f, []byte(src)))
	}

	return out, nil
}

// nowTestNames are the test names of every _test.go file of dir in the worktree.
func nowTestNames(wt, dir string) map[string]string {
	out := map[string]string{}

	entries, err := os.ReadDir(filepath.Join(wt, dir))
	if err != nil {
		return out
	}

	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}

		if src, rerr := os.ReadFile(filepath.Join(wt, dir, e.Name())); rerr == nil {
			maps.Copy(out, testNames(e.Name(), src))
		}
	}

	return out
}

// addedSkips are the lines of file that call t.Skip and are new against base, as `file:line: text`.
func addedSkips(ctx context.Context, wt, base, file string) []string {
	data, err := os.ReadFile(filepath.Join(wt, file))
	if err != nil {
		return nil
	}

	old, _ := proc.GitRaw(ctx, wt, "show", base+":"+file)
	was := map[string]int{}

	for l := range strings.Lines(old) {
		was[strings.TrimSpace(l)]++
	}

	var out []string

	for n, l := range strings.Split(string(data), "\n") {
		text := strings.TrimSpace(l)

		if !slices.ContainsFunc(skipCalls(), func(c string) bool { return strings.Contains(text, c) }) {
			continue
		}

		if was[text] > 0 {
			was[text]--

			continue
		}

		out = append(out, fmt.Sprintf("%s:%d: %s", file, n+1, text))
	}

	return out
}

// Package touched finds the Go tests a worktree adds or changes against its merge-base with main.
package touched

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

// Pkg is a package dir under app/, as ./internal/x, and its new or changed Test functions, sorted.
type Pkg struct {
	Pkg   string
	Tests []string
}

// Tests lists, per package dir under app/, the Test functions new or unlike the same-named one anywhere in the package
// at base, the merge-base with main; committed, staged, unstaged and untracked test files are all read.
func Tests(ctx context.Context, lane, base string) ([]Pkg, error) {
	changed, err := proc.Git(ctx, lane, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=ACMRT", base, "--", "app")
	if err != nil {
		return nil, err
	}

	untracked, err := proc.Git(ctx, lane, "ls-files", "-z", "--others", "--exclude-standard", "--", "app")
	if err != nil {
		return nil, err
	}

	byDir := testFilesByDir(changed + "\x00" + untracked)

	var out []Pkg

	for _, dir := range slices.Sorted(maps.Keys(byDir)) {
		names, derr := touchedInDir(ctx, lane, base, dir, byDir[dir])
		if derr != nil {
			return nil, derr
		}

		if len(names) > 0 {
			out = append(out, Pkg{Pkg: "./" + strings.TrimPrefix(dir, "app/"), Tests: names})
		}
	}

	return out, nil
}

// testFilesByDir groups the _test.go files of a NUL-separated list, testdata left out, by their dir.
func testFilesByDir(list string) map[string][]string {
	byDir := map[string][]string{}

	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == 0 }) {
		if strings.HasSuffix(f, "_test.go") && !slices.Contains(strings.Split(f, "/"), "testdata") {
			if d := path.Dir(f); !slices.Contains(byDir[d], f) {
				byDir[d] = append(byDir[d], f)
			}
		}
	}

	return byDir
}

// touchedInDir is the new or changed Test functions of the changed files of one package dir, sorted.
func touchedInDir(ctx context.Context, lane, base, dir string, files []string) ([]string, error) {
	was, err := baseTests(ctx, lane, base, dir)
	if err != nil {
		return nil, err
	}

	var names []string

	for _, f := range files {
		full := filepath.Join(lane, filepath.FromSlash(f))

		if fi, serr := os.Lstat(full); serr != nil || !fi.Mode().IsRegular() {
			continue
		}

		src, rerr := os.ReadFile(full)
		if rerr != nil {
			return nil, fmt.Errorf("tests touched: %w", rerr)
		}

		funcs, perr := testFuncs(f, src)
		if perr != nil {
			return nil, perr
		}

		for name, text := range funcs {
			if old, ok := was[name]; !ok || old != text {
				names = append(names, name)
			}
		}
	}

	slices.Sort(names)

	return slices.Compact(names), nil
}

// baseTests are the Test functions of every test file of the package dir at base, by name.
func baseTests(ctx context.Context, lane, base, dir string) (map[string]string, error) {
	list, err := proc.Git(ctx, lane, "ls-tree", "--name-only", "-z", base, dir+"/")
	if err != nil {
		return nil, err
	}

	out := map[string]string{}

	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == 0 }) {
		if !strings.HasSuffix(f, "_test.go") {
			continue
		}

		src, gerr := proc.Git(ctx, lane, "show", base+":"+f)
		if gerr != nil {
			return nil, gerr
		}

		funcs, perr := testFuncs(f, []byte(src))
		if perr != nil {
			continue // a test file that did not parse at base has nothing to compare
		}

		maps.Copy(out, funcs)
	}

	return out, nil
}

// testFuncs are the top-level Test functions of src with their source, doc comment included.
func testFuncs(name string, src []byte) (map[string]string, error) {
	fset := token.NewFileSet()

	file, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("tests touched: %s does not parse: %w", name, err)
	}

	out := map[string]string{}

	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Name.Name == "TestMain" {
			continue
		}

		from := fn.Pos()
		if fn.Doc != nil {
			from = fn.Doc.Pos()
		}

		out[fn.Name.Name] = string(src[fset.Position(from).Offset:fset.Position(fn.End()).Offset])
	}

	return out, nil
}

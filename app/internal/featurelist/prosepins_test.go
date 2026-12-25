package featurelist_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

const (
	proseBaseline = "testdata/prosepins.baseline"
	proseWords    = 4
)

var proseFuncs = map[string]bool{"Contains": true, "HasPrefix": true, "HasSuffix": true}

// TestNoProsePins holds each test file's count of strings.Contains-like calls over a literal of four words or more
// at or under the baseline, which only shrinks. PATROL_UPDATE_PROSEPINS=1 rewrites it.
func TestNoProsePins(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	got := scanProsePins(t)

	if os.Getenv("PATROL_UPDATE_PROSEPINS") != "" {
		writeProseBaseline(t, got)

		return
	}

	want := readProseBaseline(t)

	for _, f := range slices.Sorted(maps.Keys(got)) {
		if got[f] > want[f] {
			t.Errorf("%s pins %d phrases, baseline %d: assert a fact (command, path, key, verdict), not a sentence", f, got[f], want[f])
		}
	}

	for _, f := range slices.Sorted(maps.Keys(want)) {
		if got[f] < want[f] {
			t.Errorf("%s pins %d phrases, baseline %d: lower it with PATROL_UPDATE_PROSEPINS=1", f, got[f], want[f])
		}
	}
}

func scanProsePins(t *testing.T) map[string]int {
	t.Helper()

	root := repotest.Path("app")
	got := map[string]int{}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			return nil
		}

		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}

		file, perr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if perr != nil {
			return fmt.Errorf("parse %s: %w", path, perr)
		}

		if n := prosePins(file); n > 0 {
			rel, _ := filepath.Rel(root, path)
			got[rel] = n
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return got
}

func writeProseBaseline(t *testing.T, got map[string]int) {
	t.Helper()

	var b strings.Builder

	for _, f := range slices.Sorted(maps.Keys(got)) {
		fmt.Fprintf(&b, "%s %d\n", f, got[f])
	}

	if err := os.WriteFile(proseBaseline, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readProseBaseline(t *testing.T) map[string]int {
	t.Helper()

	data, err := os.ReadFile(proseBaseline)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]int{}

	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		f, n, ok := strings.Cut(line, " ")
		if v, cerr := strconv.Atoi(n); ok && cerr == nil {
			want[f] = v
		}
	}

	return want
}

// prosePins counts the proseFuncs calls of file with a string literal of proseWords words or more.
func prosePins(file *ast.File) int {
	n := 0

	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}

		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !proseFuncs[sel.Sel.Name] {
			return true
		}

		if pkg, isID := sel.X.(*ast.Ident); isID && pkg.Name == "strings" && slices.ContainsFunc(call.Args, isProse) {
			n++
		}

		return true
	})

	return n
}

func isProse(arg ast.Expr) bool {
	lit, ok := arg.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}

	s, err := strconv.Unquote(lit.Value)

	return err == nil && len(strings.Fields(s)) >= proseWords
}

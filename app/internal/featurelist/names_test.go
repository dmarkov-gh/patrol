package featurelist_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/featurelist"
)

// declaredNames are the command and job names the feature modules declare.
func declaredNames() map[string]bool {
	out := map[string]bool{}

	mods := featurelist.Declarations()
	for k := range mods {
		m := &mods[k]
		for i := range m.Jobs {
			out[m.Jobs[i].ID] = true
		}

		for i := range m.Commands {
			out[m.Commands[i].Name] = true
		}
	}

	return out
}

func TestDashboardNamesHoldNoFeatureNames(t *testing.T) {
	t.Parallel()

	held := stringsIn(t, "../dashboard/names.go")
	declared := declaredNames()

	for _, name := range slices.Sorted(maps.Keys(held)) {
		if declared[name] {
			t.Errorf("dashboard/names.go holds %q, a name a feature declares: the feature owns it", name)
		}
	}
}

// TestDispatchNamesAreReadByTheCore holds the dispatch package to the names a core file dispatches on: a name no
// non-test core file reads belongs to its feature.
func TestDispatchNamesAreReadByTheCore(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()

	f, err := parser.ParseFile(fset, "../dispatch/names.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	var idents []string

	ast.Inspect(f, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok {
			for _, id := range spec.Names {
				idents = append(idents, id.Name)
			}
		}

		return true
	})

	var core strings.Builder

	root := os.DirFS("..")

	err = fs.WalkDir(root, ".", func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasPrefix(path, "dispatch/") {
			return nil
		}

		src, rerr := fs.ReadFile(root, path)
		core.Write(src)

		return rerr
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range idents {
		if !strings.Contains(core.String(), "dispatch."+id) {
			t.Errorf("dispatch.%s is read by no core file: move it to its feature", id)
		}
	}
}

// stringsIn is the string literals a file's constants hold.
func stringsIn(t *testing.T, path string) map[string]bool {
	t.Helper()

	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]bool{}

	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}

		for _, v := range spec.Values {
			if lit, ok := v.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil {
					out[s] = true
				}
			}
		}

		return true
	})

	return out
}

package featurelist_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

// goroutineAllowlist holds, relative to app/, the dirs, files and `file:owner` keys whose goroutines or goroutine
// groups outlive no caller of the loop process; it only shrinks.
var goroutineAllowlist = map[string]string{
	"internal/cli/":                                "CLI processes only",
	"internal/preview/steward.go":                  "the detached preview process only",
	"internal/preview/previewlock.go:awaitURL":     "cmd.Wait of a child the caller waits on",
	"internal/preview/previewlock.go:runBeside":    "cmd.Wait of a child the caller waits on",
	"internal/proc/held.go:EndHeld":                "the waiter of a bounded select",
	"internal/engine/hold.go:StopChecks":           "the waiter of a bounded select",
	"internal/issueflow/checks/checks.go:checkAll": "joined before return",
	"internal/awake/awake.go:hold":                 "cmd.Wait of a hold that is released or ends by itself",
	"internal/cmux/scene.go:watchHeap":             "joined by the stop it returns",
	"internal/proc/held.go:heldRegistry.wg":        "counts commands run in their callers' goroutines",
	"internal/engine/hold.go:checkStop.wg":         "counts commands run in their callers' goroutines",
}

const superviseDir = "internal/supervise/"

var goroutineRoots = []string{"internal", "features", "sdk", "cmd"}

// groupTypes are the goroutine groups a struct field may not hold outside the supervisor.
var groupTypes = map[string]bool{"sync.WaitGroup": true, "errgroup.Group": true}

// goroutineFaults keys each `go` statement of f by its function and each goroutine group field by its owner.
func goroutineFaults(rel string, f *ast.File) []string {
	var (
		faults []string
		owners []string
	)

	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			owners = owners[:len(owners)-1]

			return true
		}

		owners = append(owners, ownerName(n))
		owner := innermost(owners)

		switch n := n.(type) {
		case *ast.GoStmt:
			faults = append(faults, rel+":"+owner)
		case *ast.StructType:
			for _, field := range groupFields(n) {
				faults = append(faults, rel+":"+owner+"."+field)
			}
		}

		return true
	})

	return faults
}

// ownerName is the name a function, type or variable gives what it holds, "" for any other node.
func ownerName(n ast.Node) string {
	switch n := n.(type) {
	case *ast.FuncDecl:
		return n.Name.Name
	case *ast.TypeSpec:
		return n.Name.Name
	case *ast.ValueSpec:
		return n.Names[0].Name
	}

	return ""
}

func innermost(owners []string) string {
	for _, o := range slices.Backward(owners) {
		if o != "" {
			return o
		}
	}

	return ""
}

// groupFields names the fields of s that hold a goroutine group.
func groupFields(s *ast.StructType) []string {
	var names []string

	for _, field := range s.Fields.List {
		if groupTypes[typeName(field.Type)] {
			for _, name := range field.Names {
				names = append(names, name.Name)
			}
		}
	}

	return names
}

// typeName is `pkg.Name` of a selector type or a pointer to one.
func typeName(e ast.Expr) string {
	if star, ok := e.(*ast.StarExpr); ok {
		e = star.X
	}

	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}

	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}

	return pkg.Name + "." + sel.Sel.Name
}

// allowedBy is the allowlist entry that covers key, "" for none.
func allowedBy(key string) string {
	file, _, _ := strings.Cut(key, ":")

	for entry := range goroutineAllowlist {
		if entry == key || entry == file || strings.HasSuffix(entry, "/") && strings.HasPrefix(file, entry) {
			return entry
		}
	}

	return ""
}

// goroutineHits lists the faults of every non-test Go file under goroutineRoots outside the supervisor.
func goroutineHits() ([]string, error) {
	fset := token.NewFileSet()

	var hits []string

	for _, root := range goroutineRoots {
		err := filepath.WalkDir(filepath.Join(appDir, root), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}

			rel, _ := filepath.Rel(appDir, path)
			rel = filepath.ToSlash(rel)

			if d.IsDir() {
				return skipDir(rel, d)
			}

			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}

			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}

			hits = append(hits, goroutineFaults(rel, f)...)

			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	return hits, nil
}

// skipDir is SkipDir for the dir d at rel when the guard skips it, else nil.
func skipDir(rel string, d fs.DirEntry) error {
	if d.Name() == "testdata" || d.Name() == "node_modules" || rel+"/" == superviseDir {
		return filepath.SkipDir
	}

	return nil
}

func TestGoroutinesSupervised(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	for _, c := range []struct {
		name, src string
		want      []string
	}{
		{"go statement", `func f() { go g() }`, []string{"x.go:f"}},
		{"go in a method's closure", `func (r *R) f() { h(func() { go g() }) }`, []string{"x.go:f"}},
		{"group field", `type T struct { wg sync.WaitGroup; g *errgroup.Group }`, []string{"x.go:T.wg", "x.go:T.g"}},
		{"anonymous struct var", `var held struct { wg *sync.WaitGroup }`, []string{"x.go:held.wg"}},
		{"local group", `func f() { var wg sync.WaitGroup; wg.Go(g); wg.Wait() }`, nil},
		{"supervisor", `func f(n *supervise.Node) { n.Go("x", supervise.Drain, g) }`, nil},
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", "package fixture\n"+c.src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}

		if got := goroutineFaults("x.go", f); !slices.Equal(got, c.want) {
			t.Errorf("%s: goroutineFaults = %q, want %q", c.name, got, c.want)
		}
	}

	const hint = "start it through a supervise.Node, or join it before its function returns"

	hits, err := goroutineHits()
	if err != nil {
		t.Fatal(err)
	}

	used := map[string]bool{}

	for _, key := range hits {
		entry := allowedBy(key)
		if entry == "" {
			t.Errorf("%s starts or holds a goroutine outside the supervisor; %s", key, hint)
		}

		used[entry] = true
	}

	for entry := range goroutineAllowlist {
		if !used[entry] {
			t.Errorf("%s is in goroutineAllowlist but starts no goroutine or is gone; remove it from the list", entry)
		}
	}
}

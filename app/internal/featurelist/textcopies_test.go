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
)

const textcutDir = "internal/textcut"

var textHelperNames = []string{"firstLine", "oneLine", "or", "orDash", "clip", "cut", "truncate", "short"}

// textHelperAllowlist holds the `file:func` keys of helpers that differ from textcut on purpose; it only shrinks.
var textHelperAllowlist = []string{
	"internal/contract/command.go:firstLine",
	"internal/flowtest/stubs.go:or",
	"internal/paths/sync.go:firstLine",
	"internal/patrol/commands.go:oneLine",
	"internal/rollouts/repository.go:oneLine",
	"internal/web/banter_rows.go:clip",
}

func TestNoTextHelperCopies(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	found := map[string]bool{}

	err := filepath.WalkDir(appDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(appDir, path)
		rel = filepath.ToSlash(rel)

		if d.IsDir() {
			if rel == textcutDir || d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}

		f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if perr != nil {
			return perr
		}

		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && slices.Contains(textHelperNames, fn.Name.Name) {
				found[rel+":"+fn.Name.Name] = true
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for key := range found {
		if !slices.Contains(textHelperAllowlist, key) {
			t.Errorf("%s copies a text helper; use %s, sdk.FirstLine or cmp.Or", key, textcutDir)
		}
	}

	for _, key := range textHelperAllowlist {
		if !found[key] {
			t.Errorf("%s is in textHelperAllowlist but is gone; remove it from the list", key)
		}
	}
}

package sdk_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestFeaturesImportOnlySDK holds every built-in feature's code to the sdk: no import of patrol/internal.
func TestFeaturesImportOnlySDK(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "features")
	fset := token.NewFileSet()
	checked := 0

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}

		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}

		checked++

		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p == "patrol/internal" || strings.HasPrefix(p, "patrol/internal/") {
				t.Errorf("%s imports %s; a feature reaches patrol only through patrol/sdk", path, p)
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if checked == 0 {
		t.Fatal("no feature file found")
	}
}

package vetpkgs

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

// onlyVetReads reports a file the untagged darwin cgo build holds and app-lint's preview, cgo-off build lacks.
func onlyVetReads(file string, src []byte) (bool, error) {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, src, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", file, err)
	}

	cgo := slices.ContainsFunc(parsed.Imports, func(s *ast.ImportSpec) bool { return s.Path.Value == `"C"` })
	lint, vet := !cgo, true

	for _, group := range parsed.Comments {
		for _, c := range group.List {
			if c.Pos() > parsed.Package || !constraint.IsGoBuild(c.Text) {
				continue
			}

			expr, err := constraint.Parse(c.Text)
			if err != nil {
				return false, fmt.Errorf("parse %s: %w", file, err)
			}

			lint = lint && expr.Eval(func(tag string) bool { return tag == "darwin" || tag == "preview" })
			vet = expr.Eval(func(tag string) bool { return tag == "darwin" || tag == "cgo" })
		}
	}

	return vet && !lint, nil
}

func TestAppVetCoversUntaggedFiles(t *testing.T) {
	t.Parallel()

	makefile, err := os.ReadFile(repotest.Path("Makefile"))
	if err != nil {
		t.Fatal(err)
	}

	m := regexp.MustCompile(`(?m)^VET_PKGS \?= (.+)$`).FindSubmatch(makefile)
	if m == nil {
		t.Fatal("the Makefile has no VET_PKGS")
	}

	vetted := strings.Fields(string(m[1]))
	app := os.DirFS(filepath.Join("..", ".."))
	found := 0

	err = fs.WalkDir(app, ".", func(file string, d fs.DirEntry, err error) error {
		// The bundle holds no Go file, and its files outside git would bind the package's cached result to one worktree.
		if file == "internal/web/dist" {
			return fs.SkipDir
		}

		if err != nil || d.IsDir() || path.Ext(file) != ".go" {
			return err
		}

		src, err := fs.ReadFile(app, file)
		if err != nil {
			return err
		}

		only, err := onlyVetReads(file, src)
		if err != nil || !only {
			return err
		}

		found++

		if !slices.Contains(vetted, "./"+path.Dir(file)) {
			t.Errorf("only app-vet reads app/%s, but VET_PKGS %v lacks its package", file, vetted)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if found == 0 {
		t.Fatal("no file that only app-vet reads found under app/")
	}
}

package featurelist_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/repotest"
	"patrol/internal/tracker"
)

// listsFeatures says the test file src imports 10 or more feature packages or quotes four feature names.
func listsFeatures(t *testing.T, path string, src []byte) bool {
	t.Helper()

	f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}

	imported := 0

	for _, spec := range f.Imports {
		if strings.HasPrefix(spec.Path.Value, `"patrol/features/`) {
			imported++
		}
	}

	names := []string{`"work-net"`, `"roadmap"`, `"rollouts"`, `"repositories"`}

	return imported >= 10 || !slices.ContainsFunc(names, func(n string) bool { return !strings.Contains(string(src), n) })
}

// scannedTest says path is a test file to scan; this one quotes the names the scan looks for.
func scannedTest(path string) bool {
	return strings.HasSuffix(path, "_test.go") && path != "app/internal/featurelist/newfeature_test.go"
}

// handLists are the test files under app/, features left out, that list the features by hand.
func handLists(t *testing.T) []string {
	t.Helper()

	root := repotest.RootOf("app")

	var lists []string

	err := fs.WalkDir(os.DirFS(root), "app", func(path string, d fs.DirEntry, err error) error {
		if path == "app/features" {
			return fs.SkipDir
		}

		if err != nil || d.IsDir() || !scannedTest(path) {
			return err
		}

		src, err := os.ReadFile(filepath.Join(root, path))
		if err == nil && listsFeatures(t, path, src) {
			lists = append(lists, path)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return lists
}

func TestNewFeatureRulesCoverHandLists(t *testing.T) {
	t.Parallel()

	lists := handLists(t)
	if len(lists) == 0 {
		t.Fatal("the scan found no test that lists the features by hand")
	}

	for _, path := range lists {
		if !slices.Contains(tracker.NewFeatureRuleFiles(), path) {
			t.Errorf("%s lists features by hand: add its rule to featureRules", path)
		}
	}
}

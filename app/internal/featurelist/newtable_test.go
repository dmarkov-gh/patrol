package featurelist_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"patrol/internal/repotest"
	"patrol/internal/tracker"
)

// The walk of app/ opens the page's dist, so it sits in a package ui-bundle reruns anyway.
func TestNewTableRulesCoverTableWalks(t *testing.T) {
	t.Parallel()

	root := repotest.RootOf("app")
	walk := regexp.MustCompile(`FROM sqlite_master\s+WHERE type = 'table' AND name NOT`)

	var walks []string

	err := fs.WalkDir(os.DirFS(root), "app", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}

		data, err := os.ReadFile(filepath.Join(root, path))
		if walk.Match(data) {
			walks = append(walks, path)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(walks) == 0 {
		t.Fatal("the scan found no test that walks the schema tables")
	}

	for _, path := range walks {
		if !slices.Contains(tracker.NewTableTestFiles(), path) {
			t.Errorf("%s walks all schema tables: add its rule to newTableRules", path)
		}
	}
}

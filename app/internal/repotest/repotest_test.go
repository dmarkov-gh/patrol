package repotest_test

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

func TestTreeKey(t *testing.T) {
	t.Parallel()

	for first, want := range map[string]string{
		".claude":               "PATROL_TREE__claude",
		".claude/agents":        "PATROL_TREE__claude_agents",
		".claude/settings.json": "PATROL_TREE__claude",
		"ui":                    "PATROL_TREE_ui",
		"config.example.yml":    "PATROL_TREE_ROOT",
	} {
		if got := repotest.TreeKey(first); got != want {
			t.Errorf("TreeKey(%q) = %q, want %q", first, got, want)
		}
	}
}

// rootLiteral is a test reaching above app/ by a literal path, which go test's cache would not recheck.
var rootLiteral = regexp.MustCompile(`"\.\./\.\./\.\./[A-Za-z_.][^.]|"\.\.", "\.\.", "\.\."`)

func TestTestsReachTheRootThroughRepotest(t *testing.T) {
	t.Parallel()

	app, err := os.OpenRoot("../..")
	if err != nil {
		t.Fatal(err)
	}

	defer app.Close()

	err = fs.WalkDir(app.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") || strings.Contains(path, "repotest") {
			return err
		}

		data, err := fs.ReadFile(app.FS(), path)
		if err != nil {
			return err
		}

		if loc := rootLiteral.FindIndex(data); loc != nil {
			t.Errorf("%s reads above app/ by a literal path; use repotest.Path or repotest.RootOf: %s", path, data[loc[0]:loc[1]])
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

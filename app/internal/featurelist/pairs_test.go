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

// unpaired are the Go test files that read repo files and compare no two hand-edited files, or that other rule lists
// (new table, new feature) already cover; each fails alone on its own file.
var unpaired = []string{
	"app/features/plugins/plugins_internal_test.go",
	"app/internal/agents/cards_test.go",
	"app/internal/area/area_internal_test.go",
	"app/internal/agents/checkui_internal_test.go",
	"app/internal/agents/localnames_internal_test.go",
	"app/internal/agents/migrations_internal_test.go",
	"app/internal/agents/stuck_test.go",
	"app/internal/app/example_internal_test.go",
	"app/internal/app/proposals_internal_test.go",
	"app/internal/app/settings_internal_test.go",
	"app/internal/app/view_internal_test.go",
	"app/internal/claude/launch_test.go",
	"app/internal/cli/cli_test.go",
	"app/internal/cli/proposal_test.go",
	"app/internal/cli/source_internal_test.go",
	"app/internal/cli/sys_audit_internal_test.go",
	"app/internal/cmux/scene_internal_test.go",
	"app/internal/cmux/sidebar_internal_test.go",
	"app/internal/featurelist/builtin_test.go",
	"app/internal/featurelist/golines_test.go",
	"app/internal/featurelist/newfeature_test.go",
	"app/internal/featurelist/newtable_test.go",
	"app/internal/featurelist/pairs_test.go",
	"app/internal/featurelist/prosepins_test.go",
	"app/internal/partflow/harness_internal_test.go",
	"app/internal/patrol/config_internal_test.go",
	"app/internal/preview/confined_internal_test.go",
	"app/internal/repotest/deadcode_test.go",
	"app/internal/repotest/lint_test.go",
	"app/internal/repotest/repotest_test.go",
	"app/internal/roster/roster_internal_test.go",
	"app/internal/issueflow/checks/cpus_internal_test.go",
	"app/internal/issueflow/repo_internal_test.go",
	"app/internal/security/security_internal_test.go",
	"app/internal/session/roles_internal_test.go",
	"app/internal/store/script_internal_test.go",
	"app/internal/tracker/checks_time_internal_test.go",
	"app/internal/tracker/issue_tokens_internal_test.go",
	"app/internal/uisync/features_test.go",
	"app/internal/usage/usage_internal_test.go",
	"app/internal/web/appfiles_internal_test.go",
	"app/internal/workerset/workerset_internal_test.go",
}

// testsReadingRepo are the test files under app/ that read repo files or an enum tag.
func testsReadingRepo(t *testing.T) []string {
	t.Helper()

	root := repotest.RootOf("app")
	reads := regexp.MustCompile(`repotest\.(Path|Root|RootOf)\(|Tag\.(Get|Lookup)\("enum"\)`)

	var found []string

	err := fs.WalkDir(os.DirFS(root), "app", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}

		data, err := os.ReadFile(filepath.Join(root, path))
		if reads.Match(data) {
			found = append(found, path)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return found
}

// The walk of app/ opens the page's dist, so it sits in a package ui-bundle reruns anyway.
func TestPairRulesCoverCrossFileTests(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	found := testsReadingRepo(t)
	if len(found) == 0 {
		t.Fatal("the scan found no test that reads repo files or an enum tag")
	}

	paired := tracker.PairRuleTestFiles()

	for _, path := range found {
		if !slices.Contains(paired, path) && !slices.Contains(unpaired, path) {
			t.Errorf("%s reads repo files or an enum tag: add its pair to pairRules, or list it in unpaired if it compares "+
				"no two hand-edited files", path)
		}
	}

	for _, path := range unpaired {
		if !slices.Contains(found, path) {
			t.Errorf("unpaired lists %s, which no longer reads repo files or an enum tag", path)
		}
	}
}

package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const repoRoot = "../../.."

func readRepoFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(repoRoot, path))
	noErr(t, err)

	return string(data)
}

// declares says the test file holds the test: a Go func, or for a vitest file an `it` titled so.
func declares(file, test, body string) bool {
	if strings.HasSuffix(file, ".go") {
		return strings.Contains(body, "\nfunc "+test+"(t *testing.T)")
	}

	return strings.Contains(body, "it('"+test+"'")
}

// checkPlaces fails on a rule whose File matches no file or whose TestFile declares no Test.
func checkPlaces(t *testing.T, rules []placeRule) {
	t.Helper()

	for _, r := range rules {
		switch {
		case (r.Test == "") != (r.TestFile == ""):
			t.Errorf("rule %q names one of Test %q and TestFile %q", r.Rule, r.Test, r.TestFile)
		case r.Test != "" && !declares(r.TestFile, r.Test, readRepoFile(t, r.TestFile)):
			t.Errorf("%s declares no %s", r.TestFile, r.Test)
		}

		if r.File == "" {
			continue
		}

		found, err := filepath.Glob(filepath.Join(repoRoot, r.File))
		noErr(t, err)

		if len(found) == 0 {
			t.Errorf("%s matches no file", r.File)
		}
	}
}

func TestNewTableRulesNameRealChecks(t *testing.T) {
	t.Parallel()

	for _, r := range newTableRules() {
		if r.Test == "" {
			t.Errorf("table rule %q names no test", r.Rule)
		}
	}

	checkPlaces(t, newTableRules())
}

func TestBriefListsNewTableRules(t *testing.T) {
	t.Parallel()

	rules := newTableRules()
	wants := make([]string, 0, 2*len(rules))

	for _, r := range rules {
		wants = append(wants, r.Rule, r.Test+" in "+r.TestFile)
	}

	checkBriefRoles(t, newStore(t), wants, containsText)
}

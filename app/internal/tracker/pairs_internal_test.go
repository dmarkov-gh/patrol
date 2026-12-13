package tracker

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var backticked = regexp.MustCompile("`([^`\\s]+/[^`\\s]+)`")

func TestPairRulesNameRealChecks(t *testing.T) {
	t.Parallel()

	rules := pairRules()
	checkPlaces(t, rules)

	for _, r := range rules {
		if r.Test == "" {
			t.Errorf("pair rule %q names no test", r.Rule)
		}

		for _, m := range backticked.FindAllStringSubmatch(r.Rule, -1) {
			if found, err := filepath.Glob(filepath.Join(repoRoot, m[1])); err != nil || len(found) == 0 {
				if _, serr := os.Stat(filepath.Join(repoRoot, m[1])); serr != nil {
					t.Errorf("pair rule %q names %s, which matches no file", r.Rule, m[1])
				}
			}
		}
	}
}

func TestPairRulesForGoldens(t *testing.T) {
	t.Parallel()

	rules := map[string]string{}
	for _, r := range pairRules() {
		rules[r.File] = r.Rule
	}

	team := rules["app/internal/roster/testdata/team.golden.json"]
	trigger, unchanged, _ := strings.Cut(team, ";")

	if strings.Contains(trigger, "skill") || !strings.Contains(unchanged, "`skills:`") {
		t.Errorf("the team golden rule ties it to skills: %q", team)
	}

	prompts := rules["app/internal/patrol/testdata/prompts/*.txt"]

	for _, want := range []string{"Grants of `app/features/*/*.go`", "-run TestAreaPromptGolden -update"} {
		if !strings.Contains(prompts, want) {
			t.Errorf("the area prompts golden rule %q lacks %q", prompts, want)
		}
	}
}

func TestBriefListsPairRules(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	rules := pairRules()
	wants := make([]string, len(rules))

	for i, r := range rules {
		wants[i] = r.Rule
	}

	checkBriefRoles(t, s, wants, containsText)

	b, err := s.Brief(ctx, file(t, s, "y"), RoleLead)
	noErr(t, err)

	if !strings.Contains(b, "app/internal/cli/issue.go") || !strings.Contains(b, retryEnumsTest+" in "+itemTest) {
		t.Errorf("the lead's brief lacks the route and enum pair: %s", b)
	}
}

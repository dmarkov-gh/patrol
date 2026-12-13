package tracker

import (
	"slices"
	"strings"
	"testing"
)

func TestNewFeatureRulesNameRealChecks(t *testing.T) {
	t.Parallel()

	checkPlaces(t, slices.Concat(featureRules(), iconRules()))
}

func TestBriefListsNewFeatureRules(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	issue := file(t, s, "x")

	bare, err := s.Brief(ctx, issue, RoleLead)
	noErr(t, err)

	if strings.Contains(bare, "taken icons") || strings.Contains(bare, "free icons") {
		t.Errorf("a brief without an icon source lists icons:\n%s", bare)
	}

	s.UseIcons(func() (taken, free []string) { return []string{"Pin (a)", "Bug (b)"}, []string{"Ship", "Wifi"} })

	rules := slices.Concat(featureRules(), iconRules())
	want := make([]string, 0, len(rules)+2)
	want = append(want, "\ntaken icons: Pin (a), Bug (b)\n", "\nfree icons: Ship, Wifi")

	for _, r := range rules {
		line := r.Rule
		if r.File != "" {
			line = r.File + ": " + line
		}

		if r.Test != "" {
			line += " (" + r.Test + " in " + r.TestFile + ")"
		}

		want = append(want, "\n- "+line+"\n")
	}

	checkBriefRoles(t, s, want, func(brief, w string) bool { return strings.Contains(brief+"\n", w) })

	s.UseIcons(func() (taken, free []string) { return []string{"Pin (a)"}, nil })

	b, err := s.Brief(ctx, issue, RoleArchitect)
	noErr(t, err)

	if !strings.HasSuffix(b, "\nfree icons: none") {
		t.Errorf("a brief with no free icon:\n%s", b)
	}
}

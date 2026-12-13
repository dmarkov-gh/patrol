package tracker

import (
	"strings"
	"testing"
)

// checkBriefRoles wants each of wants in the briefs of an issue's lead and architect, and in no other role's brief nor
// the architect's of a part; contains tells whether a brief holds one.
func checkBriefRoles(t *testing.T, s *Store, wants []string, contains func(brief, want string) bool) {
	t.Helper()

	ctx := t.Context()
	issue := file(t, s, "x")

	part, err := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "p"})
	noErr(t, err)

	for _, c := range []struct {
		id   int64
		role string
		want bool
	}{
		{issue, RoleLead, true},
		{issue, RoleArchitect, true},
		{issue, RoleCoder, false},
		{issue, RoleSteward, false},
		{issue, RoleReviewer, false},
		{issue, RoleTester, false},
		{issue, RoleEditor, false},
		{issue, RoleDesigner, false},
		{part, RoleArchitect, false},
	} {
		b, berr := s.Brief(ctx, c.id, c.role)
		noErr(t, berr)

		for _, w := range wants {
			if got := contains(b, w); got != c.want {
				t.Errorf("#%d %s brief holds %q: %t, want %t", c.id, c.role, w, got, c.want)
			}
		}
	}
}

func containsText(brief, want string) bool { return strings.Contains(brief, want) }

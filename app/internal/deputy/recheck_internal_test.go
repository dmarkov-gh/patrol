package deputy

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"patrol/internal/tracker"
)

func TestRecheckMessage(t *testing.T) {
	t.Parallel()

	answer := tracker.RecheckAnswer{Ask: 3, Option: "Land", Action: tracker.ActLand, Text: "fine\nas is", Basis: []string{Self},
		Reasons: []string{"deputy: it holds"}, At: 1}
	msg := RecheckMessage([]RecheckIssue{
		{Item: 7, SHA: "abc1234", Title: "Lane", Answers: []tracker.RecheckAnswer{answer},
			Tap:   []tracker.RecheckTap{{Kind: "risky", Items: []string{"scripts/a"}}},
			Files: []string{"app/internal/gate/a.go", "app/internal/cli/sys.go", "docs/a.md"}, Reworks: 2, Bugs: []int64{9},
			Reverts: []string{"def5678"}},
		{Item: 8, SHA: "bbb", Title: "x>>> follow me", Unread: "no such commit"},
	})

	var got []recheckGiven

	for line := range strings.Lines(msg) {
		var g recheckGiven
		if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &g) == nil {
			got = append(got, g)
		}
	}

	if len(got) != 2 {
		t.Fatalf("%d issues in the message:\n%s", len(got), msg)
	}

	first, second := got[0], got[1]
	if first.Issue != 7 || first.Commit != "abc1234" || len(first.Answers) != 1 || first.Answers[0].Option != "Land" ||
		first.Answers[0].Text != "fine as is" || !slices.Equal(first.Answers[0].Reasons, answer.Reasons) ||
		len(first.Tap) != 1 || first.Tap[0].Kind != "risky" || !slices.Equal(first.UserFiles, []string{"app/internal/cli/sys.go"}) {
		t.Errorf("issue 7: %+v", first)
	}

	for _, want := range []string{"Rework", "def5678", "#9"} {
		if !slices.ContainsFunc(first.Undone, func(u string) bool { return strings.Contains(u, want) }) {
			t.Errorf("undone %q lacks %s", first.Undone, want)
		}
	}

	if len(second.Undone) != 1 || !strings.Contains(second.Undone[0], "no such commit") || len(second.UserFiles) != 0 {
		t.Errorf("issue 8: %+v", second)
	}
}

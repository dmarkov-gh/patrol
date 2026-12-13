package journal_test

import (
	"strings"
	"testing"

	"patrol/internal/journal"
)

func TestLine(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		e    journal.Event
		want string
	}{
		{journal.Event{Kind: "session.busy"}, "working"},
		{journal.Event{Kind: "say", Actor: "planner", Session: "K-1:pay", Text: "rebase\nplease"}, "planner → K-1:pay: rebase please"},
		{journal.Event{Kind: "call.denied", Text: "git push"}, "✕ git push"},
		{journal.Event{Kind: "item.state", Item: 3, Payload: journal.JSON(map[string]string{"from": "new", "to": "groomed"})}, "#3 new → groomed"},
		{journal.Event{Kind: "mr.changed", Text: "!7 approved by a"}, "!7 approved by a"},
		{journal.Event{Kind: "brand.new.kind"}, "brand new kind"},
		{journal.Event{Kind: "call.allowed", Text: strings.Repeat("x", 200)}, "› " + strings.Repeat("x", 77) + "…"},
	} {
		if got := journal.Line(&tc.e); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.e.Kind, got, tc.want)
		}
	}
}

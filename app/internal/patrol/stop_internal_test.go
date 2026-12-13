package patrol

import (
	"slices"
	"testing"

	"patrol/internal/session"
)

func TestResumed(t *testing.T) {
	t.Parallel()

	r := resumed([]session.Session{
		{Name: "KEY", Kind: session.KindPlanner, Task: "KEY"},
		{Name: "OTHER-1", Kind: session.KindPlanner, Task: "OTHER-1"},
		{Name: "chat-1", Kind: session.KindChat},
	})

	if !slices.Equal(r, []string{"KEY", "OTHER-1"}) {
		t.Errorf("resumed %+v", r)
	}
}

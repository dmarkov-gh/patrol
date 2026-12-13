package patrol

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	forgepkg "patrol/internal/forge"
)

// readyForge knows the users of ids and records each Ready call's ids.
type readyForge struct {
	forgepkg.Forge

	ids   map[string]int
	calls []string
}

func (f *readyForge) UserID(_ context.Context, name string) (int, error) { return f.ids[name], nil }

func (f *readyForge) Ready(_ context.Context, _ string, ids []int) error {
	f.calls = append(f.calls, fmt.Sprint(ids))

	return nil
}

func TestForgeReadyAllReviewers(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name      string
		reviewers []string
		calls     []string
		unknown   string
	}{
		{"every name", []string{"ann", "bob"}, []string{"[1 2]"}, ""},
		{"an unknown name", []string{"ann", "eve"}, nil, "eve"},
		{"no names", nil, []string{"[]"}, ""},
	} {
		g := &readyForge{ids: map[string]int{"ann": 1, "bob": 2}}
		err := forge{gitlab: g}.Ready(t.Context(), "mr", c.reviewers)

		if (err != nil) != (c.unknown != "") || err != nil && !strings.Contains(err.Error(), c.unknown) || !slices.Equal(g.calls, c.calls) {
			t.Errorf("%s: %v, ready calls %v; want %v", c.name, err, g.calls, c.calls)
		}
	}
}

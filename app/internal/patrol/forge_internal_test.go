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

// retryForge lists jobs as the failed ones and records each retried id.
type retryForge struct {
	forgepkg.Forge

	jobs    []forgepkg.Job
	retried []int64
}

func (f *retryForge) FailedJobs(context.Context, int, int64) ([]forgepkg.Job, error) {
	return f.jobs, nil
}

func (f *retryForge) RetryJob(_ context.Context, _ int, job int64) error {
	f.retried = append(f.retried, job)

	return nil
}

func TestForgeRetryFailedJobs(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		jobs    []forgepkg.Job
		known   bool
		retried []int64
		marks   int
	}{
		{"failed jobs", []forgepkg.Job{{ID: 4}, {ID: 5}}, true, []int64{4, 5}, 1},
		{"none failed", nil, true, nil, 0},
		{"unknown pipeline", []forgepkg.Job{{ID: 4}}, false, nil, 0},
	} {
		g, marks := &retryForge{jobs: c.jobs}, 0
		err := forge{gitlab: g,
			pipeline: func(string) (int, int64, bool) { return 1, 2, c.known },
			retried: func(context.Context, string) error {
				marks++

				return nil
			},
		}.RetryFailedJobs(t.Context(), "mr")

		if (err == nil) != c.known || !slices.Equal(g.retried, c.retried) || marks != c.marks {
			t.Errorf("%s: %v, retried %v, marks %d", c.name, err, g.retried, marks)
		}
	}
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

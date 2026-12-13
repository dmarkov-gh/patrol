package patrol

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/scheduler"
	"patrol/internal/testkit"
)

func TestScheduleStaggersStartRuns(t *testing.T) {
	t.Parallel()

	table := make([]features.Job, 4)
	for i, id := range []string{"sessions", dispatch.JobAreas, "mrs", "jira"} {
		table[i].ID = id
	}

	ids := startOrder(table)
	if want := []string{"sessions", "mrs", "jira"}; !slices.Equal(ids, want) {
		t.Fatalf("start order %v, want %v", ids, want)
	}

	var (
		mu    sync.Mutex
		order []string
		at    []time.Time
	)

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, sched: scheduler.New(t.Context())}

	t.Cleanup(func() { _ = p.sched.Stop(context.WithoutCancel(t.Context())) })

	for _, id := range ids {
		noErr(t, p.sched.Add(id, func() time.Duration { return time.Hour }, func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()

			order, at = append(order, id), append(at, time.Now())

			return nil
		}))
	}

	begin := time.Now()

	p.runStaggered(ids)

	testkit.Eventually(t, "every start run", func() bool {
		mu.Lock()
		defer mu.Unlock()

		return len(order) == len(ids)
	})

	mu.Lock()
	defer mu.Unlock()

	if !slices.Equal(order, ids) {
		t.Errorf("ran %v, want table order %v", order, ids)
	}

	for i := range at {
		if got, least := at[i].Sub(begin), time.Duration(i)*DefaultTuning().StartGap; got < least {
			t.Errorf("%s ran %v after the start, want at least %v", order[i], got, least)
		}
	}
}

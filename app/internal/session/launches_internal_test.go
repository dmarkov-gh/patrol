package session

import (
	"testing"

	"patrol/internal/launch"
)

func TestCollectLaunchesReadsRunningOnly(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()

	for _, s := range []*Session{
		{Name: "K-1", Kind: KindPlanner, Task: "K-1", ClaudeID: "c1", State: StateRunning, PID: fakeClaude(t)},
		{Name: "K-2", Kind: KindPlanner, Task: "K-2", ClaudeID: "c2", State: StateEnded},
	} {
		if err := m.Put(ctx, s); err != nil {
			t.Fatal(err)
		}

		if err := m.Launches().Note(ctx, &launch.Launch{Session: s.Name, Kind: string(s.Kind), Task: s.Task, ClaudeID: s.ClaudeID}); err != nil {
			t.Fatal(err)
		}
	}

	if err := m.CollectLaunches(ctx); err != nil {
		t.Fatal(err)
	}

	for name, wantDone := range map[string]bool{"K-1": false, "K-2": true} {
		l, ok, err := m.Launches().Latest(ctx, name)
		if err != nil || !ok {
			t.Fatalf("latest %s: %v, %v", name, ok, err)
		}

		if l.Done != wantDone {
			t.Errorf("launch of %s: done %v, want %v", name, l.Done, wantDone)
		}
	}
}

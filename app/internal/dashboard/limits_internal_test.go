package dashboard

import (
	"fmt"
	"os"
	"testing"
	"time"

	"patrol/internal/journal"
)

// The saved board names its beat interval, and a reader judges a patrol dead by three of them.
func TestBeatIntervalComesFromTheBoard(t *testing.T) {
	t.Parallel()

	b := NewKeeper("", testMan, nil)
	b.SetLimits(&Limits{Heartbeat: 10 * time.Second})

	var got int64

	b.View(func(n *Board) { got = sidebarOf(n).BeatEvery })

	if got != 10 {
		t.Fatalf("beat_every %d in the sidebar, want 10", got)
	}

	now := time.Now()
	path := BoardPath(t.TempDir())

	for _, c := range []struct {
		every int
		age   time.Duration
		live  bool
	}{{10, 25 * time.Second, true}, {10, 35 * time.Second, false}, {60, 100 * time.Second, true}, {0, 100 * time.Second, false},
		{0, 80 * time.Second, true}} {
		data := fmt.Sprintf(`{"version":"v","beat":%d,"beat_every":%d}`, now.Add(-c.age).Unix(), c.every)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, live := RunningBuild(path, now); live != c.live {
			t.Errorf("every %d, beat %v old: live %v, want %v", c.every, c.age, live, c.live)
		}
	}
}

// A row's line goes after the now_kept a site sets, not after the default.
func TestNowKeptFollowsTheLimits(t *testing.T) {
	t.Parallel()

	now := time.Now()
	event := journal.Event{Kind: "say", At: now.Add(-30 * time.Second).Unix(), Actor: "planner", Text: "go", Task: "K-1"}

	for _, c := range []struct {
		kept time.Duration
		held bool
	}{{10 * time.Second, false}, {time.Minute, true}} {
		b := newKeeper("")
		b.SetLimits(&Limits{NowKept: c.kept})
		b.PlayNow([]journal.Event{event}, now)

		b.View(func(n *Board) {
			if _, held := n.Now["K-1"]; held != c.held {
				t.Errorf("now_kept %v: line held %v, want %v", c.kept, held, c.held)
			}
		})
	}
}

// The talk rows reach back as far as the talk_span they are read with.
func TestTalkSpanBoundsTheRows(t *testing.T) {
	t.Parallel()

	db := talkDB(t)

	long, err := EndedSessions(t.Context(), db, talkNow, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	short, err := EndedSessions(t.Context(), db, talkNow, 7*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	if len(long) <= len(short) || len(short) == 0 {
		t.Errorf("ended rows: %d in a minute, %d in 7 s", len(long), len(short))
	}
}

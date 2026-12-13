package devkube

import (
	"os"
	"testing"
	"time"

	"patrol/internal/proc"
)

func TestLongBuildWait(t *testing.T) {
	t.Parallel()

	makeDir := t.TempDir()
	now := time.Now()
	pid := os.Getpid()

	start, err := proc.StartTime(pid)
	if err != nil {
		t.Skip("no process start time here:", err)
	}

	write := func(key string, b *LongBuild) string {
		t.Helper()

		dir := LongBuildDir(makeDir, key)
		if werr := WriteLongBuild(dir, b); werr != nil {
			t.Fatal(werr)
		}

		return dir
	}

	want := func(what, session string, wait time.Duration, running bool) {
		t.Helper()

		if w, r := LongBuildWait(makeDir, session, now); w != wait || r != running {
			t.Errorf("%s: %s %v, want %s %v", what, w, r, wait, running)
		}
	}

	write("ended", &LongBuild{Joined: map[string]time.Time{"a": now.Add(-time.Hour), "b": now.Add(-30 * time.Minute)},
		Ended: now.Add(-20 * time.Minute)})
	want("ended", "a", 40*time.Minute, false)

	write("live", &LongBuild{PID: pid, PIDStart: start, Started: now.Add(-10 * time.Minute),
		Joined: map[string]time.Time{"a": now.Add(-10 * time.Minute)}})
	want("ended and live", "a", 50*time.Minute, true)

	dead := write("dead", &LongBuild{PID: pid, PIDStart: start + 1, Started: now.Add(-time.Hour),
		Joined: map[string]time.Time{"b": now.Add(-time.Hour)}})

	beat := now.Add(-45 * time.Minute)
	if err = os.Chtimes(dead, beat, beat); err != nil {
		t.Fatal(err)
	}

	want("ended and dead at its heartbeat", "b", 25*time.Minute, false)
	want("not joined", "c", 0, false)

	replaced := &LongBuild{Joined: map[string]time.Time{"d": now.Add(-time.Hour), "e": now.Add(-time.Hour)},
		Waited: map[string]time.Duration{"d": time.Minute}, Ended: now.Add(-50 * time.Minute)}
	carried := CarriedWait(makeDir, replaced, now)
	write("replacing", &LongBuild{Waited: carried, Joined: map[string]time.Time{"d": now.Add(-5 * time.Minute)},
		Ended: now.Add(-3 * time.Minute)})
	want("replaced record, joined again", "d", 13*time.Minute, false)
	want("replaced record, not joined again", "e", 10*time.Minute, false)
}

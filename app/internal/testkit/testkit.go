// Package testkit holds the waits of tests: code with timers and goroutines is tested under synctest.Test; a test with a
// real process waits on an event and uses a bound only to fail, never as the behaviour under test.
package testkit

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"patrol/internal/proc"
)

// slackEnv scales every Bound; the checks step sets it from its CPU share.
const slackEnv = "PATROL_TEST_SLACK"

const pollEvery = 10 * time.Millisecond

// T is the part of *testing.T Eventually needs; testing.TB has no Deadline.
type T interface {
	testing.TB
	Deadline() (time.Time, bool)
}

// Bound scales a failure bound d by PATROL_TEST_SLACK (unset, non-numeric or below 1: 1).
func Bound(d time.Duration) time.Duration {
	n, err := strconv.Atoi(os.Getenv(slackEnv))
	if err != nil || n < 1 {
		n = 1
	}

	return d * time.Duration(n)
}

// FakeBin writes script as is to a file called name in t's temp dir and returns ctx with name resolved to it: the calls
// under it that start name run the fake, and the process's PATH and env stay untouched.
func FakeBin(ctx context.Context, tb testing.TB, name, script string) context.Context {
	tb.Helper()

	path := filepath.Join(tb.TempDir(), name)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil { //nolint:gosec // the fake binary must be executable
		tb.Fatalf("fake %s: %v", name, err)
	}

	return proc.WithBinary(ctx, name, path)
}

// Await waits for a receive or close on ch, bounded as Eventually is; past that it errors with what and returns false.
// A fake off the test goroutine may call it.
func Await[V any](t T, what string, ch <-chan V) bool {
	t.Helper()

	bound := time.NewTimer(time.Until(deadline(t)))
	defer bound.Stop()

	select {
	case <-ch:
		return true
	case <-bound.C:
		t.Errorf("never: %s", what)

		return false
	}
}

// deadline is the test's deadline less a margin, else a long bound from now.
func deadline(t T) time.Time {
	if d, ok := t.Deadline(); ok {
		return d.Add(-Bound(time.Second))
	}

	return time.Now().Add(Bound(time.Minute))
}

// Eventually polls cond every 10ms until the test's deadline less a margin, else a long bound, then fails with what.
func Eventually(t T, what string, cond func() bool) {
	t.Helper()

	limit := deadline(t)

	for !cond() {
		if !time.Now().Before(limit) {
			t.Fatalf("never: %s", what)
		}

		time.Sleep(pollEvery)
	}
}

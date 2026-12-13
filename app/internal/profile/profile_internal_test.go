package profile

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // registers the sqlite driver

	"patrol/internal/testkit"
)

// The CPU span and the least gap a test site sets.
const (
	testSpan = 5 * time.Second
	testGap  = 5 * time.Minute
)

func pools(t *testing.T) map[string]*sql.DB {
	t.Helper()

	out := map[string]*sql.DB{}

	for _, name := range []string{"writer", "read"} {
		db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), name+".db"))
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = db.Close() })

		out[name] = db
	}

	return out
}

func captures(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}

	return names
}

// checkMetrics reads metrics.json of one capture.
func checkMetrics(t *testing.T, path string) {
	t.Helper()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var got struct {
		Reason  string                    `json:"reason"`
		Runtime map[string]any            `json:"runtime"`
		DB      map[string]map[string]any `json:"db"`
	}

	if err = json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}

	if got.Reason != "slow-board" || len(got.Runtime) == 0 {
		t.Errorf("metrics %+v", got)
	}

	for _, pool := range []string{"writer", "read"} {
		if _, ok := got.DB[pool]["WaitCount"]; !ok {
			t.Errorf("db stats of %s missing: %+v", pool, got.DB)
		}
	}
}

// A capture holds every profile and the stats of each pool; the CPU profile is one per process, so no t.Parallel.
func TestCaptureWritesProfiles(t *testing.T) { //nolint:paralleltest // one CPU profile at a time
	dir := filepath.Join(t.TempDir(), "profiles")
	c := New(dir, pools(t), testSpan, testGap)
	c.cpu = 20 * time.Millisecond

	c.Capture("slow-board")
	c.wg.Wait()

	names := captures(t, dir)
	if len(names) != 1 {
		t.Fatalf("captures %v, want one", names)
	}

	for _, f := range []string{"goroutine.txt", "heap.pb.gz", "block.pb.gz", "mutex.pb.gz", "cpu.pb.gz", "metrics.json"} {
		if fi, err := os.Stat(filepath.Join(dir, names[0], f)); err != nil || fi.Size() == 0 {
			t.Errorf("%s: %v %v", f, fi, err)
		}
	}

	checkMetrics(t, filepath.Join(dir, names[0], "metrics.json"))

	if _, err := os.Stat(filepath.Join(dir, names[0], "errors.txt")); err == nil {
		t.Error("a capture left errors.txt")
	}
}

func TestCaptureRateLimited(t *testing.T) { //nolint:paralleltest // one CPU profile at a time
	dir := t.TempDir()
	c := New(dir, nil, testSpan, testGap)
	c.cpu = 20 * time.Millisecond

	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return clock }

	c.Capture("a")

	// The first capture still runs: a second call inside it writes nothing, whatever the time.
	clock = clock.Add(time.Hour)

	c.Capture("during")
	c.wg.Wait()

	if got := captures(t, dir); len(got) != 1 {
		t.Fatalf("captures %v, want the first only", got)
	}

	clock = clock.Add(c.gap - time.Second - time.Hour)

	c.Capture("too-soon")
	c.wg.Wait()

	if got := captures(t, dir); len(got) != 1 {
		t.Fatalf("captures %v, want none inside the gap", got)
	}

	clock = clock.Add(2 * time.Second)

	c.Capture("later")
	c.wg.Wait()

	if got := captures(t, dir); len(got) != 2 {
		t.Fatalf("captures %v, want one after the gap", got)
	}
}

// A user capture ignores the gap and runs alone; ending its ctx cuts the CPU span short.
func TestCaptureNow(t *testing.T) { //nolint:paralleltest // one CPU profile at a time
	dir := t.TempDir()
	c := New(dir, nil, testSpan, testGap)
	c.cpu = 20 * time.Millisecond

	c.Capture("slow-board")
	c.wg.Wait()

	ctx, cancel := context.WithCancel(t.Context())

	type result struct {
		name string
		err  error
	}

	done := make(chan result, 1)

	go func() {
		name, err := c.CaptureNow(ctx, "user", time.Hour)
		done <- result{name, err}
	}()

	testkit.Eventually(t, "the user capture runs", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()

		return c.running
	})

	if _, err := c.CaptureNow(t.Context(), "user", time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Errorf("a second capture: %v, want ErrBusy", err)
	}

	cancel()

	got := <-done
	if got.err != nil || !strings.HasSuffix(got.name, "-user") {
		t.Fatalf("CaptureNow = %q, %v", got.name, got.err)
	}

	if fi, err := os.Stat(filepath.Join(dir, got.name, "cpu.pb.gz")); err != nil || fi.Size() == 0 {
		t.Errorf("cpu.pb.gz: %v %v", fi, err)
	}
}

func TestCaptureRotatesBySize(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, name := range []string{"20260101T000000Z-a", "20260102T000000Z-b", "20260103T000000Z-c"} {
		if err := os.MkdirAll(filepath.Join(dir, name), dirMode); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, name, "heap.pb.gz"), make([]byte, 100), fileMode); err != nil {
			t.Fatal(err)
		}
	}

	c := New(dir, nil, testSpan, testGap)
	c.limit = 250
	c.prune()

	got := captures(t, dir)
	if len(got) != 2 || got[0] != "20260102T000000Z-b" || got[1] != "20260103T000000Z-c" {
		t.Fatalf("kept %v, want the two newest", got)
	}

	c.limit = 50
	c.prune()

	if got = captures(t, dir); len(got) != 0 {
		t.Fatalf("kept %v, want none under a limit below one capture", got)
	}
}

func TestNewTakesTheSpanAndTheGap(t *testing.T) {
	t.Parallel()

	c := New(t.TempDir(), nil, 2*time.Second, time.Minute)
	if c.cpu != 2*time.Second || c.gap != time.Minute {
		t.Errorf("span %v and gap %v, want the configured 2s and 1m", c.cpu, c.gap)
	}
}

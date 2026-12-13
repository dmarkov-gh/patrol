package logs_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/logs"
)

func baseTime() time.Time { return time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC) }

// fixture writes patrol.log.2, .1 and patrol.log (no .3/.4), oldest first.
func fixture(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "patrol.log")
	line := func(minutes int, level, msg, attrs string) string {
		return `{"time":"` + baseTime().Add(time.Duration(minutes)*time.Minute).Format(time.RFC3339Nano) +
			`","level":"` + level + `","msg":"` + msg + `"` + attrs + "}\n"
	}
	write := func(name string, lines ...string) {
		if err := os.WriteFile(name, []byte(strings.Join(lines, "")), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write(path+".2", line(0, "INFO", "boot", ""), line(1, "ERROR", "old failure", `,"key":"disk"`))
	write(path+".1", line(60, "WARN", "slow step", `,"item":1385,"task":"DEMO-1","step":"code"`),
		"plain stderr text\n", line(61, "DEBUG", "tick", `,"item":"7"`))
	write(path, line(120, "INFO", "step done", `,"item":"1385","step":"review"`),
		line(121, "ERROR", "patrol.error", `,"key":"check-ui"`))

	return path
}

func msgs(t *testing.T, path string, q *logs.Query) []string {
	t.Helper()

	es, err := logs.Read(path, *q)
	if err != nil {
		t.Fatal(err)
	}

	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Msg
	}

	return out
}

func eq(t *testing.T, got []string, want ...string) {
	t.Helper()

	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestReadLevel(t *testing.T) {
	t.Parallel()

	eq(t, msgs(t, fixture(t), &logs.Query{Level: slog.LevelWarn}), "old failure", "slow step", "patrol.error")
}

func TestReadSince(t *testing.T) {
	t.Parallel()

	p := fixture(t)

	eq(t, msgs(t, p, &logs.Query{Since: baseTime().Add(90 * time.Minute)}), "step done", "patrol.error")
	eq(t, msgs(t, p, &logs.Query{Since: baseTime().Add(30 * time.Minute), Level: slog.LevelWarn}), "slow step", "patrol.error")
}

func TestReadAttrs(t *testing.T) {
	t.Parallel()

	p := fixture(t)

	eq(t, msgs(t, p, &logs.Query{Item: "1385"}), "slow step", "step done")
	eq(t, msgs(t, p, &logs.Query{Task: "DEMO-1"}), "slow step")
	eq(t, msgs(t, p, &logs.Query{Key: "disk"}), "old failure")
	eq(t, msgs(t, p, &logs.Query{Step: "review"}), "step done")
	eq(t, msgs(t, p, &logs.Query{Grep: "step"}), "slow step", "step done")
}

func TestReadLimitOrder(t *testing.T) {
	t.Parallel()

	p := fixture(t)

	all := logs.Query{Level: slog.LevelDebug}
	eq(t, msgs(t, p, &all), "boot", "old failure", "slow step", "tick", "step done", "patrol.error")

	all.Limit = 3
	eq(t, msgs(t, p, &all), "tick", "step done", "patrol.error")
}

func TestReadSkipsPlain(t *testing.T) {
	t.Parallel()

	es, err := logs.Read(fixture(t), logs.Query{Level: slog.LevelDebug})
	if err != nil || len(es) != 6 {
		t.Fatalf("got %d entries, err %v", len(es), err)
	}

	if es, err = logs.Read(filepath.Join(t.TempDir(), "none.log"), logs.Query{}); err != nil || len(es) != 0 {
		t.Fatalf("missing file: %d entries, err %v", len(es), err)
	}
}

func TestEntryText(t *testing.T) {
	t.Parallel()

	es, err := logs.Read(fixture(t), logs.Query{Item: "1385", Step: "code"})
	if err != nil || len(es) != 1 {
		t.Fatalf("got %d entries, err %v", len(es), err)
	}

	want := "2026-05-01T13:00:00Z WARN slow step item=1385 step=code task=DEMO-1"
	if got := es[0].Text(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

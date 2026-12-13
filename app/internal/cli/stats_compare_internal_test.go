package cli

import (
	"errors"
	"strings"
	"testing"
	"time"

	"patrol/internal/launch"
)

//nolint:paralleltest // swaps os.Stdout and os.Stderr
func TestStatsStoredCompare(t *testing.T) {
	k, db := statsStore(t)
	launches := launch.New(db)

	// with --days 7 the windows are the last 7 days and the 7 before them
	for i, l := range []struct {
		task            string
		daysAgo         int
		tokens, minutes int
	}{
		{"exact", 1, 3000, 3}, {"exact", 8, 2000, 2},
		{"below", 6, 2999, 2}, {"below", 8, 2000, 2},
		{"new", 1, 1000, 1}, {"more", 1, 1000, 1}, {"more", 2, 1000, 1}, {"more", 3, 1000, 1}, {"more", 8, 1000, 1}, {"more", 9, 1000, 1},
		{"gone", 13, 1000, 1},
		{"zero", 1, 5000, 5}, {"zero", 8, 0, 0},
		{"old", 15, 9000, 9},
	} {
		name := "chat-" + itoa(i)
		if err := launches.Note(t.Context(), &launch.Launch{Session: name, Kind: "chat", Task: l.task, ClaudeID: name}); err != nil {
			t.Fatal(err)
		}

		if _, err := db.ExecContext(t.Context(), `UPDATE launch SET started = ?, tokens = ?, minutes = ? WHERE session = ?`,
			time.Now().AddDate(0, 0, -l.daysAgo).Unix(), l.tokens, l.minutes, name); err != nil {
			t.Fatal(err)
		}
	}

	_, out, _, err := runStatsStored(t, k, "-b", "task", "--compare")
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(out), "\n")[1:]
	got, order := map[string]string{}, make([]string, 0, len(lines))

	for _, line := range lines {
		f := strings.Fields(line)
		got[f[0]] = strings.Join(f[1:], " ")
		order = append(order, f[0])
	}

	if want := "zero exact more below new gone"; strings.Join(order, " ") != want {
		t.Errorf("order %v, want %s", order, want)
	}

	for key, want := range map[string]string{
		"exact": "1/1 launches · 3k/2k tokens · 3m/2m · 3.0k/2.0k tokens/launch · 1.5× up: tokens, minutes, tokens/launch",
		"more":  "3/2 launches · 3k/2k tokens · 3m/2m · 1.0k/1.0k tokens/launch · 1.5× up: launches, tokens, minutes",
		"below": "1/1 launches · 2k/2k tokens · 2m/2m · 3.0k/2.0k tokens/launch",
		"new":   "1/0 launches · 1k/0k tokens · 1m/0m · 1.0k/- tokens/launch",
		"gone":  "0/1 launches · 0k/1k tokens · 0m/1m · -/1.0k tokens/launch",
		"zero":  "1/1 launches · 5k/0k tokens · 5m/0m · 5.0k/0.0k tokens/launch",
	} {
		if got[key] != want {
			t.Errorf("%s: %q, want %q", key, got[key], want)
		}
	}

	for _, args := range [][]string{{"-b", "cause"}, {"-b", "chain"}, {"--usage"}} {
		if _, _, _, rerr := runStatsStored(t, k, append(args, "--compare")...); !errors.Is(rerr, errUsage) {
			t.Errorf("stats-stored %v --compare: %v", args, rerr)
		}
	}
}

package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"patrol/internal/features"
)

func TestRunCleanupPrints(t *testing.T) {
	t.Parallel()

	dropped := false
	held := func(n int, size int64) func(context.Context, time.Time, time.Duration) (features.Held, error) {
		return func(context.Context, time.Time, time.Duration) (features.Held, error) {
			return features.Held{Count: n, Bytes: size}, nil
		}
	}
	drop := func(context.Context, time.Time, time.Duration) (string, error) {
		dropped = true

		return "", nil
	}

	var out bytes.Buffer

	err := runCleanup(t.Context(), []features.Module{
		{Name: "issues", Reclaim: []features.Reclaim{
			{Class: "issues", What: "settled issues", Keep: 30 * 24 * time.Hour, Held: held(3, 2048), Drop: drop}}},
		{Name: "tasks", Reclaim: []features.Reclaim{
			{Class: "tasks", What: "finished tasks", OnRequest: true, Held: held(1, 0), Drop: drop}}},
	}, features.Owned{}, time.Now(), &out)
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 || lines[4] != "UNOWNED" || lines[5] != "none" {
		t.Fatalf("printed\n%s\nwant a header, a line per class, then UNOWNED and none", out.String())
	}

	for i, want := range [][]string{{"issues", "issues", "3", "2K", "30d"}, {"tasks", "tasks", "1", "0", "on", "request"}} {
		if got := strings.Fields(lines[i+1]); len(got) < len(want) || strings.Join(got[:len(want)], " ") != strings.Join(want, " ") {
			t.Errorf("line %q, want it to start with %v", lines[i+1], want)
		}
	}

	if dropped {
		t.Error("cleanup dropped a class")
	}
}

func TestRunCleanupPrintsUnowned(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	err := runCleanup(t.Context(), nil, features.Owned{Tables: []string{"stray_table"}, Entries: []string{".run/stray.txt"}},
		time.Now(), &out)
	if err != nil {
		t.Fatal(err)
	}

	want := "UNOWNED\ntable stray_table\nentry .run/stray.txt\n"
	if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "none") {
		t.Errorf("printed\n%s\nwant the unowned table and entry under UNOWNED", out.String())
	}
}

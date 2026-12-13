package cli

import (
	"bytes"
	"strings"
	"testing"

	"patrol/internal/web"
)

func TestRunResetPrintsEveryClass(t *testing.T) {
	t.Parallel()

	plan := web.ResetPlan{
		Classes: []web.CleanupClass{
			{Feature: "issues", Class: "issues", What: "settled issues", Count: 3, Bytes: 2048},
			{Feature: "tasks", Class: "tasks", What: "finished tasks", Count: 1, OnRequest: true},
		},
		Stays:    []web.ResetStay{{What: "open issues", Count: 4}, {What: "tasks not done", Count: 2}},
		Snapshot: "/work/.run/backup/patrol-fresh-2026-11-17.db",
		Copies:   3,
	}

	var out bytes.Buffer
	if err := runReset(&plan, &out); err != nil {
		t.Fatal(err)
	}

	text := out.String()
	lines := strings.Split(strings.TrimSpace(text), "\n")

	for i, want := range [][]string{{"issues", "issues", "3", "2K"}, {"tasks", "tasks", "1", "0"}} {
		if got := strings.Fields(lines[i+1]); len(got) < len(want) || strings.Join(got[:len(want)], " ") != strings.Join(want, " ") {
			t.Errorf("line %q, want it to start with %v", lines[i+1], want)
		}
	}

	for _, want := range []string{"SNAPSHOT\n/work/.run/backup/patrol-fresh-2026-11-17.db replaces 3 database copies",
		"STAYS\n4 open issues\n2 tasks not done\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("printed\n%s\nwant it to hold %q", text, want)
		}
	}
}

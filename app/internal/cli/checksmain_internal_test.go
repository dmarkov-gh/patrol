package cli

import (
	"bytes"
	"strings"
	"testing"

	"patrol/internal/tracker"
)

func TestPrintMainRuns(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	printMainRuns(&out, nil)

	if out.String() != "no data yet\n" {
		t.Errorf("empty: %q", out.String())
	}

	out.Reset()
	printMainRuns(&out, []tracker.MainRun{{Ended: 5000, Head: "0123456789abcdef", Result: tracker.ResFailed, Minutes: 4, Runs: []tracker.CheckRun{
		{Cmd: "make app-test", Result: tracker.ResFailed, Seconds: 90, Started: 4000},
		{Cmd: "make app-vet", Result: tracker.ResPassed, Seconds: 3},
		{Cmd: "make app-lint", Result: tracker.ResSkipped},
	}}})

	got := out.String()
	for _, want := range []string{"01234567 failed ended ", ", 4 min\n", "  app-test failed start ", " 90s\n", "  app-vet passed start - 3s\n",
		"  app-lint skipped start - \n"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}

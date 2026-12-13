package checks

import (
	"strings"
	"testing"

	"patrol/internal/tracker"
)

func TestMainRedBodyNamesUIStepsAndTests(t *testing.T) {
	t.Parallel()

	out := "ok lint (1.0s)\n\nFAIL typecheck (2.0s, exit 2)\n\x1b[31msrc/a.ts(1,1): error TS2304\x1b[0m\n" +
		"\nFAIL test (9.5s, exit 1)\nvitest output\nfailed steps: typecheck test\nmake: *** [ui-check] Error 1\n"
	vitest := []byte(`[{"file":"src/b.test.ts","failed":true,"failures":[{"name":"b > works","error":"expected 1 to be 2"}],` +
		`"errors":["import failed"]},{"file":"src/c.test.ts"}]`)
	f := &failedRun{cmd: "make ui-check", exit: 2, tail: out, full: out, vitest: vitest}
	f.saved = savedFiles{log: "_work/issues/flaky/checks-1.log", json: "_work/issues/flaky/checks-1.json"}

	got := mainRedSection(f, []tracker.CheckRun{{Cmd: "make ui-types", Result: tracker.ResPassed, Seconds: 3},
		{Cmd: "make ui-check", Result: tracker.ResFailed, Seconds: 12, Red: []string{"src/b.test.ts"}}})

	mustContain(t, "section", got, "Failed command: `make ui-check` (make target ui-check), exit 2.", "make: `make: *** [ui-check] Error 1`",
		"Script `typecheck` failed (exit 2, 2.0s)", "error TS2304", "Script `test` failed (exit 1, 9.5s)",
		"Failed vitest test `b > works` in src/b.test.ts", "expected 1 to be 2", "import failed",
		"saved at `_work/issues/flaky/checks-1.log`", "test JSON is saved at `_work/issues/flaky/checks-1.json`",
		"- `make ui-types`: passed, 3s", "- `make ui-check`: failed, 12s; red files: src/b.test.ts")

	if strings.Contains(got, "\x1b") || strings.Contains(got, "ok lint") {
		t.Errorf("ANSI or a passed script kept:\n%s", got)
	}
}

func TestMainRedBodySaysWhatItCouldNotRead(t *testing.T) {
	t.Parallel()

	f := &failedRun{cmd: "make app-lint", exit: 2, tail: "something broke\n", full: "something broke\n"}

	got := mainRedSection(f, nil)
	mustContain(t, "section", got, "No failed test or script error could be singled out", "something broke",
		"make target app-lint")

	mustContain(t, "no run", mainRedSection(nil, nil), "No failed command was kept")
}

func TestMainRedBodyListsUnfinishedPackages(t *testing.T) {
	t.Parallel()

	events := []byte(`{"Action":"start","Package":"m/a"}
{"Action":"start","Package":"m/b"}
{"Action":"start","Package":"m/c"}
{"Action":"pass","Package":"m/a"}
{"Action":"skip","Package":"m/c"}
{"Action":"run","Package":"m/b","Test":"TestX"}
`)

	if got := unfinishedPackages(events); len(got) != 1 || got[0] != "m/b" {
		t.Fatalf("unfinished %v", got)
	}

	mustContain(t, "section", mainRedSection(&failedRun{cmd: "make app-test", exit: 2, events: events, unfinished: unfinishedPackages(events)}, nil),
		"Packages that started and have no result: m/b")
}

package checks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// checksEnd is how the commands' run ends.
func checksEnd(ctx context.Context, r *Checks, i *tracker.Item, wt string, cmds []Cmd) tracker.End {
	end, _, _, _ := r.runChecks(ctx, i, wt, cmds, time.Minute) //nolint:dogsled // only the end

	return end
}

// eventLines is go test -json's lines for es.
func eventLines(t *testing.T, es ...testEvent) []byte {
	t.Helper()

	var sb strings.Builder

	for _, e := range es {
		b, err := json.Marshal(e)
		noErr(t, err)

		sb.Write(b)
		sb.WriteByte('\n')
	}

	return []byte(sb.String())
}

func TestLoggedFailures(t *testing.T) {
	t.Parallel()

	report, _ := failureReport(append(jsonFailure(t), eventLines(t,
		testEvent{Action: actFail, Package: "patrol/internal/web", Test: "TestLate"},
		testEvent{Action: actFail, Package: "patrol/internal/web"})...))
	tail := "--- FAIL: TestPlain (0.01s)\n    --- FAIL: TestPlain/sub (0.00s)\n--- FAIL: TestPlain/top (0.00s)\nFAIL\tpatrol/internal/bus\t0.1s\n"

	for _, c := range []struct {
		name, log string
		want      []string
	}{
		{"failureReport", "$ make app-test\n" + report + "\npackages with no result: patrol/internal/x\n", []string{"TestEarly", "TestLate"}},
		{"go test tail", tail, []string{"TestPlain"}},
		{"no failed test", "failed tests:\npatrol/internal/bus\n\nok", nil},
	} {
		if got := LoggedFailures(c.log); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// failedCLI is gotestsum's JSON of one failed test (and subtest) in patrol/internal/cli and a passed package.
func failedCLI(t *testing.T) []byte {
	t.Helper()

	const cli = "patrol/internal/cli"

	return eventLines(t,
		testEvent{Action: "output", Package: cli, Test: "TestEarly", Output: "--- FAIL: TestEarly (0.01s)\n"},
		testEvent{Action: "output", Package: cli, Test: "TestEarly", Output: "    early_test.go:9: boom\n"},
		testEvent{Action: "output", Package: cli, Test: "TestEarly/sub", Output: "    --- FAIL: TestEarly/sub (0.00s)\n"},
		testEvent{Action: "fail", Package: cli, Test: "TestEarly/sub"},
		testEvent{Action: "fail", Package: cli, Test: "TestEarly", Elapsed: 0.01},
		testEvent{Action: "output", Package: cli, Output: "FAIL\tpatrol/internal/cli\t0.4s\n"},
		testEvent{Action: "fail", Package: cli, Elapsed: 0.4},
		testEvent{Action: "pass", Package: "patrol/internal/web", Test: "TestOK", Elapsed: 0.1},
		testEvent{Action: "output", Package: "patrol/internal/web", Output: "ok  \tpatrol/internal/web\t0.2s\n"},
		testEvent{Action: "pass", Package: "patrol/internal/web", Elapsed: 0.2},
	)
}

func TestLogPassedSlowestTests(t *testing.T) {
	t.Parallel()

	es := make([]testEvent, 0, 22)

	for n := range 20 {
		es = append(es, testEvent{Action: "pass", Package: "p", Test: fmt.Sprintf("Test%02d", n), Elapsed: float64(n) / 10})
	}

	es = append(es, testEvent{Action: "pass", Package: "p", Test: "Test19/sub", Elapsed: 99}, testEvent{Action: "pass", Package: "p", Elapsed: 5})

	var (
		log strings.Builder
		run tracker.CheckRun
	)

	logPassed(&log, &Cmd{Argv: []string{"make", "app-test"}}, time.Second, "", &run, eventLines(t, es...), nil, nil)

	if len(run.Tests) != 15 || run.Tests[0].Test != "Test19" || run.Tests[14].Test != "Test05" {
		t.Fatalf("tests %+v", run.Tests)
	}

	if !slices.IsSortedFunc(run.Tests, func(a, b tracker.TestTime) int { return int(b.Seconds*1000) - int(a.Seconds*1000) }) {
		t.Errorf("tests not slowest first: %+v", run.Tests)
	}

	mustContain(t, "log", log.String(), "slowest: p Test19 1.9s\n", "slowest: p Test05 0.5s\n", "p run 5.0s\n")

	if strings.Contains(log.String(), "Test04") || strings.Contains(log.String(), "/sub") {
		t.Errorf("log %q", log.String())
	}
}

func TestSlowestTestsSkipCachedPackages(t *testing.T) {
	t.Parallel()

	events := eventLines(t,
		testEvent{Action: "pass", Package: "old", Test: "TestReplayed", Elapsed: 40},
		testEvent{Action: "output", Package: "old", Output: "ok  \told\t(cached)\n"},
		testEvent{Action: "pass", Package: "old"},
		testEvent{Action: "pass", Package: "p", Test: "TestA", Elapsed: 2},
		testEvent{Action: "pass", Package: "p", Test: "TestB", Elapsed: 1},
		testEvent{Action: "output", Package: "p", Output: "ok  \tp\t3.0s\n"},
		testEvent{Action: "pass", Package: "p", Elapsed: 3},
	)

	got := slowestTests(events, 2)
	want := []tracker.TestTime{{Pkg: "p", Test: "TestA", Seconds: 2}, {Pkg: "p", Test: "TestB", Seconds: 1}}

	if !slices.Equal(got, want) {
		t.Errorf("tests %+v, want %+v", got, want)
	}
}

func TestPackageTimesFromTrace(t *testing.T) {
	t.Parallel()

	trace, err := os.ReadFile("testdata/debug-trace.json")
	noErr(t, err)

	const (
		version = "patrol/internal/version"
		sock    = "patrol/internal/sock"
	)

	events := eventLines(t,
		testEvent{Action: "output", Package: version, Output: "ok  \tpatrol/internal/version\t0.234s\n"},
		testEvent{Action: "pass", Package: version, Elapsed: 0.234},
		testEvent{Action: "output", Package: sock, Output: "ok  \tpatrol/internal/sock\t0.2s\n"},
		testEvent{Action: "pass", Package: sock, Elapsed: 0.2},
		testEvent{Action: "output", Package: "patrol/internal/web", Output: "ok  \tpatrol/internal/web\t(cached)\n"},
		testEvent{Action: "pass", Package: "patrol/internal/web"},
		testEvent{Action: "skip", Package: "patrol/internal/none"},
	)

	got := packageTimes(events, trace)
	want := []tracker.PackageTime{
		{Pkg: version, Build: 0.033, Link: 0.109, Run: 0.234},
		{Pkg: sock, Build: 0.035, Link: 0.092, Run: 0.2},
	}

	if len(got) != len(want) {
		t.Fatalf("packages %+v, want %+v", got, want)
	}

	for k := range want {
		if got[k].Pkg != want[k].Pkg || got[k].Run != want[k].Run || got[k].Build < 0.03 || got[k].Build > 0.04 ||
			got[k].Link < 0.09 || got[k].Link > 0.11 {
			t.Errorf("package %d = %+v, want about %+v", k, got[k], want[k])
		}
	}
}

func TestPackageTimesBadTrace(t *testing.T) {
	t.Parallel()

	events := eventLines(t, testEvent{Action: "pass", Package: "p", Elapsed: 1.5})
	want := []tracker.PackageTime{{Pkg: "p", Run: 1.5}}

	for name, trace := range map[string][]byte{
		"missing":   nil,
		"garbled":   []byte("[\nnot json\n{\"name\":"),
		"unrelated": []byte("[\n{\"name\":\"load.loadPackageData p\",\"ph\":\"B\",\"ts\":1,\"tid\":0}\n,{\"name\":\"load.loadPackageData p\",\"ph\":\"E\",\"ts\":9,\"tid\":0}\n"),
	} {
		if got := packageTimes(events, trace); !slices.Equal(got, want) {
			t.Errorf("%s: packages %+v, want %+v", name, got, want)
		}
	}
}

func TestJSONTextFailedTests(t *testing.T) {
	t.Parallel()

	pkgs, ok := failedTests(jsonText(failedCLI(t)))
	if !ok || len(pkgs) != 1 || pkgs[0].pkg != "patrol/internal/cli" || !slices.Equal(pkgs[0].tests, []string{"TestEarly"}) {
		t.Errorf("failed tests %+v %v", pkgs, ok)
	}
}

func TestJSONTextInterleavedPackages(t *testing.T) {
	t.Parallel()

	out := func(pkg, line string) testEvent { return testEvent{Action: "output", Package: pkg, Output: line} }

	events := eventLines(t,
		out("cut", "--- FAIL: TestCut (0.00s)\n"),
		out("a", "--- FAIL: TestA1 (0.00s)\n"),
		out("b", "--- FAIL: TestB1 (0.00s)\n"),
		out("a", "--- FAIL: TestA2 (0.00s)\n"),
		out("b", "FAIL\tb\t0.1s\n"),
		testEvent{Action: "fail", Package: "b"},
		out("a", "FAIL\ta\t0.2s\n"),
		testEvent{Action: "fail", Package: "a"},
	)

	text := jsonText(events)
	if !strings.HasSuffix(text, "--- FAIL: TestCut (0.00s)\n") {
		t.Errorf("the unended package is not last: %q", text)
	}

	pkgs, ok := failedTests(text)
	want := []failedPkg{{pkg: "b", tests: []string{"TestB1"}}, {pkg: "a", tests: []string{"TestA1", "TestA2"}}}

	if !ok || !slices.EqualFunc(pkgs, want, func(a, b failedPkg) bool { return a.pkg == b.pkg && slices.Equal(a.tests, b.tests) }) {
		t.Errorf("failed tests %+v %v, want %+v", pkgs, ok, want)
	}
}

func TestJSONTextBuildFail(t *testing.T) {
	t.Parallel()

	events := eventLines(t,
		testEvent{Action: "output", Package: "p", Output: "p.go:3:1: syntax error\n"},
		testEvent{Action: "fail", Package: "p", FailedBuild: "p"},
	)

	if pkgs, ok := failedTests(jsonText(events)); ok {
		t.Errorf("a build failure names %+v", pkgs)
	}
}

func TestJSONTextPanic(t *testing.T) {
	t.Parallel()

	events := eventLines(t,
		testEvent{Action: "output", Package: "p", Output: "panic: boom\n"},
		testEvent{Action: "output", Package: "p", Output: "FAIL\tp\t0.1s\n"},
		testEvent{Action: "fail", Package: "p", Elapsed: 0.1},
	)

	pkgs, ok := failedTests(jsonText(events))
	if !ok || len(pkgs) != 1 || pkgs[0].pkg != "p" || len(pkgs[0].tests) != 0 {
		t.Errorf("failed tests %+v %v", pkgs, ok)
	}
}

func TestChecksFlakyUnderGotestsum(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)
	rerun := r.Exec
	events := failedCLI(t)

	r.Exec = func(ctx context.Context, dir string, argv []string, out io.Writer) (int, error) {
		if argv[0] != "make" {
			return rerun(ctx, dir, argv, out)
		}

		noErr(t, os.WriteFile(testFilesOf(ctx).json, events, 0o600))

		return 2, nil
	}

	end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), makeCmds("app-test"), time.Minute)
	if end.Result != tracker.ResPassed || !slices.Equal(end.Output.Flaky, []string{"TestEarly"}) {
		t.Fatalf("end %+v", end)
	}

	mustContain(t, "body", issueBody(t, r, "Make TestEarly stable under load"), "--- FAIL: TestEarly", "early_test.go:9: boom")
}

func TestRunChecksKeepsTestTimes(t *testing.T) {
	t.Parallel()

	trace, err := os.ReadFile("testdata/debug-trace.json")
	noErr(t, err)

	events := eventLines(t,
		testEvent{Action: "pass", Package: "patrol/internal/sock", Test: "TestSlow", Elapsed: 0.15},
		testEvent{Action: "output", Package: "patrol/internal/sock", Output: "ok  \tpatrol/internal/sock\t0.2s\n"},
		testEvent{Action: "pass", Package: "patrol/internal/sock", Elapsed: 0.2},
	)

	r, _, _ := newChecks(t)
	r.Exec = func(ctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		f := testFilesOf(ctx)
		noErr(t, os.WriteFile(f.json, events, 0o600))
		noErr(t, os.WriteFile(f.trace, trace, 0o600)) //nolint:gosec // a temp dir path

		return 0, nil
	}

	end := checksEnd(t.Context(), r, nil, "/w", makeCmds("app-test"))
	if end.Result != tracker.ResPassed {
		t.Fatalf("end %+v", end)
	}

	run := end.Output.Runs[0]
	if len(run.Tests) != 1 || run.Tests[0].Test != "TestSlow" || len(run.Packages) != 1 || run.Packages[0].Build == 0 ||
		run.Packages[0].Link == 0 || run.Packages[0].Run != 0.2 {
		t.Errorf("run %+v", run)
	}

	mustContain(t, "log", end.Output.Log, "slowest: patrol/internal/sock TestSlow 0.1s", "patrol/internal/sock build ", " link ", " run 0.2s")
}

func TestVitestFiles(t *testing.T) {
	t.Parallel()

	data := []byte(`[{"file":"a","duration":5},{"file":"b","duration":30},{"file":"c","duration":10}]`)

	got := vitestFiles(data)
	if len(got) != 3 || got[0].File != "b" || got[1].File != "c" || got[2].File != "a" {
		t.Errorf("files %+v", got)
	}

	if got := vitestFiles([]byte("not json")); got != nil {
		t.Errorf("bad json gave %+v", got)
	}
}

func TestRunChecksKeepsVitestTimes(t *testing.T) {
	t.Parallel()

	data := []byte(`[{"file":"src/a.test.ts","environment":900,"collect":300,"tests":50,"duration":1300}]`)

	r, _, _ := newChecks(t)
	r.Exec = func(ctx context.Context, _ string, _ []string, out io.Writer) (int, error) {
		noErr(t, os.WriteFile(testFilesOf(ctx).vitest, data, 0o600))

		_, err := io.WriteString(out, "   Duration  4.1s (transform 1s)\n")
		noErr(t, err)

		return 0, nil
	}

	end := checksEnd(t.Context(), r, nil, "/w", makeCmds("app-test"))

	run := end.Output.Runs[0]
	if len(run.Files) != 1 || run.Files[0].Environment != 900 {
		t.Errorf("run %+v", run)
	}

	mustContain(t, "log", end.Output.Log, "Duration  4.1s", "vitest slowest: src/a.test.ts environment 900ms collect 300ms tests 50ms")
}

func TestRunChecksKeepsEveryVitestFile(t *testing.T) {
	t.Parallel()

	files := make([]string, 0, 12)

	for n := range 12 {
		files = append(files, fmt.Sprintf(`{"file":"src/f%02d.test.ts","environment":1,"collect":1,"tests":1,"duration":%d}`, n, 10+n))
	}

	data := []byte("[" + strings.Join(files, ",") + "]")

	r, _, _ := newChecks(t)
	r.Exec = func(ctx context.Context, _ string, _ []string, out io.Writer) (int, error) {
		noErr(t, os.WriteFile(testFilesOf(ctx).vitest, data, 0o600))

		_, err := io.WriteString(out, "   Duration  4.1s\n")
		noErr(t, err)

		return 0, nil
	}

	end := checksEnd(t.Context(), r, nil, "/w", makeCmds("app-test"))

	if got := len(end.Output.Runs[0].Files); got != 12 {
		t.Errorf("the run keeps %d files, want 12", got)
	}

	if got := strings.Count(end.Output.Log, "vitest slowest:"); got != slowFiles {
		t.Errorf("the log names %d files, want %d", got, slowFiles)
	}
}

func TestFailedLines(t *testing.T) {
	t.Parallel()

	ev := func(action, pkg, test string) testEvent { return testEvent{Action: action, Package: pkg, Test: test} }
	dropped := []testEvent{
		ev("start", "ok", ""), ev("run", "ok", "TestOK"), ev("pass", "ok", "TestOK"), ev("pass", "ok", ""),
		ev("start", "none", ""), ev("skip", "none", ""),
		ev("run", "bad", "TestPass"), ev("pass", "bad", "TestPass"),
		ev("run", "bad", "TestSkip"), ev("skip", "bad", "TestSkip"),
		ev("run", "bad", "TestBad/ok"), ev("pass", "bad", "TestBad/ok"),
	}
	kept := []testEvent{
		ev("start", "bad", ""), ev("run", "bad", "TestBad"), ev("run", "bad", "TestBad/sub"),
		ev("fail", "bad", "TestBad/sub"), ev("fail", "bad", "TestBad"),
		ev("run", "bad", "TestFlaky"), ev("fail", "bad", "TestFlaky"), ev("run", "bad", "TestFlaky"), ev("pass", "bad", "TestFlaky"),
		ev("fail", "bad", ""),
		ev("start", "hung", ""), ev("run", "hung", "TestAgain"), ev("pass", "hung", "TestAgain"), ev("run", "hung", "TestAgain"),
		ev("run", "hung", "TestHung"),
		ev("build-output", "", ""),
	}

	const noise = "not json\n"

	want := string(eventLines(t, kept...)) + noise
	got := failedLines(append(append(eventLines(t, dropped...), eventLines(t, kept...)...), noise...))

	if string(got) != want {
		t.Errorf("failedLines =\n%swant\n%s", got, want)
	}

	if got = failedLines(eventLines(t, dropped[:6]...)); got != nil {
		t.Errorf("failedLines of passed events = %q, want nil", got)
	}
}

func TestSavedTestJSONHoldsFailuresOnly(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	passed := eventLines(t, testEvent{Action: actOutput, Package: "good", Output: "good-marker\n"},
		testEvent{Action: actPass, Package: "good"})
	failed := eventLines(t, testEvent{Action: actOutput, Package: "bad", Output: "bad-marker\n"},
		testEvent{Action: actFail, Package: "bad"})
	events := slices.Concat(passed, failed)

	r.Exec = func(ctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		noErr(t, os.WriteFile(testFilesOf(ctx).json, events, 0o600))

		return 1, nil
	}
	saved := func(pattern string) []string {
		files, err := filepath.Glob(filepath.Join(r.paths.Work, "issues", "flaky", pattern))
		noErr(t, err)

		return files
	}

	checksEnd(t.Context(), r, nil, t.TempDir(), makeCmds("app-test"))

	logs, jsons := saved("checks-*.log"), saved("checks-*.json")
	if len(logs) != 1 || len(jsons) != 1 {
		t.Fatalf("saved %v and %v, want one of each", logs, jsons)
	}

	mustContain(t, "saved output", fileText(t, logs[0]), "good-marker", "bad-marker")

	idle := &idleError{signalled: []int{1}}
	noErr(t, idle.write(t.TempDir(), &Cmd{Argv: []string{"go", "test"}}, events))
	mustContain(t, "idle dump", fileText(t, idle.stacks), "good-marker", "bad-marker")

	for _, path := range []string{jsons[0], idle.testJSON} {
		if text := fileText(t, path); !strings.Contains(text, "bad-marker") || strings.Contains(text, "good-marker") {
			t.Errorf("%s holds %q, want the failed package only", path, text)
		}
	}

	events = passed

	checksEnd(t.Context(), r, nil, t.TempDir(), makeCmds("app-test"))

	if logs, jsons = saved("checks-*.log"), saved("checks-*.json"); len(logs) != 2 || len(jsons) != 1 {
		t.Errorf("saved %v and %v, want no test JSON of passed events", logs, jsons)
	}
}

func TestCheckEnvTestFiles(t *testing.T) {
	t.Parallel()

	files := testFiles{json: "/d/test.json", trace: "/d/trace.json", vitest: "/d/vitest.json", ui: "/d/ui.json"}

	got := checkEnv([]string{"GOMAXPROCS=2"}, files, 4, 4, nil)
	for _, want := range []string{
		"PATROL_TEST_JSON=/d/test.json", "PATROL_TEST_TRACE=/d/trace.json", "PATROL_VITEST_JSON=/d/vitest.json",
		"PATROL_UI_STEPS_JSON=/d/ui.json",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("env %v lacks %s", got, want)
		}
	}

	for _, kv := range checkEnv([]string{"A=1"}, testFiles{}, 4, 4, nil) {
		if strings.HasPrefix(kv, "PATROL_TEST_") && !strings.HasPrefix(kv, "PATROL_TEST_SLACK=") ||
			strings.HasPrefix(kv, "PATROL_UI_STEPS_JSON=") {
			t.Errorf("env holds %s without files", kv)
		}
	}
}

func TestCheckEnvHostCaches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	caches, err := proc.HostCacheVars(proc.ChecksCaches)
	noErr(t, err)

	root, err := proc.HostCacheRoot()
	noErr(t, err)

	got := ""

	for _, kv := range checkEnv([]string{"GOCACHE=/shared", "A=1"}, testFiles{}, 4, 4, caches) {
		if v, ok := strings.CutPrefix(kv, "GOCACHE="); ok {
			got = v
		}
	}

	if want := filepath.Join(root, string(proc.ChecksCaches), "go-build"); got != want {
		t.Errorf("GOCACHE = %q, want %q", got, want)
	}
}

func TestChecksKeepUIScripts(t *testing.T) {
	t.Parallel()

	good := `[{"script":"typecheck","seconds":12.5,"peak_mib":800},{"script":"test","seconds":3}]`
	want := []tracker.ScriptRun{{Script: "typecheck", Seconds: 12.5, PeakMiB: 800}, {Script: "test", Seconds: 3}}
	related := []Cmd{{Argv: []string{"make", "-C", "/w", "UI_RELATED=src/a.ts", "ui-check"}}}

	for _, tc := range []struct {
		name, file string
		exit       int
		cmds       []Cmd
		want       []tracker.ScriptRun
	}{
		{"passed", good, 0, makeCmds("ui-check"), want},
		{"failed related", good, 2, related, want},
		{"missing file", "", 0, makeCmds("ui-check"), nil},
		{"bad JSON", "[{", 2, makeCmds("ui-check"), nil},
	} {
		r, _, _ := newChecks(t)
		r.Exec = func(ctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
			if tc.file != "" {
				noErr(t, os.WriteFile(testFilesOf(ctx).ui, []byte(tc.file), 0o600))
			}

			return tc.exit, nil
		}

		end := checksEnd(t.Context(), r, nil, "/w", tc.cmds)
		if got := end.Output.Runs[0].Scripts; !slices.Equal(got, tc.want) {
			t.Errorf("%s: scripts %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

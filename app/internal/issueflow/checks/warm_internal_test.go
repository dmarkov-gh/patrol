package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/queue"
	"patrol/internal/tracker"
)

// warmRunner is checks whose main has the split check targets; exit is what app-test exits with.
func warmRunner(t *testing.T, exit func() int) (r *Checks, ran *[]string) {
	t.Helper()

	r, _, root := newChecks(t)
	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")

	var got []string

	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		got = append(got, argv[len(argv)-1])

		if argv[len(argv)-1] == "app-test" || argv[0] == "go" {
			if n := exit(); n != 0 {
				fmt.Fprint(out, earlyFail)

				return n, nil
			}
		}

		return 0, nil
	}

	return r, &got
}

func mainLines(t *testing.T, r *Checks) []string {
	t.Helper()

	feed, err := r.t.Feed(t.Context(), 0, 0, 100)
	noErr(t, err)

	var out []string

	for k := range feed {
		if feed[k].Kind == tracker.EventMainRun {
			out = append(out, feed[k].Text)
		}
	}

	return out
}

// patrolNotes are the bodies of issue id's comments, each patrol's and none awaiting an answer.
func patrolNotes(t *testing.T, r *Checks, id int64) []string {
	t.Helper()

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	if un := tracker.Unanswered(cs); len(un) != 0 {
		t.Fatalf("patrol comments await an answer: %+v", un)
	}

	out := make([]string, 0, len(cs))

	for _, c := range cs {
		if c.Author != tracker.RolePatrol {
			t.Fatalf("comment by %q: %q", c.Author, c.Body)
		}

		out = append(out, c.Body)
	}

	return out
}

func TestWarmMainFlakyUnderGotestsum(t *testing.T) {
	t.Parallel()

	r, _ := warmRunner(t, func() int { return 0 })
	rerun := r.Exec
	events := failedCLI(t)

	r.Exec = func(ctx context.Context, dir string, argv []string, out io.Writer) (int, error) {
		if argv[len(argv)-1] != "app-test" {
			return rerun(ctx, dir, argv, out)
		}

		noErr(t, os.WriteFile(testFilesOf(ctx).json, events, 0o600))

		return 2, nil
	}

	r.warmStart(t.Context(), false)
	r.flights.Wait()

	mustContain(t, "body", issueBody(t, r, "Make TestEarly stable under load"), "--- FAIL: TestEarly", "early_test.go:9: boom")
}

func TestWarmMainSleptFilesNoFlakyIssue(t *testing.T) {
	t.Parallel()

	runs := 0
	r, _ := warmRunner(t, func() int {
		// The first run is app-test, the next its rerun.
		runs++
		if runs == 1 {
			return 1
		}

		return 0
	})
	r.Slept = func(time.Time) time.Duration { return time.Minute }

	r.warmStart(t.Context(), false)
	r.flights.Wait()

	if titles := issueTitles(t, r); len(titles) != 0 {
		t.Errorf("open issues %q", titles)
	}

	if lines := mainLines(t, r); len(lines) != 1 || !strings.Contains(lines[0], "checks passed") ||
		!strings.Contains(lines[0], "app-test (1m0s)") {
		t.Errorf("main events %q", lines)
	}
}

func TestWarmMainRunsOncePerHead(t *testing.T) {
	t.Parallel()

	r, ran := warmRunner(t, func() int { return 0 })

	r.warmStart(t.Context(), false)
	r.flights.Wait()
	r.warmStart(t.Context(), false)
	r.flights.Wait()

	if !slices.Equal(*ran, []string{"app-vet", "app-test", "app-lint"}) {
		t.Errorf("ran %q: want app's checks once", *ran)
	}

	if lines := mainLines(t, r); len(lines) != 1 || !strings.Contains(lines[0], "checks passed") {
		t.Errorf("main events %q", lines)
	}
}

func TestWarmMainFailureMarksMainRed(t *testing.T) {
	t.Parallel()

	r, _ := warmRunner(t, func() int { return 1 })

	r.warmStart(t.Context(), false)
	r.flights.Wait()

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{mainRedTitle + "TestEarly"}) {
		t.Errorf("open issues %q", titles)
	}

	head, err := r.host.MainHead(t.Context())
	noErr(t, err)

	if red := r.mainReds[head+" TestEarly"]; !slices.Equal(red.names, []string{"TestEarly"}) {
		t.Errorf("blame's answer for main %q: %q", head, red.names)
	}

	if lines := mainLines(t, r); len(lines) != 1 || !strings.Contains(lines[0], "checks failed") {
		t.Errorf("main events %q", lines)
	}

	list, err := r.t.List(t.Context(), tracker.Filter{States: tracker.OpenStates()})
	noErr(t, err)

	if len(list) != 1 {
		t.Fatalf("open issues %d", len(list))
	}

	mustContain(t, "main-red body", list[0].Body, "Failed command: `", "Commands of the run:")

	comments := patrolNotes(t, r, list[0].ID)
	mustContain(t, "comment", strings.Join(comments, "\n"), "(`patrol.main-checked`)", "scripts/patrol record show event ")
}

func TestWarmMainUIFlaky(t *testing.T) {
	t.Parallel()

	r, _, root := newChecks(t)
	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\n"+uiPartsMakefile)
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")

	var ran []string

	r.Exec = func(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
		ran = append(ran, argv[len(argv)-1])

		if argv[len(argv)-1] != "ui-check" {
			return 0, nil
		}

		noErr(t, os.WriteFile(testFilesOf(ctx).vitest, []byte(`[{"file":"src/a.test.ts","failed":true}]`), 0o600))
		fmt.Fprint(out, "failed steps: test\nmake: *** [ui-check] Error 1\n")

		return 2, nil
	}

	r.warmStart(t.Context(), true)
	r.flights.Wait()

	if want := []string{"app-vet", "app-test", "app-lint", "ui-types", "ui-check", "src/a.test.ts", "ui-bundle"}; !slices.Equal(ran, want) {
		t.Errorf("ran %q, want %q", ran, want)
	}

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{flakyUITitle}) {
		t.Errorf("open issues %q", titles)
	}

	if flaky := mainFlaky(t, r); !slices.Equal(flaky, []string{"src/a.test.ts"}) {
		t.Errorf("main-checked flaky %q", flaky)
	}
}

func TestWarmRunTakesStepShare(t *testing.T) {
	t.Parallel()

	var r *Checks

	got := map[string]int{}
	r, _ = splitWarmRunner(t, func(ctx context.Context, last string, out io.Writer) (int, error) {
		argv := []string{"make", "-C", "wt", last}

		switch last {
		case "go":
			argv = []string{"go", "test"}
		case "src/a.test.ts":
			argv = uiArgv("wt", []string{last})
		}

		got[last] = r.checkCPUs(ctx, argv)

		switch last {
		case "app-test":
			fmt.Fprint(out, earlyFail)

			return 2, nil
		case "ui-check":
			noErr(t, os.WriteFile(testFilesOf(ctx).vitest, []byte(`[{"file":"src/a.test.ts","failed":true}]`), 0o600))
			fmt.Fprint(out, "failed steps: test\nmake: *** [ui-check] Error 1\n")

			return 2, nil
		}

		return 0, nil
	})
	r.e.Levels().Parallel = 6
	r.e.Levels().Steps = map[string]queue.Step{tracker.StepChecks: {Parallel: 1}}

	step, checks := r.e.Levels().StepCPUs(runtime.NumCPU()), r.e.Levels().ChecksCPUs(runtime.NumCPU(), 1)

	r.warmStart(t.Context(), true)
	r.flights.Wait()

	part := commandCPUs(checks, vetTarget)

	want := map[string]int{
		"app-vet": part, "app-test": commandCPUs(checks, appTestTarget), "go": part,
		"app-lint": commandCPUs(checks, appTestTarget),
		"ui-types": step, "ui-check": step, "src/a.test.ts": step, "ui-bundle": step,
	}
	if !maps.Equal(got, want) {
		t.Errorf("warm run shares %v, want %v", got, want)
	}

	uiPart := commandCPUs(checks, uiCheckTarget)

	for _, tc := range []struct {
		argv []string
		want int
	}{{[]string{"make", "-C", "wt", uiCheckTarget}, uiPart}, {uiArgv("wt", []string{"src/a.test.ts"}), part}} {
		if n := r.checkCPUs(t.Context(), tc.argv); n != tc.want {
			t.Errorf("unmarked %q takes %d cores, want %d", tc.argv, n, tc.want)
		}
	}

	checkShareInEnv(t, r, step, uiPart)
}

// checkShareInEnv runs a real ui-check, marked and not, and reads the share it got.
func checkShareInEnv(t *testing.T, r *Checks, step, checks int) {
	t.Helper()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make")
	}

	r.Exec = r.RunArgv
	dir := t.TempDir()
	put(t, filepath.Join(dir, "Makefile"), "ui-check:\n\t@echo $$PATROL_CPUS\n")

	for _, tc := range []struct {
		ctx  context.Context //nolint:containedctx // the case's input
		want int
	}{{withWarmRun(t.Context()), step}, {t.Context(), checks}} {
		var out strings.Builder

		exit, err := r.checkExec(tc.ctx, dir, []string{"make", "-C", dir, "ui-check"}, &out)
		noErr(t, err)

		// make may print its own diagnostics (a sandbox refuses its xcrun cache) before the recipe's line.
		lines := strings.Fields(out.String())
		got := ""

		if len(lines) > 0 {
			got = lines[len(lines)-1]
		}

		if exit != 0 || got != strconv.Itoa(tc.want) {
			t.Errorf("exit %d, PATROL_CPUS %q, want %d", exit, got, tc.want)
		}
	}
}

// splitWarmRunner is checks whose main has the split app and page targets; run is what each command does, by its last
// word.
func splitWarmRunner(t *testing.T, run func(ctx context.Context, last string, out io.Writer) (int, error)) (r *Checks, ran *[]string) {
	t.Helper()

	r, _, root := newChecks(t)
	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\n"+uiPartsMakefile)
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")

	var got []string

	r.Exec = func(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
		last := argv[len(argv)-1]
		if argv[0] == "go" {
			last = "go"
		}

		got = append(got, last)

		return run(ctx, last, out)
	}

	return r, &got
}

type warmFail func(ctx context.Context, last string, out io.Writer) (int, error)

// onCommand runs fail for the command named last, and passes any other.
func onCommand(last string, fail warmFail) warmFail {
	return func(ctx context.Context, got string, out io.Writer) (int, error) {
		if got != last {
			return 0, nil
		}

		return fail(ctx, got, out)
	}
}

func cutRun(ctx context.Context, _ string, _ io.Writer) (int, error) {
	engine.MarkCut(ctx)

	return 1, nil
}

func blockedRun(context.Context, string, io.Writer) (int, error) { return 0, io.ErrClosedPipe }

func redRun(context.Context, string, io.Writer) (int, error) { return 2, nil }

// appRed fails app-test and the go rerun of its failed test.
func appRed(_ context.Context, last string, out io.Writer) (int, error) {
	if last != "app-test" && last != "go" {
		return 0, nil
	}

	fmt.Fprint(out, earlyFail)

	return 1, nil
}

func TestWarmMainRepeatsUnfinishedUI(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		first bool
		fail  warmFail
		again bool
	}{
		{"cut", true, onCommand("ui-check", cutRun), true},
		{"blocked", true, onCommand("ui-check", blockedRun), true},
		{"app failed", true, appRed, true},
		{"app only", false, onCommand("", redRun), true},
		{"ui failed", true, onCommand("ui-check", redRun), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			checkNextWarm(t, tc.first, tc.fail, tc.again)
		})
	}
}

// checkNextWarm warms with first and fail, then once more all passing, asking for the page only if the first did not;
// again says that second run runs the page's commands.
func checkNextWarm(t *testing.T, first bool, fail warmFail, again bool) {
	t.Helper()

	healed := false
	r, ran := splitWarmRunner(t, func(ctx context.Context, last string, out io.Writer) (int, error) {
		if healed {
			return 0, nil
		}

		return fail(ctx, last, out)
	})

	r.warmStart(t.Context(), first)
	r.flights.Wait()

	if r.warmDue || r.warmUI != (first && again) {
		t.Fatalf("due %t, page owed %t", r.warmDue, r.warmUI)
	}

	healed, *ran = true, nil

	r.QueueWarm(!first)
	r.Next(t.Context())
	r.flights.Wait()

	pageCmds := []string{"ui-types", "ui-check", "ui-bundle"}
	got := slices.DeleteFunc(slices.Clone(*ran), func(c string) bool { return !slices.Contains(pageCmds, c) })

	var want []string
	if again {
		want = pageCmds
	}

	if !slices.Equal(got, want) || r.warmUI {
		t.Errorf("page commands %q, want %q; still owed %t", got, want, r.warmUI)
	}
}

func TestWarmMainUIAcrossRestart(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		first warmFail
		again bool
	}{
		{"passed", onCommand("", redRun), false},
		{"ui failed", onCommand("ui-check", redRun), false},
		{"cut", onCommand("ui-check", cutRun), true},
		{"blocked", onCommand("ui-check", blockedRun), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			checkRestartWarm(t, tc.first, tc.again)
		})
	}
}

// checkRestartWarm starts with first and no stored result, restarts all passing, again saying that this runs the page's
// commands, then restarts after a commit outside ui/ and after one under it.
func checkRestartWarm(t *testing.T, first warmFail, again bool) {
	t.Helper()

	run := first
	r, ran := splitWarmRunner(t, func(ctx context.Context, last string, out io.Writer) (int, error) {
		return run(ctx, last, out)
	})
	root := r.paths.Root
	commit := func(path string) {
		put(t, filepath.Join(root, path), "x\n")
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", path)
	}
	app := []string{"app-vet", "app-test", "app-lint"}
	all := slices.Concat(app, []string{"ui-types", "ui-check", "ui-bundle"})
	restart := func(step string, want []string) {
		t.Helper()

		r.warmed, r.warmDue, r.warmUI = map[string]bool{}, false, false
		*ran = nil

		r.QueueWarm(false)
		r.Next(t.Context())
		r.flights.Wait()

		if !slices.Equal(*ran, want) {
			t.Errorf("%s: ran %q, want %q", step, *ran, want)
		}
	}

	commit("ui/a.ts")

	r.QueueWarm(false)
	r.Next(t.Context())
	r.flights.Wait()

	if !slices.Contains(*ran, "ui-check") {
		t.Fatalf("first start ran %q, want the page's", *ran)
	}

	run = onCommand("", redRun)

	want := app
	if again {
		want = all
	}

	restart("restart", want)
	commit("notes.txt")
	restart("commit outside ui/", app)
	commit("ui/b.ts")
	restart("ui/ commit", all)
}

func TestWarmMainWithoutModules(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		fail   warmFail
		report string
		issues []string
	}{
		{"app passed", onCommand("", redRun), "checks blocked in 0s: modules: ", nil},
		{"app failed", appRed, "checks failed", []string{mainRedTitle + "TestEarly"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, ran := splitWarmRunner(t, tc.fail)
			put(t, filepath.Join(r.paths.Root, "ui", "package.json"), "{}\n")
			git(t, r.paths.Root, "add", "-A")
			git(t, r.paths.Root, "commit", "-q", "-m", "page")

			stubOf(r).modules = func(context.Context, string) error { return io.ErrClosedPipe }

			r.warmStart(t.Context(), true)
			r.flights.Wait()

			if !slices.Contains(*ran, "app-test") || slices.Contains(*ran, "ui-types") || r.warmDue || !r.warmUI {
				t.Errorf("ran %q, due %t, page owed %t", *ran, r.warmDue, r.warmUI)
			}

			if titles := issueTitles(t, r); !slices.Equal(titles, tc.issues) {
				t.Errorf("open issues %q, want %q", titles, tc.issues)
			}

			lines := mainLines(t, r)
			if len(lines) != 1 {
				t.Fatalf("main events %q", lines)
			}

			mustContain(t, "main event", lines[0], tc.report)
		})
	}
}

func TestMainClearedSignalledUIRerun(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	killed := &signalledError{line: "signal: killed"}
	r.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 1, killed }

	cleared, err := r.mainCleared(t.Context(), t.TempDir(), "failed steps: test\n", nil, []string{"src/a.test.ts"})
	if len(cleared) != 0 || !errors.Is(err, killed) {
		t.Errorf("cleared %q, %v", cleared, err)
	}
}

const fullLintCmd = lintAllVar + " " + fullLintTarget

// lintRunner is checks whose main has the full lint's target; ran holds each command, the full lint's with its
// variable, and exit is what the full lint exits with.
func lintRunner(t *testing.T, exit int) (r *Checks, ran *[]string) {
	t.Helper()

	r, _, root := newChecks(t)
	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\napp-lint-go:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")

	var got []string

	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		if argv[len(argv)-1] != fullLintTarget {
			got = append(got, argv[len(argv)-1])

			return 0, nil
		}

		got = append(got, strings.Join(argv[len(argv)-2:], " "))

		return exit, nil
	}

	return r, &got
}

// landProven commits path to main as a head a land proved, queues its warm run and moves the checks until idle.
func landProven(t *testing.T, r *Checks, path string) (head string) {
	t.Helper()

	root := r.paths.Root
	put(t, filepath.Join(root, path), "x\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", path)
	head = git(t, root, "rev-parse", "main")
	noErr(t, r.t.SetWarmGoHead(t.Context(), head))

	r.QueueWarm(false)
	moveWarm(t, r)

	return head
}

// moveWarm moves main's runs twice: the warm run, then the full lint it kept waiting.
func moveWarm(t *testing.T, r *Checks) {
	t.Helper()

	for range 2 {
		r.Next(t.Context())
		r.flights.Wait()
	}
}

// passHour moves the full lint's last counted start an hour back.
func passHour(t *testing.T, r *Checks) {
	t.Helper()

	head, at, err := r.t.WarmLint(t.Context())
	noErr(t, err)
	noErr(t, r.t.SetWarmLint(t.Context(), head, at-int64(lintEvery.Seconds())))
}

func TestFullLintOncePerHour(t *testing.T) {
	t.Parallel()

	r, ran := lintRunner(t, 0)
	ctx := t.Context()
	linted := func(r *Checks, step, head string, runs int) {
		t.Helper()

		got, _, err := r.t.WarmLint(ctx)
		noErr(t, err)

		if got != head || !slices.Equal(*ran, slices.Repeat([]string{fullLintCmd}, runs)) {
			t.Errorf("%s: linted %q, want %q; ran %q, want %d full lints", step, got, head, *ran, runs)
		}
	}

	first := landProven(t, r, "a.txt")
	linted(r, "first land", first, 1)

	landProven(t, r, "b.txt")
	newest := landProven(t, r, "c.txt")
	linted(r, "within the hour", first, 1)

	passHour(t, r)
	moveWarm(t, r)
	linted(r, "after the hour", newest, 2)

	root := r.paths.Root
	put(t, filepath.Join(root, "d.txt"), "x\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "d")

	next := rebuilt(r)

	moveWarm(t, next)
	linted(next, "restart within the hour", newest, 2)

	passHour(t, next)
	moveWarm(t, next)
	linted(next, "restart after the hour", git(t, root, "rev-parse", "main"), 3)
}

func TestFullLintRedFilesMainFix(t *testing.T) {
	t.Parallel()

	r, ran := lintRunner(t, 2)
	head := landProven(t, r, "a.txt")

	passHour(t, r)
	r.QueueWarm(false)
	moveWarm(t, r)

	got, _, err := r.t.WarmLint(t.Context())
	noErr(t, err)

	if got != head || !slices.Equal(*ran, []string{fullLintCmd}) {
		t.Errorf("linted %q, want %q; ran %q, want one full lint", got, head, *ran)
	}

	if lines := mainLines(t, r); len(lines) != 1 || !strings.Contains(lines[0], "checks failed") {
		t.Errorf("main events %q", lines)
	}

	if titles := issueTitles(t, r); len(titles) != 1 || !strings.HasPrefix(titles[0], mainRedTitle) {
		t.Errorf("open issues %q, want main's fix", titles)
	}
}

// mainFlaky is the flaky list of the last main-checked event.
func mainFlaky(t *testing.T, r *Checks) []string {
	t.Helper()

	feed, err := r.t.Feed(t.Context(), 0, 0, 100)
	noErr(t, err)

	var flaky []string

	for k := range feed {
		if feed[k].Kind != tracker.EventMainRun {
			continue
		}

		var p struct {
			Flaky []string `json:"flaky"`
		}

		noErr(t, json.Unmarshal(feed[k].Payload, &p))

		flaky = p.Flaky
	}

	return flaky
}

// signalledWarmRunner is a warm runner whose app-test a foreign signal ends, or with rerun the rerun of its failed test;
// it counts app-test's runs.
func signalledWarmRunner(t *testing.T, rerun bool) (r *Checks, appTests *int) {
	t.Helper()

	r, _ = warmRunner(t, func() int { return 0 })
	runs := 0
	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		switch {
		case argv[0] == "go":
			return 1, &signalledError{line: "signal: killed"}
		case argv[len(argv)-1] != "app-test":
			return 0, nil
		}

		runs++

		fmt.Fprint(out, earlyFail)

		if rerun {
			return 2, nil
		}

		return 2, &signalledError{line: "make: *** [app-test] Terminated: 15"}
	}

	return r, &runs
}

func TestMainChecksSignalledRerun(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		rerun  bool
		report string
	}{
		{"the run", false, signalledWhy + "make "},
		{"the rerun", true, signalledWhy + "the rerun of the failed tests: signal: killed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, runs := signalledWarmRunner(t, tc.rerun)

			r.warmStart(t.Context(), false)
			r.flights.Wait()

			if !r.warmDue {
				t.Fatal("the signalled run was not queued again")
			}

			r.Next(t.Context())
			r.flights.Wait()

			if r.warmDue || *runs != 2 || len(r.warmed)+len(r.mainReds) != 0 {
				t.Errorf("due %t, %d runs, warmed %v, cached %v", r.warmDue, *runs, r.warmed, r.mainReds)
			}

			if titles := issueTitles(t, r); len(titles) != 0 {
				t.Errorf("issues %q, want none", titles)
			}

			lines := mainLines(t, r)
			if len(lines) == 0 {
				t.Fatal("no main events")
			}

			mustContain(t, "main event", lines[0], "checks blocked", tc.report)
		})
	}
}

func TestWarmMainFlakyTestRunsOn(t *testing.T) {
	t.Parallel()

	n := 0
	r, ran := warmRunner(t, func() int {
		n++

		return max(2-n, 0)
	})

	beside, _ := startedStep(t, r, tracker.StepCode, tracker.RolePatrol)

	r.warmStart(t.Context(), false)
	r.flights.Wait()

	if titles := issueTitles(t, r); !slices.Contains(titles, "Make TestEarly stable under load") || len(titles) != 2 {
		t.Errorf("open issues %q", titles)
	}

	body := issueBody(t, r, "Make TestEarly stable under load")
	mustContain(t, "body", body, fmt.Sprintf("- #%d issue, step code", beside),
		"- app-vet: ", "- app-test: ", "- app-lint: ", "Checks of main:\n- nothing overlapped")
	mustNotContain(t, "body", body, "- still running")

	head, err := r.host.MainHead(t.Context())
	noErr(t, err)
	mustContain(t, "body", body, "Checked HEAD: "+head+".")

	if !r.mainSince.IsZero() {
		t.Errorf("main still runs since %s", r.mainSince)
	}

	if (*ran)[len(*ran)-1] != "app-lint" {
		t.Errorf("ran %q: the checks after a flaky test did not run", *ran)
	}

	if flaky := mainFlaky(t, r); !slices.Equal(flaky, []string{"TestEarly"}) {
		t.Errorf("main-checked flaky %q", flaky)
	}
}

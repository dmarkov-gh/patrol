package checks

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// changeItem files an issue for a change and reads it back.
func changeItem(t *testing.T, r *Checks) tracker.Item {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a change"})
	noErr(t, err)

	item, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	return item
}

func TestQuickCommands(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()

	for _, f := range []string{"app/internal/a/a.go", "app/internal/b/b_test.go", "app/main.go", "ui/src/a.ts", "ui/src/a.css"} {
		noErr(t, os.MkdirAll(filepath.Dir(filepath.Join(wt, f)), 0o755))
		noErr(t, os.WriteFile(filepath.Join(wt, f), nil, 0o600))
	}

	ui := filepath.Join(wt, "ui")
	got := QuickCommands(wt, []string{
		"app/internal/b/b_test.go", "app/internal/a/a.go", "app/internal/gone/g.go", "app/main.go", "app/go.mod",
		"ui/src/a.ts", "ui/src/a.css", "ui/src/deleted.ts",
	})
	want := []Cmd{
		{Argv: []string{"make", "-C", wt, "app-vet", "app-lint", "PKGS=. ./internal/a ./internal/b"}},
		{Argv: []string{"npm", "--prefix", ui, "run", "lint:files", "--", "src/a.ts"}},
		{Argv: []string{"npm", "--prefix", ui, "run", "typecheck"}},
		{Argv: []string{"npm", "--prefix", ui, "run", "format:check"}},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("QuickCommands = %v, want %v", got, want)
	}

	docs := QuickCommands(wt, []string{"docs/a.md"})
	if len(docs) != 1 || docs[0].String() != "git -C "+wt+" diff --check main" {
		t.Errorf("QuickCommands(docs) = %v, want the whitespace check", docs)
	}

	for f, src := range map[string]string{
		"ui/src/x/k.test.tsx": "// patrol:quick\n",
		"ui/src/b.test.ts":    "// patrol:quick\n",
		"ui/src/plain.test.ts": `const s = '// patrol:quick'
`,
	} {
		noErr(t, os.MkdirAll(filepath.Dir(filepath.Join(wt, f)), 0o755))
		put(t, filepath.Join(wt, f), src)
	}

	marked := Cmd{Argv: []string{"npm", "--prefix", ui, "run", "test", "--", "src/b.test.ts", "src/x/k.test.tsx"}}

	if got := QuickCommands(wt, []string{"ui/src/a.css"}); !reflect.DeepEqual(got[len(got)-1], marked) {
		t.Errorf("QuickCommands(ui) = %v, want %v last", got, marked)
	}

	if got := QuickCommands(wt, []string{"docs/ui/kit.md"}); !reflect.DeepEqual(got, []Cmd{marked}) {
		t.Errorf("QuickCommands(docs/ui) = %v, want %v", got, marked)
	}

	if got := QuickCommands(wt, []string{"app/main.go"}); len(got) != 1 || got[0].Argv[0] != "make" {
		t.Errorf("QuickCommands(app) = %v, want no UI tests", got)
	}

	put(t, filepath.Join(wt, "app", "internal", "b", "b_test.go"), `package b

func TestMarked(t *testing.T) { repotest.Contract(t) }

func TestPlain(t *testing.T) { t.Log("repotest.Contract(t)") }
`)
	put(t, filepath.Join(wt, "app", "root_test.go"), "package app\n\nfunc TestAll(t *testing.T) { repotest.Contract(t) }\n")

	contract := Cmd{Argv: []string{"make", "-C", wt, "app-test", "TEST_RUN=^(TestAll|TestMarked)$$", "PKGS=. ./internal/b"}}

	for _, p := range []string{"app/main.go", ".claude/agents/coder.md"} {
		if got := QuickCommands(wt, []string{p}); !reflect.DeepEqual(got[len(got)-1], contract) || makeTarget(&contract) == appTestTarget {
			t.Errorf("QuickCommands(%s) = %v, want %v last", p, got, contract)
		}
	}

	if got := QuickCommands(wt, []string{"docs/a.md"}); !reflect.DeepEqual(got, docs) {
		t.Errorf("QuickCommands(docs) with contract tests = %v, want %v", got, docs)
	}
}

func TestCheckCommandsCoverLocalFiles(t *testing.T) {
	t.Parallel()

	chk := Cmd{Argv: []string{"git", "diff", "--no-index", "--check", "/l/a b.md", "/p/a b.md"}, Pass: []int{1}}
	diff := Cmd{Argv: []string{"git", "-C", "/w", "diff", "--check", "main"}}
	appCheck := Cmd{Argv: []string{"make", "-C", "/w", "check-app"}}
	uiCheck := Cmd{Argv: []string{"make", "-C", "/w", "check-ui"}}

	for _, c := range []struct {
		changed []string
		local   []Cmd
		want    []Cmd
		lines   []string
	}{
		{[]string{"local/a.md"}, []Cmd{chk}, []Cmd{chk}, []string{"git diff --no-index --check '/l/a b.md' '/p/a b.md'"}},
		{[]string{"docs/a.md", "local/a.md"}, []Cmd{chk}, []Cmd{diff, chk},
			[]string{"git -C /w diff --check main", "git diff --no-index --check '/l/a b.md' '/p/a b.md'"}},
		{[]string{"docs/a.md"}, nil, []Cmd{diff}, []string{"git -C /w diff --check main"}},
		{[]string{"app/x.go"}, nil, []Cmd{appCheck}, []string{"make -C /w check-app"}},
		{[]string{"ui/x.ts"}, nil, []Cmd{appCheck, uiCheck}, []string{"make -C /w check-app", "make -C /w check-ui"}},
		{[]string{"cmux/demo.js"}, nil, []Cmd{appCheck}, []string{"make -C /w check-app"}},
		{[]string{".claude/agents/coder.md"}, nil, []Cmd{appCheck}, []string{"make -C /w check-app"}},
	} {
		got := Commands("/w", c.changed, c.local)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Commands(%v, %v) = %v", c.changed, c.local, got)
		}

		for k := range got {
			if got[k].String() != c.lines[k] {
				t.Errorf("command %d reads %q, want %q", k, got[k], c.lines[k])
			}
		}
	}
}

func TestChecksLogNamesEveryFailedTest(t *testing.T) {
	t.Parallel()

	const a, b, broken = "patrol/internal/a", "patrol/internal/b", "patrol/internal/broken"

	es := make([]testEvent, 0, 12*(checkTailLines+6)+2)

	for n := range 12 {
		pkg := a
		if n >= 6 {
			pkg = b
		}

		name := fmt.Sprintf("TestN%02d", n)

		for l := range checkTailLines + 5 {
			es = append(es, testEvent{Action: actOutput, Package: pkg, Test: name,
				Output: fmt.Sprintf("%s line %02d.\n", name, l)})
		}

		es = append(es, testEvent{Action: actFail, Package: pkg, Test: name})
	}

	es = append(es, testEvent{Action: actFail, Package: a}, testEvent{Action: actFail, Package: b})
	buildFail := testEvent{Action: actFail, Package: broken, FailedBuild: broken}

	run := func(events []byte) (log, saved string) {
		r, _, _ := newChecks(t)
		item := changeItem(t, r)

		r.Exec = func(ctx context.Context, _ string, _ []string, out io.Writer) (int, error) {
			fmt.Fprint(out, "x.go:3: undefined: nope\n")
			put(t, testFilesOf(ctx).json, string(events))

			return 1, nil
		}

		end := checksEnd(t.Context(), r, &item, t.TempDir(), []Cmd{{Argv: []string{"make", "app-test"}}})

		return end.Output.Log, savedChecks(t, r, item.ID, end.Output.Log)
	}

	log, _ := run(eventLines(t, es...))
	mustContain(t, "log", log, a+" TestN00 TestN01", b+" TestN06", "TestN11", "TestN09 line 44.")

	for _, no := range []string{"TestN10 line", "TestN11 line", "TestN00 line 04.", "undefined: nope"} {
		if strings.Contains(log, no) {
			t.Errorf("the log holds %q", no)
		}
	}

	log, _ = run(eventLines(t, buildFail))
	mustContain(t, "build log", log, "undefined: nope")

	if strings.Contains(log, "failed tests:") {
		t.Errorf("a build failure lists tests:\n%s", log)
	}

	for _, extra := range []testEvent{buildFail, {Action: actFail, Package: broken}} {
		log, saved := run(eventLines(t, append(slices.Clone(es), extra)...))
		mustContain(t, "mixed log", log, "failed tests:", broken, "TestN11", "undefined: nope")
		mustContain(t, "mixed saved", saved, "TestN11 line 00.", "undefined: nope")
	}
}

func TestFailureReportKeepsEarlyAssertions(t *testing.T) {
	t.Parallel()

	lines := make([]string, 0, 1+failureAssertions+5+checkTailLines)
	lines = append(lines, "    y_test.go:9: boom")

	for n := range failureAssertions + 5 {
		lines = append(lines, fmt.Sprintf("        dump %02d.", n))
	}

	for n := range checkTailLines {
		lines = append(lines, fmt.Sprintf("noise %02d.", n))
	}

	report, _ := failureReport(jsonFailure(t, lines...))
	mustContain(t, "report", report, "y_test.go:9: boom\n        dump 00.\n", "dump 18.\n", "noise 39.", "sub boom")

	if strings.Contains(report, "dump 19.") {
		t.Errorf("the early assertion lines are not bounded:\n%s", report)
	}
}

// savedChecks reads the checks output file of item id the log names.
func savedChecks(t *testing.T, r *Checks, id int64, log string) string {
	t.Helper()

	_, rest, ok := strings.Cut(log, "the failed command's output: ")
	if !ok {
		t.Fatalf("the log names no output file:\n%s", log)
	}

	path, _, _ := strings.Cut(rest, "\n")
	full := filepath.Join(r.paths.Root, path)

	if filepath.Dir(full) != filepath.Join(r.e.ItemDir(id), "steps") || !strings.HasPrefix(filepath.Base(full), "checks-") {
		t.Fatalf("saved at %s", path)
	}

	data, err := os.ReadFile(full)
	noErr(t, err)

	return string(data)
}

func TestCheckAllDropsItsUnusedFailedRun(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	item := changeItem(t, r)

	r.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		fmt.Fprintln(out, "boom")

		return 2, nil
	}

	r.stashFailed(t.Context(), 0, &failedRun{cmd: "stale"})
	r.checkAll(t.Context(), &item, t.TempDir(), []Cmd{{Argv: []string{"make", "app-lint"}}}, time.Minute)

	if _, kept, err := r.t.TakeFailedRun(t.Context(), item.ID); err != nil || kept {
		t.Errorf("the failed run of the item stays after checkAll: %t, %v", kept, err)
	}

	if _, kept, err := r.t.TakeFailedRun(t.Context(), 0); err != nil || !kept {
		t.Errorf("checkAll dropped main's entry: %t, %v", kept, err)
	}
}

func TestChecksSavesFailedOutput(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	item := changeItem(t, r)

	r.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		for n := 1; n <= 100; n++ {
			fmt.Fprintf(out, "line %d\n", n)
		}

		return 2, nil
	}
	cmds := []Cmd{{Argv: []string{"make", "app-lint"}}}

	end := checksEnd(t.Context(), r, &item, t.TempDir(), cmds)
	mustContain(t, "saved", savedChecks(t, r, item.ID, end.Output.Log), "line 1\n", "line 100")

	end = checksEnd(t.Context(), r, nil, t.TempDir(), cmds)
	mustContain(t, "main's log", end.Output.Log, "the failed command's output: ")

	got, err := filepath.Glob(filepath.Join(r.paths.Work, "issues", "flaky", "checks-*.log"))
	noErr(t, err)

	if len(got) != 1 {
		t.Fatalf("main's checks wrote %v, want one whole output", got)
	}

	data, err := os.ReadFile(got[0])
	noErr(t, err)
	mustContain(t, "main's saved output", string(data), "line 1\n", "line 100")

	section := mainRedSection(r.unstashFailed(t.Context(), 0), end.Output.Runs)
	mustContain(t, "main-red section", section, "Failed command: `make app-lint` (make target app-lint), exit 2",
		"The whole output is saved at `", "Commands of the run:")
}

func TestCheckCommandsRunUIForAPITypes(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	put(t, filepath.Join(wt, "app", "tygo.yaml"), "packages:\n  - path: patrol/internal/tracker\n    output_path: x.ts\n")

	for changed, ui := range map[string]bool{
		"app/internal/tracker/item.go": true, "app/internal/tracker/item_test.go": false,
		"app/internal/tracker/sub/x.go": false, "app/internal/runner/x.go": false,
	} {
		got := Commands(wt, []string{changed}, nil)
		if has := slices.ContainsFunc(got, func(c Cmd) bool { return slices.Contains(c.Argv, "check-ui") }); has != ui {
			t.Errorf("%s: check-ui %v, want %v", changed, has, ui)
		}
	}
}

func TestCheckCommandsSplitMakeTargets(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	put(t, filepath.Join(wt, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\ncheck-ui:\n")

	cmds := Commands(wt, []string{"app/a.go", "ui/src/a.ts"}, nil)

	got := make([]string, 0, len(cmds))
	for _, c := range cmds {
		got = append(got, c.Argv[len(c.Argv)-1])
	}

	if !slices.Equal(got, []string{"app-vet", "app-test", "app-lint", "check-ui"}) {
		t.Errorf("commands %q: want app's parts and check-ui whole", got)
	}
}

const uiPartsMakefile = "check-ui: ui-types ui-check ui-bundle\nui-types:\nui-check:\nui-bundle:\n"

func uiCheckArgv(t *testing.T, wt string, files, changed []string) [][]string {
	t.Helper()

	for _, f := range files {
		put(t, filepath.Join(wt, f), "x")
	}

	cmds := Commands(wt, changed, nil)

	out := make([][]string, 0, len(cmds))
	for _, c := range cmds {
		out = append(out, c.Argv)
	}

	return out
}

func TestCheckCommandsUIParts(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	put(t, filepath.Join(wt, "Makefile"), uiPartsMakefile)

	ch := []string{"ui/src/b.tsx", "ui/src/a.ts"}
	got := uiCheckArgv(t, wt, ch, ch)[1:] // [0] is check-app, which ui/src files also run
	want := [][]string{
		{"make", "-C", wt, "ui-types"},
		{"make", "-C", wt, "ui-check"},
		{"make", "-C", wt, "ui-bundle"},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("argv %q, want %q", got, want)
	}
}

func TestCheckCommandsUIFullOnAPISourceOnly(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	put(t, filepath.Join(wt, "Makefile"), "check-ui:\n")
	put(t, filepath.Join(wt, "app", "tygo.yaml"), "packages:\n  - path: patrol/internal/api\n")

	got := uiCheckArgv(t, wt, []string{"app/internal/api/a.go"}, []string{"app/internal/api/a.go"})
	if !slices.ContainsFunc(got, func(a []string) bool { return a[len(a)-1] == "check-ui" }) {
		t.Fatalf("argv %q: want check-ui", got)
	}

	whole := uiCheckArgv(t, wt, []string{"ui/src/a.ts"}, []string{"ui/src/a.ts"})
	if last := whole[len(whole)-1]; !slices.Equal(last, []string{"make", "-C", wt, "check-ui"}) {
		t.Errorf("argv %q: want a bare check-ui", whole)
	}
}

func TestChecksSignalledBlocked(t *testing.T) {
	t.Parallel()

	t.Run("command", signalledCommandBlocks)
	t.Run("rerun", signalledRerunBlocks)
	t.Run("rerun on main", signalledMainRerunFilesNothing)
}

func signalledCmds() []Cmd {
	return []Cmd{{Argv: []string{"make", "app-test"}}, {Argv: []string{"make", "app-lint"}}}
}

func signalledCommandBlocks(t *testing.T) {
	t.Parallel()

	r, i, mains := blameRunner(t, 0, 1)
	r.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		fmt.Fprint(out, earlyFail)

		return 2, &signalledError{line: "signal: killed"}
	}

	end, _, _ := r.checkRun1(t.Context(), i, t.TempDir(), signalledCmds(), time.Minute)

	want := signalledWhy + "make app-test: signal: killed; 1 skipped"
	if end.Result != tracker.ResBlocked || end.Output.Report != want || *mains != 0 {
		t.Errorf("%s, report %q, %d runs on main", end.Result, end.Output.Report, *mains)
	}
}

func signalledRerunBlocks(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)
	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		switch {
		case argv[0] == "make":
			fmt.Fprint(out, earlyFail)

			return 2, nil
		case strings.Contains(argv[2], filepath.Join("issues", "main")):
			t.Error("ran on main")
		}

		return 1, &signalledError{line: "signal: killed"}
	}

	end, _, _ := r.checkRun1(t.Context(), i, t.TempDir(), signalledCmds(), time.Minute)

	want := signalledWhy + "the rerun of the failed tests: signal: killed"
	if end.Result != tracker.ResBlocked || end.Output.Report != want || end.Output.MainRed != "" ||
		end.Output.Runs[0].Result != tracker.ResBlocked {
		t.Errorf("end %+v", end)
	}

	requireOnlyTheChange(t, r)
}

func signalledMainRerunFilesNothing(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 1, 0)
	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		if strings.Contains(argv[2], filepath.Join("issues", "main")) {
			return 1, &signalledError{line: "signal: killed"}
		}

		return 1, nil
	}

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &end)

	if end.Result != tracker.ResFailed || end.Output.MainRed != "" || len(r.mainReds) != 0 {
		t.Errorf("end %+v, cached %v", end, r.mainReds)
	}

	requireOnlyTheChange(t, r)
}

// redUICheck fails ui-check on src/a.test.ts, printing steps as its last lines; a vitest rerun in the lane exits rerun
// and main passes. It records every argv.
func redUICheck(t *testing.T, r *Checks, steps string, rerun int) *[][]string {
	t.Helper()

	var argvs [][]string

	r.Exec = func(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
		argvs = append(argvs, argv)

		switch {
		case argv[len(argv)-1] == "ui-check":
			noErr(t, os.WriteFile(testFilesOf(ctx).vitest, []byte(`[{"file":"src/a.test.ts","failed":true}]`), 0o600))
			fmt.Fprint(out, steps+"make: *** [ui-check] Error 1\n")

			return 2, nil
		case argv[0] == "npm" && !strings.Contains(argv[2], filepath.Join("issues", "main")):
			return rerun, nil
		}

		return 0, nil
	}

	return &argvs
}

// laneReruns are the vitest runs among argvs in wt.
func laneReruns(argvs [][]string, wt string) [][]string {
	return slices.DeleteFunc(slices.Clone(argvs), func(a []string) bool {
		return a[0] != "npm" || a[2] != filepath.Join(wt, "ui")
	})
}

func TestCheckRunUIFlakyPasses(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 0)
	argvs := redUICheck(t, r, "failed steps: test\n", 0)
	wt := worktree(r, i.ID)

	end := checkAndFile(t, r, i, wt, makeCmds("ui-check", "ui-bundle"))

	if end.Result != tracker.ResPassed || !slices.Equal(end.Output.Flaky, []string{"src/a.test.ts"}) ||
		end.Output.Runs[0].Result != tracker.ResPassed || end.Output.Runs[1].Result != tracker.ResPassed {
		t.Fatalf("end %+v", end)
	}

	mustContain(t, "report", end.Output.Report, rerunReport+"src/a.test.ts")

	want := [][]string{{"npm", "--prefix", filepath.Join(wt, "ui"), "run", "test", "--", "src/a.test.ts"}}
	if got := laneReruns(*argvs, wt); !reflect.DeepEqual(got, want) {
		t.Errorf("reruns %q, want %q", got, want)
	}

	if titles := issueTitles(t, r); !slices.Contains(titles, flakyUITitle) {
		t.Errorf("open issues %q", titles)
	}
}

func TestCheckRunUIStillRed(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 0)
	argvs := redUICheck(t, r, "failed steps: test\n", 1)
	wt := worktree(r, i.ID)

	end := checkAndFile(t, r, i, wt, makeCmds("ui-check", "ui-bundle"))

	if end.Result != tracker.ResFailed || len(end.Output.Flaky) != 0 || end.Output.Runs[1].Result != tracker.ResSkipped {
		t.Fatalf("end %+v", end)
	}

	mustContain(t, "report", end.Output.Report, "failed: make -C /w ui-check",
		"; vitest failed: src/a.test.ts; red only on the branch")

	if got := laneReruns(*argvs, wt); len(got) != 1 {
		t.Errorf("reruns %q, want one", got)
	}

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change"}) {
		t.Errorf("open issues %q", titles)
	}
}

func TestCheckRunUISignalledRerun(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 0)
	redUICheck(t, r, "failed steps: test\n", 0)
	red := r.Exec
	r.Exec = func(ctx context.Context, dir string, argv []string, out io.Writer) (int, error) {
		if argv[0] == "npm" {
			return 1, &signalledError{line: "signal: killed"}
		}

		return red(ctx, dir, argv, out)
	}

	end := checkAndFile(t, r, i, worktree(r, i.ID), makeCmds("ui-check", "ui-bundle"))

	if end.Result != tracker.ResBlocked || end.Output.Runs[0].Result != tracker.ResBlocked ||
		end.Output.Report != signalledWhy+"the rerun of the failed tests: signal: killed" {
		t.Errorf("end %+v", end)
	}

	requireOnlyTheChange(t, r)
}

func TestCheckRunUIOtherStepFailed(t *testing.T) {
	t.Parallel()

	for name, steps := range map[string]string{"lint too": "failed steps: lint test\n", "no line": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, i, _ := blameRunner(t, 0, 0)
			argvs := redUICheck(t, r, steps, 0)
			wt := worktree(r, i.ID)

			end := checkAndFile(t, r, i, wt, makeCmds("ui-check"))

			if got := laneReruns(*argvs, wt); end.Result != tracker.ResFailed || len(end.Output.Flaky) != 0 || len(got) != 0 {
				t.Fatalf("end %+v reruns %q", end, got)
			}
		})
	}
}

func TestTimedBoundsRunsByTimeout(t *testing.T) {
	t.Parallel()

	var (
		inside atomic.Int32
		wg     sync.WaitGroup
	)

	ends := make([]tracker.End, 3)
	all := make(chan struct{})

	for k := range ends {
		wg.Go(func() {
			// The wide timeout is reached only if Timed serializes the runs.
			ends[k] = Timed(t.Context(), 30*time.Second, func(ctx context.Context) tracker.End {
				if int(inside.Add(1)) == len(ends) {
					close(all)
				}

				select {
				case <-all:
					return tracker.End{Result: tracker.ResPassed}
				case <-ctx.Done():
					return tracker.End{Result: tracker.ResBlocked}
				}
			})
		})
	}

	wg.Wait()

	for k, e := range ends {
		if e.Result != tracker.ResPassed || e.Minutes != 1 || e.Output.Waited != 0 {
			t.Errorf("run %d: %+v, want passed in its minute with no slot wait: Timed holds no slot of its own", k, e)
		}
	}

	e := Timed(t.Context(), 50*time.Millisecond, func(ctx context.Context) tracker.End {
		<-ctx.Done()

		return tracker.End{Result: tracker.ResBlocked}
	})
	if e.Result != tracker.ResBlocked {
		t.Errorf("a run past its timeout: %+v, want blocked", e)
	}
}

func makeCmds(targets ...string) []Cmd {
	out := make([]Cmd, len(targets))
	for k, t := range targets {
		out[k] = Cmd{Argv: []string{"make", "-C", "/w", t}}
	}

	return out
}

func TestCheckGroups(t *testing.T) {
	t.Parallel()

	cmds := append(makeCmds("app-vet", "ui-types", "app-test", "ui-check", "app-lint", "ui-bundle"),
		Cmd{Argv: []string{"git", "diff", "--check"}})
	if got, want := checkGroups(cmds), [][]int{{4, 0}, {2}, {1, 3, 5}, {6}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("groups %v, want %v", got, want)
	}

	if got, want := checkGroups(makeCmds("check-app")), [][]int{{0}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("groups %v, want %v", got, want)
	}

	if got := checkGroups(nil); len(got) != 0 {
		t.Errorf("groups %v of no commands", got)
	}
}

// recordRun exits each command as fail names its target, else 0, and records the targets run.
func recordRun(r *Checks, fail map[string]int) *[]string {
	var (
		mu  sync.Mutex
		ran []string
	)

	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		target := argv[len(argv)-1]

		mu.Lock()

		ran = append(ran, target)

		mu.Unlock()

		return fail[target], nil
	}

	return &ran
}

func TestCheckAllRunsGroupsConcurrently(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)

	started := map[string]chan struct{}{"app-vet": make(chan struct{}), "ui-types": make(chan struct{})}
	other := map[string]string{"app-vet": "ui-types", "ui-types": "app-vet"}

	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		target := argv[len(argv)-1]
		if peer, first := other[target]; first {
			close(started[target])

			testkit.Await(t, "the groups run at once", started[peer])
		}

		return 0, nil
	}

	cmds := makeCmds("app-vet", "ui-types", "app-test", "ui-check")
	end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), cmds, time.Minute)

	if end.Result != tracker.ResPassed || len(end.Output.Runs) != 4 {
		t.Fatalf("end %+v", end)
	}

	for k, c := range cmds {
		if end.Output.Runs[k].Cmd != c.String() {
			t.Errorf("run %d is %q, want %q", k, end.Output.Runs[k].Cmd, c)
		}
	}

	mustContain(t, "report", end.Output.Report, "passed: 4 commands in ")

	log := end.Output.Log
	if strings.Index(log, "app-test") > strings.Index(log, "ui-types") {
		t.Errorf("the log is not in group order:\n%s", log)
	}
}

func TestCheckAllFailedGroupSkipsOnlyItsRest(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)
	ran := recordRun(r, map[string]int{"ui-check": 1})

	cmds := makeCmds("app-vet", "app-test", "ui-types", "ui-check", "ui-bundle", "app-lint")
	end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), cmds, time.Minute)

	if end.Result != tracker.ResFailed {
		t.Fatalf("end %+v", end)
	}

	mustContain(t, "report", end.Output.Report, "failed: make -C /w ui-check", "1 skipped")

	want := []string{
		tracker.ResPassed, tracker.ResPassed, tracker.ResPassed, tracker.ResFailed, tracker.ResSkipped, tracker.ResPassed,
	}

	for k, run := range end.Output.Runs {
		if run.Result != want[k] {
			t.Errorf("run %d %s, want %s (ran %v)", k, run.Result, want[k], *ran)
		}
	}
}

func TestCheckAllBundleWaitsForOtherGroups(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)

	synctest.Test(t, func(t *testing.T) {
		var (
			mu    sync.Mutex
			trail []string
		)

		note := func(s string) {
			mu.Lock()
			defer mu.Unlock()

			trail = append(trail, s)
		}

		uiCheckEnded := make(chan struct{})

		r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
			target := argv[len(argv)-1]

			note("start " + target)

			switch target {
			case "app-test":
				select {
				case <-uiCheckEnded:
				case <-time.After(time.Second):
					t.Error("ui-check waited for the app group")
				}

				time.Sleep(150 * time.Millisecond)
			case lintTarget:
				time.Sleep(250 * time.Millisecond)
			}

			note("end " + target)

			if target == "ui-check" {
				close(uiCheckEnded)
			}

			return 0, nil
		}

		end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), makeCmds("app-test", lintTarget, "ui-check", "ui-bundle"), time.Minute)
		if end.Result != tracker.ResPassed {
			t.Fatalf("end %+v", end)
		}

		if bundle, app := slices.Index(trail, "start ui-bundle"), slices.Index(trail, "end app-test"); bundle < app || app < 0 {
			t.Errorf("ui-bundle started before the app group ended: %v", trail)
		}

		if bundle, lint := slices.Index(trail, "start ui-bundle"), slices.Index(trail, "end "+lintTarget); bundle < lint || lint < 0 {
			t.Errorf("ui-bundle started before the lint group ended: %v", trail)
		}
	})
}

func TestCheckAllLintBesideTests(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)

	lintStarted := make(chan struct{})

	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		switch argv[len(argv)-1] {
		case lintTarget:
			close(lintStarted)
		case "app-test":
			testkit.Await(t, "lint beside the tests", lintStarted)

			return 1, nil
		}

		return 0, nil
	}

	cmds := makeCmds("app-vet", "app-test", lintTarget)
	end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), cmds, time.Minute)

	if end.Result != tracker.ResFailed || len(end.Output.Runs) != len(cmds) {
		t.Fatalf("end %+v", end)
	}

	want := []string{tracker.ResPassed, tracker.ResFailed, tracker.ResPassed}

	for k, c := range cmds {
		if run := end.Output.Runs[k]; run.Cmd != c.String() || run.Result != want[k] {
			t.Errorf("run %d is %q %s, want %q %s", k, run.Cmd, run.Result, c, want[k])
		}
	}
}

func TestCheckAllVetBesideTests(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)

	started := map[string]chan struct{}{vetTarget: make(chan struct{}), "app-test": make(chan struct{})}
	other := map[string]string{vetTarget: "app-test", "app-test": vetTarget}

	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		target := argv[len(argv)-1]
		close(started[target])

		testkit.Await(t, "vet beside the tests", started[other[target]])

		if target == vetTarget {
			return 1, nil
		}

		return 0, nil
	}

	cmds := makeCmds(vetTarget, "app-test")
	end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), cmds, time.Minute)

	if end.Result != tracker.ResFailed || len(end.Output.Runs) != len(cmds) {
		t.Fatalf("end %+v", end)
	}

	want := []string{tracker.ResFailed, tracker.ResPassed}

	for k, c := range cmds {
		if run := end.Output.Runs[k]; run.Cmd != c.String() || run.Result != want[k] {
			t.Errorf("run %d is %q %s, want %q %s", k, run.Cmd, run.Result, c, want[k])
		}
	}
}

func TestCheckAllBlockedWins(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)
	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		switch argv[len(argv)-1] {
		case "ui-check":
			return 1, nil
		case "app-vet":
			return 0, exec.ErrNotFound
		}

		return 0, nil
	}

	end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), makeCmds("app-vet", "ui-check"), time.Minute)

	if end.Result != tracker.ResBlocked {
		t.Fatalf("end %+v: want blocked", end)
	}

	mustContain(t, "report", end.Output.Report, "could not run make -C /w app-vet")
}

func TestCheckAllBlameInGroup(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)

	var (
		mu  sync.Mutex
		ran []string
	)

	lintStarted := make(chan struct{})
	lintStart := sync.OnceFunc(func() { close(lintStarted) })

	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		mu.Lock()

		ran = append(ran, argv[len(argv)-1])

		mu.Unlock()

		switch argv[len(argv)-1] {
		case "app-test":
			fmt.Fprint(out, earlyFail)

			return 1, nil
		case lintTarget:
			lintStart()
		case "ui-check":
			testkit.Await(t, "app-lint beside ui-check", lintStarted)
		}

		return 0, nil
	}

	end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), makeCmds("app-test", "app-lint", "ui-check"), time.Minute)

	if end.Result != tracker.ResPassed || !slices.Equal(end.Output.Flaky, []string{"TestEarly"}) ||
		!slices.Contains(ran, "app-lint") || len(end.Output.Runs) != 3 {
		t.Fatalf("end %+v ran %v", end, ran)
	}

	mustContain(t, "report", end.Output.Report, "passed on a rerun of the failed tests: TestEarly")

	for k, run := range end.Output.Runs {
		if run.Result != tracker.ResPassed {
			t.Errorf("run %d %s", k, run.Result)
		}
	}
}

func TestIssueChecksRunAfterAFlakyRerun(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)

	var (
		mu  sync.Mutex
		ran []string
	)

	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		mu.Lock()

		ran = append(ran, argv[len(argv)-1])

		mu.Unlock()

		if argv[len(argv)-1] == "app-test" {
			fmt.Fprint(out, earlyFail)

			return 1, nil
		}

		return 0, nil
	}

	cmds := []Cmd{{Argv: []string{"make", "app-test"}}, {Argv: []string{"make", "app-after"}}, {Argv: []string{"make", "app-lint"}}}
	end, _ := r.checkAll(t.Context(), i, worktree(r, i.ID), cmds, time.Minute)

	app := slices.DeleteFunc(slices.Clone(ran), func(s string) bool { return s == "app-lint" })
	if end.Result != tracker.ResPassed || !slices.Equal(app, []string{"app-test", "patrol/internal/cli", "app-after"}) ||
		!slices.Contains(ran, "app-lint") || !slices.Equal(end.Output.Flaky, []string{"TestEarly"}) ||
		len(end.Output.Runs) != 3 || end.Output.Runs[1].Result != tracker.ResPassed || end.Output.Runs[2].Result != tracker.ResPassed {
		t.Fatalf("end %+v ran %v", end, ran)
	}
}

func TestCheckArgvRunsAtUtility(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("QoS classes are darwin's")
	}

	got := checkArgv([]string{"go", "test", "./..."})
	if want := []string{"/usr/sbin/taskpolicy", "-c", "utility", "go", "test", "./..."}; !slices.Equal(got, want) {
		t.Errorf("checkArgv = %v, want %v", got, want)
	}
}

func TestCheckEnvLeavesGOMAXPROCS(t *testing.T) {
	t.Parallel()

	got := checkEnv([]string{
		"A=1", session.Env + "=x", "GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c", "B=2", "PATROL_TEST_SLACK=9",
		"GIT_DIR=/d", "GIT_COMMON_DIR=/c", "GIT_OBJECT_DIRECTORY=/o", "GIT_INDEX_FILE=/i", "GIT_CONFIG=/f",
	}, testFiles{}, 6, 6, nil)
	slack := "PATROL_TEST_SLACK=" + strconv.Itoa(testSlack(runtime.NumCPU(), 6))
	want := slices.Concat([]string{"A=1", "B=2"}, proc.Unsigned(), []string{"PATROL_CHECKS=1", slack, "PATROL_CPUS=6", "GOMAXPROCS=6"})

	if !slices.Equal(got, want) {
		t.Errorf("checkEnv = %v, want %v", got, want)
	}

	got = checkEnv([]string{"GOMAXPROCS=8", "PATROL_CPUS=3", "A=1"}, testFiles{}, 6, 6, nil)
	want = slices.Concat([]string{"GOMAXPROCS=8", "A=1"}, proc.Unsigned(), []string{"PATROL_CHECKS=1", slack, "PATROL_CPUS=6"})

	if !slices.Equal(got, want) {
		t.Errorf("checkEnv with GOMAXPROCS set = %v, want %v", got, want)
	}
}

func TestTestSlack(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ ncpu, cpus, want int }{{8, 4, 2}, {8, 3, 3}, {4, 8, 1}, {8, 0, 1}} {
		if got := testSlack(tc.ncpu, tc.cpus); got != tc.want {
			t.Errorf("testSlack(%d, %d) = %d, want %d", tc.ncpu, tc.cpus, got, tc.want)
		}
	}
}

func TestCheckExecCommitsUnsigned(t *testing.T) {
	config := filepath.Join(t.TempDir(), "gitconfig")
	put(t, config, "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = /nonexistent/gpg\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "0")

	r, _, root := newChecks(t)
	r.Exec = r.RunArgv

	var out strings.Builder

	exit, err := r.checkExec(t.Context(), root,
		[]string{"git", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x"}, &out)
	noErr(t, err)

	if exit != 0 {
		t.Fatalf("git commit exit %d: %s", exit, out.String())
	}
}

func TestFullOutputCapIsConfigured(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.tun.FullOutputBytes = 5

	out := &tailBuffer{max: checkTailBytes, full: r.tun.FullOutputBytes}
	_, err := out.Write([]byte("0123456789"))
	noErr(t, err)

	if got := out.Full(); got != "01234" {
		t.Errorf("full output %q, want the first 5 bytes", got)
	}
}

// wantStashed fails unless r takes back the failed run of item once, whole.
func wantStashed(t *testing.T, r *Checks, item int64, want *failedRun) {
	t.Helper()

	if got := r.unstashFailed(t.Context(), item); !reflect.DeepEqual(got, want) {
		t.Errorf("failed run of #%d %+v, want %+v", item, got, want)
	}

	if got := r.unstashFailed(t.Context(), item); got != nil {
		t.Errorf("failed run of #%d %+v taken twice", item, got)
	}
}

func TestFailedRunsSurviveRebuild(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	ctx := t.Context()
	id := changeItem(t, r).ID

	run := &failedRun{cmd: "make app-lint", exit: 2, tail: "tail", full: "full", events: []byte("e"), vitest: []byte("v"),
		saved: savedFiles{log: "a.log", json: "a.json", err: "a.err"}, unfinished: []string{"pkg"}}
	mainRun := &failedRun{cmd: "main"}

	r.stashFailed(ctx, id, run)
	r.stashFailed(ctx, 0, mainRun)
	noErr(t, r.t.SetMainFiled(ctx, id))

	r2 := rebuilt(r)

	wantStashed(t, r2, id, run)
	wantStashed(t, r2, 0, mainRun)

	if got, again := r2.takeFiled(ctx), r2.takeFiled(ctx); got != id || again != 0 {
		t.Errorf("filed %d then %d, want %d then 0", got, again, id)
	}
}

func TestIssueChecksFailureOutlivesPassLines(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		fmt.Fprint(out, "--- FAIL: TestEarly (0.01s)\n    early_test.go:9: boom\nFAIL\tpatrol/internal/cli\t0.4s\n")

		for n := range 60 {
			fmt.Fprintf(out, "ok  \tpatrol/internal/p%d\t(cached)\n?   \tpatrol/internal/q%d\t[no test files]\n", n, n)
		}

		return 2, nil
	}

	end, out, _, _ := r.runChecks(t.Context(), nil, "/w", []Cmd{{Argv: []string{"make", "check-app"}}}, time.Minute)
	log := end.Output.Log

	if !strings.Contains(out, "(cached)") {
		t.Errorf("the failed output is not returned whole: %q", out)
	}

	mustContain(t, "log", log, "--- FAIL: TestEarly", "early_test.go:9: boom", "FAIL\tpatrol/internal/cli")

	if strings.Contains(log, "(cached)") || strings.Contains(log, "[no test files]") {
		t.Errorf("the log keeps pass lines:\n%s", log)
	}
}

func TestIssueChecksPassedLogsTimes(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		fmt.Fprint(out, "ok  \tpatrol/internal/a\t(cached)\nok  \tpatrol/internal/b\t2.774s\n?   \tpatrol/internal/c\t[no test files]\n")

		return 0, nil
	}

	end := checksEnd(t.Context(), r, nil, "/w", []Cmd{{Argv: []string{"make", "check-app"}}})
	if end.Result != tracker.ResPassed {
		t.Fatalf("result %s", end.Result)
	}

	mustContain(t, "log", end.Output.Log, "$ make check-app (", "s)\n", "ok patrol/internal/b 2.774s")

	if strings.Contains(end.Output.Log, "internal/a") || strings.Contains(end.Output.Log, "internal/c") {
		t.Errorf("the log keeps cached or untested packages:\n%s", end.Output.Log)
	}
}

func TestIssueChecksLocalWhitespaceExit(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	cmds := []Cmd{{Argv: []string{"git", "diff", "--no-index", "--check", "a", "b"}, Pass: []int{1}}}

	for exit, want := range map[int]string{0: tracker.ResPassed, 1: tracker.ResPassed, 3: tracker.ResFailed} {
		r.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return exit, nil }

		if end, _, _, _ := r.runChecks(t.Context(), nil, "/w", cmds, time.Minute); end.Result != want {
			t.Errorf("exit %d is %s, want %s", exit, end.Result, want)
		}
	}
}

func TestIssueChecksStopAtFirstFailure(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)

	var ran []string

	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		ran = append(ran, argv[len(argv)-1])
		if argv[len(argv)-1] == "b" {
			return 1, nil
		}

		return 0, nil
	}

	cmds := []Cmd{{Argv: []string{"make", "a"}}, {Argv: []string{"make", "b"}}, {Argv: []string{"make", "c"}}}
	end, _, _, at := r.runChecks(t.Context(), nil, "/w", cmds, time.Minute)

	results := make([]string, len(end.Output.Runs))
	for k, run := range end.Output.Runs {
		results[k] = run.Result
	}

	if end.Result != tracker.ResFailed || at != 1 || !slices.Equal(ran, []string{"a", "b"}) ||
		!slices.Equal(results, []string{tracker.ResPassed, tracker.ResFailed, tracker.ResSkipped}) {
		t.Fatalf("end %+v at %d ran %v", end, at, ran)
	}

	mustContain(t, "report", end.Output.Report, "failed: make b", "1 skipped")
}

func TestIssueChecksMissingCommandIsBlocked(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 0, exec.ErrNotFound }

	end := checksEnd(t.Context(), r, nil, "/w", []Cmd{{Argv: []string{"make", "check-app"}}})
	if end.Result != tracker.ResBlocked {
		t.Fatalf("end %+v: want blocked", end)
	}
}

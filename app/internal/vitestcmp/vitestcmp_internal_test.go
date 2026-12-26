package vitestcmp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/proc"
)

func TestCompare(t *testing.T) {
	t.Parallel()

	base := []fileResult{{File: "a", Names: []string{"moved", "dup", "dup", "old"}}}
	branch := []fileResult{{File: "a", Names: []string{"dup", "renamed"}}, {File: "b", Names: []string{"moved"}}}

	missing, added := compare(base, branch)
	if !slices.Equal(missing, []string{"dup", "old"}) || !slices.Equal(added, []string{"renamed"}) {
		t.Errorf("missing %v, added %v", missing, added)
	}
}

func TestCheckFiles(t *testing.T) {
	t.Parallel()

	got, err := CheckFiles([]string{"ui/src/a.test.ts", "src/a.test.ts", "src/x/b.test.tsx"})
	if err != nil || !slices.Equal(got, []string{"src/a.test.ts", "src/x/b.test.tsx"}) {
		t.Errorf("%v, %v", got, err)
	}

	for _, bad := range []string{
		"--coverage", "-t", "src/../a.test.ts", "src/./a.test.ts", "/abs/src/a.test.ts", "lib/a.test.ts", "src/a.ts",
		"src/a.test.js", "src/a b.test.ts", "",
	} {
		if _, err = CheckFiles([]string{bad}); !errors.Is(err, errFile) {
			t.Errorf("%q: got %v", bad, err)
		}
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()

	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)

	out, err := proc.Git(t.Context(), dir, full...)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func write(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fixture is a root with main's test files and a worktree off it; each file's lines are its test names.
func fixture(t *testing.T) (root, lane string) {
	t.Helper()

	root, lane = t.TempDir(), filepath.Join(t.TempDir(), "lane")

	write(t, filepath.Join(root, ".gitignore"), "node_modules/\n")
	write(t, filepath.Join(root, "ui", "node_modules", "stub"), "stub")

	for name, text := range map[string]string{"a": "one\nmoved", "gone": "dropped", "old": "kept"} {
		write(t, filepath.Join(root, "ui", "src", name+".test.ts"), text)
	}

	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "add", ".gitignore", "ui/src")
	git(t, root, "commit", "-q", "-m", "init")
	git(t, root, "worktree", "add", "-q", "-b", "side", lane)

	return root, lane
}

type call struct {
	dir   string
	files []string
}

// fake reports each file's lines as passed tests, and a substring match of every file, as vitest's filter does.
func fake(t *testing.T, calls *[]call) runFunc {
	t.Helper()

	return func(_ context.Context, dir string, files []string, report, times string) ([]byte, error) {
		*calls = append(*calls, call{dir, files})

		var results, timed []map[string]any

		for _, f := range files {
			text, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				t.Fatal(err)
			}

			for _, name := range []string{f, f + "x"} {
				var asserts []map[string]any
				for n := range strings.SplitSeq(string(text), "\n") {
					asserts = append(asserts, map[string]any{"fullName": n, "status": "passed"})
				}

				results = append(results, map[string]any{
					"name": filepath.Join(dir, name), "status": "passed", "assertionResults": asserts,
				})
				timed = append(timed, map[string]any{"file": name, "tests": 7})
			}
		}

		writeJSON(t, report, map[string]any{"testResults": results})
		writeJSON(t, times, timed)

		return nil, nil
	}
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()

	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	write(t, path, string(data))
}

func TestRunSelection(t *testing.T) {
	t.Parallel()

	root, lane := fixture(t)

	write(t, filepath.Join(root, "ui", "src", "a.test.ts"), "main moved on")
	git(t, root, "commit", "-q", "-am", "next")

	write(t, filepath.Join(lane, "ui", "src", "a.test.ts"), "one")
	write(t, filepath.Join(lane, "ui", "src", "committed.test.ts"), "moved")
	git(t, lane, "add", "ui/src/committed.test.ts")
	git(t, lane, "commit", "-q", "-am", "split")
	write(t, filepath.Join(lane, "ui", "src", "untracked.test.tsx"), "fresh")
	git(t, lane, "mv", "ui/src/old.test.ts", "ui/src/renamed.test.ts")

	if err := os.Remove(filepath.Join(lane, "ui", "src", "gone.test.ts")); err != nil {
		t.Fatal(err)
	}

	head := git(t, root, "rev-parse", "HEAD")

	var (
		calls []call
		out   bytes.Buffer
	)

	args := []string{"src/a.test.ts", "src/gone.test.ts", "src/old.test.ts"}

	err := Run(t.Context(), &Options{Root: root, Lane: lane, Files: args, run: fake(t, &calls)}, &out)
	if err != nil || len(calls) != 2 {
		t.Fatalf("%v, calls %v\n%s", err, calls, out.String())
	}

	if !slices.Equal(calls[0].files, args) {
		t.Errorf("base files %v", calls[0].files)
	}

	want := []string{"src/a.test.ts", "src/committed.test.ts", "src/renamed.test.ts", "src/untracked.test.tsx"}
	if !slices.Equal(calls[1].files, want) {
		t.Errorf("worktree files %v", calls[1].files)
	}

	// main's newer commit has one test in a.test.ts, the merge-base two.
	wantOutput(t, out.String(),
		"base src/a.test.ts: tests 7 ms, 2 tests",
		"worktree src/a.test.ts: tests 7 ms, 1 tests",
		"missing test names: 1\n  dropped\n",
		"new test names: 1\n  fresh\n",
	)

	if strings.Contains(out.String(), "a.test.tsx") {
		t.Errorf("an unselected match is shown:\n%s", out.String())
	}

	if _, err = os.Stat(calls[0].dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the temp tree stays: %v", err)
	}

	if got := git(t, root, "rev-parse", "HEAD"); got != head || git(t, root, "status", "--porcelain") != "" {
		t.Errorf("the root changed from %s to %s", head, got)
	}
}

func wantOutput(t *testing.T, out string, parts ...string) {
	t.Helper()

	for _, s := range parts {
		if !strings.Contains(out, s) {
			t.Errorf("no %q in\n%s", s, out)
		}
	}
}

func TestRunSelectionOneSide(t *testing.T) {
	t.Parallel()

	root, lane := fixture(t)
	write(t, filepath.Join(lane, "ui", "src", "new.test.ts"), "fresh")

	var calls []call

	run := func(lane, file string) (string, error) {
		calls = nil

		var out bytes.Buffer

		err := Run(t.Context(), &Options{Root: root, Lane: lane, Files: []string{file}, run: fake(t, &calls)}, &out)

		return out.String(), err
	}

	if _, err := run(lane, "src/nowhere.test.ts"); !errors.Is(err, errNoSuchFile) || len(calls) != 0 {
		t.Errorf("an unknown file: %v, calls %v", err, calls)
	}

	out, err := run(lane, "src/new.test.ts")
	if err != nil || len(calls) != 1 {
		t.Errorf("a new file alone: %v, calls %v", err, calls)
	}

	wantOutput(t, out, "base: none of the files", "new test names: 1\n  fresh\n")

	out, err = run("", "src/a.test.ts")
	if err != nil || len(calls) != 1 || strings.Contains(out, "test names") {
		t.Errorf("main alone: %v, calls %v\n%s", err, calls, out)
	}

	wantOutput(t, out, "main src/a.test.ts: tests 7 ms, 2 tests")
}

func TestRunFailedFile(t *testing.T) {
	t.Parallel()

	root, lane := fixture(t)

	const times = `[{"file":"src/a.test.ts","tests":3}]`

	report := func(status, message, assertions string) string {
		return `{"testResults":[{"name":"DIR/src/a.test.ts","status":"` + status + `","message":"` + message +
			`","assertionResults":[` + assertions + `]}]}`
	}
	passed := report("passed", "", `{"fullName":"one","status":"passed"}`)

	for name, c := range map[string]struct {
		report, times string
		err           error
		want          string
	}{
		"a failed test": {report: report("failed", "", `{"fullName":"one","status":"failed","failureMessages":["boom"]}`),
			times: times, want: "one: boom"},
		"an unloaded file":        {report: report("failed", "no such import", ""), times: times, want: "no such import"},
		"absent from the report":  {report: `{"testResults":[]}`, times: times, want: "missing from a report"},
		"absent from the times":   {report: passed, times: `[]`, want: "missing from a report"},
		"no report":               {times: times, want: "its last output:\ntail line"},
		"a bad report":            {report: "{", times: times, want: "its last output:\ntail line"},
		"a failed exit, all pass": {report: passed, times: times, err: errors.ErrUnsupported, want: "tail line"},
	} {
		var out bytes.Buffer

		run := func(_ context.Context, dir string, _ []string, reportPath, timesPath string) ([]byte, error) {
			if c.report != "" {
				write(t, reportPath, strings.ReplaceAll(c.report, "DIR", dir))
			}

			write(t, timesPath, c.times)

			return []byte("tail line\n"), c.err
		}

		err := Run(t.Context(), &Options{Root: root, Lane: lane, Files: []string{"src/a.test.ts"}, run: run}, &out)
		if !errors.Is(err, ErrFailed) || !strings.Contains(out.String(), c.want) ||
			!strings.Contains(out.String(), "test names were not compared") || strings.Contains(out.String(), "missing test names") {
			t.Errorf("%s: %v\n%s", name, err, out.String())
		}
	}
}

func TestVitestArgs(t *testing.T) {
	t.Parallel()

	files := []string{"src/a.test.ts"}

	serial := vitestArgs("/w/ui", files, "r.json", 0)
	if !slices.Contains(serial, "--no-file-parallelism") || slices.ContainsFunc(serial, func(a string) bool { return strings.HasPrefix(a, "--maxWorkers") }) {
		t.Errorf("without workers: %v", serial)
	}

	four := vitestArgs("/w/ui", files, "r.json", 4)
	if slices.Contains(four, "--no-file-parallelism") || !slices.Contains(four, "--maxWorkers=4") || four[len(four)-1] != "src/a.test.ts" {
		t.Errorf("with 4 workers: %v", four)
	}
}

func TestRunRepeatedMedians(t *testing.T) {
	t.Parallel()

	root, lane := fixture(t)

	var (
		calls []call
		out   bytes.Buffer
	)

	err := Run(t.Context(), &Options{Root: root, Lane: lane, Files: []string{"src/a.test.ts"}, Runs: 3, run: fake(t, &calls)}, &out)
	if err != nil || len(calls) != 6 {
		t.Fatalf("%v, calls %d\n%s", err, len(calls), out.String())
	}

	for i, c := range calls {
		if (i%2 == 0) != (c.dir != calls[1].dir) {
			t.Errorf("call %d did not alternate the sides: %v", i, calls)
		}
	}

	for _, want := range []string{"run 3 base:", "base src/a.test.ts: median tests 7 ms over 3 runs", "worktree: sum of medians"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

func TestRunRepeatedFailure(t *testing.T) {
	t.Parallel()

	root, lane := fixture(t)

	const report = `{"testResults":[{"name":"DIR/src/a.test.ts","status":"failed",` +
		`"assertionResults":[{"fullName":"one","status":"failed","failureMessages":["boom"]}]}]}`

	// two runs of two sides make four calls
	for name, c := range map[string]struct {
		reports, count int
		want           string
	}{
		"a failed test":             {4, 4, "one: boom"},
		"no report":                 {0, 4, "its last output:\ntail line"},
		"no report after the first": {1, 1, "one: boom"},
	} {
		var out bytes.Buffer

		calls := 0
		run := func(_ context.Context, dir string, _ []string, reportPath, timesPath string) ([]byte, error) {
			calls++
			if calls <= c.reports {
				write(t, reportPath, strings.ReplaceAll(report, "DIR", dir))
			}

			write(t, timesPath, `[{"file":"src/a.test.ts","tests":3}]`)

			return []byte("tail line\n"), errors.ErrUnsupported
		}

		err := Run(t.Context(), &Options{Root: root, Lane: lane, Files: []string{"src/a.test.ts"}, Runs: 2, run: run}, &out)
		if !errors.Is(err, ErrFailed) || strings.Count(out.String(), c.want) != c.count {
			t.Errorf("%s: %v\n%s", name, err, out.String())
		}
	}
}

func TestMedianOf(t *testing.T) {
	t.Parallel()

	if got := medianOf([]int64{9, 1, 5}); got != 5 {
		t.Errorf("odd: %d", got)
	}

	if got := medianOf([]int64{4, 1, 3, 10}); got != 3 {
		t.Errorf("even: %d", got)
	}
}

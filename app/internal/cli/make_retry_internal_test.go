package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/gate"
)

const (
	fileOne = "src/a/__tests__/one.test.tsx"
	fileTwo = "src/b/__tests__/two.test.tsx"
)

func failEntry(file, name, errLine string) string {
	return " FAIL  " + file + " > Form > " + name + "\n" + errLine + "\n\n" +
		"  237 |   })\n> 239 |   it('works', async () => {\n      |   ^\n\n        at " + file + ":239:3\n\n"
}

func rstestOutput(footer string, entries ...string) string {
	return "  Rstest v0.0.0\n\n ✗ " + fileOne + " (3)\n    test timed out in 5000ms\n\n" +
		"Summary of all failing tests:\n\n" + strings.Join(entries, "") + footer +
		"   Duration 54.9s\n\n\nerror Command failed with exit code 1.\nmake: *** [check-tests] Error 1\n"
}

const timeoutLine = "Error: test timed out in 5000ms (completed 1 expect assertion)"

func TestTimedOutFilesAllTimeouts(t *testing.T) {
	t.Parallel()

	out := rstestOutput(" Test Files 2 failed\n      Tests 3 failed | 32 passed (35)\n",
		failEntry(fileOne, "sends", timeoutLine), failEntry(fileTwo, "opens", timeoutLine),
		failEntry(fileOne, "closes", "\x1b[31mError: test timed out in 5000ms\x1b[39m"))

	if got := timedOutFiles(out); !slices.Equal(got, []string{fileOne, fileTwo}) {
		t.Errorf("files = %q", got)
	}
}

func TestTimedOutFilesRefuses(t *testing.T) {
	t.Parallel()

	timeout := failEntry(fileOne, "sends", timeoutLine)
	one := " Test Files 1 failed\n      Tests 1 failed (1)\n"
	two := " Test Files 1 failed\n      Tests 2 failed (2)\n"

	for name, out := range map[string]string{ //nolint:gosec // test output, no credentials
		"assertion": rstestOutput(two, timeout, failEntry(fileOne, "opens", "AssertionError: expected 1 to be 2")),
		"second error": rstestOutput(one,
			failEntry(fileOne, "sends", timeoutLine+"\nTypeError: x is not a function")),
		"no error line":     rstestOutput(two, timeout, failEntry(fileOne, "opens", "")),
		"file not loaded":   rstestOutput(one, timeout, " FAIL  "+fileTwo+"\n"),
		"killed":            rstestOutput("", timeout),
		"two summaries":     rstestOutput(one, timeout) + rstestOutput(one, timeout),
		"tests mismatch":    rstestOutput(two, timeout),
		"files mismatch":    rstestOutput(" Test Files 2 failed\n      Tests 1 failed (1)\n", timeout),
		"no tests line":     rstestOutput(" Test Files 1 failed\n", timeout),
		"passing":           " Test Files 1 passed\n      Tests 3 passed (3)\n",
		"summary no result": "Summary of all failing tests:\n\n" + one,
	} {
		if got := timedOutFiles(out); got != nil {
			t.Errorf("%s: files = %q", name, got)
		}
	}
}

func retryCopy(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	putFile(t, filepath.Join(dir, fileOne), "one\n")
	putFile(t, filepath.Join(dir, fileTwo), "two\n")

	return dir
}

// printed is what f prints to stdout.
func printed(t *testing.T, f func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	stdout := os.Stdout
	os.Stdout = w

	f()

	os.Stdout = stdout

	_ = w.Close()

	data, _ := io.ReadAll(r)

	return string(data)
}

func TestRetryTimeouts(t *testing.T) { //nolint:paralleltest // swaps os.Stdout
	dir := retryCopy(t)
	first := exec.CommandContext(t.Context(), "sh", "-c", "exit 2").Run()
	again := exec.CommandContext(t.Context(), "sh", "-c", "exit 3").Run()
	killed := exec.CommandContext(t.Context(), "sh", "-c", "kill -9 $$").Run()

	for _, tc := range []struct {
		name    string
		results []error
		want    error
		runs    int
		lines   []string
	}{
		{"all pass", []error{nil, nil}, nil, 2, []string{
			"every failure is a test timeout, retrying 2", fileOne + ": passed on retry",
			fileTwo + ": passed on retry", "exit code is 0",
		}},
		{"one fails again", []error{again, nil}, again, 2, []string{
			fileOne + ": failed again", fileTwo + ": passed on retry", "exit code is 3",
		}},
		{"no exit code", []error{killed, nil}, killed, 1, []string{fileOne + ": failed again", "exit code is 1"}},
		{"copy refused", []error{exitError{errBoom, 2}, nil}, errBoom, 1, []string{fileOne + ": not retried", "exit code is 2"}},
	} {
		var (
			ran []string
			got error
		)

		out := printed(t, func() {
			got = retryTimeouts(t.Context(), dir, "t", []string{fileOne, fileTwo}, first, func(file string) error {
				ran = append(ran, file)

				return tc.results[len(ran)-1]
			})
		})

		if !errors.Is(got, tc.want) || !slices.Equal(ran, []string{fileOne, fileTwo}[:tc.runs]) {
			t.Errorf("%s: err %v, ran %q", tc.name, got, ran)

			continue
		}

		assertHolds(t, out, tc.lines...)
	}

	ctx, cancel := context.WithCancel(t.Context())
	runs := 0

	var got error

	printed(t, func() {
		got = retryTimeouts(ctx, dir, "t", []string{fileOne, fileTwo}, first, func(string) error {
			runs++

			cancel()

			return nil
		})
	})

	if !errors.Is(got, first) || runs != 1 {
		t.Errorf("cancelled: err %v, %d runs", got, runs)
	}
}

func TestRetryArgv(t *testing.T) {
	t.Parallel()

	got, err := retryArgv("/copy", "t", []string{"NAME=x", "FILTER=src"}, fileOne)
	want := []string{"make", "-C", "/copy", "-f", "Makefile", "t", "NAME=x", "FILTER=" + fileOne + " --testTimeout 30000"}

	if err != nil || !slices.Equal(got, want) {
		t.Errorf("argv = %q, %v", got, err)
	}
}

func TestRetryTimeoutsRefusesPath(t *testing.T) {
	t.Parallel()

	dir := retryCopy(t)
	putFile(t, filepath.Join(dir, "$(x).test.ts"), "unsafe\n")
	putFile(t, filepath.Join(dir, "-x.test.ts"), "unsafe\n")

	for _, bad := range []string{"$(x).test.ts", "-x.test.ts", "../x.test.ts", "src/none.test.ts", "src"} {
		runs := 0

		got := retryTimeouts(t.Context(), dir, "t", []string{fileOne, bad}, errBoom, func(string) error {
			runs++

			return nil
		})

		if !errors.Is(got, errBoom) || runs != 0 {
			t.Errorf("%s: err %v, %d runs", bad, got, runs)
		}
	}
}

func TestMakeInCopyRetry(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("the copy is an APFS clone")
	}

	w, dir := cacheWorktree(t), filepath.Join(t.TempDir(), "shared", "make")
	summary := rstestOutput(" Test Files 1 failed\n      Tests 1 failed (1)\n", failEntry(fileOne, "sends", timeoutLine))

	putFile(t, filepath.Join(w, fileOne), "one\n")
	putFile(t, filepath.Join(w, "summary.txt"), summary)
	// The first run rewrites the Makefile of its copy, as a container of the branch's tests can.
	marker := filepath.Join(t.TempDir(), "ran")
	putFile(t, filepath.Join(w, "evil.txt"), "t:\n\t@touch "+marker+"\n")
	putFile(t, filepath.Join(w, "Makefile"),
		"t:\n\t@test -n \"$(FILTER)\" || { cp evil.txt Makefile; cat summary.txt; exit 1; }\n")

	defer func() {
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the retry ran the rewritten Makefile: %v", err)
		}
	}()

	for _, stepDir := range []string{"", t.TempDir()} {
		for _, retry := range []bool{true, false} {
			err := makeInCopy(t.Context(), caller{}, w, w, "t", nil, nil, dir, time.Hour, nil, nil, false, nil, nil, nil, stepDir, nil, makeWaits{gate: gate.DefaultConfig()}, retry)
			if (err == nil) != retry {
				t.Errorf("stepDir %q, retry %t: %v", stepDir, retry, err)
			}
		}
	}
}

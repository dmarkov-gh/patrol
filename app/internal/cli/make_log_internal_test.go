package cli

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/tracker"
)

func TestStepLogDir(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	want := filepath.Join(tracker.ItemDir(work, 7), "steps")

	for _, c := range []struct {
		who  caller
		want string
	}{
		{caller{checks: 7}, want},
		{caller{session: tracker.StepSession(7, tracker.RoleCoder, 2)}, want},
		{caller{session: tracker.StepSession(7, tracker.RoleReviewer, 2)}, ""},
		{caller{session: "chat-KEY"}, ""},
		{caller{}, ""},
	} {
		if got := stepLogDir(work, c.who); got != c.want {
			t.Errorf("%+v: %q, want %q", c.who, got, c.want)
		}
	}
}

func TestFixesCheck(t *testing.T) {
	t.Parallel()

	reviewer, coder := tracker.StepSession(7, tracker.RoleReviewer, 2), tracker.StepSession(7, tracker.RoleCoder, 2)

	for _, c := range []struct {
		who                  caller
		fixes, outputs, want bool
	}{
		{caller{checks: 7}, true, false, true},
		{caller{checks: 7}, false, false, false},
		{caller{checks: 7}, false, true, true},
		{caller{session: reviewer}, false, true, true},
		{caller{session: reviewer}, true, false, true},
		{caller{session: reviewer}, false, false, false},
		{caller{session: coder}, true, false, false},
		{caller{session: coder}, false, true, false},
		{caller{session: "chat-KEY"}, true, true, false},
		{caller{}, true, true, false},
	} {
		if got := fixesCheck(c.who, c.fixes, c.outputs); got != c.want {
			t.Errorf("%+v, fixes %t, outputs %t: %t, want %t", c.who, c.fixes, c.outputs, got, c.want)
		}
	}
}

func TestSummarizeMake(t *testing.T) {
	t.Parallel()

	long := make([]string, 0, 100)
	for i := range 100 {
		long = append(long, "line "+strconv.Itoa(i))
	}

	var oks strings.Builder

	oks.WriteString("FAIL\tpatrol/y\t0.2s\n")

	for i := range 30 {
		oks.WriteString("ok  \tpatrol/p" + strconv.Itoa(i) + "\t0.1s\n")
	}

	if got := summarizeMake(oks.String(), 0); !strings.HasPrefix(got, "FAIL\tpatrol/y") || strings.Count(got, "\n") != 20 {
		t.Errorf("FAIL among many ok: %q", got)
	}

	for _, c := range []struct {
		name, out string
		exit      int
		want      string
	}{
		{"rstest", "noise\ntest result: ok. 5 passed; 0 failed\n", 0, "test result: ok. 5 passed; 0 failed"},
		{"go", "noise\nok  \tpatrol/x\t0.1s\nFAIL\tpatrol/y\t0.2s\n", 0, "FAIL\tpatrol/y\t0.2s\nok  \tpatrol/x\t0.1s"},
		{"vitest", " Test Files  3 passed (3)\n      Tests  10 passed (10)\n   Duration 2s\n", 0, " Test Files  3 passed (3)\n      Tests  10 passed (10)"},
		{"none", "noise\n", 0, ""},
		{"phpunit ok", "....  3839 / 3839 (100%)\n\nOK (12 tests, 34 assertions)\n", 0, "OK (12 tests, 34 assertions)"},
		{
			"phpunit failure", "..F\n\nFAILURES!\nTests: 3, Assertions: 3, Failures: 1.\n", 1,
			"FAILURES!\nTests: 3, Assertions: 3, Failures: 1.\n--- last lines:\n" +
				"..F\n\nFAILURES!\nTests: 3, Assertions: 3, Failures: 1.",
		},
		{
			"phpunit error", "..E\n\nERRORS!\nTests: 3, Assertions: 2, Errors: 1.\n", 2,
			"ERRORS!\nTests: 3, Assertions: 2, Errors: 1.\n--- last lines:\n" +
				"..E\n\nERRORS!\nTests: 3, Assertions: 2, Errors: 1.",
		},
		{"tail", strings.Join(long, "\n") + "\n", 1, "line 60\n" + strings.Join(long[61:], "\n")},
	} {
		if got := summarizeMake(c.out, c.exit); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRunLoggedPrintsPathFirst(t *testing.T) { //nolint:paralleltest // swaps os.Stdout
	dir := t.TempDir()

	f, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}

	stdout := os.Stdout
	os.Stdout = f

	_, runErr := runLogged(t.Context(), &makeQuiet{limit: time.Minute}, filepath.Join(dir, "steps"), nil,
		[]string{"sh", "-c", `grep -q "^make log: " "$0"`, f.Name()})

	os.Stdout = stdout

	_ = f.Close()

	if runErr != nil {
		t.Fatalf("the target saw no log path: %v", runErr)
	}

	printed, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}

	if n := strings.Count(string(printed), "make log: "); n != 1 {
		t.Errorf("%d log paths in stdout %q", n, printed)
	}
}

func TestMakeCheckerWritesStepLog(t *testing.T) { //nolint:paralleltest // swaps os.Stdout
	dir := filepath.Join(t.TempDir(), "steps")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	stdout := os.Stdout
	os.Stdout = w

	_, runErr := runLogged(t.Context(), &makeQuiet{limit: time.Minute}, dir, nil,
		[]string{"sh", "-c", "echo noise; echo 'test result: ok. 2 passed; 0 failed'"})

	os.Stdout = stdout

	_ = w.Close()

	printed, _ := io.ReadAll(r)

	if runErr != nil {
		t.Fatal(runErr)
	}

	logs, _ := filepath.Glob(filepath.Join(dir, "make-*.log"))
	if len(logs) != 1 {
		t.Fatalf("logs = %v", logs)
	}

	full, _ := os.ReadFile(logs[0])
	if !strings.Contains(string(full), "noise") {
		t.Errorf("log %q lacks the full output", full)
	}

	got := string(printed)
	if strings.Contains(got, "noise") || !strings.Contains(got, logs[0]) || !strings.Contains(got, "exit code: 0") ||
		!strings.Contains(got, "2 passed") {
		t.Errorf("stdout = %q", got)
	}
}

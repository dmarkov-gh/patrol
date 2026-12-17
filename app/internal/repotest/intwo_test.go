package repotest_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

var halvesPID = regexp.MustCompile(`pid (\d+)`)

// halvesRun is what go test -json said of the fixture: the count of each "ACTION TEST", the package's TEST empty, and
// the pid each test ran in.
type halvesRun struct {
	events map[string]int
	pids   map[string]string
	cached bool
}

func runHalves(t *testing.T, env []string, args ...string) halvesRun {
	t.Helper()

	// go test's cache sees the fixture only through this process's own reads.
	if _, err := os.ReadFile("testdata/halves/halves_test.go"); err != nil {
		t.Fatal(err)
	}

	args = append([]string{"test", "-json", "-vet=off", "-parallel=2"}, args...)
	cmd := exec.CommandContext(t.Context(), "go", append(args, "./testdata/halves")...)
	cmd.Env = append(os.Environ(), env...)

	var stderr strings.Builder

	cmd.Stderr = &stderr
	out, _ := cmd.Output()

	got := halvesRun{events: map[string]int{}, pids: map[string]string{}}

	for line := range bytes.Lines(out) {
		var e struct {
			Action string `json:"action"`
			Test   string `json:"test"`
			Output string `json:"output"`
		}

		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatalf("%v in %s\n%s", err, out, stderr.String())
		}

		got.events[e.Action+" "+e.Test]++

		if m := halvesPID.FindStringSubmatch(e.Output); m != nil {
			got.pids[e.Test] = m[1]
		}

		got.cached = got.cached || strings.Contains(e.Output, "(cached)")
	}

	if got.events["pass "]+got.events["fail "] != 1 || len(got.pids) == 0 {
		t.Fatalf("want one package result and a test run:\n%s\n%s", out, stderr.String())
	}

	return got
}

func wantEvents(t *testing.T, got halvesRun, want map[string]int) {
	t.Helper()

	for event, n := range want {
		if got.events[event] != n {
			t.Errorf("%d events %q, want %d in %v", got.events[event], event, n, got.events)
		}
	}
}

func TestInTwoRunsEachTestOnce(t *testing.T) {
	t.Parallel()

	got := runHalves(t, nil, "-count=1")
	wantEvents(t, got, map[string]int{
		"run TestA": 1, "run TestB": 1, "run TestC": 1, "run TestD": 1,
		"pass TestA": 1, "pass TestB": 1, "pass TestC": 1, "pass TestD": 1, "pass ": 1,
	})

	if p := got.pids; p["TestA"] != p["TestC"] || p["TestB"] != p["TestD"] || p["TestA"] == p["TestB"] {
		t.Errorf("pids %v, want A and C in one process, B and D in another", p)
	}

	got = runHalves(t, nil, "-count=1", "-run=^TestB$")
	wantEvents(t, got, map[string]int{"run TestA": 0, "run TestB": 1, "run TestC": 0, "run TestD": 0, "pass ": 1})
}

func TestInTwoFailsWithEitherHalf(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, env string
		want      map[string]int
	}{
		{"the parent's test", "HALVES_TestA=fail", map[string]int{"fail TestA": 1, "pass TestB": 1, "pass TestC": 1, "pass TestD": 1, "fail ": 1}},
		{"the child's test", "HALVES_TestB=fail", map[string]int{"pass TestA": 1, "fail TestB": 1, "pass TestC": 1, "pass TestD": 1, "fail ": 1}},
		{"the child's end", "HALVES_TestB=exit", map[string]int{"pass TestA": 1, "pass TestB": 0, "pass TestC": 1, "fail ": 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantEvents(t, runHalves(t, []string{c.env}, "-count=1"), c.want)
		})
	}
}

func TestInTwoCacheSeesTheChildsInputs(t *testing.T) {
	t.Parallel()
	runHalves(t, nil)

	if got := runHalves(t, nil); !got.cached {
		t.Errorf("the second run is not cached: %v", got.events)
	}

	wantEvents(t, runHalves(t, []string{"HALVES_TestB=fail"}), map[string]int{"fail TestB": 1, "fail ": 1})
}

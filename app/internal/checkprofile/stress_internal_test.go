package checkprofile

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const stressTests = `package p

import "testing"

var runs int

func TestA(t *testing.T) {
	runs++
	if runs == 2 {
		t.Fatalf("flaked on run %d", runs)
	}
}

func TestB(t *testing.T) { t.Fatal("other failure text") }

func TestC(t *testing.T) {}
`

const panicTests = `package p

import "testing"

func TestA(t *testing.T) { panic("boom") }

func TestB(t *testing.T) { t.Fatal("other failure text") }
`

const exitTests = `package m

import (
	"fmt"
	"os"
	"testing"
)

func TestMain(*testing.M) {
	fmt.Println("no database here")
	os.Exit(3)
}

func TestA(t *testing.T) {}
`

func stressLane(t *testing.T, tests string) string {
	t.Helper()

	lane := t.TempDir()
	write(t, filepath.Join(lane, appDir), "go.mod", "module fixture\n\ngo 1.24\n")
	write(t, filepath.Join(lane, appDir, "p"), "p_test.go", tests)

	return lane
}

func stress(t *testing.T, lane, pattern string, count int) (string, error) {
	t.Helper()

	var out bytes.Buffer

	err := Stress(t.Context(), StressOptions{Lane: lane, Pkg: "./p", Run: regexp.MustCompile(pattern), Count: count, Parallel: 4}, &out)

	return out.String(), err
}

func TestStressShowsOnlyNamed(t *testing.T) {
	t.Parallel()

	lane := stressLane(t, stressTests)

	out, err := stress(t, lane, "^TestA$", 3)
	if !errors.Is(err, ErrFailed) {
		t.Fatalf("err %v, want ErrFailed:\n%s", err, out)
	}

	for _, want := range []string{"TestA: ran 3 of 3, failed 1", "flaked on run 2", "other tests failed: 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}

	if strings.Contains(out, "other failure text") || strings.Contains(out, "TestB") {
		t.Errorf("an unmatched test shows in:\n%s", out)
	}

	out, err = stress(t, lane, "^TestC$", 2)
	if err != nil || !strings.Contains(out, "TestC: ran 2 of 2, failed 0") || !strings.Contains(out, "other tests failed: 2") {
		t.Errorf("only unmatched failures: %v\n%s", err, out)
	}
}

func TestStressOnly(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	err := Stress(t.Context(), StressOptions{Lane: stressLane(t, stressTests), Pkg: "./p", Run: regexp.MustCompile("."),
		Only: []string{"TestA"}, Count: 3, Parallel: 4}, &out)
	if !errors.Is(err, ErrFailed) {
		t.Fatalf("err %v, want ErrFailed:\n%s", err, out.String())
	}

	if !strings.Contains(out.String(), "TestA:") || !strings.Contains(out.String(), "failed: 0") {
		t.Errorf("TestA missing or another test failed:\n%s", out.String())
	}

	if strings.Contains(out.String(), "TestB") || strings.Contains(out.String(), "TestC") {
		t.Errorf("a test outside Only ran:\n%s", out.String())
	}
}

const envTests = `package p

import (
	"os"
	"testing"
)

var tagged bool

func TestEnv(t *testing.T) {
	if os.Getenv("STRESS_FIXTURE") != "1" || !tagged {
		t.Fatalf("env %q, tagged %v", os.Getenv("STRESS_FIXTURE"), tagged)
	}
}
`

func TestStressEnv(t *testing.T) {
	t.Parallel()

	lane := stressLane(t, envTests)
	write(t, filepath.Join(lane, appDir, "p"), "tagged_test.go", "//go:build !cgo\n\npackage p\n\nfunc init() { tagged = true }\n")

	opts := StressOptions{Lane: lane, Pkg: "./p", Run: regexp.MustCompile("^TestEnv$"), Count: 1, Parallel: 1}

	var out bytes.Buffer

	if err := Stress(t.Context(), opts, &out); !errors.Is(err, ErrFailed) {
		t.Fatalf("without Env: err %v, want ErrFailed:\n%s", err, out.String())
	}

	opts.Env = append(os.Environ(), "STRESS_FIXTURE=1", "CGO_ENABLED=0")

	out.Reset()

	if err := Stress(t.Context(), opts, &out); err != nil {
		t.Errorf("with Env: %v\n%s", err, out.String())
	}
}

func TestStressCutRun(t *testing.T) {
	t.Parallel()

	lane := stressLane(t, panicTests)
	write(t, filepath.Join(lane, appDir, "m"), "m_test.go", exitTests)

	for _, c := range []struct {
		pkg, pattern string
		want         []string
	}{
		{"./p", "^TestA$", []string{"the run was cut: panic: boom", "TestA: ran 1 of 2"}},
		{"./p", "^TestB$", []string{"the run was cut: panic: boom", "p_test.go"}},
		{"./m", "^TestA$", []string{"the run was cut: exit status 3", "no database here"}},
	} {
		var out bytes.Buffer

		err := Stress(t.Context(), StressOptions{Lane: lane, Pkg: c.pkg, Run: regexp.MustCompile(c.pattern), Count: 2, Parallel: 4}, &out)
		if !errors.Is(err, ErrFailed) {
			t.Errorf("%s %s: err %v, want ErrFailed:\n%s", c.pkg, c.pattern, err, out.String())
		}

		for _, want := range c.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s %s: missing %q in:\n%s", c.pkg, c.pattern, want, out.String())
			}
		}
	}
}

func TestStressCutCause(t *testing.T) {
	t.Parallel()

	const (
		open  = `{"Action":"run","Test":"TestA"}` + "\n" + `{"Action":"output","Test":"TestA","Output":"waiting\n"}` + "\n"
		timed = open + `{"Action":"output","Test":"TestA","Output":"panic: test timed out after 1s\n"}` + "\n"
		torn  = `{"Action":"output","Output":"PASS\n"}` + "\n" + `{"Action":"pa`
	)

	exit := errors.New("exit status 1")

	for name, c := range map[string]struct {
		events          string
		end             runEnd
		cause, fragment string
	}{
		"timeout": {timed, runEnd{exit: exit}, "-test.timeout", "panic: test timed out after 1s"},
		"limit":   {open, runEnd{stop: context.DeadlineExceeded, exit: exit}, "command limit", "waiting"},
		"signal":  {open, runEnd{stop: context.Canceled, exit: exit}, "signal", "waiting"},
		"torn":    {torn, runEnd{}, "without finishing", "PASS"},
	} {
		s, err := tallyEvents(strings.NewReader(c.events))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		cause, fragment := cutCause(c.end, s)
		if !s.cut(c.end) || !strings.Contains(cause, c.cause) || !strings.Contains(fragment, c.fragment) {
			t.Errorf("%s: cut %v, cause %q, fragment %q", name, s.cut(c.end), cause, fragment)
		}
	}
}

func TestStressNoMatch(t *testing.T) {
	t.Parallel()

	if _, err := stress(t, stressLane(t, stressTests), "^TestNone$", 1); !errors.Is(err, errNoMatch) {
		t.Errorf("err %v, want no match", err)
	}
}

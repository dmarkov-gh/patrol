package checkprofile

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/proc"
)

const (
	stressLimit   = 9*time.Minute + 30*time.Second
	stressMargin  = 20 * time.Second
	stressTail    = 40
	stressOutput  = 60
	noWorktree    = "stress needs a worktree"
	cpusEnv       = "PATROL_CPUS"
	stressNiceInc = "10"
	panicLine     = "panic: "
	timeoutLine   = panicLine + "test timed out after"
	fatalLine     = "fatal error: "
)

var (
	errNoMatch = errors.New("the pattern matches no test of the package")
	errNoTests = errors.New("the package has no tests")
)

// StressOptions names what Stress runs: the package Pkg of the worktree Lane, Count times with Parallel tests at once,
// the tests Only names or all; only the tests Run matches are reported. Env, set, replaces the build's and run's environment.
type StressOptions struct {
	Lane, Pkg       string
	Run             *regexp.Regexp
	Only, Env       []string
	Count, Parallel int
	Race            bool
}

// runEnd is how the binary's run ended: stop is set by the command limit or a signal.
type runEnd struct {
	stop, exit error
}

// stream is test2json's output; crash runs from its first panic or fatal line, final says PASS or FAIL ended it.
type stream struct {
	tallies      map[string]*tally
	loose, crash []string
	final        bool
}

// tally is what the runs of one top-level test came to.
type tally struct {
	runs, failed int
	longest      float64
	open         bool
	first        string // the output of its first failure, subtests included
	live         []string
}

// Stress runs the whole package under load and writes the tally of each test Run matches and how many others failed;
// a cut run, with its cause and log from any test, or a matched test that failed or ran short gives ErrFailed.
func Stress(ctx context.Context, o StressOptions, w io.Writer) error { //nolint:gocritic // a value, as its callers build it
	if o.Lane == "" {
		return errors.New(noWorktree)
	}

	ctx, cancel := context.WithTimeout(ctx, stressLimit)
	defer cancel()

	tmp, err := os.MkdirTemp("", "checkstress")
	if err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	mod, bin := filepath.Join(o.Lane, appDir), filepath.Join(tmp, "stress.test")

	if berr := buildStress(ctx, &o, mod, bin); berr != nil {
		return berr
	}

	out, end, err := runStress(ctx, &o, mod, bin)
	if err != nil {
		return err
	}

	s, err := tallyEvents(out)
	if err != nil {
		return err
	}

	return reportStress(w, &o, s, end)
}

// buildStress builds the package's test binary at bin and checks that test2json is there.
func buildStress(ctx context.Context, o *StressOptions, mod, bin string) error {
	args := []string{"test", "-c", "-trimpath", proc.TestTags, "-o", bin}
	if o.Race {
		args = append(args, "-race")
	}

	p := os.Getenv(cpusEnv)
	if v, ok := o.envValue(cpusEnv); ok {
		p = v
	}

	if p != "" {
		args = append(args, "-p", p)
	}

	if err := o.output(ctx, mod, append(args, o.Pkg)...); err != nil {
		return fmt.Errorf("build: %w", err)
	}

	if _, err := os.Stat(bin); err != nil {
		return fmt.Errorf("%w: %s", errNoTests, o.Pkg)
	}

	if err := o.output(ctx, mod, "tool", "-n", "test2json"); err != nil {
		return fmt.Errorf("build test2json: %w", err)
	}

	return nil
}

// runStress runs the binary and returns its output as a test2json stream and how the binary itself ended, which is
// no error here.
func runStress(ctx context.Context, o *StressOptions, mod, bin string) (out io.Reader, end runEnd, err error) {
	left := max(time.Until(deadlineOf(ctx))-stressMargin, time.Minute)

	cmd := command(ctx, filepath.Join(mod, filepath.FromSlash(o.Pkg)), "nice", "-n", stressNiceInc, bin,
		"-test.v=test2json", "-test.count="+strconv.Itoa(o.Count), "-test.parallel="+strconv.Itoa(o.Parallel),
		"-test.timeout="+left.Round(time.Second).String(), "-test.paniconexit0", "-test.run="+o.onlyPattern())
	o.setEnv(cmd)

	var raw bytes.Buffer

	cmd.Stdout, cmd.Stderr = &raw, &raw

	runErr := cmd.Run()
	if errors.Is(runErr, exec.ErrWaitDelay) {
		runErr = nil
	}

	end = runEnd{stop: ctx.Err(), exit: runErr}

	if _, exited := errors.AsType[*exec.ExitError](runErr); runErr != nil && !exited && end.stop == nil {
		return nil, runEnd{}, fmt.Errorf("stress: %w", runErr)
	}

	// An empty framing line makes test2json emit the result reports a crash left pending.
	raw.WriteString("\x16=== NAME  \n")

	out, err = o.convert(context.WithoutCancel(ctx), mod, &raw)

	return out, end, err
}

// convert turns a test binary's output into test2json's stream.
func (o *StressOptions) convert(ctx context.Context, mod string, raw io.Reader) (io.Reader, error) {
	ctx, cancel := context.WithTimeout(ctx, stressMargin)
	defer cancel()

	cmd := command(ctx, mod, "go", "tool", "test2json", "-t")
	o.setEnv(cmd)

	var out, stderr bytes.Buffer

	cmd.Stdin, cmd.Stdout, cmd.Stderr = raw, &out, &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("test2json: %w\n%s", err, stderr.String())
	}

	return &out, nil
}

// onlyPattern is the -test.run pattern of Only; empty, which matches every test, when Only is unset.
func (o *StressOptions) onlyPattern() string {
	if len(o.Only) == 0 {
		return ""
	}

	return NamesPattern(o.Only)
}

// NamesPattern is the regexp that matches exactly the test names.
func NamesPattern(names []string) string {
	quoted := make([]string, len(names))
	for k, name := range names {
		quoted[k] = regexp.QuoteMeta(name)
	}

	return "^(" + strings.Join(quoted, "|") + ")$"
}

// setEnv puts Env, when set, on cmd as its whole environment.
func (o *StressOptions) setEnv(cmd *exec.Cmd) {
	if len(o.Env) > 0 {
		cmd.Env = append(slices.Clone(o.Env), "GOWORK=off")
	}
}

// output runs a go command under o's environment; its output matters only in its error.
func (o *StressOptions) output(ctx context.Context, dir string, args ...string) error {
	cmd := command(ctx, dir, "go", args...)
	o.setEnv(cmd)

	out, err := cmd.CombinedOutput()

	if ctx.Err() != nil {
		return fmt.Errorf("go: %w", ctx.Err())
	}

	if err != nil {
		return fmt.Errorf("go: %w\n%s", err, out)
	}

	return nil
}

// envValue is the last value of key in Env, if it has one.
func (o *StressOptions) envValue(key string) (string, bool) {
	for _, kv := range slices.Backward(o.Env) {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v, true
		}
	}

	return "", false
}

func deadlineOf(ctx context.Context) time.Time {
	d, _ := ctx.Deadline()

	return d
}

// tallyEvents reads test2json's stream; one that breaks off inside an event is not final.
func tallyEvents(r io.Reader) (*stream, error) {
	s := &stream{tallies: map[string]*tally{}}

	dec := json.NewDecoder(bufio.NewReader(r))

	for {
		var e event

		if err := dec.Decode(&e); errors.Is(err, io.EOF) {
			return s, nil
		} else if errors.Is(err, io.ErrUnexpectedEOF) {
			s.final = false

			return s, nil
		} else if err != nil {
			return nil, fmt.Errorf("read test2json: %w", err)
		}

		s.take(&e)
	}
}

// take counts one event of the stream.
func (s *stream) take(e *event) {
	if len(s.crash) > 0 || strings.HasPrefix(e.Output, panicLine) || strings.HasPrefix(e.Output, fatalLine) {
		if e.Output != "" && len(s.crash) < stressTail {
			s.crash = append(s.crash, e.Output)
		}
	}

	if e.Test == "" {
		if e.Output != "" {
			s.loose = append(s.loose, e.Output)
		}

		s.final = s.final || e.Output == "PASS\n" || e.Output == "FAIL\n"

		return
	}

	top, _, sub := strings.Cut(e.Test, "/")

	t := s.tallies[top]
	if t == nil {
		t = &tally{}
		s.tallies[top] = t
	}

	t.take(e, sub)
}

// cut says whether the run ended before the binary finished its tests.
func (s *stream) cut(end runEnd) bool {
	return end.stop != nil || len(s.crash) > 0 || !s.final ||
		slices.ContainsFunc(slices.Collect(maps.Values(s.tallies)), func(t *tally) bool { return t.open })
}

// take counts e, an event of this top-level test or of one of its subtests.
func (t *tally) take(e *event, sub bool) {
	if e.Output != "" {
		t.live = append(t.live, e.Output)
	}

	switch {
	case sub:
	case e.Action == actionRun:
		t.open = true
	case slices.Contains([]string{actionPass, actionFail, actionSkip}, e.Action):
		t.open = false
		t.runs++
		t.longest = max(t.longest, e.Elapsed)

		if e.Action == actionFail {
			t.failed++

			if t.first == "" {
				t.first = strings.Join(t.live[max(len(t.live)-stressOutput, 0):], "")
			}
		}

		t.live = nil
	}
}

// reportStress prints the matched tests and returns ErrFailed for a matched one that failed, did not end or ran short.
func reportStress(w io.Writer, o *StressOptions, s *stream, end runEnd) error {
	matched, others := matchedTests(o.Run, s.tallies)
	cut := s.cut(end)

	if len(matched) == 0 && !cut {
		return fmt.Errorf("%w: %s", errNoMatch, o.Run)
	}

	bad := false

	for _, name := range matched {
		bad = printTally(w, name, s.tallies[name], o.Count) || bad
	}

	_, _ = fmt.Fprintf(w, "other tests failed: %d\n", others)

	if cut {
		bad = true

		cause, fragment := cutCause(end, s)
		_, _ = fmt.Fprintf(w, "the run was cut: %s\n", cause)

		if fragment != "" {
			_, _ = fmt.Fprintf(w, "%s\n", fragment)
		}
	}

	if bad {
		return ErrFailed
	}

	return nil
}

// matchedTests are the sorted names the pattern matches, and how many others failed or did not end.
func matchedTests(run *regexp.Regexp, tallies map[string]*tally) (matched []string, others int) {
	for _, name := range slices.Sorted(maps.Keys(tallies)) {
		if run.MatchString(name) {
			matched = append(matched, name)
		} else if tallies[name].failed > 0 || tallies[name].open {
			others++
		}
	}

	return matched, others
}

// printTally prints one matched test and says whether it failed, did not end or ran short of count.
func printTally(w io.Writer, name string, t *tally, count int) bool {
	_, _ = fmt.Fprintf(w, "%s: ran %d of %d, failed %d, longest %.2fs\n", name, t.runs, count, t.failed, t.longest)

	if t.first != "" {
		_, _ = fmt.Fprintf(w, "first failure:\n%s\n", strings.TrimRight(t.first, "\n"))
	}

	return t.failed > 0 || t.runs < count || t.open
}

// cutCause names the one cause of a cut run and the log related to it: from the first panic or fatal line on, else the
// end of the unowned output, else of the open tests' output.
func cutCause(end runEnd, s *stream) (cause, fragment string) {
	var first string
	if len(s.crash) > 0 {
		first, _, _ = strings.Cut(s.crash[0], "\n")
	}

	switch {
	case errors.Is(end.stop, context.DeadlineExceeded):
		cause = "the command limit of " + stressLimit.String() + " ended it"
	case end.stop != nil:
		cause = "a signal ended it"
	case strings.HasPrefix(first, timeoutLine):
		cause = "the test binary hit its -test.timeout"
	case first != "":
		cause = first
	case end.exit != nil:
		cause = end.exit.Error()
	default:
		cause = "the test binary ended without finishing its tests"
	}

	if len(s.crash) > 0 {
		lines := strings.Split(strings.TrimRight(strings.Join(s.crash, ""), "\n"), "\n")

		return cause, strings.Join(lines[:min(len(lines), stressTail)], "\n")
	}

	text := strings.Join(s.loose, "")
	if strings.TrimSpace(text) == "" {
		var live []string

		for _, name := range slices.Sorted(maps.Keys(s.tallies)) {
			if t := s.tallies[name]; t.open {
				live = append(live, t.live...)
			}
		}

		text = strings.Join(live, "")
	}

	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")

	return cause, strings.Join(lines[max(len(lines)-stressTail, 0):], "\n")
}

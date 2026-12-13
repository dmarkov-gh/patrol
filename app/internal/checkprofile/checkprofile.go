// Package checkprofile compares the test times of one Go package between a base commit and a HEAD commit or worktree.
package checkprofile

import (
	"archive/tar"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"patrol/internal/proc"
	"patrol/internal/session"
)

// Mode is how the tests of a run are scheduled.
type Mode string

// The modes of a run.
const (
	Serial   Mode = "serial"
	Parallel Mode = "parallel"
)

const (
	appDir     = "app"
	baseLabel  = "base"
	headLabel  = "HEAD"
	actionRun  = "run"
	actionFail = "fail"
	actionPass = "pass"
	actionSkip = "skip"
	pairMean   = 2
	tailLines  = 30
	dirPerm    = 0o750
	colPad     = 2
)

// The -test.timeout of a mode's test binary.
const (
	serialTimeout   = time.Hour
	parallelTimeout = 20 * time.Minute
)

var (
	// ErrFailed is a run with a failed test or test binary, reported after the tables.
	ErrFailed     = errors.New("tests failed")
	errNoPackage  = errors.New("no side has tests to run")
	errUnsafePath = errors.New("archive entry leaves its dir")
)

// Side is one revision of the repo: Dir is its root.
type Side struct{ Label, Dir string }

// Options names what Run compares: Base, a commit of Repo, against HEAD, which is the worktree Lane or, with Lane
// empty, Repo's commit Head; OneSide runs HEAD alone.
type Options struct {
	Repo, Base, Head, Lane, Pkg string
	Modes                       []Mode
	OneSide                     bool
	// Runs is how many times each mode runs every side, alternating base and HEAD; below 1 means 1.
	Runs int
	// Parallel is the -test.parallel of the parallel mode and Procs the GOMAXPROCS of every test run; 0 keeps the default
	// (the inherited GOMAXPROCS, else the cores).
	Parallel, Procs int
	// Git counts the git processes by test and first argument, and over the package by caller and argv shape.
	Git bool
}

type build struct {
	Side

	bin, pkgDir string
}

type result struct {
	seconds float64
	failed  bool
}

type measure struct {
	wall, user, sys time.Duration
	tests           map[string]result
	failed          bool
	tail            string
	// git is the count of git processes; nil without Options.Git.
	git *gitCounts
}

// Run builds each side's test binary in its own temp dir, runs it once per mode and writes the comparison to w.
func Run(ctx context.Context, o Options, w io.Writer) error { //nolint:gocritic // one call per command
	tmp, err := os.MkdirTemp("", "checkprofile")
	if err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	sides, err := prepare(ctx, &o, tmp, w)
	if err != nil {
		return err
	}

	builds, err := buildSides(ctx, sides, o.Pkg, tmp, w)
	if err != nil {
		return err
	}

	// An unbuilt test2json would add its build to the first timed run.
	if err = output(ctx, filepath.Join(builds[0].Dir, appDir), "tool", "-n", "test2json"); err != nil {
		return fmt.Errorf("build test2json: %w", err)
	}

	return runModes(ctx, &o, sides, builds, w)
}

func runModes(ctx context.Context, o *Options, sides []Side, builds []build, w io.Writer) error {
	failed := false
	runs := max(o.Runs, 1)

	for _, mode := range o.Modes {
		all := map[string][]measure{}

		parallel, procs := o.effective(mode)
		_, _ = fmt.Fprintf(w, "%s: -test.parallel=%d GOMAXPROCS=%d\n", mode, parallel, procs)

		for n := 1; n <= runs; n++ {
			for _, b := range builds {
				m, err := runTests(ctx, b, mode, o)
				if err != nil {
					return err
				}

				all[b.Label] = append(all[b.Label], m)
				failed = failed || m.failed

				if runs > 1 {
					_, _ = fmt.Fprintf(w, "%s run %d/%d %s: wall %s s\n", mode, n, runs, b.Label, seconds(m.wall.Seconds()))
				}
			}
		}

		got := map[string]measure{}
		for label, ms := range all {
			got[label] = median(ms)
		}

		report(w, mode, sides, got)
		reportGit(w, mode, sides, got)
	}

	if failed {
		return ErrFailed
	}

	return nil
}

// prepare lays out the sides to run, base first, exporting each one that is a commit.
func prepare(ctx context.Context, o *Options, tmp string, w io.Writer) ([]Side, error) {
	var sides []Side

	if o.OneSide {
		_, _ = fmt.Fprintf(w, "HEAD has no change on base %s: running HEAD once\n", o.Base)
	} else {
		dir, err := Export(ctx, o.Repo, o.Base, tmp, baseLabel)
		if err != nil {
			return nil, err
		}

		sides = append(sides, Side{baseLabel, dir})
	}

	head := o.Lane
	if head == "" {
		_, _ = fmt.Fprintf(w, "HEAD is commit %s\n", o.Head)

		dir, err := Export(ctx, o.Repo, o.Head, tmp, headLabel)
		if err != nil {
			return nil, err
		}

		head = dir
	}

	return append(sides, Side{headLabel, head}), nil
}

// Export unpacks the whole tree of repo's commit sha into label's own dir under tmp and returns it.
func Export(ctx context.Context, repo, sha, tmp, label string) (string, error) {
	dir := filepath.Join(tmp, "src-"+label)
	file := dir + ".tar"

	if _, err := proc.Git(ctx, repo, "archive", "--format=tar", "-o", file, sha); err != nil {
		return "", fmt.Errorf("export %s: %w", label, err)
	}

	f, err := os.Open(file)
	if err != nil {
		return "", fmt.Errorf("open archive: %w", err)
	}

	defer func() { _ = f.Close() }()

	if err = os.Mkdir(dir, dirPerm); err != nil {
		return "", fmt.Errorf("%s dir: %w", label, err)
	}

	return dir, unpack(f, dir)
}

func unpack(r io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open base dir: %w", err)
	}

	defer func() { _ = root.Close() }()

	tr := tar.NewReader(r)

	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}

		if err = unpackEntry(root, h, tr); err != nil {
			return fmt.Errorf("unpack %s: %w", h.Name, err)
		}
	}
}

func unpackEntry(root *os.Root, h *tar.Header, r io.Reader) error {
	name := filepath.Clean(h.Name)
	if !filepath.IsLocal(name) {
		return errUnsafePath
	}

	switch h.Typeflag {
	case tar.TypeDir:
		return root.MkdirAll(name, dirPerm) //nolint:wrapcheck // the caller names the entry
	case tar.TypeSymlink:
		return root.Symlink(h.Linkname, name) //nolint:wrapcheck // the caller names the entry
	case tar.TypeReg:
		if err := root.MkdirAll(filepath.Dir(name), dirPerm); err != nil {
			return err //nolint:wrapcheck // the caller names the entry
		}

		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, h.FileInfo().Mode().Perm())
		if err != nil {
			return err //nolint:wrapcheck // the caller names the entry
		}

		_, err = io.Copy(f, r)

		return errors.Join(err, f.Close())
	}

	return nil
}

// command is a child in its own process group, so a cancel kills what it started too.
func command(ctx context.Context, dir, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // argv built by this package, no shell
	cmd.Dir = dir

	cmd.Env = append(proc.Environ(session.Env), "GOWORK=off")
	proc.OwnGroup(cmd)
	cmd.WaitDelay = time.Second

	return cmd
}

// output runs a go command whose output matters only in its error.
func output(ctx context.Context, dir string, args ...string) error {
	out, err := command(ctx, dir, "go", args...).CombinedOutput()

	if ctx.Err() != nil {
		return fmt.Errorf("go: %w", ctx.Err())
	}

	if err != nil {
		return fmt.Errorf("go: %w\n%s", err, out)
	}

	return nil
}

// buildSides builds the sides that have the package and tests, saying which do not.
func buildSides(ctx context.Context, sides []Side, pkg, tmp string, w io.Writer) ([]build, error) {
	var builds []build

	for _, s := range sides {
		mod := filepath.Join(s.Dir, appDir)
		b := build{Side: s, bin: filepath.Join(tmp, s.Label+".test"), pkgDir: filepath.Join(mod, filepath.FromSlash(pkg))}

		if _, err := os.Stat(b.pkgDir); errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(w, "%s: package %s is missing\n", s.Label, pkg)

			continue
		} else if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Label, err)
		}

		if err := output(ctx, mod, "test", "-c", "-trimpath", proc.TestTags, "-o", b.bin, pkg); err != nil {
			return nil, fmt.Errorf("%s: build: %w", s.Label, err)
		}

		if _, err := os.Stat(b.bin); errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(w, "%s: package %s has no tests\n", s.Label, pkg)

			continue
		}

		builds = append(builds, b)
	}

	if len(builds) == 0 {
		return nil, errNoPackage
	}

	return builds, nil
}

// effective is the -test.parallel and the GOMAXPROCS a run of mode gets: the serial mode runs one test at a time.
func (o *Options) effective(mode Mode) (parallel, procs int) {
	procs = o.Procs

	if procs == 0 {
		procs, _ = strconv.Atoi(os.Getenv("GOMAXPROCS"))
	}

	if procs <= 0 {
		procs = runtime.NumCPU()
	}

	switch {
	case mode == Serial:
		return 1, procs
	case o.Parallel > 0:
		return o.Parallel, procs
	}

	return procs, procs
}

func runTests(ctx context.Context, b build, mode Mode, o *Options) (measure, error) {
	timeout := mode.timeout()

	args := []string{
		"-n", "10", "go", "tool", "test2json", "-t", b.bin,
		"-test.v=test2json", "-test.count=1", "-test.timeout=" + timeout.String(), "-test.paniconexit0",
	}
	if mode == Serial {
		args = append(args, "-test.parallel=1")
	} else if o.Parallel > 0 {
		args = append(args, "-test.parallel="+strconv.Itoa(o.Parallel))
	}

	cmd := command(ctx, b.pkgDir, "nice", args...)

	gitFile, done := countGitInto(cmd, o)
	defer done()

	if o.Procs > 0 {
		cmd.Env = append(slices.DeleteFunc(cmd.Env, func(kv string) bool { return strings.HasPrefix(kv, "GOMAXPROCS=") }),
			"GOMAXPROCS="+strconv.Itoa(o.Procs))
	}

	var out, stderr bytes.Buffer

	cmd.Stdout, cmd.Stderr = &out, &stderr

	start := time.Now()
	err := cmd.Run()
	m := measure{wall: time.Since(start)}

	if ctx.Err() != nil {
		return m, fmt.Errorf("%s %s: %w", b.Label, mode, ctx.Err())
	}

	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		return m, fmt.Errorf("%s %s: %w", b.Label, mode, err)
	}

	m.user, m.sys = cmd.ProcessState.UserTime(), cmd.ProcessState.SystemTime()
	m.failed = err != nil

	if gitFile != "" {
		m.git = countedGit(gitFile)
	}

	var (
		text string
		cut  bool
	)

	if m.tests, text, cut, err = parseEvents(&out); err != nil {
		return m, fmt.Errorf("%s %s: %w", b.Label, mode, err)
	}

	if m.failed {
		m.tail = failureTail(text+stderr.String(), cut, timeout)
	}

	return m, nil
}

func (m Mode) timeout() time.Duration {
	if m == Serial {
		return serialTimeout
	}

	return parallelTimeout
}

// failureTail is the end of a failed run's output, headed by the timeout that cut it.
func failureTail(output string, cut bool, timeout time.Duration) string {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	tail := strings.Join(lines[max(len(lines)-tailLines, 0):], "\n")

	if cut {
		return fmt.Sprintf("the test binary hit its -test.timeout=%s\n%s", timeout, tail)
	}

	return tail
}

// countGitInto has cmd count its git processes into a temp file when o asks; done removes the file.
func countGitInto(cmd *exec.Cmd, o *Options) (file string, done func()) {
	if !o.Git {
		return "", func() {}
	}

	f, err := os.CreateTemp("", "git-count-")
	if err != nil {
		return "", func() {}
	}

	_ = f.Close()

	cmd.Env = append(cmd.Env, proc.GitCountEnv+"="+f.Name())

	return f.Name(), func() { _ = os.Remove(f.Name()) }
}

// tempTest names the test a temp dir path belongs to: t.TempDir and os.MkdirTemp make `TestName<digits>`, a subtest's
// slashes turned into underscores; the digits are cut, so a name that ends in digits loses them too.
var tempTest = regexp.MustCompile(`/(Test[A-Za-z0-9_]*?)\d*(?:/|$)`)

// otherGit is where git calls outside a test's temp dir are counted.
const otherGit = "(other)"

// unknownCaller is where lines without a caller are counted, such as those of a base binary that writes none.
const unknownCaller = "(unknown)"

type gitCall struct{ caller, shape string }

// gitCounts is the git processes of a run: by test and first argument, and over the package by caller and argv shape.
type gitCounts struct {
	tests map[string]map[string]int
	calls map[gitCall]int
}

// countedGit reads the lines of a GitCountEnv file, nil when it cannot be read.
func countedGit(path string) *gitCounts {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	out := &gitCounts{tests: map[string]map[string]int{}, calls: map[gitCall]int{}}

	for l := range strings.Lines(string(data)) {
		fields := strings.Split(strings.TrimRight(l, "\n"), proc.GitCountSep)
		dir, args := fields[0], fields[1:]
		caller := ""

		if len(args) > 0 {
			if name, ok := strings.CutPrefix(args[0], proc.GitCountCaller); ok {
				caller, args = name, args[1:]
			}
		}

		name := otherGit
		if m := tempTest.FindStringSubmatch(dir + "/"); m != nil {
			name = m[1]
		}

		if out.tests[name] == nil {
			out.tests[name] = map[string]int{}
		}

		first := ""
		if len(args) > 0 {
			first = args[0]
		}

		out.tests[name][first]++
		out.calls[gitCall{cmp.Or(caller, unknownCaller), gitShape(args)}]++
	}

	return out
}

var (
	// hexID is a flag value that names an object.
	hexID = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	// leadingPair is a git option ahead of the subcommand that takes the next argument.
	leadingPair = regexp.MustCompile(`^-[cC]$`)
)

// gitShape is the subcommand and flags of a git argv, without paths, revs, messages and git's own leading options.
func gitShape(args []string) string {
	for len(args) > 1 && strings.HasPrefix(args[0], "-") {
		if leadingPair.MatchString(args[0]) {
			args = args[2:]
		} else {
			args = args[1:]
		}
	}

	if len(args) == 0 {
		return ""
	}

	shape, rest := []string{args[0]}, args[1:]

	switch args[0] {
	case "worktree", "remote", "stash":
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			shape = append(shape, rest[0])
		}
	}

	for _, a := range rest {
		if a == "--" {
			break
		}

		if !strings.HasPrefix(a, "-") {
			continue
		}

		if flag, value, ok := strings.Cut(a, "="); ok && strings.HasPrefix(a, "--") &&
			(flag == "--path" || strings.Contains(value, "/") || hexID.MatchString(value)) {
			a = flag + "="
		}

		shape = append(shape, a)
	}

	return strings.Join(shape, " ")
}

func reportGit(w io.Writer, mode Mode, sides []Side, got map[string]measure) {
	for _, s := range sides {
		counts := got[s.Label].git
		if counts == nil {
			continue
		}

		title := fmt.Sprintf("%s %s git processes", mode, s.Label)

		reportGitTests(w, title, counts.tests)
		reportGitCalls(w, title, counts.calls)
	}
}

func reportGitTests(w io.Writer, title string, counts map[string]map[string]int) {
	type line struct {
		name  string
		total int
	}

	lines := make([]line, 0, len(counts))
	all := 0

	for name, byArg := range counts {
		n := 0
		for _, c := range byArg {
			n += c
		}

		lines = append(lines, line{name, n})
		all += n
	}

	slices.SortFunc(lines, func(a, b line) int { return cmp.Or(cmp.Compare(b.total, a.total), strings.Compare(a.name, b.name)) })

	_, _ = fmt.Fprintf(w, "\n== %s: %d in all, by test and by first argument\n", title, all)

	for _, l := range lines[:min(gitTop, len(lines))] {
		parts := make([]string, 0, len(counts[l.name]))

		for arg, c := range counts[l.name] {
			parts = append(parts, fmt.Sprintf("%s %d", arg, c))
		}

		slices.Sort(parts)
		_, _ = fmt.Fprintf(w, "%-60s %5d  %s\n", l.name, l.total, strings.Join(parts, ", "))
	}

	if more := len(lines) - gitTop; more > 0 {
		_, _ = fmt.Fprintf(w, "%d more tests hidden\n", more)
	}
}

func reportGitCalls(w io.Writer, title string, counts map[gitCall]int) {
	calls := make([]gitCall, 0, len(counts))
	all := 0

	for c, n := range counts {
		calls = append(calls, c)
		all += n
	}

	slices.SortFunc(calls, func(a, b gitCall) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), strings.Compare(a.caller, b.caller), strings.Compare(a.shape, b.shape))
	})

	_, _ = fmt.Fprintf(w, "\n== %s: %d in all, by caller and argv shape\n", title, all)

	t := tabwriter.NewWriter(w, 0, 0, colPad, ' ', 0)
	shown := calls[:min(gitCallTop, len(calls))]

	for _, c := range shown {
		_, _ = fmt.Fprintf(t, "%s\t%s\t%d\n", c.caller, c.shape, counts[c])
		all -= counts[c]
	}

	_ = t.Flush()

	if more := len(calls) - len(shown); more > 0 {
		_, _ = fmt.Fprintf(w, "%d more rows hidden, %d processes\n", more, all)
	}
}

// gitTop and gitCallTop are how many rows the git count tables by test and by caller show.
const (
	gitTop     = 20
	gitCallTop = 40
)

type event struct {
	Action  string  `json:"action"`
	Test    string  `json:"test"`
	Output  string  `json:"output"`
	Elapsed float64 `json:"elapsed"`
}

// parseEvents reads test2json's stream into each test's result, one without an end counting as failed, and its output;
// cut says the binary hit its -test.timeout, after which no end counts: the closing one carries the whole run's time.
func parseEvents(r io.Reader) (tests map[string]result, text string, cut bool, err error) {
	tests = map[string]result{}
	open := map[string]bool{}

	var all strings.Builder

	dec := json.NewDecoder(bufio.NewReader(r))

	for {
		var e event

		if err = dec.Decode(&e); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, "", false, fmt.Errorf("read test2json: %w", err)
		}

		all.WriteString(e.Output)

		cut = cut || strings.HasPrefix(e.Output, timeoutLine)

		if e.Test == "" || cut && e.Action != actionRun {
			continue
		}

		switch e.Action {
		case actionRun:
			open[e.Test] = true
		case actionPass, actionSkip, actionFail:
			delete(open, e.Test)

			tests[e.Test] = result{seconds: e.Elapsed, failed: e.Action == actionFail}
		}
	}

	for name := range open {
		tests[name] = result{failed: true}
	}

	return tests, all.String(), cut, nil
}

type row struct {
	name  string
	delta float64
}

func report(w io.Writer, mode Mode, sides []Side, got map[string]measure) {
	_, _ = fmt.Fprintf(w, "\n== %s (seconds)\n", mode)

	t := tabwriter.NewWriter(w, 0, 0, colPad, ' ', 0)

	var header []string

	for _, s := range sides {
		header = append(header, s.Label)
	}

	if len(sides) > 1 {
		header = append(header, "delta")
	}

	line := func(name string, cells []string, note string) {
		_, _ = fmt.Fprintf(t, "%s\t%s\t%s\n", name, strings.Join(cells, "\t"), note)
	}

	line("", header, "")
	totals(line, sides, got)
	line("test", header, "")

	all := rows(sides, got)
	shown := shortlist(all, sides, got)

	for _, r := range shown {
		cells, note := testCells(r, sides, got)
		line(r.name, cells, note)
	}

	_ = t.Flush()

	if hidden := len(all) - len(shown); hidden > 0 {
		_, _ = fmt.Fprintf(w, "%d more tests hidden\n", hidden)
	}

	for _, s := range sides {
		if m := got[s.Label]; m.failed {
			_, _ = fmt.Fprintf(w, "\n%s %s run failed, its last output:\n%s\n", s.Label, mode, m.tail)
		}
	}
}

func totals(line func(string, []string, string), sides []Side, got map[string]measure) {
	for _, total := range []struct {
		name string
		of   func(measure) time.Duration
	}{
		{"wall", func(m measure) time.Duration { return m.wall }},
		{"user", func(m measure) time.Duration { return m.user }},
		{"sys", func(m measure) time.Duration { return m.sys }},
	} {
		var cells []string

		for _, s := range sides {
			if m, ok := got[s.Label]; ok {
				cells = append(cells, seconds(total.of(m).Seconds()))
			} else {
				cells = append(cells, "-")
			}
		}

		if len(sides) > 1 {
			delta := "-"
			if len(got) == len(sides) {
				delta = signed(total.of(got[headLabel]).Seconds() - total.of(got[baseLabel]).Seconds())
			}

			cells = append(cells, delta)
		}

		line(total.name, cells, "")
	}
}

func testCells(r row, sides []Side, got map[string]measure) (cells []string, note string) {
	var notes, present []string

	for _, s := range sides {
		res, ok := got[s.Label].tests[r.name]
		if !ok {
			cells = append(cells, "-")

			continue
		}

		present = append(present, s.Label)
		cells = append(cells, seconds(res.seconds))

		if res.failed {
			notes = append(notes, "FAIL "+s.Label)
		}
	}

	if len(sides) > 1 {
		cells = append(cells, signed(r.delta))

		if len(present) == 1 {
			notes = append(notes, present[0]+" only")
		}
	}

	return cells, strings.Join(notes, ", ")
}

// rows is every test of either side, the largest change first, a missing side counting as zero; one side: slowest first.
func rows(sides []Side, got map[string]measure) []row {
	seen := map[string]float64{}

	for _, s := range sides {
		sign := 1.0
		if len(sides) > 1 && s.Label == baseLabel {
			sign = -1
		}

		for name, r := range got[s.Label].tests {
			seen[name] += sign * r.seconds
		}
	}

	out := make([]row, 0, len(seen))
	for name, d := range seen {
		out = append(out, row{name, d})
	}

	slices.SortFunc(out, func(a, b row) int {
		return cmp.Or(cmp.Compare(math.Abs(b.delta), math.Abs(a.delta)), cmp.Compare(a.name, b.name))
	})

	return out
}

func seconds(s float64) string { return fmt.Sprintf("%.2f", s) }

func signed(s float64) string { return fmt.Sprintf("%+.2f", s) }

// shownTests is how many tests a table keeps, besides the failed ones and those on one side only.
const shownTests = 20

// shortlist keeps the first shownTests rows of the sorted rows, and every row of a test that failed or, with two sides,
// is on one side only.
func shortlist(all []row, sides []Side, got map[string]measure) []row {
	var out []row

	for k, r := range all {
		if k < shownTests || testFailed(r.name, sides, got) || len(sides) > 1 && sidesWith(r.name, sides, got) == 1 {
			out = append(out, r)
		}
	}

	return out
}

func testFailed(name string, sides []Side, got map[string]measure) bool {
	for _, s := range sides {
		if got[s.Label].tests[name].failed {
			return true
		}
	}

	return false
}

func sidesWith(name string, sides []Side, got map[string]measure) int {
	n := 0

	for _, s := range sides {
		if _, ok := got[s.Label].tests[name]; ok {
			n++
		}
	}

	return n
}

// median is the measure of the runs with each total, each test's seconds and each git count at its median; a test failed
// in any run is failed, and the tail is the first failed run's.
func median(ms []measure) measure {
	if len(ms) == 1 {
		return ms[0]
	}

	out := measure{tests: map[string]result{}}

	var walls, users, syss []time.Duration

	var gits []*gitCounts

	seen := map[string][]float64{}

	for _, m := range ms {
		walls, users, syss = append(walls, m.wall), append(users, m.user), append(syss, m.sys)
		gits = append(gits, m.git)

		if m.failed && !out.failed {
			out.failed, out.tail = true, m.tail
		}

		for name, r := range m.tests {
			seen[name] = append(seen[name], r.seconds)

			if r.failed {
				out.tests[name] = result{failed: true}
			}
		}
	}

	out.wall, out.user, out.sys = midDuration(walls), midDuration(users), midDuration(syss)
	out.git = medianGit(gits)

	for name, v := range seen {
		r := out.tests[name]
		r.seconds = midFloat(v)
		out.tests[name] = r
	}

	return out
}

func midDuration(v []time.Duration) time.Duration {
	slices.Sort(v)

	if len(v)%2 == 1 {
		return v[len(v)/2]
	}

	return (v[len(v)/2-1] + v[len(v)/2]) / pairMean
}

func midFloat(v []float64) float64 {
	slices.Sort(v)

	if len(v)%2 == 1 {
		return v[len(v)/2]
	}

	return (v[len(v)/2-1] + v[len(v)/2]) / pairMean
}

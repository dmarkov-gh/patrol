// Package vitestcmp times chosen vitest files on main and compares their test names with a worktree.
package vitestcmp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/checkprofile"
	"patrol/internal/proc"
	"patrol/internal/session"
)

const (
	mainRef   = "refs/heads/main"
	uiDir     = "ui"
	mainLabel = "main"
	baseLabel = "base"
	laneLabel = "worktree"
	failed    = "failed"
	tailLines = 40
)

var (
	// ErrFailed is a run with a failed test or file, or without a readable report.
	ErrFailed     = errors.New("vitest run failed")
	errFile       = errors.New("want a test file such as src/a.test.ts")
	errNoSuchFile = errors.New("no such test file")
)

var testFile = regexp.MustCompile(`^src/[A-Za-z0-9_./-]+\.test\.tsx?$`)

// Options names what Run times: main of the repo Root, or with Lane the worktree against its merge-base with main.
type Options struct {
	Root, Lane string
	Files      []string
	// Workers is how many workers run the files; 0 runs them one at a time.
	Workers int
	// Runs is how many times each side runs, alternating; the files print their median. Below 2 each side runs once.
	Runs int
	run  runFunc
}

// runFunc runs files in dir, writing vitest's JSON report to report and the per-file times to times.
type runFunc func(ctx context.Context, dir string, files []string, report, times string) (output []byte, err error)

type fileResult struct {
	File    string
	TestsMS int64
	Names   []string
	Failed  bool
	Message string
}

type side struct {
	label, ui string
	files     []string
}

// CheckFiles is args as distinct test files relative to ui/, a leading ui/ cut.
func CheckFiles(args []string) ([]string, error) {
	var out []string

	for _, a := range args {
		f := strings.TrimPrefix(a, uiDir+"/")
		if !testFile.MatchString(f) || strings.Contains(f, "..") || path.Clean(f) != f {
			return nil, fmt.Errorf("%q: %w", a, errFile)
		}

		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}

	return out, nil
}

// Run times o.Files on each side, writing the results and, with a Lane, the test names missing and new in it to w.
func Run(ctx context.Context, o *Options, w io.Writer) error {
	if o.run == nil {
		workers := o.Workers
		o.run = func(ctx context.Context, dir string, files []string, report, times string) ([]byte, error) {
			return npmRun(ctx, dir, files, report, times, workers)
		}
	}

	base, err := baseCommit(ctx, o)
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "vitestcmp")
	if err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	// vitest reports resolved paths, and macOS's temp dir is behind a symlink.
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return fmt.Errorf("temp dir: %w", err)
	}

	sides, err := prepare(ctx, o, base, tmp)
	if err != nil {
		return err
	}

	return runSides(ctx, o, sides, tmp, w)
}

func baseCommit(ctx context.Context, o *Options) (string, error) {
	if o.Lane == "" {
		return proc.Git(ctx, o.Root, "rev-parse", "--verify", mainRef+"^{commit}")
	}

	// A repointed .git would have the calls below run another gitdir's config.
	if err := proc.CheckCommonDir(ctx, o.Lane, filepath.Join(o.Root, ".git")); err != nil {
		return "", err
	}

	return proc.Git(ctx, o.Lane, "merge-base", mainRef, "HEAD")
}

// prepare exports base under tmp and picks each side's files, refusing an argument neither side has.
func prepare(ctx context.Context, o *Options, base, tmp string) ([]side, error) {
	dir, err := checkprofile.Export(ctx, o.Root, base, tmp, baseLabel)
	if err != nil {
		return nil, err
	}

	main := side{label: mainLabel, ui: filepath.Join(dir, uiDir)}
	main.files = existing(main.ui, o.Files)
	sides := []side{main}

	if o.Lane != "" {
		sides[0].label = baseLabel

		lane, lerr := laneSide(ctx, o, base)
		if lerr != nil {
			return nil, lerr
		}

		sides = append(sides, lane)
	}

	for _, f := range o.Files {
		if !slices.ContainsFunc(sides, func(s side) bool { return slices.Contains(s.files, f) }) {
			return nil, fmt.Errorf("%s: %w", f, errNoSuchFile)
		}
	}

	if len(sides[0].files) == 0 {
		return sides, nil
	}

	// A link would let vite write its cache into the root's modules.
	_, err = proc.Output(ctx, "cp", "-Rc", filepath.Join(o.Root, uiDir, "node_modules"), filepath.Join(sides[0].ui, "node_modules"))
	if err != nil {
		return nil, fmt.Errorf("clone node modules: %w", err)
	}

	return sides, nil
}

// laneSide has the arguments the worktree holds and every test file added to it since base.
func laneSide(ctx context.Context, o *Options, base string) (side, error) {
	s := side{label: laneLabel}

	dir, err := filepath.EvalSymlinks(filepath.Join(o.Lane, uiDir))
	if err != nil {
		return s, fmt.Errorf("worktree ui: %w", err)
	}

	added, err := proc.Git(ctx, o.Lane, "diff", "--no-renames", "--diff-filter=A", "--name-only", base, "--", uiDir+"/src")
	if err != nil {
		return s, err
	}

	untracked, err := proc.Git(ctx, o.Lane, "ls-files", "--others", "--exclude-standard", "--", uiDir+"/src")
	if err != nil {
		return s, err
	}

	files := slices.Clone(o.Files)

	for line := range strings.SplitSeq(added+"\n"+untracked, "\n") {
		if f, ok := strings.CutPrefix(line, uiDir+"/"); ok && testFile.MatchString(f) && !slices.Contains(files, f) {
			files = append(files, f)
		}
	}

	s.ui, s.files = dir, existing(dir, files)

	return s, nil
}

func existing(dir string, files []string) []string {
	var out []string

	for _, f := range files {
		if fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err == nil && fi.Mode().IsRegular() {
			out = append(out, f)
		}
	}

	return out
}

func runSides(ctx context.Context, o *Options, sides []side, tmp string, w io.Writer) error {
	if o.Runs > 1 {
		return runRepeated(ctx, o, sides, tmp, w)
	}

	got := make([][]fileResult, len(sides))
	bad := false

	for i, s := range sides {
		if len(s.files) == 0 {
			// vitest without a file filter runs the whole suite.
			_, _ = fmt.Fprintf(w, "%s: none of the files\n", s.label)

			continue
		}

		results, ok, err := runSide(ctx, o.run, s, tmp, w)
		if err != nil {
			return err
		}

		got[i], bad = results, bad || !ok
	}

	if bad {
		if o.Lane != "" {
			_, _ = fmt.Fprintln(w, "\ntest names were not compared")
		}

		return ErrFailed
	}

	if o.Lane != "" {
		missing, added := compare(got[0], got[1])
		printNames(w, "missing", missing)
		printNames(w, "new", added)
	}

	return nil
}

// runSide runs one side and prints its files; ok is false when a file, a report or vitest itself failed.
func runSide(ctx context.Context, run runFunc, s side, tmp string, w io.Writer) (results []fileResult, ok bool, err error) {
	report, times := filepath.Join(tmp, s.label+"-report.json"), filepath.Join(tmp, s.label+"-times.json")

	// A run that writes no report must not read the previous run's.
	for _, f := range []string{report, times} {
		if err = os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, false, fmt.Errorf("%s: %w", s.label, err)
		}
	}

	output, runErr := run(ctx, s.ui, s.files, report, times)

	if ctx.Err() != nil {
		return nil, false, fmt.Errorf("%s: %w", s.label, ctx.Err())
	}

	results, perr := parse(s, report, times)
	ok = perr == nil && runErr == nil

	for _, r := range results {
		if !r.Failed {
			_, _ = fmt.Fprintf(w, "%s %s: tests %d ms, %d tests\n", s.label, r.File, r.TestsMS, len(r.Names))

			continue
		}

		ok = false

		_, _ = fmt.Fprintf(w, "%s %s: FAILED, tests %d ms, %d tests\n%s\n", s.label, r.File, r.TestsMS, len(r.Names), r.Message)
	}

	if perr != nil {
		_, _ = fmt.Fprintf(w, "%s: %v\n", s.label, perr)
	}

	if perr != nil || runErr != nil {
		lines := strings.Split(strings.TrimRight(string(output), "\n"), "\n")
		_, _ = fmt.Fprintf(w, "%s: vitest: %v, its last output:\n%s\n", s.label, runErr,
			strings.Join(lines[max(len(lines)-tailLines, 0):], "\n"))
	}

	return results, ok, nil
}

type jsonReport struct {
	TestResults []moduleResult `json:"testResults"` //nolint:tagliatelle // vitest's names
}

type moduleResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Asserts []struct {
		FullName string   `json:"fullName"` //nolint:tagliatelle // vitest's names
		Status   string   `json:"status"`
		Failures []string `json:"failureMessages"` //nolint:tagliatelle // vitest's names
	} `json:"assertionResults"` //nolint:tagliatelle // vitest's names
}

type fileTime struct {
	File  string `json:"file"`
	Tests int64  `json:"tests"`
}

func readJSON(file string, v any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("read report: %w", err)
	}

	if err = json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("read report %s: %w", filepath.Base(file), err)
	}

	return nil
}

// parse is each of the side's files from both reports; vitest filters by substring, so other files are dropped.
func parse(s side, report, times string) ([]fileResult, error) {
	var (
		r  jsonReport
		ts []fileTime
	)

	if err := errors.Join(readJSON(report, &r), readJSON(times, &ts)); err != nil {
		return nil, err
	}

	out := make([]fileResult, 0, len(s.files))

	for _, f := range s.files {
		mi := slices.IndexFunc(r.TestResults, func(m moduleResult) bool {
			rel, err := filepath.Rel(s.ui, m.Name)

			return err == nil && filepath.ToSlash(rel) == f
		})
		ti := slices.IndexFunc(ts, func(t fileTime) bool { return t.File == f })

		if mi < 0 || ti < 0 {
			out = append(out, fileResult{File: f, Failed: true, Message: "missing from a report"})

			continue
		}

		res := moduleFile(&r.TestResults[mi])
		res.File, res.TestsMS = f, ts[ti].Tests
		out = append(out, res)
	}

	return out, nil
}

// moduleFile is one module's names; it failed on a failed test or status, or an error that left it without tests.
func moduleFile(m *moduleResult) fileResult {
	res := fileResult{Failed: m.Status == failed || m.Message != "" && len(m.Asserts) == 0}
	messages := []string{m.Message}

	for _, a := range m.Asserts {
		res.Names = append(res.Names, a.FullName)

		if a.Status == failed {
			res.Failed = true

			messages = append(messages, a.FullName+": "+strings.Join(a.Failures, "\n"))
		}
	}

	if res.Failed {
		res.Message = strings.TrimSpace(strings.Join(messages, "\n"))
	}

	return res
}

// compare is the names the branch lacks and adds, counted over all files, so a moved test is neither.
func compare(base, branch []fileResult) (missing, added []string) {
	count := map[string]int{}

	for _, r := range base {
		for _, n := range r.Names {
			count[n]++
		}
	}

	for _, r := range branch {
		for _, n := range r.Names {
			count[n]--
		}
	}

	for name, c := range count {
		for ; c > 0; c-- {
			missing = append(missing, name)
		}

		for ; c < 0; c++ {
			added = append(added, name)
		}
	}

	slices.Sort(missing)
	slices.Sort(added)

	return missing, added
}

func printNames(w io.Writer, what string, names []string) {
	_, _ = fmt.Fprintf(w, "\n%s test names: %d\n", what, len(names))

	for _, n := range names {
		_, _ = fmt.Fprintf(w, "  %s\n", n)
	}
}

// vitestArgs are the npm arguments of a run: the files one at a time, or with workers > 0 on that many workers; the
// reporters here replace the config's.
func vitestArgs(dir string, files []string, report string, workers int) []string {
	parallel := "--no-file-parallelism"
	if workers > 0 {
		parallel = "--maxWorkers=" + strconv.Itoa(workers)
	}

	return append([]string{
		"--prefix", dir, "run", "test", "--", parallel, "--reporter=default", "--reporter=json",
		"--outputFile=" + report, "--reporter=" + timesReporter,
	}, files...)
}

const timesReporter = "./src/times-reporter.ts"

// npmRun runs the files through vitest.
func npmRun(ctx context.Context, dir string, files []string, report, times string, workers int) ([]byte, error) {
	args := vitestArgs(dir, files, report, workers)

	cmd := exec.CommandContext(ctx, "npm", args...)
	cmd.Dir = dir

	cmd.Env = append(proc.Environ(session.Env), "PATROL_VITEST_JSON="+times, "PATROL_CHECKS=1")
	proc.OwnGroup(cmd)
	cmd.WaitDelay = time.Second

	out, err := cmd.CombinedOutput()

	return out, err //nolint:wrapcheck // printed beside the side's label
}

// runRepeated runs each side o.Runs times, alternating, and prints each file's median tests time and the sum of the
// medians; the names are not compared.
func runRepeated(ctx context.Context, o *Options, sides []side, tmp string, w io.Writer) error {
	ms := make([]map[string][]int64, len(sides))
	counts := make([]map[string]int, len(sides))
	bad := false

	for i := range sides {
		ms[i], counts[i] = map[string][]int64{}, map[string]int{}
	}

	for n := 1; n <= o.Runs; n++ {
		for i, s := range sides {
			if len(s.files) == 0 {
				continue
			}

			var detail bytes.Buffer

			results, ok, err := runSide(ctx, o.run, s, tmp, &detail)
			if err != nil {
				return err
			}

			sum := int64(0)

			for _, r := range results {
				ms[i][r.File] = append(ms[i][r.File], r.TestsMS)
				counts[i][r.File] = len(r.Names)
				sum += r.TestsMS
			}

			bad = bad || !ok

			_, _ = fmt.Fprintf(w, "run %d %s: tests %d ms%s\n", n, s.label, sum, map[bool]string{true: "", false: ", FAILED"}[ok])

			if !ok {
				_, _ = w.Write(detail.Bytes())
			}
		}
	}

	printMedians(w, sides, ms, counts)

	if bad {
		return ErrFailed
	}

	return nil
}

// printMedians prints each side's median tests time per file and the sum of them.
func printMedians(w io.Writer, sides []side, ms []map[string][]int64, counts []map[string]int) {
	for i, s := range sides {
		if len(s.files) == 0 {
			_, _ = fmt.Fprintf(w, "%s: none of the files\n", s.label)

			continue
		}

		total := int64(0)

		for _, f := range s.files {
			m := medianOf(ms[i][f])
			total += m

			_, _ = fmt.Fprintf(w, "%s %s: median tests %d ms over %d runs, %d tests\n", s.label, f, m, len(ms[i][f]), counts[i][f])
		}

		_, _ = fmt.Fprintf(w, "%s: sum of medians %d ms\n", s.label, total)
	}
}

const pair = 2

// medianOf is the middle of v, the mean of the two middle values for an even count.
func medianOf(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}

	s := slices.Sorted(slices.Values(v))
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}

	return (s[len(s)/2-1] + s[len(s)/2]) / pair
}

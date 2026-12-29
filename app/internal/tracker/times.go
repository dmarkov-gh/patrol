package tracker

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
)

// PackageStat is a Go package's build, link and run seconds over the steps it appears in; a zero build or link is unknown and left out.
type PackageStat struct {
	Pkg                   string
	Runs                  int
	BuildMedian, BuildMax float64
	LinkMedian, LinkMax   float64
	RunMedian, RunMax     float64
}

// TestStat is a Go test's run seconds over the steps it appears in.
type TestStat struct {
	Pkg, Test   string
	Runs        int
	Median, Max float64
}

// FileStat is a vitest file's milliseconds over the steps it appears in.
type FileStat struct {
	File                        string
	Runs                        int
	EnvMedian, EnvMax           float64
	CollectMedian, CollectMax   float64
	TestsMedian, TestsMax       float64
	DurationMedian, DurationMax float64
}

// Times is the aggregate of Steps checks steps, slowest first.
type Times struct {
	Steps    int
	Packages []PackageStat
	Tests    []TestStat
	Files    []FileStat
}

// CheckSteps is the last n ended full checks steps of issues, newest first.
func (s *Store) CheckSteps(ctx context.Context, n int) ([]Step, error) {
	if n <= 0 {
		return nil, nil
	}

	steps, err := s.stepList(ctx, `id IN (SELECT id FROM item_step WHERE step = ? AND ended != 0
		AND coalesce(json_extract(output, '$.quick'), 0) = 0
		AND item IN (SELECT id FROM item WHERE kind = ?) ORDER BY id DESC LIMIT ?)`, StepChecks, string(KindIssue), n)
	if err != nil {
		return nil, err
	}

	slices.Reverse(steps)

	return steps, nil
}

// CheckStepsBetween is the last n passed full checks steps of issues ended in [after, before), newest first;
// with oldest, the first n, oldest first. A zero bound is open.
func (s *Store) CheckStepsBetween(ctx context.Context, n int, after, before int64, oldest bool) ([]Step, error) {
	if n <= 0 {
		return nil, nil
	}

	order, dir := "ended DESC, id DESC", -1
	if oldest {
		order, dir = "ended ASC, id ASC", 1
	}

	steps, err := s.stepList(ctx, `id IN (SELECT id FROM item_step WHERE step = ? AND result = ? AND ended != 0
		AND coalesce(json_extract(output, '$.quick'), 0) = 0
		AND (? = 0 OR ended >= ?) AND (? = 0 OR ended < ?)
		AND item IN (SELECT id FROM item WHERE kind = ?) ORDER BY `+order+` LIMIT ?)`,
		StepChecks, ResPassed, after, after, before, before, string(KindIssue), n)
	if err != nil {
		return nil, err
	}

	slices.SortFunc(steps, func(a, b Step) int {
		return dir * cmp.Or(cmp.Compare(a.Ended, b.Ended), cmp.Compare(a.ID, b.ID))
	})

	return steps, nil
}

// CodeSteps is the last n ended code steps of issues ended in [after, before), newest first; a zero bound is open.
func (s *Store) CodeSteps(ctx context.Context, n int, after, before int64) ([]Step, error) {
	if n <= 0 {
		return nil, nil
	}

	steps, err := s.stepList(ctx, `id IN (SELECT id FROM item_step WHERE step = ? AND ended != 0
		AND (? = 0 OR ended >= ?) AND (? = 0 OR ended < ?)
		AND item IN (SELECT id FROM item WHERE kind = ?) ORDER BY ended DESC, id DESC LIMIT ?)`,
		StepCode, after, after, before, before, string(KindIssue), n)
	if err != nil {
		return nil, err
	}

	slices.SortFunc(steps, func(a, b Step) int {
		return cmp.Or(cmp.Compare(b.Ended, a.Ended), cmp.Compare(b.ID, a.ID))
	})

	return steps, nil
}

// OverlapStep is a step of any item, as much as tells what ran in a window; Ended is 0 while it runs.
type OverlapStep struct {
	Item           int64
	Kind           Kind
	Step, Role     string
	Started, Ended int64
}

// StepsOverlapping is the steps that started before to and were running after from, oldest first.
func (s *Store) StepsOverlapping(ctx context.Context, from, to int64) ([]OverlapStep, error) {
	var out []OverlapStep

	err := s.eachRow(ctx, `SELECT st.item, i.kind, st.step, st.role, st.started, st.ended FROM item_step st
		JOIN item i ON i.id = st.item WHERE st.started < ? AND (st.ended = 0 OR st.ended > ?) ORDER BY st.id`,
		[]any{to, from}, func(scan func(...any) error) error {
			var o OverlapStep
			if err := scan(&o.Item, &o.Kind, &o.Step, &o.Role, &o.Started, &o.Ended); err != nil {
				return err
			}

			out = append(out, o)

			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("overlapping steps: %w", err)
	}

	return out, nil
}

// MainCheck is an ended check of main: when it ended, its result and its minutes.
type MainCheck struct {
	At      int64
	Result  string
	Minutes int
}

// MainChecksSince is the checks of main that ended at from or later, oldest first.
func (s *Store) MainChecksSince(ctx context.Context, from int64) ([]MainCheck, error) {
	var out []MainCheck

	err := s.eachRow(ctx, `SELECT at, coalesce(payload ->> 'result', ''), coalesce(payload ->> 'minutes', 0) FROM event
		WHERE kind = ? AND at >= ? ORDER BY seq`, []any{EventMainRun, from}, func(scan func(...any) error) error {
		var c MainCheck
		if err := scan(&c.At, &c.Result, &c.Minutes); err != nil {
			return err
		}

		out = append(out, c)

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("main checks: %w", err)
	}

	return out, nil
}

// MainRun is a finished and recorded warm run of main's checks.
type MainRun struct {
	Ended   int64
	Head    string
	Result  string
	Minutes int
	Runs    []CheckRun
}

// MainRuns is the last n recorded warm runs of main, newest first.
func (s *Store) MainRuns(ctx context.Context, n int) ([]MainRun, error) {
	var out []MainRun

	err := s.eachRow(ctx, `SELECT at, payload FROM event WHERE kind = ? ORDER BY seq DESC LIMIT ?`, []any{EventMainRun, n},
		func(scan func(...any) error) error {
			var (
				at  int64
				raw string
			)

			if err := scan(&at, &raw); err != nil {
				return err
			}

			var p struct {
				Head    string     `json:"head"`
				Result  string     `json:"result"`
				Minutes int        `json:"minutes"`
				Runs    []CheckRun `json:"runs"`
			}

			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				return fmt.Errorf("event payload: %w", err)
			}

			out = append(out, MainRun{Ended: at, Head: p.Head, Result: p.Result, Minutes: p.Minutes, Runs: p.Runs})

			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("main runs: %w", err)
	}

	return out, nil
}

// WallKey is the make target of a make command, else the full command.
func WallKey(cmd string) string {
	if f := strings.Fields(cmd); len(f) > 1 && f[0] == "make" {
		return f[len(f)-1]
	}

	return cmd
}

// WallLine is one checks step's wall seconds, the seconds it waited for a slot and the seconds that ran per WallKey.
type WallLine struct {
	Item         int64
	Ended        int64
	Wall, Waited int
	Cmds         map[string]int
	// Shares are the cores and concurrent runs of each WallKey's last command that recorded them, nil when none did.
	Shares map[string]CmdShare
	// Runs is the most checks runs running at the start of a command of the step, 0 when none recorded it.
	Runs int
	// Peak is the step's peak footprint in MiB and Peaks the largest of each WallKey's commands, 0 and nil unknown.
	Peak  int
	Peaks map[string]int
	// Scripts are the ui-check scripts by name, nil when the step has none.
	Scripts map[string]ScriptRun
	// Pkg is the times of the package a wall query names, nil when the step recorded none.
	Pkg *PackageTime
	// LowPower says a machine sample of the step's time had macOS's Low Power Mode on.
	LowPower bool
	// Trigger is what the step changed and which deps of the queried package that touched, nil unless asked.
	Trigger *TriggerLine
}

// CmdShare is the cores a command started on and the checks runs running then.
type CmdShare struct{ CPUs, Runs int }

// addScripts adds runs to the line's scripts: seconds add up, the peak is the largest.
func (l *WallLine) addScripts(runs []ScriptRun) {
	for _, s := range runs {
		if l.Scripts == nil {
			l.Scripts = map[string]ScriptRun{}
		}

		sum := l.Scripts[s.Script]
		l.Scripts[s.Script] = ScriptRun{Script: s.Script, Seconds: sum.Seconds + s.Seconds, PeakMiB: max(sum.PeakMiB, s.PeakMiB)}
	}
}

// scriptMedians takes each script's medians over the lines that have it; the peak leaves out unknown ones.
func scriptMedians(lines []WallLine) map[string]ScriptRun {
	secs, peaks := map[string][]float64{}, map[string][]float64{}

	for _, l := range lines {
		for name, s := range l.Scripts {
			secs[name] = append(secs[name], s.Seconds)

			if s.PeakMiB > 0 {
				peaks[name] = append(peaks[name], float64(s.PeakMiB))
			}
		}
	}

	out := make(map[string]ScriptRun, len(secs))
	for name, v := range secs {
		m := ScriptRun{Script: name, Seconds: Median(v)}
		if p := peaks[name]; len(p) > 0 {
			m.PeakMiB = int(math.Round(Median(p)))
		}

		out[name] = m
	}

	return out
}

// AggregateWall lines up steps and takes each WallKey's and ui-check script's median over the lines it ran in.
func AggregateWall(steps []Step) (lines []WallLine, medians map[string]float64, scripts map[string]ScriptRun) {
	lines = make([]WallLine, 0, len(steps))
	vals := map[string][]float64{}

	for i := range steps {
		st := &steps[i]
		l := WallLine{Item: st.Item, Ended: st.Ended, Wall: int(st.Ended - st.Started), Waited: st.Output.Waited, Cmds: map[string]int{},
			Peak: st.Output.PeakMiB}

		for k := range st.Output.Runs {
			r := &st.Output.Runs[k]
			if r.Seconds > 0 {
				l.Cmds[WallKey(r.Cmd)] += r.Seconds
			}

			if r.PeakMiB > 0 {
				if l.Peaks == nil {
					l.Peaks = map[string]int{}
				}

				l.Peaks[WallKey(r.Cmd)] = max(l.Peaks[WallKey(r.Cmd)], r.PeakMiB)
			}

			if r.CPUs > 0 {
				if l.Shares == nil {
					l.Shares = map[string]CmdShare{}
				}

				l.Shares[WallKey(r.Cmd)] = CmdShare{CPUs: r.CPUs, Runs: r.Runs}
				l.Runs = max(l.Runs, r.Runs)
			}

			l.addScripts(r.Scripts)
		}

		for key, sec := range l.Cmds {
			vals[key] = append(vals[key], float64(sec))
		}

		lines = append(lines, l)
	}

	medians = make(map[string]float64, len(vals))
	for cmd, v := range vals {
		medians[cmd] = Median(v)
	}

	return lines, medians, scriptMedians(lines)
}

// WallPeaks is the median peak MiB of each WallKey and of the run over the lines that know it, 0 when none does.
func WallPeaks(lines []WallLine) (cmds map[string]int, run int) {
	vals := map[string][]float64{}

	var runs []float64

	for _, l := range lines {
		for key, mib := range l.Peaks {
			vals[key] = append(vals[key], float64(mib))
		}

		if l.Peak > 0 {
			runs = append(runs, float64(l.Peak))
		}
	}

	cmds = make(map[string]int, len(vals))
	for key, v := range vals {
		cmds[key] = int(math.Round(Median(v)))
	}

	if len(runs) > 0 {
		run = int(math.Round(Median(runs)))
	}

	return cmds, run
}

const (
	timeParts    = 4
	packageParts = 3
	half         = 2
)

// timeAcc collects one key's values per component and the steps it ran in.
type timeAcc struct {
	runs int
	vals [timeParts][]float64
}

// timeSet groups samples by key; skipZero marks the components whose zero means unknown.
type timeSet[K comparable] struct {
	skipZero [timeParts]bool
	acc      map[K]*timeAcc
	step     map[K]*[timeParts]float64
}

func newTimeSet[K comparable](skipZero ...int) *timeSet[K] {
	t := &timeSet[K]{acc: map[K]*timeAcc{}, step: map[K]*[timeParts]float64{}}
	for _, i := range skipZero {
		t.skipZero[i] = true
	}

	return t
}

// add keeps the largest value of the key's components within the current step.
func (t *timeSet[K]) add(key K, v ...float64) {
	cur := t.step[key]
	if cur == nil {
		cur = &[timeParts]float64{}
		t.step[key] = cur
	}

	for i, x := range v {
		cur[i] = max(cur[i], x)
	}
}

// endStep folds the current step into the totals, counting each key once.
func (t *timeSet[K]) endStep(parts int) {
	for key, cur := range t.step {
		a := t.acc[key]
		if a == nil {
			a = &timeAcc{}
			t.acc[key] = a
		}

		a.runs++

		for i := range parts {
			if t.skipZero[i] && cur[i] == 0 {
				continue
			}

			a.vals[i] = append(a.vals[i], cur[i])
		}
	}

	clear(t.step)
}

// Median is the middle value of v, the mean of the two middle ones for an even count, 0 for none.
func Median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}

	c := slices.Sorted(slices.Values(v))
	mid := len(c) / half

	if len(c)%half == 1 {
		return c[mid]
	}

	return (c[mid-1] + c[mid]) / half
}

func maxOf(v []float64) float64 {
	return slices.Max(append([]float64{0}, v...))
}

// AggregateTimes groups steps' Runs by Go package, test and vitest file, a key once per step; a test outside its run's Packages was cached.
func AggregateTimes(steps []Step) Times {
	out := Times{Steps: len(steps)}
	pkgs := newTimeSet[string](0, 1)
	tests := newTimeSet[[2]string]()
	files := newTimeSet[string]()

	for i := range steps {
		runs := steps[i].Output.Runs

		for k := range runs {
			r := &runs[k]

			ran := make(map[string]bool, len(r.Packages))

			for _, p := range r.Packages {
				ran[p.Pkg] = true
				pkgs.add(p.Pkg, p.Build, p.Link, p.Run)
			}

			for _, x := range r.Tests {
				if ran[x.Pkg] {
					tests.add([2]string{x.Pkg, x.Test}, x.Seconds)
				}
			}

			for _, f := range r.Files {
				files.add(f.File, float64(f.Environment), float64(f.Collect), float64(f.Tests), float64(f.Duration))
			}
		}

		pkgs.endStep(packageParts)
		tests.endStep(1)
		files.endStep(timeParts)
	}

	out.Packages = packageStats(pkgs)
	out.Tests = testStats(tests)
	out.Files = fileStats(files)

	return out
}

func packageStats(set *timeSet[string]) []PackageStat {
	out := make([]PackageStat, 0, len(set.acc))

	for k, a := range set.acc {
		out = append(out, PackageStat{Pkg: k, Runs: a.runs,
			BuildMedian: Median(a.vals[0]), BuildMax: maxOf(a.vals[0]),
			LinkMedian: Median(a.vals[1]), LinkMax: maxOf(a.vals[1]),
			RunMedian: Median(a.vals[2]), RunMax: maxOf(a.vals[2])})
	}

	slices.SortFunc(out, func(a, b PackageStat) int {
		return cmp.Or(cmp.Compare(b.RunMedian, a.RunMedian), cmp.Compare(a.Pkg, b.Pkg))
	})

	return out
}

func testStats(set *timeSet[[2]string]) []TestStat {
	out := make([]TestStat, 0, len(set.acc))

	for k, a := range set.acc {
		out = append(out, TestStat{Pkg: k[0], Test: k[1], Runs: a.runs, Median: Median(a.vals[0]), Max: maxOf(a.vals[0])})
	}

	slices.SortFunc(out, func(a, b TestStat) int {
		return cmp.Or(cmp.Compare(b.Median, a.Median), cmp.Compare(a.Pkg, b.Pkg), cmp.Compare(a.Test, b.Test))
	})

	return out
}

func fileStats(set *timeSet[string]) []FileStat {
	out := make([]FileStat, 0, len(set.acc))

	for k, a := range set.acc {
		out = append(out, FileStat{File: k, Runs: a.runs,
			EnvMedian: Median(a.vals[0]), EnvMax: maxOf(a.vals[0]),
			CollectMedian: Median(a.vals[1]), CollectMax: maxOf(a.vals[1]),
			TestsMedian: Median(a.vals[2]), TestsMax: maxOf(a.vals[2]),
			DurationMedian: Median(a.vals[3]), DurationMax: maxOf(a.vals[3])})
	}

	slices.SortFunc(out, func(a, b FileStat) int {
		return cmp.Or(cmp.Compare(b.DurationMedian, a.DurationMedian), cmp.Compare(a.File, b.File))
	})

	return out
}

var errAmbiguousPackage = errors.New("ambiguous package")

// WallPackage finds the package pkg names, by its full import path or a suffix after a `/`, and each step's largest
// build, link and run of it, aligned with steps, nil for a step that recorded none. Two different import paths for pkg
// are an error; no match at all is not.
func WallPackage(steps []Step, pkg string) (full string, times []*PackageTime, err error) {
	times = make([]*PackageTime, len(steps))
	paths := map[string]bool{}

	for i := range steps {
		for ri := range steps[i].Output.Runs {
			for _, p := range steps[i].Output.Runs[ri].Packages {
				if p.Pkg != pkg && !strings.HasSuffix(p.Pkg, "/"+pkg) {
					continue
				}

				paths[p.Pkg] = true

				t := times[i]
				if t == nil {
					t = &PackageTime{Pkg: p.Pkg}
					times[i] = t
				}

				t.Build, t.Link, t.Run = max(t.Build, p.Build), max(t.Link, p.Link), max(t.Run, p.Run)
			}
		}
	}

	if len(paths) > 1 {
		return "", nil, fmt.Errorf("%w: %q matches %s", errAmbiguousPackage, pkg, strings.Join(slices.Sorted(maps.Keys(paths)), ", "))
	}

	for p := range paths {
		full = p
	}

	return full, times, nil
}

type (
	// SampleStep is one checks step of a CheckSample: its run time without the wait for a checks slot.
	SampleStep struct {
		Item, Step, Ended int64
		Wall              int
	}

	// CheckSample is the sample of the checks-time job: the newest passed full issue checks of one checks.commands mode,
	// Matching all that fit the filter in it, Median the element at index len/2 of the ascending walls.
	CheckSample struct {
		Steps       []SampleStep
		Matching    int
		Median, Max int
	}
)

// CheckSample reads the job's sample: passed, ended full checks steps run by patrol on issues that started at or after
// startedAfter (0 is open), in the newest one's mode, a land batch's run once, the n with the highest step id first.
func (s *Store) CheckSample(ctx context.Context, n int, startedAfter int64) (CheckSample, error) {
	var out CheckSample

	const (
		fit = ` FROM item_step s JOIN item i ON i.id = s.item WHERE i.kind = 'issue' AND s.step = ? AND s.role = ?
		AND s.result = ? AND s.ended > 0 AND s.started >= ? AND coalesce(json_extract(s.output, '$.quick'), 0) = 0`
		limited = `EXISTS (SELECT 1 FROM json_each(s.output, '$.runs') r WHERE json_extract(r.value, '$.limit') > 0)`
		inMode  = fit + ` AND ` + limited + ` = ?`
		run     = `coalesce(json_extract(s.output, '$.batch.tip'), s.id)`
	)

	args := append(make([]any, 0, 6), StepChecks, RolePatrol, ResPassed, startedAfter) //nolint:mnd // with mode and n

	var mode bool

	err := s.db.QueryRowContext(ctx, `SELECT `+limited+fit+` ORDER BY s.id DESC LIMIT 1`, args...).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}

	if err != nil {
		return out, fmt.Errorf("check sample: %w", err)
	}

	args = append(args, mode)

	if err = s.db.QueryRowContext(ctx, `SELECT count(DISTINCT `+run+`)`+inMode, args...).Scan(&out.Matching); err != nil {
		return out, fmt.Errorf("check sample: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `SELECT s.item, max(s.id), s.ended,
		s.ended - s.started - coalesce(json_extract(s.output, '$.waited'), 0)`+inMode+
		` GROUP BY `+run+` ORDER BY max(s.id) DESC LIMIT ?`, append(args, max(n, 0))...)
	if err != nil {
		return out, fmt.Errorf("check sample: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var st SampleStep

		if err = rows.Scan(&st.Item, &st.Step, &st.Ended, &st.Wall); err != nil {
			return out, fmt.Errorf("check sample: %w", err)
		}

		out.Steps = append(out.Steps, st)
	}

	if err = rows.Err(); err != nil {
		return out, fmt.Errorf("check sample: %w", err)
	}

	walls := make([]int, len(out.Steps))
	for k := range out.Steps {
		walls[k] = out.Steps[k].Wall
	}

	slices.Sort(walls)

	if len(walls) > 0 {
		out.Median, out.Max = walls[len(walls)/2], walls[len(walls)-1]
	}

	return out, nil
}

var landedSHA = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// minLandedSHA is the shortest commit prefix LandedCommitAt takes.
const minLandedSHA = 7

// LandedCommitAt is the land time of the issue whose landed commit sha names, by a prefix either way; an unknown,
// too short or never landed commit is an error.
func (s *Store) LandedCommitAt(ctx context.Context, sha string) (int64, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !landedSHA.MatchString(sha) {
		return 0, fmt.Errorf("%w: commit %q is not %d to 40 hex characters", ErrNoItem, sha, minLandedSHA)
	}

	var id int64

	err := s.db.QueryRowContext(ctx, `SELECT id FROM item WHERE kind = 'issue' AND sha != ''
		AND (? LIKE sha || '%' OR sha LIKE ? || '%') ORDER BY id DESC LIMIT 1`, sha, sha).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: no landed issue has commit %s", ErrNoItem, sha)
	}

	if err != nil {
		return 0, fmt.Errorf("landed commit %s: %w", sha, err)
	}

	at, err := s.LandedAt(ctx, id)
	if err != nil {
		return 0, err
	}

	if at == 0 {
		return 0, fmt.Errorf("%w: #%d has commit %s but no land time", ErrNoItem, id, sha)
	}

	return at, nil
}

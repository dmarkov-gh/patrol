// Package checks runs the issue flow's check commands on a lane, a land batch and main, reruns what fails, and files
// what is flaky or red on main.
package checks

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patrol/internal/checkprofile"
	"patrol/internal/engine"
	"patrol/internal/macsleep"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/supervise"
	"patrol/internal/touched"
	"patrol/internal/tracker"
)

const (
	// checkTailLines is how much of a failing command's output the step's log keeps.
	checkTailLines = 40
	// checkTailBytes bounds the output held in memory per command.
	checkTailBytes = 1 << 20
	// checkTimeStep rounds a passed command's wall time in the step's log.
	checkTimeStep = 100 * time.Millisecond
	// goTestOK starts go test's line for a package whose tests passed.
	goTestOK = "ok"
)

// Host is what the checks need of the issue flow.
type Host interface {
	// Modules sets up the page's node modules in the worktree wt.
	Modules(ctx context.Context, wt string) error
	// MainHead is main's head commit.
	MainHead(ctx context.Context) (string, error)
	// LaneBase is the commit the lane in wt is based on.
	LaneBase(ctx context.Context, wt string) (string, error)
	// Wanted says an issue waits for checks, or the open checks fill their limit. Under the tick's lock.
	Wanted(ctx context.Context) bool
	// Holders are how many issue checks take the checks limit, and the list naming them.
	Holders(ctx context.Context) (n int, list string)
	// ReloadPending says a reload that would cut main's run is pending.
	ReloadPending() bool
	// Hot says the Mac is near or over its temperature limit.
	Hot(ctx context.Context) bool
	// DockerUp starts docker and waits until it answers; its error is a docker that stays down.
	DockerUp(ctx context.Context) error
}

// Checks runs the check commands over the engine and keeps main's runs.
type Checks struct {
	// Seams tests swap: a command's run, the stress run and how long the Mac slept since a command's start.
	Exec   func(ctx context.Context, wt string, argv []string, out io.Writer) (exit int, err error)
	Stress func(ctx context.Context, o checkprofile.StressOptions, w io.Writer) error
	Slept  func(start time.Time) time.Duration

	e       *engine.Engine
	host    Host
	paths   *paths.Paths
	t       *tracker.Store
	board   engine.Board
	tun     *engine.Tunables
	flights *supervise.Node
	idle    time.Duration // a command that writes nothing for this long is killed; zero: never

	mainMu    sync.Mutex            // one run in the main worktree at a time
	mainRuns  map[string]bool       // whether failed vitest files passed on a main head; under mainMu
	mainReds  map[string]mainFailed // the failed go tests a main head fails too; under mainMu
	warmed    map[string]bool       // main heads whose app checks ran warm, true: the page's too; under mainMu
	warmAgain map[string]bool       // the main heads queued again after a signalled run; under mainMu

	places places

	mu           sync.Mutex
	warmDue      bool      // a warm run of main is due; under mu
	warmUI       bool      // a page run is still owed to the next warm run; under mu
	warming      bool      // a warm run of main runs; under mu
	warmWaitTold bool      // the current wait of main's run was logged; under mu
	mainSince    time.Time // when the running check of main started, zero for none; under mu
	lint         fullLint  // main's full lint; under mu

	checking atomic.Int32 // checks runs in progress
}

// New is the checks of e's items and main; a command silent for idle is killed, never for zero.
func New(e *engine.Engine, h Host, idle time.Duration) *Checks {
	sh := e.Shared()
	r := &Checks{e: e, host: h, paths: sh.Paths, t: sh.Store, board: sh.Board, tun: sh.Tunables, flights: sh.Flights,
		idle: idle, mainRuns: map[string]bool{}, mainReds: map[string]mainFailed{}, warmed: map[string]bool{},
		warmAgain: map[string]bool{}, Stress: checkprofile.Stress, Slept: macsleep.Since}
	r.Exec = r.RunArgv

	return r
}

// Lane runs the lane's checks, fail-fast within each group, and stresses the touched tests once app's tests passed.
func (r *Checks) Lane(ctx context.Context, i *tracker.Item, wt string, cmds []Cmd, timeout time.Duration) tracker.End {
	ctx, waits := withWaits(ctx)
	end, _ := r.checkAll(ctx, i, wt, cmds, timeout)

	if end.Result == tracker.ResPassed && slices.ContainsFunc(cmds, func(c Cmd) bool {
		return slices.Contains([]string{appTestTarget, checkAppTarget}, makeTarget(&c))
	}) {
		r.stressTouched(ctx, wt, &end)
	}

	end.Output.Report += sleptNote(&end.Output) + waits.note()

	return end
}

// All runs the checks of a land batch's tip as Lane does, without the stress; it returns the go tests that failed again.
func (r *Checks) All(ctx context.Context, i *tracker.Item, wt string, cmds []Cmd, timeout time.Duration) (tracker.End, []Broken) {
	ctx, waits := withWaits(ctx)
	end, broken := r.checkAll(ctx, i, wt, cmds, timeout)
	end.Output.Report += sleptNote(&end.Output) + waits.note()

	return end, broken
}

// sleptNote is a report's suffix naming the commands the Mac slept during, "" for none.
func sleptNote(out *tracker.Output) string {
	var slept []string

	for k := range out.Runs {
		if s := out.Runs[k].Slept; s > 0 {
			slept = append(slept, fmt.Sprintf("%s (%s)", out.Runs[k].Cmd, time.Duration(s)*time.Second))
		}
	}

	if len(slept) == 0 {
		return ""
	}

	note := "; the Mac slept during " + strings.Join(slept, ", ")
	if len(out.Flaky) > 0 {
		note += "; their failures cleared by a rerun file no flaky issue"
	}

	return note
}

const (
	// stressRuns is how often stressTouched runs each touched test.
	stressRuns = 3

	appTestTarget  = "app-test"
	checkAppTarget = "check-app"
	uiCheckTarget  = "ui-check"
	goBin          = "go"
	makeBin        = "make"
)

// stressTouched runs the Go tests the worktree adds or changes stressRuns times each under load; a failure ends end
// failed with the stress output, outside blame, and any other error blocked.
func (r *Checks) stressTouched(ctx context.Context, wt string, end *tracker.End) {
	defer r.countRun()()

	out, err := r.stressAll(ctx, wt)

	switch {
	case err == nil:
	case errors.Is(err, checkprofile.ErrFailed) && ctx.Err() == nil:
		end.Result = tracker.ResFailed
		end.Output.Report = "failed: stress of touched tests\n" + tailLines(out, checkTailLines)
		end.Output.Log += out
	default:
		end.Result, end.Output.Report = tracker.ResBlocked, err.Error()
	}
}

// stressAll stresses the touched tests package by package up to the first failure and returns the output so far.
func (r *Checks) stressAll(ctx context.Context, wt string) (string, error) {
	base, err := r.host.LaneBase(ctx, wt)
	if err != nil {
		return "", fmt.Errorf("touched tests: %w", err)
	}

	pkgs, err := touched.Tests(ctx, wt, base)
	if err != nil {
		return "", fmt.Errorf("touched tests: %w", err)
	}

	if len(pkgs) == 0 {
		return "", nil
	}

	caches, err := proc.HostCacheVars(proc.ChecksCaches)
	if err != nil {
		return "", fmt.Errorf("stress of touched tests: %w", err)
	}

	run := r.Stress

	cpus := r.checkCPUs(ctx, []string{goBin})
	env := proc.WithMemory(checkEnv(os.Environ(), testFiles{}, cpus, r.slackCPUs(),
		append(caches, proc.TempVars(proc.ChecksVolume)...)), r.e.Levels().MemoryLimit())

	var out strings.Builder

	for _, p := range pkgs {
		names := make([]string, len(p.Tests))
		for k, name := range p.Tests {
			names[k] = regexp.QuoteMeta(name)
		}

		o := checkprofile.StressOptions{Lane: wt, Pkg: p.Pkg, Run: regexp.MustCompile("^(" + strings.Join(names, "|") + ")$"),
			Only: p.Tests, Env: env, Count: stressRuns, Parallel: max(cpus, 1)}

		release, rerr := r.placeFor(ctx, wt, []string{goBin, goTestVerb, p.Pkg}, "stress "+p.Pkg)
		if rerr != nil {
			return out.String(), rerr
		}

		fmt.Fprintf(&out, "stress %s\n", p.Pkg)

		err = r.e.Stoppable(ctx, func(cctx context.Context) error { return run(cctx, o, &out) })

		release()

		if err != nil {
			return out.String(), fmt.Errorf("stress of touched tests: %w", err)
		}
	}

	return out.String(), nil
}

// vetTarget runs after lintTarget in one group beside the other app checks, so it finds the packages app-test compiled in
// the build cache.
const (
	vetTarget  = "app-vet"
	lintTarget = "app-lint"
)

// checkGroups are the indexes of cmds by group, in order: lint then vet, app checks, ui checks, the rest; empty groups dropped.
func checkGroups(cmds []Cmd) [][]int {
	var vet, app, lint, ui, rest []int

	for k := range cmds {
		switch t := makeTarget(&cmds[k]); {
		case t == vetTarget:
			vet = append(vet, k)
		case t == lintTarget:
			lint = append(lint, k)
		case strings.HasPrefix(t, "app-") || strings.HasSuffix(t, "-app"):
			app = append(app, k)
		case strings.HasPrefix(t, "ui-") || strings.HasSuffix(t, "-ui"):
			ui = append(ui, k)
		default:
			rest = append(rest, k)
		}
	}

	return slices.DeleteFunc([][]int{append(lint, vet...), app, ui, rest}, func(g []int) bool { return len(g) == 0 })
}

// makeTarget is the target of a make command, else "".
func makeTarget(c *Cmd) string {
	if a := c.Argv; len(a) > 0 && a[0] == makeBin {
		return a[len(a)-1]
	}

	return ""
}

// rewritesDist says the command rebuilds app/internal/web/dist, which patrol's binary embeds.
func rewritesDist(c *Cmd) bool {
	t := makeTarget(c)

	return t == "ui-bundle" || t == "check-ui"
}

// checkRank orders the results of command groups: the worst is the step's.
func checkRank(res string) int {
	return slices.Index([]string{tracker.ResPassed, tracker.ResFailed, tracker.ResBlocked}, res)
}

// checkAll runs the groups at once, each as checkRun1, a command that rewrites dist waiting for the groups without one.
func (r *Checks) checkAll(
	ctx context.Context, i *tracker.Item, wt string, cmds []Cmd, timeout time.Duration,
) (tracker.End, []Broken) {
	if !isQuick(ctx) {
		defer r.countRun()()
	}

	defer r.unstashFailed(ctx, i.ID)

	ctx, memory := withMeter(ctx)
	started := time.Now()
	tree := r.readTree(ctx, wt)
	groups := checkGroups(cmds)
	ends := make([]tracker.End, len(groups))
	found := make([][]*flakyFound, len(groups))
	broken := make([][]Broken, len(groups))
	gate := make(chan struct{})

	var waitGate <-chan struct{} = gate

	var wg, others sync.WaitGroup

	for g, idx := range groups {
		sub := make([]Cmd, len(idx))
		for k, at := range idx {
			sub[k] = cmds[at]
		}

		gctx, run := ctx, others.Go
		if slices.ContainsFunc(sub, func(c Cmd) bool { return rewritesDist(&c) }) {
			gctx, run = context.WithValue(ctx, distGate{}, waitGate), wg.Go
		}

		run(func() { ends[g], found[g], broken[g] = r.checkRun1(gctx, i, wt, sub, timeout) })
	}

	go func() {
		others.Wait()
		close(gate)
	}()

	wg.Wait()
	others.Wait()

	if len(ends) == 0 {
		end, alone, failed := r.checkRun1(ctx, i, wt, cmds, timeout)
		r.fileFound(ctx, i.ID, tree, started, end.Output.Runs, alone)
		end.Output.PeakMiB = memory.runPeak()

		return end, failed
	}

	end := mergeChecks(len(cmds), groups, ends)
	end.Output.PeakMiB = memory.runPeak()
	r.fileFound(ctx, i.ID, tree, started, end.Output.Runs, slices.Concat(found...))

	if end.Result == tracker.ResPassed && len(end.Output.Flaky) == 0 {
		end.Output.Report = fmt.Sprintf("passed: %s in %s", plural(len(cmds), "command"), time.Since(started).Round(time.Second))

		for k := range ends {
			if _, note, ok := strings.Cut(ends[k].Output.Report, "; retried"); ok {
				end.Output.Report += "; retried" + note
			}
		}
	}

	return end, slices.Concat(broken...)
}

// mergeChecks joins the groups' ends: runs back in the order of the commands, logs by group, the worst end's result
// and report.
func mergeChecks(n int, groups [][]int, ends []tracker.End) tracker.End {
	worst := 0
	runs := make([]tracker.CheckRun, n)

	var (
		log   strings.Builder
		flaky []string
	)

	for g := range ends {
		e := &ends[g]
		if checkRank(e.Result) > checkRank(ends[worst].Result) {
			worst = g
		}

		for k, at := range groups[g] {
			if k < len(e.Output.Runs) {
				runs[at] = e.Output.Runs[k]
			}
		}

		log.WriteString(e.Output.Log)

		flaky = append(flaky, e.Output.Flaky...)
	}

	end := ends[worst]
	end.Output.Runs, end.Output.Log, end.Output.Flaky = runs, log.String(), flaky

	if end.Result == tracker.ResPassed && len(flaky) > 0 {
		end.Output.Report = rerunReport + strings.Join(flaky, ", ")
	}

	return end
}

// checkRun1 runs one group of cmds, running on past go or vitest tests a rerun clears, which it returns to file, and
// returns the go tests that failed again.
func (r *Checks) checkRun1(
	ctx context.Context, i *tracker.Item, wt string, cmds []Cmd, timeout time.Duration,
) (tracker.End, []*flakyFound, []Broken) {
	label := proc.Label{Name: "main checks"}
	if i != nil {
		label = proc.Label{Name: tracker.StepChecks, Item: i.ID, Step: tracker.StepChecks}
	}

	ctx = engine.WithMark(ctx, label)

	end, out, events, at := r.runChecks(ctx, i, wt, cmds, timeout)

	var (
		found  []*flakyFound
		broken []Broken
	)

	for end.Result == tracker.ResFailed && ctx.Err() == nil {
		earlier := end.Output.Flaky
		end.Output.Flaky = nil

		flaky, failed := r.blame(ctx, i, wt, []string{out}, events, &end)
		broken = failed

		if end.Result == tracker.ResFailed && end.Output.MainRed == "" {
			flaky = r.uiRerun(ctx, wt, out, at, &end)
		}

		if flaky != nil && end.Output.Runs[at].Slept == 0 {
			found = append(found, flaky)
		}

		if end.Result != tracker.ResPassed {
			end.Output.Flaky = earlier
			r.noVerdictOrNote(ctx, wt, &end, at)

			break
		}

		end.Output.Flaky = append(earlier, end.Output.Flaky...)
		end.Output.Report = rerunReport + strings.Join(end.Output.Flaky, ", ")

		end.Output.Runs[at].Result = tracker.ResPassed

		if at+1 >= len(cmds) {
			break
		}

		done := end.Output
		rest, restOut, restEvents, restAt := r.runChecks(ctx, i, wt, cmds[at+1:], timeout)
		rest.Output.Runs = append(done.Runs[:at+1], rest.Output.Runs...)
		rest.Output.Flaky = done.Flaky
		rest.Output.Log = done.Log + rest.Output.Log

		if rest.Result == tracker.ResPassed {
			rest.Output.Report = done.Report
		}

		end, out, events, at = rest, restOut, restEvents, at+1+restAt
	}

	return end, found, broken
}

// noVerdictOrNote marks the command at blocked when a rerun left end so, else adds uiNote's note.
func (r *Checks) noVerdictOrNote(ctx context.Context, wt string, end *tracker.End, at int) {
	if end.Result == tracker.ResBlocked {
		end.Output.Runs[at].Result = tracker.ResBlocked

		return
	}

	r.uiNote(ctx, wt, end, at)
}

// uiRerun marks end passed and its red vitest files flaky, returned to file, when uiFlaky clears the command at, or
// blocked when a foreign signal ends that rerun.
func (r *Checks) uiRerun(ctx context.Context, wt, out string, at int, end *tracker.End) *flakyFound {
	if at >= len(end.Output.Runs) {
		return nil
	}

	files := end.Output.Runs[at].Red

	pass, err := r.uiFlaky(ctx, wt, out, files)
	if signalled, ok := errors.AsType[*signalledError](err); ok {
		end.Result, end.Output.Report = tracker.ResBlocked, signalledRerun(signalled)

		return nil
	}

	if !pass {
		return nil
	}

	end.Result, end.Output.Flaky = tracker.ResPassed, files

	return &flakyFound{names: files, out: out}
}

// runChecks runs the commands one by one and stops at the first that does not pass, the rest skipped; it returns that
// one's output, test JSON and index. A command that does not run to an exit, or runs out of time, ends the step blocked.
func (r *Checks) runChecks(ctx context.Context, i *tracker.Item, wt string, cmds []Cmd, timeout time.Duration) (
	end tracker.End, out string, events []byte, at int,
) {
	var (
		log   strings.Builder
		total time.Duration
	)

	runs := make([]tracker.CheckRun, len(cmds))
	for k := range cmds {
		runs[k] = tracker.CheckRun{Cmd: cmds[k].String(), Result: tracker.ResSkipped}
	}

	ctx, _ = withMeter(ctx)
	retried := 0
	retryNote := func() string {
		if retried == 0 {
			return ""
		}

		return fmt.Sprintf("; retried %d×: %s", retried, cacheLostWhy)
	}

	for k := range cmds {
		c := &cmds[k]

		r.sayChecks(i, c.String())

		ex := r.execTurn(ctx, i, wt, c, &log, &runs[k])
		tail, exit, took, data, err := ex.tail, ex.exit, ex.took, ex.data, ex.err
		retried += ex.tries
		events := data.events
		total += took
		runs[k].Seconds = int(took.Round(time.Second) / time.Second)
		runs[k].Scripts = scriptRuns(data.ui)

		if ex.slept > 0 {
			runs[k].Slept = int(ex.slept.Round(time.Second) / time.Second)
			line := fmt.Sprintf("the Mac slept %s during %s", ex.slept.Round(time.Second), c)
			fmt.Fprintln(&log, line)
			r.sayChecks(i, line)
		}

		if err == nil && ctx.Err() == nil && (exit == 0 || slices.Contains(c.Pass, exit)) {
			runs[k].Result = tracker.ResPassed

			logPassed(&log, c, took, tail.String(), &runs[k], data.events, data.trace, data.vitest)

			continue
		}

		r.idleKill(i, c, err, events)
		res, report, why := checkVerdict(ctx, c, exit, err, timeout)

		runs[k].Result = res
		runs[k].Red = failedFiles(data.vitest)

		fmt.Fprintf(&log, "$ %s\n%s\n", c, why)

		failed := r.logFailure(ctx, i, &log, c, exit, tail, &data)

		if skipped := len(cmds) - k - 1; skipped > 0 {
			report += fmt.Sprintf("; %d skipped", skipped)
		}

		report += retryNote()

		return tracker.End{Result: res, Output: tracker.Output{Log: log.String(), Report: report, Runs: runs}}, failed, events, k
	}

	return tracker.End{Result: tracker.ResPassed, Output: tracker.Output{Log: log.String(), Runs: runs,
		Report: fmt.Sprintf("passed: %s in %s", plural(len(cmds), "command"), total.Round(time.Second)) + retryNote()}}, "", nil, len(cmds)
}

// execTurn is execRetrying of c that records in run the cores, runs, start and memory, from when c got its place, and
// says what c waited for.
func (r *Checks) execTurn(
	ctx context.Context, i *tracker.Item, wt string, c *Cmd, log *strings.Builder, run *tracker.CheckRun,
) execResult {
	run.CPUs, run.Runs = r.checkCPUs(ctx, c.Argv), int(r.checking.Load())
	run.Limit = r.e.Levels().CommandLimit()

	began := time.Now()
	cell := &memoryCell{}
	turn := &turnCell{}
	cctx, waited := withWaits(context.WithValue(ctx, turnKey{}, turn))
	ex := r.execRetrying(context.WithValue(cctx, cellKey{}, cell), wt, c, log)

	if !turn.at.IsZero() {
		run.CPUs, run.Runs, began = turn.cpus, turn.runs, turn.at
	}

	run.Started, run.PeakMiB = began.Unix(), cell.peak

	for _, line := range waited.lines() {
		fmt.Fprintln(log, line)
		r.sayChecks(i, line)
	}

	return ex
}

// sayChecks says a line of i's checks, nil: main's, one the log finds by the item's id.
func (r *Checks) sayChecks(i *tracker.Item, text string) {
	if i == nil {
		r.e.Sayf("steward: main checks: %s", text)

		return
	}

	r.board.SayItemf(i.ID, "%s: #%d checks: %s", tracker.LeaderOf(i.Kind), i.ID, text)
}

const (
	// maxCacheRetries bounds the reruns of one command that lost go-build cache files.
	maxCacheRetries = 2
	cacheLostWhy    = "go-build cache lost"
)

// execRetrying runs c again, up to maxCacheRetries times, while it fails on lost go-build files; took sums the attempts.
func (r *Checks) execRetrying(ctx context.Context, wt string, c *Cmd, log *strings.Builder) (res execResult) {
	for {
		res.tail = &tailBuffer{max: checkTailBytes, full: r.tun.FullOutputBytes}

		var one time.Duration

		res.exit, one, res.slept, res.data, res.err = r.execWithTestFiles(ctx, wt, c, res.tail)
		res.took += one

		lost := res.err == nil && ctx.Err() == nil && res.exit != 0 && !slices.Contains(c.Pass, res.exit) &&
			goCacheLost(res.tail.String())
		if !lost || res.tries >= maxCacheRetries {
			return res
		}

		res.tries++

		fmt.Fprintf(log, "$ %s\nretry %d/%d after exit %d: %s\n", c, res.tries, maxCacheRetries, res.exit, cacheLostWhy)
	}
}

// execResult is the last attempt of execRetrying and the retries before it.
type execResult struct {
	tail  *tailBuffer
	exit  int
	took  time.Duration
	slept time.Duration
	data  testData
	tries int
	err   error
}

// goCacheLost says a command's output shows go-build cache files gone mid-run.
func goCacheLost(out string) bool {
	for l := range strings.Lines(out) {
		if strings.Contains(l, "could not import") ||
			strings.Contains(l, "no such file or directory") && strings.Contains(l, "go-build") {
			return true
		}
	}

	return false
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}

	return fmt.Sprintf("%d %ss", n, word)
}

// logPassed notes a passed command's wall time and its tests', packages' and vitest files' times, kept in run.
func logPassed(w io.Writer, c *Cmd, took time.Duration, out string, run *tracker.CheckRun, events, trace, vitest []byte) {
	fmt.Fprintf(w, "$ %s (%s)\n", c, took.Round(checkTimeStep))

	if len(events) == 0 {
		for _, l := range timedPackages(out) {
			fmt.Fprintln(w, l)
		}

		logVitest(w, out, run, vitest)

		return
	}

	run.Tests, run.Packages = slowestTests(events, slowTests), packageTimes(events, trace)

	for _, t := range run.Tests {
		fmt.Fprintf(w, "slowest: %s %s %ss\n", t.Pkg, t.Test, secs(t.Seconds))
	}

	for _, p := range run.Packages {
		fmt.Fprintf(w, "%s", p.Pkg)

		if p.Build > 0 {
			fmt.Fprintf(w, " build %ss", secs(p.Build))
		}

		if p.Link > 0 {
			fmt.Fprintf(w, " link %ss", secs(p.Link))
		}

		fmt.Fprintf(w, " run %ss\n", secs(p.Run))
	}
}

// logVitest logs vitest's Duration line found in out and the slowest files of its reporter's JSON, kept in run.
func logVitest(w io.Writer, out string, run *tracker.CheckRun, vitest []byte) {
	if run.Files = vitestFiles(vitest); len(run.Files) == 0 {
		return
	}

	for l := range strings.Lines(out) {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "Duration") {
			fmt.Fprintln(w, l)

			break
		}
	}

	for _, f := range run.Files[:min(slowFiles, len(run.Files))] {
		fmt.Fprintf(w, "vitest slowest: %s environment %dms collect %dms tests %dms\n", f.File, f.Environment, f.Collect, f.Tests)
	}
}

func secs(s float64) string {
	return strconv.FormatFloat(s, 'f', 1, 64)
}

// goTestPass says the line is go test's verdict on a package that did not fail: `ok PKG …` or `? PKG [no test files]`.
func goTestPass(line string) bool {
	f := strings.Fields(line)

	return len(f) >= 3 && (f[0] == goTestOK || f[0] == "?" && strings.HasPrefix(f[2], "[no"))
}

// dropPassLines drops go test's pass lines, whose later packages would push a failure out of the tail.
func dropPassLines(s string) string {
	lines := strings.Split(s, "\n")

	return strings.Join(slices.DeleteFunc(lines, goTestPass), "\n")
}

// timedPackages are the `ok PKG TIME` lines of packages whose tests ran, not cached ones.
func timedPackages(s string) []string {
	var out []string

	for l := range strings.Lines(s) {
		f := strings.Fields(l)
		if len(f) >= 3 && f[0] == goTestOK && f[2] != "(cached)" {
			out = append(out, strings.Join(f[:3], " "))
		}
	}

	return out
}

const npmBin = "npm"

// countRun counts a checks run in progress until leave.
func (r *Checks) countRun() (leave func()) {
	r.checking.Add(1)

	return func() { r.checking.Add(-1) }
}

type quickKey struct{}

// WithQuick marks a quick checks run: it takes no share from the runs beside it, its commands the least cores.
func WithQuick(ctx context.Context) context.Context { return context.WithValue(ctx, quickKey{}, true) }

func isQuick(ctx context.Context) bool { return ctx.Value(quickKey{}) != nil }

// checkCPUs is argv's share, cut on a hot Mac; a started command keeps it, so shares may sum past the cores.
func (r *Checks) checkCPUs(ctx context.Context, argv []string) int {
	cpus := r.coolCPUs(ctx, argv)
	if r.host.Hot(ctx) {
		return hotCPUs(cpus)
	}

	return cpus
}

// A command that starts on a hot Mac takes hotParts of coolParts of its cores.
const (
	hotParts  = 2
	coolParts = 3
)

func hotCPUs(cpus int) int { return max(1, cpus*hotParts/coolParts) }

// coolCPUs is argv's share on a cool Mac, a step's for warm UI.
func (r *Checks) coolCPUs(ctx context.Context, argv []string) int {
	// Under checks.commands every command takes the same cores, the runs' split by the places.
	if n := r.e.Levels().CommandLimit(); n > 0 {
		return r.e.Levels().ChecksCPUs(runtime.NumCPU(), n)
	}

	if isQuick(ctx) {
		return minCommandCPUs
	}

	if inWarmRun(ctx) {
		t := makeTarget(&Cmd{Argv: argv})
		// The warm run's only npm command is the uiArgv rerun.
		if strings.HasPrefix(t, "ui-") || t == checkUITarget || len(argv) > 0 && argv[0] == npmBin {
			return r.e.Levels().StepCPUs(runtime.NumCPU())
		}
	}

	return commandCPUs(r.e.Levels().ChecksCPUs(runtime.NumCPU(), int(r.checking.Load())), makeTarget(&Cmd{Argv: argv}))
}

// A run's share of cores is runParts parts: app-test, or check-app holding it, takes testParts, app-lint lintParts,
// ui-check, or check-ui holding it, uiCheckParts, every other command otherParts.
const (
	testParts    = 4
	lintParts    = 4
	uiCheckParts = 3
	otherParts   = 2
	runParts     = 10
)

// commandCPUs is target's part of its run's share.
func commandCPUs(share int, target string) int {
	parts := otherParts

	switch target {
	case appTestTarget, checkAppTarget:
		parts = testParts
	case lintTarget:
		parts = lintParts
	case uiCheckTarget, checkUITarget:
		parts = uiCheckParts
	}

	return max(minCommandCPUs, share*parts/runParts)
}

// minCommandCPUs is the least share of cores one checks command gets on a cool Mac.
const minCommandCPUs = 2

// slackCPUs is a lone checks run's share, or a command's under checks.commands: the same whatever else runs and however
// hot the Mac is.
func (r *Checks) slackCPUs() int {
	return r.e.Levels().ChecksCPUs(runtime.NumCPU(), max(r.e.Levels().CommandLimit(), 1))
}

// testSlack is how many times the machine's CPUs the share of cpus is oversubscribed, at least 1.
func testSlack(ncpu, cpus int) int {
	if cpus <= 0 {
		return 1
	}

	return max(1, (ncpu+cpus-1)/cpus)
}

// checkEnv drops the session marker and git's repo variables, leaves commits unsigned, adds the checks' own variables.
// slackCPUs must not follow the moment's share: go test's cache keys on the slack the tests read.
func checkEnv(environ []string, files testFiles, cpus, slackCPUs int, caches []string) []string {
	drop := append(proc.GitRepoVars(), session.Env, testSlackEnv, "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0")
	env := slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")

		return slices.Contains(drop, key)
	})
	env = append(append(env, proc.Unsigned()...), checksEnv+"=1")

	if files.json != "" {
		env = append(env, "PATROL_TEST_JSON="+files.json, "PATROL_TEST_TRACE="+files.trace, "PATROL_VITEST_JSON="+files.vitest,
			"PATROL_UI_STEPS_JSON="+files.ui)
	}

	env = append(env, caches...)
	env = append(env, testSlackEnv+"="+strconv.Itoa(testSlack(runtime.NumCPU(), slackCPUs)))

	return proc.WithCPUs(env, cpus)
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	max  int
	buf  []byte
	all  []byte // the whole output up to full bytes
	full int    // the most bytes of the whole output kept; 0: FullOutputBytes
}

// FullOutputBytes is the default of issues.full_output_bytes: it bounds the whole output a failed command's saved log keeps.
const FullOutputBytes = 64 << 20

// Full is the output from its start, cut at FullOutputBytes.
func (t *tailBuffer) Full() string { return string(t.all) }

func (t *tailBuffer) Write(p []byte) (int, error) {
	if room := cmp.Or(t.full, FullOutputBytes) - len(t.all); room > 0 {
		t.all = append(t.all, p[:min(len(p), room)]...)
	}

	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*t.max {
		t.buf = bytes.Clone(t.buf[len(t.buf)-t.max:])
	}

	return len(p), nil
}

func (t *tailBuffer) String() string {
	b := t.buf
	if len(b) > t.max {
		b = b[len(b)-t.max:]
	}

	return string(b)
}

// tailLines is the last n lines of s.
func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	return strings.Join(lines, "\n")
}

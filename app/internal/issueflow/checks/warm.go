package checks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// QueueWarm records a warm run of main due, the page's too when ui, which Next starts outside the slots, within the
// checks limit.
func (r *Checks) QueueWarm(ui bool) {
	r.mu.Lock()
	r.warmDue, r.warmUI = true, r.warmUI || ui
	r.lint.settled = false
	r.mu.Unlock()

	r.e.Wake()
}

// Next starts the due warm run, then starts or cuts main's full lint. Under the tick's lock.
func (r *Checks) Next(ctx context.Context) {
	r.warmDueNext(ctx)
	r.lintNext(ctx)
}

// warmDueNext starts the due warm run unless one runs; a full checks limit keeps it queued, as does a pending reload,
// which would cut it.
func (r *Checks) warmDueNext(ctx context.Context) {
	if r.host.ReloadPending() {
		return
	}

	r.mu.Lock()
	due := r.warmDue && !r.warming
	r.mu.Unlock()

	if !due || r.warmWaits(ctx) {
		return
	}

	r.mu.Lock()
	ui := r.warmUI
	r.warmDue, r.warmUI, r.warming, r.warmWaitTold = false, false, true, false
	r.mu.Unlock()

	r.warmStart(ctx, ui)
}

// TakesCheck says main's run takes one of the checks limit: it runs, or is due with no reload pending.
func (r *Checks) TakesCheck() bool {
	pending := r.host.ReloadPending()

	r.mu.Lock()
	defer r.mu.Unlock()

	return r.warming || r.warmDue && !pending
}

// Warming says a warm run of main runs.
func (r *Checks) Warming() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.warming
}

// Due says a warm run of main is queued and not started.
func (r *Checks) Due() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.warmDue
}

// Busy says a warm run or the full lint of main runs.
func (r *Checks) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.warming || r.lint.running
}

// warmWaits says the issues' checks take the whole checks limit, and logs that once per wait.
func (r *Checks) warmWaits(ctx context.Context) bool {
	limit := r.e.Levels().StepLimit(tracker.StepChecks)
	if limit == 0 {
		return false
	}

	n, list := r.host.Holders(ctx)
	if n < limit {
		return false
	}

	r.mu.Lock()
	told := r.warmWaitTold
	r.warmWaitTold = true
	r.mu.Unlock()

	if !told {
		r.e.Sayf("steward: main checks wait for a checks limit: %d of %d busy, held by %s", n, limit, list)
	}

	return true
}

// warmStart runs main's checks in the background, once per head, app's skipped where a land proved them, so the lanes
// find go's and lint's caches warm; ui adds the page's. A failure marks main red as blame does.
func (r *Checks) warmStart(ctx context.Context, ui bool) {
	if len(flow.MakefileTargets(r.paths.Root, []string{"check-app"})) == 0 {
		r.warmEnd()

		return
	}

	free := context.WithoutCancel(ctx)

	// The warm run would otherwise wait for the full lint on mainMu.
	r.cutLint()

	r.flights.Go("warm main", supervise.Cut, func() {
		defer r.warmEnd()

		r.warmMain(free, ui)
	})
}

// warmEnd marks the warm run ended.
func (r *Checks) warmEnd() {
	r.mu.Lock()
	was := r.warming
	r.warming = false
	r.mu.Unlock()

	if was {
		r.e.Wake()
	}
}

type warmRunKey struct{}

// withWarmRun marks ctx as main's warm run.
func withWarmRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, warmRunKey{}, true)
}

func inWarmRun(ctx context.Context) bool {
	marked, _ := ctx.Value(warmRunKey{}).(bool)

	return marked
}

func (r *Checks) warmMain(ctx context.Context, ui bool) {
	ctx = withWarmRun(ctx)
	owed := ui

	defer func() { r.oweUI(owed) }()
	defer r.setMainSince(time.Time{})

	head, err := r.host.MainHead(ctx)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)

		return
	}

	tree, stale := r.mainUI(ctx, head)
	ui = ui || stale
	owed = ui

	ran := false
	timeout := cmp.Or(r.e.StepTimeout, r.tun.ShipTimeout)
	ctx, cut := engine.WithCut(ctx)

	end := Timed(ctx, timeout, func(rctx context.Context) tracker.End {
		var end tracker.End

		end, ran, owed = r.warmHead(rctx, head, tree, ui, timeout)

		return end
	})

	if !ran || cut.Load() {
		return
	}

	r.recordMain(ctx, head, &end)
}

// recordMain says and records a run of main's checks on head, and points the issue it filed at the event.
func (r *Checks) recordMain(ctx context.Context, head string, end *tracker.End) {
	short := head[:min(len(head), shortSHA)]

	line := fmt.Sprintf("main %s checks %s in %s", short, end.Result, runsTime(end.Output.Runs))
	if end.Result != tracker.ResPassed {
		line += ": " + end.Output.Report
	} else {
		line += sleptNote(&end.Output)
	}

	r.e.Sayf("steward: %s", line)

	event, err := r.t.MainChecked(ctx, head, line, end)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)

		return
	}

	if filed := r.takeFiled(ctx); filed != 0 {
		text := fmt.Sprintf("The checks run is the event %d (`patrol.main-checked`): `scripts/patrol record show event %d` "+
			"shows the commands, their seconds and the red files.", event, event)
		if _, err = r.t.AddComment(ctx, filed, tracker.RolePatrol, text, 0); err != nil {
			r.e.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)
		}
	}
}

// warmHead runs main's due checks on head, app's only while head is not warm; owed says the page's, asked by ui, did not
// finish.
func (r *Checks) warmHead(
	ctx context.Context, head, tree string, ui bool, timeout time.Duration,
) (end tracker.End, ran, owed bool) {
	r.mainMu.Lock()
	defer r.mainMu.Unlock()

	uiDone, warm := r.warmedOn(ctx, head)
	if warm && (!ui || uiDone) {
		return tracker.End{}, false, false
	}

	r.setMainSince(time.Now())

	end, owed = r.mainChecks(ctx, head, !warm, ui, timeout), ui
	if ctx.Err() == nil && !engine.WasCut(ctx) && end.Result != tracker.ResBlocked {
		settled := ui && r.settleUI(ctx, tree, &end)
		r.warmed[head] = uiDone || settled
		owed = ui && !settled
	}

	r.warmSignalled(head, ui, &end)

	return end, true, owed
}

func (r *Checks) setMainSince(at time.Time) {
	r.mu.Lock()
	r.mainSince = at
	r.mu.Unlock()
}

// mainUI is head's ui/ tree id, "" without one; stale says no settled page run covers it.
func (r *Checks) mainUI(ctx context.Context, head string) (tree string, stale bool) {
	tree, err := proc.Git(ctx, r.paths.Root, "rev-parse", "--verify", "--quiet", head+":ui")
	if err != nil {
		return "", false
	}

	settled, err := r.t.WarmUITree(ctx)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)

		return tree, true
	}

	return tree, tree != settled
}

// settleUI says the page's run in end settled, and records tree as covered if so.
func (r *Checks) settleUI(ctx context.Context, tree string, end *tracker.End) bool {
	if !uiSettled(end) {
		return false
	}

	if tree != "" {
		if err := r.t.SetWarmUITree(ctx, tree); err != nil {
			r.e.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)
		}
	}

	return true
}

// oweUI leaves an owed page run to the next queued one; queueing it here would loop.
func (r *Checks) oweUI(owed bool) {
	r.mu.Lock()
	r.warmUI = r.warmUI || owed
	r.mu.Unlock()
}

// uiSettled says the page's commands reached a result in end: all passed, or one failed.
func uiSettled(end *tracker.End) bool {
	return end.Result == tracker.ResPassed || slices.ContainsFunc(end.Output.Runs, func(c tracker.CheckRun) bool {
		words := strings.Fields(c.Cmd)

		return c.Result == tracker.ResFailed && len(words) > 0 &&
			(strings.HasPrefix(words[len(words)-1], "ui-") || words[len(words)-1] == checkUITarget)
	})
}

// warmSignalled queues the warm run again, once per head, when a foreign signal ended it. Under mainMu.
func (r *Checks) warmSignalled(head string, ui bool, end *tracker.End) {
	if end.Result == tracker.ResBlocked && strings.HasPrefix(end.Output.Report, signalledWhy) && !r.warmAgain[head] {
		r.warmAgain[head] = true
		r.QueueWarm(ui)
	}
}

// mainChecks runs check-app when app, and check-ui when ui, in main's worktree; without the page's modules app's still
// run, and passing they end blocked. Under mainMu.
func (r *Checks) mainChecks(ctx context.Context, head string, app, ui bool, timeout time.Duration) tracker.End {
	defer r.countRun()()

	dir, cmds, err := r.mainCmds(ctx, head, app, ui)

	return r.runOnMain(ctx, head, dir, cmds, err, timeout)
}

// runOnMain runs cmds on head in dir and files what is flaky; setup is why some commands are missing, which blocks a run
// that otherwise passed. Under mainMu, the caller holds countRun.
func (r *Checks) runOnMain(
	ctx context.Context, head, dir string, cmds []Cmd, setup error, timeout time.Duration,
) tracker.End {
	defer r.unstashFailed(ctx, 0)

	ctx, waits := withWaits(ctx)
	started := time.Now()

	var (
		end   tracker.End
		found []*flakyFound
		tree  checkedTree
	)

	if len(cmds) > 0 {
		tree = r.readTree(ctx, dir)
		end, found = r.mainRun(ctx, head, dir, cmds, timeout)
	}

	r.fileFound(ctx, 0, tree, started, end.Output.Runs, found)

	if setup != nil && (len(cmds) == 0 || end.Result == tracker.ResPassed) {
		end.Result, end.Output.Report = tracker.ResBlocked, setup.Error()
	}

	end.Output.Report += sleptNote(&end.Output) + waits.note()

	return end
}

// mainRun runs cmds on head in dir; a test failure that a rerun clears is flaky, returned to file, any other failure
// files the issue that fixes main and answers blame's question on that head. Under mainMu.
func (r *Checks) mainRun(
	ctx context.Context, head, dir string, cmds []Cmd, timeout time.Duration,
) (tracker.End, []*flakyFound) {
	var (
		runs  []tracker.CheckRun
		flaky []string
		found []*flakyFound
	)

	for {
		end, out, events, at := r.runChecks(ctx, nil, dir, cmds, timeout)
		end.Output.Runs, end.Output.Flaky = append(runs, end.Output.Runs...), flaky

		if end.Result != tracker.ResFailed || ctx.Err() != nil {
			return end, found
		}

		names := []string{cmds[at].String()}

		pkgs, ok := failedTests(out)
		if ok {
			names = failedNames(pkgs)
		}

		cleared, rerr := r.mainCleared(ctx, dir, out, pkgs, end.Output.Runs[len(runs)+at].Red)
		if signalled, killed := errors.AsType[*signalledError](rerr); killed {
			end.Result, end.Output.Report = tracker.ResBlocked, signalledRerun(signalled)
			end.Output.Runs[len(runs)+at].Result = tracker.ResBlocked

			return end, found
		}

		if len(cleared) > 0 {
			if end.Output.Runs[len(runs)+at].Slept == 0 {
				found = append(found, &flakyFound{names: cleared, out: out, events: events})
			}

			runs, flaky = end.Output.Runs[:len(runs)+at+1], append(flaky, cleared...)
			runs[len(runs)-1].Result = tracker.ResPassed
			cmds = cmds[at+1:]

			continue
		}

		if engine.WasCut(ctx) {
			return end, found
		}

		if ok {
			r.mainReds[head+" "+strings.Join(names, " ")] = mainFailed{names: names, out: out}
		}

		// A cut arriving after a red command must not lose main's fix.
		return r.mainRedEnd(context.WithoutCancel(ctx), head, names, &end), found
	}
}

// mainCleared are the flaky names of a failed command that a rerun passes: the go tests of pkgs, else the red vitest
// files; err is that rerun's.
func (r *Checks) mainCleared(ctx context.Context, dir, out string, pkgs []failedPkg, red []string) ([]string, error) {
	if len(pkgs) == 0 {
		pass, err := r.uiFlaky(ctx, dir, out, red)
		if pass {
			return red, nil
		}

		return nil, err
	}

	pass, _, err := r.testsPass(ctx, dir, pkgs)
	if pass {
		return failedNames(pkgs), nil
	}

	return nil, err
}

// mainCmds checks out main's worktree at head and names its checks, app's when app, the page's when ui, its modules set
// up; modules it cannot set up leave app's checks beside the error.
func (r *Checks) mainCmds(ctx context.Context, head string, app, ui bool) (string, []Cmd, error) {
	dir, err := r.mainTree(ctx, head)
	if err != nil {
		return "", nil, fmt.Errorf("main worktree: %w", err)
	}

	var cmds []Cmd
	if app {
		cmds = makeChecks(dir, "check-app", "app-vet", "app-test", "app-lint")
	}

	if !ui {
		return dir, cmds, nil
	}

	if err = r.host.Modules(ctx, dir); err != nil {
		return dir, cmds, fmt.Errorf("modules: %w", err)
	}

	return dir, append(cmds, makeChecks(dir, "check-ui", "ui-types", "ui-check", "ui-bundle")...), nil
}

// warmedOn says app's checks need no run on head, warmed here or proven by a land, and uiDone the page's too. Under mainMu.
func (r *Checks) warmedOn(ctx context.Context, head string) (uiDone, warm bool) {
	if uiDone, warm = r.warmed[head]; warm {
		return uiDone, true
	}

	proven, err := r.t.WarmGoHead(ctx)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: main checks: %v", err)
	}

	return false, proven == head
}

// mainRedEnd files the issue that fixes main, unless an open one names the failure, and says so in end.
func (r *Checks) mainRedEnd(ctx context.Context, head string, names []string, end *tracker.End) tracker.End {
	short := head[:min(len(head), shortSHA)]
	fix := r.fileMainRed(ctx, 0, short, names, mainRedSection(r.unstashFailed(ctx, 0), end.Output.Runs))
	end.Output.MainRed = head
	end.Output.Report = fmt.Sprintf("main %s fails %s; %s", short, strings.Join(names, ", "), fix)

	return *end
}

// runsTime is the summed wall time of the commands that ran.
func runsTime(runs []tracker.CheckRun) time.Duration {
	var s int

	for k := range runs {
		s += runs[k].Seconds
	}

	return time.Duration(s) * time.Second
}

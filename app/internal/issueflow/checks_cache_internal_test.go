package issueflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"patrol/internal/issueflow/checks"
	"patrol/internal/nodemodules"
	"patrol/internal/proc"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// sleeperScript writes the shell's pid and its child's to the file of $0, then waits for the child.
const sleeperScript = `sleep 60 & echo "$$ $!" > "$0.tmp"; mv "$0.tmp" "$0"; wait`

// sleeper is a check command that runs until killed.
func sleeper(file string) []string { return []string{"sh", "-c", sleeperScript, file} }

// sleeperPids waits for sleeper to write its pids.
func sleeperPids(t *testing.T, file string) []int {
	t.Helper()

	var data []byte

	testkit.Eventually(t, "the check starts", func() bool {
		var err error

		data, err = os.ReadFile(file)

		return err == nil
	})

	var shell, child int
	if _, err := fmt.Sscan(string(data), &shell, &child); err != nil {
		t.Fatal(err)
	}

	return []int{shell, child}
}

func requireGone(t *testing.T, pids []int) {
	t.Helper()

	for _, pid := range pids {
		testkit.Eventually(t, fmt.Sprintf("pid %d ends with its check", pid), func() bool {
			return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
		})
	}
}

// cutChecksStep opens a checks step on a taken issue and cuts its running check with StopChecks.
func cutChecksStep(t *testing.T) (r *Runner, id int64, resume func()) {
	t.Helper()

	r, _, _ = newRunner(t)
	r.checks.Exec = r.checks.RunArgv
	ctx := t.Context()
	dir := t.TempDir()
	file := filepath.Join(dir, "pids")

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a change"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	item, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &item))

	item, err = r.t.Get(ctx, id)
	noErr(t, err)

	r.mu.Lock()
	err = r.FlyFor(ctx, &item, tracker.StepChecks, 0, func(wctx context.Context, _ int64) tracker.End {
		return r.checks.Lane(wctx, &item, dir, []checks.Cmd{{Argv: sleeper(file)}}, time.Minute)
	}, nil, nil)
	r.mu.Unlock()
	noErr(t, err)

	pids := sleeperPids(t, file)
	resume = r.StopChecks(t.Context())

	r.flights.Wait()
	requireGone(t, pids)

	open, err := r.t.OpenSteps(ctx)
	if err != nil || len(open) != 1 || !r.inflight[id] {
		t.Fatalf("open steps %+v, %v, inflight %v; want the checks step open", open, err, r.inflight[id])
	}

	return r, id, resume
}

// requireLostChecks requires the item's one checks step to have ended lost.
func requireLostChecks(t *testing.T, r *Runner, id int64) {
	t.Helper()

	steps, err := r.t.Steps(t.Context(), id, 0)
	noErr(t, err)

	var got []string

	for k := range steps {
		if steps[k].Step == tracker.StepChecks {
			got = append(got, steps[k].Result)
		}
	}

	if !slices.Equal(got, []string{tracker.ResLost}) {
		t.Fatalf("checks steps ended %q, want one lost", got)
	}
}

func TestStoppedChecksStepStaysOpen(t *testing.T) {
	t.Parallel()

	t.Run("next start", func(t *testing.T) {
		t.Parallel()

		r, id, _ := cutChecksStep(t)
		r.EndCut(t.Context())
		requireLostChecks(t, r, id)
	})

	t.Run("failed exec", func(t *testing.T) {
		t.Parallel()

		r, id, resume := cutChecksStep(t)
		resume()
		requireLostChecks(t, r, id)

		if r.inflight[id] {
			t.Error("resume left the inflight mark")
		}
	})
}

// A stop kills the group of a running make; its step stays open, then ends lost.
func TestStopChecksEndsMake(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	wt := t.TempDir()
	file := filepath.Join(t.TempDir(), "pids")
	bin := patrolBin(r)

	noErr(t, os.MkdirAll(filepath.Dir(bin), 0o755))
	// patrol runs it as `BIN make WT TARGET`.
	noErr(t, os.WriteFile(bin, []byte("#!/bin/sh\nexec sh -c '"+sleeperScript+"' "+file+"\n"), 0o755))

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a change"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	item, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.Take(ctx, &item))

	item, err = r.t.Get(ctx, id)
	noErr(t, err)

	r.mu.Lock()
	err = r.FlyFor(ctx, &item, tracker.StepMake, 0, func(wctx context.Context, step int64) tracker.End {
		return r.RunTargets(wctx, &item, wt, []string{"gen", "lint"}, step)
	}, nil, nil)
	r.mu.Unlock()
	noErr(t, err)

	pids := sleeperPids(t, file)

	if pgid, perr := syscall.Getpgid(pids[0]); perr != nil || pgid != pids[0] || pgid == syscall.Getpgrp() {
		t.Errorf("pgid of make = %d, %v, want its own group %d", pgid, perr, pids[0])
	}

	resume := r.StopChecks(t.Context())

	r.flights.Wait()
	requireGone(t, pids)

	open, err := r.t.OpenSteps(ctx)
	if err != nil || len(open) != 1 || open[0].Step != tracker.StepMake {
		t.Fatalf("open steps %+v, %v; want the make step", open, err)
	}

	resume()

	steps, err := r.t.Steps(ctx, id, 0)
	noErr(t, err)

	var got []string

	for k := range steps {
		if steps[k].Step == tracker.StepMake {
			got = append(got, steps[k].Result)
		}
	}

	if !slices.Equal(got, []string{tracker.ResLost}) {
		t.Fatalf("make steps ended %q, want one lost", got)
	}
}

// A land whose check a stop cut waits: the issue stays on the land path and the next tick lands it.
func TestStoppedLandCheckWaits(t *testing.T) {
	t.Parallel()

	r, _, id, _, ask := landAskedBesideBusy(t)
	ctx := t.Context()

	var (
		stopped atomic.Bool
		calls   atomic.Int32
	)

	stopped.Store(true)

	stub(r).landCheck = func(context.Context, int64, string) error {
		calls.Add(1)

		if stopped.Load() {
			return fmt.Errorf("build app: %w: signal: interrupt", proc.ErrStopped)
		}

		return nil
	}

	_, err := r.t.Answer(ctx, ask, "Land", "")
	noErr(t, err)
	endLaneStep(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed)

	before, err := r.t.AllSteps(ctx, id)
	noErr(t, err)

	ticks(t, r, 2)

	after, err := r.t.AllSteps(ctx, id)
	noErr(t, err)

	if calls.Load() == 0 || stateOf(t, r, id) != tracker.StateWorking || len(after) != len(before) {
		t.Fatalf("%d land checks, #%d %s, steps %d then %d; want it waiting to land", calls.Load(), id, stateOf(t, r, id),
			len(before), len(after))
	}

	r.toldMu.Lock()
	_, delayed := r.land.Seam().Delays[id]
	r.toldMu.Unlock()

	if delayed {
		t.Error("the cut land counted as a failure")
	}

	stopped.Store(false)
	ticks(t, r, 2)

	if got := stateOf(t, r, id); got != tracker.StateDone {
		t.Fatalf("#%d %s after the stop, want it landed", id, got)
	}
}

func TestStopChecksEndsNodeModules(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var wakes, calls atomic.Int32

	stub(r).wakeFn = func() { wakes.Add(1) }

	started := make(chan struct{}, 1)
	stub(r).npmCI = func(run context.Context, _ string) error {
		if calls.Add(1) > 2 {
			return nil
		}

		started <- struct{}{}

		<-run.Done()

		return run.Err()
	}

	wt := r.Worktree(7)
	put(t, filepath.Join(wt, "ui", "package.json"), "{}\n")
	put(t, filepath.Join(wt, "ui", "package-lock.json"), "{}\n")

	ctx, cut := withCut(t.Context())
	returned := make(chan error, 1)

	go func() { returned <- r.laneModules(ctx, wt) }()

	<-started

	resume := r.StopChecks(t.Context())

	if err := <-returned; !errors.Is(err, context.Canceled) || !cut.Load() {
		t.Errorf("a stopped install: %v, cut %t", err, cut.Load())
	}

	ctx, cut = withCut(t.Context())
	if err := r.laneModules(ctx, wt); !errors.Is(err, errStopping) || !cut.Load() || calls.Load() != 1 {
		t.Errorf("an install while stopped: %v, cut %t, %d calls", err, cut.Load(), calls.Load())
	}

	refused := wakes.Load()

	r.modulesPending(t.Context(), 7)
	r.flights.Wait()

	requireNoWake(t, &wakes, refused)
	resume()
	r.modulesPending(t.Context(), 7)
	<-started

	before := wakes.Load()
	resume = r.StopChecks(t.Context())
	r.flights.Wait()

	requireNoWake(t, &wakes, before)
	requireNoProblem(t, r, 7)
	resume()

	if err := r.laneModules(t.Context(), wt); err != nil || calls.Load() != 3 {
		t.Errorf("an install after resume: %v, %d calls", err, calls.Load())
	}
}

func TestLaneModulesWaitsForInstall(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	installs := countNPMCI(r)

	wt := r.Worktree(7)
	ui := filepath.Join(wt, "ui")
	put(t, filepath.Join(ui, "package.json"), "{}\n")
	put(t, filepath.Join(ui, "package-lock.json"), "{}\n")

	started, release, held := make(chan struct{}), make(chan struct{}), make(chan error, 1)

	go func() {
		held <- nodemodules.Ensure(t.Context(), ui, stub(r).ModulesStale, nil, func(context.Context, string) error {
			close(started)
			<-release
			put(t, filepath.Join(ui, "node_modules", ".bin", "vite"), "")
			put(t, filepath.Join(ui, "node_modules", ".package-lock.json"), "")

			return nil
		})
	}()

	<-started

	// The waiter starts while the modules are stale, so only a check under the lock spares its install.
	waited := make(chan error, 1)

	go func() { waited <- r.laneModules(t.Context(), wt) }()

	window, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()

	select {
	case err := <-waited:
		t.Fatalf("a lane during an install returned: %v", err)
	case <-window.Done():
	}

	close(release)
	noErr(t, <-held)
	noErr(t, <-waited)

	if *installs != 0 {
		t.Errorf("%d installs after another's, want none", *installs)
	}
}

func requireNoWake(t *testing.T, wakes *atomic.Int32, before int32) {
	t.Helper()

	if got := wakes.Load(); got != before {
		t.Errorf("a run the stop cut or refused woke %d times", got-before)
	}
}

func requireNoProblem(t *testing.T, r *Runner, id int64) {
	t.Helper()

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if text := r.flagged[id]; text != "" {
		t.Errorf("a stopped run recorded a problem: %s", text)
	}
}

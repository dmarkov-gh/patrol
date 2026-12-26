package checks

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/checkprofile"
	"patrol/internal/engine"
	"patrol/internal/queue"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// onePlace gives r one place.
func onePlace(r *Checks) {
	r.e.Running().Levels = queue.Default()
	r.e.Levels().Steps = map[string]queue.Step{tracker.StepChecks: {Commands: 1}}
}

func queued(r *Checks) int {
	r.places.mu.Lock()
	defer r.places.mu.Unlock()

	return len(r.places.queue)
}

func waitQueued(t *testing.T, r *Checks, n int) {
	t.Helper()
	testkit.Eventually(t, "the commands queue", func() bool { return queued(r) == n })
}

func requireNoneStarted(t *testing.T, started ...chan heldCmd) {
	t.Helper()

	for _, s := range started {
		select {
		case <-s:
			t.Fatal("a command started beside the one holding the place")
		default:
		}
	}
}

func TestCommandPlacesNeverOverlap(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	onePlace(r)
	holdCmds(r)

	ctx, full := heldRun(t.Context())
	done := make(chan tracker.End, 1)

	go func() {
		done <- r.Lane(ctx, &tracker.Item{}, t.TempDir(),
			[]Cmd{{Argv: []string{"make", "app-vet"}}, {Argv: []string{"make", "ui-lint"}}}, time.Minute)
	}()

	first := <-full

	waitQueued(t, r, 1)

	qctx, quick := heldRun(WithQuick(t.Context()))
	quickDone := make(chan tracker.End, 1)

	go func() {
		quickDone <- r.Lane(qctx, &tracker.Item{}, t.TempDir(), []Cmd{{Argv: []string{"make", "app-vet"}}}, time.Minute)
	}()

	waitQueued(t, r, 2)
	requireNoneStarted(t, full, quick)

	first.exit <- 0

	short := <-quick

	requireNoneStarted(t, full)

	short.exit <- 0

	second := <-full
	second.exit <- 0

	if end := <-quickDone; !strings.Contains(end.Output.Report, "make app-vet") {
		t.Errorf("the quick run reports %q, want its command's wait", end.Output.Report)
	}

	if end := <-done; end.Result != tracker.ResPassed || !strings.Contains(end.Output.Report, "make ui-lint") {
		t.Errorf("the run ended %s %q, want passed, naming its command that waited", end.Result, end.Output.Report)
	}
}

func TestRaisedCommandsLimitFreesWaiters(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	limit := func(commands int) {
		levels := queue.Default()
		levels.Steps[tracker.StepChecks] = queue.Step{Commands: commands}
		r.e.SetRunning(&engine.Running{Levels: levels})
		r.LimitsChanged()
	}
	started := make(chan func(), 4)
	start := func() {
		release, err := r.place(t.Context(), "make app-vet")
		if err != nil {
			t.Error(err)
		}

		started <- release
	}

	limit(0)
	start()

	release := <-started

	limit(1) // the command started under no limit holds the one place

	for range 3 {
		go start()
	}

	waitQueued(t, r, 3)
	limit(2)

	<-started

	if n := queued(r); n != 2 {
		t.Fatalf("%d commands wait after one place more, want 2", n)
	}

	limit(1) // stops none, and the freed place is over it
	release()

	if n := queued(r); n != 2 {
		t.Fatalf("%d commands wait under the lowered limit, want 2", n)
	}

	limit(0)

	<-started
	<-started
}

func TestCommandPlacesAfterDistGate(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	onePlace(r)

	r.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 0, nil }

	cmds := []Cmd{{Argv: []string{"make", "ui-bundle"}}, {Argv: []string{"make", "app-vet"}},
		{Argv: []string{"make", "ui-lint"}}}

	end := r.Lane(t.Context(), &tracker.Item{}, t.TempDir(), cmds, time.Minute)
	if end.Result != tracker.ResPassed {
		t.Errorf("the run ended %s %q, want passed", end.Result, end.Output.Report)
	}
}

func TestCommandPlaceWaitOutsideTimeout(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	onePlace(r)

	synctest.Test(t, func(t *testing.T) {
		release, err := r.place(t.Context(), "other")
		noErr(t, err)

		done := make(chan tracker.End, 1)

		go func() {
			done <- Timed(t.Context(), time.Minute, func(ctx context.Context) tracker.End {
				got, err := r.place(ctx, "make app-vet")
				noErr(t, err)

				defer got()

				child, cancel := context.WithCancel(ctx)
				defer cancel()

				if err := child.Err(); err != nil {
					t.Errorf("after the wait: %v, want the run alive", err)
				}

				start := time.Now()

				<-child.Done()

				if d := time.Since(start); d != time.Minute || !errors.Is(child.Err(), context.DeadlineExceeded) ||
					!errors.Is(context.Cause(child), context.DeadlineExceeded) {
					t.Errorf("the child ended after %s with %v, want the deadline after a minute", d, child.Err())
				}

				return tracker.End{}
			})
		}()

		time.Sleep(time.Hour)
		release()

		<-done
	})

	r.Exec = func(context.Context, string, []string, io.Writer) (int, error) { return 0, nil }

	synctest.Test(t, func(t *testing.T) {
		release, err := r.place(t.Context(), "other")
		noErr(t, err)

		done := make(chan tracker.End, 1)

		go func() {
			done <- Timed(t.Context(), time.Minute, func(ctx context.Context) tracker.End {
				turn := &turnCell{}
				_, took, _, err := r.execCheck(context.WithValue(ctx, turnKey{}, turn), t.TempDir(),
					&Cmd{Argv: []string{"true"}}, io.Discard)

				if err != nil || took != 0 || ctx.Err() != nil {
					t.Errorf("after an hour's wait: took %s, %v, %v; want the wait left out", took, err, ctx.Err())
				}

				return tracker.End{}
			})
		}()

		time.Sleep(time.Hour)
		release()

		<-done
	})
}

func TestEveryCheckCommandTakesAPlace(t *testing.T) {
	t.Parallel()

	r, _, root := newChecks(t)
	onePlace(r)

	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet\napp-vet:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")

	ran := make(chan string, 8)
	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		ran <- argv[len(argv)-1]

		return 0, nil
	}
	r.Stress = func(context.Context, checkprofile.StressOptions, io.Writer) error {
		ran <- "stress"

		return nil
	}

	lane := worktree(r, 1)
	git(t, root, "worktree", "add", "-q", lane, "-b", "lane")
	put(t, filepath.Join(lane, "app", "go.mod"), "module m\n\ngo 1.26\n")
	put(t, filepath.Join(lane, "app", "p", "p_test.go"), "package p\n\nimport \"testing\"\n\nfunc TestP(*testing.T) {}\n")

	head, err := r.host.MainHead(t.Context())
	noErr(t, err)

	release, err := r.place(t.Context(), "other")
	noErr(t, err)

	done := make(chan error, 3)

	go func() {
		_, err := r.checkExec(t.Context(), lane, []string{"go", "rerun"}, io.Discard)
		done <- err
	}()
	go func() {
		_, err := r.stressAll(t.Context(), lane)
		done <- err
	}()
	go func() {
		r.mainMu.Lock()
		defer r.mainMu.Unlock()

		r.mainChecks(withWarmRun(t.Context()), head, true, false, time.Minute)

		done <- nil
	}()

	waitQueued(t, r, 3)

	if len(ran) != 0 {
		t.Fatalf("%d commands ran beside the place's holder", len(ran))
	}

	release()

	for range 3 {
		noErr(t, <-done)
	}

	got := []string{<-ran, <-ran, <-ran}
	if !slices.Contains(got, "stress") || !slices.Contains(got, "rerun") {
		t.Errorf("ran %q, want the rerun, the stress and main's command", got)
	}
}

func TestWaitingRunCutsMainLint(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	onePlace(r)

	lint, cancel := context.WithCancel(t.Context())
	defer cancel()

	r.lint = fullLint{running: true, cancel: cancel}

	release, err := r.place(t.Context(), "lint")
	noErr(t, err)

	if !r.places.busy(1) {
		t.Error("the one place taken, want busy")
	}

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 2)
	wait := func(ctx context.Context) {
		_, err := r.place(ctx, "make app-vet")
		done <- err
	}

	go wait(WithQuick(ctx))

	waitQueued(t, r, 1)

	if lint.Err() != nil {
		t.Error("a quick command's wait cut main's lint")
	}

	go wait(ctx)

	<-lint.Done()

	waitQueued(t, r, 2)
	stop()

	for range 2 {
		if err := <-done; err == nil {
			t.Error("a stopped wait got a place")
		}
	}

	release()

	if r.places.busy(1) || queued(r) != 0 {
		t.Error("stopped waiters keep the place")
	}

	if n := r.slackCPUs(); n != r.e.Levels().ChecksCPUs(runtime.NumCPU(), 1) {
		t.Errorf("the slack of one place follows %d cores", n)
	}
}

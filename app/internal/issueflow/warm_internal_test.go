package issueflow

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/issueflow/checks"
	"patrol/internal/queue"
	"patrol/internal/tracker"
)

// warmRunner is a runner whose main has the split check targets; exit is what app-test exits with.
func warmRunner(t *testing.T, exit func() int) (r *Runner, ran *[]string) {
	t.Helper()

	r, _, root := newRunner(t)
	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")

	var got []string

	r.checks.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		got = append(got, argv[len(argv)-1])

		if argv[len(argv)-1] == "app-test" || argv[0] == "go" {
			if n := exit(); n != 0 {
				fmt.Fprint(out, earlyFail)

				return n, nil
			}
		}

		return 0, nil
	}

	return r, &got
}

// reloadChecks gives r new checks, as a reload does, running commands as before.
func reloadChecks(r *Runner) {
	exec := r.checks.Exec
	r.checks = checks.New(r.Engine, checksHost{r}, 0)
	r.checks.Exec = exec
}

func mainLines(t *testing.T, r *Runner) []string {
	t.Helper()

	feed, err := r.t.Feed(t.Context(), 0, 0, 100)
	noErr(t, err)

	var out []string

	for k := range feed {
		if feed[k].Kind == tracker.EventMainRun {
			out = append(out, feed[k].Text)
		}
	}

	return out
}

func TestWarmMainWaitsForPendingReload(t *testing.T) {
	t.Parallel()

	r, ran := warmRunner(t, func() int { return 0 })
	pending := true
	stub(r).reloadPending = func() bool { return pending }

	r.checks.QueueWarm(true)
	r.checks.Next(t.Context())
	r.flights.Wait()

	if len(*ran) != 0 || !r.checks.Due() {
		t.Fatalf("ran %q, due %t with a reload pending", *ran, r.checks.Due())
	}

	pending = false

	r.checks.Next(t.Context())
	r.flights.Wait()
	r.checks.Next(t.Context())
	r.flights.Wait()

	if !slices.Equal(*ran, []string{"app-vet", "app-test", "app-lint", "check-ui"}) {
		t.Errorf("ran %q: want app's checks and the owed page's once", *ran)
	}
}

func TestWarmMainRunsOutsideSlots(t *testing.T) {
	t.Parallel()

	r, ran := warmRunner(t, func() int { return 0 })
	r.Running().Slots[tracker.KindIssue] = 1
	ctx := t.Context()

	var held []int

	r.checks.Exec = func(cctx context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		*ran = append(*ran, argv[len(argv)-1])
		held = append(held, r.slotHolders(cctx, nil).used)

		return 0, nil
	}

	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 2}
	limitIssue(t, r, tracker.StepChecks)

	r.WarmMain(ctx)
	r.checks.Next(ctx)
	r.flights.Wait()

	if !slices.Equal(*ran, []string{"app-vet", "app-test", "app-lint"}) {
		t.Fatalf("ran %v with every slot busy and a checks run free, want the warm run", *ran)
	}

	if slices.ContainsFunc(held, func(n int) bool { return n != 0 }) {
		t.Errorf("slots busy during the warm run %v, want none", held)
	}
}

func TestWarmMainWaitsForChecksLimit(t *testing.T) {
	t.Parallel()

	r, ran := warmRunner(t, func() int { return 0 })
	ctx := t.Context()
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 2}
	r.Waiting, r.LimitWait, r.Slotless = map[int64]string{}, map[int64]bool{}, map[int64]bool{}

	var said []string

	stub(r).say = func(format string, args ...any) {
		if line := fmt.Sprintf(format, args...); strings.Contains(line, "wait for a checks limit") {
			said = append(said, line)
		}
	}

	first, firstStep := limitIssue(t, r, tracker.StepChecks)
	second, _ := limitIssue(t, r, tracker.StepChecks)
	waiter := groomedIssue(t, r)
	noErr(t, r.t.SetState(ctx, waiter, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	r.checks.QueueWarm(true)

	for range 2 {
		r.checks.Next(ctx)
		r.flights.Wait()
	}

	if len(*ran) != 0 || !r.checks.Due() {
		t.Fatalf("ran %q, due %t with the checks limit full", *ran, r.checks.Due())
	}

	want := fmt.Sprintf("steward: main checks wait for a checks limit: 2 of 2 busy, held by #%d, #%d", first, second)
	if !slices.Equal(said, []string{want}) {
		t.Errorf("wait lines %q, want %q once", said, want)
	}

	checkWaitingRunUncounted(t, r, first, second)

	_, err := r.t.EndStep(ctx, firstStep, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)

	checkWarmClaim(t, r, waiter, second)

	started, release := make(chan struct{}), make(chan struct{})
	run := r.checks.Exec

	var once sync.Once

	r.checks.Exec = func(cctx context.Context, dir string, argv []string, out io.Writer) (int, error) {
		once.Do(func() {
			close(started)
			<-release
		})

		return run(cctx, dir, argv, out)
	}

	r.checks.Next(ctx)
	<-started

	if r.checks.Due() {
		t.Error("main's run is still due with a checks limit free")
	}

	checkWarmClaim(t, r, waiter, second)
	close(release)
	r.flights.Wait()

	if !slices.Contains(*ran, "check-ui") {
		t.Errorf("ran %q, want the owed page's checks", *ran)
	}

	if r.stepFull(ctx, tracker.StepChecks) {
		t.Error("the checks limit is full after main's run ended")
	}
}

// limitReason is the reason an issue holding no land ticket gets for a launch of checks with a free slot.
func limitReason(t *testing.T, r *Runner) string {
	t.Helper()

	in := &flow.Input{Item: tracker.Item{ID: 1 << 40, Kind: tracker.KindIssue}}
	d := &flow.Decision{Kind: flow.Launch, Step: tracker.StepChecks}
	in.Gates.Slot = r.slotGate(t.Context(), in, d, true, false)

	return flow.DecideMove(in, d).Reason
}

// checkWaitingRunUncounted says first's and second's checks fill the limit of 2, and main's waiting run is not counted.
func checkWaitingRunUncounted(t *testing.T, r *Runner, first, second int64) {
	t.Helper()

	reason := limitReason(t, r)
	mustContain(t, "idle reason", reason, fmt.Sprintf("2 of 2 busy, held by #%d, #%d", first, second))

	if strings.Contains(reason, "main's warm run") || !r.stepFull(t.Context(), tracker.StepChecks) {
		t.Errorf("waiting main run: reason %q; want a full limit that does not count it", reason)
	}
}

// checkWarmClaim says main's run, due or running beside holder's checks under a limit of 2, keeps waiter's checks
// waiting and is named in waiter's idle reason; the land ticket holder's checks wait for that limit too.
func checkWarmClaim(t *testing.T, r *Runner, waiter, holder int64) {
	t.Helper()

	ctx := t.Context()

	if kind := launchKind(t, r, waiter, tracker.StepChecks); kind != engine.WaitSlot || !r.LimitWait[waiter] {
		t.Fatalf("checks beside main's run: %q, heavy wait %v; want a wait", kind, r.LimitWait)
	}

	delete(r.LimitWait, waiter)

	reason := limitReason(t, r)
	mustContain(t, "idle reason", reason, fmt.Sprintf("2 of 2 busy, held by #%d, main's warm run", holder))

	r.land.Hold(waiter)
	defer r.land.Hold(0)

	if !r.land.ChecksFree(waiter, tracker.StepChecks) ||
		!stepWaitsOf(ctx, r, &flow.Input{Item: tracker.Item{ID: waiter, Kind: tracker.KindIssue}},
			&flow.Decision{Kind: flow.Launch, Step: tracker.StepChecks}, true) || !r.LimitWait[waiter] {
		t.Error("the land ticket holder's checks pass the limit main's run fills")
	}

	delete(r.LimitWait, waiter)
}

func TestWarmMainBesideChecksLimit(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		limit int
		lane  bool
		runs  bool
	}{
		{"no checks limit", 0, false, true},
		{"land lane run", 1, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, ran := warmRunner(t, func() int { return 0 })
			r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: tc.limit}
			id, _ := limitIssue(t, r, tracker.StepChecks)

			if tc.lane {
				r.toldMu.Lock()
				*r.land.Seam().Checks = id
				r.toldMu.Unlock()
			}

			r.checks.QueueWarm(false)
			r.checks.Next(t.Context())
			r.flights.Wait()

			if runs := len(*ran) != 0; runs != tc.runs {
				t.Errorf("main's run ran %t, want %t", runs, tc.runs)
			}
		})
	}
}

func TestPendingReloadClaimsNoChecksLimit(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}
	pending := true
	stub(r).reloadPending = func() bool { return pending }
	r.checks.QueueWarm(false)

	if r.stepFull(t.Context(), tracker.StepChecks) {
		t.Error("a run held by a pending reload takes the checks limit")
	}

	pending = false

	if !r.stepFull(t.Context(), tracker.StepChecks) {
		t.Error("a due run does not take the checks limit")
	}
}

// landRunner is a split runner with a page in main and an issue on a .claude/ file waiting for its Land answer; ran is
// the make targets run outside the issue's worktree.
func landRunner(t *testing.T) (r *Runner, ran *[]string, id, ask int64) {
	t.Helper()

	r, f, root := newRunner(t)
	ctx := t.Context()

	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\n"+uiPartsMakefile)
	put(t, filepath.Join(root, "ui", "a.ts"), "x\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "agent rule"})
	noErr(t, err)

	var got []string

	r.checks.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		if argv[0] == "make" && argv[2] != r.Worktree(id) {
			got = append(got, argv[len(argv)-1])
		}

		return 0, nil
	}
	f.answers["lead"] = ans(tracker.ResGroomed, groomed(".claude/agents/coder.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Tell the coder its worktree"},
			func() { proposeLane(t, r, id, ".claude/agents/coder.md", "rule\n") }
	}

	ticks(t, r, 8)

	asks, err := r.t.Asks(ctx, id)
	if err != nil || len(asks) != 1 {
		t.Fatalf("asks %v %v, want the Land ask", asks, err)
	}

	reloadChecks(r)

	got = nil

	return r, &got, id, asks[0].ID
}

// landAnswered answers the Land ask and ticks until the issue is done and its warm run ended.
func landAnswered(t *testing.T, r *Runner, id, ask int64) {
	t.Helper()

	_, err := r.t.Answer(t.Context(), ask, "Land", "")
	noErr(t, err)

	ticks(t, r, 12)

	if got := stateOf(t, r, id); got != tracker.StateDone {
		t.Fatalf("#%d %s, want it landed", id, got)
	}
}

func TestLandAfterChecksSkipsWarmGo(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name             string
		rechecked, owing bool
	}{
		{"main unmoved, page unsettled", false, true},
		{"rechecked, page unsettled", true, true},
		{"main unmoved, page settled", false, false},
		{"rechecked, page settled", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			checkLandSkipsWarmGo(t, tc.rechecked, tc.owing)
		})
	}
}

func checkLandSkipsWarmGo(t *testing.T, rechecked, owing bool) {
	t.Helper()

	r, ran, id, ask := landRunner(t)
	ctx := t.Context()
	root := r.paths.Root

	if rechecked {
		put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\nother:\n"+
			uiPartsMakefile)
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", "user commit")
	}

	var want []string
	if owing {
		want = []string{"ui-types", "ui-check", "ui-bundle"}
	} else {
		noErr(t, r.t.SetWarmUITree(ctx, git(t, root, "rev-parse", "main:ui")))
	}

	landAnswered(t, r, id, ask)

	check := func(step string, events int) {
		t.Helper()

		if !slices.Equal(*ran, want) {
			t.Errorf("%s: ran %q, want %q", step, *ran, want)
		}

		if lines := mainLines(t, r); len(lines) != events {
			t.Errorf("%s: main events %q, want %d", step, lines, events)
		}
	}
	events := 0

	if owing {
		events = 1
	}

	check("after the land", events)

	// A reload forgets the warmed heads; an unsettled page runs again.
	reloadChecks(r)

	*ran = nil

	if owing {
		noErr(t, r.t.SetWarmUITree(ctx, ""))

		events++
	}

	r.WarmMain(ctx)
	r.checks.Next(ctx)
	r.flights.Wait()

	check("after a reload", events)
}

func TestLandWithoutGoChecksKeepsWarmRun(t *testing.T) {
	t.Parallel()

	app := []string{"app-vet", "app-test", "app-lint"}

	t.Run("no app checks", func(t *testing.T) {
		t.Parallel()

		r, f, root := newRunner(t)
		put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\n")
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", "makefile")

		var ran []string

		r.checks.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
			if argv[0] == "make" {
				ran = append(ran, argv[len(argv)-1])
			}

			return 0, nil
		}

		id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
		noErr(t, err)

		f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
		f.answers["coder"] = func(string) (answer, func()) {
			return answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}},
				func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
		}

		ticks(t, r, 8)
		checkLanded(t, r, root, id)

		if !slices.Equal(ran, app) {
			t.Errorf("ran %q, want the warm run's app checks", ran)
		}
	})

	t.Run("empty lane behind main", func(t *testing.T) {
		t.Parallel()

		r, _, root := newRunner(t)
		id := takeLane(t, r)
		base := git(t, root, "rev-parse", "main")

		put(t, filepath.Join(root, "docs", "other.md"), "other\n")
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", "user commit")

		passed := tracker.Step{ID: 1, Step: tracker.StepChecks, Result: tracker.ResPassed, Base: base}
		passed.Output.Runs = []tracker.CheckRun{{Cmd: "make check-app", Result: tracker.ResPassed}}

		r.land.NoteGoHead(t.Context(), &flow.Input{Item: tracker.Item{ID: id}, Steps: []tracker.Step{passed}, Base: base})

		head, err := r.t.WarmGoHead(t.Context())
		noErr(t, err)

		if head != "" {
			t.Errorf("stored %q, want none", head)
		}
	})
}

// fullLintTarget is main's full lint, run with fullLintCmd's variable.
const (
	fullLintTarget = "app-lint-go"
	fullLintCmd    = "PATROL_LINT_ALL=1 " + fullLintTarget
)

// lintRunner is a runner whose main has the full lint's target; ran holds each command, the full lint's with its
// variable, and exit is what the full lint exits with.
func lintRunner(t *testing.T, exit int) (r *Runner, ran *[]string) {
	t.Helper()

	r, _, root := newRunner(t)
	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet app-test app-lint\napp-vet:\napp-test:\napp-lint:\napp-lint-go:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")

	var got []string

	r.checks.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		if argv[len(argv)-1] != fullLintTarget {
			got = append(got, argv[len(argv)-1])

			return 0, nil
		}

		got = append(got, strings.Join(argv[len(argv)-2:], " "))

		return exit, nil
	}

	return r, &got
}

// landProven commits path to main as a head a land proved, queues its warm run and moves the runner until idle.
func landProven(t *testing.T, r *Runner, path string) (head string) {
	t.Helper()

	root := r.paths.Root
	put(t, filepath.Join(root, path), "x\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", path)
	head = git(t, root, "rev-parse", "main")
	noErr(t, r.t.SetWarmGoHead(t.Context(), head))

	r.checks.QueueWarm(false)
	moveWarm(t, r)

	return head
}

// moveWarm moves main's runs twice: the warm run, then the full lint it kept waiting.
func moveWarm(t *testing.T, r *Runner) {
	t.Helper()

	for range 2 {
		r.checks.Next(t.Context())
		r.flights.Wait()
	}
}

func TestFullLintWaitsForChecksWaiter(t *testing.T) {
	t.Parallel()

	r, ran := lintRunner(t, 0)
	ctx := t.Context()
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}
	waits := func(on bool) {
		r.LimitWait, r.Waiting = map[int64]bool{7: on}, map[int64]string{7: tracker.StepChecks}
	}

	waits(true)
	landProven(t, r, "a.txt")

	if len(*ran) != 0 {
		t.Fatalf("ran %q with an issue waiting for checks", *ran)
	}

	waits(false)

	_, step := limitIssue(t, r, tracker.StepChecks)
	moveWarm(t, r)

	if len(*ran) != 0 {
		t.Fatalf("ran %q with the checks limit full", *ran)
	}

	_, err := r.t.EndStep(ctx, step, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)

	run := r.checks.Exec
	started := make(chan struct{})
	r.checks.Exec = func(cctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		close(started)
		<-cctx.Done()

		return 0, cctx.Err()
	}

	r.checks.Next(ctx)
	<-started

	if ok, qerr := r.Quiet(ctx); ok || qerr != nil {
		t.Errorf("quiet %v, %v during the full lint", ok, qerr)
	}

	waits(true)
	r.checks.Next(ctx)
	r.flights.Wait()

	head, at, err := r.t.WarmLint(ctx)
	noErr(t, err)

	if lines := mainLines(t, r); len(lines) != 0 || head != "" || at != 0 {
		t.Errorf("a cut run left events %q, mark %q at %d", lines, head, at)
	}

	r.checks.Exec = run

	waits(false)
	moveWarm(t, r)

	if !slices.Equal(*ran, []string{fullLintCmd}) {
		t.Errorf("ran %q, want the full lint once", *ran)
	}

	if lines := mainLines(t, r); len(lines) != 1 || !strings.Contains(lines[0], "checks passed") {
		t.Errorf("main events %q", lines)
	}
}

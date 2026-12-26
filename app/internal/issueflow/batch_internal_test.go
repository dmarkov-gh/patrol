package issueflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/proposal"
	"patrol/internal/queue"
	"patrol/internal/tracker"
)

// readyBatch files a queued lane per file while a standing issue holds the land ticket; release frees it.
func readyBatch(t *testing.T, r *Runner, files ...string) (ids []int64, release func()) {
	t.Helper()

	busy := takeLane(t, r)
	for _, f := range files {
		ids = append(ids, queuedLane(t, r, f))
	}

	standStill(r, busy)
	r.land.Hold(busy)
	ticks(t, r, 1)

	for _, id := range ids {
		wantChecks(t, r, id)
	}

	return ids, func() { r.land.Release(busy) }
}

// batchRuns are the land batch runs of the issue's checks steps, oldest first.
func batchRuns(t *testing.T, r *Runner, id int64) []tracker.BatchRun {
	t.Helper()

	var out []tracker.BatchRun

	steps := allSteps(t, r, id)
	for k := range steps {
		if steps[k].Step == tracker.StepChecks && steps[k].Output.Batch != nil {
			out = append(out, *steps[k].Output.Batch)
		}
	}

	return out
}

// changes records each mainChanged call's paths.
type changes struct {
	mu    sync.Mutex
	calls [][]string
}

func heardChanges(r *Runner) *changes {
	c := &changes{}
	stub(r).mainChanged = func(_ context.Context, _ int64, changed []string, _ bool) {
		c.mu.Lock()
		defer c.mu.Unlock()

		c.calls = append(c.calls, slices.Clone(changed))
	}

	return c
}

func (c *changes) all() [][]string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.calls)
}

func soloLands(r *Runner) { r.Levels().Steps[queue.StepLand] = queue.Step{Parallel: 1, Batch: 1} }

// wantOneBatch fails unless each issue ran checks once, in one batch of all of them on base, and is done; it returns the tip.
func wantOneBatch(t *testing.T, r *Runner, ids []int64, base string) string {
	t.Helper()

	var tip string

	for _, id := range ids {
		wantChecks(t, r, id, tracker.ResPassed)

		runs := batchRuns(t, r, id)
		if len(runs) != 1 || !slices.Equal(runs[0].Members, ids) || runs[0].Base != base {
			t.Fatalf("batch runs of #%d %+v, want one of %v on %s", id, runs, ids, base)
		}

		tip = runs[0].Tip

		if got := stateOf(t, r, id); got != tracker.StateDone {
			t.Fatalf("#%d %s, want done", id, got)
		}
	}

	return tip
}

// wantOwnCommits fails unless each issue landed as its own commit with its own subject, in order on base.
func wantOwnCommits(t *testing.T, r *Runner, root, base string, ids []int64) {
	t.Helper()

	if got := git(t, root, "rev-list", "--count", base+".."+mainBranch); got != strconv.Itoa(len(ids)) {
		t.Fatalf("main gained %s commits, want %d", got, len(ids))
	}

	parent := base

	for _, id := range ids {
		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		subject := git(t, root, "log", "-1", "--format=%s", i.SHA)
		if want := "Fix steward issue #" + strconv.FormatInt(id, 10); subject != want {
			t.Errorf("#%d landed as %s %q, want %q", id, i.SHA, subject, want)
		}

		if got := git(t, root, "rev-parse", i.SHA+"^"); got != parent {
			t.Errorf("#%d sits on %s, want %s", id, got, parent)
		}

		parent = git(t, root, "rev-parse", i.SHA)
	}
}

func TestBatchLandsThreeIssuesInOneChecksRun(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	heard := heardChanges(r)
	ids, release := readyBatch(t, r, "app/one.go", "app/two.go", "app/three.go")
	base := git(t, root, "rev-parse", mainBranch)

	release()
	ticks(t, r, 3)

	tip := wantOneBatch(t, r, ids, base)
	if head := git(t, root, "rev-parse", mainBranch); head != tip {
		t.Fatalf("main at %s, want the batch tip %s", head, tip)
	}

	if warm, err := r.t.WarmGoHead(t.Context()); err != nil || warm != tip {
		t.Fatalf("Go-proven head %q %v, want the batch tip %s", warm, err, tip)
	}

	wantOwnCommits(t, r, root, base, ids)

	union := []string{"app/one.go", "app/three.go", "app/two.go"}

	for _, id := range ids {
		if !slices.ContainsFunc(checksSteps(t, r, id), func(s tracker.Step) bool {
			return s.Output.Batch != nil && slices.Equal(s.Output.Changed, union)
		}) {
			t.Errorf("#%d: no batch checks step holds %q", id, union)
		}
	}

	calls := heard.all()
	if len(calls) != 1 || !slices.Equal(calls[0], union) {
		t.Fatalf("mainChanged heard %q, want once with every member's file", calls)
	}

	if exists(land.BatchDir(r.paths.Work)) {
		t.Error("the batch worktree stays after the land")
	}
}

func TestAnsweredLandsRideOneBatch(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	busy := takeLane(t, r)
	files := []string{"docs/one.md", "docs/two.md"}
	ids := make([]int64, 0, len(files))

	for _, file := range files {
		id := takeLane(t, r)
		commitLane(t, r, id, file)

		_, tree, err := r.state(t.Context(), id)
		noErr(t, err)

		// A removal the coder names is a tap reason that leaves the land batchable.
		removes := tracker.Output{Removed: []string{"the retry"}}
		endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, tree, &removes)
		endRound(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResClean, tree, &tracker.Output{})
		replayedClean(t, r, id)

		ids = append(ids, id)
	}

	standStill(r, busy)
	r.land.Hold(busy)
	ticks(t, r, 2)

	for _, id := range ids {
		wantChecks(t, r, id)

		asks := asksOf(t, r, id)
		if len(asks) != 1 {
			t.Fatalf("#%d asks %+v, want the land question before any checks", id, asks)
		}

		_, err := r.t.Answer(t.Context(), asks[0].ID, "Land", "")
		noErr(t, err)
	}

	ticks(t, r, 1)

	for _, id := range ids {
		wantChecks(t, r, id)
	}

	base := git(t, root, "rev-parse", mainBranch)

	r.land.Release(busy)
	ticks(t, r, 4)

	wantOneBatch(t, r, ids, base)

	for _, id := range ids {
		if asks := asksOf(t, r, id); len(asks) != 1 {
			t.Errorf("#%d asked %d times", id, len(asks))
		}
	}
}

func TestBatchFormsFromMainUpToTheKey(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ids, release := readyBatch(t, r, "docs/1.md", "docs/2.md", "docs/3.md", "docs/4.md", "docs/5.md")
	moveMain(t, root, "docs/other.md", "other\n")
	base := git(t, root, "rev-parse", mainBranch)

	release()
	ticks(t, r, 1)

	runs := batchRuns(t, r, ids[0])
	if len(runs) != 1 || !slices.Equal(runs[0].Members, ids[:4]) || runs[0].Base != base {
		t.Fatalf("batch runs %+v, want the first four of %v on main's %s", runs, ids, base)
	}

	if got := batchRuns(t, r, ids[4]); len(got) != 0 {
		t.Fatalf("the fifth rode in %+v past the key", got)
	}

	ticks(t, r, 4)

	if got := stateOf(t, r, ids[4]); got != tracker.StateDone {
		t.Fatalf("the fifth is %s, want it landed alone", got)
	}
}

func TestNoBatchOffOrForOne(t *testing.T) {
	t.Parallel()

	for name, files := range map[string][]string{"off": {"docs/one.md", "docs/two.md"}, "one ready": {"docs/one.md"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			if name == "off" {
				soloLands(r)
			}

			ids, release := readyBatch(t, r, files...)

			release()
			ticks(t, r, 6)

			for _, id := range ids {
				if runs := batchRuns(t, r, id); len(runs) != 0 || stateOf(t, r, id) != tracker.StateDone {
					t.Fatalf("#%d batch runs %+v, %s; want it landed alone", id, runs, stateOf(t, r, id))
				}
			}
		})
	}
}

func TestBatchSkipsAConflictingPick(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	moveMain(t, root, "docs/two.md", "main's two\n")

	wt := r.Worktree(ids[1])
	head, status := git(t, wt, "rev-parse", "HEAD"), git(t, wt, "status", "--porcelain")

	release()
	ticks(t, r, 1)

	if runs := batchRuns(t, r, ids[0]); len(runs) != 1 || !slices.Equal(runs[0].Members, []int64{ids[0], ids[2]}) {
		t.Fatalf("batch runs %+v, want #%d and #%d", runs, ids[0], ids[2])
	}

	if git(t, wt, "rev-parse", "HEAD") != head || git(t, wt, "status", "--porcelain") != status ||
		fileText(t, filepath.Join(wt, "docs", "two.md")) != "docs/two.md\n" {
		t.Fatal("the conflicting member's worktree changed")
	}

	r.toldMu.Lock()
	solo := r.land.Seam().Solo[ids[1]]
	r.toldMu.Unlock()

	if !solo || len(batchRuns(t, r, ids[1])) != 0 {
		t.Fatalf("#%d solo %t, batch runs %+v; want it out to land alone", ids[1], solo, batchRuns(t, r, ids[1]))
	}

	ticks(t, r, 4)

	if len(batchRuns(t, r, ids[1])) != 0 || !slices.Contains(launchedFor(f, ids[1]), "coder") {
		t.Fatalf("#%d batch runs %+v, launched %v; want its own conflict coder", ids[1], batchRuns(t, r, ids[1]),
			launchedFor(f, ids[1]))
	}
}

// tickPicking runs a tick and its flights, with act once in the pick's flight after its last pick. The tick ends before
// act, so it hangs if the pick holds r.mu.
func tickPicking(t *testing.T, r *Runner, act func()) {
	t.Helper()

	var (
		once  sync.Once
		acted atomic.Bool
	)

	ticked := make(chan struct{})

	r.land.SetFault(func(at string) error {
		if at == "picked" {
			once.Do(func() {
				<-ticked
				acted.Store(true)
				act()
			})
		}

		return nil
	})

	r.Tick(hostCtx(t, r))
	close(ticked)
	r.flights.Wait()

	if !acted.Load() {
		t.Fatal("nothing was picked")
	}
}

func TestBatchPickRunsOutsideTheLock(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := hostCtx(t, r)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	members, outsider := ids[:2], ids[2]
	base := git(t, root, "rev-parse", mainBranch)

	r.land.MarkSolo(outsider)

	release()
	tickPicking(t, r, func() {
		r.Tick(ctx)

		open, err := r.t.OpenSteps(ctx)
		if err != nil || slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Step == tracker.StepChecks }) {
			t.Errorf("open steps %+v (%v) during the pick, want no checks", open, err)
		}

		for _, id := range members {
			if !r.land.HoldsTicket(id) {
				t.Errorf("#%d is off the ticket during the pick", id)
			}

			if d, _, derr := r.t.Decision(ctx, id); derr != nil || d.Reason != reasonBatchPick {
				t.Errorf("#%d waits for %q (%v), want %q", id, d.Reason, derr, reasonBatchPick)
			}
		}

		if r.land.HoldsTicket(outsider) {
			t.Errorf("#%d took the ticket during the pick", outsider)
		}

		if m, merr := r.t.LandMarks(ctx); merr != nil || m.Ticket != 0 || m.Batch != nil {
			t.Errorf("stored marks %+v (%v) during the pick, want neither ticket nor batch", m, merr)
		}
	})

	wantOneBatch(t, r, members, base)
	ticks(t, r, 4)

	if got := stateOf(t, r, outsider); got != tracker.StateDone || len(batchRuns(t, r, outsider)) != 0 {
		t.Fatalf("#%d %s, want it landed alone after the batch", outsider, got)
	}
}

func TestPickedBatchDropped(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		act     func(t *testing.T, r *Runner, root string, id int64)
		delayed bool
	}{
		"member stopped": {delayed: true, act: func(t *testing.T, r *Runner, _ string, id int64) {
			t.Helper()

			if err := r.StopIssue(t.Context(), id, ""); err != nil {
				t.Error(err)
			}
		}},
		"new commit": {delayed: true, act: func(t *testing.T, r *Runner, _ string, id int64) {
			t.Helper()
			commitLane(t, r, id, "docs/more.md")
		}},
		"main moved": {delayed: true, act: func(t *testing.T, _ *Runner, root string, _ int64) {
			t.Helper()
			moveMain(t, root, "docs/other.md", "other\n")
		}},
		"update's hold": {act: func(_ *testing.T, r *Runner, _ string, _ int64) { r.Hold() }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")

			var (
				acted atomic.Bool
				head  string
			)

			// A read the refusal starts must not move its issue on before the asserts.
			still := stub(r).sketching
			stub(r).sketching = func(ctx context.Context, id int64) bool { return acted.Load() || still(ctx, id) }

			release()
			tickPicking(t, r, func() {
				acted.Store(true)
				c.act(t, r, root, ids[1])
				head = git(t, root, "rev-parse", mainBranch)
			})

			if got := git(t, root, "rev-parse", mainBranch); got != head {
				t.Errorf("main moved to %s", got)
			}

			if exists(land.BatchDir(r.paths.Work)) || r.land.Queued(0) || r.land.RunsChecks(ids[0]) {
				t.Errorf("batch worktree %t, ticket taken %t, checks place %t; want none", exists(land.BatchDir(r.paths.Work)),
					r.land.Queued(0), r.land.RunsChecks(ids[0]))
			}

			if got := r.land.BatchDelayed(); got != c.delayed {
				t.Errorf("next batch delayed %t, want %t", got, c.delayed)
			}

			for _, id := range ids {
				if len(batchRuns(t, r, id)) != 0 || r.inflight[id] || r.checksPrep[id] {
					t.Errorf("#%d batch runs %+v, inflight %t, checks prepared %t; want none", id, batchRuns(t, r, id),
						r.inflight[id], r.checksPrep[id])
				}
			}
		})
	}
}

// batchInput is the flow input and queued decision of a ready lane changing file.
func batchInput(t *testing.T, r *Runner, file string) (*flow.Input, flow.Decision) {
	t.Helper()

	id := queuedLane(t, r, file)

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	in, err := r.Input(hostCtx(t, r), &i)
	noErr(t, err)

	d := flow.Next(in)
	if !d.Queued {
		t.Fatalf("#%d next %+v, want queued checks", id, d)
	}

	return in, d
}

func TestBatchLeavesSoloIssuesOut(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		edit func(t *testing.T, r *Runner, in *flow.Input, d *flow.Decision)
		ride bool
	}{
		"normal": {ride: true, edit: func(*testing.T, *Runner, *flow.Input, *flow.Decision) {}},
		"next level": {ride: true, edit: func(_ *testing.T, _ *Runner, in *flow.Input, _ *flow.Decision) {
			in.Item.Level = "next"
		}},
		"breakage level": {edit: func(_ *testing.T, _ *Runner, in *flow.Input, _ *flow.Decision) { in.Item.Level = "breakage" }},
		"reload level": {edit: func(_ *testing.T, r *Runner, in *flow.Input, _ *flow.Decision) {
			r.Levels().Levels[2].Reload = true
			in.Item.Level = r.Levels().Levels[2].Name
		}},
		"decision reload": {edit: func(_ *testing.T, _ *Runner, _ *flow.Input, d *flow.Decision) { d.Reload = true }},
		"new migration": {edit: func(_ *testing.T, _ *Runner, in *flow.Input, _ *flow.Decision) {
			in.Changed = append(in.Changed, migrationsDir+"20261128000000_x.sql")
		}},
		"local edit": {edit: func(t *testing.T, r *Runner, in *flow.Input, _ *flow.Decision) {
			t.Helper()
			proposeLocal(t, r, in.Item.ID, "notes.md", "local\n")
		}},
		"config proposal": {edit: func(t *testing.T, r *Runner, in *flow.Input, _ *flow.Decision) {
			t.Helper()

			_, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: in.Item.ID, Author: "item:1:coder:1",
				Target: proposal.Lane, Root: r.Worktree(in.Item.ID), Path: "config.yml", Why: "key", Data: []byte("a: 1\n")})
			noErr(t, err)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			in, d := batchInput(t, r, "docs/one.md")
			c.edit(t, r, in, &d)

			if got := r.batchable(t.Context(), in, &d); got != c.ride {
				t.Fatalf("batchable %t, want %t", got, c.ride)
			}
		})
	}
}

func TestSoloMarkLastsToCodeOrClose(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	in, queued := batchInput(t, r, "docs/one.md")
	id := in.Item.ID

	want := func(ride bool, when string) {
		t.Helper()

		if got := r.batchable(t.Context(), in, &queued); got != ride {
			t.Fatalf("%s: batchable %t, want %t", when, got, ride)
		}
	}

	r.land.MarkSolo(id)

	for when, d := range map[string]flow.Decision{
		"empty move":    {},
		"leader move":   {Kind: flow.Leader},
		"user ask":      {Kind: flow.AskUser},
		"main-red hold": {Kind: flow.Hold, Reason: flow.ReasonMainRed},
		"review":        {Kind: flow.Launch, Step: tracker.StepReview},
		"queued checks": queued,
	} {
		r.markLandPath(id, in, &d)
		want(false, when)
	}

	r.pruneMainHeld([]tracker.Item{{ID: id, State: tracker.StateAsking}})
	want(false, "open out of work")

	r.markLandPath(id, in, &flow.Decision{Kind: flow.Launch, Step: tracker.StepCode})
	want(true, "code launch")

	r.land.MarkSolo(id)
	r.pruneMainHeld(nil)
	want(true, "closed")
}

func TestBatchMembersKeepClaimBreakageDelayAndDirtyLocal(t *testing.T) {
	t.Parallel()

	for name, edit := range map[string]func(t *testing.T, r *Runner, in *flow.Input){
		"claim": func(_ *testing.T, r *Runner, in *flow.Input) {
			r.land.SetClaimLocked(in.Item.ID+100, slices.Clone(in.Changed), true)
		},
		"breakage": func(_ *testing.T, r *Runner, _ *flow.Input) {
			r.breakLand, r.breakage = true, []int64{999}
		},
		"delay": func(_ *testing.T, r *Runner, in *flow.Input) { r.land.DelayLand(in.Item.ID) },
		"dirty local": func(t *testing.T, r *Runner, in *flow.Input) {
			t.Helper()
			proposeLocal(t, r, in.Item.ID, "notes.md", "local\n")
			r.dirtyTold[in.Item.ID] = "notes.md"
		},
		"stopped": func(_ *testing.T, _ *Runner, in *flow.Input) { in.Item.Run = tracker.RunStop },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			in, d := batchInput(t, r, "docs/one.md")
			edit(t, r, in)

			if r.batchable(t.Context(), in, &d) {
				t.Fatal("the issue rides a batch its single land would wait for")
			}
		})
	}
}

func TestFailedBatchLandsMembersAlone(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")

	var failed atomic.Bool

	r.checks.Exec = func(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
		if failed.CompareAndSwap(false, true) {
			return 1, nil
		}

		return passMake(ctx, "", argv, out)
	}

	release()
	ticks(t, r, 1)

	for _, id := range ids {
		if runs := batchRuns(t, r, id); len(runs) != 1 || stateOf(t, r, id) != tracker.StateWorking {
			t.Fatalf("#%d batch runs %+v, %s; want one failed batch run and no land", id, runs, stateOf(t, r, id))
		}
	}

	if !failed.Load() {
		t.Fatal("the batch checks never ran")
	}

	ticks(t, r, 12)

	// A failed batch of 3 splits into the first alone and the other two as a batch.
	for k, id := range ids {
		wantLandedAfter(t, r, f, id, map[bool]int{false: 2, true: 1}[k == 0])
	}
}

// wantLandedAfter checks item id failed its first checks, passed the last, ran no coder in wantRuns batch runs and landed.
func wantLandedAfter(t *testing.T, r *Runner, f *fakeSessions, id int64, wantRuns int) {
	t.Helper()

	wantChecks(t, r, id, tracker.ResFailed, tracker.ResPassed)

	if slices.Contains(launchedFor(f, id), "coder") || len(batchRuns(t, r, id)) != wantRuns {
		t.Errorf("#%d launched %v, batch runs %+v; want no coder and %d batch runs", id, launchedFor(f, id),
			batchRuns(t, r, id), wantRuns)
	}

	if got := stateOf(t, r, id); got != tracker.StateDone {
		t.Errorf("#%d %s, want landed", id, got)
	}
}

// failingBatch fails the first make command with go test output of TestPins saying msg; its rerun on the branch exits
// rerun, one on main passes.
func failingBatch(r *Runner, msg string, rerun int) {
	text := "--- FAIL: TestPins (0.01s)\n    pins_test.go:44: " + msg + "\nFAIL\tpatrol/internal/featurelist\t0.4s\n"

	var failed atomic.Bool

	r.checks.Exec = func(ctx context.Context, wt string, argv []string, out io.Writer) (int, error) {
		switch {
		case argv[0] == "go" && strings.Contains(argv[2], filepath.Join("issues", "main")):
			return 0, nil
		case argv[0] == "go":
			if rerun != 0 {
				fmt.Fprint(out, text)
			}

			return rerun, nil
		case argv[0] == "make" && failed.CompareAndSwap(false, true):
			fmt.Fprint(out, text)

			return 2, nil
		}

		return passMake(ctx, wt, argv, out)
	}
}

// blamedBatch is a failed batch of three ready lanes one tick after the release, its test's message msg; before runs
// ahead of the release.
func blamedBatch(t *testing.T, msg string, rerun int, before ...func(*Runner)) (r *Runner, f *fakeSessions, ids []int64) {
	t.Helper()

	r, f, _ = newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	ids, release := readyBatch(t, r, "app/one.go", "app/internal/tracker/two.go", "app/three.go")
	failingBatch(r, msg, rerun)

	for _, b := range before {
		b(r)
	}

	release()
	ticks(t, r, 1)

	return r, f, ids
}

const namesTwo = "internal/tracker/two.go: pins 1, baseline 0"

func TestBatchBlamesTheMemberATestNames(t *testing.T) {
	t.Parallel()

	r, f, ids := blamedBatch(t, namesTwo, 1)
	named, others := ids[1], []int64{ids[0], ids[2]}

	wantChecks(t, r, named, tracker.ResFailed)

	own := checksSteps(t, r, named)[0]
	if own.Output.Batch != nil {
		t.Fatalf("the blamed step names the batch run %+v, want its own checks", own.Output.Batch)
	}

	for _, text := range []string{own.Output.Report, own.Output.Log} {
		mustContain(t, "blamed step", text, flow.IDList(ids), "TestPins", namesTwo)
	}

	for _, id := range others {
		wantChecks(t, r, id, tracker.ResLost)
		mustContain(t, "other's report", checksSteps(t, r, id)[0].Output.Report, "TestPins", fmt.Sprintf("#%d", named))
	}

	r.toldMu.Lock()
	solo, size := len(r.land.Seam().Solo), r.land.Size()
	r.toldMu.Unlock()

	if group := r.land.SplitGroup(); group != nil || solo != 0 || size != r.lvl().LandBatch() || r.land.BatchDelayed() {
		t.Fatalf("split %v, %d solo, size %d, delayed %t; want the batch queue as before", group, solo, size, r.land.BatchDelayed())
	}

	ticks(t, r, 4)

	for _, id := range others {
		runs := batchRuns(t, r, id)
		if len(runs) != 2 || !slices.Equal(runs[1].Members, others) {
			t.Fatalf("#%d batch runs %+v, want a second of %v", id, runs, others)
		}

		wantChecks(t, r, id, tracker.ResLost, tracker.ResPassed)

		if got := stateOf(t, r, id); got != tracker.StateDone || slices.Contains(launchedFor(f, id), "coder") {
			t.Errorf("#%d %s, launched %v; want it landed with no coder", id, got, launchedFor(f, id))
		}
	}

	if !slices.Contains(launchedFor(f, named), "coder") || len(batchRuns(t, r, named)) != 0 {
		t.Errorf("#%d launched %v, batch runs %+v; want its code step", named, launchedFor(f, named), batchRuns(t, r, named))
	}
}

func TestBatchUnblamedFailureSplits(t *testing.T) {
	t.Parallel()

	t.Run("nobody's", func(t *testing.T) {
		t.Parallel()

		r, _, ids := blamedBatch(t, "two.go: boom", 1)

		for _, id := range ids {
			wantChecks(t, r, id, tracker.ResFailed)

			if len(batchRuns(t, r, id)) != 1 {
				t.Errorf("#%d: the failed step names no batch run", id)
			}
		}

		r.toldMu.Lock()
		solo := r.land.Seam().Solo[ids[0]]
		r.toldMu.Unlock()

		if group := r.land.SplitGroup(); !solo || !slices.Equal(group, ids[1:]) {
			t.Errorf("#%d solo %t, split %v; want it alone and %v", ids[0], solo, group, ids[1:])
		}
	})

	for name, c := range map[string]struct {
		state tracker.State
		want  string
	}{
		"an open flaky issue":  {tracker.StateWaiting, tracker.ResFailed},
		"a closed flaky issue": {tracker.StateWontfix, tracker.ResLost},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, ids := blamedBatch(t, namesTwo, 1, func(r *Runner) {
				id, err := r.t.File(t.Context(), &tracker.NewItem{
					Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "flaky", Flaky: []string{"TestPins"},
				})
				noErr(t, err)

				why := tracker.Waiting{}
				if c.state == tracker.StateWaiting {
					why.Reason = tracker.WaitUserAction
				}

				noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, c.state, why))
			})

			// An unblamed batch fails every member; a blamed one loses the others' runs.
			wantChecks(t, r, ids[0], c.want)
			wantChecks(t, r, ids[1], tracker.ResFailed)
		})
	}

	t.Run("a rerun clears", func(t *testing.T) {
		t.Parallel()

		r, _, ids := blamedBatch(t, namesTwo, 0)

		for _, id := range ids {
			wantChecks(t, r, id, tracker.ResPassed)
		}
	})
}

func TestFailedBatchLeavesEveryMemberAReason(t *testing.T) {
	t.Parallel()

	for name, msg := range map[string]string{"blamed": namesTwo, "nobody blamed": "boom"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, ids := blamedBatch(t, msg, 1)
			ticks(t, r, 1)

			open, err := r.t.OpenSteps(t.Context())
			noErr(t, err)

			for _, id := range ids {
				d, _, derr := r.t.Decision(t.Context(), id)
				noErr(t, derr)

				// A checks run after the batch's is a next step that already ended within the tick.
				moved := len(checkResults(t, r, id)) > 1
				if !moved && d.Reason == "" && !slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Item == id }) {
					t.Errorf("#%d has no open step and no reason: %+v, checks %q", id, d, checkResults(t, r, id))
				}
			}
		})
	}
}

// A failed batch of 4 is checked again as two batches of 2, and each lands.
func TestFailedBatchOfFourBisects(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md", "docs/four.md")

	var failed atomic.Bool

	r.checks.Exec = func(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
		if failed.CompareAndSwap(false, true) {
			return 1, nil
		}

		return passMake(ctx, "", argv, out)
	}

	release()
	ticks(t, r, 14)

	for k, id := range ids {
		runs := batchRuns(t, r, id)
		if len(runs) != 2 || len(runs[0].Members) != 4 || len(runs[1].Members) != 2 {
			t.Fatalf("#%d batch runs %+v; want the failed four, then a pair", id, runs)
		}

		half := ids[:2]
		if k >= 2 {
			half = ids[2:]
		}

		if !slices.Equal(runs[1].Members, half) {
			t.Errorf("#%d second run %v, want its half %v", id, runs[1].Members, half)
		}

		wantChecks(t, r, id, tracker.ResFailed, tracker.ResPassed)

		if got := stateOf(t, r, id); got != tracker.StateDone {
			t.Errorf("#%d %s, want landed", id, got)
		}
	}
}

func TestBatchSizeHalvesAndGrows(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	size := func() int {
		r.toldMu.Lock()
		defer r.toldMu.Unlock()

		return r.land.Size()
	}

	r.mu.Lock()
	r.land.Restore(ctx)
	r.mu.Unlock()

	for _, step := range []struct {
		result string
		want   int
	}{
		{"", 4}, {tracker.ResFailed, 2}, {tracker.ResFailed, 2}, {tracker.ResBlocked, 2}, {tracker.ResLost, 2},
		{tracker.ResPassed, 3}, {tracker.ResPassed, 4}, {tracker.ResPassed, 4}, {tracker.ResFailed, 2},
	} {
		if step.result != "" {
			r.land.Resize(step.result)
		}

		if got := size(); got != step.want {
			t.Fatalf("after %q size %d, want %d", step.result, got, step.want)
		}
	}

	r.mu.Lock()
	r.land.Store(ctx)
	*r.land.Seam().Size, *r.land.Seam().Restored = 0, false
	r.land.Restore(ctx)
	r.mu.Unlock()

	if got := size(); got != 2 {
		t.Fatalf("size %d after a reload, want the stored 2", got)
	}
}

// pickedBatch picks a batch of ready lanes changing files, outside the tick.
func pickedBatch(t *testing.T, r *Runner, files ...string) *land.Batch {
	t.Helper()

	cands := make([]land.Member, 0, len(files))

	for _, f := range files {
		in, d := batchInput(t, r, f)
		cands = append(cands, land.NewMember(in, &d))
	}

	b, err := r.land.Pick(t.Context(), cands, 4)
	noErr(t, err)

	if b == nil || len(b.IDs()) != len(files) {
		t.Fatalf("batch %+v, want every lane picked", b)
	}

	return b
}

var errNamed = errors.New("a name")

func TestBatchLandRefusals(t *testing.T) {
	t.Parallel()

	for name, edit := range map[string]func(t *testing.T, r *Runner, root string, b *land.Batch){
		"lane changed": func(t *testing.T, r *Runner, _ string, b *land.Batch) {
			t.Helper()
			put(t, filepath.Join(r.Worktree(b.IDs()[1]), "docs", "more.md"), "more\n")
		},
		"member stopped": func(t *testing.T, r *Runner, _ string, b *land.Batch) {
			t.Helper()
			noErr(t, r.t.SetRun(t.Context(), b.IDs()[0], tracker.AuthorUser, tracker.RunStop))
		},
		"main moved": func(t *testing.T, _ *Runner, root string, _ *land.Batch) {
			t.Helper()
			moveMain(t, root, "docs/other.md", "other\n")
		},
		"names check": func(_ *testing.T, r *Runner, _ string, b *land.Batch) {
			bad := b.Picks()[1]
			stub(r).landNames = func(_ context.Context, mode, arg string) error {
				if mode == namesCommit && arg == bad {
					return errNamed
				}

				return nil
			}
		},
		"member left": func(_ *testing.T, r *Runner, _ string, b *land.Batch) {
			r.toldMu.Lock()
			*r.land.Seam().Held = b
			r.toldMu.Unlock()
			r.land.Release(b.IDs()[1])
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			b := pickedBatch(t, r, "docs/one.md", "docs/two.md")
			edit(t, r, root, b)
			head := git(t, root, "rev-parse", mainBranch)

			err := r.land.LandBatch(t.Context(), b, &tracker.End{Result: tracker.ResPassed})
			if !errors.Is(err, land.ErrBatchRefused) {
				t.Fatalf("land %v, want it refused", err)
			}

			if got := git(t, root, "rev-parse", mainBranch); got != head {
				t.Fatalf("main moved to %s", got)
			}

			for k := range b.IDs() {
				if i, gerr := r.t.Get(t.Context(), b.IDs()[k]); gerr != nil || i.State == tracker.StateLanded ||
					i.SHA != "" {
					t.Fatalf("#%d %s %q (%v), want it not landed", i.ID, i.State, i.SHA, gerr)
				}
			}
		})
	}
}

// storeHeldBatch stores b as the batch holding the ticket, forwarded as said, and checks the store reads it back.
func storeHeldBatch(t *testing.T, r *Runner, b *land.Batch, forwarded bool) {
	t.Helper()

	ctx := t.Context()

	r.mu.Lock()
	r.land.Restore(ctx)
	r.toldMu.Lock()
	r.land.HoldBatchLocked(b, forwarded)
	r.toldMu.Unlock()
	r.land.Store(ctx)
	r.mu.Unlock()

	m, err := r.t.LandMarks(ctx)
	noErr(t, err)

	if m.Batch == nil || len(m.Batch.Members) != len(b.IDs()) || m.Ticket != b.First() || m.Batch.Forwarded != forwarded {
		t.Fatalf("stored marks %+v, want the batch with the ticket", m)
	}
}

// reloadLand forgets the runner's land marks and restores them from the store, as a new runner's first tick does.
func reloadLand(t *testing.T, r *Runner) {
	t.Helper()

	r.mu.Lock()
	defer r.mu.Unlock()

	r.toldMu.Lock()
	*r.land.Seam().Held, *r.land.Seam().Ticket, *r.land.Seam().Restored = nil, 0, false
	r.toldMu.Unlock()
	r.land.Restore(t.Context())
}

func TestBatchRestoredAfterReload(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]tracker.State{"forwarded": tracker.StateDone, "not forwarded": tracker.StateWorking} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			b := pickedBatch(t, r, "docs/one.md", "docs/two.md")
			forwarded := want == tracker.StateDone
			storeHeldBatch(t, r, b, forwarded)

			if forwarded {
				git(t, root, "merge", "--quiet", "--ff-only", b.Tip())
			}

			reloadLand(t, r)

			for _, id := range b.IDs() {
				if got := stateOf(t, r, id); got != want {
					t.Fatalf("#%d %s after the reload, want %s", id, got, want)
				}
			}

			if r.land.HoldsTicket(b.First()) || exists(land.BatchDir(r.paths.Work)) {
				t.Fatal("the restored batch keeps the ticket or its worktree")
			}

			if m, err := r.t.LandMarks(t.Context()); err != nil || m.Batch != nil || m.Ticket != 0 {
				t.Fatalf("stored marks %+v (%v), want no batch left", m, err)
			}
		})
	}
}

// heardTold records the messages to the leaders.
func heardTold(r *Runner) func() []string {
	var (
		mu   sync.Mutex
		told []string
	)

	stub(r).tell = func(_ context.Context, _, text string, _ bus.Topic) {
		mu.Lock()
		defer mu.Unlock()

		told = append(told, text)
	}

	return func() []string {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(told)
	}
}

// containing is the texts that hold part.
func containing(texts []string, part string) []string {
	return slices.DeleteFunc(slices.Clone(texts), func(s string) bool { return !strings.Contains(s, part) })
}

// loseMember makes the member one that cannot be recorded as landed.
func loseMember(t *testing.T, r *Runner, id int64, how string) {
	t.Helper()

	ctx := t.Context()

	if how == "merged" {
		into := takeLane(t, r)
		standStill(r, into)
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
		noErr(t, r.t.Merge(ctx, id, into, tracker.RoleSteward))

		return
	}

	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	if how == "deleted" {
		noErr(t, r.t.Delete(ctx, r.paths.Work, id))
	}
}

// wantReportedLost fails unless the leader heard of the lost commit once with why, and a deleted row left no feed write.
func wantReportedLost(t *testing.T, r *Runner, told []string, id int64, pick, why string) {
	t.Helper()

	sha := git(t, r.paths.Root, "rev-parse", "--short", pick)
	if got := containing(told, "commit "+sha); len(got) != 1 || !strings.Contains(got[0], why) {
		t.Fatalf("told of %s %q, want once with %q; all %q", sha, got, why, told)
	}

	pending, err := r.t.Unsent(t.Context(), tracker.UnsentProblem)
	noErr(t, err)

	if slices.ContainsFunc(pending, func(u tracker.Unsent) bool { return u.Item == id }) {
		t.Fatalf("pending feed writes %+v for the lost #%d", pending, id)
	}
}

// wantOthersRecorded fails unless every member but the lost ones is done as its own pick and the batch is freed.
func wantOthersRecorded(t *testing.T, r *Runner, b *land.Batch, lost []int) {
	t.Helper()

	for k, id := range b.IDs() {
		if r.land.HoldsTicket(id) || r.inflight[id] {
			t.Fatalf("#%d keeps the ticket %t or its inflight mark %t", id, r.land.HoldsTicket(id), r.inflight[id])
		}

		if slices.Contains(lost, k) {
			continue
		}

		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		if i.State != tracker.StateDone || git(t, r.paths.Root, "rev-parse", i.SHA) != b.Picks()[k] {
			t.Fatalf("#%d %s as %s, want done as its own %s", id, i.State, i.SHA, b.Picks()[k])
		}
	}

	if m, err := r.t.LandMarks(t.Context()); err != nil || m.Batch != nil || m.Ticket != 0 {
		t.Fatalf("stored marks %+v (%v), want no batch left", m, err)
	}
}

func TestForwardedBatchRecordsAroundLostMember(t *testing.T) {
	t.Parallel()

	const deleted = "its issue was deleted"

	for name, c := range map[string]struct {
		how, why string
		lost     []int
		restored bool // lost before a restore, else while the runner holds the batch
	}{
		"merged":                       {how: "merged", why: "it is merged into #", lost: []int{1}},
		"wontfix":                      {how: "wontfix", why: "it is wontfix without this commit", lost: []int{1}},
		"deleted while held":           {how: "deleted", why: deleted, lost: []int{1}},
		"deleted before a restore":     {how: "deleted", why: deleted, lost: []int{1}, restored: true},
		"first deleted before restore": {how: "deleted", why: deleted, lost: []int{0}, restored: true},
		"all deleted before a restore": {how: "deleted", why: deleted, lost: []int{0, 1}, restored: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			told := heardTold(r)
			heard := heardChanges(r)
			b := pickedBatch(t, r, "docs/one.md", "docs/two.md")
			ids := b.IDs()
			storeHeldBatch(t, r, b, true)
			git(t, root, "merge", "--quiet", "--ff-only", b.Tip())

			if !c.restored {
				faultAt(r, "landed", 1)
				reloadLand(t, r)
				wantHeldForwarded(t, r, ids)
			}

			for _, k := range c.lost {
				loseMember(t, r, ids[k], c.how)
			}

			if c.restored {
				reloadLand(t, r)
			} else {
				expireRetry(r)
				r.mu.Lock()
				r.land.RetryBatch(t.Context())
				r.mu.Unlock()
			}

			wantOthersRecorded(t, r, b, c.lost)

			for _, k := range c.lost {
				wantReportedLost(t, r, told(), ids[k], b.Picks()[k], c.why)
			}

			reloadLand(t, r)

			for _, k := range c.lost {
				wantReportedLost(t, r, told(), ids[k], b.Picks()[k], c.why)
			}

			// A batch with no member left has no changed files to announce.
			want := 1
			if len(c.lost) == len(ids) {
				want = 0
			}

			if calls := heard.all(); len(calls) != want {
				t.Fatalf("mainChanged heard %q, want %d calls", calls, want)
			}
		})
	}
}

func TestForwardedBatchHandsOverRepeatedFailure(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	told := heardTold(r)
	b := pickedBatch(t, r, "docs/one.md", "docs/two.md")
	ids := b.IDs()
	storeHeldBatch(t, r, b, true)
	git(t, root, "merge", "--quiet", "--ff-only", b.Tip())
	faultAt(r, "landed", 100)

	needsYou := func(after string, want int) {
		t.Helper()

		feed := make([]string, 0, want)
		for _, id := range ids {
			feed = append(feed, containing(feedProblems(t, r, id), "keep failing")...)
		}

		if msgs := containing(told(), "keep failing"); len(feed) != want || len(msgs) != want {
			t.Fatalf("after %s: needs you %q, told %q; want %d of each", after, feed, msgs, want)
		}
	}

	retry := func() {
		expireRetry(r)
		r.mu.Lock()
		defer r.mu.Unlock()

		r.land.RetryBatch(t.Context())
	}

	reloadLand(t, r)
	needsYou("the first failure", 0)
	retry()
	needsYou("the second", 1)
	retry()
	needsYou("the third", 1)
	reloadLand(t, r)
	retry()
	needsYou("a reload", 1)
	wantHeldForwarded(t, r, ids)
}

func TestRefusedBatchDelaysNext(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	r.tun.LandRetryFirst = time.Hour
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")
	duringBatch(r, func() { moveMain(t, root, "docs/other.md", "other\n") })

	release()
	ticks(t, r, 1)

	if !r.land.BatchDelayed() {
		t.Fatal("a refused batch did not delay the next one")
	}

	ticks(t, r, 4)

	if got := stateOf(t, r, ids[0]); got != tracker.StateDone || len(batchRuns(t, r, ids[0])) != 1 {
		t.Fatalf("#%d %s, batch runs %+v; want the queue head landed alone", ids[0], got, batchRuns(t, r, ids[0]))
	}
}

func TestBatchBuildErrorFreesTheQueue(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	r.tun.LandRetryFirst = time.Hour
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")

	// A batch branch checked out elsewhere cannot be dropped, so no batch is cut.
	git(t, root, "branch", land.BatchBranch)
	git(t, root, "worktree", "add", "--quiet", filepath.Join(t.TempDir(), "held"), land.BatchBranch)

	release()
	ticks(t, r, 4)

	if !r.land.BatchDelayed() {
		t.Fatal("a failed batch did not delay the next one")
	}

	if stateOf(t, r, ids[0]) != tracker.StateDone || len(batchRuns(t, r, ids[0])) != 0 {
		t.Fatalf("#%d %s, want the queue head landed alone", ids[0], stateOf(t, r, ids[0]))
	}
}

func TestNoBatchOnFullChecksLimit(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")

	steps := make([]int64, r.lvl().StepLimit(tracker.StepChecks))
	for k := range steps {
		_, steps[k] = limitIssue(t, r, tracker.StepChecks)
	}

	release()
	ticks(t, r, 2)

	r.toldMu.Lock()
	ticket, batch := *r.land.Seam().Ticket, *r.land.Seam().Held
	r.toldMu.Unlock()

	if _, waits := r.LimitHolds(); ticket != 0 || batch != nil || !slices.Contains(waits, ids[0]) {
		t.Fatalf("ticket #%d, batch %v, limit waits %v; want #%d waiting for the full checks limit", ticket, batch, waits, ids[0])
	}

	for _, id := range ids {
		wantChecks(t, r, id)
	}

	_, err := r.t.EndStep(ctx, steps[0], &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)
	ticks(t, r, 2)

	if runs := batchRuns(t, r, ids[0]); len(runs) != 1 || !slices.Equal(runs[0].Members, ids) {
		t.Fatalf("batch runs of #%d %+v, want one of %v once a checks place freed", ids[0], runs, ids)
	}
}

func TestBatchTakesTheLandLaneOnce(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")

	hold, held := make(chan struct{}), make(chan struct{})

	var once sync.Once

	r.checks.Exec = func(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
		once.Do(func() { close(held) })
		<-hold

		return passMake(ctx, "", argv, out)
	}

	release()
	r.Tick(hostCtx(t, r))

	select {
	case <-held:
	case <-ctx.Done():
		t.Fatal("the batch checks never started")
	}

	if !r.land.RunsChecks(ids[0]) {
		t.Error("the batch run is not on the land lane")
	}

	for _, id := range ids[1:] {
		if !r.land.Rider(id) || !r.land.HoldsTicket(id) {
			t.Errorf("#%d rider %t, ticket %t; want it riding on the batch's ticket", id, r.land.Rider(id), r.land.HoldsTicket(id))
		}
	}

	holders, _ := holdersNow(t, r)
	if slices.ContainsFunc(ids, func(id int64) bool { return slices.Contains(holders, id) }) {
		t.Errorf("slot holders %v hold a member of %v", holders, ids)
	}

	if hh, want := checksHolds(r.limitHolders(ctx)), []LimitHold{{ids[0], tracker.StepChecks}}; !slices.Equal(hh, want) {
		t.Errorf("checks holders %+v, want the batch once as %+v", hh, want)
	}

	i, err := r.t.Get(ctx, ids[1])
	noErr(t, err)

	r.Tick(ctx)

	r.mu.Lock()
	why := r.idleReason(ctx, &i)
	r.mu.Unlock()

	mustContain(t, "member's wait", why, "the land waits for the batch run of #")

	close(hold)
	r.flights.Wait()

	if !strings.Contains(git(t, r.paths.Root, "log", "-1", "--format=%s", mainBranch), "Fix steward issue") {
		t.Error("the batch did not land")
	}
}

// A half of a failed batch whose members left work is dropped, and one with no candidate does not hold the others.
func TestSplitWithoutMembersDoesNotStickTheBatches(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})

	r.toldMu.Lock()
	*r.land.Seam().Split = [][]int64{{901, 902}, {903, 904, 905}}
	r.toldMu.Unlock()

	r.pruneMainHeld([]tracker.Item{{ID: 903, State: tracker.StateWorking}, {ID: 904, State: tracker.StateWorking}})

	r.toldMu.Lock()
	got := slices.Clone(*r.land.Seam().Split)
	r.toldMu.Unlock()

	if len(got) != 1 || !slices.Equal(got[0], []int64{903, 904}) {
		t.Fatalf("halves %v, want only [903 904]", got)
	}

	r.toldMu.Lock()
	*r.land.Seam().Split = [][]int64{{901, 902}}
	r.toldMu.Unlock()

	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")

	release()
	ticks(t, r, 6)

	for _, id := range ids {
		if runs := batchRuns(t, r, id); len(runs) != 1 || len(runs[0].Members) != 2 {
			t.Errorf("#%d batch runs %+v, want one batch of both", id, runs)
		}
	}

	if len(r.land.SplitGroup()) != 0 {
		t.Errorf("the half with no candidates stays: %v", r.land.SplitGroup())
	}
}

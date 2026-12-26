package partflow

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/devkube"
	"patrol/internal/flowtest"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

func TestRepoCheckoutCreate(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	origin := partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.f.Dir(&i)

	if r.f.Cwd(&i) != wt || flowtest.Git(t, wt, "branch", "--show-current") != "T-1-api" {
		t.Fatalf("cwd %s, worktree %s", r.f.Cwd(&i), wt)
	}

	if _, tree, err := r.f.State(ctx, &i); err != nil || tree != tracker.TreeEmpty {
		t.Fatalf("fresh worktree state %q %v", tree, err)
	}

	moveOrigin(t, r, origin)
	checkPartState(t, r, &i, gitWorktrees{repos: r.Paths.Repos}.Worktree(partRepo, "T-1-api"))

	settings, err := r.f.Settings("coder", i.ID)
	if err != nil || settings != filepath.Join(r.Root, "bin", "worker-settings-coder.json") {
		t.Fatalf("settings %q %v", settings, err)
	}
}

// moveOrigin pushes a commit to origin's main and fetches it into the repo's clone.
func moveOrigin(t *testing.T, r *rig, origin string) {
	t.Helper()

	seed := t.TempDir()
	flowtest.Git(t, seed, "clone", "-q", origin, ".")
	put(t, filepath.Join(seed, "main.txt"), "main moved\n")
	flowtest.Git(t, seed, "add", "-A")
	flowtest.Git(t, seed, "commit", "-q", "-m", "move")
	flowtest.Git(t, seed, "push", "-q", "origin", "main")
	flowtest.Git(t, filepath.Join(r.Paths.Repos, partRepo), "fetch", "-q", "origin")
}

// checkPartState commits a file and leaves one untracked: the state names both against the merge-base, not main's move.
func checkPartState(t *testing.T, r *rig, i *tracker.Item, wt string) {
	t.Helper()

	ctx := t.Context()

	put(t, filepath.Join(wt, "api.txt"), "api\n")
	flowtest.Git(t, wt, "add", "api.txt")
	flowtest.Git(t, wt, "commit", "-q", "-m", "Add api")
	put(t, filepath.Join(wt, "new.txt"), "untracked\n")

	changed, tree, err := r.f.State(ctx, i)
	if err != nil || !slices.Equal(changed, []string{"api.txt", "new.txt"}) || tree == "" || tree == tracker.TreeEmpty {
		t.Fatalf("state %v %q %v, want the branch's files against its merge-base", changed, tree, err)
	}

	put(t, filepath.Join(wt, "new.txt"), "edited\n")

	if _, again, _ := r.f.State(ctx, i); again == tree {
		t.Error("an edit of an untracked file kept the tree")
	}
}

func TestRepoCheckoutLeftoverDropsDrafts(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)

	i := takePart(t, r)
	drafts := tracker.PartDrafts(r.Paths.Work, i.Task, i.ID)

	noErr(t, os.MkdirAll(drafts, 0o750))
	noErr(t, os.WriteFile(filepath.Join(drafts, "a.md"), []byte("x"), 0o600))

	_, err := r.f.Leftover(&i)
	noErr(t, err)

	if _, err := os.Stat(drafts); !os.IsNotExist(err) {
		t.Errorf("drafts dir after leftover: %v", err)
	}
}

func TestInputUnmergedPartMissingWorktree(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)

	i := takePart(t, r)
	noErr(t, os.RemoveAll(r.f.Dir(&i)))

	if _, err := r.Input(r.HostCtx(t), &i); err == nil {
		t.Error("input of an unmerged part without its worktree read no error")
	}
}

func TestInputReadsPartTree(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)

	i := takePart(t, r)

	in, err := r.Input(r.HostCtx(t), &i)
	if err != nil {
		t.Fatalf("input of a part with its worktree: %v", err)
	}

	if in.Tree == "" {
		t.Error("input of a part with its worktree read no tree")
	}
}

func TestHoldSkipsAutostart(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	f.Live = true
	r.St.OnAlive = func(*session.Session) bool { return true }
	r.E.Running().Slots[tracker.KindPart] = 2

	held := true
	r.St.OnHeld = func(_ context.Context, task string) bool { return held && task == "T-1" }

	x := filePart(t, r, "x", tracker.SizeS)

	r.Ticks(t, 2)

	if got, err := r.T.Get(t.Context(), x.ID); err != nil || got.State != tracker.StateNew {
		t.Fatalf("a held task's part was taken: %s %v", got.State, err)
	}

	held = false

	r.Ticks(t, 1)

	if got, err := r.T.Get(t.Context(), x.ID); err != nil || got.State != tracker.StateWorking {
		t.Fatalf("an unheld task's part: %s %v, want working", got.State, err)
	}
}

func TestStoppedTaskStartsNoStep(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	f.Answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})
	r.E.Running().Slots[tracker.KindPart] = 2

	stopped := true
	r.St.OnTaskRun = func(_ context.Context, task string) tracker.Run {
		if stopped && task == "T-1" {
			return tracker.RunStop
		}

		return tracker.RunAuto
	}

	i := filePart(t, r, "x", tracker.SizeS)
	r.Ticks(t, 3)

	if got, err := r.T.Get(t.Context(), i.ID); err != nil || got.State != tracker.StateNew || len(f.Ran) != 0 {
		t.Fatalf("a stopped task's part: %s %v, ran %v", got.State, err, f.Ran)
	}

	r.Take(t, &i)
	r.Ticks(t, 3)

	if len(f.Ran) != 0 {
		t.Fatalf("a stopped task's taken part ran %v", f.Ran)
	}

	stopped = false

	r.Ticks(t, 2)

	if !slices.Contains(f.Ran, tracker.RoleCoder) {
		t.Fatalf("a resumed task's part did not run: %v", f.Ran)
	}
}

func TestPartReviewedRefGoesWithTheWorktree(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.f.Dir(&i)

	for _, discard := range []bool{true, false} {
		put(t, filepath.Join(wt, "api.txt"), "api\n")
		noErr(t, r.E.MarkReviewed(ctx, &i, 5))
		noErr(t, r.f.Remove(ctx, &i))

		if !r.E.ReviewedBy(ctx, &i, 5) {
			t.Fatal("a worktree kept for its edits lost the reviewed ref")
		}

		if discard {
			noErr(t, r.f.Discard(ctx, &i))
		} else {
			noErr(t, os.Remove(filepath.Join(wt, "api.txt")))
			noErr(t, r.f.Remove(ctx, &i))
		}

		if _, err := os.Stat(wt); !os.IsNotExist(err) {
			t.Fatalf("the worktree stayed: %v", err)
		}

		noErr(t, r.f.Create(ctx, &i))

		if r.E.ReviewedBy(ctx, &i, 5) {
			t.Fatalf("discard %v: a recreated worktree has the reviewed ref", discard)
		}
	}
}

func newestStepOf(t *testing.T, r *rig, id int64) tracker.Step {
	t.Helper()

	steps, err := r.T.Steps(t.Context(), id, 0)
	noErr(t, err)

	if len(steps) == 0 {
		t.Fatalf("#%d has no step", id)
	}

	return steps[len(steps)-1]
}

// A worktree whose Makefile lacks the devkube targets gets a skipped step that says why.
func TestDevkubeClaimSkips(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	ctx := t.Context()

	bare := devkubeBare(t, r, "bare")

	held, err := r.claim(ctx, &bare)
	if err != nil || !held {
		t.Fatalf("a worktree without the targets: held %v, %v; want held", held, err)
	}

	if st := newestStepOf(t, r, bare.ID); st.Step != tracker.StepTest || st.Result != tracker.ResSkipped ||
		!strings.Contains(st.Output.Report, "devkube-up") {
		t.Fatalf("skipped step %+v, want a skip naming the missing targets", st)
	}

	if got, _ := r.T.Get(ctx, bare.ID); got.Shape.Test {
		t.Fatal("the skipped part keeps the devkube step on")
	}
}

// A second part of the task waits under the devkube wait, starts no step, and runs once the namespace is free.
func TestDevkubeClaimQueues(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	ctx := t.Context()

	first := devkubePart(t, r, "first")
	second := devkubePart(t, r, "second")

	held, err := r.claim(ctx, &first)
	if err != nil || held {
		t.Fatalf("a free namespace: held %v, %v", held, err)
	}

	if h, _ := r.deps.Leases.Holder(ctx, "kind-dev", "core"); h == nil || h.Part != first.ID || h.Task != "T-1" {
		t.Fatalf("lease %+v, want part %d's", h, first.ID)
	}

	if held, err = r.claim(ctx, &second); err != nil || !held {
		t.Fatalf("a second part of the task: held %v, %v; want queued", held, err)
	}

	checkQueuedWait(t, r, &first, &second)
	checkQueuedPartRuns(t, r, &first, &second)
}

// checkQueuedWait says the queued part waits under the devkube wait, names the holder and its place, and has no step.
func checkQueuedWait(t *testing.T, r *rig, first, second *tracker.Item) {
	t.Helper()

	got, _ := r.T.Get(t.Context(), second.ID)
	if got.State != tracker.StateWaiting || got.Waiting.Reason != tracker.WaitDevkube ||
		!strings.Contains(got.Waiting.Ref, "T-1 (part #"+strconv.FormatInt(first.ID, 10)+") holds core") ||
		!strings.Contains(got.Waiting.Ref, "queue 1") || strings.Contains(got.Waiting.Ref, "since") {
		t.Fatalf("queued part %s %+v, want waiting on devkube, naming the holder and the place", got.State, got.Waiting)
	}

	if steps, _ := r.T.Steps(t.Context(), second.ID, 0); len(steps) != 0 {
		t.Fatalf("a queued claim started a step: %+v", steps)
	}
}

// checkQueuedPartRuns says the queued part stays queued while the holder has the namespace, and claims it once free.
func checkQueuedPartRuns(t *testing.T, r *rig, first, second *tracker.Item) {
	t.Helper()

	ctx := t.Context()

	r.f.ReleaseDevkube(ctx)
	r.E.Flights().Wait()

	if got, _ := r.T.Get(ctx, second.ID); got.State != tracker.StateWaiting {
		t.Fatalf("released while the namespace is held: %s", got.State)
	}

	_, err := r.deps.Leases.Release(ctx, "kind-dev", "core", "T-1", first.ID, nil)
	noErr(t, err)

	r.f.ReleaseDevkube(ctx)
	r.E.Flights().Wait()

	if got, _ := r.T.Get(ctx, second.ID); got.State != tracker.StateWorking {
		t.Fatalf("the queued part after the holder left: %s, want working", got.State)
	}

	if held, cerr := r.claim(ctx, second); cerr != nil || held {
		t.Fatalf("the queued part claims the free namespace: held %v, %v", held, cerr)
	}
}

func TestDevkubeClaimLeavesAnExistingNamespace(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	ctx := t.Context()
	part := devkubePart(t, r, "api")

	var downs []string

	r.f.DevDown = func(_ context.Context, wt, _ string, _ []string, log io.Writer) error {
		downs = append(downs, wt)

		_, werr := fmt.Fprintln(log, "down")

		return werr
	}

	ns := devkube.NamespaceState{Exists: true, Created: "2026-01-02T03:04:05Z"}
	r.st.namespace = func(context.Context, string, string) (devkube.NamespaceState, error) { return ns, nil }

	held, err := r.claim(ctx, &part)
	if err != nil || !held {
		t.Fatalf("an existing namespace: held %v, %v", held, err)
	}

	got, _ := r.T.Get(ctx, part.ID)
	if got.State != tracker.StateWaiting || got.Waiting.Reason != tracker.WaitUserAction || !HeldForDevkube(&got) {
		t.Fatalf("part %s %+v, want waiting for the user", got.State, got.Waiting)
	}

	if !strings.Contains(got.Waiting.Ref, "(core, created "+ns.Created+"; no patrol lease holds it)") {
		t.Fatalf("ref %q, want the namespace, its creation time and no lease", got.Waiting.Ref)
	}

	if h, _ := r.deps.Leases.Holder(ctx, "kind-dev", "core"); h != nil {
		t.Fatalf("the part keeps a lease on a namespace it does not own: %+v", h)
	}

	r.f.ReleaseDevkube(ctx)
	r.E.Flights().Wait()
	r.f.SettleDevkube(ctx)
	r.E.Flights().Wait()

	if len(downs) != 0 {
		t.Fatalf("patrol took down a namespace that is not the part's: %v", downs)
	}

	if got, _ = r.T.Get(ctx, part.ID); got.State != tracker.StateWaiting {
		t.Fatalf("released while the namespace exists: %s", got.State)
	}

	ns = devkube.NamespaceState{}

	r.f.ReleaseDevkube(ctx)
	r.E.Flights().Wait()

	if got, _ = r.T.Get(ctx, part.ID); got.State != tracker.StateWorking {
		t.Fatalf("the namespace is gone: %s, want working", got.State)
	}
}

func TestDevkubeClaimWaitsOutATerminatingNamespace(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	ctx := t.Context()
	part := devkubePart(t, r, "api")

	ns := devkube.NamespaceState{Exists: true, Terminating: true}
	r.st.namespace = func(context.Context, string, string) (devkube.NamespaceState, error) { return ns, nil }

	claimWaits := func(when string) {
		t.Helper()

		held, err := r.claim(ctx, &part)
		if err != nil || !held {
			t.Fatalf("%s: held %v, %v", when, held, err)
		}

		got, _ := r.T.Get(ctx, part.ID)
		if got.State != tracker.StateWaiting || got.Waiting.Reason != tracker.WaitDevkube ||
			got.Waiting.Ref != "core is being deleted" {
			t.Fatalf("%s: part %s %+v, want waiting out the deletion", when, got.State, got.Waiting)
		}

		if h, _ := r.deps.Leases.Holder(ctx, "kind-dev", "core"); h != nil {
			t.Fatalf("%s: the part keeps a lease: %+v", when, h)
		}
	}

	claimWaits("a terminating namespace")

	r.f.ReleaseDevkube(ctx)
	r.E.Flights().Wait()

	if got, _ := r.T.Get(ctx, part.ID); got.State != tracker.StateWaiting {
		t.Fatalf("released while the namespace terminates: %s", got.State)
	}

	ns = devkube.NamespaceState{}

	r.f.ReleaseDevkube(ctx)
	r.E.Flights().Wait()

	if got, _ := r.T.Get(ctx, part.ID); got.State != tracker.StateWorking {
		t.Fatalf("the namespace is gone: %s, want working", got.State)
	}
}

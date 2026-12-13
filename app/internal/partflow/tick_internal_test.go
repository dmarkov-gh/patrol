package partflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/flowtest"
	"patrol/internal/proc"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

func TestTickLeavesBarePartNew(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	f.Answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})

	bare, err := r.T.EnsurePart(t.Context(), "T-1", partRepo, "T-1-bare")
	noErr(t, err)

	next := filePart(t, r, "api", tracker.SizeS)

	r.Ticks(t, 3)

	if got, _ := r.T.Get(t.Context(), bare.ID); got.State != tracker.StateNew {
		t.Errorf("bare part %s, want new", got.State)
	}

	if steps, _ := r.T.Steps(t.Context(), bare.ID, 0); len(steps) != 0 {
		t.Errorf("bare part steps %+v", steps)
	}

	if _, err = os.Stat(r.f.Dir(&bare)); err == nil {
		t.Error("bare part has a worktree")
	}

	if got, _ := r.T.Get(t.Context(), next.ID); got.State == tracker.StateNew {
		t.Errorf("the part with a spec stayed new")
	}
}

func TestAmendedBarePartIsTaken(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	f.Answers[tracker.RoleArchitect] = ans(tracker.ResOpen, &tracker.Output{Report: "open"})

	bare, err := r.T.EnsurePart(t.Context(), "T-1", partRepo, "T-1-bare")
	noErr(t, err)

	r.Ticks(t, 2)

	if len(f.Ran) != 0 {
		t.Fatalf("a bare part started %v", f.Ran)
	}

	noErr(t, r.T.AmendPart(t.Context(), bare.ID, "planner", &tracker.PartSpec{Name: "bare", Repo: partRepo, Branch: "T-1-bare",
		Title: "Part bare", Items: []string{"add the bare file"}, DoneWhen: []string{"bare exists"}, Size: tracker.SizeM}))

	r.Ticks(t, 3)

	prompts := f.Prompts[tracker.RoleArchitect]
	if len(prompts) == 0 {
		t.Fatalf("no plan step ran: %v", f.Ran)
	}

	mustContain(t, "plan prompt", prompts[0], "add the bare file", "bare exists")
}

func TestAmendedAdoptedPartWithMRIsTaken(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	f.Answers[tracker.RoleArchitect] = ans(tracker.ResOpen, &tracker.Output{Report: "open"})

	part, err := r.T.EnsurePart(t.Context(), "T-1", partRepo, "T-1-adopted")
	noErr(t, err)
	noErr(t, r.T.SetMR(t.Context(), part.ID, tracker.RolePatrol, "https://g/-/merge_requests/1"))
	noErr(t, r.T.AmendPart(t.Context(), part.ID, "planner", &tracker.PartSpec{Name: "adopted", Repo: partRepo,
		Branch: "T-1-adopted", Title: "Part adopted", Items: []string{"fix the adopted file"},
		DoneWhen: []string{"adopted fixed"}, Size: tracker.SizeM}))

	r.Ticks(t, 3)

	prompts := f.Prompts[tracker.RoleArchitect]
	if len(prompts) == 0 {
		t.Fatalf("no plan step ran: %v", f.Ran)
	}

	mustContain(t, "plan prompt", prompts[0], "fix the adopted file", "adopted fixed")
}

// divergedWorktrees refuses every part's worktree as tasks.CreateWorktree refuses a local branch lacking its MR's tip.
type divergedWorktrees struct{ gitWorktrees }

func (divergedWorktrees) CreateWorktree(context.Context, string, string) (dir, base string, behind int, err error) {
	return "", "", 0, fmt.Errorf("%w: %s T-1-adopted at 1111111, origin at 2222222", tasks.ErrBranchDiverged, partRepo)
}

func TestDivergedAdoptedPartGoesToForeman(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	gw, ok := r.st.worktrees.(gitWorktrees)
	if !ok {
		t.Fatalf("worktrees %T", r.st.worktrees)
	}

	r.st.worktrees = divergedWorktrees{gw}
	got := told(r)

	part, err := r.T.EnsurePart(t.Context(), "T-1", partRepo, "T-1-adopted")
	noErr(t, err)
	noErr(t, r.T.SetMR(t.Context(), part.ID, tracker.RolePatrol, "https://g/-/merge_requests/1"))
	noErr(t, r.T.AmendPart(t.Context(), part.ID, "planner", &tracker.PartSpec{Name: "adopted", Repo: partRepo,
		Branch: "T-1-adopted", Title: "Part adopted", Items: []string{"fix"}, DoneWhen: []string{"fixed"}, Size: tracker.SizeM}))

	r.Ticks(t, 4)

	if len(*got) != 1 || !strings.Contains((*got)[0], "lacks its MR's origin tip") || !strings.Contains((*got)[0], "2222222") {
		t.Fatalf("told %q, want one notice of the diverged branch", *got)
	}

	if i, _ := r.T.Get(t.Context(), part.ID); i.State != tracker.StateNew || len(f.Ran) != 0 {
		t.Errorf("part %s, ran %v; want it new with no step", i.State, f.Ran)
	}
}

func TestBareWorkingPartStartsNoStep(t *testing.T) {
	t.Parallel()

	for _, step := range []string{tracker.StepPlan, tracker.StepCode} {
		r, f := newRig(t)
		partRepos(t, r)

		bare, err := r.T.EnsurePart(t.Context(), "T-1", partRepo, "T-1-"+step)
		noErr(t, err)
		r.Take(t, &bare)
		noErr(t, r.T.MarkRetried(t.Context(), bare.ID, tracker.RolePatrol, step))

		got, err := r.T.Get(t.Context(), bare.ID)
		noErr(t, err)

		in, err := r.Input(r.HostCtx(t), &got)
		noErr(t, err)

		if d := flow.Next(in); d.Kind != flow.Hold || !strings.Contains(d.Reason, "planner's design") {
			t.Errorf("retry to %s: %+v, want a hold naming the planner's design", step, d)
		}

		r.Ticks(t, 2)

		if steps, _ := r.T.Steps(t.Context(), bare.ID, 0); len(steps) != 0 || len(f.Ran) != 0 {
			t.Errorf("retry to %s started %+v %v", step, steps, f.Ran)
		}
	}
}

func TestCommentOnANewPartReachesTheForeman(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)

	bare, err := r.T.EnsurePart(t.Context(), "T-1", partRepo, "T-1-bare")
	noErr(t, err)

	tells := told(r)

	r.Ticks(t, 2)

	if len(*tells) != 0 {
		t.Fatalf("told without a comment: %q", *tells)
	}

	cid, err := r.T.AddComment(t.Context(), bare.ID, tracker.AuthorUser, "why so slow?", 0)
	noErr(t, err)
	r.Ticks(t, 3)

	if len(*tells) != 1 || !strings.Contains((*tells)[0], fmt.Sprintf("#%d needs you: user comment", bare.ID)) {
		t.Fatalf("told %q, want one comment notice", *tells)
	}

	if steps, _ := r.T.Steps(t.Context(), bare.ID, 0); len(steps) != 0 {
		t.Fatalf("a comment started steps %+v", steps)
	}

	if i, _ := r.T.Get(t.Context(), bare.ID); i.State != tracker.StateNew {
		t.Fatalf("a comment moved #%d to %s", bare.ID, i.State)
	}

	_, err = r.T.AddComment(t.Context(), bare.ID, tracker.RoleForeman, "it is the cache", cid)
	noErr(t, err)
	r.Ticks(t, 2)

	notices, err := r.T.Notices(t.Context())
	noErr(t, err)

	for _, n := range notices {
		if n.Item == bare.ID && (n.Kind == tracker.NoticeTold || n.Kind == tracker.NoticeFlagged) {
			t.Fatalf("flag stays after the reply: %s %q", n.Kind, n.Text)
		}
	}
}

// pushOrigin commits file to origin's main from a clone of its own, which the part's repo has not fetched, and returns
// the commit.
func pushOrigin(t *testing.T, origin, file, text string) string {
	t.Helper()

	seed := t.TempDir()
	flowtest.Git(t, seed, "clone", "-q", origin, ".")
	put(t, filepath.Join(seed, file), text)
	flowtest.Git(t, seed, "add", file)
	flowtest.Git(t, seed, "commit", "-q", "-m", "merge "+file)
	flowtest.Git(t, seed, "push", "-q", "origin", "main")

	return flowtest.Git(t, seed, "rev-parse", "HEAD")
}

// countedWorktrees counts the syncs of gitWorktrees.
type countedWorktrees struct {
	gitWorktrees

	mu    sync.Mutex
	syncs int
}

func (c *countedWorktrees) SyncWorktree(ctx context.Context, repo, branch string) (base, head string, moved bool, err error) {
	c.mu.Lock()
	c.syncs++
	c.mu.Unlock()

	return c.gitWorktrees.SyncWorktree(ctx, repo, branch)
}

func (c *countedWorktrees) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.syncs
}

func TestPartSyncBeforePlanAfterDep(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	origin := partRepos(t, r)
	ctx := t.Context()

	f.Answers[tracker.RoleArchitect] = ans(tracker.ResOpen, &tracker.Output{Report: "open"})

	i := takePart(t, r)
	wt := r.f.Dir(&i)

	noErr(t, r.T.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitDep, Ref: "#99"}))

	dep := pushOrigin(t, origin, "dep.txt", "the dependency\n")

	noErr(t, r.T.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	r.Ticks(t, 1)

	prompts := f.Prompts[tracker.RoleArchitect]
	if len(prompts) != 1 {
		t.Fatalf("plan prompts %d, ran %v", len(prompts), f.Ran)
	}

	mustContain(t, "plan prompt", prompts[0], "Base: "+dep+".")
	flowtest.Git(t, wt, "merge-base", "--is-ancestor", dep, "HEAD")

	cs, err := r.T.Comments(ctx, i.ID)
	noErr(t, err)

	if !slices.ContainsFunc(cs, func(c tracker.Comment) bool { return strings.HasPrefix(c.Body, "Patrol moved the branch T-1-api") }) {
		t.Errorf("comments %+v, want the move noted", cs)
	}
}

// followedWorktrees reports a sync that fast-forwarded to origin's branch tip.
type followedWorktrees struct {
	gitWorktrees

	tip string
}

func (f followedWorktrees) SyncWorktree(context.Context, string, string) (base, head string, moved bool, err error) {
	return "base", f.tip, true, nil
}

func TestPartSyncNotesOriginFastForward(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.f.Dir(&i)

	flowtest.Git(t, wt, "push", "-q", "origin", i.Branch)
	tip := flowtest.Git(t, wt, "rev-parse", "HEAD")
	r.st.worktrees = followedWorktrees{r.st.worktrees.(gitWorktrees), tip} //nolint:forcetypeassert // set by partRepos

	_, err := r.f.Sync(ctx, &i)
	noErr(t, err)

	cs, err := r.T.Comments(ctx, i.ID)
	noErr(t, err)

	want := "Patrol fast-forwarded the branch " + i.Branch + " to origin's commits: it is now at " + tip[:10]
	if !slices.ContainsFunc(cs, func(c tracker.Comment) bool { return c.Body == want }) {
		t.Errorf("comments %+v, want %q", cs, want)
	}
}

func TestPartSyncConflictGoesToCode(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	origin := partRepos(t, r)

	i := takePart(t, r)
	wt := r.f.Dir(&i)

	put(t, filepath.Join(wt, "a.txt"), "mine\n")
	flowtest.Git(t, wt, "commit", "-q", "-am", "Edit a")

	theirs := pushOrigin(t, origin, "a.txt", "theirs\n")

	done := ans(tracker.ResDone, &tracker.Output{Subject: "Resolve a", Report: "resolved"})
	f.Answers[tracker.RoleCoder] = func(name string) (answer, func()) {
		a, _ := done(name)

		return a, func() {
			put(t, filepath.Join(wt, "a.txt"), "both\n")
			flowtest.Git(t, wt, "add", "a.txt")
		}
	}

	r.Ticks(t, 1)

	if !slices.Equal(f.Ran, []string{tracker.RoleCoder}) {
		t.Fatalf("ran %v, want the coder alone", f.Ran)
	}

	mustContain(t, "code prompt", f.Prompts[tracker.RoleCoder][0], "stopped on conflicts in a.txt", "patrol continues the rebase")

	r.Ticks(t, 1)

	if RebaseStopped(t.Context(), wt) || !checksRan(t, r, i.ID) {
		t.Fatalf("ran %v, rebase stopped %v: want it continued before the checks", f.Ran, RebaseStopped(t.Context(), wt))
	}

	flowtest.Git(t, wt, "merge-base", "--is-ancestor", theirs, "HEAD")
}

func TestPartSyncOncePerHead(t *testing.T) {
	t.Parallel()

	for _, pushed := range []bool{false, true} {
		r, f := newRig(t)
		origin := partRepos(t, r)
		wts := &countedWorktrees{gitWorktrees: r.st.worktrees.(gitWorktrees)} //nolint:forcetypeassert // set by partRepos
		r.st.worktrees = wts

		f.Answers[tracker.RoleArchitect] = ans(tracker.ResOpen, &tracker.Output{Report: "open"})

		i := takePart(t, r)
		wt := r.f.Dir(&i)

		if pushed {
			flowtest.Git(t, wt, "push", "-q", "-u", "origin", i.Branch)
		}

		was := flowtest.Git(t, wt, "rev-parse", "HEAD")
		dep := pushOrigin(t, origin, "dep.txt", "the dependency\n")

		r.Ticks(t, 1)

		if n := wts.count(); n != 1 || len(f.Prompts[tracker.RoleArchitect]) != 1 {
			t.Fatalf("pushed %v: %d syncs, ran %v; want one sync, then the plan", pushed, n, f.Ran)
		}

		_, err := proc.Git(t.Context(), wt, "merge-base", "--is-ancestor", dep, "HEAD")
		if moved := err == nil; moved == pushed || pushed && flowtest.Git(t, wt, "rev-parse", "HEAD") != was {
			t.Errorf("pushed %v: branch moved %v", pushed, moved)
		}
	}
}

package issueflow

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/proc"
)

// replaceMain makes main one new root commit of the files as change leaves them, sharing no history with the old main.
func replaceMain(t *testing.T, root string, change func()) {
	t.Helper()

	git(t, root, "checkout", "-q", "--orphan", "unrelated")
	change()
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "new root")
	git(t, root, "branch", "-q", "-f", mainBranch, "unrelated")
	git(t, root, "checkout", "-q", mainBranch)
	git(t, root, "branch", "-q", "-D", "unrelated")
}

// unrelatedLane is a lane over the old main with docs/b.md in a rerun commit and docs/a.md, docs/c.md staged.
func unrelatedLane(t *testing.T, r *Runner) int64 {
	t.Helper()

	id := takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, "docs", "b.md"), "b\n")
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "rerun")
	put(t, filepath.Join(wt, "docs", "a.md"), "a\nlane\n")
	put(t, filepath.Join(wt, "docs", "c.md"), "c\n")
	git(t, wt, "add", "-A")

	return id
}

func TestReplantUnrelatedMain(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := unrelatedLane(t, r)
	wt := r.Worktree(id)

	names := git(t, wt, "diff", "--cached", "--name-only", mainBranch)
	diff := git(t, wt, "diff", "--cached", mainBranch)

	replaceMain(t, root, func() {})

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	in, err := r.Input(hostCtx(t, r), &i)
	noErr(t, err)

	main := git(t, root, "rev-parse", mainBranch)

	git(t, wt, "merge-base", "--is-ancestor", mainBranch, "HEAD")

	if got := git(t, wt, "rev-parse", "HEAD"); got != main {
		t.Errorf("lane at %s, want main %s", got, main)
	}

	if got := git(t, wt, "diff", "--cached", "--name-only", mainBranch); got != names {
		t.Errorf("changed files %q, want %q", got, names)
	}

	if got := git(t, wt, "diff", "--cached", mainBranch); got != diff {
		t.Errorf("diff %q, want %q", got, diff)
	}

	if !slices.Equal(in.Changed, strings.Split(names, "\n")) || in.Base != main || len(in.Conflict) != 0 {
		t.Errorf("input changed %q base %q conflict %q, want %q on %s", in.Changed, in.Base, in.Conflict, names, main)
	}

	if got := git(t, wt, "log", "-1", "--format=%s", unrelatedRef(id)); got != "lane" {
		t.Errorf("old work at %s is %q", unrelatedRef(id), got)
	}

	want := "replayed onto the new main at " + git(t, root, "rev-parse", "--short", mainBranch)
	if got := rebasedEvents(t, r, id); !slices.Equal(got, []string{want}) {
		t.Errorf("events %q, want %q", got, want)
	}
}

func TestReplantUnrelatedConflict(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	keys, _ := sinkKeys(r)
	id := unrelatedLane(t, r)
	wt := r.Worktree(id)

	replaceMain(t, root, func() { put(t, filepath.Join(root, "docs", "a.md"), "main\n") })

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	for range 2 {
		in, ierr := r.Input(hostCtx(t, r), &i)
		noErr(t, ierr)

		if !slices.Equal(in.Conflict, []string{"docs/a.md"}) {
			t.Fatalf("conflict %q, want docs/a.md", in.Conflict)
		}
	}

	if got := git(t, wt, "rev-parse", "HEAD"); got != git(t, root, "rev-parse", mainBranch) {
		t.Errorf("the worktree is not at main: %s", got)
	}

	if data, rerr := os.ReadFile(filepath.Join(wt, "docs", "a.md")); rerr != nil || !hasMarkers(data) {
		t.Errorf("no conflict markers: %q %v", data, rerr)
	}

	want := "Patrol could not replay onto the new main at " + git(t, root, "rev-parse", "--short", mainBranch) +
		": conflict in docs/a.md; the coder resolves it"
	if got := patrolNotes(t, r, id); !slices.Equal(got, []string{want}) || len(*keys) != 0 {
		t.Errorf("notes %q, errors %q, want one note %q and no error", got, *keys, want)
	}
}

func TestReplantUnrelatedLoggedOnce(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	keys, _ := sinkKeys(r)
	id := unrelatedLane(t, r)
	wt := r.Worktree(id)

	head := git(t, wt, "rev-parse", "HEAD")
	base := git(t, wt, "rev-parse", "HEAD~1")
	names := git(t, wt, "diff", "--cached", "--name-only", base)

	replaceMain(t, root, func() { noErr(t, os.Remove(filepath.Join(root, "docs", "a.md"))) })

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	for range 2 {
		r.advanceOne(hostCtx(t, r), &i, true)
		r.flights.Wait()
	}

	show := "git -C " + wt + " diff " + base + " " + unrelatedRef(id)

	got := problems(t, r, id)
	if len(got) != 1 || !strings.Contains(got[0], show) || !slices.Equal(*keys, []string{"runner-advance"}) {
		t.Fatalf("problems %q, errors %q, want one of each naming %q", got, *keys, show)
	}

	if now := git(t, wt, "rev-parse", "HEAD"); now != head {
		t.Errorf("lane HEAD %s, was %s", now, head)
	}

	if now := git(t, wt, "diff", "--cached", "--name-only", base); now != names {
		t.Errorf("staged files %q, were %q", now, names)
	}

	if out := git(t, wt, "diff", "--name-only", base, unrelatedRef(id)); out != names {
		t.Errorf("%s holds %q, want the lane's work %q", unrelatedRef(id), out, names)
	}
}

func TestUnrelatedOtherGitError(t *testing.T) {
	t.Parallel()

	was, err := unrelated(t.Context(), t.TempDir())
	if was || err == nil || proc.ExitCode(err) == 1 {
		t.Fatalf("unrelated outside a repo: %t, %v", was, err)
	}
}

func TestUnrelatedFalseWhenSharingHistory(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)

	if was, err := unrelated(t.Context(), r.Worktree(id)); was || err != nil {
		t.Fatalf("unrelated on a lane cut from main: %t, %v", was, err)
	}
}

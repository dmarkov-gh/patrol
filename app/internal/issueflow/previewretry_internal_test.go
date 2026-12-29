package issueflow

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/tracker"
)

func TestFailedPreviewMovesOntoMain(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	id := uiIssue(t, r, f)
	p := breakPreview(r, "build")

	// Only a lane holding main's fix builds.
	stub(r).buildPreview = func(context.Context, string) error {
		p.attempts.Add(1)

		if _, err := os.Stat(filepath.Join(r.Worktree(id), "fix.txt")); err != nil {
			return errNoAnswer
		}

		return nil
	}

	ticksAway(t, r)

	if p.attempts.Load() != 1 || slices.Contains(f.ran, "designer") {
		t.Fatalf("before main moved: %d attempts, ran %v", p.attempts.Load(), f.ran)
	}

	put(t, filepath.Join(root, "fix.txt"), "fix\n")
	git(t, root, "add", "fix.txt")
	git(t, root, "commit", "-q", "-m", "fix on main")

	ticksAway(t, r)

	if !slices.Contains(f.ran, "designer") {
		t.Fatalf("ran %v after %d attempts, want the step on the new base", f.ran, p.attempts.Load())
	}

	if base, main := git(t, r.Worktree(id), "merge-base", "main", "HEAD"), git(t, root, "rev-parse", "main"); base != main {
		t.Fatalf("lane base %s, want main %s", base, main)
	}
}

func TestFailedPreviewStopsAtLimit(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := uiIssue(t, r, f)
	p := breakPreview(r, "build")
	tells := told(r)

	const limit = 5

	expect := func(when string, want int64) {
		t.Helper()

		for range limit + 2 {
			ticksAway(t, r)
			p.now.Add(int64(previewRetryMax))
		}

		if p.attempts.Load() != want {
			t.Fatalf("%s: %d attempts, want %d", when, p.attempts.Load(), want)
		}
	}

	expect("limit", limit)

	if r.flaggedProblem(id) == "" || toldCount(tells, "patrol stopped retrying") != 1 {
		t.Fatalf("flagged %q, told %q; want the reason and one notice", r.flaggedProblem(id), *tells)
	}

	noErr(t, r.t.Retry(t.Context(), id, tracker.RoleSteward, tracker.StepDesign, "", 0))
	expect("retry", 2*limit)

	if n := toldCount(tells, "patrol stopped retrying"); n != 2 {
		t.Fatalf("told %d times, want a second notice after the retry: %q", n, *tells)
	}

	// A comment's hand-over replaces the remembered failure; the decision stays a problem.
	asked := comment(t, r, id, tracker.AuthorUser, "any news", 0)
	ticksAway(t, r)
	comment(t, r, id, tracker.RoleSteward, "preview still fails", asked)
	ticksAway(t, r)

	d, _, err := r.t.Decision(t.Context(), id)
	noErr(t, err)

	if r.flaggedProblem(id) != "" || !strings.HasPrefix(d.Reason, tracker.ReasonProblem) || !strings.Contains(d.Reason, stoppedText(tracker.StepMockup)) {
		t.Fatalf("decision %q after a comment, flagged %q; want a problem that patrol stopped retrying", d.Reason, r.flaggedProblem(id))
	}
}

func TestFailedMoveNotStartedAgain(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	id := uiIssue(t, r, f)
	p := breakPreview(r, "build")

	ticksAway(t, r)

	// A locked lane branch fails the move's commit, with no conflict.
	wt := r.Worktree(id)

	lock := git(t, wt, "rev-parse", "--git-path", git(t, wt, "symbolic-ref", "HEAD")+".lock")
	if !filepath.IsAbs(lock) {
		lock = filepath.Join(wt, lock)
	}

	put(t, lock, "")
	put(t, filepath.Join(root, "fix.txt"), "fix\n")
	git(t, root, "add", "fix.txt")
	git(t, root, "commit", "-q", "-m", "fix on main")

	ticksAway(t, r)
	p.now.Add(int64(previewRetryFirst))
	ticksAway(t, r)

	moved := slices.ContainsFunc(problems(t, r, id), func(s string) bool { return strings.HasPrefix(s, "rerun: ") })
	if !moved || p.attempts.Load() != 2 {
		t.Fatalf("problems %q, %d attempts; want a failed move and the preview tried again after its pause",
			problems(t, r, id), p.attempts.Load())
	}
}

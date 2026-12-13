package issueflow

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"patrol/internal/proc"
)

// nonASCII is a name git quotes by default; TestMain keeps the user's global config out.
const nonASCII = "заметка.md"

// addBoth leaves the lane in conflict on rel, which it and main add with different content.
func addBoth(t *testing.T, r *Runner, root string, id int64, rel string) {
	t.Helper()

	put(t, filepath.Join(r.Worktree(id), rel), "lane\n")
	put(t, filepath.Join(root, rel), "main\n")
	git(t, root, "add", "--", rel)
	git(t, root, "commit", "-q", "-m", "main add")

	err := r.refresh(t.Context(), id)

	ce, ok := errors.AsType[*ConflictError](err)
	if !ok || !slices.Equal(ce.Files, []string{rel}) {
		t.Fatalf("error %v, want a conflict on %s", err, rel)
	}
}

func TestResolutionListsAConflictedFileWithTheSamePatch(t *testing.T) {
	t.Parallel()

	const (
		rel         = "docs/a.md"
		above       = "x1\nx2\nx3\n"
		below       = "y1\ny2\ny3\n"
		mainVersion = above + "main\n" + above
	)

	r, _, root := newRunner(t)
	ctx := t.Context()
	moveMain(t, root, rel, above+below)

	id := takeLane(t, r)
	wt := r.Worktree(id)
	put(t, filepath.Join(wt, rel), above+"lane\n"+below)
	git(t, wt, "commit", "-q", "-am", "lane")
	moveMain(t, root, rel, mainVersion+below)
	checkConflict(t, r, root, id, r.refresh(ctx, id))

	put(t, filepath.Join(wt, rel), mainVersion+"lane\n"+below)

	if left, err := r.resolveConflict(ctx, id); err != nil || len(left) != 0 {
		t.Fatalf("resolve %q %v", left, err)
	}

	sha := git(t, wt, "rev-parse", conflictRef(id))
	was := git(t, wt, "diff", git(t, wt, "merge-base", mainBranch, sha), sha, "--", rel)

	if now := git(t, wt, "diff", "--cached", mainBranch, "--", rel); patchID(was) != patchID(now) {
		t.Fatalf("the patch changed:\n%s\n%s", was, now)
	}

	check := func(when string) {
		res, err := r.resolution(ctx, id, nil)
		if err != nil || res == nil || !slices.Equal(res.Files, []string{rel}) {
			t.Fatalf("%s: resolution %+v %v, want %s", when, res, err, rel)
		}
	}

	check("after the resolution")
	moveMain(t, root, "docs/c.md", "later main\n")
	noErr(t, r.refresh(ctx, id))
	check("after a clean refresh")
}

func TestResolutionWithoutConflictListCarriesNothing(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)

	commitLane(t, r, id, "docs/a.md")
	mainEdits(t, root)
	checkConflict(t, r, root, id, r.refresh(ctx, id))

	wt := r.Worktree(id)
	put(t, filepath.Join(wt, "docs", "a.md"), "both\n")

	if left, err := r.resolveConflict(ctx, id); err != nil || len(left) != 0 {
		t.Fatalf("resolve %q %v", left, err)
	}

	git(t, wt, "update-ref", "-d", markersRef(id))

	res, err := r.resolution(ctx, id, nil)
	if err != nil || res == nil || res.Tree != "" || len(res.Files) != 0 {
		t.Fatalf("resolution %+v %v, want an empty one", res, err)
	}
}

func TestResolveConflictKeepsNonASCIIMarkers(t *testing.T) {
	t.Parallel()

	const rel = "docs/" + nonASCII

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	addBoth(t, r, root, id, rel)

	left, err := r.resolveConflict(ctx, id)
	if err != nil || !slices.Equal(left, []string{rel}) || !slices.Equal(r.conflicted(ctx, id), []string{rel}) {
		t.Fatalf("left %q %v, unmerged %q", left, err, r.conflicted(ctx, id))
	}

	put(t, filepath.Join(r.Worktree(id), rel), "both\n")

	if left, err = r.resolveConflict(ctx, id); err != nil || len(left) != 0 || len(r.conflicted(ctx, id)) != 0 {
		t.Fatalf("left %q %v, unmerged %q", left, err, r.conflicted(ctx, id))
	}

	if got := git(t, r.Worktree(id), "show", ":"+rel); got != "both" {
		t.Fatalf("staged %q", got)
	}
}

func TestNonASCIIConflictNeedsAChoice(t *testing.T) {
	t.Parallel()

	const rel = "docs/" + nonASCII

	r, _, root := newRunner(t)
	put(t, filepath.Join(root, rel), "base\n")
	git(t, root, "add", "--", rel)
	git(t, root, "commit", "-q", "-m", "base")

	ctx := t.Context()
	id := takeLane(t, r)
	file := filepath.Join(r.Worktree(id), rel)

	put(t, file, "lane\n")
	git(t, root, "rm", "-q", "--", rel)
	git(t, root, "commit", "-q", "-m", "drop")

	if err := r.refresh(ctx, id); !errors.Is(err, ErrConflict) {
		t.Fatalf("refresh %v", err)
	}

	if got := r.choiceFiles(ctx, id); !slices.Equal(got, []string{rel}) {
		t.Fatalf("choice files %q", got)
	}

	left, err := r.resolveConflict(ctx, id)
	if err != nil || !slices.Equal(left, []string{rel}) || len(r.conflicted(ctx, id)) != 1 {
		t.Fatalf("untouched: left %q %v, unmerged %q", left, err, r.conflicted(ctx, id))
	}

	noErr(t, os.Remove(file))

	if left, err = r.resolveConflict(ctx, id); err != nil || len(left) != 0 || len(r.conflicted(ctx, id)) != 0 {
		t.Fatalf("deleted: left %q %v, unmerged %q", left, err, r.conflicted(ctx, id))
	}
}

func TestResolveConflictHashesOnce(t *testing.T) {
	t.Parallel()

	const edited, gone, kept, left = "edited.bin", "gone.bin", "kept.bin", "left.bin"

	r, _, root := newRunner(t)
	all := []string{edited, gone, kept, left}

	for _, f := range all {
		put(t, filepath.Join(root, f), "base\x00\n")
	}

	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "base")

	id := takeLane(t, r)
	wt := r.Worktree(id)

	for _, f := range all {
		put(t, filepath.Join(wt, f), "lane\x00\n")
		put(t, filepath.Join(root, f), "main\x00\n")
	}

	git(t, root, "rm", "-q", "-f", "--", gone)
	git(t, root, "commit", "-q", "-am", "main")

	if err := r.refresh(t.Context(), id); !errors.Is(err, ErrConflict) {
		t.Fatalf("refresh %v", err)
	}

	put(t, filepath.Join(wt, edited), "both\x00\n")

	h := proc.NewHost()

	var hashes atomic.Int32

	stop := h.TraceGit(func(dir string, args []string) {
		if dir == wt && args[0] == "hash-object" {
			hashes.Add(1)
		}
	})

	got, err := r.resolveConflict(proc.With(t.Context(), h), id)

	stop()

	want := []string{gone, kept, left}
	if err != nil || !slices.Equal(got, want) || !slices.Equal(r.conflicted(t.Context(), id), want) {
		t.Fatalf("left %q %v, unmerged %q", got, err, r.conflicted(t.Context(), id))
	}

	if n := hashes.Load(); n != 1 {
		t.Errorf("%d hash-object processes, want 1", n)
	}
}

func TestStandingChangeSkipsUnmergedNonASCII(t *testing.T) {
	t.Parallel()

	const rel = ".claude/skills/" + nonASCII

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	addBoth(t, r, root, id, rel)
	put(t, filepath.Join(r.Worktree(id), rel), "both\n")

	if s, err := r.standingChange(t.Context(), id, rel); err != nil || s != nil {
		t.Fatalf("standing change %+v %v of an unmerged file", s, err)
	}
}

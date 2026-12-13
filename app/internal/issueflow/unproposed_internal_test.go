package issueflow

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

func TestOtherCaseProtectedFileWaitsForTheTap(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	r.flights.Wait()

	const rel = ".Claude/agents/x.md"

	proposeLane(t, r, id, rel, "rule\n")
	checked := laneChecks(t, r, id)

	in := issueInput(t, r, id, nil)

	var err error

	in.Changed, in.Tree, err = r.state(ctx, id)
	noErr(t, err)

	if !slices.ContainsFunc(flow.TapReasons(in), func(re flow.Reason) bool {
		return re.Kind == flow.ReasonProtected && slices.Equal(re.Items, []string{rel})
	}) {
		t.Fatalf("tap reasons %+v of %q", flow.TapReasons(in), in.Changed)
	}

	_, err = r.land.Commit(ctx, id, "Edit the rules", checked)
	noErr(t, err)

	if got := git(t, root, "show", "main:"+rel); got != "rule" {
		t.Fatalf("main holds %q", got)
	}
}

func TestNonASCIIRiskyFileWaitsForTheTap(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := takeLane(t, r)
	r.flights.Wait()

	const rel = "app/internal/gate/ф.go"

	put(t, filepath.Join(r.Worktree(id), rel), "package gate\n")

	claimed, err := r.claimFiles(t.Context(), id)
	noErr(t, err)

	if !slices.Equal(claimed, []string{rel}) {
		t.Errorf("claimed %q", claimed)
	}

	in := issueInput(t, r, id, nil)

	if !slices.ContainsFunc(flow.TapReasons(in), func(re flow.Reason) bool {
		return re.Kind == flow.ReasonRisky && slices.Equal(re.Items, []string{rel})
	}) {
		t.Fatalf("tap reasons %+v of %q", flow.TapReasons(in), in.Changed)
	}
}

func TestSplitPatchesKeysQuotedHeaders(t *testing.T) {
	t.Parallel()

	_, _, root := newRunner(t)
	ctx := t.Context()

	files := map[string]string{
		"docs/ф.md":     "cyrillic\n",
		`docs/a"b.md`:   "quote\n",
		"docs/a\tb.md":  "tab\n",
		"docs/long.txt": strings.Repeat("line\n", 2000) + "nul\x00byte\n",
	}
	mainWith(t, root, files)

	names, diff, err := rawDiff(ctx, root, "HEAD~1", "HEAD")
	noErr(t, err)

	if want := slices.Sorted(maps.Keys(files)); !slices.Equal(names, want) {
		t.Fatalf("names %q, want %q", names, want)
	}

	quoted, err := proc.Git(ctx, root, "diff", noRenames, "--raw", "-p", "--binary", "HEAD~1", "HEAD")
	noErr(t, err)

	if _, want, _ := strings.Cut(quoted, "\n\n"); diff != want || !strings.Contains(diff, "\x00") {
		t.Fatalf("patch %q, want %q with its NUL", diff, want)
	}

	secs, err := splitPatches(names, diff)
	noErr(t, err)

	for name, text := range files {
		lines := strings.Split(strings.TrimSpace(text), "\n")
		mustContain(t, "section of "+name, secs[name], "+"+lines[len(lines)-1])
	}
}

func TestCommitFilesKeepsNonASCIINames(t *testing.T) {
	t.Parallel()

	_, _, root := newRunner(t)

	const rel = "app/ф.go"

	mainWith(t, root, map[string]string{rel: "package app\n"})

	got, err := land.CommitFiles(t.Context(), root, "HEAD")
	noErr(t, err)

	if !slices.Equal(got, []string{rel}) || !tracker.NeedsReload(got[0]) {
		t.Fatalf("commit files %q", got)
	}
}

func TestLandRefusesALeadingSpaceProtectedName(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	r.flights.Wait()

	const rel = " x/CLAUDE.md"

	put(t, filepath.Join(r.Worktree(id), rel), "mine\n")
	head := git(t, root, "rev-parse", "main")

	_, lerr := r.land.Commit(ctx, id, "Edit the rules", laneChecks(t, r, id))
	_, _, perr := r.land.SquashCommit(ctx, id, "Edit the rules")

	for name, err := range map[string]error{"land": lerr, "pick": perr} {
		if ue, ok := errors.AsType[*UnproposedError](err); !ok || !slices.Equal(ue.Files, []string{rel}) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if got := git(t, root, "rev-parse", "main"); got != head {
		t.Fatalf("main moved to %s", got)
	}
}

func TestLandDropsASymlinkAtAProtectedPath(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()

	const (
		tracked = ".claude/agents/x.md"
		added   = ".claude/agents/new.md"
		dir     = ".claude/rules"
		inDir   = dir + "/r.md"
	)

	mainWith(t, root, map[string]string{tracked: "old\n", inDir: "rule\n"})

	id := takeLane(t, r)
	r.flights.Wait()

	wt := r.Worktree(id)
	outside := t.TempDir()
	target := filepath.Join(outside, "r.md")
	put(t, target, "outside\n")

	noErr(t, os.Remove(filepath.Join(wt, tracked)))
	noErr(t, os.RemoveAll(filepath.Join(wt, dir)))

	for rel, to := range map[string]string{tracked: target, added: target, dir: outside} {
		noErr(t, os.Symlink(to, filepath.Join(wt, rel)))
	}

	put(t, filepath.Join(wt, "docs", "kept.md"), "kept\n")

	_, err := r.land.Commit(ctx, id, "Edit the rules", laneChecks(t, r, id))
	keys, _ := sinkKeys(r)

	if !r.land.SendBack(ctx, id, err) {
		t.Fatalf("land %v did not go back to the coder", err)
	}

	wantBytes(t, filepath.Join(wt, tracked), "old\n")
	wantBytes(t, filepath.Join(wt, inDir), "rule\n")
	wantBytes(t, target, "outside\n")
	gone(t, filepath.Join(wt, added))

	note := strings.Join(patrolNotes(t, r, id), "\n")
	mustContain(t, "note", note, tracked, added, dir, inDir, target, outside)

	if slices.Contains(*keys, "runner-land") {
		t.Fatalf("errors %v, note %s", *keys, note)
	}

	_, err = r.land.Commit(ctx, id, "Edit the docs", laneChecks(t, r, id))
	noErr(t, err)
}

func TestLandMovesANestedRepoAtAProtectedPathAside(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	r.flights.Wait()

	const rel = ".claude/nested"

	wt := r.Worktree(id)
	nest := filepath.Join(wt, rel)

	unpinned(t, wt, "init", "-q", rel)
	put(t, filepath.Join(nest, "f"), "a\n")
	unpinned(t, nest, "add", "-A")
	unpinned(t, nest, "commit", "-q", "-m", "sub")
	unpinned(t, wt, "add", "-f", rel)
	put(t, filepath.Join(wt, "docs", "kept.md"), "kept\n")

	_, err := r.land.Commit(ctx, id, "Edit the rules", laneChecks(t, r, id))
	if !r.land.SendBack(ctx, id, err) {
		t.Fatalf("land %v did not go back to the coder", err)
	}

	gone(t, nest)

	moved, err := filepath.Glob(filepath.Join(r.proposedDir(id), unproposedDirName, "*", "nested"))
	if err != nil || len(moved) != 1 {
		t.Fatalf("moved %q %v", moved, err)
	}

	wantBytes(t, filepath.Join(moved[0], "f"), "a\n")
	mustContain(t, "note", strings.Join(patrolNotes(t, r, id), "\n"), rel, moved[0])

	_, err = r.land.Commit(ctx, id, "Edit the docs", laneChecks(t, r, id))
	noErr(t, err)
}

package issueflow

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// hookSkipsPicks is the trusted hook's exit while git holds a MERGE_MSG, as in a cherry-pick.
const hookSkipsPicks = `[ -e "$(git rev-parse --git-path MERGE_MSG)" ] && exit 0
`

// prefixHook prefixes the message with the branch outside main.
const prefixHook = `branch=$(git symbolic-ref --short HEAD) || exit 0
[ "$branch" = main ] && exit 0
case $(head -n 1 "$1") in "[$branch] "*) exit 0 ;; esac
msg=$(cat "$1")
printf '[%s] %s\n' "$branch" "$msg" >"$1"
`

// useHook is a ctx under which script is the trusted prepare-commit-msg.
func useHook(t *testing.T, script string) context.Context {
	t.Helper()

	dir := t.TempDir()

	noErr(t, os.WriteFile(filepath.Join(dir, "prepare-commit-msg"), []byte("#!/bin/sh\n"+script), 0o700))

	h := proc.NewHost()
	h.SetHooksDir(dir)

	return proc.With(t.Context(), h)
}

// formReadyBatch forms the batch led by id outside a tick, so no member takes the single path, and says it ran.
func formReadyBatch(ctx context.Context, t *testing.T, r *Runner, id int64) bool {
	t.Helper()

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	r.mu.Lock()
	in, err := r.Input(ctx, &i)

	var picks bool

	if err == nil {
		d := flow.Next(in)
		picks = r.formBatch(ctx, in, &d, true)
	}
	r.mu.Unlock()
	noErr(t, err)

	if !picks {
		t.Fatal("no pick started")
	}

	r.flights.Wait()

	return len(batchRuns(t, r, id)) > 0
}

type laneState struct{ head, status, index string }

func laneStates(t *testing.T, r *Runner, ids []int64) []laneState {
	t.Helper()

	out := make([]laneState, 0, len(ids))

	for _, id := range ids {
		wt := r.Worktree(id)
		out = append(out, laneState{git(t, wt, "rev-parse", "HEAD"), git(t, wt, "status", "--porcelain"),
			git(t, wt, "ls-files", "--stage")})
	}

	return out
}

// wantNothingBatched fails unless the batch attempt left main, the lanes and the checks steps as they were.
func wantNothingBatched(t *testing.T, r *Runner, ids []int64, base string, was []laneState) {
	t.Helper()

	if head := git(t, r.paths.Root, "rev-parse", mainBranch); head != base {
		t.Fatalf("main moved to %s", head)
	}

	if exists(land.BatchDir(r.paths.Work)) || !r.land.BatchDelayed() {
		t.Fatalf("batch worktree %t, delayed %t; want it removed and the next delayed", exists(land.BatchDir(r.paths.Work)),
			r.land.BatchDelayed())
	}

	for k, now := range laneStates(t, r, ids) {
		if now != was[k] {
			t.Errorf("#%d lane %+v, was %+v", ids[k], now, was[k])
		}

		wantChecks(t, r, ids[k])
	}
}

func TestBatchCommitsTakeTheHookSubject(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	base := git(t, root, "rev-parse", mainBranch)
	ctx := useHook(t, hookSkipsPicks+prefixHook)

	release()
	ticksIn(ctx, t, r, 3)

	wantOneBatch(t, r, ids, base)

	for _, id := range ids {
		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		n := strconv.FormatInt(id, 10)
		want := "[" + Branch(id) + "] Fix steward issue #" + n

		if got := git(t, root, "log", "-1", "--format=%B", i.SHA); got != want {
			t.Errorf("#%d landed with the message %q, want %q", id, got, want)
		}
	}
}

func TestFailingHookLandsNoBatch(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	base := git(t, root, "rev-parse", mainBranch)
	was := laneStates(t, r, ids)
	ctx := useHook(t, `[ "$(git symbolic-ref --short HEAD)" = `+Branch(ids[1])+` ] && exit 1
exit 0
`)

	release()

	if formReadyBatch(ctx, t, r, ids[0]) {
		t.Fatal("a batch formed past the failing hook")
	}

	wantNothingBatched(t, r, ids, base, was)
}

func TestBatchRefusesAMessageChangedByThePick(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")
	base := git(t, root, "rev-parse", mainBranch)
	was := laneStates(t, r, ids)
	ctx := useHook(t, prefixHook)

	release()

	if formReadyBatch(ctx, t, r, ids[0]) {
		t.Fatal("a batch formed with a rewritten message")
	}

	wantNothingBatched(t, r, ids, base, was)

	for _, id := range ids {
		if got := stateOf(t, r, id); got != tracker.StateWorking {
			t.Errorf("#%d %s, want still working", id, got)
		}
	}
}

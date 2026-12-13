package tasks

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

// adoptedTasks is repo x whose origin branch A-1 holds the MR commit, made in the clone other and never fetched into
// x, and an open part of task A-1 on it with an MR.
func adoptedTasks(t *testing.T) (tk *Tasks, dir string) {
	t.Helper()

	dir = t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && echo a > a && git add a && git commit -q -m base && git push -q origin main && git remote set-head origin main
cd ../.. && git clone -q origin.git other 2>/dev/null
cd other && git checkout -q -b A-1 && echo m > m && git add m && git commit -q -m mr && git push -q origin A-1`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk = New(p, db, session.New(p, db), fakeGitLabState("opened"), cards)

	if err = cards.Create(t.Context(), &card.Card{Key: "A-1", Title: "t", Worktrees: []card.Row{{Repo: "x", Branch: "A-1"}}}, ""); err != nil {
		t.Fatal(err)
	}

	mrPart(t, tk, "A-1")

	return tk, dir
}

func mrPart(t *testing.T, tk *Tasks, branch string) {
	t.Helper()

	store := tracker.New(tk.db)

	part, err := store.EnsurePart(t.Context(), "A-1", "x", branch)
	if err == nil {
		err = store.SetMR(t.Context(), part.ID, tracker.RolePatrol, testMR)
	}

	if err != nil {
		t.Fatal(err)
	}
}

func trimmed(t *testing.T, dir, rev string) string {
	t.Helper()

	return strings.TrimSpace(headOf(t, dir, rev))
}

func wantNoFollow(t *testing.T, tk *Tasks) {
	t.Helper()

	if tip, err := tk.lastTip(t.Context(), "A-1", "x", "A-1", kindFollow); err != nil || tip != "" {
		t.Fatalf("follow tip %q, %v; want none", tip, err)
	}
}

// With no local branch the worktree starts at the MR's commit and tracks it, so a sync leaves it; a branch origin
// lacks fails to fetch and leaves no branch or worktree.
func TestAdoptedWorktreeFromMRBranch(t *testing.T) {
	t.Parallel()

	tk, dir := adoptedTasks(t)
	ctx := t.Context()
	mr := trimmed(t, filepath.Join(dir, "other"), "HEAD")

	W, _, _, err := tk.CreateWorktree(ctx, "x", "A-1")
	if err != nil {
		t.Fatal(err)
	}

	if got := trimmed(t, W, "HEAD"); got != mr {
		t.Fatalf("worktree at %s, want the MR commit %s", got, mr)
	}

	if up := trimmed(t, W, "@{u}"); up != mr {
		t.Fatalf("upstream at %s, want origin's A-1 %s", up, mr)
	}

	sh(t, filepath.Join(dir, "other"), "git checkout -q main && echo b > b && git add b && git commit -q -m two && git push -q origin main")

	if _, head, moved, serr := tk.SyncWorktree(ctx, "x", "A-1"); serr != nil || moved || strings.TrimSpace(head) != mr {
		t.Fatalf("sync: head %s, moved %v, %v; want it left at %s", head, moved, serr, mr)
	}

	mrPart(t, tk, "A-2")

	if _, _, _, err = tk.CreateWorktree(ctx, "x", "A-2"); err == nil {
		t.Fatal("a branch origin lacks was taken")
	}

	if localBranch(ctx, filepath.Join(dir, "repos", "x"), "A-2") {
		t.Error("a failed fetch left the branch A-2")
	}

	if _, serr := os.Stat(tk.Worktree("x", "A-2")); serr == nil {
		t.Error("a failed fetch left a worktree")
	}
}

// The first take records origin's tip, over which the ship pushes, from a fresh worktree or one equal to or ahead of
// origin; a foreign push after it is refused, a take again recording nothing new.
func TestAdoptedPartPushLease(t *testing.T) {
	t.Parallel()

	for name, setup := range map[string]string{
		"fresh": "",
		"equal": "cd repos/x && git fetch -q origin A-1 && git worktree add -q -b A-1 .claude/worktrees/A-1 FETCH_HEAD",
		"ahead": "cd repos/x && git fetch -q origin A-1 && git worktree add -q -b A-1 .claude/worktrees/A-1 FETCH_HEAD" +
			" && cd .claude/worktrees/A-1 && echo l > l && git add l && git commit -q -m local",
	} {
		tk, dir := adoptedTasks(t)
		ctx := t.Context()
		other := filepath.Join(dir, "other")

		if setup != "" {
			sh(t, dir, setup)
		}

		W, _, _, err := tk.CreateWorktree(ctx, "x", "A-1")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		sh(t, W, "echo c > c && git add c && git commit -q -m coder")

		if _, err = tk.Squash(ctx, "A-1", "x", "A-1", "s"); err != nil {
			t.Fatalf("%s: squash: %v", name, err)
		}

		if err = tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
			t.Fatalf("%s: push: %v", name, err)
		}

		sh(t, other, "git fetch -q origin A-1 && git reset -q --hard origin/A-1 && echo t > t && git add t && git commit -q -m theirs && git push -q origin A-1")

		if _, _, _, err = tk.CreateWorktree(ctx, "x", "A-1"); err != nil {
			t.Fatalf("%s: take again: %v", name, err)
		}

		sh(t, W, "git commit -q --allow-empty -m more")

		if err = tk.Push(ctx, "A-1", "x", "A-1", ""); !errors.Is(err, ErrForeignPush) {
			t.Fatalf("%s: push over a foreign tip: %v", name, err)
		}
	}
}

// A local branch behind or off origin's MR tip is refused and left as it was, with no upstream or follow tip.
func TestAdoptedDivergedBranchUntouched(t *testing.T) {
	t.Parallel()

	for name, setup := range map[string]string{
		"behind":   "cd repos/x && git branch -q A-1 main",
		"diverged": "cd repos/x && git worktree add -q -b A-1 .claude/worktrees/A-1 main && cd .claude/worktrees/A-1 && echo d > d && git add d && git commit -q -m local",
	} {
		tk, dir := adoptedTasks(t)
		ctx := t.Context()
		R := filepath.Join(dir, "repos", "x")

		sh(t, dir, setup)

		before := trimmed(t, R, "refs/heads/A-1")

		if _, _, _, err := tk.CreateWorktree(ctx, "x", "A-1"); !errors.Is(err, ErrBranchDiverged) {
			t.Fatalf("%s: %v, want ErrBranchDiverged", name, err)
		}

		if after := trimmed(t, R, "refs/heads/A-1"); after != before {
			t.Errorf("%s: branch moved from %s to %s", name, before, after)
		}

		if _, err := git(ctx, R, "rev-parse", "--verify", "-q", "A-1@{u}"); err == nil {
			t.Errorf("%s: the branch got an upstream", name)
		}

		_, serr := os.Stat(tk.Worktree("x", "A-1"))
		if name == "behind" && serr == nil {
			t.Errorf("%s: a worktree was added", name)
		}

		wantNoFollow(t, tk)
	}
}

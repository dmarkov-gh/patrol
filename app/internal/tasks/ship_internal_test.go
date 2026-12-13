package tasks

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

// A squashed branch force-pushes over what patrol pushed, never over someone else's push.
func TestPush(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main
git worktree add -q -b A-1 .claude/worktrees/A-1 main && cd .claude/worktrees/A-1 && git commit -q --allow-empty -m one`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk := New(p, db, session.New(p, db), nil, cards)
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	if cerr := cards.Create(ctx, &card.Card{Key: "A-1", Title: "t", Worktrees: []card.Row{{Repo: "x", Branch: "A-1"}}}, ""); cerr != nil {
		t.Fatal(cerr)
	}

	if perr := tk.Push(ctx, "A-1", "x", "A-1", ""); perr != nil {
		t.Fatal(perr)
	}

	sh(t, W, "git commit -q --allow-empty -m two && git reset -q --soft HEAD~2 && git commit -q --allow-empty -m squashed")

	if perr := tk.Push(ctx, "A-1", "x", "A-1", ""); perr != nil {
		t.Fatalf("squash push: %v", perr)
	}

	sh(t, dir, "cd repos/x && git checkout -q -b tmp origin/main && git commit -q --allow-empty -m theirs && git push -q -f origin tmp:A-1")
	sh(t, W, "git commit -q --amend --allow-empty -m again")

	if perr := tk.Push(ctx, "A-1", "x", "A-1", ""); !errors.Is(perr, ErrForeignPush) {
		t.Fatalf("pushed over a foreign tip: %v", perr)
	}

	theirs, err := git(ctx, filepath.Join(dir, "repos", "x"), "rev-parse", "tmp")
	if err != nil {
		t.Fatal(err)
	}

	if err := tk.Log(ctx, "A-1", "follow", "x A-1 "+strings.TrimSpace(theirs)); err != nil {
		t.Fatal(err)
	}

	if err := tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
		t.Fatalf("push over a followed rebase: %v", err)
	}
}

func wantForeignPush(t *testing.T, tk *Tasks, msg string) {
	t.Helper()

	if err := tk.Push(t.Context(), "A-1", "x", "A-1", ""); !errors.Is(err, ErrForeignPush) {
		t.Fatalf("%s: %v", msg, err)
	}
}

func checkFollowedPush(t *testing.T, tk *Tasks, db *sql.DB, dir string) {
	t.Helper()

	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	remote, err := git(ctx, filepath.Join(dir, "origin.git"), "rev-parse", "A-1")
	if err != nil {
		t.Fatal(err)
	}

	local, err := git(ctx, W, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if strings.TrimSpace(remote) != strings.TrimSpace(local) {
		t.Fatalf("origin at %s, local %s", remote, local)
	}

	rebased, err := git(ctx, filepath.Join(dir, "repos", "x"), "rev-parse", "tmp")
	if err != nil {
		t.Fatal(err)
	}

	var followed string

	err = db.QueryRowContext(ctx, `SELECT text FROM event WHERE task = 'A-1' AND kind = 'follow'`).Scan(&followed)
	if err != nil {
		t.Fatal(err)
	}

	if followed != "x A-1 "+strings.TrimSpace(rebased) {
		t.Fatalf("follow event %q, rebased %s", followed, rebased)
	}
}

// A GitLab rebase of the pushed patches that patrol never followed still takes the lease; a different patch does not.
func TestPushOverUnfollowedRebase(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && git commit -q --allow-empty -m base && git push -q origin main && git remote set-head origin main
git worktree add -q -b A-1 .claude/worktrees/A-1 main && cd .claude/worktrees/A-1 && echo f > f && git add f && git commit -q -m one`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk := New(p, db, session.New(p, db), nil, cards)
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	if cerr := cards.Create(ctx, &card.Card{Key: "A-1", Title: "t", Worktrees: []card.Row{{Repo: "x", Branch: "A-1"}}}, ""); cerr != nil {
		t.Fatal(cerr)
	}

	if perr := tk.Push(ctx, "A-1", "x", "A-1", ""); perr != nil {
		t.Fatal(perr)
	}

	sh(t, dir, "cd repos/x && git checkout -q main && echo m > m && git add m && git commit -q -m main && git push -q origin main")
	sh(t, dir, "cd repos/x && git checkout -q -b tmp A-1 && git rebase -q main && git push -q -f origin tmp:A-1")
	sh(t, W, "echo g > g && git add g && git commit -q -m two && git reset -q --soft HEAD~2 && git commit -q -m squashed")

	if perr := tk.Push(ctx, "A-1", "x", "A-1", ""); perr != nil {
		t.Fatalf("push over an unfollowed rebase: %v", perr)
	}

	checkFollowedPush(t, tk, db, dir)

	sh(t, dir, "cd repos/x && git checkout -q -B tmp3 A-1 && git merge -q --no-ff -m merge main && git push -q -f origin tmp3:A-1")

	wantForeignPush(t, tk, "pushed over a rebase with a merge")

	sh(t, dir, "cd repos/x && git checkout -q -B tmp2 main && echo other > o && git add o && git commit -q -m other && git push -q -f origin tmp2:A-1")
	sh(t, W, "git commit -q --allow-empty -m three")

	wantForeignPush(t, tk, "pushed over a different patch")
}

func replayOnto(t *testing.T, tk *Tasks, onto string) {
	t.Helper()

	ctx := t.Context()

	args, err := tk.replay(ctx, "A-1", "x", "A-1", onto)
	if err == nil {
		_, err = gitEnv(ctx, tk.Worktree("x", "A-1"), nil, args...)
	}

	if err != nil {
		t.Fatal(err)
	}
}

// A review fix on a branch GitLab rebased since patrol pushed it goes onto the rebased tip alone, keeping what main brought.
func TestReplayAfterUnfollowedRebase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q -b main repos/x && cd repos/x && echo a > a && git add a && git commit -q -m base
git worktree add -q -b A-1 .claude/worktrees/A-1 main
cd .claude/worktrees/A-1 && echo f > f && git add f && git commit -q -m feat && git tag pushed
cd ../../.. && echo m > m && git add m && git commit -q -m main && git checkout -q -b rebased pushed && git rebase -q main
cd .claude/worktrees/A-1 && echo fix >> f && git commit -q -am fix`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	tk := New(p, db, session.New(p, db), nil, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db))
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	feat, _ := git(ctx, W, "rev-parse", "pushed")
	if args, rerr := tk.replay(ctx, "A-1", "x", "A-1", "rebased"); rerr != nil || args[len(args)-1] != strings.TrimSpace(feat) {
		t.Fatalf("replay with no tip of patrol's: %v %v", args, rerr)
	}

	sh(t, dir, "cd repos/x && git checkout -q -b rewritten main && echo g > f && git add f && git commit -q -m feat2")

	if _, err = tk.replay(ctx, "A-1", "x", "A-1", "rewritten"); !errors.Is(err, ErrForeignPush) {
		t.Fatalf("replayed onto a rewritten branch: %v", err)
	}

	tip, _ := git(ctx, W, "rev-parse", "pushed")
	if err = tk.Log(ctx, "A-1", "push", "x A-1 "+strings.TrimSpace(tip)); err != nil {
		t.Fatal(err)
	}

	replayOnto(t, tk, "rebased")

	if files, _ := git(ctx, W, "diff", "--name-only", "rebased", "HEAD"); strings.TrimSpace(files) != "f" {
		t.Fatalf("replay changes %q", files)
	}

	if args, rerr := tk.replay(ctx, "A-1", "x", "A-1", "rebased"); args != nil || rerr != nil {
		t.Fatalf("replay on the pushed tip: %v %v", args, rerr)
	}
}

// logPushed journals the tip A-1 holds as patrol's own push.
func logPushed(t *testing.T, tk *Tasks) {
	t.Helper()

	ctx := t.Context()

	tip, err := git(ctx, tk.Worktree("x", "A-1"), "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if err = tk.Log(ctx, "A-1", "push", "x A-1 "+strings.TrimSpace(tip)); err != nil {
		t.Fatal(err)
	}
}

// A requested rebase of a reviewed branch squashes onto origin default, not the pushed tip, and its push leases over the old tip.
func TestShipRequestedRebaseReviewMode(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLabDiscussions("opened", reviewerNote))
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	logPushed(t, tk)
	sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m two && git push -q origin main")

	if err := tk.RequestRebase(ctx, "x", "A-1"); err != nil {
		t.Fatal(err)
	}

	if _, _, moved, err := tk.SyncWorktree(ctx, "x", "A-1"); err != nil || !moved {
		t.Fatalf("sync: moved %v, %v", moved, err)
	}

	head, err := tk.Squash(ctx, "A-1", "x", "A-1", "s")
	if err != nil {
		t.Fatalf("squash: %v", err)
	}

	main := headOf(t, W, "origin/main")
	if parent := headOf(t, W, "HEAD~1"); parent != main || headOf(t, W, "HEAD") != strings.TrimSpace(head) {
		t.Fatalf("squash sits on %s, want origin main %s", parent, main)
	}

	if err = tk.Push(ctx, "A-1", "x", "A-1", ""); err != nil {
		t.Fatalf("push: %v", err)
	}

	wantPushed(t, tk, dir, head)
}

func wantPushed(t *testing.T, tk *Tasks, dir, head string) {
	t.Helper()

	if remote := headOf(t, filepath.Join(dir, "origin.git"), "A-1"); remote != strings.TrimSpace(head) {
		t.Fatalf("origin A-1 at %s, want %s", remote, head)
	}

	if asked, err := tk.rebaseRequested(t.Context(), "x", "A-1"); asked || err != nil {
		t.Fatalf("request after the push: %v, %v", asked, err)
	}
}

// A requested rebase leaves a tip someone else moved alone.
func TestPushRequestedRebaseForeignPush(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLabDiscussions("opened", reviewerNote))

	logPushed(t, tk)
	sh(t, dir, "cd repos/x && git checkout -q -b tmp origin/main && git commit -q --allow-empty -m theirs && git push -q -f origin tmp:A-1")

	if err := tk.RequestRebase(t.Context(), "x", "A-1"); err != nil {
		t.Fatal(err)
	}

	sh(t, tk.Worktree("x", "A-1"), "git commit -q --allow-empty -m again")

	if err := tk.Push(t.Context(), "A-1", "x", "A-1", ""); !errors.Is(err, ErrForeignPush) {
		t.Fatalf("push over a foreign tip: %v", err)
	}
}

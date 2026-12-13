package repositories

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/tracker"
)

// syncFixture is the module over a root repo and the checkout grp/svc cloned from a bare origin; other is a second
// clone of that origin.
func syncFixture(t *testing.T) (r *Repositories, svc, other string) {
	t.Helper()

	r, _ = reposRig(t)
	base := filepath.Dir(r.c.Paths.Repos)
	origin := filepath.Join(base, "origin.git")
	svc, other = filepath.Join(r.c.Paths.Repos, "grp", "svc"), filepath.Join(base, "other")

	newRepo(t, r.c.Paths.Root)
	mkdirs(t, filepath.Dir(svc))
	gitIn(t, base, "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, base, "clone", "-q", origin, svc)
	gitIn(t, svc, "commit", "-q", "--allow-empty", "-m", "base")
	gitIn(t, svc, "push", "-q", "origin", "main")
	gitIn(t, svc, "remote", "set-head", "origin", "main")
	gitIn(t, base, "clone", "-q", origin, other)

	return r, svc, other
}

// pushFrom commits on branch in other and pushes it to origin.
func pushFrom(t *testing.T, other, branch string) {
	t.Helper()

	gitIn(t, other, "checkout", "-q", "-B", branch)
	gitIn(t, other, "commit", "-q", "--allow-empty", "-m", "on "+branch)
	gitIn(t, other, "push", "-q", "origin", branch)
}

// refOf is what ref names in dir, empty when it names nothing.
func refOf(t *testing.T, dir, ref string) string {
	t.Helper()

	out, _ := exec.CommandContext(t.Context(), "git", "-C", dir, "rev-parse", "--verify", "-q", ref).Output()

	return strings.TrimSpace(string(out))
}

func TestRepoSyncCheckoutFastForwards(t *testing.T) {
	t.Parallel()

	r, svc, other := syncFixture(t)
	ctx := t.Context()

	pushFrom(t, other, "main")

	if err := r.refresh(ctx); err != nil {
		t.Fatal(err)
	}

	if err := r.syncPath(ctx, svc); err != nil {
		t.Fatal(err)
	}

	if got, want := refOf(t, svc, "HEAD"), refOf(t, other, "HEAD"); got != want {
		t.Errorf("HEAD %s, want origin's tip %s", got, want)
	}
}

// A checkout that is dirty, off its default branch or not a checkout at all is refused; one fixture serves the three.
func TestRepoSyncRefusals(t *testing.T) {
	t.Parallel()

	r, svc, other := syncFixture(t)
	ctx := t.Context()
	before := refOf(t, svc, "HEAD")

	if err := r.refresh(ctx); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{r.c.Paths.Root, filepath.Join(svc, "sub"), filepath.Join(r.c.Paths.Repos, "grp", "none"), ""} {
		if err := r.syncPath(ctx, path); err == nil {
			t.Errorf("%q was synced", path)
		}
	}

	pushFrom(t, other, "main")

	wip := filepath.Join(svc, "wip")
	if err := os.WriteFile(wip, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	wantRefused(t, r, svc, "dirty")

	if got := refOf(t, svc, "HEAD"); got != before {
		t.Errorf("HEAD moved to %s", got)
	}

	if err := os.Remove(wip); err != nil {
		t.Fatal(err)
	}

	gitIn(t, svc, "checkout", "-q", "-b", "side")

	wantRefused(t, r, svc, "off default")
}

// wantRefused refreshes the facts and wants syncPath of path to fail with a line holding line.
func wantRefused(t *testing.T, r *Repositories, path, line string) {
	t.Helper()

	if err := r.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := r.syncPath(t.Context(), path); err == nil || !strings.Contains(err.Error(), line) {
		t.Errorf("error %v, want the %s line", err, line)
	}
}

func TestRepoSyncRefusesOwnedWorktree(t *testing.T) {
	t.Parallel()

	r, svc, other := syncFixture(t)
	ctx := t.Context()
	wt := filepath.Join(svc, ".claude", "worktrees", "AB-1-api")

	gitIn(t, svc, "worktree", "add", "-q", "-b", "AB-1-api", wt)

	_, err := r.c.Tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindPart, Origin: "task:AB-1", Title: "svc", Task: "AB-1",
		Repo: "grp/svc", Branch: "AB-1-api"})
	if err != nil {
		t.Fatal(err)
	}

	pushFrom(t, other, "fresh")

	if err = r.refresh(ctx); err != nil {
		t.Fatal(err)
	}

	if err = r.syncPath(ctx, wt); err == nil {
		t.Error("a part's worktree was synced")
	}

	if got := refOf(t, svc, "refs/remotes/origin/fresh"); got != "" {
		t.Errorf("git fetched: origin/fresh is %s", got)
	}
}

func TestRepoSyncUnownedWorktree(t *testing.T) {
	t.Parallel()

	r, svc, other := syncFixture(t)
	ctx := t.Context()
	wt := filepath.Join(svc, ".claude", "worktrees", "W-1")

	gitIn(t, svc, "worktree", "add", "-q", "-b", "W-1", wt)
	pushFrom(t, other, "fresh")

	if err := r.refresh(ctx); err != nil {
		t.Fatal(err)
	}

	if err := r.syncPath(ctx, wt); err != nil {
		t.Fatal(err)
	}

	if refOf(t, wt, "refs/remotes/origin/fresh") == "" {
		t.Error("the worktree did not fetch origin")
	}
}

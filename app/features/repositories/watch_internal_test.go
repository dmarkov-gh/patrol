package repositories

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/proc"
	"patrol/internal/web"
)

// factOf is the board's fact of repo name.
func factOf(h *fakeHost, name string) (f web.RepoFact) {
	h.board.View(func(b *dashboard.Board) {
		for i := range b.RepoFacts {
			if b.RepoFacts[i].Repo == name {
				f = b.RepoFacts[i]
			}
		}
	})

	return f
}

// twoRepos is the module over a root repo and the checkouts grp/a and grp/b, read once.
func twoRepos(t *testing.T) (r *Repositories, h *fakeHost, a, b string) {
	t.Helper()

	r, h = reposRig(t)
	a, b = filepath.Join(r.c.Paths.Repos, "grp", "a"), filepath.Join(r.c.Paths.Repos, "grp", "b")

	newRepo(t, r.c.Paths.Root)
	newRepo(t, a)
	newRepo(t, b)

	if err := r.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}

	return r, h, a, b
}

func TestReadReposTimeoutPerRepo(t *testing.T) {
	t.Parallel()

	r, _ := reposRig(t)
	slow, fast := filepath.Join(r.c.Paths.Repos, "grp", "slow"), filepath.Join(r.c.Paths.Repos, "grp", "fast")

	newRepo(t, slow)
	newRepo(t, fast)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	fake := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\ncase \"$PWD $*\" in *grp/slow*) exec sleep 60;; esac\nexec " + realGit + " \"$@\"\n"

	if err = os.WriteFile(fake, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	r.readTimeout = time.Second

	facts := r.readRepos(proc.WithBinary(t.Context(), "git", fake), []string{"grp/slow", "grp/fast"}, nil, nil, nil, 0)

	if facts[0].Error == "" {
		t.Errorf("the hung repo has no error: %+v", facts[0])
	}

	if facts[1].Error != "" || facts[1].Branch != "main" {
		t.Errorf("the other repo = %+v, want read", facts[1])
	}
}

func TestRefreshReposTouchesOnlyNamed(t *testing.T) {
	t.Parallel()

	r, h, a, b := twoRepos(t)

	gitIn(t, a, "checkout", "-q", "-b", "side")
	gitIn(t, b, "checkout", "-q", "-b", "side")

	if err := r.refreshRepos(t.Context(), "grp/a"); err != nil {
		t.Fatal(err)
	}

	if got := factOf(h, "grp/a").Branch; got != "side" {
		t.Errorf("a on %q, want side", got)
	}

	if got := factOf(h, "grp/b").Branch; got != "main" {
		t.Errorf("b on %q, want its old fact main", got)
	}

	var names []string

	h.board.View(func(bd *dashboard.Board) {
		for i := range bd.RepoFacts {
			names = append(names, bd.RepoFacts[i].Repo)
		}
	})

	if want := []string{"patrol", "grp/a", "grp/b"}; !slices.Equal(names, want) {
		t.Errorf("repos %v, want %v", names, want)
	}
}

func TestRepoWatchRefreshesChangedRepoOnly(t *testing.T) {
	t.Parallel()

	r, h, a, b := twoRepos(t)
	ctx := t.Context()
	w := &repoWatch{seen: map[string]string{}, pending: map[string]string{}}

	r.watchStep(ctx, w)

	gitIn(t, a, "worktree", "add", "-q", "-b", "wt", filepath.Join(a, ".claude", "worktrees", "wt"))

	if err := os.WriteFile(filepath.Join(b, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	r.watchStep(ctx, w)

	if n := len(factOf(h, "grp/a").Worktrees); n != 0 {
		t.Fatalf("a re-read on the first step that saw the change: %d worktrees", n)
	}

	r.watchStep(ctx, w)

	if n := len(factOf(h, "grp/a").Worktrees); n != 1 {
		t.Errorf("a has %d worktrees after the change held, want 1", n)
	}

	if factOf(h, "grp/b").Dirty {
		t.Error("b was re-read")
	}

	before := fingerprint(a)

	gitIn(t, a, "worktree", "remove", "--force", filepath.Join(a, ".claude", "worktrees", "wt"))

	if fingerprint(a) == before {
		t.Error("removing a worktree left the stamp as it was")
	}
}

func TestRepoSyncCommandRefreshesOnlyItsRepo(t *testing.T) {
	t.Parallel()

	r, svc, other := syncFixture(t)

	h, ok := r.h.(*fakeHost)
	if !ok {
		t.Fatal("not a fakeHost")
	}

	newRepo(t, filepath.Join(r.c.Paths.Repos, "grp", "quiet"))
	pushFrom(t, other, "main")

	if err := r.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}

	quiet := filepath.Join(r.c.Paths.Repos, "grp", "quiet")
	gitIn(t, quiet, "checkout", "-q", "-b", "side")

	if err := command(t, r, CmdRepoSync, svc); err != nil {
		t.Fatal(err)
	}

	if got := factOf(h, "grp/svc").Behind; got != 0 {
		t.Errorf("svc is %d behind after its sync", got)
	}

	if got := factOf(h, "grp/quiet").Branch; got != "main" {
		t.Errorf("the other repo was re-read: on %q", got)
	}

	if ran := h.jobsRan(); len(ran) != 0 {
		t.Errorf("the command ran jobs %v", ran)
	}
}

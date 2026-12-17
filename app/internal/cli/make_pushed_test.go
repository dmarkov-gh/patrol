package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/app"
	"patrol/internal/card"
	"patrol/internal/devkube"
	"patrol/internal/proposal"
	"patrol/internal/tasks"
)

// pushedPart is a part of A-1 whose branch holds the old Makefile while the root checkout's main holds a new one; it
// returns the app, the worktree, the branch tip and the root's main commit.
func pushedPart(t *testing.T) (a *app.App, w, tip, mainSHA string) {
	t.Helper()

	ctx := t.Context()
	a = stewardApp(t, "")
	a.Paths.Repos = t.TempDir()
	a.Cards = card.New(&card.Config{}, a.Paths, a.DB)
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, a.Cards)
	a.Proposals = proposal.New(a.DB)

	root := filepath.Join(a.Paths.Repos, "svc", "core")
	ident := []string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}
	commit := func(msg string) {
		gitIn(t, root, append(slices.Clone(ident), "commit", "-q", "-am", msg)...)
	}

	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatal(err)
	}

	gitIn(t, root, "init", "-q", "-b", "main")
	putFile(t, filepath.Join(root, "Makefile"), "all:\n\t@true\n")
	gitIn(t, root, "add", "Makefile")
	commit("old")

	wt := a.Tasks.Worktree("svc/core", "b")
	gitIn(t, root, "worktree", "add", "-q", "-b", "b", wt)

	rev := func(ref string) string {
		out, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", ref).Output()
		if err != nil {
			t.Fatal(err)
		}

		return strings.TrimSpace(string(out))
	}

	tip = rev("b")

	putFile(t, filepath.Join(root, "Makefile"), "all:\n\t@true\nnew:\n")
	commit("new")

	if err := a.Cards.Create(ctx, &card.Card{Key: "A-1", Title: "t"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Tracker.EnsurePart(ctx, "A-1", "svc/core", "b"); err != nil {
		t.Fatal(err)
	}

	w, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}

	return a, w, tip, rev("main")
}

// vetMake is the check `patrol make` runs in w before it starts make, and the base it checks against.
func vetMake(t *testing.T, a *app.App, w string) (base string, err error) {
	t.Helper()

	ctx := t.Context()

	root, _, base, followed, applied, err := makeRoot(ctx, a, w)
	if err != nil {
		t.Fatal(err)
	}

	return base, devkube.CheckMakeRun(ctx, w, root, makeBase(ctx, root, base), makeBase(ctx, root, followed), applied)
}

// wantVet fails unless vetMake in w returns base and, when refused, an error naming "differs from".
func wantVet(t *testing.T, a *app.App, w, name, base string, refused bool) {
	t.Helper()

	got, err := vetMake(t, a, w)
	if got != base || refused != (err != nil) || refused && !strings.Contains(err.Error(), "differs from") {
		t.Fatalf("%s: base %q, err %v, want base %q, refused %t", name, got, err, base, refused)
	}
}

func TestMakePushedBranchTrustsLastPush(t *testing.T) {
	t.Parallel()

	a, w, tip, mainSHA := pushedPart(t)
	ctx := t.Context()

	wantVet(t, a, w, "no push, no base row", "", true)

	if err := a.Tasks.Log(ctx, "A-1", "push", "svc/core b "+tip); err != nil {
		t.Fatal(err)
	}

	wantVet(t, a, w, "pushed", tip, false)

	if _, err := a.DB.ExecContext(ctx, `INSERT INTO worktree_base (repo, branch, sha) VALUES ('svc/core', 'b', ?)`, mainSHA); err != nil {
		t.Fatal(err)
	}

	wantVet(t, a, w, "base row", mainSHA, true)
}

func TestMakeTrustsFollowedTip(t *testing.T) {
	t.Parallel()

	a, w, _, mainSHA := pushedPart(t)
	ctx := t.Context()
	ident := []string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "-am"}
	log := func(kind, sha string) {
		t.Helper()

		if err := a.Tasks.Log(ctx, "A-1", kind, "svc/core b "+sha); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := a.DB.ExecContext(ctx, `INSERT INTO worktree_base (repo, branch, sha) VALUES ('svc/core', 'b', ?)`, mainSHA); err != nil {
		t.Fatal(err)
	}

	putFile(t, filepath.Join(w, "Makefile"), "all:\n\t@echo theirs\n")
	gitIn(t, w, append(slices.Clone(ident), "theirs")...)

	out, err := exec.CommandContext(ctx, "git", "-C", w, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}

	theirs := strings.TrimSpace(string(out))
	gitIn(t, w, "update-ref", "refs/remotes/origin/b", theirs)

	wantVet(t, a, w, "local commit and moved ref", mainSHA, true)

	log("follow", theirs)
	wantVet(t, a, w, "followed", mainSHA, false)

	log("push", mainSHA)
	wantVet(t, a, w, "a later push", mainSHA, false)

	putFile(t, filepath.Join(w, "Makefile"), "all:\n\t@echo edited\n")
	wantVet(t, a, w, "edited after the follow", mainSHA, true)

	gitIn(t, w, append(slices.Clone(ident), "edited")...)
	gitIn(t, w, "update-ref", "refs/remotes/origin/b", "HEAD")
	wantVet(t, a, w, "edit committed", mainSHA, true)
}

func TestMakePushedBranchRefusesEditedMakefile(t *testing.T) {
	t.Parallel()

	a, w, tip, _ := pushedPart(t)

	if err := a.Tasks.Log(t.Context(), "A-1", "push", "svc/core b "+tip); err != nil {
		t.Fatal(err)
	}

	putFile(t, filepath.Join(w, "Makefile"), "all:\n\t@echo edited\n")

	wantVet(t, a, w, "edited Makefile", tip, true)
}

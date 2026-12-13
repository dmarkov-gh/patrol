package tasks

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/gitlab"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

const testMR = "https://gl.test/g/x/-/merge_requests/1"

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeGitLab answers in-process (the sandbox allows no listener): the user, no discussions, a merged MR and one version per head.
func fakeGitLab() *gitlab.Client {
	return fakeGitLabState("merged")
}

func fakeGitLabState(state string, heads ...string) *gitlab.Client {
	return fakeGitLabDiscussions(state, "[]", heads...)
}

// fakeGitLabDiscussions is fakeGitLabState with the MR's discussions given as JSON.
func fakeGitLabDiscussions(state, discussions string, heads ...string) *gitlab.Client {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/user"):
			_, _ = w.Write([]byte(`{"username":"me"}`))
		case strings.HasSuffix(r.URL.Path, "/versions"):
			vs := make([]string, 0, len(heads))
			for _, head := range heads {
				vs = append(vs, `{"head_commit_sha":"`+head+`"}`)
			}

			_, _ = w.Write([]byte("[" + strings.Join(vs, ",") + "]"))
		case strings.HasSuffix(r.URL.Path, "/merge_requests/1"):
			_, _ = w.Write([]byte(`{"state":"` + state + `"}`))
		case strings.HasSuffix(r.URL.Path, "/discussions"):
			_, _ = w.Write([]byte(discussions))
		default:
			_, _ = w.Write([]byte("[]"))
		}
	})

	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)

		return rec.Result(), nil
	})

	return gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})
}

// mrTasks is a repo x with origin, branch A-1 pushed with one commit touching f, and a card whose row has an MR.
func mrTasks(t *testing.T, gl *gitlab.Client) (mgr *Tasks, root string) {
	t.Helper()

	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && echo a > a && git add a && git commit -q -m base && git push -q origin main && git remote set-head origin main
git worktree add -q -b A-1 .claude/worktrees/A-1 main && cd .claude/worktrees/A-1 && echo f > f && git add f && git commit -q -m one && git push -q -u origin A-1`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk := New(p, db, session.New(p, db), gl, cards)

	row := card.Row{Repo: "x", Branch: "A-1", URL: testMR}
	if err := cards.Create(t.Context(), &card.Card{Key: "A-1", Title: "t", Worktrees: []card.Row{row}}, ""); err != nil {
		t.Fatal(err)
	}

	return tk, dir
}

// A merged branch purges when its local tip is a pre-rebase MR version, not when no version saw it.
func TestPurgeRowSeenVersion(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && echo a > a && git add a && git commit -q -m base && git push -q origin main && git remote set-head origin main
git checkout -q -b A-1 && echo f > f && git add f && git commit -q -m one && git push -q origin A-1
git checkout -q main && echo g > g && git add g && git commit -q -m squashed && git push -q origin main && git branch -q -D A-1
git checkout -q -b A-1 origin/A-1 && git commit -q --allow-empty -m local && git checkout -q main
git fetch -q origin && git update-ref -d refs/remotes/origin/A-1`)

	tip, err := git(t.Context(), filepath.Join(dir, "repos", "x"), "rev-parse", "A-1")
	if err != nil {
		t.Fatal(err)
	}

	row := card.Row{Repo: "x", Branch: "A-1", URL: testMR}

	for _, c := range []struct {
		state string
		heads []string
		kept  bool
	}{{"merged", []string{tip}, false}, {"merged", []string{"0000"}, true}, {"opened", []string{tip}, true}} {
		srv := fakeGitLabState(c.state, c.heads...)
		tk := &Tasks{paths: &paths.Paths{Repos: filepath.Join(dir, "repos")}, gitlab: srv}

		if _, why := tk.purgeRow(t.Context(), &row, true); (why != "") != c.kept {
			t.Errorf("%s MR, heads %v: why %q", c.state, c.heads, why)
		}
	}
}

// A merged row with a local commit no MR version saw names the post-merge commit and the forget command.
func TestReleaseBlockersNamesPostMergeCommit(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLabState("merged", "0000"))
	sh(t, filepath.Join(dir, "repos", "x", ".claude", "worktrees", "A-1"), `git commit -q --allow-empty -m late`)

	c := &card.Card{Key: "A-1", Done: []card.Row{{Repo: "x", Branch: "A-1", URL: testMR, State: card.Merged}}}

	why, _ := tk.purgeRows(t.Context(), "A-1", c, true)
	if len(why) != 1 || !strings.Contains(why[0], "made after its MR merged; no MR ships them") ||
		!strings.HasSuffix(why[0], "scripts/patrol worktree forget A-1 x A-1 --worktree") {
		t.Fatalf("merged: why %q", why)
	}

	tk.gitlab = fakeGitLabState("opened", "0000")

	why, _ = tk.purgeRows(t.Context(), "A-1", c, true)
	if len(why) != 1 || !strings.Contains(why[0], "has unpushed commits") || strings.Contains(why[0], "after its MR merged") {
		t.Fatalf("open: why %q", why)
	}
}

// A bare rebase-from licenses no lease, and a push waits for an unfinished rebase.
func TestPushLease(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	sh(t, dir, "cd repos/x && echo b > b && git add b && git commit -q -m other && git push -q origin main")

	tip, _ := git(ctx, W, "rev-parse", "HEAD")
	if err := tk.Log(ctx, "A-1", "rebase-from", "x A-1 "+tip); err != nil {
		t.Fatal(err)
	}

	sh(t, W, "git rebase -q origin/main")

	if err := tk.Push(ctx, "A-1", "x", "A-1", ""); !errors.Is(err, ErrForeignPush) {
		t.Fatalf("push on a bare rebase-from: %v", err)
	}
}

// A squash stopped on conflicts refuses a push.
func TestPushRefusesWhileRebasing(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLab())
	ctx := t.Context()

	sh(t, dir, "cd repos/x && echo other > f && git add f && git commit -q -m other && git push -q origin main")

	if _, err := tk.Squash(ctx, "A-1", "x", "A-1", "s"); !errors.Is(err, ErrConflict) {
		t.Fatalf("squash: %v", err)
	}

	if err := tk.Push(ctx, "A-1", "x", "A-1", ""); err == nil || !strings.Contains(err.Error(), "unfinished") {
		t.Fatalf("push mid-rebase: %v", err)
	}
}

// A squash stopped on conflicts refuses to go on until they are staged, then continues.
func TestSquashContinue(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	sh(t, dir, "cd repos/x && echo other > f && git add f && git commit -q -m other && git push -q origin main")

	if _, err := tk.Squash(ctx, "A-1", "x", "A-1", "s"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "f") {
		t.Fatalf("squash: %v", err)
	}

	if _, err := tk.Squash(ctx, "A-1", "x", "A-1", "s"); !errors.Is(err, ErrConflict) {
		t.Fatalf("rerun with conflicts left: %v", err)
	}

	sh(t, W, "echo resolved > f && git add f")

	head, err := tk.Squash(ctx, "A-1", "x", "A-1", "s")
	if err != nil {
		t.Fatalf("squash after resolving: %v", err)
	}

	if rebasing(ctx, W) || !ancestor(ctx, W, "origin/main", head) {
		t.Fatalf("squash not finished at %s", head)
	}
}

// A branch whose squashed head reached origin's default branch by hand is landed, not empty.
func TestSquashLanded(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	head, err := tk.Squash(ctx, "A-1", "x", "A-1", "s")
	if err != nil {
		t.Fatalf("squash: %v", err)
	}

	sh(t, W, "git push -q origin HEAD:main")

	_, err = tk.Squash(ctx, "A-1", "x", "A-1", "s")

	if landed, ok := errors.AsType[*LandedError](err); !ok || landed.SHA != strings.TrimSpace(head) {
		t.Fatalf("squash of a landed head: %v, want LandedError at %s", err, head)
	}

	if errors.Is(err, ErrNoCommits) {
		t.Errorf("landed head also reads as no commits: %v", err)
	}
}

// A head on the default branch that no squash of the branch made, and a branch cut from it, are nothing to ship.
func TestSquashNothingToShip(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	sh(t, W, "git push -q origin HEAD:main")

	if _, err := tk.Squash(ctx, "A-1", "x", "A-1", "s"); !errors.Is(err, ErrNoCommits) {
		t.Fatalf("squash of a foreign head on the default branch: %v, want ErrNoCommits", err)
	}

	sh(t, W, "git reset -q --hard HEAD~1 && git fetch -q origin && git reset -q --hard origin/main")

	if _, err := tk.Squash(ctx, "A-1", "x", "A-1", "s"); !errors.Is(err, ErrNoCommits) {
		t.Fatalf("squash of a fresh branch: %v, want ErrNoCommits", err)
	}
}

// A reviewed branch with nothing past the pushed tip of its open MR is pushed, not empty; any other empty branch is nothing to ship.
func TestSquashPushedToOpenMR(t *testing.T) {
	t.Parallel()

	const behind = "echo more > g && git add g && git commit -q -m more && git push -q && git reset -q --hard HEAD~1"

	for _, c := range []struct {
		name, state, setup string
		pushed             bool
	}{
		{"open MR", "opened", "", true},
		{"merged MR", "merged", "", false},
		{"closed MR", "closed", "", false},
		{"behind the tip of an open MR", "opened", behind, true},
		{"behind the tip of a merged MR", "merged", behind, false},
		{"no push", "opened", "git branch -q --unset-upstream && git reset -q --hard origin/main", false},
		{"fresh branch", "opened", "git fetch -q origin && git reset -q --hard origin/main", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			tk, _ := mrTasks(t, fakeGitLabDiscussions(c.state, reviewerNote))
			W := tk.Worktree("x", "A-1")

			if c.setup != "" {
				sh(t, W, c.setup)
			}

			tip, _ := git(t.Context(), W, "rev-parse", "@{u}")
			_, err := tk.Squash(t.Context(), "A-1", "x", "A-1", "s")

			p, ok := errors.AsType[*PushedError](err)
			if ok != c.pushed {
				t.Fatalf("squash: %v, want PushedError %v", err, c.pushed)
			}

			if c.pushed && (p.SHA != strings.TrimSpace(tip) || p.MR != testMR || errors.Is(err, ErrNoCommits)) {
				t.Errorf("squash: %+v, want the tip %s and the MR, not ErrNoCommits", p, tip)
			}

			if !c.pushed && !errors.Is(err, ErrNoCommits) {
				t.Errorf("squash: %v, want ErrNoCommits", err)
			}
		})
	}
}

func writeText(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// applyProposal proposes text for rel of worktree x A-1 and applies it as the page does.
func applyProposal(t *testing.T, tk *Tasks, rel, text string) (*proposal.Proposal, error) {
	t.Helper()

	ps := proposal.New(tk.db)

	p, err := ps.Add(t.Context(), &proposal.Draft{Task: "A-1", Author: "A-1", Target: proposal.Repo, Repo: "x",
		Branch: "A-1", Root: tk.Worktree("x", "A-1"), Path: rel, Why: "why", Data: []byte(text)})
	if err != nil {
		t.Fatal(err)
	}

	_, cur, err := proposal.Current(p.Root, p.Path)
	if err != nil {
		t.Fatal(err)
	}

	return ps.Apply(t.Context(), p.ID, cur, proposal.Hooks{Check: tk.CheckProposal, Commit: tk.CommitProposal})
}

// A proposal applied during a stopped squash rebase is only staged; the squash then completes.
func TestApplyDuringRebase(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	sh(t, dir, "cd repos/x && echo other > f && git add f && git commit -q -m other && git push -q origin main")

	if _, err := tk.Squash(ctx, "A-1", "x", "A-1", "s"); !errors.Is(err, ErrConflict) {
		t.Fatalf("squash: %v", err)
	}

	tip, _ := git(ctx, W, "rev-parse", "HEAD")

	p, err := applyProposal(t, tk, "f", "resolved\n")
	if err != nil || p.Note != "staged in the rebase" {
		t.Fatalf("apply: %+v %v", p, err)
	}

	stagedOnly(t, W, tip)

	head, err := tk.Squash(ctx, "A-1", "x", "A-1", "s")
	if err != nil {
		t.Fatal(err)
	}

	if rebasing(ctx, W) || !ancestor(ctx, W, "origin/main", head) {
		t.Fatalf("squash not finished at %s", head)
	}
}

func stagedOnly(t *testing.T, wt, tip string) {
	t.Helper()

	if now, _ := git(t.Context(), wt, "rev-parse", "HEAD"); now != tip || !rebasing(t.Context(), wt) {
		t.Fatalf("apply committed or ended the rebase: %s", now)
	}
}

// An applied proposal is one unsigned commit, and its hash is what patrol make trusts.
func TestApplyCommits(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")
	tip, _ := git(ctx, W, "rev-parse", "HEAD")

	p, err := applyProposal(t, tk, "Makefile", "a:\n\tone\n")
	if err != nil || p.Note != "committed" {
		t.Fatalf("apply: %+v %v", p, err)
	}

	if subj, _ := git(ctx, W, "log", "-1", "--format=%s"); subj != "Apply Makefile" {
		t.Fatalf("subject %q", subj)
	}

	if parent, _ := git(ctx, W, "rev-parse", "HEAD~1"); parent != tip {
		t.Fatal("not one commit")
	}

	got, err := proposal.New(tk.db).Applied(ctx, "A-1", "x", "A-1")
	if err != nil || !slices.Equal(got["Makefile"], []string{proposal.Sum([]byte("a:\n\tone\n"))}) {
		t.Fatalf("applied %v, %v", got, err)
	}
}

// An applied deletion is one commit without the file; a file already gone settles without a pathspec error.
func TestCommitProposalDeletes(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")
	ps := proposal.New(tk.db)

	if _, err := applyProposal(t, tk, "Makefile", "a:\n\tone\n"); err != nil {
		t.Fatal(err)
	}

	tip, _ := git(ctx, W, "rev-parse", "HEAD")

	del, err := ps.Add(ctx, &proposal.Draft{Task: "A-1", Author: "A-1", Target: proposal.Repo, Repo: "x", Branch: "A-1",
		Root: W, Path: "Makefile", Why: "why", Delete: true})
	if err != nil {
		t.Fatal(err)
	}

	_, cur, _ := proposal.Current(W, "Makefile")

	del, err = ps.Apply(ctx, del.ID, cur, proposal.Hooks{Check: tk.CheckProposal, Commit: tk.CommitProposal})
	if err != nil || del.Note != "committed" {
		t.Fatalf("apply: %+v %v", del, err)
	}

	if _, serr := os.Stat(filepath.Join(W, "Makefile")); !os.IsNotExist(serr) {
		t.Fatal("the file stays")
	}

	if parent, _ := git(ctx, W, "rev-parse", "HEAD~1"); parent != tip {
		t.Fatal("not one commit")
	}

	if out, _ := git(ctx, W, "ls-files", "Makefile"); out != "" {
		t.Fatalf("still tracked: %q", out)
	}

	if note, cerr := tk.CommitProposal(ctx, del); cerr != nil || note != "committed" {
		t.Fatalf("a file already gone: %q %v", note, cerr)
	}
}

const ignoredFile = ".claude/settings.json"

// ignoredTree is worktree x A-1 whose ignored dir .claude holds one force-added file.
func ignoredTree(t *testing.T) (mgr *Tasks, wt string) {
	t.Helper()

	tk, _ := mrTasks(t, fakeGitLab())
	wt = tk.Worktree("x", "A-1")

	sh(t, wt, `echo /.claude > .gitignore && mkdir -p .claude && echo old > .claude/settings.json
git add .gitignore && git add -f .claude/settings.json && git commit -q -m ignored`)

	return tk, wt
}

func TestApplyIgnoredTracked(t *testing.T) {
	t.Parallel()

	tk, wt := ignoredTree(t)

	for _, del := range []bool{false, true} {
		tip := gitOut(t, wt, "rev-parse", "HEAD")
		ps := proposal.New(tk.db)

		d := &proposal.Draft{Task: "A-1", Author: "A-1", Target: proposal.Repo, Repo: "x", Branch: "A-1", Root: wt,
			Path: ignoredFile, Why: "why", Delete: del}
		if !del {
			d.Data = []byte("new\n")
		}

		p, err := ps.Add(t.Context(), d)
		if err != nil {
			t.Fatal(err)
		}

		_, cur, _ := proposal.Current(wt, ignoredFile)

		p, err = ps.Apply(t.Context(), p.ID, cur, proposal.Hooks{Check: tk.CheckProposal, Commit: tk.CommitProposal})
		if err != nil || p.Note != "committed" {
			t.Fatalf("delete=%v: %+v %v", del, p, err)
		}

		if parent := gitOut(t, wt, "rev-parse", "HEAD~1"); parent != tip {
			t.Fatalf("delete=%v: not one commit", del)
		}

		if st := gitOut(t, wt, "status", "--porcelain", "--", ignoredFile); st != "" {
			t.Fatalf("delete=%v: status %q", del, st)
		}
	}
}

func TestApplyIgnoredNew(t *testing.T) {
	t.Parallel()

	tk, wt := ignoredTree(t)

	_, err := applyProposal(t, tk, ".claude/new.json", "{}\n")
	if err == nil || !strings.Contains(err.Error(), "ignored") {
		t.Fatalf("apply: %v", err)
	}

	if _, serr := os.Stat(filepath.Join(wt, ".claude", "new.json")); !os.IsNotExist(serr) {
		t.Fatal("the file stays")
	}

	if out := gitOut(t, wt, "ls-files", "--", ".claude/new.json"); out != "" {
		t.Fatalf("in the index: %q", out)
	}

	open, err := proposal.New(tk.db).List(t.Context(), proposal.Filter{Task: "A-1", States: []proposal.State{proposal.Open}})
	if err != nil || len(open) != 1 {
		t.Fatalf("open: %v %v", open, err)
	}
}

func TestApplyFailureKeepsIndex(t *testing.T) {
	t.Parallel()

	t.Run("hook", func(t *testing.T) {
		t.Parallel()

		tk, wt := ignoredTree(t)

		sh(t, wt, `echo staged > .claude/settings.json && git add -f .claude/settings.json && echo other > o && git add o
echo working > .claude/settings.json
msg=$(git rev-parse --path-format=absolute --git-path COMMIT_EDITMSG) && rm -f $msg && mkdir $msg`)

		failedApplyKeeps(t, tk, wt)
	})

	t.Run("unmerged", func(t *testing.T) {
		t.Parallel()

		tk, wt := ignoredTree(t)

		sh(t, wt, `git checkout -q -b side && echo theirs > .claude/settings.json && git commit -q -a -m theirs
git checkout -q A-1 && echo ours > .claude/settings.json && git commit -q -a -m ours
! git merge -q side >/dev/null`)

		failedApplyKeeps(t, tk, wt)
	})
}

// failedApplyKeeps holds that a failed apply leaves the whole index and the file as they were.
func failedApplyKeeps(t *testing.T, tk *Tasks, wt string) {
	t.Helper()

	index := gitOut(t, wt, "ls-files", "--stage")

	before, _, err := proposal.Current(wt, ignoredFile)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = applyProposal(t, tk, ignoredFile, "new\n"); err == nil {
		t.Fatal("applied")
	}

	if now := gitOut(t, wt, "ls-files", "--stage"); now != index {
		t.Fatalf("index:\n%s\nwant:\n%s", now, index)
	}

	if after, _, _ := proposal.Current(wt, ignoredFile); !bytes.Equal(after, before) {
		t.Fatalf("file %q, want %q", after, before)
	}
}

// Applying a `.gitlab-ci.yml` regenerates `.env` through `make env`.
func TestApplyCIRefreshesEnv(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	tk.SetWorktree(envWorktree())
	W := tk.Worktree("x", "A-1")

	writeText(t, filepath.Join(W, "Makefile"), "env:\n\tprintf generated > .env\n")

	envPath := filepath.Join(W, ".env")
	writeText(t, envPath, "hand")

	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(envPath, old, old); err != nil {
		t.Fatal(err)
	}

	if _, err := applyProposal(t, tk, ".gitlab-ci.yml", "ci\n"); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(envPath)
	if err != nil || string(data) != "generated" {
		t.Fatalf(".env = %q, %v; want generated", data, err)
	}
}

// A squashed row not pushed since freezes its worktree, except while a squash stops on conflicts there.
func TestFrozenWhileShipping(t *testing.T) {
	t.Parallel()

	tk, dir := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")
	frozen := func() bool { return Frozen(ctx, tk.db, "A-1", "x", "A-1", W) }

	if frozen() {
		t.Fatal("frozen before its squash")
	}

	if err := tk.Log(ctx, "A-1", "squash", "x A-1 abc"); err != nil {
		t.Fatal(err)
	}

	if !frozen() {
		t.Fatal("not frozen after its squash")
	}

	sh(t, dir, "cd repos/x && echo other > f && git add f && git commit -q -m other && git push -q origin main")

	if _, err := tk.Squash(ctx, "A-1", "x", "A-1", "s"); !errors.Is(err, ErrConflict) {
		t.Fatalf("squash: %v", err)
	}

	if frozen() {
		t.Fatal("frozen while conflicts wait")
	}

	if err := tk.Log(ctx, "A-1", "push", "x A-1 abc"); err != nil {
		t.Fatal(err)
	}

	if tk.Shipping(ctx, "A-1", "x", "A-1") {
		t.Fatal("shipping after its push")
	}
}

// A commit that fails after the soft reset leaves the branch at its old tip with a clean tree.
func TestSquashCommitFailureRestoresTip(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")
	tip, _ := git(ctx, W, "rev-parse", "HEAD")

	// A directory in the message file's place fails the commit.
	sh(t, W, `msg=$(git rev-parse --path-format=absolute --git-path COMMIT_EDITMSG) && rm -f $msg && mkdir $msg`)

	if _, err := squashCommit(ctx, W, "main", "s"); err == nil {
		t.Fatal("squash passed with a failing commit")
	}

	if now, _ := git(ctx, W, "rev-parse", "HEAD"); now != tip {
		t.Errorf("HEAD %s, want the old tip %s", now, tip)
	}

	if out, _ := git(ctx, W, "status", "--porcelain"); out != "" {
		t.Errorf("tree not clean: %s", out)
	}
}

// A squash a restart cut off after its reset leaves the change staged on the base; the next squash puts the tip back
// and ships.
func TestSquashCutAfterResetRestores(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")
	tip, _ := git(ctx, W, "rev-parse", "HEAD")

	sh(t, W, "git update-ref "+squashTip+" HEAD && git reset -q --soft main")

	if _, err := tk.Squash(ctx, "A-1", "x", "A-1", "s"); err != nil {
		t.Fatalf("squash after a cut-off one: %v", err)
	}

	if out, _ := git(ctx, W, "status", "--porcelain"); out != "" {
		t.Errorf("tree not clean: %s", out)
	}

	if diff, _ := git(ctx, W, "diff", strings.TrimSpace(tip), "HEAD"); diff != "" {
		t.Errorf("the squash lost the change of %s: %s", tip, diff)
	}

	if _, err := git(ctx, W, "rev-parse", "--verify", "--quiet", squashTip); err == nil {
		t.Error("the saved tip stayed")
	}
}

// noMRTasks is a repo x with origin and main, a local-only branch B-1 with one commit touching f, and a card row without an MR.
func noMRTasks(t *testing.T) (mgr *Tasks, root string) {
	t.Helper()

	dir := t.TempDir()
	sh(t, dir, `git init -q --bare -b main origin.git
git clone -q origin.git repos/x 2>/dev/null
cd repos/x && echo a > a && git add a && git commit -q -m base && git push -q origin main && git remote set-head origin main
git worktree add -q -b B-1 .claude/worktrees/B-1 main && cd .claude/worktrees/B-1 && echo f > f && git add f && git commit -q -m one`)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	cards := card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
	tk := New(p, db, session.New(p, db), nil, cards)

	row := card.Row{Repo: "x", Branch: "B-1"}
	if err := cards.Create(t.Context(), &card.Card{Key: "B-1", Title: "t", Worktrees: []card.Row{row}}, ""); err != nil {
		t.Fatal(err)
	}

	return tk, dir
}

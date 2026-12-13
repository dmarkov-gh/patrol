package lane

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/checkout/lane/lanetest"
	"patrol/internal/gate"
	"patrol/internal/proc"
)

func cpRefused(t *testing.T, wt, sha, want string) {
	t.Helper()

	cpRefusedWith(t, wt, sha, false, want)
}

func cpRefusedWith(t *testing.T, wt, sha string, skip bool, want string) {
	t.Helper()

	head := lanetest.Git(t, wt, "rev-parse", "HEAD")

	_, err := CherryPick(t.Context(), wt, sha, skip, gate.DefaultConfig().ProtectedPath)
	if !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), want) {
		t.Errorf("%q: %v, want a usage refusal naming %q", sha, err, want)
	}

	if got := lanetest.Git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Errorf("%q: HEAD moved to %s", sha, got)
	}

	if st := lanetest.Git(t, wt, "status", "--porcelain"); st != "" {
		t.Errorf("%q: tree changed: %s", sha, st)
	}
}

func TestWorktreeCherryPickClean(t *testing.T) {
	cfg := filepath.Join(lanetest.Dir(t), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = /nonexistent/gpg\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", cfg)

	repo, wt := lanetest.Repo(t)
	sha := lanetest.Side(t, repo, "side", "add b", map[string]string{"b.txt": "b\n"})

	lines, err := CherryPick(t.Context(), wt, sha, true, gate.DefaultConfig().ProtectedPath)
	if err != nil {
		t.Fatal(err)
	}

	if len(lines) != 1 || !strings.HasSuffix(lines[0], " add b") {
		t.Errorf("lines %q, want the short sha and subject", lines)
	}

	if n := lanetest.Git(t, wt, "rev-list", "--count", "main..HEAD"); n != "1" {
		t.Errorf("%s new commits, want 1", n)
	}

	if got := lanetest.Git(t, wt, "log", "-1", "--format=%an <%ae>|%s"); got != "Alice <alice@example.com>|add b" {
		t.Errorf("author and subject %q", got)
	}

	if body := lanetest.Git(t, wt, "log", "-1", "--format=%B"); !strings.Contains(body, "(cherry picked from commit "+sha+")") {
		t.Errorf("no -x trailer: %q", body)
	}

	if sig := lanetest.Git(t, wt, "log", "-1", "--format=%G?"); sig != "N" {
		t.Errorf("signature status %q, want N", sig)
	}

	if st := lanetest.Git(t, wt, "status", "--porcelain"); st != "" {
		t.Errorf("tree not clean: %s", st)
	}
}

func TestWorktreeCherryPickConflict(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)
	sha := lanetest.Side(t, repo, "side", "side a", map[string]string{"a.txt": "side\n"})

	lanetest.Commit(t, wt, "part a", map[string]string{"a.txt": "part\n"})

	head := lanetest.Git(t, wt, "rev-parse", "HEAD")

	lines, err := CherryPick(t.Context(), wt, sha, false, gate.DefaultConfig().ProtectedPath)
	if !errors.Is(err, errCherryConflict) || errors.Is(err, ErrUsage) {
		t.Fatalf("err %v, want a conflict that is no usage error", err)
	}

	if !strings.Contains(strings.Join(lines, "\n"), "a.txt") || !strings.Contains(strings.Join(lines, "\n"), "git commit") {
		t.Errorf("lines %q name neither the file nor the next step", lines)
	}

	if got := lanetest.Git(t, wt, "diff", "--name-only", "--diff-filter=U"); got != "a.txt" {
		t.Errorf("unmerged %q, want a.txt", got)
	}

	if data, rerr := os.ReadFile(filepath.Join(wt, "a.txt")); rerr != nil || !strings.Contains(string(data), "<<<<<<<") {
		t.Errorf("no markers: %q, %v", data, rerr)
	}

	cpNoPickState(t, wt)

	if got := lanetest.Git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}

	cpResolve(t, wt)
}

// cpNoPickState fails when wt's git dir holds a cherry-pick state or a merge message.
func cpNoPickState(t *testing.T, wt string) {
	t.Helper()

	for _, state := range []string{"CHERRY_PICK_HEAD", "MERGE_MSG"} {
		if p := lanetest.Git(t, wt, "rev-parse", "--path-format=absolute", "--git-path", state); lanetest.FileExists(p) {
			t.Errorf("%s is left", p)
		}
	}
}

// cpResolve finishes a conflicted pick as the coder does: write the file, git add, git commit.
func cpResolve(t *testing.T, wt string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("merged\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	lanetest.Git(t, wt, "add", "--", "a.txt")
	lanetest.Git(t, wt, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "resolved")

	if st := lanetest.Git(t, wt, "status", "--porcelain"); st != "" {
		t.Errorf("tree not clean after the commit: %s", st)
	}
}

func TestWorktreeCherryPickRefusesDirty(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)
	sha := lanetest.Side(t, repo, "side", "add b", map[string]string{"b.txt": "b\n"})

	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	head := lanetest.Git(t, wt, "rev-parse", "HEAD")

	if _, err := CherryPick(t.Context(), wt, sha, false, gate.DefaultConfig().ProtectedPath); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), "dirty") {
		t.Errorf("dirty tree: %v, want a usage refusal", err)
	}

	if got := lanetest.Git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}

	lanetest.Git(t, wt, "checkout", "-q", "--", "a.txt")

	lanetest.Git(t, wt, "-c", "commit.gpgsign=false", "merge", "-q", "--no-commit", "--no-ff", "side")

	if _, err := CherryPick(t.Context(), wt, sha, false, gate.DefaultConfig().ProtectedPath); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), "MERGE_HEAD") {
		t.Errorf("merge in progress: %v, want a usage refusal", err)
	}

	if got := lanetest.Git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}
}

func TestWorktreeCherryPickRefusesProtected(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)

	for i, p := range []string{"Makefile", "a.mk", ".gitlab-ci.yml", "CLAUDE.md", ".claude/x", "sub/dir/Makefile"} {
		sha := lanetest.Side(t, repo, "p"+string(rune('a'+i)), "touch "+p, map[string]string{"ok.txt": "ok\n", p: "x\n"})

		cpRefused(t, wt, sha, p)
		cpRefused(t, wt, sha, "--skip-protected")
	}

	both := lanetest.Side(t, repo, "both", "two protected", map[string]string{"ok.txt": "ok\n", "Makefile": "x\n", ".claude/x": "x\n"})
	cpRefused(t, wt, both, ".claude/x, Makefile")

	only := lanetest.Side(t, repo, "only", "protected only", map[string]string{"Makefile": "x\n"})
	cpRefusedWith(t, wt, only, true, "nothing to apply")
}

func TestCherryPickLaneProtected(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)
	sha := lanetest.Side(t, repo, "side", "side a", map[string]string{"local/x": "x\n", "a.txt": "side\n"})
	head := lanetest.Git(t, wt, "rev-parse", "HEAD")

	if _, err := CherryPick(t.Context(), wt, sha, false, gate.DefaultConfig().LaneHeld); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), "local/x") {
		t.Errorf("lane: %v, want a usage refusal naming local/x", err)
	}

	if got := lanetest.Git(t, wt, "rev-parse", "HEAD"); got != head || lanetest.FileExists(filepath.Join(wt, "local", "x")) {
		t.Errorf("a refusal changed the lane, HEAD %s", got)
	}

	lines, err := CherryPick(t.Context(), wt, sha, true, gate.DefaultConfig().LaneHeld)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(strings.Join(lines, "\n"), "left as in HEAD: local/x") || lanetest.FileExists(filepath.Join(wt, "local", "x")) {
		t.Errorf("local/x is not skipped: %q", lines)
	}

	lanetest.Picked(t, wt, sha)

	lanetest.Git(t, wt, "reset", "-q", "--hard", head)

	if _, err = CherryPick(t.Context(), wt, sha, false, gate.DefaultConfig().ProtectedPath); err != nil || !lanetest.FileExists(filepath.Join(wt, "local", "x")) {
		t.Errorf("part: %v, want local/x applied", err)
	}
}

// cpSkipped checks that lines name both skipped paths and that HEAD, the index and the tree of wt keep them.
func cpSkipped(t *testing.T, wt string, lines []string) {
	t.Helper()

	for _, p := range []string{".claude/rules/a.md", "Makefile"} {
		if !strings.Contains(strings.Join(lines, "\n"), "left as in HEAD: "+p) {
			t.Errorf("lines %q do not name %s", lines, p)
		}
	}

	if st := lanetest.Git(t, wt, "status", "--porcelain", "--", ".claude", "Makefile"); st != "" {
		t.Errorf("protected paths changed: %s", st)
	}

	if got := lanetest.Git(t, wt, "show", "HEAD:.claude/rules/a.md"); got != "old" {
		t.Errorf("protected file in HEAD %q", got)
	}

	if lanetest.FileExists(filepath.Join(wt, "Makefile")) {
		t.Error("the added protected file is in the tree")
	}
}

func TestWorktreeCherryPickSkipProtected(t *testing.T) {
	t.Parallel()

	wt, sha := lanetest.Protected(t)

	lines, err := CherryPick(t.Context(), wt, sha, true, gate.DefaultConfig().ProtectedPath)
	if err != nil {
		t.Fatal(err)
	}

	cpSkipped(t, wt, lines)
	lanetest.Picked(t, wt, sha)

	if st := lanetest.Git(t, wt, "status", "--porcelain"); st != "" {
		t.Errorf("tree not clean: %s", st)
	}
}

func TestWorktreeCherryPickSkipProtectedConflict(t *testing.T) {
	t.Parallel()

	wt, sha := lanetest.Protected(t)
	lanetest.Commit(t, wt, "part a", map[string]string{"a.txt": "part\n"})

	lines, err := CherryPick(t.Context(), wt, sha, true, gate.DefaultConfig().ProtectedPath)
	if !errors.Is(err, errCherryConflict) {
		t.Fatalf("err %v, want a conflict", err)
	}

	cpSkipped(t, wt, lines)

	if got := lanetest.Git(t, wt, "status", "--porcelain"); got != "UU a.txt" {
		t.Errorf("status %q, want only a.txt unmerged", got)
	}

	_, commit, ok := strings.Cut(lines[len(lines)-1], "git commit -C ")
	if !ok {
		t.Fatalf("lines %q name no commit command", lines)
	}

	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("merged\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	lanetest.Git(t, wt, "add", "--", "a.txt")
	lanetest.Git(t, wt, "-c", "commit.gpgsign=false", "commit", "-q", "-C", commit)
	lanetest.Picked(t, wt, sha)
}

func TestWorktreeCherryPickRefusesMergeAndAncestor(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)

	one := lanetest.Side(t, repo, "one", "one", map[string]string{"one.txt": "1\n"})
	two := lanetest.Side(t, repo, "two", "two", map[string]string{"two.txt": "2\n"})

	lanetest.Git(t, repo, "checkout", "-q", "one")
	lanetest.Git(t, repo, "-c", "commit.gpgsign=false", "merge", "-q", "--no-ff", "-m", "merge two", "two")

	merge := lanetest.Git(t, repo, "rev-parse", "HEAD")

	lanetest.Git(t, repo, "checkout", "-q", "main")

	cpRefused(t, wt, merge, "merge commit")
	cpRefused(t, wt, lanetest.Git(t, repo, "rev-parse", "HEAD^{tree}"), "not a commit")
	cpRefused(t, wt, "no-such-ref", "not a commit")
	cpRefused(t, wt, "--abort", "not a commit")
	cpRefused(t, wt, "", "not a commit")
	cpRefused(t, wt, "main", "already in HEAD")
	cpRefusedWith(t, wt, merge, true, "merge commit")
	cpRefusedWith(t, wt, "main", true, "already in HEAD")

	if _, err := CherryPick(t.Context(), wt, one, false, gate.DefaultConfig().ProtectedPath); err != nil {
		t.Fatal(err)
	}

	cpRefused(t, wt, "HEAD", "already in HEAD")

	// The picked copy is a new commit, so a second pick of `one` is git's empty pick: aborted, nothing left behind.
	head := lanetest.Git(t, wt, "rev-parse", "HEAD")

	if _, err := CherryPick(t.Context(), wt, one, false, gate.DefaultConfig().ProtectedPath); err == nil || errors.Is(err, ErrUsage) || errors.Is(err, errCherryConflict) {
		t.Errorf("second pick: %v, want git's own failure", err)
	}

	if got := lanetest.Git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}

	if st := lanetest.Git(t, wt, "status", "--porcelain"); st != "" {
		t.Errorf("tree not clean: %s", st)
	}

	if p := lanetest.Git(t, wt, "rev-parse", "--path-format=absolute", "--git-path", "CHERRY_PICK_HEAD"); lanetest.FileExists(p) {
		t.Errorf("%s is left", p)
	}

	if _, err := CherryPick(t.Context(), wt, two, false, gate.DefaultConfig().ProtectedPath); err != nil {
		t.Fatal(err)
	}
}

// A pick case: plain, with a protected path skipped, or conflicting with HEAD.
const (
	pickClean = iota
	pickSkip
	pickConflict
)

// probePick is a worktree whose main holds d/keep and d/n under the swap filter, a side commit changing d/n (and a
// Makefile for pickSkip), and the targets of swapLane, ignored.
func probePick(t *testing.T, kind int) (wt, sha string, targets []string) {
	t.Helper()

	repo, wt := lanetest.Repo(t)
	wt = evalPrefix(wt)

	lanetest.Commit(t, repo, "probe", map[string]string{".gitattributes": "d/n filter=swap\n", ".gitignore": ".claude/\nsub/\n",
		"d/keep": "k\n", "d/n": "base\n"})
	lanetest.Git(t, wt, "merge", "-q", "--ff-only", "main")

	files := map[string]string{"d/n": "side\n"}
	if kind == pickSkip {
		files["Makefile"] = "x\n"
	}

	sha = lanetest.Side(t, repo, "side", "side n", files)

	if kind == pickConflict {
		lanetest.Commit(t, wt, "part n", map[string]string{"d/n": "part\n"})
	}

	targets = []string{lanetest.Dir(t), filepath.Join(wt, ".claude"), filepath.Join(wt, "sub", ".git")}
	for _, dir := range targets {
		lanetest.Content(t, filepath.Join(dir, "f"), "secret\n", 0o600)
	}

	return wt, sha, targets
}

// pickSwapResult fails unless a swapped parent was refused with HEAD and the index as before, and a swapped leaf
// was replaced by the picked file.
func pickSwapResult(t *testing.T, wt, swapped, head, index string, kind int, err error) {
	t.Helper()

	if !strings.Contains(swapped, "/") {
		if !errors.Is(err, ErrUsage) {
			t.Errorf("%s swapped: %v, want a usage refusal", swapped, err)
		}

		if got, idx := lanetest.Git(t, wt, "rev-parse", "HEAD"), lanetest.Index(t, wt); got != head || idx != index {
			t.Errorf("a refusal changed HEAD %s or the index %q", got, idx)
		}

		return
	}

	if want := kind == pickConflict; errors.Is(err, errCherryConflict) != want || (!want && err != nil) {
		t.Errorf("%s swapped: %v", swapped, err)
	}

	if fi, lerr := os.Lstat(filepath.Join(wt, "d", "n")); lerr != nil || !fi.Mode().IsRegular() {
		t.Errorf("%s swapped: %v, %v, want d/n written as a file", swapped, fi, lerr)
	}
}

// swapMatrix runs run as a parallel subtest per pick kind, swapped path and probePick target.
func swapMatrix(t *testing.T, run func(t *testing.T, kind int, swapped string, target int)) {
	t.Helper()

	for _, kind := range []int{pickClean, pickSkip, pickConflict} {
		for _, swapped := range []string{"d", "d/n"} {
			for i := range 3 {
				t.Run(fmt.Sprintf("%d-%s-%d", kind, strings.ReplaceAll(swapped, "/", "_"), i), func(t *testing.T) {
					t.Parallel()
					run(t, kind, swapped, i)
				})
			}
		}
	}
}

func TestWorktreeCherryPickSwapped(t *testing.T) {
	t.Parallel()

	swapMatrix(t, func(t *testing.T, kind int, swapped string, target int) {
		t.Helper()

		wt, sha, targets := probePick(t, kind)

		oid, skipped, err := checkCherryPick(t.Context(), wt, sha, kind == pickSkip, gate.DefaultConfig().ProtectedPath)
		if err != nil {
			t.Fatal(err)
		}

		root, head, index := laneRoot(t, wt), lanetest.Git(t, wt, "rev-parse", "HEAD"), lanetest.Index(t, wt)
		swapLink(t, filepath.Join(wt, swapped), probeTarget(swapped, targets[target]))

		_, err = pickChecked(t.Context(), root, wt, oid, skipped, gate.DefaultConfig().ProtectedPath)
		pickSwapResult(t, wt, swapped, head, index, kind, err)
		swapKept(t, targets[target])
	})
}

func TestWorktreeCherryPickSwappedInGit(t *testing.T) {
	t.Parallel()

	swapMatrix(t, func(t *testing.T, kind int, swapped string, target int) {
		t.Helper()

		wt, sha, targets := probePick(t, kind)
		head, index := lanetest.Git(t, wt, "rev-parse", "HEAD"), lanetest.Index(t, wt)
		fired, cfg := smudgeSwap(t, filepath.Join(wt, swapped), probeTarget(swapped, targets[target]),
			filepath.Join(wt, "d", "n"))
		ctx := proc.WithGitEnv(t.Context(), "GIT_CONFIG_GLOBAL="+cfg)

		_, err := CherryPick(ctx, wt, sha, kind == pickSkip, gate.DefaultConfig().ProtectedPath)

		swapFired(t, fired, "side")
		pickSwapResult(t, wt, swapped, head, index, kind, err)
		swapKept(t, targets[target])
	})
}

// cpEntriesSide commits on side, off main of repo, a rename, a delete emptying its parents, a mode change, typechanges
// both ways, a symlink, a gitlink, converted files and a file an ignored one is in the way of.
func cpEntriesSide(t *testing.T, repo string) string {
	t.Helper()

	lanetest.Git(t, repo, "checkout", "-q", "-b", "side", "main")
	lanetest.Git(t, repo, "mv", "old.txt", "new.txt")
	lanetest.Git(t, repo, "rm", "-q", "-r", "--", "gone", "td", "dt")
	lanetest.Git(t, repo, "update-index", "--chmod=+x", "m.sh")

	for name, data := range map[string]string{"td/f": "td\n", "dt": "dt\n", "crlf.txt": "a\nb\n", "up.txt": "up\n",
		"ign.log": "picked\n"} {
		lanetest.Content(t, filepath.Join(repo, name), data, 0o600)
	}

	if err := os.Symlink("a.txt", filepath.Join(repo, "ln")); err != nil {
		t.Fatal(err)
	}

	lanetest.Git(t, repo, "add", "-f", "--", "td/f", "dt", "crlf.txt", "up.txt", "ign.log", "ln")
	lanetest.Git(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+lanetest.Git(t, repo, "rev-parse", "main")+",sub2")
	lanetest.Git(t, repo, "-c", "commit.gpgsign=false", "commit", "-q", "--author", "Alice <alice@example.com>",
		"-m", "side all\n\nbody\n\nSigned-off-by: A <a@b>")

	sha := lanetest.Git(t, repo, "rev-parse", "HEAD")
	lanetest.Git(t, repo, "checkout", "-q", "-f", "main")

	return sha
}

func TestWorktreeCherryPickKeepsEntries(t *testing.T) {
	repo, wt := lanetest.Repo(t)
	lanetest.Commit(t, repo, "entries", map[string]string{"old.txt": strings.Repeat("a line of the old file\n", 10),
		"gone/x/f": "f\n", "m.sh": "m\n", "td": "td\n", "dt/f": "dt\n", ".gitignore": "*.log\n",
		".gitattributes": "crlf.txt text eol=crlf\nup.txt filter=up\n"})
	lanetest.Git(t, wt, "merge", "-q", "--ff-only", "main")
	lanetest.Content(t, filepath.Join(wt, "ign.log"), "mine\n", 0o600)

	sha := cpEntriesSide(t, repo)

	cfg := filepath.Join(lanetest.Dir(t), "gitconfig")
	lanetest.Content(t, cfg, "[filter \"up\"]\n\tsmudge = tr a-z A-Z\n\tclean = tr A-Z a-z\n", 0o600)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)

	if _, err := CherryPick(t.Context(), wt, sha, false, gate.DefaultConfig().ProtectedPath); err != nil {
		t.Fatal(err)
	}

	if got, want := lanetest.Git(t, wt, "rev-parse", "HEAD^{tree}"), lanetest.Git(t, wt, "rev-parse", sha+"^{tree}"); got != want {
		t.Errorf("tree %s, want %s", got, want)
	}

	if st := lanetest.Git(t, wt, "status", "--porcelain"); st != "" {
		t.Errorf("tree not clean: %s", st)
	}

	want := "side all\n\nbody\n\nSigned-off-by: A <a@b>\n(cherry picked from commit " + sha + ")"
	if got := lanetest.Git(t, wt, "log", "-1", "--format=%an|%B"); got != "Alice|"+want {
		t.Errorf("commit %q, want Alice|%q", got, want)
	}

	cpEntriesOnDisk(t, wt)
}

// cpEntriesOnDisk fails unless wt holds what cpEntriesSide committed.
func cpEntriesOnDisk(t *testing.T, wt string) {
	t.Helper()

	for _, gone := range []string{"old.txt", "gone"} {
		if lanetest.FileExists(filepath.Join(wt, gone)) {
			t.Errorf("%s is left", gone)
		}
	}

	for name, data := range map[string]string{"td/f": "td\n", "dt": "dt\n", "crlf.txt": "a\r\nb\r\n", "up.txt": "UP\n",
		"ign.log": "picked\n", "new.txt": strings.Repeat("a line of the old file\n", 10)} {
		laneHolds(t, filepath.Join(wt, name), data)
	}

	if lanetest.FileMode(t, filepath.Join(wt, "m.sh")).Perm()&0o100 == 0 {
		t.Error("m.sh has no exec bit")
	}

	if got, err := os.Readlink(filepath.Join(wt, "ln")); err != nil || got != "a.txt" {
		t.Errorf("ln links to %q, %v", got, err)
	}

	if fi, err := os.Lstat(filepath.Join(wt, "sub2")); err != nil || !fi.IsDir() {
		t.Errorf("gitlink sub2: %v, %v", fi, err)
	}
}

func TestWorktreeCherryPickRefusesHeldMergePath(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)
	body := strings.Repeat("a line of the rules\n", 10)
	lanetest.Commit(t, repo, "rules", map[string]string{"x.txt": body})
	lanetest.Git(t, wt, "merge", "-q", "--ff-only", "main")

	if err := os.MkdirAll(filepath.Join(wt, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}

	lanetest.Git(t, wt, "mv", "x.txt", ".claude/x.txt")
	lanetest.Git(t, wt, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "move to rules")

	sha := lanetest.Side(t, repo, "side", "side x", map[string]string{"x.txt": strings.Replace(body, "a line", "one line", 1)})
	head := lanetest.Git(t, wt, "rev-parse", "HEAD")

	_, err := CherryPick(t.Context(), wt, sha, false, gate.DefaultConfig().ProtectedPath)
	if !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), ".claude/x.txt") {
		t.Errorf("err %v, want a usage refusal naming .claude/x.txt", err)
	}

	if got := lanetest.Git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}

	if st := lanetest.Git(t, wt, "status", "--porcelain"); st != "" {
		t.Errorf("tree changed: %s", st)
	}

	laneHolds(t, filepath.Join(wt, ".claude", "x.txt"), body)
}

package lane

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/checkout/lane/lanetest"
	"patrol/internal/gate"
	"patrol/internal/proc"
	"patrol/internal/testkit"
)

// laneRepo is a worktree holding the committed a.go and app/b.go.
func laneRepo(t *testing.T) (repo, lane string) {
	t.Helper()

	repo, lane = lanetest.Repo(t)
	lanetest.Commit(t, lane, "files", map[string]string{"a.go": "a\n", "app/b.go": "b\n"})

	return repo, lane
}

func TestLaneRemoveTrackedAndStaged(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lanetest.Write(t, lane, "new.go")
	lanetest.Git(t, lane, "add", "--", "new.go")

	lines, err := Remove(t.Context(), gate.DefaultConfig(), lane, []string{"a.go", filepath.Join(lane, "new.go"), "a.go"})
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(lines, "|"); got != "removed a.go|removed new.go" {
		t.Errorf("lines %q", got)
	}

	for _, f := range []string{"a.go", "new.go"} {
		if lanetest.FileExists(filepath.Join(lane, f)) {
			t.Errorf("%s is on disk", f)
		}
	}

	if got := lanetest.Git(t, lane, "ls-files", "--", "a.go", "new.go"); got != "" {
		t.Errorf("index holds %q", got)
	}

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != "D  a.go" {
		t.Errorf("status %q", got)
	}

	laneRemovesGoneAndPrunes(t, lane)
}

// laneRemovesGoneAndPrunes removes a file gone with its directory and one whose parents it empties.
func laneRemovesGoneAndPrunes(t *testing.T, lane string) {
	t.Helper()

	lanetest.Commit(t, lane, "deep", map[string]string{"gone/x/f": "f\n", "deep/x/y/f": "f\n", "deep/keep": "k\n"})
	laneDelete(t, lane, "gone")

	if _, err := Remove(t.Context(), gate.DefaultConfig(), lane, []string{"gone/x/f", "deep/x/y/f"}); err != nil {
		t.Fatal(err)
	}

	if got := lanetest.Git(t, lane, "ls-files", "--", "gone", "deep"); got != "deep/keep" {
		t.Errorf("index holds %q", got)
	}

	if lanetest.FileExists(filepath.Join(lane, "deep", "x")) || !lanetest.FileExists(filepath.Join(lane, "deep", "keep")) {
		t.Error("only the emptied parents of deep/x/y/f are to be removed")
	}
}

func TestLaneRemoveSwapped(t *testing.T) {
	t.Parallel()

	for _, indexed := range []bool{false, true} {
		swapEach(t, func(t *testing.T, lane string) func() error {
			t.Helper()

			if indexed {
				lanetest.Git(t, lane, "add", "--", "d/f")
			}

			files, err := removable(t.Context(), gate.DefaultConfig(), lane, []string{"a.go", "d/f"})
			if err != nil {
				t.Fatal(err)
			}

			root, before := laneRoot(t, lane), lanetest.Index(t, lane)

			return func() error {
				_, err := removeChecked(t.Context(), root, lane, files)

				switch {
				case err != nil:
					if got := lanetest.Index(t, lane); got != before || !lanetest.FileExists(filepath.Join(lane, "a.go")) {
						t.Errorf("a refusal changed the lane: index %q, was %q", got, before)
					}
				default:
					if _, serr := os.Lstat(filepath.Join(lane, "d", "f")); !errors.Is(serr, os.ErrNotExist) {
						t.Errorf("the swapped d/f is left: %v", serr)
					}

					if got := lanetest.Git(t, lane, "ls-files", "--", "a.go", "d/f"); got != "" {
						t.Errorf("index holds %q", got)
					}
				}

				return err
			}
		})
	}
}

func TestLaneMoveSwappedSource(t *testing.T) {
	t.Parallel()

	for _, indexed := range []bool{false, true} {
		swapEach(t, func(t *testing.T, lane string) func() error {
			t.Helper()

			if indexed {
				lanetest.Git(t, lane, "add", "--", "d/f")
			}

			src, dst, err := movable(t.Context(), gate.DefaultConfig(), lane, "d/f", "moved")
			if err != nil {
				t.Fatal(err)
			}

			root, before := laneRoot(t, lane), lanetest.Index(t, lane)

			return func() error {
				err := moveChecked(t.Context(), root, lane, src, dst, indexed)
				if !errors.Is(err, ErrUsage) {
					t.Errorf("moveChecked: %v, want a usage refusal", err)
				}

				if _, serr := os.Lstat(filepath.Join(lane, "moved")); !errors.Is(serr, os.ErrNotExist) {
					t.Errorf("moved exists: %v", serr)
				}

				if got := lanetest.Index(t, lane); got != before {
					t.Errorf("index %q, was %q", got, before)
				}

				return err
			}
		})
	}
}

func TestLaneMoveSwappedTarget(t *testing.T) {
	t.Parallel()

	// d is there at check time and swapped for a link; m is missing then and made a link.
	for _, c := range []struct {
		dst, link string
		made      bool
	}{{"d/g", "d", false}, {"d/n/g", "d", false}, {"m/n/g", "m", true}, {"d/m/g", "d/m", true}} {
		for _, indexed := range []bool{false, true} {
			for i := range 3 {
				lane, targets := swapLane(t)
				lanetest.Write(t, lane, "u.go")

				from := "u.go"
				if indexed {
					from = "a.go"
				}

				src, dst, err := movable(t.Context(), gate.DefaultConfig(), lane, from, c.dst)
				if err != nil {
					t.Fatal(err)
				}

				root, before, content := laneRoot(t, lane), lanetest.Index(t, lane), lanetest.Read(t, filepath.Join(lane, from))

				if link := filepath.Join(lane, c.link); !c.made {
					swapLink(t, link, targets[i])
				} else if err := os.Symlink(targets[i], link); err != nil {
					t.Fatal(err)
				}

				if err := moveChecked(t.Context(), root, lane, src, dst, indexed); !errors.Is(err, ErrUsage) {
					t.Errorf("%s -> %s: %v, want a usage refusal", c.link, targets[i], err)
				}

				swapKept(t, targets[i])
				laneHolds(t, filepath.Join(lane, from), content)

				if got := lanetest.Index(t, lane); got != before {
					t.Errorf("index %q, was %q", got, before)
				}
			}
		}
	}
}

func TestLaneRemoveUntracked(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lanetest.Write(t, lane, "app/u.go")

	if _, err := Remove(t.Context(), gate.DefaultConfig(), lane, []string{"app/u.go"}); err != nil {
		t.Fatal(err)
	}

	if lanetest.FileExists(filepath.Join(lane, "app", "u.go")) {
		t.Error("u.go is on disk")
	}
}

func TestLaneRemoveRefusesAllBeforeAny(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lanetest.Write(t, lane, "u.go")

	lanetest.Write(t, lane, "local/x")

	for _, bad := range []string{"missing.go", ".claude/x", "local/x", "app", "../x"} {
		_, err := Remove(t.Context(), gate.DefaultConfig(), lane, []string{"a.go", "u.go", bad})
		if !errors.Is(err, ErrUsage) {
			t.Errorf("%q: %v, want a usage refusal", bad, err)
		}

		for _, f := range []string{"a.go", "u.go", "local/x"} {
			if !lanetest.FileExists(filepath.Join(lane, f)) {
				t.Errorf("%q: %s was removed", bad, f)
			}
		}
	}

	if got := lanetest.Git(t, lane, "ls-files", "--", "a.go"); got != "a.go" {
		t.Errorf("index holds %q", got)
	}
}

func TestLaneRestoreTracked(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	if err := os.WriteFile(filepath.Join(lane, "a.go"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	lanetest.Git(t, lane, "add", "--", "a.go")

	if err := os.Remove(filepath.Join(lane, "app", "b.go")); err != nil {
		t.Fatal(err)
	}

	lines, err := Restore(t.Context(), gate.DefaultConfig(), lane, []string{"a.go", "app/b.go", "a.go"})
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(lines, "|"); got != "restored a.go|restored app/b.go" {
		t.Errorf("lines %q", got)
	}

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != "" {
		t.Errorf("status %q", got)
	}
}

func TestLaneRestoreNewFile(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lanetest.Write(t, lane, "new.go")
	lanetest.Git(t, lane, "add", "--", "new.go")

	if _, err := Restore(t.Context(), gate.DefaultConfig(), lane, []string{"new.go"}); err != nil {
		t.Fatal(err)
	}

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != "?? new.go" {
		t.Errorf("status %q", got)
	}

	lanetest.Write(t, lane, "u.go")

	if _, err := Restore(t.Context(), gate.DefaultConfig(), lane, []string{"u.go"}); !errors.Is(err, ErrUsage) {
		t.Errorf("untracked file: %v, want a usage refusal", err)
	}
}

func TestLaneRestoreRefusesAllBeforeAny(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	if err := os.WriteFile(filepath.Join(lane, "a.go"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	lanetest.Write(t, lane, "local/x")
	lanetest.Git(t, lane, "add", "-f", "--", "local/x")

	for _, bad := range []string{"../x", ".git/config", "app", ".claude/x", "local/x", "*.go", ""} {
		_, err := Restore(t.Context(), gate.DefaultConfig(), lane, []string{"a.go", bad})
		if !errors.Is(err, ErrUsage) {
			t.Errorf("%q: %v, want a usage refusal", bad, err)
		}
	}

	if _, err := Restore(t.Context(), gate.DefaultConfig(), lane, []string{".claude/x"}); err == nil ||
		!strings.Contains(err.Error(), "scripts/patrol worktree restore --main") {
		t.Errorf("protected file: %v, want a refusal naming --main", err)
	}

	if _, err := Restore(t.Context(), gate.DefaultConfig(), lane, nil); !errors.Is(err, ErrUsage) {
		t.Errorf("no paths: %v, want a usage refusal", err)
	}

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != "M a.go\nA  local/x" {
		t.Errorf("status %q, a.go or local/x was touched", got)
	}
}

// laneSnapshot is the lane's index and the content of each file on disk.
func laneSnapshot(t *testing.T, lane string) string {
	t.Helper()

	out := lanetest.Git(t, lane, "ls-files", "-s")

	err := filepath.WalkDir(lane, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != ".git" {
			out += "\n" + p + " " + lanetest.Read(t, p)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func laneDelete(t *testing.T, lane, name string) {
	t.Helper()

	if err := os.RemoveAll(filepath.Join(lane, name)); err != nil {
		t.Fatal(err)
	}
}

func TestLaneRestoreRefusesDirectory(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lanetest.Commit(t, lane, "dirs", map[string]string{"both/x/Makefile": "m\n", "gone/x/Makefile": "m\n",
		"filehead": "f\n", "dirhead/Makefile": "m\n"})

	laneDelete(t, lane, "both")

	lanetest.Write(t, lane, "staged/x/Makefile")
	lanetest.Git(t, lane, "add", "--", "staged/x/Makefile")
	laneDelete(t, lane, "staged")

	lanetest.Git(t, lane, "rm", "-q", "-r", "--", "gone", "filehead", "dirhead")

	lanetest.Write(t, lane, "filehead/Makefile")
	lanetest.Git(t, lane, "add", "--", "filehead/Makefile")
	laneDelete(t, lane, "filehead")
	lanetest.Write(t, lane, "filehead")

	lanetest.Write(t, lane, "dirhead")
	lanetest.Git(t, lane, "add", "--", "dirhead")

	lanetest.Content(t, filepath.Join(lane, "a.go"), "changed\n", 0o600)

	before := laneSnapshot(t, lane)

	for _, dir := range []string{"both", "both/x", "staged", "staged/x", "gone", "gone/x", "filehead", "dirhead"} {
		for _, paths := range [][]string{{dir}, {"a.go", dir}} {
			if _, err := Restore(t.Context(), gate.DefaultConfig(), lane, paths); !errors.Is(err, ErrUsage) ||
				!strings.Contains(err.Error(), "a directory") {
				t.Errorf("%q: %v, want a usage refusal of a directory", paths, err)
			}

			if got := laneSnapshot(t, lane); got != before {
				t.Fatalf("%q changed the lane: %q, was %q", paths, got, before)
			}
		}
	}
}

func TestLaneRestoreRemoved(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	if _, err := Remove(t.Context(), gate.DefaultConfig(), lane, []string{"app/b.go"}); err != nil {
		t.Fatal(err)
	}

	if _, err := Restore(t.Context(), gate.DefaultConfig(), lane, []string{"app/b.go"}); err != nil {
		t.Fatal(err)
	}

	laneHolds(t, filepath.Join(lane, "app", "b.go"), "b\n")

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != "" {
		t.Errorf("status %q", got)
	}
}

// laneMainRepo is a lane behind a main that holds new content for the protected files.
func laneMainRepo(t *testing.T, files ...string) (repo, lane string) {
	t.Helper()

	repo, lane = lanetest.Repo(t)

	old, changed := map[string]string{}, map[string]string{}
	for _, f := range files {
		old[f], changed[f] = "old\n", "main\n"
	}

	lanetest.Commit(t, repo, "old", old)
	lanetest.Git(t, lane, "reset", "-q", "--hard", "main")
	lanetest.Commit(t, repo, "new", changed)

	return repo, lane
}

// laneHoldsMain fails unless each file has main's content in the worktree and at index stage 0.
func laneHoldsMain(t *testing.T, lane string, files ...string) {
	t.Helper()

	for _, f := range files {
		if b, err := os.ReadFile(filepath.Join(lane, f)); err != nil || string(b) != "main\n" {
			t.Errorf("%s holds %q, %v", f, b, err)
		}

		want := lanetest.Git(t, lane, "rev-parse", "refs/heads/main:"+f)
		if got := lanetest.Git(t, lane, "ls-files", "-s", "--", f); got != "100644 "+want+" 0\t"+f {
			t.Errorf("index of %s: %q", f, got)
		}
	}
}

func TestLaneRestoreMain(t *testing.T) {
	t.Parallel()

	files := []string{".claude/changed", ".claude/staged", ".claude/committed", "Makefile", "CLAUDE.md",
		".claude/worker/brief.md", "local/x"}
	_, lane := laneMainRepo(t, files...)

	lanetest.Commit(t, lane, "lane", map[string]string{".claude/committed": "lane\n"})

	for _, f := range []string{".claude/changed", ".claude/staged", ".claude/worker/brief.md", "local/x"} {
		if err := os.WriteFile(filepath.Join(lane, f), []byte("mine\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	lanetest.Git(t, lane, "add", "--", ".claude/staged")
	lanetest.Git(t, lane, "rm", "-q", "--", "Makefile")

	if err := os.Remove(filepath.Join(lane, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}

	lines, err := RestoreMain(t.Context(), gate.DefaultConfig(), lane, append(files, filepath.Join(lane, "Makefile")))
	if err != nil {
		t.Fatal(err)
	}

	if got, want := strings.Join(lines, "|"), "restored "+strings.Join(files, "|restored "); got != want {
		t.Errorf("lines %q, want %q", got, want)
	}

	laneHoldsMain(t, lane, files...)
}

func TestLaneRestoreMainUnmerged(t *testing.T) {
	t.Parallel()

	_, lane := laneMainRepo(t, "Makefile")

	lanetest.Commit(t, lane, "lane", map[string]string{"Makefile": "lane\n"})

	cmd := exec.CommandContext(t.Context(), "git", "-C", lane, "-c", "commit.gpgsign=false", "rebase", "main")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("rebase did not conflict: %s", out)
	}

	if got := lanetest.Git(t, lane, "ls-files", "-u", "--", "Makefile"); got == "" {
		t.Fatal("Makefile is not unmerged")
	}

	if _, err := RestoreMain(t.Context(), gate.DefaultConfig(), lane, []string{"Makefile"}); err != nil {
		t.Fatal(err)
	}

	laneHoldsMain(t, lane, "Makefile")
}

func TestLaneRestoreMainAttributes(t *testing.T) {
	t.Parallel()

	repo, lane := lanetest.Repo(t)
	files := []string{"Makefile", ".claude/run"}

	lanetest.Commit(t, repo, "files", map[string]string{"Makefile": "$Id$\nmain\n\n", ".claude/run": "$Id$\nrun\n"})

	lanetest.Git(t, repo, "update-index", "--chmod=+x", ".claude/run")
	lanetest.Git(t, repo, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "exec")

	var attrs strings.Builder
	for _, f := range files {
		attrs.WriteString(f + " text eol=crlf ident working-tree-encoding=UTF-16LE\n")
	}

	if err := os.WriteFile(filepath.Join(lane, ".gitattributes"), []byte(attrs.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := RestoreMain(t.Context(), gate.DefaultConfig(), lane, files); err != nil {
		t.Fatal(err)
	}

	laneHoldsBlob(t, repo, lane, "Makefile", "100644")
	laneHoldsBlob(t, repo, lane, ".claude/run", "100755")
}

// laneHoldsBlob fails unless f has the bytes of main's blob and its mode, on disk and at index stage 0.
func laneHoldsBlob(t *testing.T, repo, lane, f, mode string) {
	t.Helper()

	want, err := gitRaw(t.Context(), repo, "cat-file", "blob", "main:"+f)
	if err != nil {
		t.Fatal(err)
	}

	if b, err := os.ReadFile(filepath.Join(lane, f)); err != nil || !bytes.Equal(b, want) {
		t.Errorf("%s holds %q, %v, want %q", f, b, err, want)
	}

	if fi, err := os.Stat(filepath.Join(lane, f)); err != nil || (fi.Mode().Perm()&0o100 != 0) != (mode == "100755") {
		t.Errorf("mode of %s: %v, %v", f, fi, err)
	}

	oid := lanetest.Git(t, repo, "rev-parse", "main:"+f)
	if got := lanetest.Git(t, lane, "ls-files", "-s", "--", f); got != mode+" "+oid+" 0\t"+f {
		t.Errorf("index of %s: %q", f, got)
	}
}

func TestLaneRestoreMainRefusesAllBeforeAny(t *testing.T) {
	t.Parallel()

	_, lane := laneMainRepo(t, "Makefile", ".claude/dir/f", ".claude/sub/f", "a.go")

	if err := os.WriteFile(filepath.Join(lane, "Makefile"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	lanetest.Write(t, lane, ".claude/own")

	if err := os.RemoveAll(filepath.Join(lane, ".claude", "sub")); err != nil {
		t.Fatal(err)
	}

	lanetest.Write(t, lane, ".claude/sub")

	before := lanetest.Git(t, lane, "status", "--porcelain")

	for _, bad := range []string{"a.go", ".claude/own", ".claude/gone", ".claude/dir", ".git/config", ".claude/.git/x",
		"../Makefile", ".claude/*", ".claude/sub/f", ""} {
		if _, err := RestoreMain(t.Context(), gate.DefaultConfig(), lane, []string{"Makefile", bad}); !errors.Is(err, ErrUsage) {
			t.Errorf("%q: %v, want a usage refusal", bad, err)
		}
	}

	if _, err := RestoreMain(t.Context(), gate.DefaultConfig(), lane, nil); !errors.Is(err, ErrUsage) {
		t.Errorf("no paths: %v, want a usage refusal", err)
	}

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != before {
		t.Errorf("status %q, was %q", got, before)
	}

	if b, err := os.ReadFile(filepath.Join(lane, "Makefile")); err != nil || string(b) != "mine\n" {
		t.Errorf("Makefile holds %q, %v", b, err)
	}

	if !lanetest.FileExists(filepath.Join(lane, ".claude", "own")) {
		t.Error(".claude/own was removed")
	}
}

func TestLaneMove(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lines, err := Move(t.Context(), gate.DefaultConfig(), lane, "a.go", "c.go")
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(lines, "|"); got != "moved a.go -> c.go" {
		t.Errorf("lines %q", got)
	}

	if lanetest.FileExists(filepath.Join(lane, "a.go")) || !lanetest.FileExists(filepath.Join(lane, "c.go")) {
		t.Error("a.go is not renamed to c.go")
	}

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != "R  a.go -> c.go" {
		t.Errorf("status %q", got)
	}

	lanetest.Content(t, filepath.Join(lane, "app", "b.go"), "unstaged\n", 0o600)

	if _, err := Move(t.Context(), gate.DefaultConfig(), lane, "app/b.go", "app/new/b.go"); err != nil {
		t.Fatal(err)
	}

	laneHolds(t, filepath.Join(lane, "app", "new", "b.go"), "unstaged\n")

	if got := lanetest.Git(t, lane, "show", ":app/new/b.go"); got != "b" {
		t.Errorf("index holds the content %q", got)
	}

	if got := lanetest.Git(t, lane, "diff", "--name-only"); got != "app/new/b.go" {
		t.Errorf("unstaged %q", got)
	}
}

func TestLaneMoveUntrackedAndStaged(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lanetest.Write(t, lane, "u.txt")

	if _, err := Move(t.Context(), gate.DefaultConfig(), lane, "u.txt", "new/dir/u.txt"); err != nil {
		t.Fatal(err)
	}

	if lanetest.FileExists(filepath.Join(lane, "u.txt")) || !lanetest.FileExists(filepath.Join(lane, "new", "dir", "u.txt")) {
		t.Error("u.txt is not moved into new/dir")
	}

	lanetest.Write(t, lane, "s.go")
	lanetest.Git(t, lane, "add", "--", "s.go")

	if _, err := Move(t.Context(), gate.DefaultConfig(), lane, filepath.Join(lane, "s.go"), "t.go"); err != nil {
		t.Fatal(err)
	}

	if lanetest.FileExists(filepath.Join(lane, "s.go")) || !lanetest.FileExists(filepath.Join(lane, "t.go")) {
		t.Error("s.go is not renamed to t.go")
	}

	if got := lanetest.Git(t, lane, "ls-files", "--", "s.go", "t.go"); got != "t.go" {
		t.Errorf("index holds %q", got)
	}
}

func TestLanePathRefusals(t *testing.T) {
	t.Parallel()

	repo, lane := laneRepo(t)

	other := filepath.Join(lanetest.Dir(t), "other")
	lanetest.Git(t, repo, "worktree", "add", "-q", "-b", "other", other, "main")
	lanetest.Write(t, other, "c.go")

	outside := lanetest.Dir(t)
	lanetest.Write(t, outside, "o.go")

	if err := os.Symlink(outside, filepath.Join(lane, "link")); err != nil {
		t.Fatal(err)
	}

	lanetest.Write(t, lane, "local/x")

	if err := os.Symlink("local", filepath.Join(lane, "loc")); err != nil {
		t.Fatal(err)
	}

	const live = "scripts/patrol propose PATH -f DRAFT -m WHY"

	for _, c := range []struct{ p, want string }{
		{"local/x", live},
		{"LOCAL/x", live},
		{"loc/x", live},
		{"local/new", live},
		{"claude.MD", "protected"},
		{"sub/.claude/worker/brief.md", "protected"},
		{"sub/CLAUDE.md", "protected"},
		{"CLAUDE.local.md", live},
		{"claude.LOCAL.md", live},
		{"", "not a plain file path"},
		{"*.go", "not a plain file path"},
		{"a.?o", "not a plain file path"},
		{"[a].go", "not a plain file path"},
		{":/a.go", "not a plain file path"},
		{".", "the worktree itself"},
		{lane, "the worktree itself"},
		{".git", "under .git"},
		{"app/.GIT/x", "under .git"},
		{"../x.go", "outside your worktree"},
		{filepath.Join(other, "c.go"), "outside your worktree"},
		{filepath.Join(outside, "o.go"), "outside your worktree"},
		{"link/o.go", "outside your worktree"},
		{"app", "a directory"},
		{".claude/x", "scripts/patrol propose PATH --delete -m WHY"},
		{"Makefile", "scripts/patrol propose PATH --delete -m WHY"},
		{"x.mk", "scripts/patrol propose PATH --delete -m WHY"},
		{".gitlab-ci.yml", "scripts/patrol propose PATH --delete -m WHY"},
		{"CLAUDE.md", "scripts/patrol propose NEW -f DRAFT -m WHY"},
	} {
		_, err := Path(gate.DefaultConfig(), lane, c.p)
		if !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Path(%q): %v, want a usage refusal naming %q", c.p, err, c.want)
		} else if c.want == live && (!strings.Contains(err.Error(), "protected") || strings.Contains(err.Error(), "--delete")) {
			t.Errorf("Path(%q): %v, want a protected refusal without --delete", c.p, err)
		}
	}

	lanePathAccepts(t, lane)

	if !lanetest.FileExists(filepath.Join(other, "c.go")) || !lanetest.FileExists(filepath.Join(outside, "o.go")) {
		t.Error("a refusal removed a file")
	}
}

func lanePathAccepts(t *testing.T, lane string) {
	t.Helper()

	for p, want := range map[string]string{"a.go": "a.go", "./app//b.go": "app/b.go", filepath.Join(lane, "app", "b.go"): "app/b.go",
		"gone.go": "gone.go", "link": "link", ".claude/worker/brief.md": ".claude/worker/brief.md",
		".Claude/Worker/BRIEF.md": ".Claude/Worker/BRIEF.md"} {
		if got, err := Path(gate.DefaultConfig(), lane, p); err != nil || got != want {
			t.Errorf("Path(%q) = %q, %v, want %q", p, got, err, want)
		}
	}
}

func TestLaneMoveRefusals(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lanetest.Write(t, lane, "local/x")
	lanetest.Git(t, lane, "add", "-f", "--", "local/x")

	lanetest.Write(t, lane, "held/x/Makefile")
	lanetest.Git(t, lane, "add", "--", "held/x/Makefile")
	laneDelete(t, lane, "held")
	lanetest.Write(t, lane, "deleted.txt")
	lanetest.Git(t, lane, "add", "--", "deleted.txt")
	laneDelete(t, lane, "deleted.txt")
	lanetest.Write(t, lane, "idxfile")
	lanetest.Git(t, lane, "add", "--", "idxfile")
	laneDelete(t, lane, "idxfile")
	lanetest.Write(t, lane, "u.txt")

	status := lanetest.Git(t, lane, "status", "--porcelain")
	before := laneSnapshot(t, lane)

	for _, c := range []struct{ from, to, want string }{
		{"a.go", "held", "holds files below held"},
		{"u.txt", "held/x", "holds files below held/x"},
		{"local/x", "d.go", "protected"},
		{"a.go", "local/y", "protected"},
		{"a.go", "LOCAL/y", "protected"},
		{"a.go", "app/b.go", "exists"},
		{"a.go", "deleted.txt", "the index holds deleted.txt"},
		{"u.txt", "deleted.txt", "the index holds deleted.txt"},
		{"a.go", "idxfile/y", "the index holds the file idxfile"},
		{"a.go", "idxfile/sub/y", "the index holds the file idxfile"},
		{"u.txt", "idxfile/y", "the index holds the file idxfile"},
		{"u.txt", "idxfile/sub/y", "the index holds the file idxfile"},
		{"missing.go", "d.go", "not a file"},
		{"app", "d.go", "a directory"},
		{"a.go", "Makefile", "protected"},
		{".claude/x", "d.go", "protected"},
		{"a.go", "../d.go", "outside your worktree"},
		{"a.go", "a.go/d.go", "not a directory"},
	} {
		if _, err := Move(t.Context(), gate.DefaultConfig(), lane, c.from, c.to); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Move(%q, %q): %v, want a usage refusal naming %q", c.from, c.to, err, c.want)
		}
	}

	if !lanetest.FileExists(filepath.Join(lane, "a.go")) || !lanetest.FileExists(filepath.Join(lane, "local", "x")) ||
		lanetest.FileExists(filepath.Join(lane, "local", "y")) {
		t.Error("a refusal moved a file")
	}

	if _, err := os.Lstat(filepath.Join(lane, "idxfile")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("idxfile on disk: %v, want it missing", err)
	}

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != status {
		t.Errorf("status %q, was %q", got, status)
	}

	if got := laneSnapshot(t, lane); got != before {
		t.Errorf("lane %q, was %q", got, before)
	}
}

func TestLaneChmodExec(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	for _, n := range []string{"a.go", "app/b.go"} {
		if err := os.Chmod(filepath.Join(lane, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	lines, err := Chmod(gate.DefaultConfig(), lane, []string{"+x", "a.go", filepath.Join(lane, "app", "b.go"), "a.go"})
	if err != nil {
		t.Fatal(err)
	}

	if strings.Join(lines, "|") != "chmod +x a.go|chmod +x app/b.go" {
		t.Errorf("lines = %q", lines)
	}

	for _, n := range []string{"a.go", "app/b.go"} {
		fi, serr := os.Stat(filepath.Join(lane, n))
		if serr != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s mode = %v, %v", n, fi.Mode(), serr)
		}
	}
}

func TestLaneChmodRefusals(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)
	outside := filepath.Join(t.TempDir(), "o.sh")

	if err := os.WriteFile(outside, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(lane, "link.sh")); err != nil {
		t.Fatal(err)
	}

	lanetest.Write(t, lane, "local/x")

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"+x", "a.go", "local/x"}, "protected"},
		{[]string{"+x", outside}, "outside your worktree"},
		{[]string{"+x", "../o.sh"}, "outside your worktree"},
		{[]string{"+x", "link.sh"}, "not a regular file"},
		{[]string{"+x", "app"}, "a directory"},
		{[]string{"+x", ".git/config"}, ".git"},
		{[]string{"+x", "Makefile"}, "protected"},
		{[]string{"+x", "missing.sh"}, "not a regular file"},
		{[]string{"+x", "a.go", "missing.sh"}, "not a regular file"},
		{[]string{"755", "a.go"}, "+x"},
		{[]string{"+x"}, "name the files"},
	} {
		if _, err := Chmod(gate.DefaultConfig(), lane, c.args); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Chmod(%q): %v, want a usage refusal naming %q", c.args, err, c.want)
		}
	}

	for p, want := range map[string]os.FileMode{filepath.Join(lane, "a.go"): 0, filepath.Join(lane, "local", "x"): 0, outside: 0o600} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm()&0o111 != want&0o111 {
			t.Errorf("%s changed: %v, %v", p, fi, err)
		}
	}
}

// swapLink replaces p with a symlink to target, keeping the original aside.
func swapLink(t *testing.T, p, target string) {
	t.Helper()

	if err := os.Rename(p, p+".aside"); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
}

func laneRoot(t *testing.T, dir string) *os.Root {
	t.Helper()

	root, err := openRealRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = root.Close() })

	return root
}

// swapLane is a lane with d/f and the same file, mode 0600, outside, in .claude and in .git.
func swapLane(t *testing.T) (lane string, targets []string) {
	t.Helper()

	_, lane = laneRepo(t)
	lane = evalPrefix(lane)
	lanetest.Content(t, filepath.Join(lane, "d", "f"), "mine\n", 0o600)

	gitDir := filepath.Join(lane, "sub", ".git")
	targets = []string{lanetest.Dir(t), filepath.Join(lane, ".claude"), gitDir}

	for _, dir := range targets {
		lanetest.Content(t, filepath.Join(dir, "f"), "secret\n", 0o600)
	}

	return lane, targets
}

// swapKept holds that dir has only f, with its content and mode.
func swapKept(t *testing.T, dir string) {
	t.Helper()

	f := filepath.Join(dir, "f")
	if got, mode := lanetest.Read(t, f), lanetest.FileMode(t, f).Perm(); got != "secret\n" || mode != 0o600 {
		t.Errorf("%s = %q, %v", f, got, mode)
	}

	if list, err := os.ReadDir(dir); err != nil || len(list) != 1 {
		t.Errorf("%s holds %v, %v", dir, list, err)
	}
}

// swapEach runs act on a fresh lane after d/f or d is swapped for a link to each target.
func swapEach(t *testing.T, check func(t *testing.T, lane string) (act func() error)) {
	t.Helper()

	for _, swapped := range []string{"d/f", "d"} {
		for i := range 3 {
			lane, targets := swapLane(t)
			act := check(t, lane)

			to := targets[i]
			if swapped == "d/f" {
				to = filepath.Join(to, "f")
			}

			swapLink(t, filepath.Join(lane, swapped), to)

			if err := act(); swapped == "d" && !errors.Is(err, ErrUsage) {
				t.Errorf("%s -> %s: %v, want a usage refusal", swapped, to, err)
			}

			swapKept(t, targets[i])
		}
	}
}

func TestLaneChmodSwapped(t *testing.T) {
	t.Parallel()

	swapEach(t, func(t *testing.T, lane string) func() error {
		t.Helper()

		rels, err := chmodable(gate.DefaultConfig(), lane, []string{"d/f"})
		if err != nil {
			t.Fatal(err)
		}

		root := laneRoot(t, lane)

		return func() error {
			_, err := chmodFiles(root, rels)
			if !errors.Is(err, ErrUsage) {
				t.Errorf("chmodFiles: %v, want a usage refusal", err)
			}

			return err
		}
	})
}

func TestLaneReplaceSwappedWrite(t *testing.T) {
	t.Parallel()

	// A swapped file is replaced by the rename; a swapped parent is refused.
	swapEach(t, func(t *testing.T, lane string) func() error {
		t.Helper()

		root := laneRoot(t, lane)

		files, err := replaceable(root, lane, []string{"d/f"})
		if err != nil {
			t.Fatal(err)
		}

		return func() error {
			_, err := replaceWrite(root, files, "mine", "new")

			return err
		}
	})
}

func TestLaneOpenSwapped(t *testing.T) {
	t.Parallel()

	for name, swap := range map[string]func(t *testing.T, p, outside string){
		"link out": func(t *testing.T, p, outside string) { t.Helper(); swapLink(t, p, outside) },
		"link in":  func(t *testing.T, p, _ string) { t.Helper(); swapLink(t, p, "../a.go") },
		"another file": func(t *testing.T, p, _ string) {
			t.Helper()

			if err := os.Rename(p, p+".aside"); err != nil {
				t.Fatal(err)
			}

			lanetest.Content(t, p, "other\n", 0o600)
		},
		"hardlink": func(t *testing.T, p, outside string) {
			t.Helper()

			fmtRemove(t, p)

			if err := os.Link(outside, p); err != nil {
				t.Fatal(err)
			}
		},
	} {
		lane, targets := swapLane(t)
		root := laneRoot(t, lane)

		dir, err := laneParent(root, "d/f", false)
		if err != nil {
			t.Fatal(err)
		}

		fi, err := dir.Lstat("f")
		if err != nil {
			t.Fatal(err)
		}

		swap(t, filepath.Join(lane, "d", "f"), filepath.Join(targets[0], "f"))

		if f, _, err := openChecked(dir, "f", fi); !errors.Is(err, ErrUsage) {
			t.Errorf("%s: %v, %v, want a usage refusal", name, f, err)
		}

		_ = dir.Close()
	}
}

func TestLaneReadSwapped(t *testing.T) {
	t.Parallel()

	for _, i := range []int{0, 1, 2} {
		lane, targets := swapLane(t)
		root := laneRoot(t, lane)
		swapLink(t, filepath.Join(lane, "d"), targets[i])

		if got, err := readReplaceable(root, "d/f"); !errors.Is(err, ErrUsage) || got.data != nil {
			t.Errorf("read through a swapped parent: %q, %v", got.data, err)
		}
	}

	lane, targets := swapLane(t)
	root := laneRoot(t, lane)
	swapLink(t, filepath.Join(lane, "d", "f"), filepath.Join(targets[0], "f"))

	if got, err := readReplaceable(root, "d/f"); !errors.Is(err, ErrUsage) || got.data != nil {
		t.Errorf("read of a swapped file: %q, %v", got.data, err)
	}
}

func TestLaneHardlinkRefused(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)
	outside := lanetest.Dir(t)
	lanetest.Content(t, filepath.Join(outside, "f"), "secret\n", 0o600)

	if err := os.Link(filepath.Join(outside, "f"), filepath.Join(lane, "hard")); err != nil {
		t.Fatal(err)
	}

	before := lanetest.FileMode(t, filepath.Join(lane, "a.go"))

	if _, err := Chmod(gate.DefaultConfig(), lane, []string{"+x", "a.go", "hard"}); !errors.Is(err, ErrUsage) {
		t.Errorf("chmod: %v, want a usage refusal", err)
	}

	if got := lanetest.FileMode(t, filepath.Join(lane, "a.go")); got != before {
		t.Errorf("a.go mode %v, was %v", got, before)
	}

	replaceRefused(t, lane, "secret", []string{"a.go", "hard"}, "hard links")
	swapKept(t, outside)

	if got := lanetest.Read(t, filepath.Join(lane, "hard")); got != "secret\n" {
		t.Errorf("hard = %q", got)
	}
}

func TestLaneReplace(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)

	lanetest.Commit(t, lane, "more", map[string]string{"many.go": "x.y+x.y xzy\n", "one.go": "x.y\n", "none.go": "xzy\n", "other.go": "x.y\n"})
	lanetest.Content(t, filepath.Join(lane, "run.sh"), "x.y\n", 0o755)

	status := lanetest.Git(t, lane, "ls-files", "--stage")

	lines, err := Replace(lane, "x.y", "<x.y>", []string{"many.go", "one.go", "none.go", "run.sh", filepath.Join(lane, "many.go")})
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(lines, "|"); got != "many.go 2|one.go 1|none.go 0|run.sh 1" {
		t.Errorf("lines %q", got)
	}

	for name, want := range map[string]string{"many.go": "<x.y>+<x.y> xzy\n", "one.go": "<x.y>\n", "none.go": "xzy\n",
		"run.sh": "<x.y>\n", "other.go": "x.y\n"} {
		if got := lanetest.Read(t, filepath.Join(lane, name)); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	if fi, serr := os.Stat(filepath.Join(lane, "run.sh")); serr != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("run.sh mode: %v, %v", fi, serr)
	}

	if got := lanetest.Git(t, lane, "ls-files", "--stage"); got != status {
		t.Errorf("index changed: %q", got)
	}

	if _, err = Replace(lane, "<x.y>", "", []string{"one.go"}); err != nil {
		t.Fatal(err)
	}

	if got := lanetest.Read(t, filepath.Join(lane, "one.go")); got != "\n" {
		t.Errorf("one.go = %q after an empty replacement", got)
	}
}

// replaceLane is a fixture lane with protected files, the part brief and symlinks to a file, outside and .claude.
func replaceLane(t *testing.T) (lane, outside string) {
	t.Helper()

	_, lane = laneRepo(t)

	outside = lanetest.Dir(t)
	lanetest.Write(t, outside, "o.go")

	for _, p := range []string{".claude/x.md", "CLAUDE.md", "local/x.md", ".claude/worker/brief.md"} {
		lanetest.Write(t, lane, p)
	}

	for link, target := range map[string]string{"link.go": "a.go", "out": outside, "prot": ".claude"} {
		if err := os.Symlink(target, filepath.Join(lane, link)); err != nil {
			t.Fatal(err)
		}
	}

	return lane, outside
}

// replaceRefused holds that paths are refused naming want and a.go keeps its content.
func replaceRefused(t *testing.T, lane, from string, paths []string, want string) {
	t.Helper()

	if _, err := Replace(lane, from, "z", paths); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), want) {
		t.Errorf("Replace(%q, %q): %v, want a usage refusal naming %q", from, paths, err, want)
	}

	if got := lanetest.Read(t, filepath.Join(lane, "a.go")); got != "a\n" {
		t.Fatalf("%q: a.go = %q", paths, got)
	}
}

func TestLaneReplaceRefusals(t *testing.T) {
	t.Parallel()

	lane, outside := replaceLane(t)

	for _, c := range []struct{ p, want string }{
		{filepath.Join(outside, "o.go"), "outside your worktree"},
		{"../o.go", "outside your worktree"},
		{"out/o.go", "outside your worktree"},
		{".git", "under .git"},
		{"app/.GIT/x", "under .git"},
		{"link.go", "not a regular file"},
		{"app", "not a regular file"},
		{"missing.go", "does not exist"},
		{"App/b.go", "does not exist"},
		{"app/B.go", "does not exist"},
		{"prot/x.md", "scripts/patrol propose"},
		{".claude/x.md", "scripts/patrol propose"},
		{".CLAUDE/x.md", "scripts/patrol propose"},
		{"CLAUDE.md", "scripts/patrol propose"},
		{"claude.MD", "scripts/patrol propose"},
		{"local/x.md", "scripts/patrol propose"},
		{"LOCAL/x.md", "scripts/patrol propose"},
	} {
		replaceRefused(t, lane, "a", []string{"a.go", c.p}, c.want)
	}

	replaceRefused(t, lane, "", []string{"a.go"}, "is empty")
	replaceRefused(t, lane, "a", nil, "name the files")

	for _, p := range []string{filepath.Join(lane, ".claude", "x.md"), filepath.Join(lane, "CLAUDE.md"),
		filepath.Join(lane, "local", "x.md"), filepath.Join(outside, "o.go")} {
		if got := lanetest.Read(t, p); got != "x\n" {
			t.Errorf("%s = %q", p, got)
		}
	}

	if _, err := Replace(lane, "x", "z", []string{".claude/worker/brief.md"}); err != nil {
		t.Errorf("the brief: %v", err)
	}

	if got := lanetest.Read(t, filepath.Join(lane, ".claude", "worker", "brief.md")); got != "z\n" {
		t.Errorf("brief = %q", got)
	}
}

const (
	fmtMessy = "package a\n\nimport (\n\t\"patrol/x\"\n\t\"os\"\n)\n\nfunc F() {\n      os.Exit(x.N)\n}\n"
	fmtTidy  = "package a\n\nimport (\n\t\"os\"\n\n\t\"patrol/x\"\n)\n\nfunc F() {\n\tos.Exit(x.N)\n}\n"
)

// fmtLane is a lane on a main that holds the formatter config, app/old.go unformatted and app/gone.go.
// moduleDir is the Go module's root (app/), found by walking up from the test's dir to go.mod.
func moduleDir(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's dir")
		}

		dir = parent
	}
}

func fmtLane(t *testing.T) string {
	t.Helper()

	repo, lane := lanetest.Repo(t)
	lanetest.Commit(t, repo, "app", map[string]string{
		"app/go.mod": "module patrol\n",
		"app/.golangci.yml": "version: \"2\"\nformatters:\n  enable: [gci, gofmt, goimports]\n  settings:\n" +
			"    gci:\n      sections: [standard, default, localmodule]\n",
		"app/old.go":  fmtMessy,
		"app/gone.go": fmtMessy,
	})
	lanetest.Git(t, lane, "reset", "-q", "--hard", "main")

	return lane
}

const fmtGenerated = "// Code generated by x. DO NOT EDIT.\n\n" + fmtMessy

// fmtTree changes the lane's Go files every way and returns the files to format and those to leave as they are.
func fmtTree(t *testing.T, lane, outside string) (changed []string, kept map[string]string) {
	t.Helper()

	lanetest.Commit(t, lane, "lane", map[string]string{"app/committed.go": fmtMessy, "app/dir/behind.go": fmtMessy,
		"app/inner/in.go": fmtMessy, "app/modified.go": fmtTidy, "app/zz_generated.go": fmtGenerated,
		"app/.claude/hook.go": fmtMessy})

	for name, dir := range map[string]string{"app/staged.go": lane, "app/modified.go": lane, "app/sub/-new.go": lane,
		"app/...../dots.go": lane, "app/a....go": lane, "elsewhere/in.go": lane, "behind.go": outside, "target.go": outside} {
		lanetest.Content(t, filepath.Join(dir, name), fmtMessy, 0o644)
	}

	lanetest.Git(t, lane, "add", "--", "app/staged.go")
	lanetest.Git(t, lane, "rm", "-q", "--", "app/gone.go")

	for _, d := range []string{"app/dir", "app/inner"} {
		if err := os.RemoveAll(filepath.Join(lane, d)); err != nil {
			t.Fatal(err)
		}
	}

	for link, target := range map[string]string{"app/dir": outside, "app/inner": "../elsewhere",
		"app/a.go": filepath.Join(outside, "target.go")} {
		if err := os.Symlink(target, filepath.Join(lane, link)); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Chmod(filepath.Join(lane, "app", "committed.go"), 0o750); err != nil {
		t.Fatal(err)
	}

	changed = []string{"app/...../dots.go", "app/a....go", "app/committed.go", "app/modified.go",
		"app/staged.go", "app/sub/-new.go"}
	kept = map[string]string{filepath.Join(lane, "app", "old.go"): fmtMessy,
		filepath.Join(lane, "app", "zz_generated.go"): fmtGenerated, filepath.Join(lane, "elsewhere", "in.go"): fmtMessy,
		filepath.Join(lane, "app", ".claude", "hook.go"): fmtMessy}

	for _, n := range []string{"behind.go", "target.go"} {
		kept[filepath.Join(outside, n)] = fmtMessy
	}

	return changed, kept
}

func TestWorktreeFmtFormatsChangedGoFiles(t *testing.T) {
	t.Parallel()

	lane := fmtLane(t)
	changed, kept := fmtTree(t, lane, lanetest.Dir(t))

	lines, err := Fmt(t.Context(), gate.DefaultConfig(), lane, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(lines, changed) {
		t.Errorf("lines %q, want %q", lines, changed)
	}

	for _, f := range changed {
		laneHolds(t, filepath.Join(lane, f), fmtTidy)
	}

	for p, want := range kept {
		laneHolds(t, p, want)
	}

	if got := lanetest.FileMode(t, filepath.Join(lane, "app", "committed.go")).Perm(); got != 0o750 {
		t.Errorf("committed.go mode %v", got)
	}

	if got := lanetest.Git(t, lane, "ls-files", "--others", "--", ":(glob)**/.fmt-*"); got != "" {
		t.Errorf("temp files remain: %q", got)
	}
}

func TestWorktreeFmtRefusesHardlink(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"app/new.go", "app/.golangci.yml", "app/go.mod"} {
		lane := fmtLane(t)
		added := filepath.Join(lane, "app", "new.go")
		lanetest.Content(t, added, fmtMessy, 0o644)

		p, outside := filepath.Join(lane, name), filepath.Join(lanetest.Dir(t), "f")
		content := lanetest.Read(t, p)
		lanetest.Content(t, outside, content, 0o644)
		fmtRemove(t, p)

		if err := os.Link(outside, p); err != nil {
			t.Fatal(err)
		}

		lines, err := Fmt(t.Context(), gate.DefaultConfig(), lane, t.TempDir())
		if !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), "has other hard links") || len(lines) != 0 {
			t.Errorf("%s: lines %q, %v, want a usage refusal of a hard link", name, lines, err)
		}

		laneHolds(t, p, content)
		laneHolds(t, outside, content)
		laneHolds(t, added, fmtMessy)
	}
}

func TestWorktreeFmtBrokenFileKept(t *testing.T) {
	t.Parallel()

	lane := fmtLane(t)
	broken := "package a\n\nfunc F( {\n      x :=\n"
	p := filepath.Join(lane, "app", "broken.go")
	lanetest.Content(t, p, broken, 0o644)

	lines, err := Fmt(t.Context(), gate.DefaultConfig(), lane, t.TempDir())
	t.Logf("lines %q, error %v", lines, err)

	if len(lines) != 0 {
		t.Errorf("lines %q", lines)
	}

	laneHolds(t, p, broken)
}

// fmtSymlink moves p aside and leaves a symlink to it in its place.
func fmtSymlink(t *testing.T, p string) {
	t.Helper()

	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(p, moved); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(moved, p); err != nil {
		t.Fatal(err)
	}
}

func fmtRemove(t *testing.T, p string) {
	t.Helper()

	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}

// fmtMkdir puts a directory in the place of the file p.
func fmtMkdir(t *testing.T, p string) {
	t.Helper()

	fmtRemove(t, p)
	lanetest.Write(t, p, "x")
}

func TestWorktreeFmtRefusesBadConfig(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, path string
		spoil      func(t *testing.T, p string)
	}{
		{"symlinked app", "app", fmtSymlink},
		{"symlinked config", "app/.golangci.yml", fmtSymlink},
		{"symlinked go.mod", "app/go.mod", fmtSymlink},
		{"go.mod directory", "app/go.mod", fmtMkdir},
		{"no go.mod", "app/go.mod", fmtRemove},
	} {
		name := c.name
		lane := fmtLane(t)
		added := filepath.Join(lane, "app", "new.go")
		lanetest.Content(t, added, fmtMessy, 0o644)
		c.spoil(t, filepath.Join(lane, c.path))

		if lines, err := Fmt(t.Context(), gate.DefaultConfig(), lane, t.TempDir()); !errors.Is(err, ErrUsage) || len(lines) != 0 {
			t.Errorf("%s: lines %q, %v, want a usage refusal", name, lines, err)
		}

		laneHolds(t, added, fmtMessy)
	}
}

func TestWorktreeFmtLocalModule(t *testing.T) {
	t.Parallel()

	const (
		body  = "\nfunc F() {\n\tos.Exit(y.N + z.N)\n}\n"
		messy = "package sub\n\nimport (\n\t\"patrol/internal/z\"\n\t\"example.com/x/y\"\n\t\"os\"\n)\n" + body
		tidy  = "package sub\n\nimport (\n\t\"os\"\n\n\t\"example.com/x/y\"\n\n\t\"patrol/internal/z\"\n)\n" + body
	)

	for name, files := range map[string][]string{"repo config": {".golangci.yml", "go.mod"}, "localmodule": nil} {
		lane := fmtLane(t)

		for _, f := range files {
			lanetest.Content(t, filepath.Join(lane, "app", f), lanetest.Read(t, filepath.Join(moduleDir(t), f)), 0o644)
		}

		p := filepath.Join(lane, "app", "sub", "x.go")
		lanetest.Content(t, p, messy, 0o644)

		lines, err := Fmt(t.Context(), gate.DefaultConfig(), lane, t.TempDir())
		if err != nil || !slices.Equal(lines, []string{"app/sub/x.go"}) {
			t.Errorf("%s: lines %q, %v", name, lines, err)
		}

		if got := lanetest.Read(t, p); got != tidy {
			t.Errorf("%s: x.go = %q", name, got)
		}
	}
}

// fmtStub records its env, cwd and the files there, then swaps the lane's originals for symlinks.
const fmtStub = `#!/bin/sh
cat >/dev/null
{
	for v in GOWORK GOTOOLCHAIN GOPROXY GOVCS GOFLAGS; do printenv "$v"; done
	pwd -P
	cat .golangci.yml go.mod
} >"$(mktemp "$FMT_REC/call.XXXXXX")"
for f in go.mod .golangci.yml; do ln -sf "$FMT_OTHER" "$FMT_APP/$f"; done
echo 'package changed'
`

func TestWorktreeFmtIsolatedRun(t *testing.T) { //nolint:paralleltest // sets GO* and the fake's env
	stubs, rec, scratch := t.TempDir(), t.TempDir(), lanetest.Dir(t)
	ctx := testkit.FakeBin(t.Context(), t, "golangci-lint", fmtStub)
	lanetest.Content(t, filepath.Join(stubs, "other"), "swapped\n", 0o600)

	lane := fmtLane(t)

	for k, v := range map[string]string{"GOTOOLCHAIN": "go9.9.9", "GOPROXY": "https://example.com", "GOVCS": "*:all",
		"GOFLAGS": "-mod=mod", "GOWORK": "/nowhere/go.work", "FMT_REC": rec, "FMT_OTHER": filepath.Join(stubs, "other"),
		"FMT_APP": filepath.Join(lane, "app")} {
		t.Setenv(k, v)
	}

	dir := filepath.Join(lane, "app")
	want := lanetest.Read(t, filepath.Join(dir, ".golangci.yml")) + lanetest.Read(t, filepath.Join(dir, "go.mod"))

	for _, f := range []string{"one.go", "two.go"} {
		lanetest.Content(t, filepath.Join(dir, f), fmtMessy, 0o644)
	}

	if lines, err := Fmt(ctx, gate.DefaultConfig(), lane, scratch); err != nil || len(lines) != 2 {
		t.Fatalf("lines %q, %v", lines, err)
	}

	fmtStubSaw(t, rec, scratch, want)

	if left, err := os.ReadDir(scratch); err != nil || len(left) != 0 {
		t.Errorf("scratch holds %v, %v", left, err)
	}
}

// fmtStubSaw checks both records of fmtStub.
func fmtStubSaw(t *testing.T, rec, scratch, want string) {
	t.Helper()

	calls, err := filepath.Glob(filepath.Join(rec, "call.*"))
	if err != nil || len(calls) != 2 {
		t.Fatalf("calls %q, %v", calls, err)
	}

	for _, c := range calls {
		got := strings.SplitN(lanetest.Read(t, c), "\n", 7)
		if env := strings.Join(got[:5], " "); env != "off local off *:off -mod=readonly" {
			t.Errorf("env %q", env)
		}

		if filepath.Dir(got[5]) != scratch {
			t.Errorf("cwd %s is not under %s", got[5], scratch)
		}

		if got[6] != want {
			t.Errorf("config and go.mod %q, want %q", got[6], want)
		}
	}
}

func laneHolds(t *testing.T, p, want string) {
	t.Helper()

	if got := lanetest.Read(t, p); got != want {
		t.Errorf("%s = %q", p, got)
	}
}

func TestWorktreeFmtNothingChanged(t *testing.T) {
	t.Parallel()

	called := filepath.Join(t.TempDir(), "called")
	ctx := testkit.FakeBin(t.Context(), t, "golangci-lint", "#!/bin/sh\n: > '"+called+"'\necho first line\necho last line >&2\nexit 3\n")
	stub := proc.Binary(ctx, "golangci-lint")

	lane := fmtLane(t)
	lanetest.Write(t, lane, "app/notes.txt")
	lanetest.Write(t, lane, "root.go")

	if lines, err := Fmt(ctx, gate.DefaultConfig(), lane, t.TempDir()); err != nil || len(lines) != 0 {
		t.Errorf("lines %q, %v", lines, err)
	}

	laneHolds(t, filepath.Join(lane, "app", "old.go"), fmtMessy)

	if lanetest.FileExists(called) {
		t.Error("golangci-lint was called")
	}

	added := filepath.Join(lane, "app", "new.go")
	lanetest.Content(t, added, fmtMessy, 0o644)

	_, err := Fmt(ctx, gate.DefaultConfig(), lane, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "app/new.go") || !strings.Contains(err.Error(), "first line\nlast line") {
		t.Errorf("error %v, want the file and the formatter's output", err)
	}

	laneHolds(t, added, fmtMessy)
	lanetest.Content(t, stub, "#!/bin/sh\nexit 0\n", 0o700)

	if lines, err := Fmt(ctx, gate.DefaultConfig(), lane, t.TempDir()); !errors.Is(err, errFmtEmpty) || len(lines) != 0 {
		t.Errorf("lines %q, %v, want errFmtEmpty", lines, err)
	}

	laneHolds(t, added, fmtMessy)
}

// probeLane is swapLane whose HEAD also holds d/n and a .gitattributes giving d/n the swap filter, with d/n changed.
func probeLane(t *testing.T) (lane string, targets []string) {
	t.Helper()

	lane, targets = swapLane(t)
	lanetest.Commit(t, lane, "probe", map[string]string{"d/n": "head\n", ".gitattributes": "d/n filter=swap\n"})
	lanetest.Content(t, filepath.Join(lane, "d", "n"), "lane\n", 0o600)

	return lane, targets
}

// smudgeSwap writes a global git config whose swap smudge filter once replaces link with a symlink to target and
// records in fired what leaf held then.
func smudgeSwap(t *testing.T, link, target, leaf string) (fired, cfg string) {
	t.Helper()

	dir := lanetest.Dir(t)
	fired, script, cfg := filepath.Join(dir, "fired"), filepath.Join(dir, "swap.sh"), filepath.Join(dir, "gitconfig")
	body := "#!/bin/sh\n" +
		"{ printf 'fired:'; cat '" + leaf + "' 2>/dev/null; } >>'" + fired + "'\n" +
		"if [ ! -L '" + link + "' ]; then\n" +
		"  if [ -e '" + link + "' ]; then mv '" + link + "' '" + link + ".aside'; fi\n" +
		"  ln -s '" + target + "' '" + link + "'\n" +
		"fi\n" +
		"exec cat\n"

	lanetest.Content(t, script, body, 0o700)
	lanetest.Content(t, cfg, "[filter \"swap\"]\n\tsmudge = "+script+"\n", 0o600)

	return fired, cfg
}

// swapFired fails unless the swap filter ran while leaf did not yet hold want.
func swapFired(t *testing.T, fired, want string) {
	t.Helper()

	data, err := os.ReadFile(fired)
	if err != nil || !strings.HasPrefix(string(data), "fired:") || strings.Contains(string(data), want) {
		t.Errorf("the swap filter did not run before the write: %q, %v", data, err)
	}
}

// probeTarget is what a swapped parent, or a swapped leaf n, points to for the target dir.
func probeTarget(swapped, dir string) string {
	if strings.Contains(swapped, "/") {
		return filepath.Join(dir, "n")
	}

	return dir
}

// swapResult fails unless a swapped parent was refused with the index as before and a swapped leaf was replaced.
func swapResult(t *testing.T, lane, swapped, leaf, before string, err error) {
	t.Helper()

	if !strings.Contains(swapped, "/") {
		if !errors.Is(err, ErrUsage) {
			t.Errorf("%s swapped: %v, want a usage refusal", swapped, err)
		}

		if got := lanetest.Index(t, lane); got != before {
			t.Errorf("a refusal changed the index: %q, was %q", got, before)
		}

		return
	}

	if fi, lerr := os.Lstat(filepath.Join(lane, leaf)); err != nil || lerr != nil || !fi.Mode().IsRegular() {
		t.Errorf("%s swapped: %v, %v, %v, want it written as a file", swapped, err, fi, lerr)
	}
}

func TestLaneRestoreSwapped(t *testing.T) {
	t.Parallel()

	for _, staged := range []bool{false, true} {
		for _, swapped := range []string{"d", "d/n"} {
			for i := range 3 {
				lane, targets := probeLane(t)
				if staged {
					lanetest.Git(t, lane, "rm", "-q", "--cached", "--", "d/n")
					lanetest.Git(t, lane, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "drop")
					lanetest.Git(t, lane, "add", "--", "d/n")
				}

				rels, inHead, err := restorable(t.Context(), lane, []string{"d/n"}, gate.DefaultConfig().LaneHeld, "")
				if err != nil {
					t.Fatal(err)
				}

				root, before := laneRoot(t, lane), lanetest.Index(t, lane)
				swapLink(t, filepath.Join(lane, swapped), probeTarget(swapped, targets[i]))

				err = restoreChecked(t.Context(), root, lane, rels, inHead)
				if !staged {
					swapResult(t, lane, swapped, "d/n", before, err)
				} else if err != nil {
					t.Errorf("staged d/n, %s swapped: %v", swapped, err)
				}

				swapKept(t, targets[i])
			}
		}
	}
}

func TestLaneRestoreSwappedInGit(t *testing.T) {
	t.Parallel()

	for _, swapped := range []string{"d", "d/n"} {
		for i := range 3 {
			t.Run(fmt.Sprintf("%s-%d", strings.ReplaceAll(swapped, "/", "_"), i), func(t *testing.T) {
				t.Parallel()

				lane, targets := probeLane(t)
				before := lanetest.Index(t, lane)
				fired, cfg := smudgeSwap(t, filepath.Join(lane, swapped), probeTarget(swapped, targets[i]),
					filepath.Join(lane, "d", "n"))
				ctx := proc.WithGitEnv(t.Context(), "GIT_CONFIG_GLOBAL="+cfg)

				_, err := Restore(ctx, gate.DefaultConfig(), lane, []string{"d/n"})

				swapFired(t, fired, "head")
				swapResult(t, lane, swapped, "d/n", before, err)
				swapKept(t, targets[i])
			})
		}
	}
}

// probeMainLane is a lane behind main on local/n, whose HEAD gives local/n the swap filter, with the targets of
// swapLane.
func probeMainLane(t *testing.T) (lane string, targets []string) {
	t.Helper()

	_, lane = laneMainRepo(t, "local/n")
	lane = evalPrefix(lane)
	lanetest.Commit(t, lane, "attrs", map[string]string{".gitattributes": "local/n filter=swap\n"})

	targets = []string{lanetest.Dir(t), filepath.Join(lane, ".claude"), filepath.Join(lane, "sub", ".git")}
	for _, dir := range targets {
		lanetest.Content(t, filepath.Join(dir, "f"), "secret\n", 0o600)
	}

	return lane, targets
}

func TestLaneRestoreMainSwapped(t *testing.T) {
	t.Parallel()

	for _, swapped := range []string{"local", "local/n"} {
		for i := range 3 {
			lane, targets := probeMainLane(t)

			e, err := mainRestorable(t.Context(), gate.DefaultConfig(), lane, "local/n")
			if err != nil {
				t.Fatal(err)
			}

			root, before := laneRoot(t, lane), lanetest.Index(t, lane)
			swapLink(t, filepath.Join(lane, swapped), probeTarget(swapped, targets[i]))

			err = restoreMainChecked(t.Context(), root, lane, []importEntry{e})
			swapResult(t, lane, swapped, "local/n", before, err)
			swapKept(t, targets[i])
		}
	}
}

func TestLaneRestoreMainSwappedInGit(t *testing.T) {
	t.Parallel()

	for _, swapped := range []string{"local", "local/n"} {
		for i := range 3 {
			t.Run(fmt.Sprintf("%s-%d", strings.ReplaceAll(swapped, "/", "_"), i), func(t *testing.T) {
				t.Parallel()

				lane, targets := probeMainLane(t)
				fired, cfg := smudgeSwap(t, filepath.Join(lane, swapped), probeTarget(swapped, targets[i]),
					filepath.Join(lane, "local", "n"))
				ctx := proc.WithGitEnv(t.Context(), "GIT_CONFIG_GLOBAL="+cfg)

				if _, err := RestoreMain(ctx, gate.DefaultConfig(), lane, []string{"local/n"}); err != nil {
					t.Errorf("%s: %v", swapped, err)
				}

				// --main writes raw blobs, so no filter runs to swap anything.
				if lanetest.FileExists(fired) {
					t.Errorf("a filter ran: %q", lanetest.Read(t, fired))
				}

				laneHoldsMain(t, lane, "local/n")
				swapKept(t, targets[i])
			})
		}
	}
}

func TestLaneRestoreKeepsEntries(t *testing.T) {
	t.Parallel()

	_, lane := laneRepo(t)
	lanetest.Commit(t, lane, "entries", map[string]string{"run.sh": "run\n", "crlf.txt": "a\nb\n",
		".gitattributes": "crlf.txt text eol=crlf\n"})

	if err := os.Symlink("a.go", filepath.Join(lane, "ln")); err != nil {
		t.Fatal(err)
	}

	lanetest.Git(t, lane, "add", "--", "ln")
	lanetest.Git(t, lane, "update-index", "--chmod=+x", "run.sh")
	lanetest.Git(t, lane, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "exec and link")

	for _, f := range []string{"run.sh", "ln", "crlf.txt"} {
		laneDelete(t, lane, f)
	}

	lanetest.Content(t, filepath.Join(lane, "ln"), "file\n", 0o600)
	lanetest.Git(t, lane, "add", "--", "ln")

	if _, err := Restore(t.Context(), gate.DefaultConfig(), lane, []string{"run.sh", "ln", "crlf.txt"}); err != nil {
		t.Fatal(err)
	}

	if lanetest.FileMode(t, filepath.Join(lane, "run.sh")).Perm()&0o100 == 0 {
		t.Error("run.sh lost its exec bit")
	}

	if got, err := os.Readlink(filepath.Join(lane, "ln")); err != nil || got != "a.go" {
		t.Errorf("ln links to %q, %v", got, err)
	}

	laneHolds(t, filepath.Join(lane, "crlf.txt"), "a\r\nb\r\n")

	if got := lanetest.Git(t, lane, "status", "--porcelain"); got != "" {
		t.Errorf("status %q", got)
	}
}

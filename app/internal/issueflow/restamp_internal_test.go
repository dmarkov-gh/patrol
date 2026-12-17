package issueflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/proc"
)

func readText(t *testing.T, file string) string {
	t.Helper()

	data, err := os.ReadFile(file)
	noErr(t, err)

	return string(data)
}

// quotePaths turns core.quotePath on as the key past TestMain's four, once the caller counts five: patrol refuses it in
// a repo's own config.
func quotePaths(t *testing.T) {
	t.Helper()

	t.Setenv("GIT_CONFIG_KEY_4", "core.quotePath")
	t.Setenv("GIT_CONFIG_VALUE_4", "true")
}

func TestRestampRewritesNonASCIIFiles(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "5")
	quotePaths(t)

	r, _, root := newRunner(t)

	const tracked, untracked, deleted = "docs/ссылка.md", "docs/черновик.md", "docs/лишний.md"

	moveMain(t, root, deleted, "see "+oldStamp+"\n")

	id := takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, migrationsDir, oldStamp), "-- lane\n")
	put(t, filepath.Join(wt, tracked), "see "+oldStamp+"\n")
	git(t, wt, "rm", "-q", "--", deleted)
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "lane migration")
	put(t, filepath.Join(wt, untracked), "see "+oldStamp+"\n")
	moveMain(t, root, migrationsDir+mainStamp, "-- main\n")

	_, err := r.restamp(t.Context(), wt, mainBranch)
	noErr(t, err)

	name := laneMigrations(t, wt)[0]
	if name == oldStamp {
		t.Fatalf("migration kept %q", name)
	}

	want := "see " + name

	for _, p := range []string{tracked, untracked} {
		if got := readText(t, filepath.Join(wt, p)); got != want+"\n" {
			t.Errorf("%s holds %q, want %q", p, got, want)
		}

		if got := git(t, wt, "show", ":"+p); got != want {
			t.Errorf("%s staged %q, want %q", p, got, want)
		}
	}

	if _, err = os.Lstat(filepath.Join(wt, deleted)); !os.IsNotExist(err) {
		t.Errorf("deleted file: %v, want it gone", err)
	}
}

func TestRestampKeepsNonASCIIConflicts(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "5")
	quotePaths(t)

	r, _, root := newRunner(t)

	const marked, bare = "docs/спор.md", "docs/удалён.md"

	put(t, filepath.Join(root, bare), "base\n")
	moveMain(t, root, marked, "base\n")

	id := takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, migrationsDir, oldStamp), "-- lane\n")
	put(t, filepath.Join(wt, marked), "lane "+oldStamp+"\n")
	put(t, filepath.Join(wt, bare), "lane "+oldStamp+"\n")
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "lane migration")

	put(t, filepath.Join(root, migrationsDir, mainStamp), "-- main\n")
	put(t, filepath.Join(root, marked), "main\n")
	git(t, root, "rm", "-q", "--", bare)
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edits")

	if out, err := exec.CommandContext(t.Context(), "git", "-C", wt, "merge", mainBranch).CombinedOutput(); err == nil {
		t.Fatalf("merge passed, want a conflict\n%s", out)
	}

	_, err := r.restamp(t.Context(), wt, mainBranch)
	noErr(t, err)

	name := laneMigrations(t, wt)[1]
	got := readText(t, filepath.Join(wt, marked))
	mustContain(t, "marked conflict", got, "lane "+name+"\n", "<<<<<<< ")

	if strings.Contains(got, oldStamp) {
		t.Errorf("marked conflict keeps the old name: %q", got)
	}

	if got = readText(t, filepath.Join(wt, bare)); got != "lane "+oldStamp+"\n" {
		t.Errorf("conflict without markers rewritten: %q", got)
	}

	stages, err := proc.UnmergedStages(t.Context(), wt)
	noErr(t, err)

	for _, p := range []string{marked, bare} {
		if stages[p] == nil {
			t.Errorf("%s is no longer unmerged", p)
		}
	}
}

package proc

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// conflictRepo is a repo on main whose merge of lane left a both-changed, a deleted-by-lane and a non-ASCII path
// unmerged; the index is of the given version.
func conflictRepo(t *testing.T, version string) string {
	t.Helper()

	dir, _ := gitRepo(t)
	mustRaw(t, dir, "branch", "-M", "main")
	mustRaw(t, dir, "update-index", "--index-version", version)

	paths := []string{"both.txt", "gone.txt", "ü.txt"}
	write := func(text string, rel ...string) {
		for _, p := range rel {
			if err := os.WriteFile(filepath.Join(dir, p), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	write("base\n", paths...)
	mustRaw(t, dir, "add", "-A")
	mustRaw(t, dir, "commit", "-q", "-m", "base")
	mustRaw(t, dir, "branch", "lane")
	write("main\n", paths...)
	mustRaw(t, dir, "commit", "-q", "-am", "main")
	mustRaw(t, dir, "checkout", "-q", "lane")
	write("lane\n", "both.txt", "ü.txt")
	mustRaw(t, dir, "rm", "-q", "gone.txt")
	mustRaw(t, dir, "commit", "-q", "-am", "lane")
	mustRaw(t, dir, "checkout", "-q", "main")

	// Exit 1 is the conflict itself.
	_ = rawGit(t, dir, "merge", "lane").Run()

	return dir
}

func TestUnmergedStagesMatchLsFiles(t *testing.T) {
	t.Parallel()

	check := func(t *testing.T, dir string, gitProcesses int) {
		t.Helper()

		out, err := rawGit(t, dir, "ls-files", "-u", "-z").Output()
		if err != nil {
			t.Fatal(err)
		}

		want := parseLsFilesStages(string(out))
		if len(want) != 3 {
			t.Fatalf("ls-files names %v, want 3 unmerged paths", want)
		}

		host := NewHost()

		var spawned int

		defer host.TraceGit(func(string, []string) { spawned++ })()

		got, err := UnmergedStages(With(t.Context(), host), dir)
		if err != nil || !reflect.DeepEqual(got, want) || spawned != gitProcesses {
			t.Errorf("UnmergedStages = %v, %v after %d git processes; ls-files %v, want %d", got, err, spawned, want, gitProcesses)
		}
	}

	for _, v := range []string{"2", "3", "4"} {
		t.Run("version "+v, func(t *testing.T) {
			t.Parallel()

			check(t, conflictRepo(t, v), 0)
		})
	}

	t.Run("a linked worktree", func(t *testing.T) {
		t.Parallel()

		dir := conflictRepo(t, "2")
		mustRaw(t, dir, "merge", "--abort")

		wt := filepath.Join(t.TempDir(), "wt")
		mustRaw(t, dir, "worktree", "add", "-q", "-b", "other", wt, "main")
		_ = rawGit(t, wt, "merge", "lane").Run()

		check(t, wt, 0)
	})

	t.Run("a clean index has none", func(t *testing.T) {
		t.Parallel()

		dir, _ := gitRepo(t)

		got, err := UnmergedStages(t.Context(), dir)
		if err != nil || len(got) != 0 {
			t.Errorf("UnmergedStages = %v, %v; want none", got, err)
		}
	})

	t.Run("a split index is left to git", func(t *testing.T) {
		t.Parallel()

		dir := conflictRepo(t, "2")
		mustRaw(t, dir, "update-index", "--split-index")

		check(t, dir, 1)
	})
}

func TestIndexGitlinksMatchLsFiles(t *testing.T) {
	t.Parallel()

	for _, v := range []string{"2", "3", "4"} {
		t.Run("version "+v, func(t *testing.T) {
			t.Parallel()

			dir, _ := gitRepo(t)
			mustRaw(t, dir, "update-index", "--index-version", v)

			for _, rel := range []string{"a/sub", "a/sub-two", "b/deep/x"} {
				nestedRepo(t, dir, rel)
			}

			if err := os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}

			mustRaw(t, dir, "add", "plain.txt")
			// An intent-to-add entry sets the extended flags of version 3.
			if err := os.WriteFile(filepath.Join(dir, "later.txt"), []byte("y"), 0o600); err != nil {
				t.Fatal(err)
			}

			mustRaw(t, dir, "add", "-N", "later.txt")

			out, err := listIndex(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}

			got, ok := indexGitlinks(dir)
			if want := parseGitlinks(out); !ok || !slices.Equal(got, want) {
				t.Errorf("indexGitlinks = %v, %v; ls-files %v", got, ok, want)
			}
		})
	}

	t.Run("a split index is left to git", func(t *testing.T) {
		t.Parallel()

		dir, _ := gitRepo(t)
		nestedRepo(t, dir, "sub")
		mustRaw(t, dir, "update-index", "--split-index")

		if got, ok := indexGitlinks(dir); ok {
			t.Errorf("indexGitlinks = %v, true; want false", got)
		}
	})
}

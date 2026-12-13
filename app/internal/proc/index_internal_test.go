package proc

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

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

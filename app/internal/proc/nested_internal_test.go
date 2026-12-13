package proc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// nestedRepo is a repo at rel under top with one commit, recorded as a gitlink of its parent repo.
func nestedRepo(t *testing.T, parent, rel string) string {
	t.Helper()

	dir := filepath.Join(parent, rel)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	mustRaw(t, dir, "init", "-q")
	mustRaw(t, dir, "commit", "-q", "--allow-empty", "-m", "sub")
	mustRaw(t, parent, "add", rel)

	return dir
}

//nolint:paralleltest // t.Setenv
func TestGitChecksNestedConfig(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	// One Host, so the passes below are cached.
	h := NewHost()
	passes := func(t *testing.T, dir string) {
		t.Helper()

		if _, err := Git(With(t.Context(), h), dir, "status", "--porcelain"); err != nil {
			t.Errorf("status: %v", err)
		}
	}
	refused := func(t *testing.T, dir string) {
		t.Helper()

		for _, args := range [][]string{{"status"}, {"diff"}, {"add", "-A"}} {
			if _, err := Git(With(t.Context(), h), dir, args...); !errors.Is(err, ErrConfigKey) {
				t.Errorf("%v: %v, want ErrConfigKey", args, err)
			}
		}
	}

	for name, depth := range map[string][]string{"one level": {"a"}, "two levels": {"a", "b"}} {
		t.Run(name+" after a cached pass", func(t *testing.T) {
			dir, _ := gitRepo(t)
			sub := dir

			for _, rel := range depth {
				sub = nestedRepo(t, sub, rel)
			}

			passes(t, dir)
			passes(t, dir)
			mustRaw(t, sub, "config", "filter.x.clean", "/x")
			refused(t, dir)

			if err := os.Mkdir(filepath.Join(dir, "inside"), 0o750); err != nil {
				t.Fatal(err)
			}

			refused(t, filepath.Join(dir, "inside"))
		})
	}

	t.Run("an absorbed submodule", func(t *testing.T) {
		dir, _ := gitRepo(t)
		origin, _ := gitRepo(t)
		mustRaw(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", origin, "themes/m")

		gitDir := filepath.Join(dir, ".git", "modules", "themes", "m")
		passes(t, dir)

		// The same key naming any other dir moves the submodule's worktree.
		mustRaw(t, dir, "config", "-f", filepath.Join(gitDir, "config"), "core.worktree", t.TempDir())
		refused(t, dir)
	})

	t.Run("an unpopulated gitlink", func(t *testing.T) {
		dir, _ := gitRepo(t)
		sub := nestedRepo(t, dir, "a")

		if err := os.RemoveAll(filepath.Join(sub, ".git")); err != nil {
			t.Fatal(err)
		}

		passes(t, dir)
	})

	t.Run("a .git file naming nothing", func(t *testing.T) {
		dir, _ := gitRepo(t)
		sub := nestedRepo(t, dir, "a")

		if err := os.RemoveAll(filepath.Join(sub, ".git")); err != nil {
			t.Fatal(err)
		}

		write(t, filepath.Join(sub, ".git"), "gitdir: /nowhere\n")

		if _, err := Git(t.Context(), dir, "status"); err == nil {
			t.Error("a nested config that cannot be listed passed")
		}
	})
}

package proc

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestShortSymrefMatchesGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	raw := func(args ...string) {
		t.Helper()

		if out, err := rawGit(t, dir, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	h := NewHost()
	ctx := With(t.Context(), h)
	spawned := 0

	stop := h.TraceGit(func(string, []string) { spawned++ })
	defer stop()

	check := func(d, ref string, processes int) {
		t.Helper()

		spawned = 0
		out, gerr := rawGit(t, d, "symbolic-ref", "--short", "-q", ref).Output()
		want, code := strings.TrimSpace(string(out)), -1

		if gerr != nil {
			code = 1
		}

		got, err := ShortSymref(ctx, d, ref)
		if got != want || ExitCode(err) != code || (err == nil) != (gerr == nil) {
			t.Errorf("%s %s: %q %v, git says %q %v", d, ref, got, err, want, gerr)
		}

		if spawned != processes {
			t.Errorf("%s %s: %d git processes, want %d", d, ref, spawned, processes)
		}
	}

	const origin = "refs/remotes/origin/HEAD"

	raw("branch", "-M", "main")
	check(dir, headRef, 0)
	check(dir, origin, 0)

	raw("update-ref", "refs/remotes/origin/main", "HEAD")
	raw("symbolic-ref", origin, "refs/remotes/origin/main")
	raw("worktree", "add", "-q", "-b", "lane", wt)
	check(dir, origin, 0)
	check(wt, headRef, 0)

	raw("tag", "main")
	check(dir, headRef, 1)

	raw("checkout", "-q", "--detach")
	check(dir, headRef, 0)
}

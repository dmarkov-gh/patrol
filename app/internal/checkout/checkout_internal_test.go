package checkout

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"patrol/internal/proc"
)

func sh(t *testing.T, dir, script string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "sh", "-ec", script)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	cmd.Env = append(cmd.Env, proc.Unsigned()...)

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %s", script, out)
	}
}

func realDir(t *testing.T, p string) string {
	t.Helper()

	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}

	return r
}

func TestCheckedOutAt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, `git init -q -b main x
cd x && git commit -q --allow-empty -m base && git worktree add -q -b wt ../wt`)

	R, wt := filepath.Join(dir, "x"), filepath.Join(dir, "wt")

	for _, c := range []struct{ branch, except, want string }{
		{"main", "", R}, {"wt", "", wt}, {"wt", wt, ""}, {"nope", "", ""},
	} {
		got, err := CheckedOutAt(t.Context(), R, c.branch, c.except)
		if err != nil {
			t.Fatal(err)
		}

		if got != "" {
			got = realDir(t, got)
		}

		if want := c.want; want != "" {
			want = realDir(t, want)

			if got != want {
				t.Errorf("%s except %q: %q, want %q", c.branch, c.except, got, want)
			}
		} else if got != "" {
			t.Errorf("%s except %q: %q, want none", c.branch, c.except, got)
		}
	}

	if _, err := CheckedOutAt(t.Context(), dir, "main", ""); err == nil {
		t.Error("no error outside a repo")
	}
}

func TestAddKindsAndDrop(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sh(t, dir, "git init -q -b main x\ncd x && git commit -q --allow-empty -m base && git branch old")

	R := filepath.Join(dir, "x")

	for _, c := range []struct {
		kind          Kind
		branch, start string
	}{
		{NewBranch, "n", "main"}, {ResetBranch, "r", "main"}, {ExistingBranch, "old", ""}, {Detached, "", "main"},
	} {
		wt := filepath.Join(dir, "wt", c.branch+"d")
		if err := Add(t.Context(), R, wt, c.kind, c.branch, c.start); err != nil {
			t.Fatalf("kind %d: %v", c.kind, err)
		}

		if ok, err := Registered(t.Context(), R, wt); err != nil || !ok {
			t.Fatalf("kind %d: registered %v, %v", c.kind, ok, err)
		}

		if err := Drop(t.Context(), R, wt); err != nil {
			t.Fatalf("kind %d: drop: %v", c.kind, err)
		}

		if _, err := os.Stat(wt); err == nil {
			t.Errorf("kind %d: dir left", c.kind)
		}
	}

	stray := filepath.Join(dir, "stray")
	if err := os.Mkdir(stray, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := Drop(t.Context(), R, stray); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(stray); err == nil {
		t.Error("unregistered dir left")
	}
}

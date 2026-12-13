package devkube

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func gitEnv(t *testing.T) {
	t.Helper()

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "commit.gpgsign")
	t.Setenv("GIT_CONFIG_VALUE_0", "false")

	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}

	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@t")
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// baselineRepo is a worktree with a.txt and dir/b.txt committed and a.txt edited since.
func baselineRepo(t *testing.T) string {
	t.Helper()

	gitEnv(t)

	wt := t.TempDir()
	gitIn(t, wt, "init", "-q")
	writeFile(t, filepath.Join(wt, "a.txt"), "a\n")
	writeFile(t, filepath.Join(wt, "dir", "b.txt"), "b\n")
	gitIn(t, wt, "add", ".")
	gitIn(t, wt, "commit", "-q", "-m", "one")
	writeFile(t, filepath.Join(wt, "a.txt"), "a, edited before\n")

	return wt
}

// savedBaseline captures the worktree and reads the baseline back from disk.
func savedBaseline(t *testing.T, wt string) *Baseline {
	t.Helper()

	base, err := Capture(t.Context(), wt)
	if err != nil {
		t.Fatal(err)
	}

	path := BaselinePath(t.TempDir(), 5)
	writeFile(t, path, "")

	if err = base.Save(path); err != nil {
		t.Fatal(err)
	}

	if base, err = LoadBaseline(path); err != nil {
		t.Fatal(err)
	}

	return base
}

// A baseline puts the worktree back: edited files restored, new ones removed, the edit from before kept.
//
//nolint:paralleltest // sets git env
func TestBaselineRevert(t *testing.T) {
	wt := baselineRepo(t)
	base := savedBaseline(t, wt)

	if changed, moved, err := base.Changes(t.Context(), wt); err != nil || moved || len(changed) != 0 {
		t.Fatalf("Changes at the baseline = %v %v %v, want none", changed, moved, err)
	}

	writeFile(t, filepath.Join(wt, "a.txt"), "a, edited by the step\n")
	writeFile(t, filepath.Join(wt, "dir", "b.txt"), "b, edited\n")
	writeFile(t, filepath.Join(wt, "new.txt"), "new\n")
	writeFile(t, filepath.Join(wt, "dir2", "n.txt"), "new\n")
	gitIn(t, wt, "add", "dir/b.txt")

	changed, moved, err := base.Revert(t.Context(), wt)
	if err != nil || moved {
		t.Fatalf("Revert = %v %v %v", changed, moved, err)
	}

	if want := []string{"a.txt", "dir/b.txt", "dir2/n.txt", "new.txt"}; !slices.Equal(changed, want) {
		t.Errorf("reverted %v, want %v", changed, want)
	}

	if st := gitIn(t, wt, "status", "--porcelain"); st != "M a.txt" {
		t.Errorf("status after revert %q, want only the edit from before", st)
	}

	if got, _ := os.ReadFile(filepath.Join(wt, "a.txt")); string(got) != "a, edited before\n" {
		t.Errorf("a.txt = %q, want the content at the baseline", got)
	}
}

//nolint:paralleltest // sets git env
func TestBaselineResetsACommit(t *testing.T) {
	gitEnv(t)

	wt := t.TempDir()
	gitIn(t, wt, "init", "-q")
	writeFile(t, filepath.Join(wt, "a.txt"), "a\n")
	gitIn(t, wt, "add", ".")
	gitIn(t, wt, "commit", "-q", "-m", "one")

	base, err := Capture(t.Context(), wt)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(wt, "a.txt"), "a2\n")
	writeFile(t, filepath.Join(wt, "added.txt"), "x\n")
	gitIn(t, wt, "add", ".")
	gitIn(t, wt, "commit", "-q", "-m", "two")

	changed, moved, err := base.Revert(t.Context(), wt)
	if err != nil || !moved {
		t.Fatalf("Revert = %v %v %v, want HEAD moved", changed, moved, err)
	}

	if head := gitIn(t, wt, "rev-parse", "HEAD"); head != base.Head {
		t.Errorf("HEAD %s, want %s", head, base.Head)
	}

	if st := gitIn(t, wt, "status", "--porcelain"); st != "" {
		t.Errorf("status after reset %q, want clean", st)
	}
}

func TestBaselinePathOldName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if got, want := BaselinePath(dir, 7), filepath.Join(dir, "steps", "devkube-7.json"); got != want {
		t.Errorf("fresh step = %s, want %s", got, want)
	}

	old := filepath.Join(dir, "steps", "devenv-7.json")
	writeFile(t, old, "{}")

	if got := BaselinePath(dir, 7); got != old {
		t.Errorf("only the old file = %s, want %s", got, old)
	}

	fresh := filepath.Join(dir, "steps", "devkube-7.json")
	writeFile(t, fresh, "{}")

	if got := BaselinePath(dir, 7); got != fresh {
		t.Errorf("both files = %s, want %s", got, fresh)
	}
}

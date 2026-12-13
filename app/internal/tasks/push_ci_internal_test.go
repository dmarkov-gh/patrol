package tasks

import "testing"

// RunsCI is false for a head without a root .gitlab-ci.yml, true with it, and true when git cannot answer.
func TestRunsCI(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	if tk.RunsCI(ctx, "x", "A-1") {
		t.Error("a head without .gitlab-ci.yml runs CI")
	}

	sh(t, W, "echo 'x: {script: [true]}' > .gitlab-ci.yml && git add .gitlab-ci.yml && git commit -q -m ci")

	if !tk.RunsCI(ctx, "x", "A-1") {
		t.Error("a head with .gitlab-ci.yml runs no CI")
	}

	sh(t, W, "git rm -q .gitlab-ci.yml && mkdir sub && echo y > sub/.gitlab-ci.yml && git add sub && git commit -q -m nested")

	if tk.RunsCI(ctx, "x", "A-1") {
		t.Error("a nested .gitlab-ci.yml counts as the root config")
	}

	if !tk.RunsCI(ctx, "x", "no-such-branch") {
		t.Error("a missing worktree runs no CI")
	}
}

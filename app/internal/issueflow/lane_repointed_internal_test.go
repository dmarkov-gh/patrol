package issueflow

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// repoint is one substitution of a worktree's .git: spoil makes it and returns the git dirs git would then use, each
// with the dir to read its refs from.
type repoint struct {
	name  string
	spoil func(t *testing.T, r *Runner, root, wt string) map[string]string
}

func gitDirOf(t *testing.T, dir string) string {
	t.Helper()

	return git(t, dir, "rev-parse", "--absolute-git-dir")
}

func newRepoAt(t *testing.T, dir string) {
	t.Helper()
	noErr(t, os.MkdirAll(dir, 0o700))
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "init")
}

func pointGit(t *testing.T, wt, gitDir string) {
	t.Helper()
	put(t, filepath.Join(wt, ".git"), "gitdir: "+gitDir+"\n")
}

var repoints = []repoint{
	{"main .git", func(t *testing.T, _ *Runner, root, wt string) map[string]string {
		t.Helper()

		dir := gitDirOf(t, root)
		pointGit(t, wt, dir)

		return map[string]string{dir: root}
	}},
	{"another worktree's git dir", func(t *testing.T, r *Runner, root, wt string) map[string]string {
		t.Helper()

		other := r.Worktree(99)
		git(t, root, "worktree", "add", "-q", "-b", Branch(99), other, "main")

		dir := gitDirOf(t, other)
		pointGit(t, wt, dir)

		return map[string]string{dir: other}
	}},
	{"foreign repo", func(t *testing.T, _ *Runner, _, wt string) map[string]string {
		t.Helper()

		foreign := t.TempDir()
		newRepoAt(t, foreign)

		dir := gitDirOf(t, foreign)
		pointGit(t, wt, dir)

		return map[string]string{dir: foreign}
	}},
	{"removed .git", func(t *testing.T, r *Runner, _, wt string) map[string]string {
		t.Helper()
		newRepoAt(t, r.paths.Work)
		noErr(t, os.Remove(filepath.Join(wt, ".git")))

		return map[string]string{gitDirOf(t, r.paths.Work): r.paths.Work}
	}},
}

// gitStates is each git dir's index and HEAD bytes and the refs and HEAD commit its repo shows.
func gitStates(t *testing.T, dirs map[string]string) string {
	t.Helper()

	var b strings.Builder

	for gitDir, wt := range dirs {
		for _, f := range []string{"index", "HEAD"} {
			data, err := os.ReadFile(filepath.Join(gitDir, f))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}

			b.Write(data)
		}

		// The sketch and lane branches are the runner's own to drop.
		b.WriteString(git(t, wt, "for-each-ref", "refs/heads/main", "refs/heads/"+Branch(99), "refs/patrol"))
		b.WriteString(git(t, wt, "--git-dir="+gitDir, "rev-parse", "HEAD"))
	}

	return b.String()
}

func refused(t *testing.T, what string, err error) {
	t.Helper()

	if err == nil || !strings.Contains(err.Error(), proc.ErrCommonDir.Error()) {
		t.Errorf("%s: %v, want the ErrCommonDir refusal", what, err)
	}
}

func TestRunnerRefusesRepointedLane(t *testing.T) {
	t.Parallel()

	for _, c := range repoints {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			ctx := t.Context()

			id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser, Title: "Repoint"})
			noErr(t, err)

			item, err := r.t.Get(ctx, id)
			noErr(t, err)

			wt := r.Worktree(id)
			git(t, root, "worktree", "add", "-q", "-b", Branch(id), wt, "main")
			put(t, filepath.Join(wt, "ui", "hero.txt"), "hero\n")

			others := c.spoil(t, r, root, wt)
			before := gitStates(t, others)

			_, _, err = r.state(ctx, id)
			refused(t, "state", err)

			_, err = r.laneEmpty(ctx, wt)
			refused(t, "laneEmpty", err)

			_, err = r.land.LandMain(ctx, id, "Land")
			refused(t, "landMain", err)

			refused(t, "commitSketch", r.commitSketch(ctx, id))

			r.checks.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
				t.Errorf("checks ran %v", argv)

				return 0, nil
			}

			end := r.issueChecks(ctx, &item, wt, []string{"app/a.go"}, time.Minute, false)
			if end.Result != tracker.ResBlocked || !strings.Contains(end.Output.Report, proc.ErrCommonDir.Error()) {
				t.Errorf("checks: %s %q, want blocked on the refusal", end.Result, end.Output.Report)
			}

			if after := gitStates(t, others); after != before {
				t.Error("another git dir changed")
			}
		})

		t.Run("adopted sketch, "+c.name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			ctx := t.Context()

			wt, err := r.AddSketch(ctx, sketchRun, "")
			noErr(t, err)
			put(t, filepath.Join(wt, "ui", "hero.txt"), "hero\n")

			others := c.spoil(t, r, root, wt)
			before := gitStates(t, others)

			refused(t, "AdoptChatTree", r.AdoptChatTree(ctx, sketchRun, 7, "Sketch"))

			if after := gitStates(t, others); after != before {
				t.Error("another git dir changed")
			}
		})
	}
}

func TestRunnerPassesMovedSketch(t *testing.T) {
	t.Parallel()

	r, _, id := adoptedSketch(t)

	if got := filepath.Base(gitDirOf(t, r.Worktree(id))); got != SketchLane(sketchRun) {
		t.Fatalf("git dir %s, want the sketch's own", got)
	}

	noErr(t, proc.CheckLane(r.Worktree(id)))

	if _, _, err := r.state(t.Context(), id); err != nil {
		t.Errorf("state of the moved sketch: %v", err)
	}
}

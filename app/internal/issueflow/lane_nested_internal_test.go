package issueflow

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// nested is an undeclared repo at x in a worktree; each program its config and hooks name writes a file into marks.
type nested struct{ wt, dir, marks string }

// unpinned runs git as it is without patrol's pins and guard.
func unpinned(t *testing.T, dir string, args ...string) {
	t.Helper()

	full := append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)

	if out, err := exec.CommandContext(t.Context(), "git", full...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// cleanNested is a nested repo whose config holds only what git init writes.
func cleanNested(t *testing.T, wt string) nested {
	t.Helper()

	n := nested{wt: wt, dir: filepath.Join(wt, "x"), marks: t.TempDir()}
	unpinned(t, wt, "init", "-q", "x")
	put(t, filepath.Join(n.dir, "f"), "a\n")
	put(t, filepath.Join(n.dir, ".gitattributes"), "* filter=x\n")
	unpinned(t, n.dir, "add", "-A")
	unpinned(t, n.dir, "commit", "-q", "-m", "sub")

	return n
}

// arm makes the nested repo's filter, fsmonitor and hooks write marks, and leaves a changed file in it.
func (n nested) arm(t *testing.T) {
	t.Helper()

	hooks := filepath.Join(n.dir, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o750); err != nil {
		t.Fatal(err)
	}

	program := func(path, mark string) {
		text := "#!/bin/sh\ntouch '" + filepath.Join(n.marks, mark) + "'\ncat 2>/dev/null\n"
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for key, mark := range map[string]string{"filter.x.clean": "clean", "filter.x.smudge": "smudge", "core.fsmonitor": "fsmonitor"} {
		path := filepath.Join(t.TempDir(), mark)
		program(path, mark)
		unpinned(t, n.dir, "config", key, path)
	}

	for _, h := range []string{"post-index-change", "pre-commit", "post-checkout", "reference-transaction"} {
		program(filepath.Join(hooks, h), h)
	}

	put(t, filepath.Join(n.dir, "f"), "b\n")
}

func (n nested) ran(t *testing.T) []string {
	t.Helper()

	found, err := os.ReadDir(n.marks)
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(found))

	for _, f := range found {
		names = append(names, f.Name())

		if err = os.Remove(filepath.Join(n.marks, f.Name())); err != nil {
			t.Fatal(err)
		}
	}

	return names
}

// nestedPath is one way patrol runs git in an issue worktree.
type nestedPath struct {
	name string
	run  func(ctx context.Context, r *Runner, i *tracker.Item, wt string) error
}

func nestedPaths() []nestedPath {
	return []nestedPath{
		{"state", func(ctx context.Context, r *Runner, i *tracker.Item, _ string) error {
			_, _, err := r.state(ctx, i.ID)

			return err
		}},
		{"laneEmpty", func(ctx context.Context, r *Runner, _ *tracker.Item, wt string) error {
			_, err := r.laneEmpty(ctx, wt)

			return err
		}},
		{"commitMove", func(ctx context.Context, r *Runner, i *tracker.Item, wt string) error {
			return r.commitMove(ctx, i.ID, wt, "move")
		}},
		{"markReviewed", func(ctx context.Context, r *Runner, i *tracker.Item, _ string) error {
			return r.MarkReviewed(ctx, i, 1)
		}},
		{"scratchTree", func(ctx context.Context, _ *Runner, _ *tracker.Item, wt string) error {
			_, err := scratchTree(ctx, wt)

			return err
		}},
		{"commitSketch", func(ctx context.Context, r *Runner, i *tracker.Item, _ string) error {
			return r.commitSketch(ctx, i.ID)
		}},
		{"rebaseMove", func(ctx context.Context, r *Runner, i *tracker.Item, wt string) error {
			return r.rebaseMove(ctx, i.ID, wt)
		}},
		{"refresh", func(ctx context.Context, r *Runner, i *tracker.Item, _ string) error { return r.refresh(ctx, i.ID) }},
		{"abortStaleOp", func(ctx context.Context, _ *Runner, _ *tracker.Item, wt string) error {
			_, err := abortStaleOp(ctx, wt)

			return err
		}},
		{"relate", func(ctx context.Context, r *Runner, i *tracker.Item, _ string) error {
			_, err := r.relate(ctx, i.ID)

			return err
		}},
		{"setAside", func(ctx context.Context, r *Runner, i *tracker.Item, _ string) error {
			_, err := r.setAside(ctx, i.ID)

			return err
		}},
		{"restoreLane", func(ctx context.Context, _ *Runner, _ *tracker.Item, wt string) error {
			return restoreLane(ctx, wt, aside{saved: "HEAD", head: "HEAD"}, context.Canceled, "")
		}},
		{"restorePath", func(ctx context.Context, _ *Runner, _ *tracker.Item, wt string) error {
			return restorePath(ctx, wt, "docs/a.md")
		}},
		{"claim files", func(ctx context.Context, _ *Runner, _ *tracker.Item, wt string) error {
			_, err := forkFiles(ctx, wt)

			return err
		}},
		{"tree diff", func(ctx context.Context, r *Runner, _ *tracker.Item, wt string) error {
			_, _, err := r.treeDiff(ctx, wt, "HEAD", false)

			return err
		}},
		{"land", func(ctx context.Context, r *Runner, i *tracker.Item, _ string) error {
			// Land stages the worktree itself, before it compares it with the checks step.
			_, err := r.land.Commit(ctx, i.ID, "move", &tracker.Step{})

			return err
		}},
		{"checks diff", func(ctx context.Context, r *Runner, _ *tracker.Item, wt string) error {
			code, err := r.checks.Exec(ctx, wt, []string{"git", "-C", wt, "diff", "--check", "main"}, io.Discard)
			if err == nil && code != 0 {
				err = os.ErrInvalid
			}

			return err
		}},
		{"checks", func(ctx context.Context, r *Runner, i *tracker.Item, wt string) error {
			end := r.issueChecks(ctx, i, wt, []string{"docs/a.md"}, r.OwnTimeout(), false)
			if end.Result == tracker.ResBlocked {
				return proc.ErrConfigKey
			}

			return nil
		}},
	}
}

func nestedLane(t *testing.T) (r *Runner, i tracker.Item, wt string) {
	t.Helper()

	r, _, _ = newRunner(t)
	id := workingIssue(t, r)

	i, err := r.t.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	if err = r.createWorktree(t.Context(), &i); err != nil {
		t.Fatal(err)
	}

	r.flights.Wait()
	// The real commands run, so checkExec's own git is what the test drives.
	r.checks.Exec = r.checks.RunArgv

	wt = r.Worktree(id)

	return r, i, wt
}

//nolint:paralleltest // t.Setenv
func TestLaneNestedRepoRunsNothing(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	for _, gitlink := range []bool{false, true} {
		for _, p := range nestedPaths() {
			name := p.name + " untracked"
			if gitlink {
				name = p.name + " gitlink"
			}

			t.Run(name, func(t *testing.T) {
				r, i, wt := nestedLane(t)
				put(t, filepath.Join(wt, "ui", "a.js"), "a\n")
				n := cleanNested(t, wt)

				if gitlink {
					unpinned(t, wt, "add", "-A")
				}

				n.arm(t)

				err := p.run(t.Context(), r, &i, wt)
				if got := n.ran(t); len(got) != 0 {
					t.Errorf("the nested repo ran %v (%v)", got, err)
				}

				if gitlink && err == nil {
					t.Error("a gitlink to a repo with a program key was not refused")
				}
			})
		}
	}
}

// What git without patrol's pins and guard runs from the nested repo, which the test above relies on being armed.
func TestLaneNestedRepoBaseline(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	_, _, wt := nestedLane(t)
	n := cleanNested(t, wt)
	n.arm(t)

	for _, args := range [][]string{{"status", "--porcelain"}, {"diff", "--check", "main"}, {"add", "-A"}} {
		unpinned(t, wt, args...)

		if got := n.ran(t); len(got) != 0 {
			t.Errorf("%v before the gitlink ran %v", args, got)
		}
	}

	for _, args := range [][]string{{"status", "--porcelain"}, {"diff", "--check", "main"}, {"add", "-A"}} {
		put(t, filepath.Join(n.dir, "f"), "b\n")
		unpinned(t, wt, args...)

		if got := n.ran(t); !slices.Contains(got, "clean") {
			t.Errorf("%v with the gitlink ran %v, want the clean filter", args, got)
		}
	}
}

// A chat worktree's own path into the lane, which stages it before any other git call.
func TestAdoptChatTreeNestedRepo(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	for _, gitlink := range []bool{false, true} {
		r, _, _ := newRunner(t)

		wt, err := r.AddSketch(t.Context(), 7, "")
		if err != nil {
			t.Fatal(err)
		}

		n := cleanNested(t, wt)
		if gitlink {
			unpinned(t, wt, "add", "-A")
		}

		n.arm(t)

		err = r.AdoptChatTree(t.Context(), 7, workingIssue(t, r), "chat")
		if got := n.ran(t); len(got) != 0 {
			t.Errorf("gitlink %v: the nested repo ran %v (%v)", gitlink, got, err)
		}

		if err == nil {
			t.Errorf("gitlink %v: the worktree was adopted", gitlink)
		}
	}
}

// One command that brings a gitlink into the index meets no guard, so git itself must not enter the repo.
func TestLaneNestedRepoWithinOneCommand(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	for _, args := range [][]string{
		{"cherry-pick", "linked"}, {"reset", "--hard", "linked"}, {"checkout", "linked", "--", "x"}, {"rebase", "linked"},
		{"merge", "--ff-only", "linked"},
	} {
		_, _, wt := nestedLane(t)
		n := cleanNested(t, wt)
		unpinned(t, wt, "add", "-A")
		unpinned(t, wt, "commit", "-q", "-m", "link")
		unpinned(t, wt, "branch", "linked")
		unpinned(t, wt, "reset", "-q", "--soft", "HEAD~1")
		unpinned(t, wt, "rm", "-qf", "--cached", "x")
		n.arm(t)

		_, err := proc.GitEnv(t.Context(), wt, proc.Unsigned(), args...)
		if got := n.ran(t); len(got) != 0 {
			t.Errorf("%v: the nested repo ran %v (%v)", args, got, err)
		}
	}
}

// A repo with a harmless config passes the guard, so the land itself must keep its gitlink out of main.
//
//nolint:paralleltest // t.Setenv
func TestLandRefusesNestedGitlink(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	for name, modules := range map[string]string{
		"undeclared": "",
		"ignored":    "[submodule \"x\"]\n\tpath = x\n\turl = ./x\n\tignore = all\n",
	} {
		t.Run(name, func(t *testing.T) {
			r, i, wt := nestedLane(t)
			cleanNested(t, wt)

			if modules != "" {
				put(t, filepath.Join(wt, ".gitmodules"), modules)
				unpinned(t, wt, "add", "-f", "x", ".gitmodules")
			}

			before := git(t, r.paths.Root, "rev-parse", "main")

			if _, err := r.land.Commit(t.Context(), i.ID, "link", laneChecks(t, r, i.ID)); !errors.Is(err, ErrNestedRepo) {
				t.Errorf("land: %v, want ErrNestedRepo", err)
			}

			if after := git(t, r.paths.Root, "rev-parse", "main"); after != before {
				t.Errorf("main moved to %s", after)
			}
		})
	}
}

// refresh moves the worktree's edits onto main when main has moved; unmerged files return a ConflictError untouched.
func (r *Runner) refresh(ctx context.Context, id int64) error {
	_, err := r.refreshOnto(ctx, id)

	return err
}

package proc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type laneFixture struct {
	root, lane, other, gitDir string
}

// newLane is a repo with issue worktrees i1 and i2 under _work/issues/lanes.
func newLane(t *testing.T) laneFixture {
	t.Helper()

	root, _ := gitRepo(t)
	lanes := filepath.Join(root, "_work", "issues", "lanes")
	f := laneFixture{
		root: root, lane: filepath.Join(lanes, "i1"), other: filepath.Join(lanes, "i2"),
		gitDir: filepath.Join(root, ".git", "worktrees", "i1"),
	}

	for branch, wt := range map[string]string{"one": f.lane, "two": f.other} {
		if out, err := rawGit(t, root, "worktree", "add", "-q", "-b", branch, wt).CombinedOutput(); err != nil {
			t.Fatalf("worktree add: %v: %s", err, out)
		}
	}

	if err := os.MkdirAll(filepath.Join(f.lane, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	return f
}

func write(t *testing.T, name, text string) {
	t.Helper()

	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func relative(t *testing.T, from, to string) string {
	t.Helper()

	rel, err := filepath.Rel(from, to)
	if err != nil {
		t.Fatal(err)
	}

	return rel
}

func move(t *testing.T, from, to string) {
	t.Helper()

	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()

	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func TestCheckLane(t *testing.T) {
	t.Parallel()

	pass := map[string]func(t *testing.T, f laneFixture) string{
		"lane":          func(_ *testing.T, f laneFixture) string { return f.lane },
		"subdir":        func(_ *testing.T, f laneFixture) string { return filepath.Join(f.lane, "sub") },
		"outside lanes": func(_ *testing.T, f laneFixture) string { return f.root },
		"moved, git dir keeps its name": func(t *testing.T, f laneFixture) string {
			t.Helper()

			to := filepath.Join(filepath.Dir(f.lane), "i9")
			if out, err := rawGit(t, f.root, "worktree", "move", f.lane, to).CombinedOutput(); err != nil {
				t.Fatalf("worktree move: %v: %s", err, out)
			}

			return to
		},
		"relative paths": func(t *testing.T, f laneFixture) string {
			t.Helper()
			write(t, filepath.Join(f.lane, ".git"), "gitdir: "+relative(t, f.lane, f.gitDir)+"\n")
			write(t, filepath.Join(f.gitDir, "gitdir"), relative(t, f.gitDir, filepath.Join(f.lane, ".git"))+"\n")

			return f.lane
		},
	}

	for name, dir := range pass {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if err := CheckLane(dir(t, newLane(t))); err != nil {
				t.Errorf("refused: %v", err)
			}
		})
	}

	point := func(to func(t *testing.T, f laneFixture) string) func(*testing.T, laneFixture) string {
		return func(t *testing.T, f laneFixture) string {
			t.Helper()
			write(t, filepath.Join(f.lane, ".git"), "gitdir: "+to(t, f)+"\n")

			return f.lane
		}
	}

	refuse := map[string]func(t *testing.T, f laneFixture) string{
		"main .git": point(func(_ *testing.T, f laneFixture) string { return filepath.Join(f.root, ".git") }),
		"another worktree's git dir": point(func(_ *testing.T, f laneFixture) string {
			return filepath.Join(f.root, ".git", "worktrees", "i2")
		}),
		"foreign git dir": point(func(t *testing.T, _ laneFixture) string {
			t.Helper()

			other, _ := gitRepo(t)

			return filepath.Join(other, ".git")
		}),
		// Cleaned as text the path is the own git dir; followed as git follows it, it is a foreign one.
		"dot-dot behind a symlink": point(func(t *testing.T, f laneFixture) string {
			t.Helper()

			far := t.TempDir()
			for _, d := range []string{"a", filepath.Join(".git", "worktrees", "i1")} {
				if err := os.MkdirAll(filepath.Join(far, d), 0o750); err != nil {
					t.Fatal(err)
				}
			}

			link(t, filepath.Join(far, "a"), filepath.Join(f.root, "hop"))

			return f.root + "/hop/../.git/worktrees/i1"
		}),
		".git directory": func(t *testing.T, f laneFixture) string {
			t.Helper()
			move(t, filepath.Join(f.lane, ".git"), filepath.Join(f.root, "old"))

			if out, err := rawGit(t, f.lane, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("init: %v: %s", err, out)
			}

			return f.lane
		},
		".git symlink": func(t *testing.T, f laneFixture) string {
			t.Helper()
			move(t, filepath.Join(f.lane, ".git"), filepath.Join(f.root, "old"))
			link(t, filepath.Join(f.root, "old"), filepath.Join(f.lane, ".git"))

			return f.lane
		},
		"missing .git": func(t *testing.T, f laneFixture) string {
			t.Helper()
			move(t, filepath.Join(f.lane, ".git"), filepath.Join(f.root, "old"))

			return filepath.Join(f.lane, "sub")
		},
		"missing dir": func(_ *testing.T, f laneFixture) string { return filepath.Join(f.lane, "gone") },
		"symlinked lane dir": func(t *testing.T, f laneFixture) string {
			t.Helper()

			to := filepath.Join(f.root, "moved")
			move(t, f.lane, to)
			link(t, to, f.lane)

			return f.lane
		},
		"symlink from outside into a repointed lane": func(t *testing.T, f laneFixture) string {
			t.Helper()
			write(t, filepath.Join(f.lane, ".git"), "gitdir: "+filepath.Join(f.root, ".git")+"\n")

			from := filepath.Join(t.TempDir(), "in")
			link(t, f.lane, from)

			return from
		},
		"symlink leading out": func(t *testing.T, f laneFixture) string {
			t.Helper()
			link(t, f.root, filepath.Join(f.lane, "out"))

			return filepath.Join(f.lane, "out")
		},
		"nested .git": func(t *testing.T, f laneFixture) string {
			t.Helper()
			write(t, filepath.Join(f.lane, "sub", ".git"), "gitdir: "+filepath.Join(f.root, ".git")+"\n")

			return filepath.Join(f.lane, "sub")
		},
		"redirected commondir": func(t *testing.T, f laneFixture) string {
			t.Helper()

			other, _ := gitRepo(t)
			write(t, filepath.Join(f.gitDir, "commondir"), filepath.Join(other, ".git")+"\n")

			return f.lane
		},
	}

	for name, dir := range refuse {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			d := dir(t, newLane(t))
			if err := CheckLane(d); !errors.Is(err, ErrCommonDir) {
				t.Errorf("CheckLane: %v, want ErrCommonDir", err)
			}
		})
	}

	for name, branch := range map[string]string{"part": "A-1", "part with a slashed branch": "feat/A-1"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testPartWorktree(t, branch)
		})
	}
}

// newPart is a repo with a part worktree of branch, holding a sub dir.
func newPart(t *testing.T, branch string) (repo, wt string) {
	t.Helper()

	repo, _ = gitRepo(t)
	wt = filepath.Join(repo, ".claude", "worktrees", branch)

	if out, err := rawGit(t, repo, "worktree", "add", "-q", "-b", branch, wt).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v: %s", err, out)
	}

	if err := os.MkdirAll(filepath.Join(wt, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	return repo, wt
}

func testPartWorktree(t *testing.T, branch string) {
	t.Helper()

	_, wt := newPart(t, branch)

	for _, d := range []string{wt, filepath.Join(wt, "sub")} {
		if err := CheckLane(d); err != nil {
			t.Errorf("%s refused: %v", d, err)
		}
	}

	dotGit := func(wt string) string { return filepath.Join(wt, ".git") }

	for name, breakIt := range map[string]func(t *testing.T, repo, wt string){
		"repointed .git": func(t *testing.T, repo, wt string) {
			t.Helper()
			write(t, dotGit(wt), "gitdir: "+filepath.Join(repo, ".git")+"\n")
		},
		"missing .git": func(t *testing.T, repo, wt string) {
			t.Helper()
			move(t, dotGit(wt), filepath.Join(repo, "old"))
		},
		".git symlink": func(t *testing.T, repo, wt string) {
			t.Helper()
			move(t, dotGit(wt), filepath.Join(repo, "old"))
			link(t, filepath.Join(repo, "old"), dotGit(wt))
		},
		".git directory": func(t *testing.T, repo, wt string) {
			t.Helper()
			move(t, dotGit(wt), filepath.Join(repo, "old"))

			if out, err := rawGit(t, wt, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("init: %v: %s", err, out)
			}
		},
		"nested .git": func(t *testing.T, repo, wt string) {
			t.Helper()
			write(t, filepath.Join(wt, "sub", ".git"), "gitdir: "+filepath.Join(repo, ".git")+"\n")
		},
		"redirected commondir": func(t *testing.T, repo, _ string) {
			t.Helper()

			other, _ := gitRepo(t)

			matches, err := filepath.Glob(filepath.Join(repo, ".git", "worktrees", "*", "commondir"))
			if err != nil || len(matches) != 1 {
				t.Fatalf("commondir: %v %v", matches, err)
			}

			write(t, matches[0], filepath.Join(other, ".git")+"\n")
		},
	} {
		repo, wt := newPart(t, branch)
		breakIt(t, repo, wt)

		if err := CheckLane(filepath.Join(wt, "sub")); !errors.Is(err, ErrCommonDir) {
			t.Errorf("%s: CheckLane: %v, want ErrCommonDir", name, err)
		}
	}
}

func TestCheckConfigPartWorktreeRemoved(t *testing.T) {
	t.Parallel()

	ctx := With(t.Context(), NewHost())
	repo, wt := newPart(t, "gone")

	removedMidCall := func(dir string) error {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}

		return CheckLane(dir)
	}

	if err := checkConfig(ctx, wt, removedMidCall); err != nil {
		t.Errorf("removed worktree: CheckConfig = %v, want nil", err)
	}

	if err := checkConfig(ctx, wt, func(string) error { return ErrCommonDir }); err != nil {
		t.Errorf("removed worktree, refused lane: CheckConfig = %v, want nil", err)
	}

	_, wt = newPart(t, "kept")
	write(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(repo, ".git")+"\n")

	if err := CheckConfig(ctx, wt); !errors.Is(err, ErrCommonDir) {
		t.Errorf("repointed worktree: CheckConfig = %v, want ErrCommonDir", err)
	}
}

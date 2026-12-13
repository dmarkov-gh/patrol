package paths

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"patrol/internal/proc"
)

func TestSyncOneNamesRefusedKey(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	repos := t.TempDir()
	R := filepath.Join(repos, "x")

	if err := os.MkdirAll(R, 0o750); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"init", "-q"}, {"config", "core.hooksPath", "/x"}} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", R}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	p := &Paths{Repos: repos}

	got, moved := p.syncOne(t.Context(), "x")
	if !strings.HasPrefix(got, "git fail") || !strings.Contains(got, "core.hookspath") {
		t.Errorf("syncOne = %q, want a git fail line naming core.hookspath", got)
	}

	if moved {
		t.Error("syncOne reports a refused checkout as moved")
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func writeText(t *testing.T, path, text string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// syncFixture is a repos dir holding checkout "x", cloned from a bare origin whose main another clone pushes to.
func syncFixture(t *testing.T) (repos, up string) {
	t.Helper()

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	origin, up, repos := filepath.Join(dir, "origin.git"), filepath.Join(dir, "up"), filepath.Join(dir, "repos")

	for _, d := range []string{origin, up, repos} {
		if err = os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	gitIn(t, origin, "init", "-q", "--bare", "-b", "main")
	gitIn(t, up, "clone", "-q", origin, ".")
	gitIn(t, up, "checkout", "-q", "-B", "main")
	writeText(t, filepath.Join(up, "f"), "one")
	gitIn(t, up, "add", "f")
	gitIn(t, up, "commit", "-q", "-m", "one")
	gitIn(t, up, "push", "-q", "origin", "main")
	gitIn(t, repos, "clone", "-q", origin, "x")
	gitIn(t, filepath.Join(repos, "x"), "remote", "set-head", "origin", "main")

	return repos, up
}

// plantHooks makes a fetch or a fast-forward in repo write marker.
func plantHooks(t *testing.T, repo, marker string) {
	t.Helper()

	for _, hook := range []string{"reference-transaction", "post-merge"} {
		path := filepath.Join(repo, ".git", "hooks", hook)
		writeText(t, path, "#!/bin/sh\ntouch '"+marker+"'\n")

		if err := os.Chmod(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSyncPlantedCheckout(t *testing.T) {
	t.Parallel()

	t.Run("hooks", testSyncRunsNoHook)

	for name, redirect := range map[string]func(t *testing.T, dotGit, away string){
		".git file": func(t *testing.T, dotGit, away string) {
			t.Helper()
			writeText(t, dotGit, "gitdir: "+away+"\n")
		},
		".git symlink": func(t *testing.T, dotGit, away string) {
			t.Helper()

			if err := os.Symlink(away, dotGit); err != nil {
				t.Fatal(err)
			}
		},
		"foreign commondir": func(t *testing.T, dotGit, away string) {
			t.Helper()

			if err := os.CopyFS(dotGit, os.DirFS(away)); err != nil {
				t.Fatal(err)
			}

			writeText(t, filepath.Join(dotGit, "commondir"), away+"\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			repos, marker := plantedCheckout(t)
			dotGit := filepath.Join(repos, "x", ".git")
			away := filepath.Join(filepath.Dir(repos), "away.git")

			if err := os.Rename(dotGit, away); err != nil {
				t.Fatal(err)
			}

			redirect(t, dotGit, away)

			before := treeOf(t, away)
			p := &Paths{Repos: repos}

			if _, err := p.Repo("x"); !errors.Is(err, ErrRepo) {
				t.Errorf("Repo = %v, want ErrRepo", err)
			}

			if line, moved := p.syncOne(t.Context(), "x"); line != "bad repo   x" || moved {
				t.Errorf("syncOne = %q, %v", line, moved)
			}

			if after := treeOf(t, away); after != before {
				t.Errorf("the other git dir changed:\n%s\n%s", before, after)
			}

			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Errorf("a hook ran: %v", err)
			}
		})
	}
}

// plantedCheckout is syncFixture with origin ahead and hooks in "x" that write marker.
func plantedCheckout(t *testing.T) (repos, marker string) {
	t.Helper()

	repos, up := syncFixture(t)
	R := filepath.Join(repos, "x")
	marker = filepath.Join(t.TempDir(), "hooked")

	if err := os.MkdirAll(filepath.Join(R, ".git", "hooks"), 0o750); err != nil {
		t.Fatal(err)
	}

	for _, hook := range []string{"reference-transaction", "post-merge", "post-checkout", "pre-commit", "commit-msg"} {
		path := filepath.Join(R, ".git", "hooks", hook)
		writeText(t, path, "#!/bin/sh\ntouch '"+marker+"'\n")

		if err := os.Chmod(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	writeText(t, filepath.Join(up, "f"), "two")
	gitIn(t, up, "commit", "-q", "-am", "two")
	gitIn(t, up, "push", "-q", "origin", "main")

	return repos, marker
}

func testSyncRunsNoHook(t *testing.T) {
	t.Parallel()

	repos, marker := plantedCheckout(t)
	p := &Paths{Repos: repos}

	failures, moved, _, err := p.Sync(t.Context(), []string{"x"})
	if err != nil || len(failures) != 0 || strings.Join(moved, ",") != "x" {
		t.Fatalf("Sync = %v, %v, %v", failures, moved, err)
	}

	R := filepath.Join(repos, "x")
	// What `repos show` and a commit run in a checkout.
	ReadCheckout(t.Context(), R)

	for _, args := range [][]string{
		{"fetch", "--quiet", "origin"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "c"},
	} {
		if _, err = proc.Git(t.Context(), R, args...); err != nil {
			t.Fatal(err)
		}
	}

	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("a hook of the checkout ran: %v", err)
	}
}

// treeOf lists dir's files with their sizes and times.
func treeOf(t *testing.T, dir string) string {
	t.Helper()

	var b strings.Builder

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		info, err := d.Info()
		if err == nil && !d.IsDir() {
			fmt.Fprintf(&b, "%s %d %d\n", path, info.Size(), info.ModTime().UnixNano())
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return b.String()
}

func TestSyncRefusesUnlistedRepo(t *testing.T) {
	t.Parallel()

	repos, up := syncFixture(t)
	x := filepath.Join(repos, "x")
	rel := "x/.claude/worktrees/n/sub"
	nested := filepath.Join(repos, rel)
	marker := filepath.Join(t.TempDir(), "hooked")

	writeText(t, filepath.Join(x, ".git", "info", "exclude"), ".claude/\n")
	gitIn(t, repos, "clone", "-q", filepath.Join(filepath.Dir(repos), "origin.git"), rel)
	gitIn(t, nested, "remote", "set-head", "origin", "main")
	writeText(t, filepath.Join(up, "f"), "two")
	gitIn(t, up, "commit", "-q", "-am", "two")
	gitIn(t, up, "push", "-q", "origin", "main")

	plantHooks(t, nested, marker)

	var (
		mu     sync.Mutex
		traced []string
	)

	h := proc.NewHost()

	stop := h.TraceGit(func(dir string, args []string) {
		if dir != nested && !strings.HasPrefix(dir, nested+string(filepath.Separator)) {
			return
		}

		mu.Lock()
		defer mu.Unlock()

		traced = append(traced, strings.Join(args, " "))
	})
	defer stop()

	failures, moved, n, err := (&Paths{Repos: repos}).Sync(proc.With(t.Context(), h), []string{"x", rel})

	stop()

	if err != nil || n != 2 {
		t.Fatalf("Sync = %v, %v, %d, %v", failures, moved, n, err)
	}

	if got, want := strings.Join(failures, "\n"), "bad repo   "+rel; got != want {
		t.Errorf("failures = %q, want %q", got, want)
	}

	if got := strings.Join(moved, ","); got != "x" {
		t.Errorf("moved = %q, want x", got)
	}

	mu.Lock()
	defer mu.Unlock()

	if len(traced) != 0 {
		t.Errorf("git ran in the unlisted repo: %q", traced)
	}

	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("a hook of the unlisted repo ran: %v", err)
	}
}

func TestSyncRenamedDefault(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, wantFailure, wantMoved string
		onNew                        bool
	}{
		{"on old branch", "off default x: main (default trunk)", "", false},
		{"clean on new branch", "", "x", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repos, up := syncFixture(t)
			R := filepath.Join(repos, "x")
			origin := filepath.Join(filepath.Dir(repos), "origin.git")

			gitIn(t, up, "branch", "-m", "trunk")
			gitIn(t, up, "push", "-q", "origin", "trunk")
			gitIn(t, origin, "symbolic-ref", "HEAD", "refs/heads/trunk")

			if tc.onNew {
				gitIn(t, R, "fetch", "-q", "origin")
				gitIn(t, R, "checkout", "-q", "-b", "trunk", "origin/trunk")
				gitIn(t, R, "branch", "-q", "-D", "main")
			}

			gitIn(t, origin, "branch", "-q", "-D", "main")

			writeText(t, filepath.Join(up, "f"), "two")
			gitIn(t, up, "commit", "-q", "-am", "two")
			gitIn(t, up, "push", "-q", "origin", "trunk")

			failures, moved, _, err := (&Paths{Repos: repos}).Sync(t.Context(), []string{"x"})
			if err != nil {
				t.Fatal(err)
			}

			if got := strings.Join(failures, "\n"); got != tc.wantFailure {
				t.Errorf("failures = %q, want %q", got, tc.wantFailure)
			}

			if got := strings.Join(moved, ","); got != tc.wantMoved {
				t.Errorf("moved = %q, want %q", got, tc.wantMoved)
			}
		})
	}
}

func TestSyncReportsMoved(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, mode, wantFailure, wantMoved string
	}{
		{"fast-forwarded", "push", "", "x"},
		{"up to date", "", "", ""},
		{"dirty", "dirty", "dirty      x: not fast-forwarded", ""},
		{"off default", "side", "off default x: side (default main)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			repos, up := syncFixture(t)
			R := filepath.Join(repos, "x")

			if tc.mode != "" {
				writeText(t, filepath.Join(up, "f"), "two")
				gitIn(t, up, "commit", "-q", "-am", "two")
				gitIn(t, up, "push", "-q", "origin", "main")
			}

			switch tc.mode {
			case "dirty":
				writeText(t, filepath.Join(R, "f"), "mine")
			case "side":
				gitIn(t, R, "checkout", "-q", "-b", "side")
			}

			failures, moved, n, err := (&Paths{Repos: repos}).Sync(t.Context(), []string{"x"})
			if err != nil || n != 1 {
				t.Fatalf("Sync = %v, %v, %d, %v", failures, moved, n, err)
			}

			if got := strings.Join(failures, "\n"); got != tc.wantFailure {
				t.Errorf("failures = %q, want %q", got, tc.wantFailure)
			}

			if got := strings.Join(moved, ","); got != tc.wantMoved {
				t.Errorf("moved = %q, want %q", got, tc.wantMoved)
			}
		})
	}
}

func TestSyncLimitFromPaths(t *testing.T) {
	t.Parallel()

	if got := (&Paths{}).syncLimit(); got != DefaultSyncParallel {
		t.Errorf("unset limit = %d, want %d", got, DefaultSyncParallel)
	}

	if got := (&Paths{SyncParallel: 3}).syncLimit(); got != 3 {
		t.Errorf("set limit = %d, want 3", got)
	}
}

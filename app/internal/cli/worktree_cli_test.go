package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"patrol/internal/app"
	lanes "patrol/internal/checkout/lane"
	"patrol/internal/checkout/lane/lanetest"
	"patrol/internal/gate"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/session"
)

func TestWorktreeImportRefusesSource(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	a.Paths.Repos = lanetest.Dir(t)

	src := lanetest.Source(t, filepath.Join(a.Paths.Repos, "gl", "docs"))
	dst := lanetest.Dir(t)
	linked := filepath.Join(a.Paths.Repos, "gl", "linked")

	lanetest.Git(t, src, "worktree", "add", "-q", "-b", "other", linked)

	var refusal error

	h := proc.NewHost()
	refused := func(name, repo string) {
		t.Helper()

		putSessions(t, a.Sessions, session.Session{Name: "item:" + name + ":coder:1", Kind: session.KindStep, Task: "T-1",
			Repo: "r", Branch: "T-1", Cwd: dst, State: session.StateRunning})
		refusal = (&WorktreeImport{Repo: repo, Paths: []string{"good.txt"}}).Run(&Ctx{Context: proc.With(t.Context(), h), app: a,
			as: &caller{session: "item:" + name + ":coder:1", dir: dst}})

		var ec exitError
		if !errors.As(refusal, &ec) || ec.code != exitUsage {
			t.Errorf("%s: %v, want a usage refusal", name, refusal)
		}

		lanetest.Empty(t, dst)
	}

	refused("outside", t.TempDir())
	refused("dotdot", "../docs")
	refused("linked", "gl/linked")

	exclude := filepath.Join(src, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(exclude, []byte(".claude/\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	nested := lanetest.Source(t, filepath.Join(src, ".claude", "worktrees", "n", "sub"))

	var (
		mu     sync.Mutex
		traced []string
	)

	stop := h.TraceGit(func(dir string, args []string) {
		if dir != nested && !strings.HasPrefix(dir, nested+string(filepath.Separator)) {
			return
		}

		mu.Lock()
		defer mu.Unlock()

		traced = append(traced, strings.Join(args, " "))
	})
	defer stop()

	refused("nested", "gl/docs/.claude/worktrees/n/sub")

	if !errors.Is(refusal, paths.ErrNotCheckout) {
		t.Errorf("nested: %v, want %v", refusal, paths.ErrNotCheckout)
	}

	stop()
	mu.Lock()
	defer mu.Unlock()

	if len(traced) != 0 {
		t.Errorf("git ran in the nested repo: %q", traced)
	}

	lanetest.Git(t, src, "checkout", "-q", "-b", "side")
	refused("off", "gl/docs")
	lanetest.Git(t, src, "checkout", "-q", "main")

	if err := os.WriteFile(filepath.Join(src, "good.txt"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	refused("dirty", "gl/docs")

	if _, err := lanes.ImportFiles(t.Context(), gate.DefaultConfig(), src, src, []string{"good.txt"}); !errors.Is(err, errUsage) {
		t.Errorf("source equal to the worktree: %v", err)
	}
}

func TestWorktreeForgetDiscard(t *testing.T) {
	t.Parallel()

	c := &WorktreeForget{Discard: true}

	var ec exitError
	if err := c.Run(&Ctx{Context: t.Context()}); !errors.As(err, &ec) || ec.code != exitUsage {
		t.Errorf("--discard without --worktree: %v, want a usage error", err)
	}
}

func TestWorktreeImportNeedsStep(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	a.Paths.Repos = lanetest.Dir(t)

	lanetest.Source(t, filepath.Join(a.Paths.Repos, "gl", "docs"))

	dst, elsewhere := lanetest.Dir(t), lanetest.Dir(t)

	putSessions(t, a.Sessions,
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: dst, State: session.StateRunning},
		session.Session{Name: "chat-a", Kind: session.KindChat, State: session.StateRunning})

	run := func(env, cwd string) error {
		return (&WorktreeImport{Repo: "gl/docs", Paths: []string{"good.txt"}}).Run(&Ctx{Context: t.Context(), app: a,
			as: &caller{session: env, dir: cwd}})
	}

	for _, c := range []struct{ name, env, cwd string }{
		{"no session", "", dst},
		{"not a step", "chat-a", dst},
		{"cwd outside", "item:5:coder:1", elsewhere},
	} {
		var ec exitError
		if err := run(c.env, c.cwd); !errors.As(err, &ec) || ec.code != exitUsage {
			t.Errorf("%s: %v, want a usage error", c.name, err)
		}

		lanetest.Empty(t, dst)
	}

	if err := run("item:5:coder:1", dst); err != nil {
		t.Fatal(err)
	}

	if got, err := os.ReadFile(filepath.Join(dst, "good.txt")); err != nil || !bytes.Equal(got, []byte("good\n")) {
		t.Errorf("good.txt: %q, %v", got, err)
	}
}

func TestLaneStepDirRepointedGit(t *testing.T) {
	t.Parallel()

	repo, _ := lanetest.Repo(t)
	lanetest.Commit(t, repo, "files", map[string]string{"Makefile": "main\n", "a.go": "a\n"})

	foreign, _ := lanetest.Repo(t)
	lanetest.Commit(t, foreign, "files", map[string]string{"Makefile": "foreign\n", "a.go": "a\n"})

	a := stewardApp(t, "")
	lane := cpLane(t, a, repo)

	putSessions(t, a.Sessions, session.Session{Name: "item:5:coder:1", Kind: session.KindStep, State: session.StateRunning})

	if err := os.WriteFile(filepath.Join(lane, ".git"), []byte("gitdir: "+filepath.Join(foreign, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(lane, "Makefile"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	index := filepath.Join(foreign, ".git", "index")

	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}

	laneRefusesRepointed(t, a)

	for f, want := range map[string]string{"Makefile": "mine\n", "a.go": "a\n"} {
		if b, err := os.ReadFile(filepath.Join(lane, f)); err != nil || string(b) != want {
			t.Errorf("%s holds %q, %v", f, b, err)
		}
	}

	if lanetest.FileExists(filepath.Join(lane, "c.go")) {
		t.Error("a.go was moved")
	}

	if after, err := os.ReadFile(index); err != nil || !bytes.Equal(after, before) {
		t.Errorf("the foreign index changed: %v", err)
	}
}

func TestLaneStepDirRepointedInsideRepo(t *testing.T) {
	t.Parallel()

	repo, other := lanetest.Repo(t)
	lanetest.Commit(t, repo, "files", map[string]string{"Makefile": "main\n", "a.go": "a\n"})

	a := stewardApp(t, "")
	lane := cpLane(t, a, repo)

	putSessions(t, a.Sessions, session.Session{Name: "item:5:coder:1", Kind: session.KindStep, State: session.StateRunning})
	lanetest.Write(t, lane, "Makefile")

	wantMode := lanetest.FileMode(t, filepath.Join(lane, "a.go"))

	gitDir := filepath.Join(repo, ".git")
	otherDir := filepath.Join(gitDir, "worktrees", filepath.Base(other))

	for _, target := range []string{gitDir, otherDir} {
		if err := os.WriteFile(filepath.Join(lane, ".git"), []byte("gitdir: "+target+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		before, err := os.ReadFile(filepath.Join(target, "index"))
		if err != nil {
			t.Fatal(err)
		}

		laneRefusesRepointed(t, a)

		if after, err := os.ReadFile(filepath.Join(target, "index")); err != nil || !bytes.Equal(after, before) {
			t.Errorf("the index of %s changed: %v", target, err)
		}
	}

	if got := lanetest.FileMode(t, filepath.Join(lane, "a.go")); got != wantMode {
		t.Errorf("a.go mode %v, want %v", got, wantMode)
	}

	if b, err := os.ReadFile(filepath.Join(lane, "a.go")); err != nil || string(b) != "a\n" || lanetest.FileExists(filepath.Join(lane, "c.go")) {
		t.Errorf("a.go holds %q, %v", b, err)
	}
}

// laneRefusesRepointed fails unless each command of a's lane fails with ErrCommonDir.
func laneRefusesRepointed(t *testing.T, a *app.App) {
	t.Helper()

	who := caller{session: "item:5:coder:1"}
	k := &Ctx{Context: t.Context(), app: a, as: &who}

	for name, run := range map[string]func() error{
		"restore": func() error { return (&WorktreeRestore{Main: true, Paths: []string{"Makefile"}}).Run(k) },
		"rm":      func() error { return (&WorktreeRm{Paths: []string{"a.go"}}).Run(k) },
		"mv":      func() error { return (&WorktreeMv{From: "a.go", To: "c.go"}).Run(k) },
		"chmod":   func() error { return (&WorktreeChmod{Mode: "+x", Paths: []string{"a.go"}}).Run(k) },
		"fmt":     func() error { return (&WorktreeFmt{}).Run(k) },
		"lane": func() error {
			_, err := laneStepDir(t.Context(), a, who)

			return err
		},
		"cherry-pick": func() error {
			_, _, err := cherryPickDir(t.Context(), a, who, "")

			return err
		},
	} {
		if err := run(); !errors.Is(err, proc.ErrCommonDir) {
			t.Errorf("%s: %v, want ErrCommonDir", name, err)
		}
	}
}

func TestLaneStepDirOnlyIssueCoder(t *testing.T) {
	t.Parallel()

	repo, _ := lanetest.Repo(t)
	a := stewardApp(t, "")
	lane := cpLane(t, a, repo)

	putSessions(t, a.Sessions,
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, State: session.StateRunning},
		session.Session{Name: "item:6:coder:1", Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: lane, State: session.StateRunning},
		session.Session{Name: "item:5:reviewer:1", Kind: session.KindStep, State: session.StateRunning},
		session.Session{Name: "item:7:coder:1", Kind: session.KindStep, State: session.StateRunning},
		session.Session{Name: "chat-a", Kind: session.KindChat, State: session.StateRunning})

	if got, err := laneStepDir(t.Context(), a, caller{session: "item:5:coder:1"}); err != nil || got != lane {
		t.Errorf("an issue coder: %q, %v, want %q", got, err, lane)
	}

	for _, name := range []string{"item:6:coder:1", "item:5:reviewer:1", "item:7:coder:1", "chat-a", "unknown", ""} {
		if got, err := laneStepDir(t.Context(), a, caller{session: name}); !errors.Is(err, errUsage) || got != "" {
			t.Errorf("%q: %q, %v, want a usage error", name, got, err)
		}
	}
}

func TestWorktreeRestorePartStep(t *testing.T) {
	t.Parallel()

	const rule = ".claude/rules/a.md"

	wt, _ := lanetest.Protected(t)
	a := stewardApp(t, "")
	elsewhere := lanetest.Dir(t)

	putSessions(t, a.Sessions, session.Session{Name: "item:5:coder:1", Kind: session.KindStep, Task: "T-1", Repo: "r",
		Branch: "T-1", Cwd: wt, State: session.StateRunning})

	for _, f := range []string{"a.txt", rule} {
		lanetest.Content(t, filepath.Join(wt, f), "mine\n", 0o600)
	}

	lanetest.Git(t, wt, "add", "a.txt", rule)

	status := lanetest.Git(t, wt, "status", "--porcelain")

	run := func(cwd string, main bool, paths ...string) error {
		return (&WorktreeRestore{Main: main, Paths: paths}).Run(&Ctx{Context: t.Context(), app: a,
			as: &caller{session: "item:5:coder:1", dir: cwd}})
	}

	for _, c := range []struct {
		name, cwd, path string
		main            bool
	}{
		{"--main", wt, rule, true},
		{"protected", wt, rule, false},
		{"cwd outside", elsewhere, "a.txt", false},
	} {
		var ec exitError
		if err := run(c.cwd, c.main, c.path); !errors.As(err, &ec) || ec.code != exitUsage {
			t.Errorf("%s: %v, want a usage error", c.name, err)
		}

		if got := lanetest.Git(t, wt, "status", "--porcelain"); got != status {
			t.Errorf("%s: status %q, want %q", c.name, got, status)
		}
	}

	if err := run(wt, false, "a.txt"); err != nil {
		t.Fatal(err)
	}

	if got := lanetest.Read(t, filepath.Join(wt, "a.txt")); got != "base\n" {
		t.Errorf("a.txt holds %q", got)
	}

	if got := lanetest.Git(t, wt, "status", "--porcelain", "--", "a.txt"); got != "" {
		t.Errorf("a.txt status %q", got)
	}
}

func TestWorktreeCherryPickOutsideStep(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)
	sha := lanetest.Side(t, repo, "side", "add b", map[string]string{"b.txt": "b\n"})

	a := stewardApp(t, "")
	elsewhere := lanetest.Dir(t)

	putSessions(t, a.Sessions,
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: wt, State: session.StateRunning},
		session.Session{Name: "chat-a", Kind: session.KindChat, State: session.StateRunning})

	run := func(env, cwd string) error {
		return (&WorktreeCherryPick{SHA: sha}).Run(&Ctx{Context: t.Context(), app: a, as: &caller{session: env, dir: cwd}, hostTemp: noHostTemp})
	}

	for _, c := range []struct{ name, env, cwd string }{
		{"no session", "", wt},
		{"not a step", "chat-a", wt},
		{"cwd outside", "item:5:coder:1", elsewhere},
	} {
		var ec exitError
		if err := run(c.env, c.cwd); !errors.As(err, &ec) || ec.code != exitUsage {
			t.Errorf("%s: %v, want a usage error", c.name, err)
		}

		if _, err := os.Stat(filepath.Join(wt, "b.txt")); !os.IsNotExist(err) {
			t.Errorf("%s: the commit was applied: %v", c.name, err)
		}
	}

	if err := run("item:5:coder:1", wt); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(wt, "b.txt")); err != nil {
		t.Errorf("b.txt: %v", err)
	}
}

// cpLane adds issue 5's lane as a worktree of repo, which it makes a's root with the work dir under it.
func cpLane(t *testing.T, a *app.App, repo string) string {
	t.Helper()

	a.Paths.Root, a.Paths.Work = repo, filepath.Join(repo, "_work")

	lane := issueflow.LaneDir(a.Paths.Work, 5)
	if err := os.MkdirAll(filepath.Dir(lane), 0o750); err != nil {
		t.Fatal(err)
	}

	lanetest.Git(t, repo, "worktree", "add", "-q", "-b", "lane", lane, "main")

	return lane
}

func TestWorktreeCherryPickIssueStep(t *testing.T) {
	t.Parallel()

	repo, _ := lanetest.Repo(t)
	sha := lanetest.Side(t, repo, "side", "add b", map[string]string{"b.txt": "b\n"})

	a := stewardApp(t, "")
	lane := cpLane(t, a, repo)

	putSessions(t, a.Sessions,
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, Cwd: repo, State: session.StateRunning},
		session.Session{Name: "item:5:reviewer:1", Kind: session.KindStep, Cwd: repo, State: session.StateRunning})

	run := func(env string) error {
		return (&WorktreeCherryPick{SHA: sha}).Run(&Ctx{Context: t.Context(), app: a, as: &caller{session: env, dir: repo}, hostTemp: noHostTemp})
	}

	var ec exitError
	if err := run("item:5:reviewer:1"); !errors.As(err, &ec) || ec.code != exitUsage {
		t.Errorf("reviewer: %v, want a usage error", err)
	}

	if lanetest.FileExists(filepath.Join(lane, "b.txt")) {
		t.Fatal("the reviewer's pick was applied")
	}

	if err := run("item:5:coder:1"); err != nil {
		t.Fatal(err)
	}

	if !lanetest.FileExists(filepath.Join(lane, "b.txt")) {
		t.Error("b.txt is not in the lane")
	}
}

func TestWorktreeCherryPickWorktreeFlag(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)
	sha := lanetest.Side(t, repo, "side", "add b", map[string]string{"b.txt": "b\n"})
	sha2 := lanetest.Side(t, repo, "side2", "add c", map[string]string{"c.txt": "c\n"})

	a := stewardApp(t, "")
	lane := cpLane(t, a, repo)

	putSessions(t, a.Sessions,
		session.Session{Name: "item:4:coder:1", Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: wt, State: session.StateRunning},
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, Cwd: repo, State: session.StateRunning})

	run := func(env, flag, sha string) error {
		return (&WorktreeCherryPick{SHA: sha, Worktree: flag}).Run(&Ctx{Context: t.Context(), app: a,
			as: &caller{session: env, dir: repo}, hostTemp: noHostTemp})
	}

	head := lanetest.Git(t, wt, "rev-parse", "HEAD")

	var ec exitError
	if err := run("item:4:coder:1", lane, sha); !errors.As(err, &ec) || ec.code != exitUsage {
		t.Errorf("part step naming the lane: %v, want a usage error", err)
	}

	if err := run("item:5:coder:1", wt, sha); !errors.As(err, &ec) || ec.code != exitUsage {
		t.Errorf("lane naming a part worktree: %v, want a usage error", err)
	}

	if got := lanetest.Git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}

	if err := run("item:4:coder:1", wt, sha); err != nil || !lanetest.FileExists(filepath.Join(wt, "b.txt")) {
		t.Errorf("part step naming its worktree: %v", err)
	}

	if err := run("item:5:coder:1", lane, sha2); err != nil || !lanetest.FileExists(filepath.Join(lane, "c.txt")) {
		t.Errorf("lane naming itself: %v", err)
	}
}

func noHostTemp(context.Context) error { return nil }

// cpRunAs runs `worktree cherry-pick` as a part step working in wt, with hostTemp in place of proc.UseHostTemp.
func cpRunAs(ctx context.Context, t *testing.T, wt, sha string, skip bool, hostTemp func(context.Context) error) error {
	t.Helper()

	a := stewardApp(t, "")
	putSessions(t, a.Sessions, session.Session{Name: "item:5:coder:1", Kind: session.KindStep, Task: "T-1", Repo: "r",
		Branch: "T-1", Cwd: wt, State: session.StateRunning})

	return (&WorktreeCherryPick{SHA: sha, SkipProtected: skip}).Run(&Ctx{Context: ctx, app: a,
		as: &caller{session: "item:5:coder:1", dir: wt}, hostTemp: hostTemp})
}

// cpTempSwap has every traced git call first swap msg and index under stepDir/patrol-pick-* for symlinks to files
// of outside, and returns the temp dirs it met.
func cpTempSwap(t *testing.T, h *proc.Host, stepDir, outside string) *[]string {
	t.Helper()

	var met []string

	stop := h.TraceGit(func(string, []string) {
		dirs, _ := filepath.Glob(filepath.Join(stepDir, "patrol-pick-*"))
		met = append(met, dirs...)

		for _, d := range dirs {
			for _, name := range []string{"msg", "index"} {
				if p := filepath.Join(d, name); lanetest.FileExists(p) && os.Remove(p) == nil {
					_ = os.Symlink(filepath.Join(outside, name), p)
				}
			}
		}
	})
	t.Cleanup(stop)

	return &met
}

func TestWorktreeCherryPickTempSwapped(t *testing.T) { //nolint:paralleltest // Setenv
	for _, skip := range []bool{false, true} {
		var wt, sha string

		if skip {
			wt, sha = lanetest.Protected(t)
		} else {
			repo, w := lanetest.Repo(t)
			wt, sha = w, lanetest.Side(t, repo, "side", "side b\n\nbody", map[string]string{"b.txt": "b\n"})
		}

		stepDir, hostDir, outside := lanetest.Dir(t), lanetest.Dir(t), lanetest.Dir(t)
		for _, name := range []string{"msg", "index"} {
			lanetest.Content(t, filepath.Join(outside, name), "secret\n", 0o600)
		}

		t.Setenv("TMPDIR", stepDir)

		h := proc.NewHost()
		met := cpTempSwap(t, h, stepDir, outside)

		toHost := func(context.Context) error {
			t.Setenv("TMPDIR", hostDir)

			return nil
		}

		if err := cpRunAs(proc.With(t.Context(), h), t, wt, sha, skip, toHost); err != nil {
			t.Fatalf("skip %v: %v", skip, err)
		}

		cpTempKept(t, stepDir, outside, *met)

		if skip {
			lanetest.Picked(t, wt, sha)
		} else if got, want := lanetest.Git(t, wt, "log", "-1", "--format=%B"),
			"side b\n\nbody\n\n(cherry picked from commit "+sha+")"; got != want {
			t.Errorf("message %q, want %q", got, want)
		}
	}
}

// cpTempKept fails unless the outside files keep their content and mode and no temp dir of the pick met or left
// stepDir.
func cpTempKept(t *testing.T, stepDir, outside string, met []string) {
	t.Helper()

	for _, name := range []string{"msg", "index"} {
		p := filepath.Join(outside, name)
		if got, mode := lanetest.Read(t, p), lanetest.FileMode(t, p).Perm(); got != "secret\n" || mode != 0o600 {
			t.Errorf("%s = %q, %v", p, got, mode)
		}
	}

	if left, _ := filepath.Glob(filepath.Join(stepDir, "patrol-pick-*")); len(met) > 0 || len(left) > 0 {
		t.Errorf("temp dirs under the step's TMPDIR: %q, left %q", met, left)
	}
}

func TestWorktreeCherryPickNeedsHostTemp(t *testing.T) {
	t.Parallel()

	repo, wt := lanetest.Repo(t)
	sha := lanetest.Side(t, repo, "side", "add b", map[string]string{"b.txt": "b\n"})
	head, index := lanetest.Git(t, wt, "rev-parse", "HEAD"), lanetest.Index(t, wt)

	err := cpRunAs(t.Context(), t, wt, sha, false, func(context.Context) error { return errNoUserTemp })
	if !errors.Is(err, errNoUserTemp) {
		t.Errorf("err %v, want errNoUserTemp", err)
	}

	if got, idx := lanetest.Git(t, wt, "rev-parse", "HEAD"), lanetest.Index(t, wt); got != head || idx != index {
		t.Errorf("HEAD %s or the index %q changed", got, idx)
	}

	if st := lanetest.Git(t, wt, "status", "--porcelain"); st != "" || lanetest.FileExists(filepath.Join(wt, "b.txt")) {
		t.Errorf("tree changed: %q", st)
	}
}

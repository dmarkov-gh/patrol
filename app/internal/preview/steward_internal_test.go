package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"patrol/internal/confine"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/nodemodules"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
)

func newHost(t *testing.T, root string) *Host {
	t.Helper()

	p := &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), Local: filepath.Join(root, paths.LocalDir), DB: filepath.Join(t.TempDir(), "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	s := New(p, db, nil)
	// The fake binaries write outside the lane.
	s.wrap = func(*exec.Cmd, *confine.Run) error { return nil }

	return s
}

func TestDebriefs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newHost(t, t.TempDir())

	_, err := s.db.ExecContext(ctx, `INSERT INTO debrief (task_key, at, journal) VALUES ('DEMO-1', 1, 'x')`)
	if err != nil {
		t.Fatal(err)
	}

	if list, derr := s.Debriefs(ctx); derr != nil || len(list) != 1 {
		t.Fatalf("debriefs %v, %v", list, derr)
	}

	if err = s.Debriefed(ctx, "DEMO-1"); err != nil {
		t.Fatal(err)
	}

	if list, derr := s.Debriefs(ctx); derr != nil || len(list) != 0 {
		t.Fatalf("debriefs after read %v, %v", list, derr)
	}

	if err = s.Debriefed(ctx, "DEMO-2"); !errors.Is(err, ErrNoDebrief) {
		t.Fatalf("unknown debrief: %v", err)
	}
}

func TestIntakeAndStatus(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newHost(t, t.TempDir())

	_, err := s.db.ExecContext(ctx, `INSERT INTO item (created, updated, category, origin, title, state) VALUES
		(1, 1, 'bug', 'user', 'a', 'new'), (1, 1, 'bug', 'user', 'b', 'working')`)
	noErr(t, err)

	st, err := s.Status(ctx)
	if err != nil || st.New != 1 || st.Working != 1 || !st.Paused || len(st.AskingIDs) != 0 {
		t.Fatalf("status %+v %v", st, err)
	}

	_, err = s.db.ExecContext(ctx, `INSERT INTO item (created, updated, category, origin, title, state) VALUES
		(1, 1, 'bug', 'user', 'c', 'asking'), (1, 1, 'bug', 'user', 'd', 'asking')`)
	noErr(t, err)

	if st, err = s.Status(ctx); err != nil || st.Asking != 2 || !slices.Equal(st.AskingIDs, []int64{3, 4}) {
		t.Fatalf("asking %+v %v", st, err)
	}

	noErr(t, (&leader.Intake{DB: s.db}).Set(ctx, leader.Steward, true, "user"))

	if st, err = s.Status(ctx); err != nil || st.Paused {
		t.Fatalf("intake on %+v %v", st, err)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func TestUIStale(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	write := func(rel string, at time.Time) {
		p := filepath.Join(wt, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}

	base := time.Now().Add(-time.Hour)

	if uiStale(wt) {
		t.Fatal("no ui must not be stale")
	}

	write("ui/package.json", base.Add(-time.Minute))

	if !uiStale(wt) {
		t.Fatal("missing dist must be stale")
	}

	write(distDir+"/index.html", base)
	write("ui/src/a.ts", base.Add(-time.Minute))
	write("ui/index.html", base.Add(-time.Minute))

	if uiStale(wt) {
		t.Fatal("older sources must not be stale")
	}

	write("ui/src/deep/b.ts", base.Add(time.Minute))

	if !uiStale(wt) {
		t.Fatal("newer source must be stale")
	}

	write("ui/src/deep/b.ts", base.Add(-time.Minute))
	write("ui/package-lock.json", base.Add(time.Minute))

	if !uiStale(wt) {
		t.Fatal("newer package file must be stale")
	}
}

// touchAt writes an empty file at rel under dir with the mtime at.
func touchAt(t *testing.T, dir, rel string, at time.Time) {
	t.Helper()

	p := filepath.Join(dir, filepath.FromSlash(rel))
	noErr(t, os.MkdirAll(filepath.Dir(p), 0o750))
	noErr(t, os.WriteFile(p, nil, 0o600))
	noErr(t, os.Chtimes(p, at, at))
}

func TestUIStaleLocalFeatureUI(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	base := time.Now().Add(-time.Hour)

	touchAt(t, wt, "ui/package.json", base.Add(-time.Minute))
	touchAt(t, wt, distDir+"/index.html", base)
	touchAt(t, wt, "local/features/x/ui/index.tsx", base.Add(-time.Minute))

	if uiStale(wt) {
		t.Fatal("an older local page must not be stale")
	}

	touchAt(t, wt, "local/features/x/ui/deep/part.tsx", base.Add(time.Minute))

	if !uiStale(wt) {
		t.Fatal("a newer file under local/features/x/ui must be stale")
	}
}

func TestUIStaleLocalPagesList(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	base := time.Now().Add(-time.Hour)

	touchAt(t, wt, "ui/package.json", base.Add(-time.Minute))
	touchAt(t, wt, distDir+"/index.html", base)
	touchAt(t, wt, "ui/"+localPagesFile, base.Add(-time.Minute))

	if uiStale(wt) {
		t.Fatal("an unchanged list must not be stale")
	}

	touchAt(t, wt, "ui/"+localPagesFile, base.Add(time.Minute))

	if !uiStale(wt) {
		t.Fatal("a newer list must be stale")
	}
}

var errBundle = errors.New("exit 1")

// bundleUI is a ui dir with vite installed and the given local pages list, under a worktree with a dist dir.
func bundleUI(t *testing.T, list string) string {
	t.Helper()

	wt := t.TempDir()
	put := func(rel, text string) {
		p := filepath.Join(wt, filepath.FromSlash(rel))
		noErr(t, os.MkdirAll(filepath.Dir(p), 0o750))
		noErr(t, os.WriteFile(p, []byte(text), 0o600))
	}

	put("ui/node_modules/.bin/vite", "")
	put(distDir+"/index.html", "")

	if list != "" {
		put("ui/"+localPagesFile, list)
	}

	return filepath.Join(wt, "ui")
}

func TestBuildUIRetriesWithoutBrokenLocalPage(t *testing.T) {
	t.Parallel()

	ui := bundleUI(t, `["w","x"]`)

	var skips [][]string

	run := func(_ context.Context, _ string, skip []string) (string, error) {
		skips = append(skips, skip)
		if !slices.Contains(skip, "x") {
			return "[vite] error: /root/local/features/x/ui/index.tsx (3:1): Unexpected token", errBundle
		}

		return "built", nil
	}

	noErr(t, New(nil, nil, nil).buildUIWith(t.Context(), ui, run))

	if len(skips) != 2 || skips[0] != nil || !slices.Equal(skips[1], []string{"x"}) {
		t.Fatalf("bundle runs skipped %v, want none then x", skips)
	}

	data, err := os.ReadFile(filepath.Join(filepath.Dir(ui), distDir, localPagesOff))
	noErr(t, err)

	var off map[string]string

	noErr(t, json.Unmarshal(data, &off))

	if len(off) != 1 || !strings.Contains(off["x"], "Unexpected token") {
		t.Fatalf("local-pages-off.json = %s, want x's build error", data)
	}
}

func TestNpmCIUsesHostCaches(t *testing.T) {
	home, ui := t.TempDir(), t.TempDir()
	log := filepath.Join(home, "npm.log")
	ctx := testkit.FakeBin(t.Context(), t, "npm", "#!/bin/sh\necho \"$1 $2 $npm_config_cache\" >> '"+log+"'\n")

	t.Setenv("HOME", home)
	t.Setenv("npm_config_cache", "/shared/npm")

	noErr(t, New(nil, nil, nil).npmCI(ctx, ui))

	data, err := os.ReadFile(log)
	noErr(t, err)

	cache := filepath.Join(home, proc.HostCacheHome, string(proc.BuildCaches), "npm")
	want := "ci --ignore-scripts " + cache + "\n"

	if string(data) != want {
		t.Errorf("npm calls:\n%s\nwant:\n%s", data, want)
	}
}

func TestNpmBundleUsesHostCaches(t *testing.T) {
	home, ui := t.TempDir(), t.TempDir()
	log := filepath.Join(home, "npm.log")
	ctx := testkit.FakeBin(t.Context(), t, "npm", "#!/bin/sh\necho \"$1 $2 $3 $4 $npm_config_cache\" >> '"+log+"'\n")

	t.Setenv("HOME", home)
	t.Setenv("npm_config_cache", "/shared/npm")

	_, err := New(nil, nil, nil).npmBundle(ctx, ui, nil)
	noErr(t, err)

	data, err := os.ReadFile(log)
	noErr(t, err)

	cache := filepath.Join(home, proc.HostCacheHome, string(proc.BuildCaches), "npm")
	want := "--prefix " + ui + " run bundle " + cache + "\n"

	if string(data) != want {
		t.Errorf("npm calls:\n%s\nwant:\n%s", data, want)
	}
}

func TestNpmCIPausesAfterFailure(t *testing.T) {
	home, bin, ui := t.TempDir(), t.TempDir(), t.TempDir()
	runs, fail := filepath.Join(home, "runs"), filepath.Join(home, "fail")
	script := "#!/bin/sh\necho x >> '" + runs + "'\n[ -e '" + fail + "' ] && { echo EACCES-cause >&2; exit 190; }\nexit 0\n"
	noErr(t, os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o700))
	noErr(t, os.WriteFile(fail, nil, 0o600))

	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":/usr/bin:/bin")

	now := time.Now()
	s := New(nil, nil, nil)
	s.now = func() time.Time { return now }

	count := func() int {
		data, _ := os.ReadFile(runs)

		return strings.Count(string(data), "x")
	}

	first := s.npmCI(t.Context(), ui)
	if !errors.Is(first, ErrNoModules) || !strings.Contains(first.Error(), "EACCES-cause") {
		t.Fatalf("first error = %v", first)
	}

	if again := s.npmCI(t.Context(), ui); again == nil || again.Error() != first.Error() || count() != 1 {
		t.Errorf("repeat within pause: err %v, runs %d", again, count())
	}

	now = now.Add(npmCIPause + time.Second)

	noErr(t, os.Remove(fail))
	noErr(t, s.npmCI(t.Context(), ui))

	if count() != 2 {
		t.Errorf("runs after pause = %d, want 2", count())
	}

	noErr(t, s.npmCI(t.Context(), ui))

	if count() != 3 {
		t.Errorf("runs after success = %d, want 3", count())
	}
}

func TestBuildUIFailsWithoutLocalPages(t *testing.T) {
	t.Parallel()

	for _, list := range []string{"", "[]\n"} {
		ui := bundleUI(t, list)
		calls := 0

		run := func(context.Context, string, []string) (string, error) {
			calls++

			return "syntax error in src/app.tsx", errBundle
		}

		err := New(nil, nil, nil).buildUIWith(t.Context(), ui, run)
		if err == nil || !strings.Contains(err.Error(), "src/app.tsx") || calls != 1 {
			t.Fatalf("list %q: err %v after %d runs, want the build error after one", list, err, calls)
		}

		if _, serr := os.Stat(filepath.Join(filepath.Dir(ui), distDir, localPagesOff)); serr == nil {
			t.Fatalf("list %q: a failed build wrote %s", list, localPagesOff)
		}
	}
}

func TestBuildUIWaitsForModules(t *testing.T) {
	t.Parallel()

	ui := t.TempDir()
	log := filepath.Join(ui, "npm.log")
	ctx := testkit.FakeBin(t.Context(), t, "npm", "#!/bin/sh\necho x >> '"+log+"'\n")
	touchAt(t, ui, "package-lock.json", time.Now().Add(-time.Hour))

	started, release, held := make(chan struct{}), make(chan struct{}), make(chan error, 1)

	go func() {
		held <- nodemodules.Ensure(ctx, ui, ModulesStale, nil, func(context.Context, string) error {
			close(started)
			<-release
			touchAt(t, ui, "node_modules/.bin/vite", time.Now())
			touchAt(t, ui, "node_modules/.package-lock.json", time.Now())

			return nil
		})
	}()

	<-started

	bundles := 0
	run := func(ctx context.Context, _ string, _ []string) (string, error) {
		bundles++

		return "built", ctx.Err()
	}
	s := New(nil, nil, nil)

	short, cancel := context.WithTimeout(ctx, 3*time.Millisecond)
	defer cancel()

	if err := s.buildUIWith(short, ui, run); !errors.Is(err, context.DeadlineExceeded) || bundles != 0 {
		t.Errorf("a build during an install: %v after %d bundles, want it waiting", err, bundles)
	}

	// The waiter starts while the modules are stale, so only a check under the lock spares its npm run.
	waited := make(chan error, 1)

	go func() { waited <- s.buildUIWith(ctx, ui, run) }()

	window, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()

	select {
	case err := <-waited:
		t.Fatalf("a build during an install returned: %v", err)
	case <-window.Done():
	}

	close(release)
	noErr(t, <-held)
	noErr(t, <-waited)

	if _, err := os.Stat(log); err == nil || bundles != 1 {
		t.Errorf("npm ran %t, %d bundles, want no npm and one bundle", err == nil, bundles)
	}
}

func TestModulesStale(t *testing.T) {
	t.Parallel()

	ui := t.TempDir()
	base := time.Now().Add(-time.Hour)
	write := func(rel string, at time.Time) {
		p := filepath.Join(ui, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}

	write("package-lock.json", base.Add(time.Minute))

	if !ModulesStale(ui) {
		t.Fatal("no vite must need an install")
	}

	write("node_modules/.bin/vite", base)
	write("node_modules/.package-lock.json", base)

	if !ModulesStale(ui) {
		t.Fatal("a lock newer than the install must need one")
	}

	write("node_modules/.package-lock.json", base.Add(2*time.Minute))

	if ModulesStale(ui) {
		t.Fatal("an install newer than the lock must not")
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()

	pins := []string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}
	cmd := exec.CommandContext(t.Context(), "git", slices.Concat(pins, args)...)

	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull)

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// besideFixture is a steward over a git root and a fake patrol binary that logs a URL (when serve) and sleeps.
func besideFixture(t *testing.T, serve bool) (s *Host, bin, state string) {
	t.Helper()

	root := t.TempDir()
	runGit(t, root, "init", "-q", "-b", "main")
	runGit(t, root, "commit", "-q", "--allow-empty", "-m", "init")

	s = newHost(t, root)
	state = stewardRun(s.paths.Work)
	noErr(t, os.MkdirAll(state, 0o750))

	script := "#!/bin/sh\necho start >> " + state + "/starts\necho $$ > " + state + "/pid\n" +
		"echo \"$" + PreviewEpochEnv + "\" > " + state + "/epoch-env\n" +
		"echo \"$" + PreviewKeyEnv + "\" > " + state + "/key-env\n"
	if serve {
		script += "echo http://127.0.0.1:1/patrol\n"
		s.readyWait = testkit.Bound(time.Minute)
	}

	bin = filepath.Join(t.TempDir(), "patrol")
	noErr(t, os.WriteFile(bin, []byte(script+"exec sleep 60\n"), 0o700))

	t.Cleanup(func() {
		if pid, err := strconv.Atoi(strings.TrimSpace(readFile(filepath.Join(state, "pid")))); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})

	return s, bin, state
}

func fakePid(t *testing.T, state string) int {
	t.Helper()

	pid, err := strconv.Atoi(strings.TrimSpace(readFile(filepath.Join(state, "pid"))))
	noErr(t, err)

	return pid
}

func starts(state string) int {
	return strings.Count(readFile(filepath.Join(state, "starts")), "start")
}

func TestStartBesideReusesMainPreview(t *testing.T) {
	t.Parallel()

	s, bin, state := besideFixture(t, true)
	ctx := t.Context()

	first, err := s.StartBeside(ctx, bin)
	noErr(t, err)

	_, release, err := acquirePreview(ctx, besideLock(s.paths.Work), "main", io.Discard)
	noErr(t, err)

	t.Cleanup(release)

	second, err := s.StartBeside(ctx, bin)
	noErr(t, err)

	if second != first || starts(state) != 1 {
		t.Fatalf("second start gave %q after %q with %d starts, want the same URL and one start", second, first, starts(state))
	}
}

// fakePs stands in for ps, which the sandbox denies: every pid runs name with args.
func fakePs(name, args string) func(context.Context, int, string) string {
	return func(_ context.Context, _ int, field string) string {
		if field == "comm=" {
			return name
		}

		return args
	}
}

func TestStartBesideRestartsWhenMainMoved(t *testing.T) {
	t.Parallel()

	s, bin, state := besideFixture(t, true)
	ctx := t.Context()

	self, err := os.Executable()
	noErr(t, err)

	s.ps = fakePs(self, "patrol preview --beside --keep")

	_, err = s.StartBeside(ctx, bin)
	noErr(t, err)

	// The fixture's cleanup kills only the last pid.
	pid := fakePid(t, state)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	holdUntilDead(t, func() (*os.File, func(), error) {
		return acquirePreview(ctx, besideLock(s.paths.Work), "main", io.Discard)
	}, "main")

	runGit(t, s.paths.Root, "commit", "-q", "--allow-empty", "-m", "moved")

	head, err := proc.Git(ctx, s.paths.Root, "rev-parse", "HEAD")
	noErr(t, err)

	_, err = s.StartBeside(ctx, bin)
	noErr(t, err)

	if n := starts(state); n != 2 {
		t.Fatalf("%d starts, want a restart", n)
	}

	got, _, _ := strings.Cut(readFile(filepath.Join(state, "preview-beside.commit")), " ")
	if got != head {
		t.Fatalf("recorded commit %q, want %q", got, head)
	}
}

func TestStartBesideRestartsOnRebuiltBinary(t *testing.T) {
	t.Parallel()

	s, bin, state := besideFixture(t, true)
	ctx := t.Context()

	self, err := os.Executable()
	noErr(t, err)

	s.ps = fakePs(self, "patrol preview --beside --keep")

	_, err = s.StartBeside(ctx, bin)
	noErr(t, err)

	// The fixture's cleanup kills only the last pid.
	pid := fakePid(t, state)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	holdUntilDead(t, func() (*os.File, func(), error) {
		return acquirePreview(ctx, besideLock(s.paths.Work), "main", io.Discard)
	}, "main")

	rebuilt := time.Now().Add(time.Hour)
	noErr(t, os.Chtimes(bin, rebuilt, rebuilt))

	_, err = s.StartBeside(ctx, bin)
	noErr(t, err)

	if n := starts(state); n != 2 {
		t.Fatalf("%d starts, want a restart", n)
	}
}

func TestStartBesideBoundedWait(t *testing.T) {
	t.Parallel()

	s, bin, _ := besideFixture(t, false)
	s.readyWait = 200 * time.Millisecond

	_, err := s.StartBeside(t.Context(), bin)
	if err == nil || !strings.Contains(err.Error(), "not serving") || !strings.Contains(err.Error(), s.readyWait.String()) {
		t.Fatalf("a preview that never serves: %v", err)
	}
}

func addLaneWorktree(t *testing.T, work string, lanes ...string) {
	t.Helper()

	for _, l := range lanes {
		if err := os.MkdirAll(filepath.Join(work, "issues", "lanes", l, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func writePorts(t *testing.T, work, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(lanePorts(work)), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(lanePorts(work), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLanePortReclaimsDeadLanes(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	addLaneWorktree(t, work, "i2", "i4")
	writePorts(t, work, "i1 0\ni2 1\ni3 2\ni4 3\n")

	n, err := lanePort(work, "i5")
	if err != nil {
		t.Fatal(err)
	}

	if n != 0 {
		t.Errorf("offset = %d, want 0 freed by dead lane i1", n)
	}

	if got, want := readFile(lanePorts(work)), "i2 1\ni4 3\ni5 0\n"; got != want {
		t.Errorf("ports file = %q, want %q", got, want)
	}
}

func TestLanePortFullFile(t *testing.T) {
	t.Parallel()

	lanes := make([]string, 0, LanePreviewPorts)

	var text strings.Builder

	for i := range LanePreviewPorts {
		lane := fmt.Sprintf("i%d", i+100)
		lanes = append(lanes, lane)
		fmt.Fprintf(&text, "%s %d\n", lane, i)
	}

	t.Run("dead lanes", func(t *testing.T) {
		t.Parallel()

		work := t.TempDir()
		writePorts(t, work, text.String())

		n, err := lanePort(work, "inew")
		if err != nil {
			t.Fatal(err)
		}

		if n != 0 {
			t.Errorf("offset = %d, want 0", n)
		}

		if got, want := readFile(lanePorts(work)), "inew 0\n"; got != want {
			t.Errorf("ports file = %q, want %q", got, want)
		}
	})

	t.Run("live lanes", func(t *testing.T) {
		t.Parallel()

		work := t.TempDir()
		addLaneWorktree(t, work, lanes...)
		writePorts(t, work, text.String())

		if _, err := lanePort(work, "inew"); !errors.Is(err, errNoLanePort) {
			t.Errorf("err = %v, want errNoLanePort", err)
		}
	})
}

func touch(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func holdFlock(t *testing.T, path string) {
	t.Helper()

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = f.Close() })

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func TestRemoveLaneFiles(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	touch(t, laneLog(work, "i1"))
	touch(t, laneLock(work, "i1"))
	touch(t, liveLog(work, "i1"))
	touch(t, liveLock(work, "i1"))
	touch(t, laneLog(work, "i2"))

	for range 2 {
		if err := RemoveLaneFiles(t.Context(), work, "i1"); err != nil {
			t.Fatal(err)
		}
	}

	if slices.ContainsFunc(laneFiles(work, "i1"), exists) {
		t.Error("the lane's logs and locks stayed")
	}

	if !exists(laneLog(work, "i2")) {
		t.Error("another lane's log went")
	}

	touch(t, laneLog(work, "i3"))
	holdFlock(t, laneLock(work, "i3"))

	if err := RemoveLaneFiles(t.Context(), work, "i3"); err != nil {
		t.Fatalf("held lock: %v", err)
	}

	if !exists(laneLog(work, "i3")) || !exists(laneLock(work, "i3")) {
		t.Error("a lane held by a live preview lost its files")
	}
}

func TestSweepLaneFilesKeepsLiveLanes(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	dir := filepath.Join(work, "issues")
	addLaneWorktree(t, work, "i1")

	keep := []string{laneLog(work, "i1"), laneLock(work, "i1"), previewLock(work), besideLock(work),
		filepath.Join(dir, "preview-beside.log"), filepath.Join(dir, "preview-beside.commit"), lanePorts(work),
		filepath.Join(dir, "main"), filepath.Join(dir, "main.lock"), laneLog(work, "i4"), laneLock(work, "i4"),
		liveLog(work, "i1"), liveLock(work, "i1"), liveLog(work, "i5"), liveLock(work, "i5")}
	gone := []string{laneLog(work, "i2"), laneLock(work, "i2"), liveLock(work, "i2"), laneLog(work, "i3"), liveLog(work, "i3")}

	for _, f := range append(slices.Clone(keep), gone...) {
		touch(t, f)
	}

	holdFlock(t, laneLock(work, "i4"))
	holdFlock(t, liveLock(work, "i5"))

	n, err := SweepLaneFiles(t.Context(), work)
	if err != nil {
		t.Fatal(err)
	}

	if n != 2 {
		t.Errorf("swept %d lanes, want 2", n)
	}

	for _, f := range keep {
		if !exists(f) {
			t.Errorf("%s went", filepath.Base(f))
		}
	}

	for _, f := range gone {
		if exists(f) {
			t.Errorf("%s stayed", filepath.Base(f))
		}
	}
}

func TestOrphanLaneFiles(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	dir := filepath.Join(work, "issues")
	addLaneWorktree(t, work, "i1")

	for _, f := range []string{laneLog(work, "i1"), laneLock(work, "i1"), filepath.Join(dir, "preview-beside.log"),
		laneLog(work, "i2"), laneLock(work, "i2"), laneLog(work, "i3"), liveLog(work, "i6"), liveLock(work, "i7")} {
		touch(t, f)
	}

	got := OrphanLaneFiles(work)
	want := []string{laneLog(work, "i2"), laneLock(work, "i2"), laneLog(work, "i3"), liveLog(work, "i6"), liveLock(work, "i7")}

	if !slices.Equal(got, want) {
		t.Fatalf("listed %v, want %v: the lock and log of lanes without a worktree dir", got, want)
	}

	for _, f := range want {
		if !exists(f) {
			t.Errorf("listing removed %s", filepath.Base(f))
		}
	}
}

func TestReleaseLanePort(t *testing.T) {
	t.Parallel()

	work := t.TempDir()

	if err := ReleaseLanePort(work, "i1"); err != nil {
		t.Fatalf("missing file: %v", err)
	}

	addLaneWorktree(t, work, "i1", "i2")

	for _, l := range []string{"i1", "i2"} {
		if _, err := lanePort(work, l); err != nil {
			t.Fatal(err)
		}
	}

	for range 2 {
		if err := ReleaseLanePort(work, "i1"); err != nil {
			t.Fatal(err)
		}

		if got, want := readFile(lanePorts(work)), "i2 1\n"; got != want {
			t.Errorf("ports file = %q, want %q", got, want)
		}
	}
}

const fakeDevURL = "http://127.0.0.1:1/patrol/"

// devFixture is a steward over a lane worktree dir whose patrol binary is a script that logs the dev URL (when serve)
// and sleeps; compile builds nothing.
func devFixture(t *testing.T, serve bool) (s *Host, state string) {
	t.Helper()

	const lane = "s7"

	s = newHost(t, t.TempDir())
	state = stewardRun(s.paths.Work)
	addLaneWorktree(t, s.paths.Work, lane)

	script := "#!/bin/sh\necho $$ > " + state + "/pid\necho \"$@\" > " + state + "/args\n"
	if serve {
		script += "echo 'dev page: " + fakeDevURL + "'\n"
	}

	s.exe = filepath.Join(t.TempDir(), "patrol")
	noErr(t, os.WriteFile(s.exe, []byte(script+"exec sleep 60\n"), 0o700))

	s.devAddr = "127.0.0.1:1"
	s.readyWait = testkit.Bound(time.Minute)
	s.compile = func(context.Context, string, string) error { return nil }

	t.Cleanup(func() {
		if pid, err := strconv.Atoi(strings.TrimSpace(readFile(filepath.Join(state, "pid")))); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})

	return s, state
}

func TestRunningLanePage(t *testing.T) {
	t.Parallel()

	s := newHost(t, t.TempDir())
	s.SetPages("page", "dev", func(addr string, n int) string { return addr + "+" + strconv.Itoa(n) })

	if got := s.RunningLanePage("i1"); got != "" {
		t.Fatalf("no lock: %q, want none", got)
	}

	_, release, err := tryHold(laneLock(s.paths.Work, "i1"), "i1")
	noErr(t, err)

	if got := s.RunningLanePage("i1"); got != "http://page+4/patrol" {
		t.Errorf("lane lock held: %q, want the lane's own port", got)
	}

	release()

	_, release, err = tryHold(devLock(s.paths.Work), "i2")
	noErr(t, err)

	defer release()

	if got := s.RunningLanePage("i1"); got != "" {
		t.Errorf("dev slot of another lane: %q, want none", got)
	}

	if got := s.RunningLanePage("i2"); got != devURL("dev") {
		t.Errorf("dev slot held: %q, want %q", got, devURL("dev"))
	}
}

func TestBuildPreviewNamesTimeout(t *testing.T) {
	t.Parallel()

	s := newHost(t, t.TempDir())
	addLaneWorktree(t, s.paths.Work, "s7")

	cut := &exec.Error{Name: "go", Err: syscall.EINTR}
	s.compile = func(ctx context.Context, _, _ string) error {
		<-ctx.Done()

		return cut
	}

	cause := fmt.Errorf("preview build timed out after 1ms: %w", context.DeadlineExceeded)

	ctx, cancel := context.WithTimeoutCause(t.Context(), time.Millisecond, cause)
	defer cancel()

	err := s.BuildPreview(ctx, "s7")
	if !errors.Is(err, cause) || !errors.Is(err, cut) || !strings.Contains(err.Error(), "timed out after 1ms") {
		t.Fatalf("BuildPreview = %v; want the timeout's cause and the command's error", err)
	}
}

func TestStartDevPreviewServesDevURL(t *testing.T) {
	t.Parallel()

	s, state := devFixture(t, true)

	url, err := s.StartDevPreview(t.Context(), "s7")
	noErr(t, err)

	if url != devURL(s.devAddr) || url != fakeDevURL {
		t.Errorf("url = %q, want %q", url, fakeDevURL)
	}

	if got := strings.TrimSpace(readFile(filepath.Join(state, "args"))); got != "steward -l s7 preview --dev" {
		t.Errorf("child args = %q, want the lane's dev preview", got)
	}

	if !strings.Contains(readFile(laneLog(s.paths.Work, "s7")), fakeDevURL) {
		t.Errorf("lane log = %q, want the dev URL", readFile(laneLog(s.paths.Work, "s7")))
	}
}

func TestStartDevPreviewNotServing(t *testing.T) {
	t.Parallel()

	s, state := devFixture(t, false)
	expiry := make(chan time.Time)
	s.readyExpiry = func(time.Duration) <-chan time.Time { return expiry }

	var err error

	done := make(chan struct{})

	go func() {
		defer close(done)

		_, err = s.StartDevPreview(t.Context(), "s7")
	}()

	var pid int

	testkit.Eventually(t, "the child writes its pid", func() bool {
		var perr error

		pid, perr = strconv.Atoi(strings.TrimSpace(readFile(filepath.Join(state, "pid"))))

		return perr == nil
	})
	close(expiry)

	if !testkit.Await(t, "the expired ready wait ends the start", done) {
		return
	}

	if err == nil || !strings.Contains(err.Error(), "not serving") {
		t.Fatalf("a dev page that never serves: %v", err)
	}

	testkit.Eventually(t, "the child that never served dies", func() bool { return syscall.Kill(pid, 0) != nil })
}

func TestStartDevPreviewRefusesHeldDevLock(t *testing.T) {
	t.Parallel()

	s, state := devFixture(t, true)

	_, release, err := tryHold(devLock(s.paths.Work), "i3")
	noErr(t, err)

	t.Cleanup(release)

	_, err = s.StartDevPreview(t.Context(), "s7")
	if !errors.Is(err, errDevHeld) {
		t.Fatalf("err = %v, want errDevHeld", err)
	}

	for _, want := range []string{"lane i3", "pid " + strconv.Itoa(os.Getpid()), "since", "steward -l i3 preview stop"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want %q in it", err, want)
		}
	}

	if exists(filepath.Join(state, "args")) {
		t.Error("a held dev address still started a child")
	}
}

func TestPreviewDevTakesDevLock(t *testing.T) {
	t.Parallel()

	s, _ := devFixture(t, true)
	s.SetPages("127.0.0.1:2", s.devAddr, func(addr string, _ int) string { return addr })

	_, release, err := tryHold(devLock(s.paths.Work), "i3")
	noErr(t, err)

	t.Cleanup(release)

	if err = s.Preview(t.Context(), "s7", true); !errors.Is(err, errDevHeld) {
		t.Fatalf("err = %v, want errDevHeld", err)
	}

	// A child another test forks meanwhile holds the descriptor until its exec.
	testkit.Eventually(t, "a refused dev page frees the lane's slot", func() bool {
		return !previewHeld(laneLock(s.paths.Work, "s7"))
	})
}

// holdUntilDead takes a lock for lane named by a sleeping process and frees it when that process dies.
func holdUntilDead(t *testing.T, take func() (*os.File, func(), error), lane string) *exec.Cmd {
	t.Helper()

	sleeper := exec.CommandContext(t.Context(), "sleep", "60")
	noErr(t, sleeper.Start())

	f, release, err := take()
	noErr(t, err)

	setHolder(f, lane, sleeper.Process.Pid)

	go func() {
		_ = sleeper.Wait()

		release()
	}()

	return sleeper
}

func TestStopLaneFreesDevLock(t *testing.T) {
	t.Parallel()

	self, err := os.Executable()
	noErr(t, err)

	work := t.TempDir()
	s := newHost(t, work)
	s.ps = fakePs(self, "patrol preview --dev")

	holdUntilDead(t, func() (*os.File, func(), error) {
		return acquirePreview(t.Context(), laneLock(s.paths.Work, "i1"), "i1", io.Discard)
	}, "i1")
	holdUntilDead(t, func() (*os.File, func(), error) { return tryHold(devLock(s.paths.Work), "i1") }, "i1")

	noErr(t, s.StopLane(t.Context(), "i1", io.Discard))

	if previewHeld(laneLock(s.paths.Work, "i1")) || previewHeld(devLock(s.paths.Work)) {
		t.Error("the lane's slot or the dev lock stayed held")
	}

	other := holdUntilDead(t, func() (*os.File, func(), error) { return tryHold(devLock(s.paths.Work), "i2") }, "i2")

	noErr(t, s.StopLane(t.Context(), "i1", io.Discard))

	if !previewHeld(devLock(s.paths.Work)) || syscall.Kill(other.Process.Pid, 0) != nil {
		t.Error("another lane's dev lock went with lane i1")
	}
}

func TestPreviewLifeSet(t *testing.T) {
	t.Parallel()

	s := newHost(t, t.TempDir())
	s.SetPreviewTimes(7*time.Minute, 3*time.Second)

	cmds := previewCmds(t.Context(), "bin", "wt", nil, false, s.life, "127.0.0.1:9", "", "")
	if want := []string{"bin", "-c", os.DevNull, "preview", "--for", "7m0s", "127.0.0.1:9"}; !slices.Equal(cmds[0].Args, want) {
		t.Errorf("argv %v, want %v", cmds[0].Args, want)
	}

	if s.readyWait != 3*time.Second {
		t.Errorf("readyWait %s, want 3s", s.readyWait)
	}
}

func TestPreviewCmdsDump(t *testing.T) {
	t.Setenv(session.Env, "area:steward:1")

	for _, tc := range []struct {
		name string
		dev  bool
		life time.Duration
		dump string
		want []string
	}{
		{"fixtures", false, 0, "", []string{"--for", previewLife.String(), "127.0.0.1:9"}},
		{"dump", false, 0, "/d/dump.json", []string{"--for", previewLife.String(), "--dump", "/d/dump.json", "127.0.0.1:9"}},
		{"step fixtures", false, forever, "", []string{"--keep", "127.0.0.1:9"}},
		{"step dump", false, forever, "/d/dump.json", []string{"--keep", "--dump", "/d/dump.json", "127.0.0.1:9"}},
		{"dev", true, 0, "", []string{"--keep", "127.0.0.1:9"}},
	} {
		cmds := previewCmds(t.Context(), "bin", "wt", nil, tc.dev, tc.life, "127.0.0.1:9", "", tc.dump)
		want := append([]string{"bin", "-c", os.DevNull, "preview"}, tc.want...)

		if got := cmds[0].Args; !slices.Equal(got, want) {
			t.Errorf("%s: argv %v, want %v", tc.name, got, want)
		}

		if env := cmds[0].Environ(); !slices.Contains(env, session.Env+"=") || slices.Contains(env, session.Env+"=area:steward:1") {
			t.Errorf("%s: the served binary keeps the session", tc.name)
		}
	}
}

func TestKeyDump(t *testing.T) {
	t.Parallel()

	cmd := previewCmds(t.Context(), "bin", "wt", nil, false, 0, "127.0.0.1:9", "", "/d/dump.json")[0]

	got, err := keyDump(cmd, "http://127.0.0.1:9/patrol")
	noErr(t, err)

	url, key, ok := strings.Cut(got, "?k=")
	if !ok || url != "http://127.0.0.1:9/patrol" || key == "" {
		t.Fatalf("url %q", got)
	}

	if !slices.Contains(cmd.Env, PreviewKeyEnv+"="+key) {
		t.Errorf("env lacks the key")
	}

	for _, a := range cmd.Args {
		if strings.Contains(a, key) {
			t.Errorf("argv holds the key: %v", cmd.Args)
		}
	}
}

func TestStartBesideDumpURLCarriesKey(t *testing.T) {
	t.Parallel()

	s, bin, state := besideFixture(t, true)

	got, err := s.StartBesideDump(t.Context(), bin, "/d/dump.json")
	noErr(t, err)

	key := strings.TrimSpace(readFile(filepath.Join(state, "key-env")))
	if key == "" || got != "http://127.0.0.1:1/patrol?k="+key {
		t.Errorf("url %q, child key %q; want the URL to carry the child's key", got, key)
	}
}

func TestPreviewEpochEnv(t *testing.T) {
	t.Parallel()

	s, bin, state := besideFixture(t, true)
	want := previewEpoch(s.paths.Work)

	cmd := previewCmds(t.Context(), "bin", "wt", nil, false, 0, "127.0.0.1:9", "", "/d/dump.json")[0]
	s.withEpoch(cmd)

	url, err := keyDump(cmd, "http://127.0.0.1:9/patrol")
	noErr(t, err)

	_, key, _ := strings.Cut(url, "?k=")
	for _, e := range []string{PreviewEpochEnv + "=" + want, PreviewKeyEnv + "=" + key} {
		if !slices.Contains(cmd.Env, e) {
			t.Errorf("lane child env lacks %s", e)
		}
	}

	for name, start := range map[string]func() (string, error){
		"main":      func() (string, error) { return s.StartBeside(t.Context(), bin) },
		"main dump": func() (string, error) { return s.StartBesideDump(t.Context(), bin, "/d/dump.json") },
	} {
		noErr(t, os.RemoveAll(filepath.Join(state, "epoch-env")))

		_, err := start()
		noErr(t, err)

		if got := strings.TrimSpace(readFile(filepath.Join(state, "epoch-env"))); got != want {
			t.Errorf("%s child epoch file %q, want %q", name, got, want)
		}

		// The fixture keeps only the last pid for its cleanup.
		noErr(t, syscall.Kill(fakePid(t, state), syscall.SIGKILL))
	}

	noErr(t, s.NewPreviewEpoch())

	first := ReadPreviewEpoch(want)

	noErr(t, s.NewPreviewEpoch())

	if second := ReadPreviewEpoch(want); first == "" || second == first {
		t.Errorf("epochs %q then %q, want two values", first, second)
	}
}

func TestDumpPreviewAddress(t *testing.T) {
	t.Parallel()

	s := newHost(t, t.TempDir())
	s.SetPages("page", "", func(addr string, n int) string { return addr + "+" + strconv.Itoa(n) })

	page, err := lanePage(s, "i1")
	noErr(t, err)

	dump, err := lanePageAt(s, "i1", DumpPreviewPort)
	noErr(t, err)

	if page != "page+4" || dump != "page+20" {
		t.Errorf("page %q, dump %q; want the page port + 4 and + 20 for the lane's offset 0", page, dump)
	}

	if DumpPreviewPort < LanePreviewPort+LanePreviewPorts {
		t.Errorf("DumpPreviewPort %d overlaps the lane ports", DumpPreviewPort)
	}
}

func TestOrphanSweepKeepsLiveDump(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	addLaneWorktree(t, work, "i1")

	keep := []string{dumpLog(work, "i1"), dumpLock(work, "i1"), dumpLog(work, "i4"), dumpLock(work, "i4")}
	gone := []string{dumpLog(work, "i2"), dumpLock(work, "i2"), dumpLog(work, "i3")}

	for _, f := range append(slices.Clone(keep), gone...) {
		touch(t, f)
	}

	holdFlock(t, dumpLock(work, "i4"))

	if got := OrphanLaneFiles(work); !slices.Equal(got, []string{dumpLog(work, "i2"), dumpLock(work, "i2"), dumpLog(work, "i3"), dumpLog(work, "i4"), dumpLock(work, "i4")}) {
		t.Errorf("listed %v", got)
	}

	n, err := SweepLaneFiles(t.Context(), work)
	noErr(t, err)

	if n != 2 {
		t.Errorf("swept %d lanes, want 2", n)
	}

	for _, f := range keep {
		if !exists(f) {
			t.Errorf("%s went", filepath.Base(f))
		}
	}

	for _, f := range gone {
		if exists(f) {
			t.Errorf("%s stayed", filepath.Base(f))
		}
	}
}

func TestStopLaneStopsDumpPreview(t *testing.T) {
	t.Parallel()

	self, err := os.Executable()
	noErr(t, err)

	// This test binary stands for neither patrol nor its fixture binary, which each stop the other's page.
	for _, name := range []string{self, "/r/bin/patrol", "/r/bin/patrol-preview", "/r/bin/patrol-landed"} {
		s := newHost(t, t.TempDir())
		s.ps = fakePs(name, "patrol preview --dump x")

		holdUntilDead(t, func() (*os.File, func(), error) {
			return acquirePreview(t.Context(), dumpLock(s.paths.Work, "i1"), "i1", io.Discard)
		}, "i1")

		noErr(t, s.StopLane(t.Context(), "i1", io.Discard))

		if previewHeld(dumpLock(s.paths.Work, "i1")) {
			t.Errorf("%s: the lane's dump preview stayed held", name)
		}

		if got := s.EndedPreviews("i1"); len(got) != 0 {
			t.Errorf("%s: a stopped preview reported as ended: %v", name, got)
		}
	}
}

func TestStepPreviewServesUntilStopped(t *testing.T) {
	t.Parallel()

	s := newHost(t, t.TempDir())
	addLaneWorktree(t, s.paths.Work, "i1")
	s.SetPreviewTimes(time.Minute, testkit.Bound(time.Minute))
	s.SetPages("127.0.0.1", "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

	state := t.TempDir()
	script := "#!/bin/sh\necho \"$*\" >> " + state + "/args\necho $$ >> " + state + "/pids\n" +
		"for a; do :; done\necho \"http://$a/patrol\"\nexec sleep 60\n"
	s.compile = func(_ context.Context, _, bin string) error {
		if err := os.MkdirAll(filepath.Dir(bin), 0o750); err != nil {
			return err
		}

		return os.WriteFile(bin, []byte(script), 0o700)
	}

	t.Cleanup(func() {
		for f := range strings.FieldsSeq(readFile(filepath.Join(state, "pids"))) {
			if pid, err := strconv.Atoi(f); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	_, err := s.StartStepPreview(t.Context(), "i1")
	noErr(t, err)

	_, err = s.StartDumpPreview(t.Context(), "i1", "/d/dump.json")
	noErr(t, err)

	got := strings.Split(strings.TrimSpace(readFile(filepath.Join(state, "args"))), "\n")
	want := []string{"-c /dev/null preview --keep 127.0.0.1:4", "-c /dev/null preview --keep --dump /d/dump.json 127.0.0.1:20"}

	if !slices.Equal(got, want) {
		t.Errorf("served with %q, want %q", got, want)
	}
}

func TestFailedStartLeavesEndedPreview(t *testing.T) {
	t.Parallel()

	exits := testkit.Bound(time.Minute)

	for _, tc := range []struct {
		name, then string
		wait       time.Duration
		beside     bool
		want       int
	}{
		{"lane killed", "exec sleep 60", 300 * time.Millisecond, false, 0},
		{"lane exited", "exit 1", exits, false, 1},
		{"lane exited, lock fd copied", "sleep 60 &\necho $! > \"$state/pid\"\nexit 1", exits, false, 1},
		{"main killed", "exec sleep 60", time.Second, true, 0},
		{"main exited", "exit 1", exits, true, 1},
	} {
		s, bin, state := besideFixture(t, false)
		s.readyWait = tc.wait
		addLaneWorktree(t, s.paths.Work, "i1")
		s.SetPages("127.0.0.1", "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

		// besideFixture's cleanup kills the process named in state/pid.
		script := "#!/bin/sh\nstate='" + state + "'\n"
		if tc.beside {
			script += "echo main $$ 10:00 > " + besideLock(s.paths.Work) + "\n"
		}

		script += tc.then + "\n"
		s.compile = func(_ context.Context, _, out string) error {
			if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
				return err
			}

			return os.WriteFile(out, []byte(script), 0o700)
		}

		var err error

		if tc.beside {
			noErr(t, os.WriteFile(bin, []byte(script), 0o700))
			_, err = s.StartBeside(t.Context(), bin)
		} else {
			_, err = s.StartStepPreview(t.Context(), "i1")
		}

		if err == nil {
			t.Errorf("%s: started", tc.name)
		}

		if got := s.EndedPreviews("i1"); len(got) != tc.want {
			t.Errorf("%s: ended %+v, want %d", tc.name, got, tc.want)
		}
	}
}

func TestUnfitDumpStartLeavesNoEndedPreview(t *testing.T) {
	t.Parallel()

	// The line an already built lane binary prints.
	unfit := "patrol: preview: dump /d/" + strings.Repeat("x", tailLineBytes) + "/dump.json does not fit this build: " +
		`decode dump: unknown object member name "feeds"`

	for _, tc := range []struct {
		name, line string
		unfit      bool
		ended      int
	}{
		{"unfit dump", unfit, true, 0},
		{"other error", "patrol: preview: listen: refused", false, 1},
	} {
		s := newHost(t, t.TempDir())
		s.readyWait = testkit.Bound(time.Minute)
		addLaneWorktree(t, s.paths.Work, "i1")
		s.SetPages("127.0.0.1", "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

		s.compile = func(_ context.Context, _, bin string) error {
			if err := os.MkdirAll(filepath.Dir(bin), 0o750); err != nil {
				return err
			}

			return os.WriteFile(bin, []byte("#!/bin/sh\ncat <<'EOF'\n"+tc.line+"\nEOF\nexit 1\n"), 0o700)
		}

		_, err := s.StartDumpPreview(t.Context(), "i1", "/d/dump.json")
		if err == nil || errors.Is(err, ErrDumpUnfit) != tc.unfit {
			t.Fatalf("%s: %v, want ErrDumpUnfit %v", tc.name, err, tc.unfit)
		}

		if tc.unfit && (!strings.Contains(err.Error(), `"feeds"`) || !strings.Contains(err.Error(), dumpLog(s.paths.Work, "i1"))) {
			t.Errorf("%s: %v lacks the reason or the log", tc.name, err)
		}

		if got := s.EndedPreviews("i1"); len(got) != tc.ended {
			t.Errorf("%s: ended %+v, want %d", tc.name, got, tc.ended)
		}
	}
}

func TestExitedPreviewErrorCarriesLogTail(t *testing.T) {
	t.Parallel()

	s, bin, _ := besideFixture(t, false)
	s.readyWait = testkit.Bound(time.Minute)
	addLaneWorktree(t, s.paths.Work, "i1")
	s.SetPages("127.0.0.1", "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

	var script string

	s.compile = func(_ context.Context, _, out string) error {
		if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
			return err
		}

		return os.WriteFile(out, []byte(script), 0o700)
	}

	frames := func(n int, text string) string {
		return "i=0\nwhile [ $i -lt " + strconv.Itoa(n) + " ]; do echo \"" + text + " $i\"; i=$((i+1)); done\n"
	}

	for name, start := range map[string]struct {
		log string
		run func() (string, error)
	}{
		"main": {besideLog(s.paths.Work), func() (string, error) { return s.StartBeside(t.Context(), bin) }},
		"lane": {laneLog(s.paths.Work, "i1"), func() (string, error) { return s.StartStepPreview(t.Context(), "i1") }},
	} {
		fail := func(body string) string {
			t.Helper()
			noErr(t, os.WriteFile(start.log, []byte("stale line\n"), 0o600))

			script = "#!/bin/sh\n" + body + "exit 1\n"
			noErr(t, os.WriteFile(bin, []byte(script), 0o700))

			_, err := start.run()
			if err == nil || !strings.Contains(err.Error(), start.log) {
				t.Fatalf("%s: %v, want an exit naming the log", name, err)
			}

			if name == "main" && !errors.Is(err, errBesideExited) {
				t.Errorf("%s: %v is not errBesideExited", name, err)
			}

			return err.Error()
		}
		tail := func(msg string) (string, int) {
			_, after, _ := strings.Cut(msg, "\n"+journal.DetailPrefix)

			return after, strings.Count(msg, "\n"+journal.DetailPrefix)
		}

		first := fail(frames(30, "noise") + "echo cause alpha\n")
		if got, n := tail(first); n != tailLines || !strings.HasSuffix(got, "cause alpha") || strings.Contains(first, "stale") {
			t.Errorf("%s: %d tail lines in %q", name, n, first)
		}

		second := fail(frames(30, "noise") + "echo cause beta\n")
		if journal.Fingerprint(first) != journal.Fingerprint(second) {
			t.Errorf("%s: differing tails changed the fingerprint", name)
		}

		long := fail(frames(20, strings.Repeat("x", 900)) + "echo cause long\n")
		if got, n := tail(long); n < 2 || len(got) > tailBytes || !strings.HasSuffix(got, "cause long") {
			t.Errorf("%s: %d tail lines of %d bytes", name, n, len(got))
		}

		stack := fail("echo 'panic: boom'\n" + frames(30, "frame"))
		if got, n := tail(stack); n != tailLines || !strings.HasPrefix(got, "panic: boom") || !strings.HasSuffix(got, "frame 29") {
			t.Errorf("%s: panic tail %q", name, stack)
		}
	}
}

func TestEndedPreviews(t *testing.T) {
	t.Parallel()

	const url = "http://127.0.0.1:9/patrol\n"

	for _, tc := range []struct {
		name, log, want, not string
	}{
		{"end line", url + PreviewEnded + "stopped by SIGTERM\n", "stopped by SIGTERM", "killed"},
		{"panic", url + "panic: boom\ngoroutine 1 [running]:\n", "panic: boom", "goroutine"},
		{"url only", url, "no reason", "http://"},
		{"other last line", url + "preview: ship 1\n", "preview: ship 1", "http://"},
		{"own error", url + "patrol: preview: listen: refused\n", "preview: listen: refused", "killed"},
		{"error before serving", "patrol: slow start\n" + url, "no reason", "slow start"},
	} {
		s := newHost(t, t.TempDir())
		lock := laneLock(s.paths.Work, "i1")
		noErr(t, os.MkdirAll(filepath.Dir(lock), 0o750))
		noErr(t, os.WriteFile(lock, []byte("i1 4242 10:00\n"), 0o600))
		noErr(t, os.WriteFile(laneLog(s.paths.Work, "i1"), []byte(tc.log), 0o600))

		got := s.EndedPreviews("i1")
		if len(got) != 1 || got[0].Name != "lane" || got[0].Log != laneLog(s.paths.Work, "i1") ||
			!strings.Contains(got[0].Reason, tc.want) || strings.Contains(got[0].Reason, tc.not) {
			t.Errorf("%s: ended %+v, want the lane's with %q", tc.name, got, tc.want)
		}

		if again := s.EndedPreviews("i1"); len(again) != 0 {
			t.Errorf("%s: reported twice: %v", tc.name, again)
		}
	}

	s := newHost(t, t.TempDir())

	f, release, err := tryHold(laneLock(s.paths.Work, "i1"), "i1")
	noErr(t, err)

	if got := s.EndedPreviews("i1"); len(got) != 0 {
		t.Errorf("a held lock reported: %v", got)
	}

	noErr(t, f.Truncate(0))
	release()

	if got := s.EndedPreviews("i1"); len(got) != 0 {
		t.Errorf("a cleared lock reported: %v", got)
	}

	for _, lock := range []string{laneLock(s.paths.Work, "i1"), dumpLock(s.paths.Work, "i1"), besideLock(s.paths.Work),
		baseLock(s.paths.Work, "i1")} {
		noErr(t, os.WriteFile(lock, []byte("i1 4242 10:00\n"), 0o600))
	}

	s.ForgetEndedPreviews("i1")

	got := s.EndedPreviews("i1")
	if len(got) != 2 || got[0].Name != "main" || got[1].Name != "main" || got[1].Log != baseLog(s.paths.Work, "i1") {
		t.Errorf("after forgetting the lane's: %v, want main's and the base page's", got)
	}
}

func TestBasePreviewPerLane(t *testing.T) {
	t.Parallel()

	s := newHost(t, t.TempDir())
	addLaneWorktree(t, s.paths.Work, "i1", "i2")
	s.SetPreviewTimes(time.Minute, testkit.Bound(time.Minute))
	s.SetPages("127.0.0.1", "", func(addr string, n int) string { return addr + ":" + strconv.Itoa(n) })

	self, err := os.Executable()
	noErr(t, err)

	s.ps = fakePs(self, "patrol preview --keep")

	state := t.TempDir()
	bin := filepath.Join(state, "patrol-base")
	script := "#!/bin/sh\necho $$ >> " + state + "/pids\nfor a; do :; done\necho \"$a $" + PreviewClockEnv + "\" >> " + state +
		"/clocks\necho \"http://$a/patrol\"\nexec sleep 60\n"
	noErr(t, os.WriteFile(bin, []byte(script), 0o700))

	s.compile = func(_ context.Context, _, out string) error {
		if merr := os.MkdirAll(filepath.Dir(out), 0o750); merr != nil {
			return merr
		}

		return os.WriteFile(out, []byte(script), 0o700)
	}

	t.Cleanup(func() {
		for f := range strings.FieldsSeq(readFile(filepath.Join(state, "pids"))) {
			if pid, perr := strconv.Atoi(f); perr == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	clockAt := func(sec int64) { s.now = func() time.Time { return time.Unix(sec, 0) } }
	ctx := t.Context()

	clockAt(1000)

	one, err := s.StartBasePreview(ctx, "i1", "aaa", bin)
	noErr(t, err)

	clockAt(2000)

	two, err := s.StartBasePreview(ctx, "i2", "bbb", bin)
	noErr(t, err)

	if one == two || baseLog(s.paths.Work, "i1") == baseLog(s.paths.Work, "i2") {
		t.Fatalf("lanes share a base page: %q and %q", one, two)
	}

	step, err := s.StartStepPreview(ctx, "i1")
	noErr(t, err)

	addr := strings.TrimSuffix(strings.TrimPrefix(step, "http://"), "/patrol")
	if clocks := readFile(filepath.Join(state, "clocks")); !strings.Contains(clocks, addr+" 1000\n") {
		t.Errorf("the step preview at %s lacks its base page's clock:\n%s", addr, clocks)
	}

	if s.BasePreview("i1", "aaa") != one || s.BasePreview("i2", "bbb") != two {
		t.Fatal("a base page stopped when the lane's preview started")
	}

	if got := s.BasePreview("i1", "ccc"); got != "" {
		t.Errorf("a page of another commit reused: %q", got)
	}

	_, err = s.StartBasePreview(ctx, "i1", "ccc", bin)
	noErr(t, err)

	if s.BasePreview("i1", "ccc") != one || s.BasePreview("i1", "aaa") != "" || s.BasePreview("i2", "bbb") != two {
		t.Fatal("a new commit did not replace the lane's base page alone")
	}

	noErr(t, s.StopLane(ctx, "i1", io.Discard))

	if previewHeld(baseLock(s.paths.Work, "i1")) || s.BasePreview("i2", "bbb") != two {
		t.Error("StopLane of i1 did not stop its base page alone")
	}

	noErr(t, s.StopLane(ctx, "i2", io.Discard))
}

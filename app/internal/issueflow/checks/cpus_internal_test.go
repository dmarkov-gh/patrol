package checks

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/queue"
	"patrol/internal/repotest"
	"patrol/internal/tracker"
)

func TestCheckToolsTakeCPUs(t *testing.T) {
	t.Parallel()

	for _, tool := range []string{"make", "zsh"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}

	dir := t.TempDir()
	copyFile := func(from, to string) {
		data, err := os.ReadFile(from)
		noErr(t, err)
		noErr(t, os.MkdirAll(filepath.Dir(to), 0o750))
		noErr(t, os.WriteFile(to, data, 0o600)) //nolint:gosec // a temp dir path
	}

	if got := repotest.TreeKey("Makefile"); got != "PATROL_TREE_ROOT" {
		t.Errorf("TreeKey(Makefile) = %q", got)
	}

	copyFile(repotest.Path("Makefile"), filepath.Join(dir, "Makefile"))
	copyFile(repotest.Path("scripts", "lint"), filepath.Join(dir, "scripts", "lint"))
	noErr(t, os.MkdirAll(filepath.Join(dir, "app"), 0o750))

	stubs := t.TempDir()
	noErr(t, os.WriteFile(filepath.Join(stubs, "go"), []byte("#!/bin/sh\necho \"$#: $*\"\n"), 0o700))
	// Checks and step sessions export these.
	base := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")

		return slices.Contains([]string{"PATROL_CPUS", "PATROL_TEST_JSON", "PATROL_TEST_TRACE", "MAKEFLAGS", "MFLAGS",
			"MAKELEVEL", "PKGS", "TEST_RUN", "PATH"}, k)
	})
	base = append(base, "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"), "GOLANGCI_LINT_CACHE=/c")

	run := func(env []string, name string, args ...string) string {
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir = dir

		cmd.Env = append(slices.Clone(base), env...)

		out, err := cmd.Output()
		noErr(t, err)

		return strings.Join(strings.Fields(string(out)), " ")
	}

	run(nil, "git", "init", "-q")

	const (
		lintRun   = "run ./cmd/lintstale /c/patrol-green go tool -modfile=../tools/go.mod golangci-lint run"
		testFlags = "-tags preview -vet=off -parallel 4 -timeout " + goTestTimeout
	)

	for _, c := range []struct {
		name       string
		env        []string
		test, lint string
	}{
		{"plain", nil, "--format standard-quiet -- " + testFlags + " ./...", "8: " + lintRun},
		{"plain with a share", []string{"PATROL_CPUS=6"}, "--format standard-quiet -- " + testFlags + " -p 6 ./...",
			"9: " + lintRun + " --concurrency=6"},
		{"json", []string{"PATROL_TEST_JSON=/d/t.json"},
			"--format standard-quiet --jsonfile /d/t.json -- " + testFlags + " ./...", "8: " + lintRun},
		{"json with a share", []string{"PATROL_TEST_JSON=/d/t.json", "PATROL_CPUS=6"},
			"--format standard-quiet --jsonfile /d/t.json -- " + testFlags + " -p 6 ./...",
			"9: " + lintRun + " --concurrency=6"},
	} {
		want := "tool -modfile=../tools/go.mod gotestsum " + c.test
		if got := run(c.env, "make", "-n", "app-test"); !strings.HasSuffix(got, want) {
			t.Errorf("%s: app-test runs %q, want it to end with %q", c.name, got, want)
		}

		if got := run(c.env, "zsh", "-f", filepath.Join(dir, "scripts", "lint")); got != c.lint {
			t.Errorf("%s: golangci-lint got %q, want %q", c.name, got, c.lint)
		}
	}

	want := " -run '^(A|B)$' ./a ./b"
	if got := run(nil, "make", "-n", "app-test", "TEST_RUN=^(A|B)$$", "PKGS=./a ./b"); !strings.HasSuffix(got, want) {
		t.Errorf("app-test with TEST_RUN runs %q, want it to end with %q", got, want)
	}
}

// heldCmd is a command a stubbed checks run is held in: share is what it started on, exit ends it.
type heldCmd struct {
	share int
	exit  chan int
}

type heldRunKey struct{}

// holdCmds has each command of a ctx made by heldRun wait for the test to end it.
func holdCmds(r *Checks) {
	r.Exec = func(ctx context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		started, ok := ctx.Value(heldRunKey{}).(chan heldCmd)
		if !ok {
			return 0, nil
		}

		c := heldCmd{share: r.checkCPUs(ctx, argv), exit: make(chan int)}

		select {
		case started <- c:
		case <-ctx.Done():
			return 0, ctx.Err()
		}

		select {
		case code := <-c.exit:
			return code, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

func heldRun(ctx context.Context) (held context.Context, started chan heldCmd) {
	started = make(chan heldCmd)

	return context.WithValue(ctx, heldRunKey{}, started), started
}

// startRun runs checkAll over n commands of one group; done gets its result.
func startRun(ctx context.Context, r *Checks, wt string, n int) (started chan heldCmd, done chan tracker.End) {
	ctx, started = heldRun(ctx)
	done = make(chan tracker.End, 1)

	cmds := make([]Cmd, n)
	for k := range cmds {
		cmds[k] = Cmd{Argv: []string{"make", "app-vet"}}
	}

	go func() {
		end, _ := r.checkAll(ctx, &tracker.Item{}, wt, cmds, time.Minute)
		done <- end
	}()

	return started, done
}

func wantShare(t *testing.T, r *Checks, what string, c heldCmd, running int) {
	t.Helper()

	if want := commandCPUs(r.e.Levels().ChecksCPUs(runtime.NumCPU(), running), vetTarget); c.share != want {
		t.Errorf("%s takes %d cores, want %d", what, c.share, want)
	}
}

func wantEnd(t *testing.T, r *Checks, done chan tracker.End, passed bool, counted int32) tracker.End {
	t.Helper()

	end := <-done
	if (end.Result == tracker.ResPassed) != passed {
		t.Errorf("a run ended %s, passed wanted %v", end.Result, passed)
	}

	if n := r.checking.Load(); n != counted {
		t.Errorf("%d runs counted, want %d", n, counted)
	}

	return end
}

// wantRecorded fails unless the command's recorded run holds the cores it started on and the runs it saw.
func wantRecorded(t *testing.T, what string, run *tracker.CheckRun, c heldCmd, runs int) {
	t.Helper()

	if run.CPUs != c.share || run.Runs != runs {
		t.Errorf("%s recorded %d cores beside %d runs, want %d beside %d", what, run.CPUs, run.Runs, c.share, runs)
	}
}

func TestChecksShareFollowsRunningRuns(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(other heldCmd, cut context.CancelFunc){
		"passes": func(other heldCmd, _ context.CancelFunc) { other.exit <- 0 },
		"fails":  func(other heldCmd, _ context.CancelFunc) { other.exit <- 1 },
		"is cut": func(_ heldCmd, cut context.CancelFunc) { cut() },
	} {
		t.Run("the second run "+name, func(t *testing.T) {
			t.Parallel()
			checkSecondRunShare(t, name == "passes", end)
		})
	}

	t.Run("a quick run takes no share", func(t *testing.T) {
		t.Parallel()
		checkQuickRunUncounted(t)
	})

	t.Run("the warm run counts", func(t *testing.T) {
		t.Parallel()
		checkWarmRunCounted(t)
	})

	t.Run("under one place every command takes the whole share", func(t *testing.T) {
		t.Parallel()

		r, _, _ := newChecks(t)
		r.e.Running().Levels = queue.Default()
		r.e.Levels().Steps = map[string]queue.Step{tracker.StepChecks: {Commands: 1, CPUs: 3}}
		holdCmds(r)

		want := r.e.Levels().ChecksCPUs(runtime.NumCPU(), 1)
		if want > 3 {
			t.Fatalf("share %d past checks.cpus", want)
		}

		for _, ctx := range []context.Context{t.Context(), WithQuick(t.Context())} {
			started, done := startRun(ctx, r, t.TempDir(), 1)
			held := <-started

			held.exit <- 0

			end := wantEnd(t, r, done, true, 0)

			if held.share != want || end.Output.Runs[0].CPUs != want {
				t.Errorf("a command takes %d cores, recorded %d, want %d", held.share, end.Output.Runs[0].CPUs, want)
			}

			if got := end.Output.Runs[0].Limit; got != 1 {
				t.Errorf("recorded limit %d, want 1", got)
			}
		}
	})
}

func TestCheckCommandTakesMemory(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make")
	}

	r, _, _ := newChecks(t)
	r.e.Running().Levels = queue.Default()
	r.e.Levels().Steps = map[string]queue.Step{tracker.StepChecks: {Memory: 4}}
	r.Exec = r.RunArgv

	dir := t.TempDir()
	put(t, filepath.Join(dir, "Makefile"), "ui-check:\n\t@echo gib=$$PATROL_MEMORY_GIB\n")

	var out strings.Builder

	exit, err := r.checkExec(t.Context(), dir, []string{"make", "-C", dir, "ui-check"}, &out)
	noErr(t, err)

	if exit != 0 || !slices.Contains(strings.Fields(out.String()), "gib=4") {
		t.Errorf("exit %d, output %q, want gib=4", exit, out.String())
	}
}

// checkSecondRunShare overlaps a run of one command, ended by end, with a run of three.
func checkSecondRunShare(t *testing.T, passes bool, end func(heldCmd, context.CancelFunc)) {
	t.Helper()

	r, _, _ := newChecks(t)
	r.e.Running().Levels = queue.Default()
	holdCmds(r)

	a, aDone := startRun(t.Context(), r, t.TempDir(), 3)
	first := <-a
	wantShare(t, r, "a lone run's command", first, 1)

	bctx, cut := context.WithCancel(t.Context())
	defer cut()

	b, bDone := startRun(bctx, r, t.TempDir(), 1)
	other := <-b
	wantShare(t, r, "the second run's command", other, 2)

	first.exit <- 0

	second := <-a
	wantShare(t, r, "the first run's command started beside it", second, 2)

	end(other, cut)

	bEnd := wantEnd(t, r, bDone, passes, 1)

	wantRecorded(t, "the second run's command", &bEnd.Output.Runs[0], other, 2)

	second.exit <- 0

	third := <-a
	wantShare(t, r, "a command started after the second run ended", third, 1)

	third.exit <- 0

	aRuns := wantEnd(t, r, aDone, true, 0).Output.Runs
	wantRecorded(t, "the lone run's command", &aRuns[0], first, 1)
	wantRecorded(t, "the first run's command beside the second", &aRuns[1], second, 2)
	wantRecorded(t, "a command after the second run ended", &aRuns[2], third, 1)
}

func TestHotMacTakesFewerCores(t *testing.T) {
	t.Parallel()

	for _, most := range []int{0, 9, 5} {
		t.Run(fmt.Sprintf("checks.cpus %d", most), func(t *testing.T) {
			t.Parallel()

			r, _, _ := newChecks(t)
			r.e.Running().Levels = queue.Default()
			r.e.Levels().Steps = map[string]queue.Step{tracker.StepChecks: {CPUs: most}}

			var hot atomic.Bool

			stubOf(r).hot = hot.Load
			slack := r.slackCPUs()

			for _, tc := range []struct {
				name   string
				ctx    context.Context //nolint:containedctx // the kind of run is in the ctx
				target string
			}{
				{"app-test", t.Context(), appTestTarget},
				{"ui-check", t.Context(), uiCheckTarget},
				{"app-vet", t.Context(), vetTarget},
				{"a warm UI command", withWarmRun(t.Context()), uiCheckTarget},
				{"a quick command", WithQuick(t.Context()), vetTarget},
			} {
				argv := []string{"make", tc.target}
				cool := r.checkCPUs(tc.ctx, argv)

				hot.Store(true)

				if n := r.checkCPUs(tc.ctx, argv); n < 1 || n >= cool {
					t.Errorf("%s takes %d cores on a hot Mac, want fewer than %d and at least 1", tc.name, n, cool)
				}

				if n := r.slackCPUs(); n != slack {
					t.Errorf("the slack follows %d cores on a hot Mac, want %d", n, slack)
				}

				hot.Store(false)

				if n := r.checkCPUs(tc.ctx, argv); n != cool {
					t.Errorf("%s takes %d cores once cooled, want %d", tc.name, n, cool)
				}
			}

			checkHeldRunAcrossHeat(t, r, &hot)
		})
	}
}

// checkHeldRunAcrossHeat runs three commands, the second started hot: each runs, and only that one takes fewer cores.
func checkHeldRunAcrossHeat(t *testing.T, r *Checks, hot *atomic.Bool) {
	t.Helper()
	holdCmds(r)

	started, done := startRun(t.Context(), r, t.TempDir(), 3)
	first := <-started

	hot.Store(true)

	first.exit <- 0

	second := <-started

	hot.Store(false)

	second.exit <- 0

	third := <-started
	third.exit <- 0

	wantEnd(t, r, done, true, 0)

	if second.share >= first.share || third.share != first.share {
		t.Errorf("shares cool, hot, cooled = %d, %d, %d, want only the hot one lower", first.share, second.share, third.share)
	}
}

func checkQuickRunUncounted(t *testing.T) {
	t.Helper()

	r, _, _ := newChecks(t)
	r.e.Running().Levels = queue.Default()
	holdCmds(r)

	q, qDone := startRun(WithQuick(t.Context()), r, t.TempDir(), 1)
	short := <-q

	if short.share != minCommandCPUs {
		t.Errorf("a quick run's command takes %d cores, want %d", short.share, minCommandCPUs)
	}

	a, aDone := startRun(t.Context(), r, t.TempDir(), 1)
	full := <-a
	wantShare(t, r, "a command beside a quick run", full, 1)

	short.exit <- 0

	wantEnd(t, r, qDone, true, 1)

	full.exit <- 0

	wantEnd(t, r, aDone, true, 0)
}

func checkWarmRunCounted(t *testing.T) {
	t.Helper()

	r, _, root := newChecks(t)
	r.e.Running().Levels = queue.Default()

	put(t, filepath.Join(root, "Makefile"), "check-app: app-vet\napp-vet:\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "makefile")
	holdCmds(r)

	head, err := r.host.MainHead(t.Context())
	noErr(t, err)

	wctx, warm := heldRun(withWarmRun(t.Context()))
	warmDone := make(chan tracker.End, 1)

	go func() {
		r.mainMu.Lock()
		defer r.mainMu.Unlock()

		warmDone <- tracker.End{Result: r.mainChecks(wctx, head, true, false, time.Minute).Result}
	}()

	held := <-warm
	a, aDone := startRun(t.Context(), r, t.TempDir(), 2)
	first := <-a
	wantShare(t, r, "a command beside the warm run", first, 2)

	held.exit <- 0

	wantEnd(t, r, warmDone, true, 1)

	first.exit <- 0

	second := <-a
	wantShare(t, r, "a command after the warm run", second, 1)

	second.exit <- 0

	wantEnd(t, r, aDone, true, 0)
}

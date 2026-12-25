package checks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/machine"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

func TestGoCacheLost(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		out  string
		want bool
	}{
		{"link: open /Users/x/Library/Caches/go-build/ab/ab12-d: no such file or directory", true},
		{"vet: could not import fmt (open : no such file)", true},
		{"open /etc/hosts: no such file or directory", false},
		{"./a.go:3:1: undefined: x", false},
		{"", false},
	} {
		if got := goCacheLost(tc.out); got != tc.want {
			t.Errorf("goCacheLost(%q) = %v, want %v", tc.out, got, tc.want)
		}
	}
}

func TestRunPeakMemory(t *testing.T) {
	t.Parallel()

	if _, ok := machine.Footprint(os.Getpid()); !ok {
		t.Skip("no footprint on this platform")
	}

	r, _, root := newChecks(t)
	r.Exec = r.RunArgv
	id := groomedIssue(t, r)

	item, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	const held = 200

	end, _ := r.All(t.Context(), &item, root, []Cmd{
		{Argv: []string{"sh", "-c", `perl -e 'my $n = 200 << 20; my $x = "a" x $n; sleep 2'; true`}},
		{Argv: []string{"true"}},
	}, time.Minute)

	runs := end.Output.Runs
	if end.Result != tracker.ResPassed || len(runs) != 2 {
		t.Fatalf("%s: %s", end.Result, end.Output.Log)
	}

	if runs[0].PeakMiB < held || end.Output.PeakMiB < held || runs[1].PeakMiB != 0 {
		t.Fatalf("peaks %d and %d, run %d; want the first and the run at least %d, the second 0",
			runs[0].PeakMiB, runs[1].PeakMiB, end.Output.PeakMiB, held)
	}
}

// sleeperScript writes the shell's pid and its child's to the file of $0, then waits for the child.
const sleeperScript = `sleep 60 & echo "$$ $!" > "$0.tmp"; mv "$0.tmp" "$0"; wait`

// sleeper is a check command that runs until killed.
func sleeper(file string) []string { return []string{"sh", "-c", sleeperScript, file} }

// sleeperPids waits for sleeper to write its pids.
func sleeperPids(t *testing.T, file string) []int {
	t.Helper()

	deadline := time.Now().Add(20 * time.Second)

	for {
		if data, err := os.ReadFile(file); err == nil {
			var shell, child int
			if _, err = fmt.Sscan(string(data), &shell, &child); err != nil {
				t.Fatal(err)
			}

			return []int{shell, child}
		}

		if time.Now().After(deadline) {
			t.Fatal("the check did not start")
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func requireGone(t *testing.T, pids []int) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)

	for _, pid := range pids {
		for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			if time.Now().After(deadline) {
				t.Fatalf("pid %d outlived its check", pid)
			}

			time.Sleep(10 * time.Millisecond)
		}
	}
}

// killSleeper runs a sleeper as a check, requires its own group, ends it with kill and says whether ctx was cut.
func killSleeper(ctx context.Context, t *testing.T, r *Checks, file string, kill func()) bool {
	t.Helper()

	ctx, cut := engine.WithCut(ctx)
	returned := make(chan error, 1)

	go func() {
		_, err := r.checkExec(ctx, filepath.Dir(file), sleeper(file), io.Discard)
		returned <- err
	}()

	pids := sleeperPids(t, file)

	if pgid, err := syscall.Getpgid(pids[0]); err != nil || pgid != pids[0] || pgid == syscall.Getpgrp() {
		t.Errorf("pgid of the check = %d, %v, want its own group %d", pgid, err, pids[0])
	}

	kill()

	if err := <-returned; err == nil {
		t.Error("a killed check returned no error")
	}

	requireGone(t, pids)

	return cut.Load()
}

func TestCheckExecKillsLeftovers(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec = r.RunArgv

	for _, tc := range []struct {
		name, script string
		exit         int
	}{
		{"failed, pipe held", `sleep 60 & echo $! > "$0"; exit 1`, 1},
		{"passed, pipe held", `sleep 60 & echo $! > "$0"`, 0},
		{"passed, output redirected", `sleep 60 >/dev/null 2>&1 & echo $! > "$0"`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			file := filepath.Join(t.TempDir(), "child")

			exit, err := r.checkExec(t.Context(), filepath.Dir(file), []string{"sh", "-c", tc.script, file}, io.Discard)
			if exit != tc.exit || err != nil {
				t.Errorf("checkExec = %d, %v, want %d", exit, err, tc.exit)
			}

			data, err := os.ReadFile(file)
			noErr(t, err)

			child, err := strconv.Atoi(strings.TrimSpace(string(data)))
			noErr(t, err)

			requireGone(t, []int{child})
		})
	}
}

func TestCheckExecIgnoresTerminalStops(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec = r.RunArgv

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	const script = `kill -TSTP 0; kill -TTIN 0; kill -TTOU 0; exit 0`

	if exit, err := r.checkExec(ctx, t.TempDir(), []string{"sh", "-c", script}, io.Discard); exit != 0 || err != nil {
		t.Errorf("checkExec = %d, %v, want 0", exit, err)
	}
}

func TestCheckExecOwnGroup(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec = r.RunArgv
	dir := t.TempDir()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	if killSleeper(ctx, t, r, filepath.Join(dir, "cancel"), cancel) {
		t.Error("a cancelled check marked its ctx cut")
	}

	if !killSleeper(t.Context(), t, r, filepath.Join(dir, "stop"), func() { r.e.StopChecks(t.Context()) }) {
		t.Error("a check StopChecks killed left its ctx uncut")
	}

	resume := r.e.StopChecks(t.Context())
	if _, err := r.checkExec(t.Context(), dir, []string{"true"}, io.Discard); !errors.Is(err, engine.ErrStopping) {
		t.Errorf("a check while stopped = %v, want errStopping", err)
	}

	resume()

	if exit, err := r.checkExec(t.Context(), dir, []string{"true"}, io.Discard); exit != 0 || err != nil {
		t.Errorf("a check after resume = %d, %v", exit, err)
	}
}

func TestCheckExecSignalled(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec = r.RunArgv

	const (
		printFail = `printf '%s' "$0"; exit 2`
		done127   = "DONE 87 tests, 87 failures in 12.1s\nmake: *** [app-test] Error 127\n"
	)

	for _, tc := range []struct {
		name, script, out, line string
	}{
		{"terminated", printFail, "make: *** [app-lint] Terminated: 15\n", "make: *** [app-lint] Terminated: 15"},
		{"killed, sub-make", printFail, "make[1]: *** [app-vet] Killed: 9\n", "make[1]: *** [app-vet] Killed: 9"},
		{"interrupt", printFail, "make: *** [ui-check] Interrupt: 2\n", "make: *** [ui-check] Interrupt: 2"},
		{"hangup", printFail, "make: *** [x] Hangup: 1\n", "make: *** [x] Hangup: 1"},
		{"exit 143", printFail, "make: *** [Makefile:34: app-test] Error 143\n", "make: *** [Makefile:34: app-test] Error 143"},
		{"gotestsum", printFail, done127, "make: *** [app-test] Error 127"},
		{"gotestsum, file and line", printFail, "DONE 1 tests in 1s\nmake[1]: *** [Makefile:34: app-test] Error 127\n",
			"make[1]: *** [Makefile:34: app-test] Error 127"},
		{"go test", printFail, "signal: terminated\nFAIL\tp\t1s\n", "signal: terminated"},
		{"go tool", printFail, "go tool gotestsum: signal: terminated\nmake: *** [app-test] Error 1\n",
			"go tool gotestsum: signal: terminated"},
		{"go tool beside go test's own kill", printFail, "*** Test killed: ran too long (11m0s).\ngo tool tygo: signal: killed\n",
			"go tool tygo: signal: killed"},
		{"no newline", printFail, "x\nsignal: killed", "signal: killed"},
		{"ui", printFail, "\nFAIL lint (3.2s, exit null)\n", "FAIL lint (3.2s, exit null)"},
		{"ui 137", printFail, "FAIL test:related (3.2s, exit 137)\n", "FAIL test:related (3.2s, exit 137)"},
		{"before a long tail", `printf '%s\n' "$0"; head -c 200000 /dev/zero | tr '\0' '\n'; exit 2`, "signal: interrupt",
			"signal: interrupt"},
		{"own TERM", `kill -TERM $$`, "", "signal: terminated"},
		{"own KILL", `kill -KILL $$`, "", "signal: killed"},
		{"own ABRT", `kill -ABRT $$`, "", ""},
		{"error 1", printFail, "make: *** [app-lint] Error 1\n", ""},
		{"127 without DONE", printFail, "make: *** [app-test] Error 127\n", ""},
		{"127 of another target", printFail, "DONE 1 tests in 1s\nmake: *** [app-lint] Error 127\n", ""},
		{"indented", printFail, "    signal: killed\n\tmake: *** [x] Killed: 9\n  FAIL lint (1s, exit null)\n", ""},
		{"go test's own kill", printFail, "*** Test killed: ran too long (11m0s).\nsignal: killed\n", ""},
		{"exit 0", `printf '%s' "$0"`, "signal: killed\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var out strings.Builder

			_, err := r.checkExec(t.Context(), t.TempDir(), []string{"sh", "-c", tc.script, tc.out}, &out)

			var line string

			if signalled, ok := errors.AsType[*signalledError](err); ok {
				line = signalled.line
			} else if err != nil {
				t.Fatal(err)
			}

			// The shell names a signal in the system's words.
			if strings.HasPrefix(tc.name, "own ") && tc.line != "" {
				if !strings.HasPrefix(line, "signal: ") {
					t.Errorf("line %q, want a signal", line)
				}
			} else if line != tc.line {
				t.Errorf("line %q, want %q", line, tc.line)
			}

			// nice may warn ahead of the command's own output.
			if !strings.Contains(out.String(), tc.out) {
				t.Errorf("%q not passed on", tc.out)
			}
		})
	}
}

// cutSecond fails the first check with out and cuts the second, as a stop would.
func cutSecond(out string, calls *int) func(context.Context, string, []string, io.Writer) (int, error) {
	return func(ctx context.Context, _ string, _ []string, w io.Writer) (int, error) {
		*calls++
		if *calls == 1 {
			fmt.Fprint(w, out)

			return 1, nil
		}

		engine.MarkCut(ctx)

		return 0, engine.ErrStopping
	}
}

// idleTestLimit leaves a loaded machine time to start a shell.
const idleTestLimit = 3 * time.Second

func TestSilentCheckEndsBlocked(t *testing.T) {
	t.Parallel()

	r, h, _ := newChecks(t)
	r.Exec, r.idle = r.RunArgv, idleTestLimit

	var said []string

	h.St.OnSayItem = func(item int64, format string, args ...any) {
		said = append(said, fmt.Sprintf("%d|", item)+fmt.Sprintf(format, args...))
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "pids")
	cmd := Cmd{Argv: []string{"sh", "-c", "echo started; " + sleeperScript, file}}

	end := checksEnd(t.Context(), r, &tracker.Item{ID: 7, Kind: tracker.KindIssue}, dir, []Cmd{cmd})

	requireGone(t, sleeperPids(t, file))

	if end.Result != tracker.ResBlocked || end.Output.Report != "no output for 3s: "+cmd.String() {
		t.Fatalf("%s, report %q", end.Result, end.Output.Report)
	}

	mustContain(t, "log", end.Output.Log, "no output for 3s", "processes", "started")

	if len(said) != 3 {
		t.Fatalf("said %q", said)
	}

	mustContain(t, "running line", said[0], "7|steward: #7 checks: "+cmd.String())
	mustContain(t, "kill line", said[1], "7|steward: #7 checks: no output for 3s: "+cmd.String(), "processes")
	mustContain(t, "saved line", said[2], "the failed command's output: ")

	// Where ps fails, as in the sandbox, nothing says whether the group held a test binary.
	if !strings.Contains(said[1], "not listed") {
		mustContain(t, "kill line", said[1], "sleep 60", "no Go test binary to dump")
		mustContain(t, "log", end.Output.Log, "no Go test binary to dump")

		if !regexp.MustCompile(`\d+ [A-Z]\S* sleep 60`).MatchString(end.Output.Log) {
			t.Errorf("no STAT in %q", end.Output.Log)
		}
	}

	if files, err := filepath.Glob(filepath.Join(r.e.ItemDir(7), "steps", "checks-idle-*")); err != nil || len(files) != 0 {
		t.Errorf("saved %v, %v, want nothing", files, err)
	}
}

func TestTestBinaries(t *testing.T) {
	t.Parallel()

	got := testBinaries([]proc.GroupProc{
		{PID: 1, Command: "go test -json ./..."},
		{PID: 2, Command: "/tmp/go-build1/b001/runner.test -test.timeout=10m0s"},
		{PID: 3, Command: "gotestsum --jsonfile x.test -- ./..."},
		{PID: 4, Command: "make app-test"},
		{PID: 5, Command: "/tmp/b002/web.test"},
		{PID: 6, Command: "cat /tmp/a.test"},
		{PID: 7, Command: ""},
	})
	if !slices.Equal(got, []int{2, 5}) {
		t.Errorf("testBinaries = %v, want [2 5]", got)
	}
}

const (
	idleHelperEnv    = "PATROL_TEST_IDLE_HELPER"
	idleHelperParked = 20
)

func idleParked(c <-chan struct{}) { <-c }

// idleHelper is a silent, stopped go test binary.
func idleHelper() {
	c := make(chan struct{})
	for range idleHelperParked {
		go idleParked(c)
	}

	time.Sleep(100 * time.Millisecond)

	if err := syscall.Kill(os.Getpid(), syscall.SIGSTOP); err != nil {
		panic(err)
	}

	time.Sleep(time.Minute)
	close(c)
}

func TestSilentGoTestDumpsStacks(t *testing.T) {
	t.Parallel()

	if _, err := proc.GroupCommands(t.Context(), syscall.Getpgrp()); err != nil {
		t.Skip("ps: ", err)
	}

	r, h, _ := newChecks(t)
	r.Exec, r.idle = r.RunArgv, idleTestLimit

	var said []string

	h.St.OnSayItem = func(_ int64, format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }

	// The shell exits 0 whatever the helper does.
	script := `printf '%s\n' '{"Action":"output","Package":"p","Output":"idle-marker\n"}' > "$PATROL_TEST_JSON"; ` +
		idleHelperEnv + `=1 "$0"; exit 0`
	cmd := Cmd{Argv: []string{"sh", "-c", script, os.Args[0]}}

	end := checksEnd(t.Context(), r, &tracker.Item{ID: 8, Kind: tracker.KindIssue}, t.TempDir(), []Cmd{cmd})
	if end.Result != tracker.ResBlocked {
		t.Fatalf("%s, report %q, log %q", end.Result, end.Output.Report, end.Output.Log)
	}

	saved := func(ext string) string {
		t.Helper()

		files, err := filepath.Glob(filepath.Join(r.e.ItemDir(8), "steps", "checks-idle-*"+ext))
		noErr(t, err)

		// *.json matches the test JSON only, *.log the dump only.
		if len(files) != 1 {
			t.Fatalf("saved %s: %v; log %q", ext, files, end.Output.Log)
		}

		return files[0]
	}

	dumpPath, jsonPath := saved(".log"), saved(".test.json")

	dump, err := os.ReadFile(dumpPath)
	noErr(t, err)

	mustContain(t, "dump", string(dump), "SIGQUIT: quit", "idle-marker")

	if n := strings.Count(string(dump), ".idleParked("); n < idleHelperParked {
		t.Errorf("%d parked goroutines in the dump, want %d", n, idleHelperParked)
	}

	if n := strings.Count(string(dump), "\n"); n <= checkTailLines {
		t.Errorf("dump of %d lines fits the tail", n)
	}

	events, err := os.ReadFile(jsonPath)
	noErr(t, err)
	mustContain(t, "test JSON", string(events), "idle-marker")

	mustContain(t, "log", end.Output.Log, "stacks: "+dumpPath, "test JSON: "+jsonPath)

	killIdx := slices.IndexFunc(said, func(s string) bool { return strings.Contains(s, "no output for") })
	if killIdx < 0 {
		t.Fatalf("no kill line in %q", said)
	}

	mustContain(t, "kill line", said[killIdx], "stacks: "+dumpPath, "test JSON: "+jsonPath)

	if !regexp.MustCompile(`(?m)^\d+ T\S* \S+\.test$`).MatchString(end.Output.Log) {
		t.Errorf("no stopped test binary in %q", end.Output.Log)
	}
}

func TestCheckExit(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		signalled []int
		err       error
		idle      bool
	}{
		{"signalled, exit 0", []int{1}, nil, true},
		{"signalled, pipes held", []int{1}, exec.ErrWaitDelay, true},
		{"not signalled, exit 0", nil, nil, false},
		{"not signalled, pipes held", nil, exec.ErrWaitDelay, false},
		{"not signalled, killed", nil, context.Canceled, true},
	} {
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(&idleError{limit: time.Second, signalled: tc.signalled})

		exit, err := checkExit(ctx, "go", tc.err)
		if _, idle := errors.AsType[*idleError](err); exit != 0 || idle != tc.idle || (err != nil) != tc.idle {
			t.Errorf("%s: checkExit = %d, %v", tc.name, exit, err)
		}
	}
}

func TestChattyCheckOutlivesIdleLimit(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	r.Exec, r.idle = r.RunArgv, idleTestLimit
	cmd := Cmd{Argv: []string{"sh", "-c", "for n in 1 2 3 4 5 6 7 8; do echo $n; sleep 0.5; done"}}

	end := checksEnd(t.Context(), r, nil, t.TempDir(), []Cmd{cmd})
	if end.Result != tracker.ResPassed {
		t.Fatalf("%s, report %q, log %q", end.Result, end.Output.Report, end.Output.Log)
	}
}

func TestSilentMainRerunFilesNoMainRed(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 1, 0)
	r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
		if strings.Contains(argv[2], filepath.Join("issues", "main")) {
			return 0, fmt.Errorf("run go: %w", &idleError{limit: time.Minute})
		}

		return 1, nil
	}

	end := failedEnd()
	r.blame(t.Context(), i, worktree(r, i.ID), []string{earlyFail}, nil, &end)

	if end.Result != tracker.ResFailed || end.Output.MainRed != "" || len(r.mainReds) != 0 {
		t.Errorf("end %+v, cached %v", end, r.mainReds)
	}

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change"}) {
		t.Errorf("open issues %q", titles)
	}
}

func TestCutRerunFilesNoMainRed(t *testing.T) {
	t.Parallel()

	const out = "--- FAIL: TestX (0.00s)\nFAIL\tpatrol/x\t0.1s\n"

	r, _, _ := newChecks(t)
	calls := 0
	// The rerun on the branch fails, the one on main is cut.
	r.Exec = cutSecond("", &calls)

	ctx, _ := engine.WithCut(t.Context())
	end := tracker.End{Result: tracker.ResFailed}
	r.blame(ctx, &tracker.Item{Title: "a change"}, t.TempDir(), []string{out}, nil, &end)

	if calls != 2 || end.Output.MainRed != "" || len(r.mainReds) != 0 {
		t.Errorf("blame: %d calls, main red %q, cached %v", calls, end.Output.MainRed, r.mainReds)
	}

	head, err := r.host.MainHead(t.Context())
	noErr(t, err)

	calls = 0
	// main's check fails, its rerun is cut.
	r.Exec = cutSecond(out, &calls)

	ctx, _ = engine.WithCut(t.Context())
	end = r.mainChecks(ctx, head, true, false, time.Minute)

	if calls != 2 || end.Output.MainRed != "" || len(r.mainReds) != 0 {
		t.Errorf("mainChecks: %d calls, end %+v, cached %v", calls, end, r.mainReds)
	}

	if titles := issueTitles(t, r); len(titles) != 0 {
		t.Errorf("issues %v, want none", titles)
	}
}

func TestCheckAllKeepsRetryNote(t *testing.T) {
	t.Parallel()

	r, _, _ := newChecks(t)
	calls := 0
	r.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
		calls++
		if calls == 1 {
			fmt.Fprintln(out, "vet: could not import fmt")

			return 1, nil
		}

		return 0, nil
	}

	end, _ := r.checkAll(t.Context(), &tracker.Item{}, t.TempDir(), []Cmd{{Argv: []string{"make", "check-app"}}}, 0)
	if end.Result != tracker.ResPassed || !strings.Contains(end.Output.Report, "retried 1×: go-build cache lost") {
		t.Fatalf("%s, report %q", end.Result, end.Output.Report)
	}
}

func TestRunChecksRetriesCacheLoss(t *testing.T) {
	t.Parallel()

	const lost = "link: open /Library/Caches/go-build/ab/x-d: no such file or directory"

	for _, tc := range []struct {
		name   string
		msg    string
		fails  int
		result string
		calls  int
		note   string
	}{
		{"one loss", lost, 1, tracker.ResPassed, 2, "retried 1×: go-build cache lost"},
		{"endless loss", lost, 5, tracker.ResFailed, 3, "retried 2×"},
		{"compile error", "./a.go:3:1: undefined: x", 5, tracker.ResFailed, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newChecks(t)
			calls := 0
			r.Exec = func(_ context.Context, _ string, _ []string, out io.Writer) (int, error) {
				calls++
				if calls <= tc.fails {
					fmt.Fprintln(out, tc.msg)

					return 1, nil
				}

				return 0, nil
			}

			end, _, _, _ := r.runChecks(t.Context(), nil, t.TempDir(), []Cmd{{Argv: []string{"make", "check-app"}}}, 0)
			rep := end.Output.Report

			if end.Result != tc.result || calls != tc.calls || strings.Contains(rep, "retried") != (tc.note != "") ||
				!strings.Contains(rep, tc.note) || strings.Contains(end.Output.Log, "retry 1/2") != (tc.note != "") {
				t.Fatalf("%s, %d calls, report %q, log %q", end.Result, calls, rep, end.Output.Log)
			}
		})
	}
}

package proc

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestUtilityWrap(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("QoS classes are darwin's")
	}

	prefix := []string{"/usr/sbin/taskpolicy", "-c", "utility"}

	if got, want := UtilityArgv([]string{"sh", "-c", "true"}), append(slices.Clone(prefix), "sh", "-c", "true"); !slices.Equal(got, want) {
		t.Errorf("UtilityArgv = %v, want %v", got, want)
	}

	missing := []string{"patrol-no-such-binary", "x"}
	if got := UtilityArgv(missing); !slices.Equal(got, missing) {
		t.Errorf("UtilityArgv of a missing binary = %v", got)
	}

	if got := UtilityArgv(nil); len(got) != 0 {
		t.Errorf("UtilityArgv(nil) = %v", got)
	}
}

func TestGitEnvVarsPinLocale(t *testing.T) {
	t.Parallel()

	env := GitEnvVars()
	for _, want := range []string{"LC_ALL=C", "LANGUAGE="} {
		if !slices.Contains(env, want) {
			t.Errorf("GitEnvVars() lacks %q: %v", want, env)
		}
	}
}

func TestUtilityWrapCmd(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("QoS classes are darwin's")
	}

	prefix := []string{"/usr/sbin/taskpolicy", "-c", "utility"}
	file := os.Stdin
	cmd := exec.CommandContext(t.Context(), "sh", "-c", "true")
	cmd.Env, cmd.ExtraFiles = []string{"A=1"}, []*os.File{file}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	path, attr := cmd.Path, cmd.SysProcAttr

	UtilityCmd(cmd)

	if want := append(slices.Clone(prefix), path, "-c", "true"); cmd.Path != prefix[0] || !slices.Equal(cmd.Args, want) {
		t.Errorf("UtilityCmd = %s %v, want %v", cmd.Path, cmd.Args, want)
	}

	if !slices.Equal(cmd.Env, []string{"A=1"}) || !slices.Equal(cmd.ExtraFiles, []*os.File{file}) || cmd.SysProcAttr != attr {
		t.Errorf("UtilityCmd changed env, files or attr: %v %v %v", cmd.Env, cmd.ExtraFiles, cmd.SysProcAttr)
	}

	for _, name := range []string{"patrol-no-such-binary", "/no/such/binary"} {
		gone := exec.CommandContext(t.Context(), name, "x")
		path = gone.Path

		UtilityCmd(gone)

		if gone.Path != path || !slices.Equal(gone.Args, []string{name, "x"}) {
			t.Errorf("UtilityCmd of %s = %s %v", name, gone.Path, gone.Args)
		}
	}
}

func TestUtilityClampsMarkedGit(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("QoS classes are darwin's")
	}

	clamped := func(ctx context.Context) bool {
		git := exec.CommandContext(ctx, "git", "version")
		clamp(ctx, git)

		return git.Path == "/usr/sbin/taskpolicy"
	}

	if clamped(t.Context()) || !clamped(Utility(t.Context())) {
		t.Error("clamp wraps other than only a Utility ctx's git")
	}
}

func TestUtilityKeepsPID(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("QoS classes are darwin's")
	}

	log := filepath.Join(t.TempDir(), "log")

	pid, wait, err := Detached(t.TempDir(), os.Environ(), log, "", UtilityArgv([]string{"sh", "-c", "echo $$"})...)
	if err != nil {
		t.Fatal(err)
	}

	if err = wait(); err != nil {
		t.Fatal(err)
	}

	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.TrimSpace(string(out)); got != strconv.Itoa(pid) {
		t.Errorf("the command's pid = %s, want %d", got, pid)
	}
}

func TestOwnGroupCancel(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 60 & echo $!; wait")
	OwnGroup(cmd)

	cmd.WaitDelay = time.Second

	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}

	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}

	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}

	cancel()

	if err = cmd.Wait(); err == nil {
		t.Error("Wait of a cancelled command = nil")
	}

	for _, pid := range []int{cmd.Process.Pid, child} {
		deadline := time.Now().Add(10 * time.Second)
		for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			if time.Now().After(deadline) {
				t.Fatalf("pid %d outlived the cancel", pid)
			}

			time.Sleep(10 * time.Millisecond)
		}
	}
}

// TestOwnGroupCancelTerm: a cancelled group gets SIGTERM first and SIGKILL only after cancelGrace.
func TestOwnGroupCancelTerm(t *testing.T) {
	t.Parallel()

	marker := filepath.Join(t.TempDir(), "term")

	for _, tc := range []struct {
		name, script string
		killed       bool
	}{
		{"handles TERM", `trap 'echo x > ` + marker + `; exit 0' TERM; echo ready; sleep 60 & wait`, false},
		{"ignores TERM", `trap '' TERM; echo ready; sleep 60 & wait`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			pr, pw, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer pr.Close()

			cmd := exec.CommandContext(ctx, "sh", "-c", tc.script)
			OwnGroup(cmd)

			cmd.Stdout = pw

			err = cmd.Start()
			_ = pw.Close()

			if err != nil {
				t.Fatal(err)
			}

			r := bufio.NewReader(pr)
			if _, err = r.ReadString('\n'); err != nil {
				t.Fatal(err)
			}

			start := time.Now()

			cancel()

			if err = cmd.Wait(); err == nil {
				t.Error("Wait of a cancelled command = nil")
			}

			if late := time.Since(start) >= cancelGrace; late != tc.killed {
				t.Errorf("exit after %v, killed after the grace = %v, want %v", time.Since(start), late, tc.killed)
			}

			// EOF: no process of the group holds the pipe any more.
			if _, err = io.ReadAll(r); err != nil {
				t.Fatal(err)
			}

			if _, err = os.Stat(marker); !tc.killed && err != nil {
				t.Errorf("the TERM trap did not run: %v", err)
			}
		})
	}
}

type failure struct{ key, text string }

// collectFailures is a ctx whose Host reports to the test, and what it has been given.
func collectFailures(t *testing.T) (ctx context.Context, reported func() []failure) {
	t.Helper()

	var (
		mu  sync.Mutex
		got []failure
	)

	h := NewHost()
	h.OnFailure(func(_ context.Context, key, text string) {
		mu.Lock()
		defer mu.Unlock()

		got = append(got, failure{key, text})
	})

	return With(t.Context(), h), func() []failure {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(got)
	}
}

func TestFromCtx(t *testing.T) {
	t.Parallel()

	h := NewHost()
	if From(With(t.Context(), h)) != h {
		t.Error("From did not return the ctx's Host")
	}

	if ctx := t.Context(); With(ctx, nil) != ctx {
		t.Error("With(nil) changed the ctx")
	}

	first, second := From(t.Context()), From(t.Context())
	if first == nil || second == nil || first == second {
		t.Errorf("a bare ctx of a test gave %p and %p, want two Hosts", first, second)
	}
}

func TestHostsKeepOwnReporter(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"one", "two"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, failures := collectFailures(t)

			_, err := Output(Failing(ctx, name), "false")
			if err == nil {
				t.Fatal("false succeeded")
			}

			if got, want := failures(), []failure{{"exec:" + name, err.Error()}}; !slices.Equal(got, want) {
				t.Errorf("reported %v, want %v", got, want)
			}
		})
	}
}

func TestWithBinaryPathKeepsCallerPath(t *testing.T) {
	t.Parallel()

	fakeDir, callerDir := t.TempDir(), t.TempDir()
	ctx := WithBinary(t.Context(), "docker", filepath.Join(fakeDir, "docker"))
	env := []string{"PATH=/os/bin", "A=1", "PATH=" + callerDir, "B=2"}

	got := withBinaryPath(ctx, env)
	want := []string{"A=1", "PATH=" + fakeDir + string(os.PathListSeparator) + callerDir, "B=2"}

	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	if same := withBinaryPath(t.Context(), env); !slices.Equal(same, env) {
		t.Errorf("without a fake: got %v, want %v", same, env)
	}
}

func TestWithGoFlag(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		env  []string
		want []string
	}{
		{"none", []string{"A=1"}, []string{"A=1", "GOFLAGS=-trimpath"}},
		{"foreign", []string{"GOFLAGS=-mod=vendor", "A=1"}, []string{"GOFLAGS=-mod=vendor -trimpath", "A=1"}},
		{"empty", []string{"GOFLAGS="}, []string{"GOFLAGS=-trimpath"}},
		{"present", []string{"GOFLAGS=-trimpath -race"}, []string{"GOFLAGS=-trimpath -race"}},
	} {
		if got := WithGoFlag(c.env, "-trimpath"); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOutputTimeoutNamesArgs(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	_, err := Output(ctx, "sleep", "5")
	if err == nil || !errors.Is(err, ErrTimeout) || !strings.Contains(err.Error(), "sleep 5") {
		t.Fatalf("err = %v, want ErrTimeout naming `sleep 5`", err)
	}
}

func TestOutputInput(t *testing.T) {
	t.Parallel()

	out, err := OutputInput(t.Context(), nil, "one\ntwo\n", "cat")
	if err != nil || string(out) != "one\ntwo\n" {
		t.Fatalf("out = %q, %v", out, err)
	}
}

func TestRunTo(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	var out strings.Builder

	err := RunTo(t.Context(), dir, &out, "sh", "-c", "echo out; echo err >&2; pwd; exit 3")

	ee, ok := errors.AsType[*exec.ExitError](err)
	if !ok || ee.ExitCode() != 3 {
		t.Fatalf("err = %v, want exit 3", err)
	}

	if got := out.String(); !strings.Contains(got, "out\n") || !strings.Contains(got, "err\n") || !strings.Contains(got, filepath.Base(dir)) {
		t.Errorf("output %q, want stdout, stderr and the dir %s", got, dir)
	}

	if err := RunTo(t.Context(), dir, &out, "patrol-no-such-binary"); err == nil {
		t.Error("a missing binary gave no error")
	}
}

func TestOutputStderrLastLine(t *testing.T) {
	t.Parallel()

	_, err := Output(t.Context(), "sh", "-c", `printf "a\nb\n\n" >&2; exit 1`)
	if err == nil {
		t.Fatal("want an error")
	}

	msg := err.Error()
	if !strings.Contains(msg, "b") || strings.Contains(msg, "\n") || strings.Contains(msg, ": a") {
		t.Fatalf("err = %q, want one line holding b", msg)
	}
}

func TestGoBuildsWithHostCaches(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	envFile := filepath.Join(home, "env")
	script := "#!/bin/sh\nenv > '" + envFile + "'\n"

	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("GOCACHE", "/shared/go-build")
	t.Setenv("GOMODCACHE", "/shared/mod")

	if err := Go(WithBinary(t.Context(), "go", filepath.Join(bin, "go")), "build", "./..."); err != nil {
		t.Fatal(err)
	}

	out, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}

	env := strings.Split(strings.TrimSpace(string(out)), "\n")
	root := filepath.Join(home, HostCacheHome, string(BuildCaches))

	for _, key := range []string{"GOCACHE", "GOMODCACHE"} {
		if v := envValue(env, key); !underRoot(root, v) {
			t.Errorf("%s = %q, want under %s", key, v, root)
		}
	}
}

func TestGoReportsOutputTail(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	file := filepath.Join(t.TempDir(), "main.go")

	var src strings.Builder

	src.WriteString("package main\nimport (\n\"fmt\"\n\"os\"\n)\nfunc main() {\n")
	src.WriteString("for i := range 40 { fmt.Fprintf(os.Stderr, \"line-%02d\\n\", i) }\nos.Exit(1)\n}\n")

	if err := os.WriteFile(file, []byte(src.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	err := Go(t.Context(), "run", file)
	if err == nil {
		t.Fatal("want an error")
	}

	head, tail, _ := strings.Cut(err.Error(), "\n")
	lines := strings.Split(tail, "\n")

	if head != "go: exit status 1: build failed:" || len(lines) != goTailLines {
		t.Fatalf("err = %q, want the head and %d lines", err, goTailLines)
	}

	// go run ends with its own `exit status 1` line.
	if lines[0] != "line-11" || lines[goTailLines-2] != "line-39" {
		t.Errorf("tail = %q, want line-11 through line-39", lines)
	}
}

func TestReportKeyedFailure(t *testing.T) {
	t.Parallel()

	base, failures := collectFailures(t)
	ctx := Failing(base, "false")

	_, outErr := Output(ctx, "false")
	attErr := Attached(ctx, "false")

	if outErr == nil || attErr == nil {
		t.Fatalf("errors %v, %v, want both set", outErr, attErr)
	}

	want := []failure{{"exec:false", outErr.Error()}, {"exec:false", attErr.Error()}}
	if got := failures(); !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
}

func TestReportUnkeyedAndSuccess(t *testing.T) {
	t.Parallel()

	ctx, failures := collectFailures(t)

	if _, err := Output(ctx, "false"); err == nil {
		t.Fatal("false succeeded")
	}

	if _, err := Output(Failing(ctx, "true"), "true"); err != nil {
		t.Fatal(err)
	}

	if got := failures(); len(got) != 0 {
		t.Errorf("reported %v, want nothing", got)
	}
}

func TestReportNilReporter(t *testing.T) {
	t.Parallel()

	ctx, failures := collectFailures(t)
	From(ctx).OnFailure(nil)

	if _, err := Output(Failing(ctx, "false"), "false"); err == nil {
		t.Error("a keyed failing call returned no error")
	}

	if got := failures(); len(got) != 0 {
		t.Errorf("a dropped reporter got %v", got)
	}
}

func TestReportCanceled(t *testing.T) {
	t.Parallel()

	base, failures := collectFailures(t)

	canceled, cancel := context.WithCancel(base)
	cancel()

	if _, err := Output(Failing(canceled, "sleep"), "sleep", "5"); err == nil {
		t.Fatal("a canceled call returned no error")
	}

	if got := failures(); len(got) != 0 {
		t.Errorf("a canceled call reported %v, want nothing", got)
	}

	late, stop := context.WithTimeout(base, 50*time.Millisecond)
	defer stop()

	if _, err := Output(Failing(late, "sleep"), "sleep", "5"); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}

	if got := failures(); len(got) != 1 || got[0].key != "exec:sleep" {
		t.Errorf("a call past its deadline reported %v, want one under exec:sleep", got)
	}
}

func TestReportExcused(t *testing.T) {
	t.Parallel()

	base, failures := collectFailures(t)
	ctx := Excusing(Failing(base, "false"), func(err error) bool { return errors.Is(err, ErrTimeout) })

	late, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()

	if _, err := Output(late, "sleep", "5"); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout returned", err)
	}

	if got := failures(); len(got) != 0 {
		t.Fatalf("an excused timeout reported %v, want nothing", got)
	}

	if _, err := Output(ctx, "false"); err == nil {
		t.Fatal("false succeeded")
	}

	if got := failures(); len(got) != 1 || got[0].key != "exec:false" {
		t.Errorf("another failure reported %v, want one under exec:false", got)
	}
}

func TestGitReport(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	ctx, failures := collectFailures(t)
	dir, _ := gitRepo(t)

	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"add", "f"}, {"commit", "-q", "-m", "f"}} {
		if out, err := rawGit(t, dir, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Git(ctx, dir, "diff", "--quiet"); ExitCode(err) != 1 {
		t.Fatalf("diff --quiet: %v, want exit 1", err)
	}

	if got := failures(); len(got) != 0 {
		t.Fatalf("an unkeyed exit reported %v, want nothing", got)
	}

	_, err := Git(Failing(ctx, "git-rev-parse"), dir, "rev-parse", "--verify", "nope")
	if err == nil {
		t.Fatal("rev-parse --verify nope succeeded")
	}

	if got, want := failures(), []failure{{"exec:git-rev-parse", err.Error()}}; !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
}

func TestGitWaitsForHeldPipes(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)

	out, err := Git(t.Context(), dir, "-c", "alias.hold=!sleep 2 & echo ok", "hold")
	if err != nil || out != "ok" {
		t.Errorf("hold = %q, %v, want ok", out, err)
	}
}

func TestTreeUnder(t *testing.T) {
	t.Parallel()

	parents := map[int]int{1: 0, 10: 1, 11: 10, 12: 10, 20: 11, 30: 2, 40: 40}

	if got, want := treeUnder(10, parents), []int{11, 12, 20}; !slices.Equal(got, want) {
		t.Errorf("treeUnder(10) = %v, want %v", got, want)
	}

	if got := treeUnder(20, parents); len(got) != 0 {
		t.Errorf("treeUnder(20) = %v, want none", got)
	}

	if got := treeUnder(40, parents); len(got) != 0 {
		t.Errorf("treeUnder(40) = %v, want none for a self-parented pid", got)
	}
}

func TestDescendants(t *testing.T) {
	t.Parallel()

	cmd := exec.CommandContext(t.Context(), "sh", "-c", "sleep 60 & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})

	var got []int

	for range 50 {
		if got = Descendants(os.Getpid()); len(got) >= 2 {
			break
		}

		time.Sleep(100 * time.Millisecond)
	}

	if len(got) < 2 || !slices.Contains(got, cmd.Process.Pid) {
		t.Errorf("Descendants = %v, want the shell %d and its sleep", got, cmd.Process.Pid)
	}
}

func TestEnvironDrops(t *testing.T) {
	t.Setenv("PROC_DROP_ME", "1")
	t.Setenv("PROC_KEEP_ME", "1")

	var drop, keep bool

	for _, kv := range Environ("PROC_DROP_ME") {
		drop = drop || kv == "PROC_DROP_ME=1"
		keep = keep || kv == "PROC_KEEP_ME=1"
	}

	if drop || !keep {
		t.Errorf("drop %v keep %v", drop, keep)
	}
}

func TestExePath(t *testing.T) {
	t.Parallel()

	got, err := ExePath(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}

	self, _ := os.Executable()
	if filepath.Base(got) != filepath.Base(self) {
		t.Errorf("ExePath = %q, want the base of %q", got, self)
	}

	if IsClaude(0, 0) {
		t.Error("pid 0 is not claude")
	}
}

func TestIsClaudeNegative(t *testing.T) {
	t.Parallel()

	cmd := exec.CommandContext(t.Context(), "/bin/sleep", "5")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}

	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	if got, err := ExePath(cmd.Process.Pid); err != nil || got != "/bin/sleep" {
		t.Errorf("ExePath = %q, %v, want /bin/sleep", got, err)
	}

	if IsClaude(cmd.Process.Pid, 0) {
		t.Error("a process run from a path without claude is not claude")
	}
}

func TestStartTimeOwnProcess(t *testing.T) {
	t.Parallel()

	first, err := StartTime(os.Getpid())
	if err != nil || first == 0 {
		t.Fatalf("StartTime = %d, %v", first, err)
	}

	second, err := StartTime(os.Getpid())
	if err != nil || second != first {
		t.Fatalf("StartTime again = %d, %v, want %d", second, err, first)
	}
}

func TestIsClaudeWrongStart(t *testing.T) {
	t.Parallel()

	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}

	bin := filepath.Join(t.TempDir(), "claude")
	if err = os.Symlink(sleep, bin); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), bin, "60")
	if err = cmd.Start(); err != nil {
		t.Skip(err)
	}

	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	pid := cmd.Process.Pid
	if !IsClaude(pid, 0) {
		t.Skip("the fake claude is not visible")
	}

	start, err := StartTime(pid)
	if err != nil {
		t.Fatal(err)
	}

	if !IsClaude(pid, start) {
		t.Error("the real start is claude")
	}

	if IsClaude(pid, start+1) {
		t.Error("a wrong start is not claude")
	}
}

func TestGitExitCode(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	if _, err := Git(t.Context(), dir, "init", "-q"); err != nil {
		t.Fatal(err)
	}

	_, err := Git(t.Context(), dir, "rev-parse", "--verify", "nope")
	if got := ExitCode(err); got != 128 {
		t.Errorf("rev-parse: exit %d (%v), want 128", got, err)
	}

	_, err = Git(t.Context(), dir, "grep", "-e", "nope")
	if got := ExitCode(err); got != 1 {
		t.Errorf("grep: exit %d (%v), want 1", got, err)
	}

	if got := ExitCode(os.ErrNotExist); got != -1 {
		t.Errorf("plain error: exit %d, want -1", got)
	}
}

func TestFetchLockSharedByWorktree(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)
	other, _ := gitRepo(t)
	tree := filepath.Join(t.TempDir(), "wt")

	if out, err := rawGit(t, dir, "worktree", "add", "-q", "-b", "wt", tree).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v: %s", err, out)
	}

	ctx := With(t.Context(), NewHost())

	if fetchLock(ctx, dir) != fetchLock(ctx, tree) {
		t.Error("a checkout and its worktree got different mutexes")
	}

	if fetchLock(ctx, dir) == fetchLock(ctx, other) {
		t.Error("two repos share a mutex")
	}

	plain := t.TempDir()

	first, second := fetchLock(ctx, plain), fetchLock(ctx, plain)
	if first != second {
		t.Error("a dir without git dirs got different mutexes")
	}
}

func TestLockRace(t *testing.T) {
	t.Parallel()

	race := "error: cannot lock ref 'refs/remotes/origin/main': is at 30e70221 but expected e7995ebf"
	if !lockRace(race) {
		t.Error("a lock race was not recognised")
	}

	if lockRace("fatal: Could not read from remote repository.") {
		t.Error("a remote failure was taken for a lock race")
	}
}

func TestFetchRetriesLockRaceOnce(t *testing.T) {
	t.Parallel()

	base, failures := collectFailures(t)
	ctx := Failing(base, "git-fetch")
	race := errors.New("git fetch: cannot lock ref 'refs/remotes/origin/main'")
	other := errors.New("git fetch: Could not read from remote repository")
	dir := t.TempDir()

	// run answers errs in turn, then success; each case reports as many failures as it lists.
	cases := []struct {
		name     string
		errs     []error
		wantErr  error
		attempts int
		reported int
	}{
		{"one race passes", []error{race}, nil, 2, 0},
		{"two races fail", []error{race, race}, race, 2, 1},
		{"other error is not retried", []error{other}, other, 1, 1},
	}

	for _, tc := range cases {
		attempts := 0
		before := len(failures())

		_, err := fetchSerial(ctx, dir, 0, func(c context.Context) (string, error) {
			defer func() { attempts++ }()

			if attempts < len(tc.errs) {
				return "", Report(c, tc.errs[attempts])
			}

			return "ok", nil
		})

		if !errors.Is(err, tc.wantErr) || attempts != tc.attempts {
			t.Errorf("%s: %v after %d attempts, want %v after %d", tc.name, err, attempts, tc.wantErr, tc.attempts)
		}

		if got := failures()[before:]; len(got) != tc.reported {
			t.Errorf("%s: reported %v, want %d failures", tc.name, got, tc.reported)
		}
	}
}

func rawGit(t *testing.T, dir string, args ...string) *exec.Cmd {
	t.Helper()

	return exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
}

func gitRepo(t *testing.T) (dir, marker string) {
	t.Helper()

	dir = t.TempDir()
	marker = filepath.Join(t.TempDir(), "ran")

	run := func(args ...string) {
		t.Helper()

		cmd := rawGit(t, dir, args...)

		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")

		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	run("init", "-q")
	run("config", "user.name", "t")
	run("config", "user.email", "t@example.com")
	run("commit", "-q", "--allow-empty", "-m", "first")

	return dir, marker
}

func writeHook(t *testing.T, path, marker string) {
	t.Helper()

	if err := os.WriteFile(path, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestGitEnvFromContext(t *testing.T) {
	t.Parallel()

	dir, _ := gitRepo(t)

	if _, err := Git(t.Context(), dir, "config", "--get", "x.y"); err == nil {
		t.Fatal("x.y is set without a context env")
	}

	for _, want := range []string{"one", "two"} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()

			cfg := filepath.Join(t.TempDir(), "gitconfig")
			if err := os.WriteFile(cfg, []byte("[x]\n\ty = "+want+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			ctx := WithGitEnv(t.Context(), "GIT_CONFIG_GLOBAL="+cfg)

			if got, err := Git(ctx, dir, "config", "--get", "x.y"); err != nil || got != want {
				t.Errorf("x.y = %q, %v, want %q", got, err, want)
			}

			if _, err := Git(t.Context(), dir, "config", "--get", "x.y"); err == nil {
				t.Error("a context env leaked into a plain context")
			}
		})
	}
}

func TestGitRefusesLocalConfig(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	for _, key := range []string{"core.fsmonitor", "core.hooksPath", "gpg.program", "core.sshCommand", "filter.x.clean"} {
		dir, marker := gitRepo(t)

		script := filepath.Join(t.TempDir(), "hook.sh")
		writeHook(t, script, marker)

		if err := exec.CommandContext(t.Context(), "git", "-C", dir, "config", key, script).Run(); err != nil {
			t.Fatal(err)
		}

		attrs := filepath.Join(dir, ".gitattributes")
		if err := os.WriteFile(attrs, []byte("* filter=x\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		for _, args := range [][]string{{"status"}, {"commit", "--allow-empty", "-m", "x"}, {"commit", "-S", "--allow-empty", "-m", "x"}} {
			_, err := Git(t.Context(), dir, args...)
			if !errors.Is(err, ErrConfigKey) {
				t.Errorf("%s %v: err = %v, want ErrConfigKey", key, args, err)
			}
		}

		if _, err := os.Stat(marker); err == nil {
			t.Errorf("%s: marker written", key)
		}
	}
}

func TestGitConfigCheckCachedUntilConfigChanges(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")

	if out, err := rawGit(t, dir, "worktree", "add", "-q", "--detach", wt).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v: %s", err, out)
	}

	h := NewHost()
	ctx := With(t.Context(), h)

	for _, d := range []string{dir, wt} {
		if _, err := Git(ctx, d, "status"); err != nil {
			t.Fatal(err)
		}

		if _, shared := configKeys(d); shared == "" {
			t.Fatalf("%s: no shared key", d)
		} else if _, ok := h.configPassed.Load(shared); !ok {
			t.Fatalf("%s: a passed check is not cached", d)
		}
	}

	if out, err := rawGit(t, dir, "config", "core.hooksPath", "/x").CombinedOutput(); err != nil {
		t.Fatalf("config: %v: %s", err, out)
	}

	for _, d := range []string{dir, wt} {
		if _, err := Git(ctx, d, "status"); !errors.Is(err, ErrConfigKey) {
			t.Errorf("%s: err = %v after a key was written, want ErrConfigKey", d, err)
		}
	}
}

// configLists counts the config gate's runs in dir that the GitCountEnv file holds.
func configLists(t *testing.T, file, dir string) int {
	t.Helper()

	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	} else if err != nil {
		t.Fatal(err)
	}

	n := 0

	for l := range strings.Lines(string(data)) {
		if strings.HasPrefix(l, dir+GitCountSep) && strings.Contains(l, GitCountSep+"config"+GitCountSep+"--list") {
			n++
		}
	}

	return n
}

func mustGit(t *testing.T, args ...string) {
	t.Helper()

	if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func refusedKey(ctx context.Context, t *testing.T, dir string) {
	t.Helper()

	if _, err := Git(ctx, dir, "status"); !errors.Is(err, ErrConfigKey) {
		t.Errorf("%s: err = %v, want ErrConfigKey", dir, err)
	}
}

// configRepo is gitRepo's config with extensions.worktreeConfig on, so git reads both config.worktree files.
func configRepo(t *testing.T) string {
	t.Helper()

	dir, _ := gitRepo(t)
	mustGit(t, "-C", dir, "config", "extensions.worktreeConfig", "true")

	return dir
}

func TestGitConfigPassSharedAcrossDirs(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)

	count := filepath.Join(t.TempDir(), "count")
	t.Setenv(GitCountEnv, count)

	for _, tc := range []struct {
		name string
		// write puts a forbidden key in one hashed file of repo or its worktree wt and names the dirs it reaches.
		write func(repo, wt string) []string
	}{
		{"common config", func(repo, wt string) []string {
			mustGit(t, "-C", repo, "config", "core.hooksPath", "/x")

			return []string{repo, wt}
		}},
		{"worktree config.worktree", func(_, wt string) []string {
			mustGit(t, "-C", wt, "config", "--worktree", "core.hooksPath", "/x")

			return []string{wt}
		}},
		{"common config.worktree", func(repo, _ string) []string {
			mustGit(t, "-C", repo, "config", "--worktree", "core.hooksPath", "/x")

			return []string{repo}
		}},
	} {
		first, repo := configRepo(t), configRepo(t)
		wt := filepath.Join(t.TempDir(), "wt")
		mustGit(t, "-C", repo, "worktree", "add", "-q", "--detach", wt)

		ctx := With(t.Context(), NewHost())

		for _, d := range []string{first, repo, wt} {
			if _, err := Git(ctx, d, "status"); err != nil {
				t.Fatal(err)
			}
		}

		if n := configLists(t, count, first); n != 1 {
			t.Errorf("%s: first repo: %d config gate runs, want 1", tc.name, n)
		}

		for _, d := range []string{repo, wt} {
			if n := configLists(t, count, d); n != 0 {
				t.Errorf("%s: %s: %d config gate runs with passed bytes, want 0", tc.name, d, n)
			}
		}

		for _, d := range tc.write(repo, wt) {
			refusedKey(ctx, t, d)
		}
	}
}

func TestGitConfigIncludeNeverShared(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)

	ctx := With(t.Context(), NewHost())

	clean, _ := gitRepo(t)
	if _, err := Git(ctx, clean, "status"); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"include.path", "includeIf.gitdir:/**.path"} {
		for _, body := range []string{"[user]\n\tname = t\n", "[core]\n\thooksPath = /x\n"} {
			included := filepath.Join(t.TempDir(), "included")
			write(t, included, body)

			for range 2 {
				dir, _ := gitRepo(t)
				mustGit(t, "-C", dir, "config", key, included)
				refusedKey(ctx, t, dir)
			}
		}
	}
}

func TestGitConfigSharedKeyNeedsGitsGitdir(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)

	ctx := With(t.Context(), NewHost())

	clean, _ := gitRepo(t)
	if _, err := Git(ctx, clean, "status"); err != nil {
		t.Fatal(err)
	}

	// cleanRepo gives dir a .git without HEAD whose config holds the passed bytes.
	cleanRepo := func(dir string) {
		mustGit(t, "init", "-q", dir)
		mustGit(t, "-C", dir, "config", "user.name", "t")
		mustGit(t, "-C", dir, "config", "user.email", "t@example.com")

		if err := os.Remove(filepath.Join(dir, ".git", "HEAD")); err != nil {
			t.Fatal(err)
		}
	}

	parent, _ := gitRepo(t)
	mustGit(t, "-C", parent, "config", "core.hooksPath", "/x")

	headless := filepath.Join(parent, "child")
	cleanRepo(headless)
	refusedKey(ctx, t, headless)

	spaced, _ := gitRepo(t)
	evil := filepath.Join(spaced, ".git") + " "
	mustGit(t, "init", "-q", "--bare", evil)
	mustGit(t, "--git-dir", evil, "config", "core.hooksPath", "/x")

	spacedLink := t.TempDir()
	write(t, filepath.Join(spacedLink, ".git"), "gitdir: "+evil+"\n")
	refusedKey(ctx, t, spacedLink)

	evil, _ = gitRepo(t)
	mustGit(t, "-C", evil, "config", "core.hooksPath", "/x")

	sub := filepath.Join(evil, "sub")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}

	gitDir := filepath.Join(t.TempDir(), "g")
	// Cleaned lexically, commondir would name this clean common dir.
	cleanRepo(gitDir)
	write(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(gitDir, "commondir"), "link/../.git\n")

	if err := os.Symlink(sub, filepath.Join(gitDir, "link")); err != nil {
		t.Fatal(err)
	}

	dotDot := t.TempDir()
	write(t, filepath.Join(dotDot, ".git"), "gitdir: "+gitDir+"\n")
	refusedKey(ctx, t, dotDot)
}

func TestResolveRefMatchesGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	raw := func(d string, args ...string) string {
		out, err := rawGit(t, d, args...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}

		return strings.TrimSpace(string(out))
	}

	raw(dir, "branch", "-M", "main")
	raw(dir, "commit", "-q", "--allow-empty", "-m", "second")
	raw(dir, "update-ref", "refs/remotes/origin/main", "HEAD~1")
	raw(dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	raw(dir, "branch", "loose", "HEAD~1")
	raw(dir, "pack-refs", "--all")
	raw(dir, "branch", "-f", "loose", "HEAD")
	raw(dir, "worktree", "add", "-q", "--detach", wt, "HEAD~1")

	for _, d := range []string{dir, wt} {
		gitDir, common, ok := gitDirs(d)
		if !ok {
			t.Fatalf("%s: no git dirs", d)
		}

		for _, rev := range []string{"HEAD", "main", "loose", "refs/remotes/origin/HEAD", "refs/heads/main"} {
			if got, ok := resolveRef(gitDir, common, rev); !ok || got != raw(d, "rev-parse", rev) {
				t.Errorf("%s %s: %q %v, git says %s", d, rev, got, ok, raw(d, "rev-parse", rev))
			}
		}
	}

	raw(dir, "tag", "loose")

	gitDir, common, _ := gitDirs(dir)
	if _, ok := resolveRef(gitDir, common, "loose"); ok {
		t.Error("a branch a tag shadows resolved")
	}
}

func TestRevParseMatchesGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	raw := func(d string, args ...string) string {
		out, err := rawGit(t, d, args...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}

		return strings.TrimSpace(string(out))
	}

	raw(dir, "branch", "-M", "main")
	raw(dir, "commit", "-q", "--allow-empty", "-m", "second")
	raw(dir, "update-ref", "refs/patrol/mark", "HEAD~1")
	raw(dir, "worktree", "add", "-q", "--detach", wt, "HEAD~1")

	h := NewHost()
	ctx := With(t.Context(), h)

	var spawned []string

	stop := h.TraceGit(func(_ string, args []string) { spawned = append(spawned, strings.Join(args, " ")) })
	defer stop()

	check := func(d string) {
		t.Helper()

		spawned = nil

		if got, err := RevParse(ctx, d, "HEAD", "main"); err != nil || got != raw(d, "rev-parse", "HEAD", "main") {
			t.Errorf("%s: RevParse HEAD main %q %v, git says %q", d, got, err, raw(d, "rev-parse", "HEAD", "main"))
		}

		if got, err := VerifyRef(ctx, d, "refs/patrol/mark"); err != nil || got != raw(d, "rev-parse", "refs/patrol/mark") {
			t.Errorf("%s: VerifyRef %q %v, git says %s", d, got, err, raw(d, "rev-parse", "refs/patrol/mark"))
		}

		if _, err := VerifyRef(ctx, d, "refs/patrol/missing"); ExitCode(err) != 1 {
			t.Errorf("%s: a missing ref: %v, want exit 1", d, err)
		}

		if len(spawned) > 0 {
			t.Errorf("%s: file reads started git: %v", d, spawned)
		}
	}

	for _, d := range []string{dir, wt} {
		check(d)
	}

	raw(dir, "commit", "-q", "--allow-empty", "-m", "third")
	raw(wt, "commit", "-q", "--allow-empty", "-m", "lane")
	raw(dir, "update-ref", "refs/patrol/mark", "HEAD")
	raw(dir, "pack-refs", "--all")

	for _, d := range []string{dir, wt} {
		check(d)
	}

	if got, err := RevParse(ctx, dir, "main^"); err != nil || got != raw(dir, "rev-parse", "main^") || len(spawned) != 1 {
		t.Errorf("main^: %q %v after %v, git says %s", got, err, spawned, raw(dir, "rev-parse", "main^"))
	}
}

func TestMergeBaseFollowsMovedRefs(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)

	run := func(args ...string) {
		if out, err := rawGit(t, dir, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	run("branch", "-M", "main")
	run("branch", "side")
	run("commit", "-q", "--allow-empty", "-m", "second")

	first, err := Git(t.Context(), dir, "rev-parse", "side")
	if err != nil {
		t.Fatal(err)
	}

	host := NewHost()
	ctx := With(t.Context(), host)

	var spawned int

	stop := host.TraceGit(func(string, []string) { spawned++ })
	defer stop()

	for range 2 {
		mergeBaseIs(ctx, t, dir, first, 1)
	}

	if spawned != 1 {
		t.Errorf("merge-base twice and is-ancestor started %d git processes, want 1", spawned)
	}

	run("branch", "-f", "side", "main")

	head, err := Git(t.Context(), dir, "rev-parse", "main")
	if err != nil {
		t.Fatal(err)
	}

	spawned = 0

	mergeBaseIs(ctx, t, dir, head, 0)

	if spawned != 0 {
		t.Errorf("equal branches started %d git processes, want 0", spawned)
	}

	// side is now main's parent: the base of the same two commits answers is-ancestor in both orders.
	run("commit", "-q", "--allow-empty", "-m", "third")

	spawned = 0

	for _, ends := range [][2]string{{"side", "main"}, {"main", "side"}} {
		if _, err = Git(ctx, dir, "merge-base", ends[0], ends[1]); err != nil {
			t.Fatal(err)
		}

		_, err = Git(ctx, dir, "merge-base", "--is-ancestor", ends[0], ends[1])
		if want := map[string]int{"side": 0, "main": 1}[ends[0]]; max(ExitCode(err), 0) != want {
			t.Errorf("is-ancestor %v: err %v, want exit %d", ends, err, want)
		}
	}

	if spawned != 2 {
		t.Errorf("two merge-bases and two is-ancestor started %d git processes, want 2", spawned)
	}

	// A sha may name a tag object, which only git peels.
	run("tag", "-a", "-m", "t", "obj", "main")

	tag, err := Git(ctx, dir, "rev-parse", "obj")
	if err != nil {
		t.Fatal(err)
	}

	spawned = 0

	if _, err = Git(ctx, dir, "merge-base", "--is-ancestor", tag, tag); err != nil || spawned != 1 {
		t.Errorf("is-ancestor of a tag object: err %v after %d git processes, want none after 1", err, spawned)
	}
}

// mergeBaseIs checks main and side's merge base and the exit of main --is-ancestor side.
func mergeBaseIs(ctx context.Context, t *testing.T, dir, want string, ancestorExit int) {
	t.Helper()

	if base, err := Git(ctx, dir, "merge-base", "main", "side"); err != nil || base != want {
		t.Errorf("merge-base %q %v, want %s", base, err, want)
	}

	if _, err := Git(ctx, dir, "merge-base", "--is-ancestor", "main", "side"); max(ExitCode(err), 0) != ancestorExit {
		t.Errorf("is-ancestor err %v, want exit %d", err, ancestorExit)
	}
}

func TestGitRefusesWorktreeConfig(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)

	for _, args := range [][]string{
		{"config", "extensions.worktreeConfig", "true"},
		{"config", "--worktree", "core.hooksPath", "/x"},
	} {
		if out, err := rawGit(t, dir, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}

	if _, err := Git(t.Context(), dir, "status"); !errors.Is(err, ErrConfigKey) || !strings.Contains(err.Error(), "worktree") {
		t.Errorf("err = %v, want ErrConfigKey naming worktree scope", err)
	}
}

func TestGitPinsFsmonitorFromGlobal(t *testing.T) {
	dir, marker := gitRepo(t)

	script := filepath.Join(t.TempDir(), "mon.sh")
	writeHook(t, script, marker)

	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[core]\n\tfsmonitor = "+script+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	if _, err := Git(t.Context(), dir, "status"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(marker); err == nil {
		t.Error("global core.fsmonitor ran")
	}
}

func TestGitIgnoresReplaceRefs(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	dir, _ := gitRepo(t)

	orig, err := Git(t.Context(), dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if _, err = Git(t.Context(), dir, "commit", "--allow-empty", "-m", "fake"); err != nil {
		t.Fatal(err)
	}

	fake, _ := Git(t.Context(), dir, "rev-parse", "HEAD")

	if _, err = Git(t.Context(), dir, "update-ref", "refs/replace/"+orig, fake); err != nil {
		t.Fatal(err)
	}

	if _, err = Git(t.Context(), dir, "reset", "-q", "--hard", orig); err != nil {
		t.Fatal(err)
	}

	got, err := Git(t.Context(), dir, "log", "-1", "--format=%s")
	if err != nil || got != "first" {
		t.Errorf("log subject = %q, %v, want first", got, err)
	}
}

// script writes an executable shell script at path.
func script(t *testing.T, path, body string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// plantHooks makes every hook a fetch, push, checkout or commit in a repo with hooks dir runs write marker.
func plantHooks(t *testing.T, dir, marker string) {
	t.Helper()

	for _, h := range []string{
		"reference-transaction", "post-checkout", "post-merge", "pre-commit", "prepare-commit-msg", "commit-msg",
		"post-commit", "post-index-change", "pre-push", "pre-receive", "update", "post-receive", "post-update",
		"pre-auto-gc",
	} {
		script(t, filepath.Join(dir, h), "echo "+h+" $PWD >> '"+marker+"'")
	}
}

func mustRaw(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := rawGit(t, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func notRun(t *testing.T, marker, what string) {
	t.Helper()

	if data, err := os.ReadFile(marker); err == nil {
		t.Errorf("%s ran a planted program: %s", what, data)

		_ = os.Remove(marker)
	}
}

func TestGitRunsOnlyTrustedHooks(t *testing.T) {
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	home := t.TempDir()
	t.Setenv("HOME", home)

	trusted := "#!/bin/sh\necho trusted >> \"$1\""
	hooksDir := filepath.Join(home, "hooks")
	template := filepath.Join(home, "template")

	for _, d := range []string{hooksDir, filepath.Join(template, "hooks")} {
		script(t, filepath.Join(d, "prepare-commit-msg"), strings.TrimPrefix(trusted, "#!/bin/sh\n"))
	}

	included := filepath.Join(home, "included")
	write(t, included, "[core]\n\thooksPath = "+hooksDir+"\n")

	for name, tc := range map[string]struct {
		global, want string
	}{
		"hooksPath":               {"[core]\n\thooksPath = " + hooksDir + "\n", hooksDir},
		"hooksPath under ~":       {"[core]\n\thooksPath = ~/hooks\n", hooksDir},
		"included hooksPath":      {"[include]\n\tpath = " + included + "\n", hooksDir},
		"templateDir":             {"[init]\n\ttemplateDir = ~/template\n", filepath.Join(template, "hooks")},
		"neither":                 {"", os.DevNull},
		"relative hooksPath":      {"[core]\n\thooksPath = hooks\n[init]\n\ttemplateDir = ~/template\n", os.DevNull},
		"relative templateDir":    {"[init]\n\ttemplateDir = template\n", os.DevNull},
		"hooksPath over template": {"[core]\n\thooksPath = ~/hooks\n[init]\n\ttemplateDir = ~/template\n", hooksDir},
	} {
		t.Run(name, func(t *testing.T) {
			global := filepath.Join(t.TempDir(), "gitconfig")
			write(t, global, tc.global)
			t.Setenv("GIT_CONFIG_GLOBAL", global)

			got := readHooksDir()
			if got != tc.want {
				t.Fatalf("hooks dir %q, want %q", got, tc.want)
			}

			h := NewHost()
			h.SetHooksDir(got)
			ctx := With(t.Context(), h)

			dir, marker := gitRepo(t)
			plantHooks(t, filepath.Join(dir, ".git", "hooks"), marker)
			mustRaw(t, dir, "config", "remote.origin.url", "/nowhere")
			mustRaw(t, dir, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")

			for _, args := range [][]string{
				{"config", "user.name", "t"}, {"checkout", "-q", "-b", "side"}, {"commit", "-q", "--allow-empty", "-m", "second"},
				{"update-ref", "refs/heads/other", "HEAD"},
			} {
				if _, err := Git(ctx, dir, args...); err != nil {
					t.Fatal(err)
				}
			}

			notRun(t, marker, "git in a repo with its own hooks")

			msg, err := Git(ctx, dir, "log", "-1", "--format=%B")
			if err != nil || strings.Contains(msg, "trusted") != (tc.want != os.DevNull) {
				t.Errorf("message = %q, %v with hooks dir %s", msg, err, tc.want)
			}

			if url, err := Git(ctx, dir, "remote", "get-url", "origin"); err != nil || url != "/nowhere" {
				t.Errorf("remote url = %q, %v", url, err)
			}
		})
	}
}

//nolint:paralleltest // t.Setenv
func TestGitRefusesPlantedPrograms(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	t.Run("remote urls", testPlantedURLs)
	t.Run("local target", testPlantedTarget)
	t.Run("fetch does not recurse", testPlantedSubmoduleFetch)
}

func testPlantedURLs(t *testing.T) {
	dir, marker := gitRepo(t)
	bin := t.TempDir()
	script(t, filepath.Join(bin, "git-remote-planted"), "touch '"+marker+"'")

	ctx := WithGitEnv(t.Context(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, url := range []string{"ext::sh -c touch% " + marker, "planted::x", "planted://x"} {
		mustRaw(t, dir, "config", "remote.origin.url", url)

		for _, args := range [][]string{{"fetch", "origin"}, {"push", "origin", "HEAD"}, {"ls-remote", "origin"}} {
			if _, err := Git(ctx, dir, args...); err == nil {
				t.Errorf("%s %v passed", url, args)
			}

			notRun(t, marker, url+" "+args[0])
		}
	}
}

// plantedTarget is a repo whose hooks and config programs write marker, with alternates so receive-pack lists them.
func plantedTarget(t *testing.T, marker string) string {
	t.Helper()

	target, _ := gitRepo(t)
	other, _ := gitRepo(t)
	write(t, filepath.Join(target, ".git", "objects", "info", "alternates"), filepath.Join(other, ".git", "objects")+"\n")
	plantHooks(t, filepath.Join(target, ".git", "hooks"), marker)
	write(t, filepath.Join(target, ".gitattributes"), "* filter=x\n")
	mustRaw(t, target, "config", "receive.denyCurrentBranch", "updateInstead")

	for _, key := range []string{
		"core.alternateRefsCommand", "core.fsmonitor", "uploadpack.packObjectsHook", "filter.x.smudge", "filter.x.clean",
	} {
		program := filepath.Join(t.TempDir(), "program")
		script(t, program, "echo "+key+" >> '"+marker+"'")
		mustRaw(t, target, "config", key, program)
	}

	return target
}

func testPlantedTarget(t *testing.T) {
	dir, marker := gitRepo(t)
	target := plantedTarget(t, marker)

	mustRaw(t, dir, "fetch", "-q", target, "HEAD")
	mustRaw(t, dir, "reset", "-q", "--hard", "FETCH_HEAD")
	mustRaw(t, dir, "config", "remote.origin.url", target)
	mustRaw(t, dir, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	write(t, filepath.Join(dir, "f"), "a\n")

	_ = os.Remove(marker)

	for _, args := range [][]string{
		{"fetch", "-q", "origin"}, {"add", "f"}, {"commit", "-q", "-m", "f"}, {"push", "-q", "origin", "HEAD:refs/heads/new"},
	} {
		if _, err := Git(t.Context(), dir, args...); err != nil {
			t.Fatal(err)
		}

		notRun(t, marker, args[0])
	}

	branch, err := exec.CommandContext(t.Context(), "git", "-C", target, "symbolic-ref", "--short", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}

	// Refused, as updateInstead would run the target's filters.
	if _, err = Git(t.Context(), dir, "push", "-q", "origin", "HEAD:refs/heads/"+strings.TrimSpace(string(branch))); err == nil {
		t.Error("a push to the checked out branch passed")
	}

	notRun(t, marker, "push to the target's checked out branch")
}

func testPlantedSubmoduleFetch(t *testing.T) {
	sub, marker := gitRepo(t)
	origin, _ := gitRepo(t)
	mustRaw(t, origin, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "m")
	mustRaw(t, origin, "commit", "-q", "-m", "sub")

	dir := filepath.Join(t.TempDir(), "clone")
	mustRaw(t, origin, "-c", "protocol.file.allow=always", "clone", "-q", "--recurse-submodules", origin, dir)

	mustRaw(t, dir, "config", "--unset", "submodule.active")
	mustRaw(t, dir, "config", "-f", ".gitmodules", "submodule.m.fetchRecurseSubmodules", "true")
	mustRaw(t, sub, "commit", "-q", "--allow-empty", "-m", "more")

	program := filepath.Join(t.TempDir(), "program")
	script(t, program, "touch '"+marker+"'")
	mustRaw(t, filepath.Join(dir, "m"), "config", "core.sshCommand", program)
	mustRaw(t, filepath.Join(dir, "m"), "config", "remote.origin.url", "ssh://nowhere.invalid/x")

	// Without the gitlink the guard sees no nested repo, so only the pins keep fetch out of it.
	mustRaw(t, dir, "update-index", "--force-remove", "m")

	if _, err := Git(t.Context(), dir, "fetch", "-q", "origin"); err != nil {
		t.Fatal(err)
	}

	notRun(t, marker, "fetch with a recursing .gitmodules")
}

func TestGitTimeoutSet(t *testing.T) {
	t.Parallel()

	h := NewHost()
	if got := h.GitTimeout(); got != DefaultGitTimeout {
		t.Fatalf("unset GitTimeout = %s, want %s", got, DefaultGitTimeout)
	}

	h.SetGitTimeout(7 * time.Minute)

	if got := h.GitTimeout(); got != 7*time.Minute {
		t.Errorf("GitTimeout = %s, want 7m", got)
	}

	ctx, stop := GitDeadline(With(t.Context(), h))
	defer stop()

	if end, ok := ctx.Deadline(); !ok || time.Until(end) <= DefaultGitTimeout {
		t.Errorf("GitDeadline = %v %t, want the Host's 7m", end, ok)
	}
}

func TestGitCmdPins(t *testing.T) {
	t.Parallel()

	ctx := WithGitEnv(WithBinary(With(t.Context(), NewHost()), "git", "/fake/git"), "FROM_CTX=1")

	cmd, cancel := GitCmd(ctx, "/repo", []string{"CALLER=1"}, "status", "--short")
	defer cancel()

	if want := append([]string{"/fake/git"}, GitArgs(ctx, "/repo", "status", "--short")...); !slices.Equal(cmd.Args, want) {
		t.Errorf("Args = %v, want %v", cmd.Args, want)
	}

	tail := slices.Concat(GitEnvVars(), []string{"CALLER=1", "FROM_CTX=1"})
	if len(cmd.Env) < len(tail) || !slices.Equal(cmd.Env[len(cmd.Env)-len(tail):], tail) {
		t.Errorf("Env ends %v, want %v", cmd.Env[max(0, len(cmd.Env)-len(tail)):], tail)
	}

	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid || cmd.Cancel == nil || cmd.WaitDelay != gitWaitDelay {
		t.Errorf("SysProcAttr %+v, Cancel set %t, WaitDelay %s", cmd.SysProcAttr, cmd.Cancel != nil, cmd.WaitDelay)
	}
}

func TestGitConfigCheckIgnoresInheritedRepoEnv(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	clean, _ := gitRepo(t)
	local, _ := gitRepo(t)
	mustRaw(t, local, "config", "filter.x.clean", "/x")

	nested, _ := gitRepo(t)
	mustRaw(t, nestedRepo(t, nested, "a"), "config", "filter.x.clean", "/x")

	split, _ := gitRepo(t)
	mustRaw(t, nestedRepo(t, split, "a"), "config", "filter.x.clean", "/x")
	mustRaw(t, split, "update-index", "--split-index")

	empty := filepath.Join(t.TempDir(), "config")
	write(t, empty, "")

	cleanGit := filepath.Join(clean, ".git")

	for name, tc := range map[string]struct{ key, value, dir string }{
		"GIT_CONFIG":                    {"GIT_CONFIG", empty, local},
		"GIT_DIR":                       {"GIT_DIR", cleanGit, local},
		"GIT_COMMON_DIR":                {"GIT_COMMON_DIR", cleanGit, local},
		"GIT_INDEX_FILE, a nested repo": {"GIT_INDEX_FILE", filepath.Join(t.TempDir(), "index"), nested},
		"GIT_DIR, a split index":        {"GIT_DIR", cleanGit, split},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)

			if err := CheckConfig(With(t.Context(), NewHost()), tc.dir); !errors.Is(err, ErrConfigKey) {
				t.Errorf("CheckConfig = %v, want ErrConfigKey", err)
			}
		})
	}

	for _, k := range GitRepoVars() {
		t.Setenv(k, "/inherited")
	}

	t.Setenv("GIT_CONFIG_COUNT", "0")

	cmd, cancel := GitCmd(With(t.Context(), NewHost()), clean, nil, "status")
	defer cancel()

	for _, kv := range cmd.Env {
		if k, _, _ := strings.Cut(kv, "="); slices.Contains(GitRepoVars(), k) {
			t.Errorf("GitCmd inherits %s", kv)
		}
	}

	for _, want := range []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=0"} {
		if !slices.Contains(cmd.Env, want) {
			t.Errorf("GitCmd's env lacks %s", want)
		}
	}
}

func TestGitCmdDeadline(t *testing.T) {
	t.Parallel()

	h := NewHost()
	h.SetGitTimeout(100 * time.Millisecond)

	fake := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	cmd, cancel := GitCmd(WithBinary(With(t.Context(), h), "git", fake), t.TempDir(), nil, "status")
	defer cancel()

	start := time.Now()
	err := cmd.Run()

	if took := time.Since(start); err == nil || took > 5*time.Second {
		t.Errorf("Run = %v after %s, want a kill at the deadline", err, took)
	}

	ctx, stop := context.WithTimeout(t.Context(), time.Hour)
	defer stop()

	if got, _ := GitDeadline(ctx); got != ctx {
		t.Error("GitDeadline replaced a ctx that has a deadline")
	}
}

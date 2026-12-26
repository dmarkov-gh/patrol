package checks

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/engine"
	"patrol/internal/macsleep"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

const checkWaitDelay = engine.CheckWaitDelay

// execWithTestFiles runs c with a temp dir for the test files it may write and returns what it wrote.
func (r *Checks) execWithTestFiles(ctx context.Context, wt string, c *Cmd, out io.Writer) (exit int,
	took, slept time.Duration, data testData, err error,
) {
	var files testFiles

	if dir, mkErr := os.MkdirTemp("", "patrol-checks-"); mkErr == nil {
		defer os.RemoveAll(dir)

		files = testFiles{
			json: filepath.Join(dir, "test.json"), trace: filepath.Join(dir, "trace.json"), vitest: filepath.Join(dir, "vitest.json"),
			ui: filepath.Join(dir, "ui-steps.json"),
		}
	}

	exit, took, slept, err = r.execCheck(withTestFiles(ctx, files), wt, c, out)

	return exit, took, slept, readTestFiles(files), err
}

// distGate is the ctx key of the channel a dist-rewriting command waits on before it starts.
type distGate struct{}

type turnKey struct{}

// turnCell is when a command first got its place, and the cores and runs of then.
type turnCell struct {
	at         time.Time
	cpus, runs int
}

// execCheck runs c, a dist-rewriting one after its gate closes, unless ctx has ended; took and slept, 0 below
// macsleep.Floor, leave out that wait and the one for a place.
func (r *Checks) execCheck(ctx context.Context, wt string, c *Cmd, out io.Writer) (exit int,
	took, slept time.Duration, err error,
) {
	if gate, ok := ctx.Value(distGate{}).(<-chan struct{}); ok && rewritesDist(c) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}

	var run func() (int, error)

	if ctx.Err() == nil {
		run, err = r.ready(ctx, wt, c.Argv, c.String(), out)
	}

	start := time.Now()

	if run != nil {
		if turn, ok := ctx.Value(turnKey{}).(*turnCell); ok && turn.at.IsZero() {
			turn.at, turn.cpus, turn.runs = start, r.checkCPUs(ctx, c.Argv), int(r.checking.Load())
		}

		exit, err = run()
	}

	if slept = r.Slept(start); slept < macsleep.Floor {
		slept = 0
	}

	return exit, time.Since(start), slept, err
}

// checkVerdict is how a command that did not pass ended, its report and the log's line on it.
func checkVerdict(ctx context.Context, c *Cmd, exit int, err error, timeout time.Duration) (res, report, why string) {
	idle, silent := errors.AsType[*idleError](err)
	signalled, foreign := errors.AsType[*signalledError](err)

	switch {
	case ctx.Err() != nil:
		return tracker.ResBlocked, fmt.Sprintf("timed out after %s: %s", timeout, c), "timed out after " + timeout.String()
	case silent:
		return tracker.ResBlocked, fmt.Sprintf("no output for %s: %s", idle.limit, c),
			fmt.Sprintf("no output for %s\n%s", idle.limit, idle.notes("\n"))
	case foreign:
		return tracker.ResBlocked, fmt.Sprintf("%s%s: %s", signalledWhy, c, signalled.line), signalled.line
	case err != nil:
		return tracker.ResBlocked, fmt.Sprintf("could not run %s: %v", c, err), err.Error()
	}

	return tracker.ResFailed, "failed: " + c.String(), fmt.Sprintf("exit %d", exit)
}

// ready brings docker up when argv's tests need it and takes a place for the command what; run, to be called once, runs
// argv and frees the place.
func (r *Checks) ready(ctx context.Context, wt string, argv []string, what string, out io.Writer) (
	run func() (int, error), err error,
) {
	release, err := r.placeFor(ctx, wt, argv, what)
	if err != nil {
		return nil, err
	}

	return func() (int, error) {
		defer release()

		return r.Exec(ctx, wt, argv, out)
	}, nil
}

// placeFor brings docker up when argv's tests need it, then takes a place for the command what.
func (r *Checks) placeFor(ctx context.Context, wt string, argv []string, what string) (release func(), err error) {
	if err := r.dockerFor(ctx, wt, argv); err != nil {
		return nil, err
	}

	return r.place(ctx, what)
}

// checkExec runs argv in the worktree outside any session once ready, and returns its exit status; err is a command that
// did not run to an exit, or a *signalledError beside the exit status.
func (r *Checks) checkExec(ctx context.Context, wt string, argv []string, out io.Writer) (exit int, err error) {
	run, err := r.ready(ctx, wt, argv, Cmd{Argv: argv}.String(), out)
	if err != nil {
		return 0, err
	}

	return run()
}

// RunArgv is Exec outside tests.
func (r *Checks) RunArgv(ctx context.Context, wt string, argv []string, out io.Writer) (exit int, err error) {
	run, caches, gitEnv, err := checkPrep(ctx, wt, argv)
	if err != nil {
		return 0, err
	}

	cctx, done, err := r.e.EnterCheck(ctx)
	if err != nil {
		engine.MarkCut(ctx)

		return 0, fmt.Errorf("run %s: %w", argv[0], err)
	}
	defer done()

	ictx, cancel := context.WithCancelCause(cctx)
	defer cancel(nil)

	full := checkArgv(run)
	cmd := exec.CommandContext(ictx, full[0], full[1:]...)
	cmd.Dir = wt
	scan := &signalScan{out: out}
	watch := &idleWatch{out: scan, limit: r.idle, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = watch, watch

	env := checkEnv(os.Environ(), testFilesOf(ctx), r.checkCPUs(ctx, argv), r.slackCPUs(), caches)
	cmd.Env = append(proc.WithMemory(env, r.e.Levels().MemoryLimit()), gitEnv...)
	proc.OwnSession(cmd)
	cmd.WaitDelay = checkWaitDelay

	if err = cmd.Start(); err == nil {
		defer proc.From(ctx).Mark(cmd.Process.Pid, engine.MarkOf(ctx, tracker.StepChecks))()
		defer watchMemory(ctx, cmd.Process.Pid)()

		exited := make(chan struct{})

		watch.arm(func() { cancel(silentGroup(ictx, r.idle, cmd.Process.Pid, watch, exited)) })

		err = cmd.Wait()

		close(exited)
		watch.stop()

		if idle, ok := errors.AsType[*idleError](context.Cause(ictx)); ok {
			idle.output = watch.captured()
		}
	}
	// Whatever the leader left runs in a group no stop reaches, and Wait never calls Cancel once the leader has exited.
	if cmd.Process != nil {
		_ = cmd.Cancel()
	}

	exit, err = checkExit(ictx, argv[0], err)
	if err != nil || exit == 0 || ictx.Err() != nil {
		return exit, err
	}

	return exit, foreignSignal(cmd.ProcessState, scan)
}

// checkPrep is argv as pinnedGit runs it, the checks caches and temp variables, and pinnedGit's env.
func checkPrep(ctx context.Context, wt string, argv []string) (run, caches, gitEnv []string, err error) {
	run, gitEnv, err = pinnedGit(ctx, wt, argv)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("run %s: %w", argv[0], err)
	}

	caches, err = proc.HostCacheVars(proc.ChecksCaches)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("run %s: %w", argv[0], err)
	}

	return run, append(caches, proc.TempVars(proc.ChecksVolume)...), gitEnv, nil
}

// pinnedGit finds argv's program and puts a git argv under proc's pins for wt, a leading `-C wt` replaced, with the env
// they add; any other argv stays as it is.
func pinnedGit(ctx context.Context, wt string, argv []string) (run, env []string, err error) {
	if _, err = exec.LookPath(argv[0]); err != nil {
		return nil, nil, fmt.Errorf("find program: %w", err)
	}

	if argv[0] != gitBin {
		return argv, nil, nil
	}

	// An earlier command of the run may have changed what the issue flow checked before the run.
	if err := proc.CheckConfig(ctx, wt); err != nil {
		return nil, nil, err
	}

	args := argv[1:]
	if len(args) > 1 && args[0] == "-C" && args[1] == wt {
		args = args[2:]
	}

	return append([]string{gitBin}, proc.GitArgs(ctx, wt, args...)...), proc.GitEnvVars(), nil
}

// foreignSignal is the *signalledError of a failed command that p or its output shows ended by a signal, else nil.
func foreignSignal(p *os.ProcessState, scan *signalScan) error {
	if line := cmp.Or(diedBySignal(p), scan.found()); line != "" {
		return &signalledError{line: line}
	}

	return nil
}

// signalledWhy starts the report of a run ended by a signal patrol did not send.
const signalledWhy = "ended by a signal patrol did not send: "

// signalledError is a command that failed because a signal patrol did not send ended it or a process under it; line
// shows which.
type signalledError struct{ line string }

func (e *signalledError) Error() string { return "ended by a signal: " + e.line }

// diedBySignal is how a command's own process died by a signal that stops it from outside, else "".
func diedBySignal(p *os.ProcessState) string {
	ws, ok := p.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() ||
		!slices.Contains([]syscall.Signal{syscall.SIGTERM, syscall.SIGKILL, syscall.SIGINT, syscall.SIGHUP}, ws.Signal()) {
		return ""
	}

	return p.String()
}

var (
	// makeSignalled is make's line on a recipe a signal ended, or whose shell exited as one.
	makeSignalled = regexp.MustCompile(
		`^make(\[\d+\])?: \*\*\* \[[^\]]+\] (Terminated: 15|Killed: 9|Interrupt: 2|Hangup: 1|Error (129|130|137|143))$`)
	// gotestsum exits 127, naming no signal, when its go test dies by one.
	makeAppTest127 = regexp.MustCompile(`^make(\[\d+\])?: \*{3} \[([^\]]*[ :])?app-test\] Error 127$`)
	// go tool prints this and exits 1 when its tool dies by a signal.
	goToolSignalled = regexp.MustCompile(`^go tool \S+: signal: (terminated|killed|interrupt|hangup)$`)
	uiSignalled     = regexp.MustCompile(`^FAIL \S+ \([\d.]+s, exit (null|129|130|137|143)\)$`)
	goSignalled     = regexp.MustCompile(`^signal: (terminated|killed|interrupt|hangup)$`)
)

const (
	// goTestKilled starts go test's line on a test binary it killed itself.
	goTestKilled = "*** Test killed"
	// gotestsumDone starts gotestsum's summary line.
	gotestsumDone = "DONE "
	// scanLineBytes bounds a line signalScan reads; no marker is longer.
	scanLineBytes = 4 << 10
)

// signalScan passes writes to out and keeps the first line showing a signal patrol did not send.
type signalScan struct {
	out  io.Writer
	buf  []byte
	long bool // the current line passed scanLineBytes

	line, goLine     string
	done, testKilled bool
}

func (s *signalScan) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0; {
		part, after, ended := bytes.Cut(rest, []byte("\n"))
		rest = after

		if s.long = s.long || len(s.buf)+len(part) > scanLineBytes; !s.long {
			s.buf = append(s.buf, part...)
		}

		if ended {
			s.endLine()
		}
	}

	return s.out.Write(p) //nolint:wrapcheck // the writer under the scan
}

func (s *signalScan) endLine() {
	if !s.long {
		s.read(strings.TrimSuffix(string(s.buf), "\r"))
	}

	s.buf, s.long = s.buf[:0], false
}

func (s *signalScan) read(l string) {
	switch {
	case strings.HasPrefix(l, gotestsumDone):
		s.done = true
	case strings.HasPrefix(l, goTestKilled):
		s.testKilled = true
	case goSignalled.MatchString(l):
		s.goLine = cmp.Or(s.goLine, l)
	case makeSignalled.MatchString(l), goToolSignalled.MatchString(l), uiSignalled.MatchString(l),
		s.done && makeAppTest127.MatchString(l):
		s.line = cmp.Or(s.line, l)
	}
}

// found reads a last line with no newline and returns the line kept, "" for none; go test's own kill voids its signal line.
func (s *signalScan) found() string {
	s.endLine()

	if s.testKilled {
		return s.line
	}

	return cmp.Or(s.goLine, s.line)
}

// idleWatch passes writes to out and calls its idle func, once at most, after limit without one; a zero limit never does.
type idleWatch struct {
	out   io.Writer
	limit time.Duration
	done  chan struct{} // closed when the idle func returns

	mu      sync.Mutex
	timer   *time.Timer
	capture *bytes.Buffer // every write since startCapture, uncapped
}

func (w *idleWatch) Write(p []byte) (int, error) {
	w.mu.Lock()
	// A timer that already fired is not set again.
	if w.timer != nil && w.timer.Stop() {
		w.timer.Reset(w.limit)
	}

	if w.capture != nil {
		w.capture.Write(p)
	}
	w.mu.Unlock()

	return w.out.Write(p) //nolint:wrapcheck // the writer under watch
}

func (w *idleWatch) startCapture() {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.capture = &bytes.Buffer{}
}

func (w *idleWatch) captured() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.capture == nil {
		return nil
	}

	return bytes.Clone(w.capture.Bytes())
}

func (w *idleWatch) arm(idle func()) {
	if w.limit <= 0 {
		return
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	w.timer = time.AfterFunc(w.limit, func() {
		defer close(w.done)

		idle()
	})
}

// stop ends the watch and waits for a running idle func.
func (w *idleWatch) stop() {
	w.mu.Lock()
	t := w.timer
	w.timer = nil
	w.mu.Unlock()

	if t != nil && !t.Stop() {
		<-w.done
	}
}

// checkExit reads what the command run under cctx returned; one whose test binaries were signalled never passes.
func checkExit(cctx context.Context, name string, err error) (int, error) {
	idle, silent := errors.AsType[*idleError](context.Cause(cctx))
	if silent && len(idle.signalled) > 0 {
		return 0, fmt.Errorf("run %s: %w", name, idle)
	}

	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return 0, nil
	}

	if ee, ok := errors.AsType[*exec.ExitError](err); ok && cctx.Err() == nil {
		return ee.ExitCode(), nil
	}

	if errors.Is(context.Cause(cctx), engine.ErrStopping) {
		engine.MarkCut(cctx)
	}

	if silent {
		return 0, fmt.Errorf("run %s: %w", name, idle)
	}

	return 0, fmt.Errorf("run %s: %w", name, err)
}

// checkArgv runs argv at utility QoS.
func checkArgv(argv []string) []string { return proc.UtilityArgv(argv) }

// checksEnv marks a command of the checks step.
const checksEnv = "PATROL_CHECKS"

// testSlackEnv is the knob testkit.Bound scales its bounds by.
const testSlackEnv = "PATROL_TEST_SLACK"

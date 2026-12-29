package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	ErrTimeout = errors.New("timed out")
	// ErrOutsideTemp is a test's refusal to start a binary or reach a socket outside os.TempDir().
	ErrOutsideTemp = errors.New("outside the temp dir under test")
)

// GuardTemp refuses a path that does not lie under os.TempDir().
func GuardTemp(path string) error {
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		tmp = os.TempDir()
	}

	rel, err := filepath.Rel(tmp, path)
	if err != nil || rel == parentDir || strings.HasPrefix(rel, parentDir+string(filepath.Separator)) {
		return fmt.Errorf("%w: %s", ErrOutsideTemp, path)
	}

	return nil
}

type (
	failureKey struct{}
	excuseKey  struct{}
)

// Failing marks the calls made with the returned ctx as failure-worthy: a non-zero exit is reported under `exec:name`.
// An unkeyed call's non-zero exit is an answer and is never reported.
func Failing(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, failureKey{}, "exec:"+name)
}

// Excusing has Report skip, for calls made with the returned ctx, the errors excused accepts; they are still returned.
func Excusing(ctx context.Context, excused func(error) bool) context.Context {
	return context.WithValue(ctx, excuseKey{}, excused)
}

// OnFailure sets the function that gets each reported failure; nil, the CLI's default, reports nothing.
func (h *Host) OnFailure(fn func(ctx context.Context, key, text string)) {
	if fn == nil {
		h.reporter.Store(nil)

		return
	}

	h.reporter.Store(&fn)
}

// Report hands err to the reporter when ctx is Failing and its parent did not cancel it; it returns err unchanged.
func Report(ctx context.Context, err error) error {
	if err == nil || errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, ErrStopped) {
		return err
	}

	if excused, ok := ctx.Value(excuseKey{}).(func(error) bool); ok && excused(err) {
		return err
	}

	key, ok := ctx.Value(failureKey{}).(string)
	if !ok {
		return err
	}

	if fn := From(ctx).reporter.Load(); fn != nil {
		(*fn)(context.WithoutCancel(ctx), key, err.Error())
	}

	return err
}

// Output runs a command in its own process group, so a deadline kills curl under a shell script too.
func Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return OutputEnv(ctx, nil, name, args...)
}

// OutputEnv is Output with env in place of the daemon's environment when env is not nil.
func OutputEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	return OutputInput(ctx, env, "", name, args...)
}

// OutputInput is OutputEnv with stdin on the command's standard input.
func OutputInput(ctx context.Context, env []string, stdin, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, Binary(ctx, name), args...) //nolint:gosec,nolintlint // argv, no shell
	cmd.Env = withBinaryPath(ctx, env)

	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}

	return RunOutput(ctx, name+" "+strings.Join(args, " "), cmd)
}

// RunOutput is Output of a cmd made by exec.CommandContext; errors call it label.
func RunOutput(ctx context.Context, label string, cmd *exec.Cmd) ([]byte, error) {
	OwnGroup(cmd)
	cmd.WaitDelay = time.Second

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()

	if ctx.Err() != nil {
		return nil, Report(ctx, fmt.Errorf("%s: %w", label, ErrTimeout))
	}

	if err != nil {
		msg := lastLine(stderr.String())
		if msg == "" {
			return nil, Report(ctx, fmt.Errorf("%s: %w", label, err))
		}

		return nil, Report(ctx, fmt.Errorf("%s: %s (%w)", label, msg, err))
	}

	return out, nil
}

// OwnGroup puts cmd, made by exec.CommandContext, in its own group: no terminal signals, and cancel kills all of it.
func OwnGroup(cmd *exec.Cmd) { OwnGroupWithin(cmd, cancelGrace) }

// OwnGroupWithin is OwnGroup with grace between SIGTERM and SIGKILL.
func OwnGroupWithin(cmd *exec.Cmd, grace time.Duration) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cancelGroup(cmd, grace)
}

// OwnSession is OwnGroup in a new session: no controlling terminal, so its stop signals leave the group running.
func OwnSession(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cancelGroup(cmd, cancelGrace)
}

// cancelGrace is how long a cancelled group has to exit on SIGTERM before SIGKILL.
const cancelGrace = 2 * time.Second

// cancelGroup makes cancel send SIGTERM to the group cmd leads, then SIGKILL after grace.
func cancelGroup(cmd *exec.Cmd, grace time.Duration) {
	cmd.Cancel = func() error {
		pgid := cmd.Process.Pid

		err := syscall.Kill(-pgid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}

		time.AfterFunc(grace, func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })

		return err //nolint:wrapcheck // exec wraps what Cancel returns
	}
}

// lastLine is the last non-empty line of s, trimmed.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")

	for _, line := range slices.Backward(lines) {
		if l := strings.TrimSpace(line); l != "" {
			return l
		}
	}

	return ""
}

// Attached runs a command with the daemon's terminal as its output.
func Attached(ctx context.Context, name string, args ...string) error {
	return attached(ctx, nil, name, args...)
}

// AttachedEnv is Attached with env added to the daemon's environment.
func AttachedEnv(ctx context.Context, env []string, name string, args ...string) error {
	return attached(ctx, append(os.Environ(), env...), name, args...)
}

const watchedWaitDelay = 3 * time.Second

// AttachedWatched is AttachedEnv to the two writers at utility QoS, telling started the pid; a held pipe delays it
// watchedWaitDelay at most.
func AttachedWatched(ctx context.Context, stdout, stderr io.Writer, env []string, started func(pid int),
	name string, args ...string,
) error {
	cmd := exec.CommandContext(ctx, Binary(ctx, name), args...)

	cmd.Env = withBinaryPath(ctx, append(os.Environ(), env...))
	cmd.Stdout, cmd.Stderr = stdout, stderr

	return RunWatched(ctx, name, cmd, started)
}

// RunWatched is AttachedWatched of a cmd made by exec.CommandContext with its writers set; errors call it label.
func RunWatched(ctx context.Context, label string, cmd *exec.Cmd, started func(pid int)) error {
	cmd.WaitDelay = watchedWaitDelay
	UtilityCmd(cmd)

	err := cmd.Start()
	if err == nil {
		started(cmd.Process.Pid)

		err = cmd.Wait()
	}

	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return Report(ctx, fmt.Errorf("%s: %w", label, err))
	}

	return nil
}

// GroupWatched runs a command in its own process group to the two writers, telling started the pid; ctx's end kills the
// group, and a held pipe delays the return watchedWaitDelay at most.
func GroupWatched(ctx context.Context, stdout, stderr io.Writer, started func(pid int), name string, args ...string) error {
	cmd := exec.CommandContext(ctx, Binary(ctx, name), args...)
	cmd.Env = withBinaryPath(ctx, nil)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	OwnGroup(cmd)
	cmd.WaitDelay = watchedWaitDelay

	err := cmd.Start()
	if err == nil {
		started(cmd.Process.Pid)

		err = cmd.Wait()
	}

	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return Report(ctx, fmt.Errorf("%s: %w", name, err))
	}

	return nil
}

// CommandLines is `pid command` of each live process of pids.
func CommandLines(ctx context.Context, pids []int) ([]string, error) {
	if len(pids) == 0 {
		return nil, nil
	}

	list := make([]string, len(pids))
	for i, p := range pids {
		list[i] = strconv.Itoa(p)
	}

	out, err := Output(ctx, "ps", "-ww", "-o", "pid=,command=", "-p", strings.Join(list, ","))
	if err != nil {
		return nil, err
	}

	return strings.Split(strings.TrimSpace(string(out)), "\n"), nil
}

// GroupProc is a process of a group with ps's STAT.
type GroupProc struct {
	PID     int
	Stat    string
	Command string
}

// GroupCommands is each live process of the process group pgid.
func GroupCommands(ctx context.Context, pgid int) ([]GroupProc, error) {
	out, err := Output(ctx, "ps", "-axww", "-o", "pid=,pgid=,stat=,command=")
	if err != nil {
		return nil, err
	}

	var list []GroupProc

	for l := range strings.Lines(string(out)) {
		f := strings.Fields(l)
		if len(f) < 4 || f[1] != strconv.Itoa(pgid) || strings.HasPrefix(f[2], "Z") {
			continue
		}

		if pid, err := strconv.Atoi(f[0]); err == nil {
			list = append(list, GroupProc{PID: pid, Stat: f[2], Command: strings.Join(f[3:], " ")})
		}
	}

	return list, nil
}

const goTailLines = 30

// TestTags is the flag every Go test run of patrol passes, else the tests under the preview tag silently drop out.
const TestTags = "-tags=preview"

// Go runs go attached, deaf to a go.work a worker could plant above app/; its error ends with the output's last lines.
func Go(ctx context.Context, args ...string) error { return GoWork(ctx, "off", args...) }

// GoWork is Go with GOWORK=work: "off" or the go.work file localgen wrote.
func GoWork(ctx context.Context, work string, args ...string) error {
	var out lockedBuffer

	caches, err := HostCacheVars(BuildCaches)
	if err != nil {
		return Report(ctx, fmt.Errorf("go: %w", err))
	}

	err = RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, Binary(ctx, "go"), args...)

		cmd.Env = append(append(os.Environ(), "GOWORK="+work, "GOFLAGS=-trimpath"), caches...)
		cmd.Stdout, cmd.Stderr = io.MultiWriter(os.Stdout, &out), io.MultiWriter(os.Stderr, &out)
		// A killed go leaves `go run`'s child holding the pipes.
		cmd.WaitDelay = time.Second

		return cmd
	})
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}

	lines := strings.Split(strings.TrimRight(out.buf.String(), "\n"), "\n")
	tail := strings.Join(lines[max(len(lines)-goTailLines, 0):], "\n")

	return Report(ctx, fmt.Errorf("go: %w: build failed:\n%s", err, tail))
}

// lockedBuffer takes the writes of a command's two output pipes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p) //nolint:wrapcheck // a bytes.Buffer
}

func attached(ctx context.Context, env []string, name string, args ...string) error {
	return attachedTo(ctx, os.Stdout, os.Stderr, env, name, args...)
}

func attachedTo(ctx context.Context, stdout, stderr io.Writer, env []string, name string, args ...string) error {
	err := RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, Binary(ctx, name), args...)
		cmd.Env = withBinaryPath(ctx, env)
		cmd.Stdout, cmd.Stderr = stdout, stderr

		return cmd
	})
	if err != nil {
		return Report(ctx, fmt.Errorf("%s: %w", name, err))
	}

	return nil
}

// IsClaude: pid is a live claude process; a non-zero start (StartTime at launch) must match the process's.
func IsClaude(pid int, start int64) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}

	path, err := ExePath(pid)
	if err != nil || !strings.Contains(path, "claude") {
		return false
	}

	if start == 0 {
		return true
	}

	got, err := StartTime(pid)

	return err == nil && got == start
}

// treeUnder is every pid below root in the pid -> parent map, root excluded, parents before their children.
func treeUnder(root int, parents map[int]int) []int {
	children := map[int][]int{}

	for p, pp := range parents {
		if p != pp {
			children[pp] = append(children[pp], p)
		}
	}

	var out []int

	seen := map[int]bool{root: true}
	queue := []int{root}

	for len(queue) > 0 {
		kids := children[queue[0]]
		queue = queue[1:]

		slices.Sort(kids)

		for _, k := range kids {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
				queue = append(queue, k)
			}
		}
	}

	return out
}

// Environ is the process environment without the keys in drop.
func Environ(drop ...string) []string {
	var out []string

	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(drop, k) {
			out = append(out, kv)
		}
	}

	return out
}

// WithCPUs is env with PATROL_CPUS set to cpus, and GOMAXPROCS too unless env already has one.
func WithCPUs(env []string, cpus int) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, "PATROL_CPUS=") })
	share := strconv.Itoa(cpus)
	out = append(out, "PATROL_CPUS="+share)

	if !slices.ContainsFunc(out, func(kv string) bool { return strings.HasPrefix(kv, "GOMAXPROCS=") }) {
		out = append(out, "GOMAXPROCS="+share)
	}

	return out
}

// WithMemory is env with PATROL_MEMORY_GIB set to gib; 0 leaves env as it is.
func WithMemory(env []string, gib int) []string {
	if gib <= 0 {
		return env
	}

	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, "PATROL_MEMORY_GIB=") })

	return append(out, "PATROL_MEMORY_GIB="+strconv.Itoa(gib))
}

// WithGoFlag is env with flag in GOFLAGS, after any inherited flags and once.
func WithGoFlag(env []string, flag string) []string {
	out := slices.Clone(env)

	i := slices.IndexFunc(out, func(kv string) bool { return strings.HasPrefix(kv, "GOFLAGS=") })
	if i < 0 {
		return append(out, "GOFLAGS="+flag)
	}

	flags := strings.Fields(strings.TrimPrefix(out[i], "GOFLAGS="))
	if !slices.Contains(flags, flag) {
		out[i] = "GOFLAGS=" + strings.Join(append(flags, flag), " ")
	}

	return out
}

// ForegroundTo runs a command in dir on the caller's terminal with env as its environment and its stdout written to
// out; started gets its pid.
func ForegroundTo(ctx context.Context, dir string, env []string, started func(pid int) error, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, Binary(ctx, args[0]), args[1:]...)
	cmd.Dir = dir

	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, out, os.Stderr

	err := cmd.Start()
	if err != nil {
		return fmt.Errorf("%s: %w", args[0], err)
	}

	err = started(cmd.Process.Pid)

	return errors.Join(err, cmd.Wait())
}

// RunTo runs a command in dir without a shell, its stdout and stderr written to out; a start failure or a non-zero
// exit is the error.
func RunTo(ctx context.Context, dir string, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, Binary(ctx, args[0]), args[1:]...) //nolint:gosec,nolintlint // argv, no shell
	cmd.Dir = dir
	cmd.Env = withBinaryPath(ctx, nil)
	cmd.Stdout, cmd.Stderr = out, out
	OwnGroup(cmd)
	cmd.WaitDelay = time.Second

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", args[0], err)
	}

	return nil
}

// Detached starts a command in its own process group, with stdin ("" for none) and output to log; wait reaps it.
func Detached(dir string, env []string, log, stdin string, args ...string) (pid int, wait func() error, err error) {
	f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, nil, fmt.Errorf("open %s: %w", log, err)
	}

	cmd := exec.Command(args[0], args[1:]...) //nolint:noctx // the command line is ours; it outlives its caller
	cmd.Dir = dir

	cmd.Env = env
	cmd.Stdout, cmd.Stderr = f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if stdin != "" {
		in, inErr := inputFile(stdin)
		if inErr != nil {
			_ = f.Close()

			return 0, nil, inErr
		}

		defer func() { _ = in.Close() }()

		cmd.Stdin = in
	}

	if err = cmd.Start(); err != nil {
		_ = f.Close()

		return 0, nil, fmt.Errorf("%s: %w", args[0], err)
	}

	return cmd.Process.Pid, func() error { return errors.Join(cmd.Wait(), f.Close()) }, nil
}

// inputFile is an already removed file holding text, read from its start: a pipe would break when patrol exits.
func inputFile(text string) (*os.File, error) {
	f, err := os.CreateTemp("", "patrol-stdin-*")
	if err != nil {
		return nil, fmt.Errorf("stdin file: %w", err)
	}

	err = os.Remove(f.Name())
	if err == nil {
		_, err = f.WriteString(text)
	}

	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}

	if err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("stdin file: %w", err)
	}

	return f, nil
}

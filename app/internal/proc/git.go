package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultGitTimeout is GitTimeout until SetGitTimeout sets it.
const DefaultGitTimeout = 2 * time.Minute

// SetGitTimeout sets GitTimeout; zero or less restores the default.
func (h *Host) SetGitTimeout(d time.Duration) { h.gitTimeout.Store(int64(d)) }

// GitTimeout caps a git call without a deadline of its own: a fetch over a dead VPN hangs forever otherwise.
func (h *Host) GitTimeout() time.Duration {
	if d := time.Duration(h.gitTimeout.Load()); d > 0 {
		return d
	}

	return DefaultGitTimeout
}

// gitWaitDelay bounds the wait for git's pipes; past it stdout may be cut short, so ErrWaitDelay stays an error.
const gitWaitDelay = 10 * time.Second

// Unsigned turns commit signing off for one git call: only the ship commit earns a signing prompt.
func Unsigned() []string {
	return []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=commit.gpgsign", "GIT_CONFIG_VALUE_0=false"}
}

type utilityKey struct{}

// Utility marks ctx, so the git calls made under it run at utility QoS.
func Utility(ctx context.Context) context.Context { return context.WithValue(ctx, utilityKey{}, true) }

type gitEnvKey struct{}

// WithGitEnv adds env to the git calls made under ctx, after what earlier WithGitEnv calls added.
func WithGitEnv(ctx context.Context, env ...string) context.Context {
	return context.WithValue(ctx, gitEnvKey{}, append(slices.Clone(GitEnvFrom(ctx)), env...))
}

// GitEnvFrom is the env WithGitEnv put in ctx, nil when none.
func GitEnvFrom(ctx context.Context) []string {
	env, _ := ctx.Value(gitEnvKey{}).([]string)

	return env
}

type binariesKey struct{}

// WithBinary makes the calls under ctx that start name run the binary at path; calls for other names stack with it.
func WithBinary(ctx context.Context, name, path string) context.Context {
	m := maps.Clone(binariesFrom(ctx))
	if m == nil {
		m = map[string]string{}
	}

	m[name] = path

	return context.WithValue(ctx, binariesKey{}, m)
}

func binariesFrom(ctx context.Context) map[string]string {
	m, _ := ctx.Value(binariesKey{}).(map[string]string)

	return m
}

// Binary is the path WithBinary set for name under ctx, else name itself, which exec looks up in PATH.
func Binary(ctx context.Context, name string) string {
	if path := binariesFrom(ctx)[name]; path != "" {
		return path
	}

	return name
}

// withBinaryPath puts the dir of each fake that WithBinary named after its command first on PATH in env, so a script
// the child runs finds it too; env nil is the process's own.
func withBinaryPath(ctx context.Context, env []string) []string {
	m := binariesFrom(ctx)
	if len(m) == 0 {
		return env
	}

	if env == nil {
		env = os.Environ()
	}

	var dirs []string

	for name, path := range m {
		if filepath.Base(path) == name && filepath.IsAbs(path) {
			dirs = append(dirs, filepath.Dir(path))
		}
	}

	if len(dirs) == 0 {
		return env
	}

	slices.Sort(dirs)

	return prependPath(env, dirs)
}

// prependPath puts dirs before the last PATH= entry of env, which exec honours, and leaves that one entry in its place.
func prependPath(env, dirs []string) []string {
	last, old := -1, ""

	for i, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			last, old = i, v
		}
	}

	if old == "" {
		old = os.Getenv("PATH")
	}

	entry := "PATH=" + strings.Join(append(dirs, old), string(os.PathListSeparator))
	out := make([]string, 0, len(env)+1)

	for i, kv := range env {
		switch {
		case i == last:
			out = append(out, entry)
		case !strings.HasPrefix(kv, "PATH="):
			out = append(out, kv)
		}
	}

	if last < 0 {
		out = append(out, entry)
	}

	return out
}

func clamp(ctx context.Context, cmd *exec.Cmd) {
	if ctx.Value(utilityKey{}) != nil {
		UtilityCmd(cmd)
	}
}

// Git runs git in dir with prompts off and returns its trimmed stdout; the error carries git's own message.
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	return GitEnv(ctx, dir, nil, args...)
}

// traceRegistry is the live TraceGit hooks; a stop removes only its own.
type traceRegistry struct {
	sync.RWMutex

	fns []*func(dir string, args []string)
}

// TraceGit calls fn for every git process started under h, until stop; merge-base cache hits and rev-parse read from
// files start none. Any number of traces run at once.
func (h *Host) TraceGit(fn func(dir string, args []string)) (stop func()) {
	t := &h.gitTraces

	t.Lock()
	defer t.Unlock()

	t.fns = append(t.fns, &fn)

	return func() {
		t.Lock()
		defer t.Unlock()

		t.fns = slices.DeleteFunc(t.fns, func(f *func(dir string, args []string)) bool { return f == &fn })
	}
}

// GitCountEnv names a file that each git command GitCmd builds, and each config gate and index listing run, appends a
// line to: its dir, its caller and its arguments. Tests set it through `checks profile --git`.
const GitCountEnv = "PATROL_GIT_COUNT"

// GitCountSep separates the fields in a line of the GitCountEnv file.
const GitCountSep = "\x1f"

// GitCountCaller prefixes the caller field in a line of the GitCountEnv file.
const GitCountCaller = "\x1e"

func countGit(dir string, args []string) {
	path := os.Getenv(GitCountEnv)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600) //nolint:gosec // the test hook's own file, absolute and clean
	if err != nil {
		return
	}

	// One process is one line, so a multi-line commit message loses its breaks.
	text := strings.ReplaceAll(strings.Join(args, GitCountSep), "\n", " ")

	_, _ = f.WriteString(dir + GitCountSep + GitCountCaller + gitCaller() + GitCountSep + text + "\n")
	_ = f.Close()
}

// gitCaller is the first function of the program outside package proc on the stack, empty when there is none.
func gitCaller() string {
	pcs := make([]uintptr, callerDepth)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs)])

	for {
		frame, more := frames.Next()

		if name, ok := strings.CutPrefix(frame.Function, modulePrefix); ok && !strings.HasPrefix(name, procPrefix) {
			return strings.TrimPrefix(name, "internal/")
		}

		if !more {
			return ""
		}
	}
}

const (
	callerDepth  = 64
	modulePrefix = "patrol/"
	procPrefix   = "internal/proc."
)

// GitEnv is Git with extra environment on top of the process's own.
func GitEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	if out, ok := revsFromFiles(dir, env, args); ok {
		return out, nil
	}

	// One Host for the whole call: a bare ctx of a test gets a new one per From.
	h := From(ctx)
	ctx = With(ctx, h)

	if out, ok, err := mergeBaseFromFiles(ctx, &h.mergeBases, dir, env, args); ok {
		if cerr := checkBeforeAnswer(ctx, dir); cerr != nil {
			return "", cerr
		}

		return out, err
	}

	return cachedMergeBase(&h.mergeBases, dir, env, args, func() (string, error) {
		out, err := gitEnv(ctx, dir, env, "", args...)

		return strings.TrimSpace(out), err
	})
}

// GitRaw is Git with stdout untrimmed.
func GitRaw(ctx context.Context, dir string, args ...string) (string, error) {
	return GitRawEnv(ctx, dir, nil, args...)
}

// GitRawEnv is GitEnv with stdout untrimmed.
func GitRawEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	return gitEnv(ctx, dir, env, "", args...)
}

// gitEnv runs git with stdin as its input, none when empty.
func gitEnv(ctx context.Context, dir string, env []string, stdin string, args ...string) (string, error) {
	h := From(ctx)
	ctx = With(ctx, h)

	h.gitTraces.RLock()
	fns := slices.Clone(h.gitTraces.fns)
	h.gitTraces.RUnlock()

	for _, fn := range fns {
		(*fn)(dir, args)
	}

	if len(args) == 0 || args[0] != fetchCmd {
		return runGit(ctx, dir, env, stdin, args...)
	}

	return fetchSerial(ctx, dir, fetchRetryPause, func(c context.Context) (string, error) {
		return runGit(c, dir, env, stdin, args...)
	})
}

const (
	fetchCmd        = "fetch"
	fetchRetryPause = time.Second
)

// fetchLock is the mutex of dir's common dir, so a checkout and its worktrees share it; dir itself when git's dirs
// cannot be read.
func fetchLock(ctx context.Context, dir string) *sync.Mutex {
	key := dir
	if _, common, ok := gitDirs(dir); ok {
		key = common
	}

	if resolved, err := filepath.EvalSymlinks(key); err == nil {
		key = resolved
	}

	m, _ := From(ctx).fetchLocks.LoadOrStore(key, &sync.Mutex{})

	return m.(*sync.Mutex) //nolint:forcetypeassert // only *sync.Mutex is stored
}

// lockRace is true when git's message says a ref moved under it.
func lockRace(stderr string) bool { return strings.Contains(stderr, "cannot lock ref") }

// fetchSerial runs one fetch at a time per repo and retries it once after pause when a ref moved under it, reporting
// the failure only when the retry does not pass.
func fetchSerial(ctx context.Context, dir string, pause time.Duration, run func(context.Context) (string, error)) (string, error) {
	mu := fetchLock(ctx, dir)

	mu.Lock()
	defer mu.Unlock()

	out, err := run(context.WithValue(ctx, failureKey{}, nil))
	if err == nil {
		return out, nil
	}

	if !lockRace(err.Error()) {
		return "", Report(ctx, err)
	}

	select {
	case <-ctx.Done():
		return "", Report(ctx, err)
	case <-time.After(pause):
	}

	return run(ctx)
}

// GitDeadline is ctx with a no-op cancel when ctx has a deadline, else ctx capped at GitTimeout.
func GitDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}

	return context.WithTimeout(ctx, From(ctx).GitTimeout())
}

// GitCmd is the one git command builder: pinned config and env, its own group, a bounded pipe wait and a deadline.
// It neither checks config nor calls a TraceGit hook; call the cancel once the cmd ends.
func GitCmd(ctx context.Context, dir string, env []string, args ...string) (*exec.Cmd, context.CancelFunc) {
	countGit(dir, args)

	ctx, cancel := GitDeadline(ctx)

	pinned := GitArgs(ctx, dir, hardened(ctx, dir, args)...)
	cmd := exec.CommandContext(ctx, lookPath(Binary(ctx, "git")), pinned...) //nolint:gosec,nolintlint // our args

	cmd.Env = slices.Concat(GitEnviron(), env, GitEnvFrom(ctx))
	OwnGroup(cmd)
	cmd.WaitDelay = gitWaitDelay

	clamp(ctx, cmd)

	return cmd, cancel
}

func runGit(ctx context.Context, dir string, env []string, stdin string, args ...string) (string, error) {
	ctx, cancel := GitDeadline(With(ctx, From(ctx)))
	defer cancel()

	if err := CheckConfig(ctx, dir); err != nil {
		return "", Report(ctx, err)
	}

	cmd, cancelCmd := GitCmd(ctx, dir, env, args...)
	defer cancelCmd()

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}

	out, err := cmd.Output()

	if ctx.Err() != nil {
		return "", Report(ctx, fmt.Errorf("git %s: %w", args[0], ErrTimeout))
	}

	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}

		text := fmt.Sprintf("git -C %s %s: %s", dir, strings.Join(args, " "), msg)

		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", Report(ctx, &gitError{msg: text, code: exitErr.ExitCode()})
		}

		return "", Report(ctx, errors.New(text))
	}

	return string(out), nil
}

const pushCmd = "push"

// localReceivePack is the receive-pack of a local push target: git drops every -c pin there, so they are named again.
const localReceivePack = "git -c core.fsmonitor=false -c core.hooksPath=" + os.DevNull +
	" -c core.alternateRefsCommand=true -c receive.denyCurrentBranch=refuse receive-pack"

// hardened is args with what config pins cannot say: a fetch or a push to origin, the one remote patrol pushes to.
func hardened(ctx context.Context, dir string, args []string) []string {
	if len(args) == 0 {
		return args
	}

	switch args[0] {
	case fetchCmd:
		// .gitmodules can turn a submodule's recursion back on over the config pin.
		return append([]string{fetchCmd, "--no-recurse-submodules"}, args[1:]...)
	case pushCmd:
		// A failure here is the push's to report.
		urls, err := runGit(context.WithValue(ctx, failureKey{}, nil), dir, nil, "", "remote", "get-url", "--push", "--all", "origin")
		if err == nil && slices.ContainsFunc(strings.Split(strings.TrimSpace(urls), "\n"), localURL) {
			return append([]string{pushCmd, "--receive-pack=" + localReceivePack}, args[1:]...)
		}
	}

	return args
}

// localURL says git reaches url on this machine without ssh: a file URL or a path.
func localURL(url string) bool {
	if scheme, _, found := strings.Cut(url, "://"); found {
		return scheme == "file"
	}

	// A colon ahead of any slash is scp-like ssh or a helper.
	host, _, found := strings.Cut(url, ":")

	return !found || strings.Contains(host, "/")
}

type gitError struct {
	msg  string
	code int
}

func (e *gitError) Error() string { return e.msg }

// ExitCode is the exit status of a failed git call, -1 when err is not one.
func ExitCode(err error) int {
	if ge, ok := errors.AsType[*gitError](err); ok {
		return ge.code
	}

	return -1
}

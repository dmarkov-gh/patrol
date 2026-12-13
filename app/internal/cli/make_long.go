package cli

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"patrol/internal/app"
	"patrol/internal/checkprofile"
	"patrol/internal/devkube"
	"patrol/internal/diskuse"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
	"patrol/internal/vitestcmp"
)

// exitMakeRunning is neither a pass, patrol's own exit 2 nor one make gives.
const exitMakeRunning = 75

const makeLongBeat = 30 * time.Second

const (
	makeLongPoll = 2 * time.Second
)

var (
	errMakeRunning = errors.New("still running")
	errMakeLost    = errors.New("the build process is gone")
	errLongState   = errors.New("no build to run")
)

var longKeyRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// longRun is what a detached run has: its deadline and limit, the halt check, the heartbeat and where its log went.
type longRun struct {
	until  time.Time
	limit  time.Duration
	halt   func() string
	beat   func()
	logged func(path string)
	every  time.Duration // 0: makeLongBeat
}

// withCopy is l whose beat also touches the copy s, so a sweep by mtime leaves it; nil for nil.
func (l *longRun) withCopy(s string) *longRun {
	if l == nil {
		return nil
	}

	c := *l
	c.beat = func() {
		if l.beat != nil {
			l.beat()
		}

		touch(s)
	}

	return &c
}

// stopCause beats, then names a passed limit or a halt reason; nil: the build goes on.
func (l *longRun) stopCause(target string) error {
	if l.beat != nil {
		l.beat()
	}

	if !time.Now().Before(l.until) {
		if target == "" {
			return fmt.Errorf("%w %s", errMakeTimeout, l.limit)
		}

		return fmt.Errorf("%w %s (config tasks.make.long.%s)", errMakeTimeout, l.limit, target)
	}

	if l.halt == nil {
		return nil
	}

	if reason := l.halt(); reason != "" {
		return fmt.Errorf("%w: %s", errMakeHalted, reason)
	}

	return nil
}

func touch(p string) {
	now := time.Now()
	_ = os.Chtimes(p, now, now)
}

// longBuilds joins, starts and waits on the detached builds and measurements (`checks profile`, `checks vitest`,
// `checks lint`) kept under dir; start runs the one of a key.
type longBuilds struct {
	dir        string
	start      func(key string) error
	wait, poll time.Duration
	out        io.Writer // nil: stdout
	list       *longList // nil: a single value
}

// longList is what the builds of one value list share: the call's deadline and the failed ones left to mark read.
type longList struct {
	until  time.Time
	failed []string
}

// settle marks the failed builds read by sess once the list has ended, so a rerun before that does not rebuild them.
func (l *longList) settle(ctx context.Context, lb longBuilds, sess string, err error) error {
	if errors.Is(err, errMakeRunning) || ctx.Err() != nil {
		return err
	}

	for _, dir := range l.failed {
		if uerr := lb.update(dir, func(b *devkube.LongBuild) { markRead(b, sess) }); uerr != nil {
			return errors.Join(err, exitError{uerr, 2})
		}
	}

	return err
}

func markRead(b *devkube.LongBuild, sess string) {
	if !slices.Contains(b.Read, sess) {
		b.Read = append(b.Read, sess)
	}
}

// makeLong runs target of w as a detached build, or joins the one of the same tree, and waits up to tasks.make.long_wait,
// or until list's deadline.
func makeLong(ctx context.Context, a *app.App, who caller, w, target string, vars, filled []string, limit time.Duration,
	list *longList) error {
	key, err := longKey(ctx, w, target, slices.Concat(vars, filled), a.Gate.MakeOutputs[target])
	if err != nil {
		return exitError{err, 2}
	}

	item := who.checks
	if n, ok := tracker.ParseStepSession(who.session); ok {
		item = n.Item
	}

	lb := longBuilds{dir: filepath.Join(a.Paths.Work, "shared", "make"), start: startLongBuild, wait: a.Gate.LongWait(), poll: makeLongPoll,
		list: list}

	return lb.run(ctx, &devkube.LongBuild{Key: key, Worktree: w, Target: target, Vars: vars, Tests: filled,
		StepDir: stepLogDir(a.Paths.Work, who), Item: item, Limit: limit}, who.key())
}

func startLongBuild(key string) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("patrol binary: %w", err)
	}

	cmd := exec.Command(self, "make-long", "--hop", key) //nolint:noctx // our own binary, outlives the caller
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, session.Env+"=") })
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err = cmd.Run(); err != nil {
		return fmt.Errorf("start the build: %w", err)
	}

	return nil
}

func (lb longBuilds) run(ctx context.Context, want *devkube.LongBuild, sess string) error {
	dir := devkube.LongBuildDir(lb.dir, want.Key)

	fresh, err := lb.claim(dir, want, sess)
	if err != nil {
		return exitError{err, 2}
	}

	if fresh {
		if serr := lb.start(want.Key); serr != nil {
			return errors.Join(exitError{serr, 2}, lb.update(dir, func(b *devkube.LongBuild) {
				b.Ended, b.Exit, b.Err = time.Now(), 2, serr.Error()
			}))
		}
	}

	return lb.await(ctx, dir, sess)
}

// claim joins sess to a running build or to a result it may read, else writes a new build of want; fresh says the
// caller must start it.
func (lb longBuilds) claim(dir string, want *devkube.LongBuild, sess string) (fresh bool, err error) {
	unlock, err := devkube.LockLongBuild(dir)
	if err != nil {
		return false, err
	}
	defer unlock()

	now := time.Now()

	b, err := devkube.ReadLongBuild(dir)
	if err != nil {
		return false, err
	}

	if b != nil {
		if reused, rerr := reuse(dir, b, sess, now); reused || rerr != nil {
			return false, rerr
		}
	}

	nb := *want
	nb.Started, nb.Deadline = now, now.Add(want.Limit)
	nb.Joined = map[string]time.Time{sess: now}

	if b != nil && nb.Measure() {
		nb.Waited = devkube.CarriedWait(dir, b, now)
	}

	return true, devkube.WriteLongBuild(dir, &nb)
}

// reuse joins sess to b while it runs, or reports a result sess may read: a make pass, or a make failure or measurement
// result it joined and has not read.
func reuse(dir string, b *devkube.LongBuild, sess string, now time.Time) (bool, error) {
	if b.Ended.IsZero() && !b.Running(now) {
		markLost(dir, b)
	}

	if !b.Ended.IsZero() {
		return b.Exit == 0 && !b.Measure() || unread(b, sess), nil
	}

	if _, ok := b.Joined[sess]; ok {
		return true, nil
	}

	if b.Joined == nil {
		b.Joined = map[string]time.Time{}
	}

	b.Joined[sess] = now

	return true, devkube.WriteLongBuild(dir, b)
}

func unread(b *devkube.LongBuild, sess string) bool {
	_, joined := b.Joined[sess]

	return joined && !slices.Contains(b.Read, sess)
}

func markLost(dir string, b *devkube.LongBuild) {
	b.Ended, b.Exit, b.Err = devkube.Heartbeat(dir), 2, fmt.Sprintf("%s: %v", b.Name(), errMakeLost)
}

func (lb longBuilds) update(dir string, change func(b *devkube.LongBuild)) error {
	unlock, err := devkube.LockLongBuild(dir)
	if err != nil {
		return err
	}
	defer unlock()

	b, err := devkube.ReadLongBuild(dir)
	if err != nil || b == nil {
		return cmpErr(err, errLongState)
	}

	change(b)

	return devkube.WriteLongBuild(dir, b)
}

func cmpErr(err, fallback error) error {
	if err != nil {
		return err
	}

	return fallback
}

// await polls the build until it ends or lb.wait passes, the still-running exit then.
func (lb longBuilds) await(ctx context.Context, dir, sess string) error {
	deadline := time.Now().Add(lb.wait)
	if lb.list != nil {
		deadline = lb.list.until
	}

	for {
		b, err := devkube.ReadLongBuild(dir)
		if err != nil || b == nil {
			return exitError{cmpErr(err, errLongState), 2}
		}

		if !b.Ended.IsZero() || !b.Running(time.Now()) {
			return lb.result(dir, sess)
		}

		if !time.Now().Before(deadline) {
			return stillRunning(b)
		}

		select {
		case <-ctx.Done():
			return exitError{ctx.Err(), 2}
		case <-time.After(min(lb.poll, time.Until(deadline))):
		}
	}
}

// result prints the ended build and returns its exit; a failed one counts as read by sess, in a list only at settle,
// and a measurement with any exit.
func (lb longBuilds) result(dir, sess string) error {
	var b devkube.LongBuild

	err := lb.update(dir, func(cur *devkube.LongBuild) {
		if cur.Ended.IsZero() && !cur.Running(time.Now()) {
			markLost(dir, cur)
		}

		switch {
		case cur.Measure():
			if !cur.Ended.IsZero() {
				markRead(cur, sess)
			}
		case cur.Exit == 0:
		case lb.list != nil:
			lb.list.failed = append(lb.list.failed, dir)
		default:
			markRead(cur, sess)
		}

		b = *cur
	})
	if err != nil {
		return exitError{err, 2}
	}

	if b.Ended.IsZero() {
		return stillRunning(&b)
	}

	fmt.Fprint(cmp.Or[io.Writer](lb.out, os.Stdout), b.Summary)

	if b.Exit == 0 {
		return nil
	}

	return exitError{errors.New(cmp.Or(b.Err, b.Name()+" failed")), b.Exit}
}

func stillRunning(b *devkube.LongBuild) error {
	log := cmp.Or(b.Log, "not created yet")

	if b.Measure() {
		return exitError{fmt.Errorf("%s %w since %s (limit %s); output so far: %s; run the same command again",
			b.Name(), errMakeRunning, b.Started.Format("15:04"), b.Limit, log), exitMakeRunning}
	}

	return exitError{fmt.Errorf("make %s %w since %s (limit %s, config tasks.make.long.%s); log: %s; run the same command again",
		b.Target, errMakeRunning, b.Started.Format("15:04"), b.Limit, b.Target, log), exitMakeRunning}
}

// longKey names the build of target on w's tree as it stands: HEAD, the diff to it and the untracked files, the
// target's tasks.make.outputs left out so a copy-back does not change it, then the target and the sorted vars.
func longKey(ctx context.Context, w, target string, vars, outputs []string) (string, error) {
	h := sha256.New()

	head, err := proc.Git(ctx, w, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", fmt.Errorf("tree of %s: %w", w, err)
	}

	head = strings.TrimSpace(head)

	excludes := []string{gitSep, "."}
	for _, o := range outputs {
		excludes = append(excludes, ":(exclude)"+o)
	}

	diff, err := proc.Git(ctx, w, slices.Concat([]string{gitDiffVerb, "--binary", head}, excludes)...)
	if err != nil {
		return "", fmt.Errorf("tree of %s: %w", w, err)
	}

	untracked, err := proc.Git(ctx, w, slices.Concat([]string{gitLsFiles, gitNUL, gitUntracked, gitNotExcluded}, excludes)...)
	if err != nil {
		return "", fmt.Errorf("tree of %s: %w", w, err)
	}

	files := slices.DeleteFunc(strings.Split(untracked, "\x00"), func(p string) bool { return p == "" })

	var hashes string
	if len(files) > 0 {
		if hashes, err = proc.Git(ctx, w, slices.Concat([]string{"hash-object", gitSep}, files)...); err != nil {
			return "", fmt.Errorf("tree of %s: %w", w, err)
		}
	}

	sorted := slices.Sorted(slices.Values(vars))

	for _, part := range []string{w, head, diff, strings.Join(files, "\x00"), hashes, target, strings.Join(sorted, "\x00")} {
		fmt.Fprintf(h, "%d:%s\x00", len(part), part)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// MakeLongCmd is the hidden `patrol make-long KEY`: the build of makeLong or `checks profile|vitest|lint`; --hop
// starts it once more detached and returns, so it outlives the caller's process tree.
type MakeLongCmd struct {
	Key string `arg:""`
	Hop bool   `name:"hop"`
}

// Run is the build of KEY, its output in the state dir's `out`.
func (c *MakeLongCmd) Run(k *Ctx) error {
	if !longKeyRe.MatchString(c.Key) {
		return exitError{fmt.Errorf("%w: make-long: %q is no build key", errUsage, c.Key), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	makeDir := filepath.Join(a.Paths.Work, "shared", "make")
	dir := devkube.LongBuildDir(makeDir, c.Key)
	out := filepath.Join(dir, "out")

	if c.Hop {
		return hopLongBuild(out, c.Key)
	}

	return runLongBuild(k.Context, dir, func(b *devkube.LongBuild, lr *longRun) error {
		if b.Measure() {
			lr.logged(out)

			if len(b.Vitest) > 0 {
				return vitestJob(k.Context, b, lr, a.Tracker, os.Stdout, vitestcmp.Run)
			}

			if len(b.Lint) > 0 {
				return lintJob(k.Context, b, lr, a.Tracker, os.Stdout, runLaneLint)
			}

			return profileJob(k.Context, b, lr, a.Tracker, os.Stdout, checkprofile.Run)
		}

		return buildLong(k.Context, a, k.caller(), makeDir, b, lr)
	}, func() string {
		data, _ := os.ReadFile(out)

		return string(data)
	})
}

func hopLongBuild(out, key string) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("patrol binary: %w", err)
	}

	f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("build output: %w", err)
	}

	defer f.Close()

	cmd := exec.Command(self, "make-long", key) //nolint:noctx // our own binary, outlives this hop
	cmd.Stdout, cmd.Stderr = f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err = cmd.Start(); err != nil {
		return fmt.Errorf("start the build: %w", err)
	}

	return cmd.Process.Release() //nolint:wrapcheck // nothing to add
}

// runLongBuild records this process as dir's build, runs body and records how it ended with summary's text.
func runLongBuild(ctx context.Context, dir string, body func(b *devkube.LongBuild, lr *longRun) error,
	summary func() string) error {
	lb := longBuilds{}

	var b devkube.LongBuild

	err := lb.update(dir, func(cur *devkube.LongBuild) {
		b = *cur
		if cur.PID != 0 || !cur.Ended.IsZero() {
			return
		}

		cur.PID = os.Getpid()
		cur.PIDStart, _ = proc.StartTime(cur.PID)
		b = *cur
	})
	if err != nil {
		return err
	}

	if b.PID != os.Getpid() {
		return fmt.Errorf("%w: %s already ran", errLongState, dir)
	}

	lr := &longRun{until: b.Deadline, limit: b.Limit, beat: func() { touch(dir) }, logged: func(p string) {
		_ = lb.update(dir, func(cur *devkube.LongBuild) { cur.Log = p })
	}}

	runErr := body(&b, lr)

	if ctx.Err() != nil && runErr == nil {
		runErr = ctx.Err()
	}

	return errors.Join(runErr, lb.update(dir, func(cur *devkube.LongBuild) {
		cur.Ended, cur.Exit, cur.Summary = time.Now(), exitCode(runErr), summary()
		if runErr != nil {
			cur.Err = runErr.Error()
		}
	}))
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}

	if ec, ok := errors.AsType[exitError](err); ok {
		return ec.code
	}

	if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() > 0 {
		return ee.ExitCode()
	}

	return 1
}

// buildLong is makeInCopy of b, halted when its item settles or is stopped or its worktree is gone.
func buildLong(ctx context.Context, a *app.App, who caller, makeDir string, b *devkube.LongBuild, lr *longRun) error {
	release, err := admitBuild(a)
	if err != nil {
		return err
	}
	defer release()

	root, _, sha, followed, applied, err := makeRoot(ctx, a, b.Worktree)
	if err != nil {
		return exitError{err, exitUsage}
	}

	lr.halt = func() string { return longHalt(ctx, a.Tracker, b) }

	return makeInCopy(ctx, who, b.Worktree, root, b.Target, b.Vars, b.Tests, makeDir, a.Patrol.Retention(diskuse.ClassMake),
		a.Gate.MakeOutputs[b.Target], a.Gate.MakeCaches, false, makeBase(ctx, root, sha), makeBase(ctx, root, followed),
		applied, b.StepDir, lr, makeWaitsOf(a), retriesTimeouts(a))
}

type itemGetter interface {
	Get(ctx context.Context, id int64) (tracker.Item, error)
}

// longHalt is why the build of b stops before its end: its worktree is gone, or its item settled or was stopped.
func longHalt(ctx context.Context, items itemGetter, b *devkube.LongBuild) string {
	if _, err := os.Stat(b.Worktree); errors.Is(err, os.ErrNotExist) {
		return "the worktree " + b.Worktree + " is gone"
	}

	if b.Item == 0 {
		return ""
	}

	i, err := items.Get(ctx, b.Item)

	switch {
	case errors.Is(err, tracker.ErrNoItem):
		return fmt.Sprintf("item #%d is gone", b.Item)
	case err != nil:
		return ""
	case !i.Open():
		return fmt.Sprintf("item #%d is %s", b.Item, i.State)
	case i.Run == tracker.RunStop:
		return fmt.Sprintf("item #%d is stopped", b.Item)
	}

	return ""
}

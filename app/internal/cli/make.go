package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"patrol/internal/app"
	"patrol/internal/containers"
	"patrol/internal/devkube"
	"patrol/internal/diskuse"
	"patrol/internal/features"
	"patrol/internal/gate"
	"patrol/internal/logs"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

const (
	argsWithWorktree = 2
	makeTailLines    = 40
	makeSummaryLines = 20
)

// makeSummaryRe matches the closing test lines of rstest, go test, vitest and PHPUnit.
var makeSummaryRe = regexp.MustCompile(`^(test result:|ok\s|FAIL(\s|$)|--- FAIL|\s*Test Files\s|\s*Tests\s+\d|` +
	`OK \(\d+ tests?, \d+ assertions?\)|Tests: \d+, Assertions: \d+)`)

// makeFailRe matches the failing lines, which summarizeMake always keeps.
var makeFailRe = regexp.MustCompile(`^(test result: FAILED|FAIL(\s|$)|--- FAIL|FAILURES!|ERRORS!|` +
	`Tests: \d+, Assertions: \d+.*, (Failures|Errors): )`)

// runLogged runs argv into a new file under stepDir and returns the output. It prints the path before the run (a long
// run also gets it through logged), then the exit code and summarizeMake of the output.
func runLogged(ctx context.Context, q *makeQuiet, stepDir string, env, argv []string) (out string, err error) {
	if err = os.MkdirAll(stepDir, 0o750); err != nil {
		return "", exitError{err, 2}
	}

	f, err := os.CreateTemp(stepDir, "make-*.log")
	if err != nil {
		return "", exitError{err, 2}
	}

	fmt.Printf("make log: %s\n", f.Name())

	if q.opened != nil {
		q.opened(f.Name())
	}

	if q.long != nil && q.long.logged != nil {
		q.long.logged(f.Name())
	}

	runErr := q.attached(ctx, f, f, env, argv)

	if cerr := f.Close(); cerr != nil {
		return "", exitError{cerr, 2}
	}

	data, err := os.ReadFile(f.Name())
	if err != nil {
		return "", exitError{err, 2}
	}

	out = string(data)

	exit := 0

	if runErr != nil {
		exit = -1

		if ee, ok := errors.AsType[*exec.ExitError](runErr); ok {
			exit = ee.ExitCode()
		}
	}

	fmt.Printf("exit code: %d\n", exit)

	if s := summarizeMake(out, exit); s != "" {
		fmt.Println(s)
	}

	return out, runErr
}

// summarizeMake is the test summary lines of out (the last makeSummaryLines), then, for a non-zero exit, its last makeTailLines lines.
func summarizeMake(out string, exit int) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")

	var failed, passed []string

	for _, l := range lines {
		switch {
		case makeFailRe.MatchString(l):
			failed = append(failed, l)
		case makeSummaryRe.MatchString(l):
			passed = append(passed, l)
		}
	}

	if len(passed) > makeSummaryLines {
		passed = passed[len(passed)-makeSummaryLines:]
	}

	sum := slices.Concat(failed, passed)

	if exit != 0 {
		tail := lines
		if len(tail) > makeTailLines {
			tail = tail[len(tail)-makeTailLines:]
		}

		if len(sum) > 0 {
			sum = append(sum, "--- last lines:")
		}

		sum = append(sum, tail...)
	}

	return strings.Join(sum, "\n")
}

// MakeCmd is `patrol make [W] TARGET [NAME=VALUE]…`: a tasks.make.targets target on a vetted copy of a task's worktree W;
// NAME=a,b or NAME=changed runs it once per value.
type MakeCmd struct {
	Args   []string `arg:"" name:"[W] TARGET [NAME=VALUE]…" help:"the worktree W, the target and the tasks.make.vars it gets; a part's step names no W and runs in its own worktree; NAME=a,b runs the target once per value, NAME=changed once per changed top directory with a Dockerfile"`
	Fresh  bool     `name:"fresh-volumes" help:"run on empty named Docker volumes of this run only, removed after it"`
	Checks int64    `name:"checks" hidden:""`
}

// Run makes the target in a docker-confined copy of W; tasks.make.outputs and tasks.make.fixes edits come back, a checks step or reviewer gets only ignored
// outputs and fails on tracked edits; a checks step's unfiltered tasks.make.diff_tests target tests the diff; rstest timeouts rerun per file; tasks.make.after_review is patrol's.
func (c *MakeCmd) Run(k *Ctx) error {
	who := k.caller()
	if c.Checks != 0 && who.session != "" {
		return exitError{fmt.Errorf("%w: --checks is patrol's own checks step, never a session's", errUsage), exitUsage}
	}

	who.checks = c.Checks

	a, err := k.App()
	if err != nil {
		return err
	}

	release, err := admitBuild(a)
	if err != nil {
		return err
	}
	defer release()

	// make and its containers use the shared caches, never the host ones.
	if uerr := proc.UnsetHostCaches(); uerr != nil {
		return uerr
	}

	ctx, stop := signal.NotifyContext(k.Context, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	// The first signal cancels the build; a second one then kills the process.
	go func() {
		<-ctx.Done()
		stop()
	}()

	return makeCmd(ctx, a, who, c.Args, c.Fresh)
}

// admitBuild refuses a build below store.disk_free_stop, else holds the caches against a clean until release.
func admitBuild(a *app.App) (release func(), err error) {
	if a.DiskFreeStop > 0 {
		if rerr := diskuse.Refuse(a.Paths.Work, a.DiskFreeStop); rerr != nil {
			return nil, exitError{rerr, exitUsage}
		}
	}

	return diskuse.ShareCaches(a.Paths.Run, func() { fmt.Fprintln(os.Stderr, "waiting for the cache clean") })
}

// makeCmd: `make [W] TARGET [NAME=VALUE]…` runs a tasks.make.targets target after CheckMakeRun; a part's step names no W
// and runs in its own worktree.
func makeCmd(ctx context.Context, a *app.App, who caller, args []string, fresh bool) error {
	args, vars, err := splitMakeVars(args, a.Gate.MakeVars)
	if err != nil {
		return exitError{err, exitUsage}
	}

	w, args, err := makeWorktree(ctx, a, who, args)
	if err != nil {
		return err
	}

	root, repo, sha, followed, applied, err := makeRoot(ctx, a, w)
	if err != nil {
		return exitError{err, exitUsage}
	}

	targets := a.Gate.TargetsOf(repo)

	sets, list, err := expandMakeSets(ctx, w, args[0], slices.Concat(targets, a.Gate.MakeAfterReview), vars)
	if err != nil || len(sets) == 0 {
		return err
	}

	if werr := waitRuntime(ctx, a, repo, w, args[0], targets); werr != nil {
		return werr
	}

	if rerr := refuseFreshLong(fresh, a.Gate.MakeLong, args[0], a.Paths.Work, who); rerr != nil {
		return rerr
	}

	filled := announcedFilter(ctx, who, w, args[0], a.Gate.Repositories.Of(repo).Make.DiffTests, vars)
	waits := makeWaitsOf(a)
	waits.fresh = fresh

	fixes := slices.Contains(a.Gate.MakeFixes, args[0])
	attached := func(vars []string) error {
		return makeInCopy(ctx, who, w, root, args[0], vars, filled, filepath.Join(a.Paths.Work, "shared", "make"),
			a.Patrol.Retention(diskuse.ClassMake), a.Gate.MakeOutputs[args[0]], a.Gate.MakeCaches, fixes,
			makeBase(ctx, root, sha), makeBase(ctx, root, followed), applied, stepLogDir(a.Paths.Work, who), nil,
			waits, retriesTimeouts(a))
	}

	err = vendorFirst(vendorTarget(w, args[0], targets, a.Gate.MakeOutputs), args[0], func(vendor string) error {
		return makeInCopy(ctx, who, w, root, vendor, nil, nil, filepath.Join(a.Paths.Work, "shared", "make"),
			a.Patrol.Retention(diskuse.ClassMake), a.Gate.MakeOutputs[vendor], a.Gate.MakeCaches, false,
			makeBase(ctx, root, sha), makeBase(ctx, root, followed), applied, stepLogDir(a.Paths.Work, who), nil,
			waits, retriesTimeouts(a))
	})
	if err != nil {
		return err
	}

	if step, ok := passStep(a.Gate.MakeLong, args[0], a.Paths.Work, who, vars, fresh); ok {
		attached = keepingPass(ctx, a.Tracker, step, args[0], w, &waits, attached)
	}

	r := makeRuns{target: args[0], sess: who.key(), sets: sets, list: list, attached: attached,
		long: longRunner(ctx, a, who, w, args[0], filled), wait: a.Gate.LongWait()}

	return r.run(ctx)
}

// waitRuntime waits for the runtime features a target of repo's worktree w needs to be up.
func waitRuntime(ctx context.Context, a *app.App, repo, w, target string, targets []string) error {
	if a.Standby.Waits(repo) && (containers.Uses(a.Containers, w, targets) || slices.Contains(a.Gate.MakeAfterReview, target)) {
		return powerWait(ctx, a, a.Manifest.OfRole(features.RoleRuntime))
	}

	return nil
}

// longRunner runs a var set as a tasks.make.long build; nil when this call runs target attached.
func longRunner(ctx context.Context, a *app.App, who caller, w, target string,
	filled []string) func(vars []string, shared *longList) error {
	limit, ok := longTarget(a.Gate.MakeLong, target, a.Paths.Work, who)
	if !ok {
		return nil
	}

	return func(vars []string, shared *longList) error {
		return makeLong(ctx, a, who, w, target, vars, filled, limit, shared)
	}
}

// retriesTimeouts reports that a retry may pass FILTER to a make target.
func retriesTimeouts(a *app.App) bool {
	return slices.Contains(a.Gate.MakeVars, strings.TrimSuffix(filterVar, "="))
}

// makeBase is the hashes of root at sha; nil when sha is unknown or fails its hash: only the checkout's files then count.
func makeBase(ctx context.Context, root, sha string) devkube.Base {
	if sha == "" {
		return nil
	}

	base, _ := devkube.GitBase(ctx, root, sha)

	return base
}

// longTarget is the tasks.make.long limit of target when a part's coder or checks step runs it; any other call runs attached.
func longTarget(long map[string]time.Duration, target, work string, who caller) (time.Duration, bool) {
	limit := long[target]

	return limit, limit > 0 && stepLogDir(work, who) != ""
}

// stepLogDir is the steps folder of the item whose checks or coder step runs this make, else "".
func stepLogDir(work string, who caller) string {
	if who.checks != 0 {
		return filepath.Join(tracker.ItemDir(work, who.checks), "steps")
	}

	n, ok := tracker.ParseStepSession(who.session)
	if !ok || n.Role != tracker.RoleCoder {
		return ""
	}

	return filepath.Join(tracker.ItemDir(work, n.Item), "steps")
}

// fixesCheck reports check mode, which copies no tracked file back: a checks step's or reviewer's fixes or outputs target.
func fixesCheck(who caller, fixes, outputs bool) bool {
	n, ok := tracker.ParseStepSession(who.session)

	return (who.checks != 0 || ok && n.Role == tracker.RoleReviewer) && (fixes || outputs)
}

func refuseAfterReview(a *app.App, who caller, target string) error {
	if !slices.Contains(a.Gate.MakeAfterReview, target) || who.session == "" {
		return nil
	}

	return exitError{fmt.Errorf("%w: make %s runs the branch's code on the host; patrol runs it after the review, "+
		"name it in your report", errUsage, target), exitUsage}
}

// makeWorktree is the worktree of `[W] TARGET`, its git config checked, and the args left after W.
func makeWorktree(ctx context.Context, a *app.App, who caller, args []string) (w string, rest []string, err error) {
	if w, rest, err = worktreeOf(ctx, a, who, args); err != nil {
		return "", nil, err
	}

	if cerr := proc.CheckConfig(ctx, w); cerr != nil {
		return "", nil, exitError{cerr, exitUsage}
	}

	return w, rest, refuseAfterReview(a, who, rest[0])
}

func worktreeOf(ctx context.Context, a *app.App, who caller, args []string) (w string, rest []string, err error) {
	switch len(args) {
	case 1:
		if w, err = stepMakeDir(ctx, a, who); err != nil {
			return "", nil, err
		}

		return w, args, nil
	case argsWithWorktree:
		if rerr := refuseStepW(ctx, a, who); rerr != nil {
			return "", nil, rerr
		}

		if w, err = devkubeWorktree(ctx, a, args[0]); err != nil {
			return "", nil, err
		}

		return w, args[1:], nil
	default:
		return "", nil, errUsage
	}
}

// splitMakeVars peels the trailing NAME=VALUE arguments off args (a target or worktree path has no `=`); a NAME outside
// allowed is a usage error that lists them.
func splitMakeVars(args, allowed []string) (rest, vars []string, err error) {
	n := len(args)
	for n > 0 && strings.Contains(args[n-1], "=") {
		n--
	}

	rest, vars = args[:n], args[n:]

	for _, v := range vars {
		if name, _, _ := strings.Cut(v, "="); !slices.Contains(allowed, name) {
			list := "none"
			if len(allowed) > 0 {
				list = strings.Join(allowed, ", ")
			}

			return nil, nil, fmt.Errorf("%w: make variable %q is not in tasks.make.vars (allowed: %s)", errUsage, name, list)
		}
	}

	return rest, vars, nil
}

// makeCopies makes the clones of w a make run uses, each vetted against root.
type makeCopies struct {
	w, root, dir   string
	base, followed devkube.Base
	applied        map[string][]string
	log            *logs.Logger
	fresh          bool
	volumes        string // the name prefix of a fresh run's volumes, set by its first copy
}

// vetted is a new clone of w that passed CheckMakeRun, with its run's environment and the func that removes it.
func (c *makeCopies) vetted(ctx context.Context) (s string, env []string, drop func(), err error) {
	if s, drop, err = devkube.Snapshot(c.w, c.dir, c.log); err != nil {
		return "", nil, nil, err
	}

	if err = devkube.CheckMakeRun(ctx, s, c.root, c.base, c.followed, c.applied); err != nil {
		drop()

		return "", nil, nil, err
	}

	env = shimEnv(ctx, c.dir, s)

	if c.fresh {
		c.volumes = cmp.Or(c.volumes, containers.FreshVolumes+containers.RunID(s)+"-")
		env = append(env, containers.ShimFreshEnv+"="+c.volumes)
	}

	self, err := os.Executable()
	if err == nil {
		err = writeShim(shimDir(s), self, env, os.Getenv)
	}

	if err != nil {
		drop()

		return "", nil, nil, fmt.Errorf("docker shim: %w", err)
	}

	return s, env, drop, nil
}

// makeWaits are how long a make run may print nothing and how long stopping it may take; log takes its warnings,
// os.Stderr while nil; gate says which fixes may come back.
type makeWaits struct {
	silence, stop time.Duration
	log           *logs.Logger
	gate          *gate.Config
	rt            containers.Runtime
	fresh         bool             // the run gets named volumes of its own
	passed        func(log string) // told the log of a clean logged pass; nil when none is kept
}

func makeWaitsOf(a *app.App) makeWaits {
	return makeWaits{silence: a.Gate.Silence(), stop: a.Gate.StopTimeout(), log: a.Log, gate: a.Gate, rt: a.Containers}
}

// makeInCopy runs target in a vetted clone of w behind the docker shim, copying outputs and fixes back (fixesCheck: ignored outputs only,
// tracked edits fail); a stepDir logs there; filled are patrol's own make args, which the vars check would refuse.
func makeInCopy(ctx context.Context, who caller, w, root, target string, vars, filled []string, dir string, keep time.Duration,
	outputs, caches []string, fixes bool, base, followed devkube.Base, applied map[string][]string, stepDir string, long *longRun,
	waits makeWaits, retry bool) error {
	devkube.SweepCopies(dir, keep, waits.log)

	since := fixesSince(fixes)

	copies := &makeCopies{w: w, root: root, dir: dir, base: base, followed: followed, applied: applied, log: waits.log, fresh: waits.fresh}

	s, env, drop, err := copies.vetted(ctx)
	if err != nil {
		return exitError{err, 2}
	}

	defer drop()

	if copies.volumes != "" {
		removeOrphanVolumes(ctx, waits, dir)
		defer removeFreshVolumes(ctx, waits, copies.volumes)
	}

	argv, err := devkube.MakeTarget(s, target, []string{target}, vars)
	if err != nil {
		return exitError{err, 2}
	}

	argv = append(argv, filled...)

	q := makeQuiet{target: target, run: containers.RunID(s), limit: cmp.Or(waits.silence, gate.DefaultMakeSilence), stopWait: waits.stop, rt: waits.rt, long: long.withCopy(filepath.Dir(s))}

	var opened []string

	q.opened = func(path string) { opened = append(opened, path) }

	runErr := q.runRetrying(ctx, stepDir, copies, env, argv, vars, retry)
	if stoppedByPatrol(runErr) {
		return exitError{runErr, 2}
	}

	check := fixesCheck(who, fixes, len(outputs) > 0)

	if err = outputsBack(ctx, s, w, outputs, runErr == nil, check); err != nil {
		return exitError{err, 2}
	}

	diffErr := copyDiff(ctx, waits.gate, s, w, copyDiffTimeout, since, check)

	if reachedExit(ctx, runErr) {
		moveCaches(ctx, s, w, caches)
	}

	// A second log is a rerun after a timeout: no single log shows that pass.
	if waits.passed != nil && runErr == nil && diffErr == nil && len(opened) == 1 && copyMatches(ctx, s, w) {
		waits.passed(opened[0])
	}

	return makeResult(runErr, diffErr)
}

// runIn runs argv attached, or logged under a non-empty stepDir, and returns its output.
func (q *makeQuiet) runIn(ctx context.Context, stepDir string, env, argv []string) (out string, err error) {
	if stepDir != "" {
		return runLogged(ctx, q, stepDir, env, argv)
	}

	var both lockedOutput

	err = q.attached(ctx, io.MultiWriter(os.Stdout, &both), io.MultiWriter(os.Stderr, &both), env, argv)

	return both.String(), err
}

// lockedOutput collects stdout and stderr, which are written concurrently.
type lockedOutput struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (o *lockedOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.buf.Write(p) //nolint:wrapcheck // never fails
}

func (o *lockedOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.buf.String()
}

func stoppedByPatrol(err error) bool {
	return errors.Is(err, errMakeSilent) || errors.Is(err, errMakeTimeout) || errors.Is(err, errMakeHalted)
}

// reachedExit reports a run that ended with an exit code: success or a failed target, not a cancel or a signal kill.
func reachedExit(ctx context.Context, runErr error) bool {
	if ctx.Err() != nil {
		return false
	}

	if runErr == nil {
		return true
	}

	ee, ok := errors.AsType[*exec.ExitError](runErr)

	return ok && ee.ExitCode() >= 0
}

// moveCaches renames each cache path of the copy s over the worktree's w, the old one going into s for the drop; a path
// the copy lacks, a symlink, or one git does not ignore in w stays as it is. A failure only prints.
func moveCaches(ctx context.Context, s, w string, caches []string) {
	for i, rel := range caches {
		if err := moveCache(ctx, s, w, rel, i); err != nil {
			fmt.Fprintf(os.Stderr, "patrol make: cache %s: %v\n", rel, err)
		}
	}
}

func moveCache(ctx context.Context, s, w, rel string, n int) error {
	src := filepath.Join(s, rel)

	info, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}

	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil
	}

	if !gitIgnores(ctx, w, rel, info.IsDir()) || parentIsLink(s, rel) || parentIsLink(w, rel) {
		return nil
	}

	if verr := cacheVetted(src); verr != nil {
		return verr
	}

	return swapCache(src, filepath.Join(w, rel), filepath.Join(s, fmt.Sprintf(".patrol-old-%d", n)))
}

// swapCache renames src over dst, the old dst going to old; a failed move puts the old dst back.
func swapCache(src, dst, old string) error {
	err := os.MkdirAll(filepath.Dir(dst), 0o755)
	if err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	if err = os.Rename(dst, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("set aside: %w", err)
	}

	if err = os.Rename(src, dst); err != nil {
		if rerr := os.Rename(old, dst); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			err = errors.Join(err, rerr)
		}

		return fmt.Errorf("move: %w", err)
	}

	return nil
}

// gitIgnores reports whether git ignores rel in w; a directory is asked as `rel/`, which needs no such directory in w.
func gitIgnores(ctx context.Context, w, rel string, dir bool) bool {
	if dir {
		rel += "/"
	}

	cmd, cancel := hostGit(ctx, w, "check-ignore", "-q", "--", rel)
	defer cancel()

	return cmd.Run() == nil
}

// hostGit is a git call in w under proc's pins; the caller checks w's config and cancels once the cmd ends.
func hostGit(ctx context.Context, w string, args ...string) (*exec.Cmd, context.CancelFunc) {
	cmd, cancel := proc.GitCmd(ctx, w, nil, args...)
	cmd.WaitDelay = time.Second

	return cmd, cancel
}

// cacheVetted refuses a cache holding what CheckMakeRun vets against the checkout, which would fail every later make.
func cacheVetted(src string) error {
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%w: symlink %s", errCacheHolds, p)
		case !d.IsDir() && (d.Name() == makefileName || strings.HasSuffix(d.Name(), ".mk")):
			return fmt.Errorf("%w: make file %s", errCacheHolds, p)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("not moved: %w", err)
	}

	return nil
}

var errCacheHolds = errors.New("holds")

// parentIsLink reports whether an existing directory above rel under root is a symlink or cannot be examined.
func parentIsLink(root, rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")

	for i := 1; i < len(parts); i++ {
		info, err := os.Lstat(filepath.Join(root, filepath.Join(parts[:i]...)))
		if errors.Is(err, os.ErrNotExist) {
			return false
		}

		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}

	return false
}

// fixesSince is the snapshot time a make_fixes run compares file mtimes with; zero when the target has no fixes.
func fixesSince(fixes bool) time.Time {
	if !fixes {
		return time.Time{}
	}

	return time.Now()
}

// makeResult is the exit of a make run: the target's own failure first, then a failed diff or copy-back.
func makeResult(runErr, diffErr error) error {
	if runErr != nil && diffErr != nil {
		fmt.Fprintf(os.Stderr, "patrol make: %v\n", diffErr)
	}

	if ee, ok := errors.AsType[*exec.ExitError](runErr); ok {
		return exitError{runErr, max(ee.ExitCode(), 1)}
	}

	if runErr == nil && diffErr != nil {
		return exitError{diffErr, 2}
	}

	return runErr
}

const makefileName = "Makefile"

const copyDiffTimeout = 5 * time.Minute

// makeCaches are the host dirs a container of `patrol make` may mount besides the copy: the Go caches and the lint ones.
func makeCaches(ctx context.Context) []string {
	var out []string

	dirs := proc.DefaultGoCaches(ctx)
	for _, k := range []string{"GOMODCACHE", "GOCACHE"} {
		if d := dirs[k]; d != "" {
			out = append(out, d)
		}
	}

	if home, err := os.UserHomeDir(); err == nil {
		caches := []string{".cache/golangci-lint", ".cache/golangci-lint-docker", ".cache/buf", ".npm", "Library/Caches/golangci-lint"}
		for _, rel := range caches {
			out = append(out, filepath.Join(home, rel))
		}
	}

	return out
}

// outputsBack copies the outputs of a passed run back, in check mode only those git ignores in w.
func outputsBack(ctx context.Context, s, w string, outputs []string, passed, check bool) error {
	if !passed {
		return nil
	}

	if check {
		// A refused git would read as "nothing ignored"; the run may have changed the config.
		err := proc.CheckConfig(ctx, w)
		if err != nil {
			return err
		}

		if outputs, err = ignoredOutputs(ctx, s, w, outputs); err != nil {
			return err
		}
	}

	return copyOutputs(s, w, outputs)
}

// ignoredOutputs are the outputs the copy s has and git ignores in w.
func ignoredOutputs(ctx context.Context, s, w string, outputs []string) ([]string, error) {
	var out []string

	for _, rel := range outputs {
		info, err := os.Lstat(filepath.Join(s, rel))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("output %s: %w", rel, err)
		}

		if gitIgnores(ctx, w, rel, info.IsDir()) {
			out = append(out, rel)
		}
	}

	return out, nil
}

// copyOutputs replaces each output of the worktree w with the copy's; one the copy lacks is left as it is.
func copyOutputs(s, w string, outputs []string) error {
	for _, rel := range outputs {
		src, dst := filepath.Join(s, rel), filepath.Join(w, rel)

		info, err := os.Lstat(src)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			return fmt.Errorf("output %s: %w", rel, err)
		}

		if err = os.RemoveAll(dst); err != nil {
			return fmt.Errorf("output %s: %w", rel, err)
		}

		if info.IsDir() {
			err = os.CopyFS(dst, os.DirFS(src))
		} else {
			err = copyFile(src, dst, info.Mode().Perm())
		}

		if err != nil {
			return fmt.Errorf("output %s: %w", rel, err)
		}
	}

	return nil
}

func copyFile(src, dst string, perm os.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	if err := os.WriteFile(dst, data, perm); err != nil { //nolint:gosec // dst is a configured output under the worktree
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

var (
	errCopyDiffTimeout = errors.New("diff of the copy timed out")
	errFixesInCheck    = errors.New("the checks and review steps copy no tracked file back, and the target rewrites tracked files " +
		"(the code step runs it and commits what is copied back)")
)

// copyDiff lists the copy's non-ignored changes (a FIFO hangs diff: it times out); since copies fixes back, check errors on them.
func copyDiff(parent context.Context, g *gate.Config, s, w string, timeout time.Duration, since time.Time, check bool) error {
	return copyDiffTo(parent, g, os.Stderr, s, w, timeout, since, check)
}

const copyDiffMaxLines = 40

func copyDiffTo(parent context.Context, g *gate.Config, dst io.Writer, s, w string, timeout time.Duration, since time.Time, check bool) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	args := []string{
		"-rq", "--no-dereference",
		"--exclude=.git", "--exclude=vendor", "--exclude=node_modules", "--exclude=.cache",
		s, w,
	}

	cmd := exec.CommandContext(ctx, proc.Binary(ctx, "diff"), args...) //nolint:forbidigo // diff, not git
	cmd.WaitDelay = time.Second

	out, err := cmd.Output()

	if parent.Err() != nil {
		return fmt.Errorf("diff of the copy: %w", parent.Err())
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w after %s", errCopyDiffTimeout, timeout)
	}

	if _, ok := errors.AsType[*exec.ExitError](err); !ok && err != nil {
		return nil
	}

	// A refused git must not read as "nothing tracked"; the run may have changed the config.
	if cerr := proc.CheckConfig(ctx, w); cerr != nil {
		return cerr
	}

	rest, refused, err := settleFixes(ctx, g, dst, s, w, out, since, check)
	if err != nil {
		return err
	}

	if lines := visibleDiff(ctx, s, w, rest); len(lines) > 0 {
		fmt.Fprintf(dst, "patrol make: the copy differs from the worktree (changes are not copied back):\n%s\n", strings.Join(lines, "\n"))
	}

	return refused
}

// settleFixes copies the fixes back (none for a zero since), or with check refuses them; rest is the diff of the other paths.
func settleFixes(ctx context.Context, g *gate.Config, dst io.Writer, s, w string, out []byte, since time.Time, check bool) (
	rest []byte, refused, err error,
) {
	if check {
		paths := fixCandidates(g, out, s, w, trackedPaths(ctx, w))
		if len(paths) == 0 {
			return out, nil, nil
		}

		return dropFiles(out, s, w, paths), fmt.Errorf("%w: %s", errFixesInCheck, strings.Join(paths, ", ")), nil
	}

	if since.IsZero() {
		return out, nil, nil
	}

	copied, err := copyFixes(ctx, g, s, w, out, since)
	if len(copied) > 0 {
		fmt.Fprintf(dst, "patrol make: copied back from the copy:\n%s\n", strings.Join(copied, "\n"))
		out = dropFiles(out, s, w, copied)
	}

	return out, nil, err
}

// copyFixes copies the copy's version of each file `diff -rq` reports as differing back to w when git tracks it
// there, a worker may write it and w has not changed it since; it returns the paths copied.
func copyFixes(ctx context.Context, g *gate.Config, s, w string, out []byte, since time.Time) (copied []string, err error) {
	paths := fixCandidates(g, out, s, w, trackedPaths(ctx, w))
	if len(paths) == 0 {
		return nil, nil
	}

	rs, err := os.OpenRoot(s)
	if err != nil {
		return nil, fmt.Errorf("copy back: %w", err)
	}

	defer rs.Close()

	rw, err := os.OpenRoot(w)
	if err != nil {
		return nil, fmt.Errorf("copy back: %w", err)
	}

	defer rw.Close()

	for _, p := range paths {
		done, cerr := copyFix(rs, rw, p, since)
		if cerr != nil {
			return copied, fmt.Errorf("copy back %s: %w", p, cerr)
		}

		if done {
			copied = append(copied, p)
		}
	}

	return copied, nil
}

// fixCandidates are the paths of the `Files … differ` lines that git tracks and a worker may write.
func fixCandidates(g *gate.Config, out []byte, s, w string, tracked map[string]bool) []string {
	var paths []string

	for line := range strings.SplitSeq(string(out), "\n") {
		if !strings.HasPrefix(line, "Files ") || !strings.HasSuffix(line, " differ") {
			continue
		}

		if p, ok := diffPath(line, s, w); ok && tracked[p] && !g.ProtectedPath(filepath.ToSlash(p)) {
			paths = append(paths, p)
		}
	}

	return paths
}

// copyFix copies the regular file rel of rs over the one of rw unless either is no regular file, a parent directory of
// either is a symlink, or rw's changed after since; both roots confine every access to their tree.
func copyFix(rs, rw *os.Root, rel string, since time.Time) (bool, error) {
	if hasSymlinkParent(rs, rel) || hasSymlinkParent(rw, rel) {
		return false, nil
	}

	si, err := rs.Lstat(rel)
	if err != nil {
		return false, fmt.Errorf("stat: %w", err)
	}

	di, err := rw.Lstat(rel)
	if err != nil {
		return false, fmt.Errorf("stat: %w", err)
	}

	if !si.Mode().IsRegular() || !di.Mode().IsRegular() || di.ModTime().After(since) {
		return false, nil
	}

	data, err := rs.ReadFile(rel)
	if err != nil {
		return false, fmt.Errorf("read: %w", err)
	}

	if err := rw.WriteFile(rel, data, si.Mode().Perm()); err != nil {
		return false, fmt.Errorf("write: %w", err)
	}

	return true, nil
}

// hasSymlinkParent reports whether a directory component of rel in r is a symlink or cannot be examined.
func hasSymlinkParent(r *os.Root, rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")

	for i := 1; i < len(parts); i++ {
		info, err := r.Lstat(strings.Join(parts[:i], "/"))
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}

	return false
}

// dropFiles removes the `Files … differ` lines of the given paths from out.
func dropFiles(out []byte, s, w string, paths []string) []byte {
	var kept []string

	for line := range strings.SplitSeq(strings.TrimRight(string(out), "\n"), "\n") {
		if p, ok := diffPath(line, s, w); ok && strings.HasPrefix(line, "Files ") && slices.Contains(paths, p) {
			continue
		}

		kept = append(kept, line)
	}

	return []byte(strings.Join(kept, "\n"))
}

// trackedPaths are the files git tracks in w, or those `ls-files which` lists; none when w is no git worktree.
func trackedPaths(ctx context.Context, w string, which ...string) map[string]bool {
	cmd, cancel := hostGit(ctx, w, append([]string{"ls-files", "-z"}, which...)...)
	defer cancel()

	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	tracked := map[string]bool{}

	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			tracked[p] = true
		}
	}

	return tracked
}

// visibleDiff is the diff lines whose path git does not ignore in w, cut to copyDiffMaxLines plus a count of the rest.
func visibleDiff(ctx context.Context, s, w string, out []byte) []string {
	text := strings.TrimRight(string(out), "\n")
	if text == "" {
		return nil
	}

	lines := strings.Split(text, "\n")
	paths := make([]string, len(lines))

	var query []string

	for i, line := range lines {
		if p, ok := diffPath(line, s, w); ok {
			paths[i] = p
			query = append(query, p)
		}
	}

	ignored := ignoredPaths(ctx, w, query)
	kept := lines[:0:0]

	for i, line := range lines {
		if paths[i] == "" || !ignored[paths[i]] {
			kept = append(kept, line)
		}
	}

	if len(kept) > copyDiffMaxLines {
		more := len(kept) - copyDiffMaxLines
		kept = append(kept[:copyDiffMaxLines], fmt.Sprintf("… and %d more", more))
	}

	return kept
}

// diffPath is the worktree-relative path of a `diff -rq` line; a line it does not recognize has none.
func diffPath(line, s, w string) (string, bool) {
	s, w = strings.TrimRight(s, "/"), strings.TrimRight(w, "/")

	if rest, ok := strings.CutPrefix(line, "Only in "); ok {
		dir, name, found := strings.Cut(rest, ": ")
		if !found {
			return "", false
		}

		for _, root := range []string{s, w} {
			if rel, under := relUnder(dir, root); under {
				return filepath.Join(rel, name), true
			}
		}

		return "", false
	}

	for _, prefix := range []string{"Files ", "Symbolic links "} {
		rest, ok := strings.CutPrefix(line, prefix)
		if !ok {
			continue
		}

		if before, _, found := strings.Cut(rest, " and "+w+"/"); found {
			if rel, under := relUnder(before, s); under && rel != "." {
				return rel, true
			}
		}
	}

	return "", false
}

func relUnder(p, root string) (string, bool) {
	if p == root {
		return ".", true
	}

	return strings.CutPrefix(p, root+"/")
}

// ignoredPaths are those of paths that git ignores in w; none when w is no git worktree.
func ignoredPaths(ctx context.Context, w string, paths []string) map[string]bool {
	if len(paths) == 0 {
		return nil
	}

	cmd, cancel := hostGit(ctx, w, "check-ignore", "-z", "--stdin")
	defer cancel()

	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")

	out, err := cmd.Output()
	if ee, ok := errors.AsType[*exec.ExitError](err); (err != nil && !ok) || (ok && ee.ExitCode() != 1) {
		return nil
	}

	ignored := map[string]bool{}

	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			ignored[p] = true
		}
	}

	return ignored
}

// refuseStepW refuses a step session that names W: a step runs `make TARGET` inside its own worktree.
func refuseStepW(ctx context.Context, a *app.App, who caller) error {
	s, err := a.Sessions.Get(ctx, who.session)
	if err != nil || s == nil || s.Kind != session.KindStep {
		return err
	}

	return exitError{fmt.Errorf("%w: a step names no W; run `make TARGET` inside your worktree", errUsage), exitUsage}
}

// makeRoot is the root checkout of the repo whose card row names worktree w, not read from w's .git, that row's repo, the
// base (the recorded origin default commit, else the tip patrol last pushed, else ""), the origin tip patrol last
// followed ("" when none) and the hashes of the files applied.
//
//nolint:gocritic // one card row's facts
func makeRoot(ctx context.Context, a *app.App, w string) (root, repo, base, followed string, applied map[string][]string, err error) {
	cards, err := a.Cards.Load(ctx)
	if err != nil {
		return "", "", "", "", nil, err
	}

	for i := range cards {
		for _, r := range cards[i].Worktrees {
			if p, perr := filepath.EvalSymlinks(a.Tasks.Worktree(r.Repo, r.Branch)); perr != nil || p != w {
				continue
			}

			if root, err = a.Paths.Repo(r.Repo); err != nil {
				return "", "", "", "", nil, err
			}

			if base, followed, err = makeTips(ctx, a, cards[i].Key, r.Repo, r.Branch); err != nil {
				return "", "", "", "", nil, err
			}

			applied, err = a.Proposals.Applied(ctx, cards[i].Key, r.Repo, r.Branch)

			return root, r.Repo, base, followed, applied, err
		}
	}

	return "", "", "", "", nil, fmt.Errorf("%w: no card row for worktree %s", errUsage, w)
}

// makeTips is makeRoot's base and followed tip of one card row.
func makeTips(ctx context.Context, a *app.App, key, repo, branch string) (base, followed string, err error) {
	if base, err = a.Tasks.WorktreeBase(ctx, repo, branch); err != nil {
		return "", "", err
	}

	if base == "" {
		if base, err = a.Tasks.LastPush(ctx, key, repo, branch); err != nil {
			return "", "", err
		}
	}

	followed, err = a.Tasks.LastFollow(ctx, key, repo, branch)

	return base, followed, err
}

// stepMakeDir is the worktree of the calling part's step; the cwd must lie inside it.
func stepMakeDir(ctx context.Context, a *app.App, who caller) (string, error) {
	s, err := a.Sessions.Get(ctx, who.session)
	if err != nil {
		return "", err
	}

	if who.session == "" || s == nil || s.Kind != session.KindStep || s.Repo == "" || s.Cwd == "" {
		return "", exitError{fmt.Errorf("%w: give the worktree W, or run it from a part's step", errUsage), 2}
	}

	w, err := filepath.EvalSymlinks(s.Cwd)
	if err != nil {
		return "", exitError{fmt.Errorf("worktree %s: %w", s.Cwd, err), 2}
	}

	if err := cwdInside(w, who); err != nil {
		return "", exitError{err, 2}
	}

	return w, nil
}

func cwdInside(w string, who caller) error {
	wd, err := who.getwd()
	if err == nil {
		wd, err = filepath.EvalSymlinks(wd)
	}

	if err != nil {
		return fmt.Errorf("cwd: %w", err)
	}

	if rel, rerr := filepath.Rel(w, wd); rerr != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("run it inside your worktree %s, not %s", w, wd)
	}

	return nil
}

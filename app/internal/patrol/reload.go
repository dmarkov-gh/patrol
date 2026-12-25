package patrol

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"patrol/internal/cmux"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/store"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
	build "patrol/internal/version"
	"patrol/internal/web"
)

// reload rebuilds bin/patrol and replaces this process with it in place; sessions keep running and the new patrol
// adopts them from the database. The build waits beside bin/patrol until the exec: it may migrate the database.
const reloadedEnv = "PATROL_RELOADED"

// rolledBackEnv marks the start of bin/patrol.prev after a failed areas check; it holds the reason.
const rolledBackEnv = "PATROL_ROLLED_BACK"

var errBuildFailed = errors.New("build failed")

// refuseUpdate records a failed update in patrol.log and shows it in the terminal.
func (p *Patrol) refuseUpdate(ctx context.Context, err error) {
	if stopCut(ctx, err) {
		p.board.Sayf("update refused: %v", err)

		return
	}

	p.board.Failf(ctx, failUpdate, "update refused: %v", err)
	p.board.Terminalf("update refused: %v", err)
}

// reload is rebuild that tells the runner of a failure, so a landed breakage the running patrol lacks goes back to work.
func (p *Patrol) reload(ctx context.Context) error {
	err := p.rebuild(ctx)
	if err == nil || errors.Is(err, ErrStopping) || errors.Is(err, proc.ErrStopped) || ctx.Err() != nil || p.runner == nil {
		return err
	}

	p.runner.ReloadFailed(context.WithoutCancel(ctx), err.Error())

	return err
}

func (p *Patrol) rebuild(ctx context.Context) error {
	bin := filepath.Join(p.paths.Root, "bin", "patrol")
	staged := stagedBuild(bin)

	sweepLeftovers(filepath.Dir(bin))

	if err := os.WriteFile(staged, nil, 0o600); err != nil {
		err = fmt.Errorf("build: %w", err)

		p.refuseUpdate(ctx, err)

		return err
	}

	defer func() { _ = os.Remove(staged) }()

	head, err := p.buildRoot(ctx, bin)
	if err != nil {
		p.board.Terminalf("update refused: %v", err)

		return err
	}

	if err = keepPrevious(bin); err != nil {
		_ = os.Remove(bin + ".tmp")

		p.refuseUpdate(ctx, err)

		return err
	}

	rctx, cancel := context.WithTimeout(ctx, p.cfg.BuildTimeout)
	defer cancel()

	if err = p.stageBuild(rctx, bin+".tmp", staged); err != nil {
		p.refuseUpdate(ctx, err)

		return err
	}

	p.board.Dismiss(failUpdate)

	return p.handOver(ctx, head)
}

// stagedBuild is where this loop's reload keeps its build until the exec.
func stagedBuild(bin string) string { return bin + ".next." + strconv.Itoa(os.Getpid()) }

// installStaged puts the staged build in place of bin, checking config.yml again: a land may rewrite it during the wait.
func (p *Patrol) installStaged(ctx context.Context, bin string) error {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.BuildTimeout)
	defer cancel()

	return replaceBinary(ctx, stagedBuild(bin), bin, nil)
}

// stageBuild puts the build at tmp at staged once it accepts the pending landed config.yml, else the live one.
func (p *Patrol) stageBuild(ctx context.Context, tmp, staged string) error {
	_, pending, err := p.pendingConfig(ctx, tmp)
	if err != nil {
		_ = os.Remove(tmp)

		return err
	}

	return replaceBinary(ctx, tmp, staged, pending)
}

// keepPrevious links the running bin to bin+".prev", replacing an older one.
func keepPrevious(bin string) error {
	prev := bin + ".prev"

	if err := os.Remove(prev); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("keep previous build: %w", err)
	}

	if err := os.Link(bin, prev); err != nil {
		return fmt.Errorf("keep previous build: %w", err)
	}

	return nil
}

// buildRoot builds the page and the binary at bin+".tmp" under the main lock and returns the HEAD built.
func (p *Patrol) buildRoot(ctx context.Context, bin string) (head string, err error) {
	unlock, err := issueflow.LockMain(p.paths.Work)
	if err != nil {
		return "", fmt.Errorf("build: %w", err)
	}

	defer unlock()

	return p.buildLocked(ctx, bin)
}

// buildLocked is buildRoot for a caller holding the main lock; a running warm is waited for outside the build's time.
func (p *Patrol) buildLocked(ctx context.Context, bin string) (head string, err error) {
	p.buildMu.Lock()
	defer p.buildMu.Unlock()

	bctx, cancel := context.WithTimeout(ctx, p.cfg.BuildTimeout)
	defer cancel()

	head, err = proc.Git(bctx, p.paths.Root, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("build: %w", err)
	}

	head = strings.TrimSpace(head)

	if p.buildFn != nil {
		err = p.buildFn(bctx, bin+".tmp")
	} else {
		err = p.buildBinary(bctx, bin+".tmp", head)
	}

	if err != nil {
		return "", fmt.Errorf("%w: %w", errBuildFailed, err)
	}

	return head, nil
}

// buildBinary builds head in the build tree, never the root checkout's working files; the caller holds buildMu.
func (p *Patrol) buildBinary(ctx context.Context, tmp, head string) error {
	tree, err := p.buildTree(ctx, head)
	if err != nil {
		return err
	}

	p.board.Sayf("building %s in %s", shortRev(head), tree)

	if err := p.buildSources(ctx, tree); err != nil {
		return err
	}

	// The binary is dated before the build, so a file saved during it stays newer than the binary.
	started := time.Now()

	if err := goTree(ctx, tree, "build", "-C", filepath.Join(tree, appDir), "-o", tmp, "./cmd/patrol"); err != nil {
		return err
	}

	return os.Chtimes(tmp, started, started) //nolint:wrapcheck // buildLocked wraps it
}

// handOver installs and execs the staged build of head once patrol's own steps, the user's commands and the running jobs
// end, or their bounds pass; an empty head execs bin as it is.
func (p *Patrol) handOver(ctx context.Context, head string) error {
	if err := p.quiesce(ctx); err != nil {
		return err
	}

	bin := filepath.Join(p.paths.Root, "bin", "patrol")

	var unlock func()

	for {
		var err error

		if unlock, err = p.settleMain(ctx, bin, head); err != nil {
			p.releaseHolds()

			return err
		}

		// A command that started during the waits is counted; the gate closes only once none runs, under the lock.
		if p.closeUsersIfSettled() {
			break
		}

		unlock()

		err = p.awaitUserCommands(ctx)
		if err == nil {
			err = p.awaitThrough(ctx)
		}

		if err != nil {
			p.releaseHolds()

			return err
		}
	}

	defer unlock()

	if head != "" {
		err := p.writePendingConfig(ctx, stagedBuild(bin))
		if err == nil {
			err = p.installStaged(ctx, bin)
		}

		if err != nil {
			p.refuseUpdate(ctx, err)
			p.releaseHolds()

			return err
		}
	}

	p.board.Sayf("reloading")

	return p.execRun(ctx)
}

// quiesce holds the own steps and the scheduled jobs until the running ones end or their bounds pass; an error holds nothing.
func (p *Patrol) quiesce(ctx context.Context) error {
	if p.stopping.Load() {
		return ErrStopping
	}

	if p.runner != nil {
		p.sched.Hold()

		if err := p.awaitOwn(ctx); err != nil {
			p.sched.Release()

			return err
		}
	}

	if err := p.awaitUserCommands(ctx); err != nil {
		p.releaseHolds()

		return err
	}

	if err := p.holdJobs(ctx, p.stopping.Load); err != nil {
		p.reopenUsers()

		if p.runner != nil {
			p.runner.Release()
		}

		return err
	}

	if err := p.awaitFlights(ctx); err != nil {
		p.releaseHolds()

		return err
	}

	return nil
}

// execRun replaces this process with `bin/patrol run`; it returns only when the exec failed, the holds released.
func (p *Patrol) execRun(ctx context.Context) error {
	bin := filepath.Join(p.paths.Root, "bin", "patrol")

	// An exec runs no defers and cancels no ctx, so the children in their own groups end here.
	resume := p.stopChecks(ctx)
	// Exec keeps the pid, so the hold on it would outlive this image.
	rehold := p.dropAwake()

	cmux.From(ctx).EndStreams()

	if p.unclaim != nil {
		p.unclaim()
	}

	env := append(os.Environ(), reloadedEnv+"=1")

	done := func() {}

	if p.handover.Auth != nil {
		if auth := p.handover.Auth(); auth != "" {
			if kv, release, err := authHandover(p.handover.Env, auth); err == nil {
				env, done = append(env, kv), release
			}
		}
	}

	err := p.execFunc()(bin, []string{bin, dispatch.CmdRun}, env)

	done()
	rehold()
	resume()
	p.releaseHolds()

	return fmt.Errorf("exec %s: %w", bin, err)
}

// AuthHandover is the tracker credential a reload hands to the process it execs: Auth reads it, Env names the variable
// that carries the pipe's fd.
type AuthHandover struct {
	Env  string
	Auth func() string
}

// SetAuthHandover sets what a reload hands over.
func (p *Patrol) SetAuthHandover(h AuthHandover) { p.handover = h }

// authHandover puts auth in a pipe whose read end survives the exec and returns its env entry for the variable env;
// until done the fork lock stays read-held, so no os/exec child inherits that end.
func authHandover(env, auth string) (kv string, done func(), err error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", nil, fmt.Errorf("jira handover: %w", err)
	}

	_, err = w.WriteString(auth)
	if cerr := w.Close(); err == nil {
		err = cerr
	}

	if err != nil {
		_ = r.Close()

		return "", nil, fmt.Errorf("jira handover: %w", err)
	}

	fd := int(r.Fd())

	syscall.ForkLock.RLock()

	if _, err = unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
		syscall.ForkLock.RUnlock()

		_ = r.Close()

		return "", nil, fmt.Errorf("jira handover: %w", err)
	}

	return env + "=" + strconv.Itoa(fd), func() {
		_ = r.Close()

		syscall.ForkLock.RUnlock()
	}, nil
}

func (p *Patrol) releaseHolds() {
	p.reopenUsers()
	p.sched.Release()

	if p.runner != nil {
		p.runner.Release()
	}
}

// dropAwake drops the runner's hold and the user's awake mode hold, each a no-op when unset.
func (p *Patrol) dropAwake() (resume func()) {
	resumes := []func(){}

	if p.runner != nil {
		resumes = append(resumes, p.runner.DropAwake())
	}

	if p.userAwake != nil {
		resumes = append(resumes, p.userAwake.Drop())
	}

	return func() {
		for _, r := range resumes {
			r()
		}
	}
}

// stopChecks is the runner's StopChecks, none without a runner, then EndHeld of ctx's proc.Host.
func (p *Patrol) stopChecks(ctx context.Context) (resume func()) {
	checks := func() {}
	if p.runner != nil {
		checks = p.runner.StopChecks(ctx)
	}

	held := proc.From(ctx).EndHeld()

	return func() {
		held()
		checks()
	}
}

func (p *Patrol) execFunc() func(string, []string, []string) error {
	if p.execFn != nil {
		return p.execFn
	}

	return syscall.Exec
}

// settleMain takes the main lock and, when HEAD is no longer head, rebuilds the staged build of bin under it; the caller
// holds the lock until its exec. An empty head skips it all.
func (p *Patrol) settleMain(ctx context.Context, bin, head string) (unlock func(), err error) {
	if head == "" {
		return func() {}, nil
	}

	p.reloadWaiting("the main lock")

	unlock, err = p.lockMainUnlessStopped(ctx)

	p.reloadWaiting("")

	if err != nil {
		if !errors.Is(err, ErrStopping) {
			p.refuseUpdate(ctx, err)
		}

		return nil, err
	}

	now, err := proc.Git(ctx, p.paths.Root, "rev-parse", "HEAD")
	if err == nil && strings.TrimSpace(now) != head {
		p.board.Sayf("main moved during the wait; rebuilding")

		if _, err = p.buildLocked(ctx, bin); err == nil {
			rctx, cancel := context.WithTimeout(ctx, p.cfg.BuildTimeout)
			defer cancel()

			err = p.stageBuild(rctx, bin+".tmp", stagedBuild(bin))
		}
	}

	if err != nil {
		_ = os.Remove(bin + ".tmp")

		unlock()

		p.refuseUpdate(ctx, err)

		return nil, err
	}

	if p.stopping.Load() {
		unlock()

		return nil, ErrStopping
	}

	return unlock, nil
}

// lockMainUnlessStopped waits for the main lock; a stop or an ended ctx abandons the wait.
func (p *Patrol) lockMainUnlessStopped(ctx context.Context) (func(), error) {
	type held struct {
		unlock func()
		err    error
	}

	got := make(chan held, 1)

	p.sup.Go("main lock", supervise.Cut, func() {
		unlock, err := issueflow.LockMain(p.paths.Work)
		got <- held{unlock, err}
	})

	// The lock call cannot be cancelled: an abandoned wait unlocks once it gets the lock.
	abandon := func() {
		p.sup.Go("main lock abandoned", supervise.Cut, func() {
			if h := <-got; h.err == nil {
				h.unlock()
			}
		})
	}

	poll := cmp.Or(p.handPoll, time.Second)

	for {
		select {
		case h := <-got:
			if h.err != nil {
				return nil, h.err
			}

			if p.stopping.Load() {
				h.unlock()

				return nil, ErrStopping
			}

			return h.unlock, nil
		case <-ctx.Done():
			abandon()

			return nil, fmt.Errorf("update wait: %w", ctx.Err())
		case <-time.After(poll):
			if p.stopping.Load() {
				abandon()

				return nil, ErrStopping
			}
		}
	}
}

// reloadWaiting shows what the running reload or reset waits for, "" for nothing; the log gets a line per change.
func (p *Patrol) reloadWaiting(what string) {
	detail := ""
	if what != "" {
		detail = "waiting for " + what
	}

	cmd := dispatch.CmdReload
	if c := p.exclusiveCmd.Load(); c != nil {
		cmd = *c
	}

	p.board.ActionDetail(cmd, detail)

	p.waitMu.Lock()
	changed := detail != p.waitDetail
	p.waitDetail = detail
	p.waitMu.Unlock()

	if changed && detail != "" {
		p.board.Sayf("%s %s", cmd, detail)
	}
}

// holdJobs starts no scheduled run and waits for the running ones up to JobHandoverWait; a script past it keeps running,
// its row open. A stop, an ended ctx or a failed wait releases the hold.
func (p *Patrol) holdJobs(ctx context.Context, stop func() bool) error {
	p.sched.Hold()

	deadline := time.Now().Add(p.cfg.JobHandoverWait)
	poll := cmp.Or(p.handPoll, time.Second)

	if stop != nil {
		defer p.reloadWaiting("")
	}

	for {
		busy := p.sched.Busy()
		if len(busy) == 0 || !time.Now().Before(deadline) {
			return nil
		}

		if stop != nil {
			if stop() {
				p.sched.Release()

				return ErrStopping
			}

			p.reloadWaiting(strings.Join(busy, ", "))
		}

		select {
		case <-ctx.Done():
			p.sched.Release()

			return fmt.Errorf("update wait: %w", ctx.Err())
		case <-time.After(min(poll, time.Until(deadline))):
		}
	}
}

// failUpdate is the board problem of an update the new build's config check refused.
const failUpdate = "update"

// replaceBinary puts the build at tmp in place of bin once it accepts pending as config.yml, or the live config.yml
// when pending is nil; else tmp goes, bin stays and the check's message is the error.
func replaceBinary(ctx context.Context, tmp, bin string, pending []byte) error {
	if pending != nil {
		if err := config.CheckWith(ctx, tmp, pending); err != nil {
			_ = os.Remove(tmp)

			return fmt.Errorf("%w: the landed config.yml: %w", errConfigCheck, err)
		}
	} else if out, err := exec.CommandContext(ctx, tmp, "config", "check").CombinedOutput(); err != nil {
		_ = os.Remove(tmp)

		msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "patrol:"))

		return fmt.Errorf("%w: %s", errConfigCheck, cmp.Or(msg, err.Error()))
	}

	r, err := os.OpenRoot(filepath.Dir(bin))
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}

	defer r.Close()

	if err = r.Rename(filepath.Base(tmp), filepath.Base(bin)); err != nil {
		return fmt.Errorf("build: %w", err)
	}

	return nil
}

func (p *Patrol) closeSelfIfPatrol(ctx context.Context) {
	if p.workspace == "" {
		return
	}

	ws, err := cmux.Workspaces(ctx)
	if err != nil {
		return
	}

	for _, w := range ws {
		if w.ID == p.workspace && w.Title == patrolName {
			_ = cmux.CloseWorkspace(ctx, p.workspace)
		}
	}
}

// staleEvery is the longest the build goes unchecked against HEAD.
const staleEvery = time.Minute

const (
	appDir   = "app"
	gitPaths = "--" // git: the paths follow
)

// reloadPaths are what a reload rebuilds or reinstalls: the binary, the page and the sidebar.
func reloadPaths() []string { return tracker.ReloadPaths() }

// checkStale publishes whether main changed reloadPaths since this build, at most once a minute or when HEAD moves.
func (p *Patrol) checkStale(ctx context.Context) {
	rev := p.buildRev
	if rev == "" {
		rev, _ = build.Base()
	}

	if rev == "" {
		return
	}

	var head int64
	if fi, err := os.Stat(filepath.Join(p.paths.Root, ".git", "logs", "HEAD")); err == nil {
		head = fi.ModTime().UnixNano()
	}

	if head == p.staleHead.Load() && time.Since(time.Unix(p.staleAt.Load(), 0)) < staleEvery {
		return
	}

	p.staleHead.Store(head)
	p.staleAt.Store(time.Now().Unix())

	stale := behind(ctx, p.paths.Root, rev, reloadPaths()...)

	var ahead []web.AheadCommit

	if stale {
		ahead = aheadOf(ctx, p.paths.Root, rev)
	}

	same := false

	p.board.View(func(n *dashboard.Board) { same = n.Stale == stale && slices.Equal(n.Ahead, ahead) })

	if !same {
		p.board.Update(func(n *dashboard.Board) { n.Stale, n.Ahead = stale, ahead })
	}
}

// failSchema is the board problem of a database that was ahead of this build at start.
const failSchema = "schema"

// noteSchemaAtStart records the migration ids beyond this build; any raise a problem and no reload, which would loop.
func (p *Patrol) noteSchemaAtStart(ctx context.Context) {
	ids, err := store.Ahead(p.readDB())
	if err != nil || len(ids) == 0 {
		return
	}

	p.schemaMu.Lock()
	p.schemaBase = ids
	p.schemaMu.Unlock()

	p.board.Failf(ctx, failSchema, "database migrated past this build (%s); update patrol from a newer build", strings.Join(ids, ", "))
}

// checkSchema holds new work and reloads, retrying with backoff, while the database holds migrations this build lacks and had not at start.
func (p *Patrol) checkSchema(ctx context.Context) {
	ids, err := store.Ahead(p.readDB())
	if err != nil {
		return
	}

	// Read before schemaNext, which a failing reload sets before it stops counting as running.
	reloading := p.reloading.Load()

	p.schemaMu.Lock()
	fresh := slices.DeleteFunc(ids, func(id string) bool { return slices.Contains(p.schemaBase, id) })

	if len(fresh) == 0 {
		p.schemaMu.Unlock()
		p.clearSchema(reloading)

		return
	}

	added := slices.ContainsFunc(fresh, func(id string) bool { return !slices.Contains(p.schemaWant, id) })
	if added {
		p.schemaNext, p.schemaDelay = time.Time{}, 0
	}

	p.schemaWant = fresh
	due := !reloading && !time.Now().Before(p.schemaNext)
	p.schemaMu.Unlock()

	switch {
	case added:
		p.board.MuteSchema(true)
		p.markReload(0, true)
		p.board.Sayf("database migrated past this build (%s); holding new work until the reload", strings.Join(fresh, ", "))
	case due:
		p.board.Sayf("retrying the reload: database migrated past this build (%s)", strings.Join(fresh, ", "))
	default:
		return
	}

	p.startExclusive(context.WithoutCancel(ctx), dispatch.CmdReload, "")
}

// clearSchema ends a pending schema reload; a running one keeps it, or its end could leave the hold on for good.
func (p *Patrol) clearSchema(reloading bool) {
	if reloading || !p.schemaPending() {
		return
	}

	p.schemaMu.Lock()
	p.schemaWant, p.schemaNext, p.schemaDelay = nil, time.Time{}, 0
	p.schemaMu.Unlock()

	p.board.MuteSchema(false)
	p.softenReload()
}

// schemaPending says the database holds migrations that still wait for a reload.
func (p *Patrol) schemaPending() bool {
	p.schemaMu.Lock()
	defer p.schemaMu.Unlock()

	return len(p.schemaWant) > 0
}

// schemaReloadFailed puts off the next schema reload, each time twice as long.
func (p *Patrol) schemaReloadFailed() {
	p.schemaMu.Lock()
	defer p.schemaMu.Unlock()

	if len(p.schemaWant) == 0 {
		return
	}

	p.schemaDelay = min(cmp.Or(p.schemaDelay+p.schemaDelay, p.schemaRetry, p.cfg.SchemaRetryBase), p.cfg.SchemaRetryMax)
	p.schemaNext = time.Now().Add(p.schemaDelay)
}

// aheadOf lists the commits under reloadPaths that HEAD has beyond rev, else HEAD itself (a rewound main).
func aheadOf(ctx context.Context, root, rev string) []web.AheadCommit {
	out, err := proc.Git(ctx, root, append([]string{"log", rev + "..HEAD", "--format=%H %s", gitPaths}, reloadPaths()...)...)
	if err != nil {
		return nil
	}

	commits := parseAhead(out)
	if len(commits) > 0 {
		return commits
	}

	head, err := proc.Git(ctx, root, "log", "-1", "--format=%H %s", "HEAD")
	if err != nil {
		return nil
	}

	return parseAhead(head)
}

func parseAhead(out string) []web.AheadCommit {
	var commits []web.AheadCommit

	for line := range strings.SplitSeq(out, "\n") {
		sha, subject, _ := strings.Cut(strings.TrimSpace(line), " ")
		if sha != "" {
			commits = append(commits, web.AheadCommit{SHA: sha, Subject: subject})
		}
	}

	return commits
}

// behind tells that HEAD differs from rev under dirs, app/ when none; an unknown rev is not behind.
func behind(ctx context.Context, root, rev string, dirs ...string) bool {
	if len(dirs) == 0 {
		dirs = []string{appDir}
	}

	_, err := proc.Git(ctx, root, append([]string{gitDiff, "--quiet", rev, "HEAD", gitPaths}, dirs...)...)

	return proc.ExitCode(err) == 1
}

func knownRev(ctx context.Context, root, rev string) bool {
	_, err := proc.Git(ctx, root, "cat-file", "-e", rev+"^{commit}")

	return err == nil
}

const shortRevLen = 7

func shortRev(rev string) string {
	return rev[:min(len(rev), shortRevLen)]
}

// reloadScope names reloadPaths in the phrases.
const reloadScope = "app/, ui/ or cmux/"

// staleness says how main differs under reloadPaths from the build at rev; "" when it does not or rev is unknown.
func staleness(ctx context.Context, root, rev string) string {
	if rev == "" || !behind(ctx, root, rev, reloadPaths()...) {
		return ""
	}

	if _, err := proc.Git(ctx, root, "merge-base", "--is-ancestor", rev, "HEAD"); proc.ExitCode(err) == 1 {
		return "not in main's history and differs under " + reloadScope
	}

	out, err := proc.Git(ctx, root, append([]string{"rev-list", "--count", rev + "..HEAD", gitPaths}, reloadPaths()...)...)

	return behindPhrase(strings.TrimSpace(out), err)
}

// behindPhrase drops the number when the count failed.
func behindPhrase(count string, err error) string {
	n, convErr := strconv.Atoi(count)
	if err != nil || convErr != nil {
		return "behind under " + reloadScope
	}

	return commitCount(n) + " behind under " + reloadScope
}

// BuildStatus says whether main has commits under reloadPaths the build at rev lacks; rev "" is a build without VCS info.
func BuildStatus(ctx context.Context, root, rev string, dirty bool) string {
	head, err := proc.Git(ctx, root, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "main unknown"
	}

	line := "main " + strings.TrimSpace(head) + " · "
	if dirty && rev != "" {
		line += "dirty build of " + shortRev(rev) + " · "
	}

	switch {
	case rev == "":
		return line + "no VCS info, not compared"
	case !knownRev(ctx, root, rev):
		return line + "build commit unknown here, not compared"
	}

	if s := staleness(ctx, root, rev); s != "" {
		return line + s
	}

	return line + "current"
}

// RunningStatus compares the build patrol runs (Board.Version) with the binary at rev, and says how far it is behind main.
func RunningStatus(ctx context.Context, root, running, rev string) string {
	short, _, _ := strings.Cut(running, " ")
	short = strings.TrimSuffix(short, "+")

	switch {
	case short == "" || short == "dev":
		return "no VCS info, not compared"
	case rev != "" && strings.HasPrefix(rev, short):
		return "same build"
	case !knownRev(ctx, root, short):
		return "build commit unknown here, not compared"
	}

	line := "differs from this build"
	if s := staleness(ctx, root, short); s != "" {
		line += " · " + s
	}

	return line
}

// PendingLine names a pending reload for `patrol version`.
func PendingLine(pr *web.PendingReload) string {
	line := "reload pending since " + time.Unix(pr.Since, 0).Format("15:04")
	if pr.Issue != 0 {
		line += " after #" + strconv.FormatInt(pr.Issue, 10) + "'s land"
	}

	if pr.Critical {
		line += " · new work held until it ends (Land with reload)"
	}

	return line
}

// StaleWarning is the line a session sees when main has commits under reloadPaths the build lacks, else "".
func StaleWarning(ctx context.Context, root, rev string, dirty bool) string {
	s := staleness(ctx, root, rev)
	if s == "" {
		return ""
	}

	what := "this build"
	if dirty {
		what = "this dirty build of " + shortRev(rev)
	}

	return "patrol: " + what + " is " + s + web.StaleTail
}

func commitCount(n int) string {
	if n == 1 {
		return "1 commit"
	}

	return strconv.Itoa(n) + " commits"
}

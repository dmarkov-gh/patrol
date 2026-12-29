package patrol

import (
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
	"syscall"

	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/issueflow"
	"patrol/internal/machine"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/store"
	"patrol/internal/tasks"
)

var (
	errDirtyRoot = errors.New("the main checkout has uncommitted changes; commit or stash them first")
	errNeed      = errors.New("patrol needs it on PATH")
	errSeeded    = errors.New("config.yml was created from config.example.yml: set at least app.paths.repos, jira, " +
		"gitlab and the work-net check (README, Setup), then run scripts/start again")
)

// loopEnv is env without what scripts/start sets for its own build: the host caches, which a sandboxed step never
// sees, and GOWORK and GOFLAGS, which proc.Go sets per build.
func loopEnv(env []string) []string {
	return slices.DeleteFunc(proc.WithoutHostCaches(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")

		return k == "GOWORK" || k == "GOFLAGS"
	})
}

// startNeeds are the commands a start runs besides itself.
func startNeeds() []string { return []string{"git", "go", "npm"} }

// Start sets patrol up at root, builds HEAD into bin/patrol and execs `bin/patrol run`; it returns only a refusal.
func Start(ctx context.Context, root string, man *features.Manifest, out io.Writer) error {
	pp, err := paths.New(paths.Root(root), paths.DefaultConfig())
	if err != nil {
		return fmt.Errorf("paths: %w", err)
	}

	p := &Patrol{
		cfg: &Config{Tuning: *startTuning(man, root), Manifest: man}, manifest: man, paths: pp, previews: preview.New(pp, nil, nil),
		board: dashboard.NewKeeper("", man, nil), workspace: os.Getenv("CMUX_WORKSPACE_ID"),
	}

	return p.start(ctx, out)
}

// startTuning is config.yml's tuning, the defaults when the file is missing or does not read; the build's config
// check reports a bad file.
func startTuning(man *features.Manifest, root string) *Tuning {
	y, err := config.Load(filepath.Join(root, config.FileName))()
	if err != nil {
		return DefaultTuning()
	}

	s, err := ReadSections(man, y)
	if err != nil {
		return DefaultTuning()
	}

	return s.Tuning()
}

// sweepLeftovers removes the staged, tmp and stamp builds in binDir whose pid is dead.
func sweepLeftovers(binDir string) {
	for _, kind := range []string{"next", "tmp", "stamp"} {
		found, _ := filepath.Glob(filepath.Join(binDir, "patrol."+kind+".*"))

		for _, path := range found {
			pid, err := strconv.Atoi(path[strings.LastIndexByte(path, '.')+1:])
			if err == nil && pid > 0 && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				_ = os.Remove(path)
			}
		}
	}
}

// start refuses before any build while a need is missing, the root is dirty, config.yml was just seeded or a loop
// holds the pid flock; any refusal leaves bin/patrol as it was and execs nothing, so the database is not migrated.
func (p *Patrol) start(ctx context.Context, out io.Writer) error {
	if err := p.startRefusal(ctx); err != nil {
		return err
	}

	seeded, err := tasks.Setup(ctx, p.paths)
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}

	// The example's lines are all commented out, and a config of defaults passes the check.
	if seeded {
		return fmt.Errorf("%s: %w\n%s", filepath.Join(p.paths.Root, "config.yml"), errSeeded, p.startAdvice(ctx))
	}

	unclaim, err := p.claim(ctx)
	if err != nil {
		return err
	}
	defer unclaim()

	bin := filepath.Join(p.paths.Root, "bin", "patrol")

	sweepLeftovers(filepath.Dir(bin))

	// A cold build fills the build tree, the page's modules and the Go caches first.
	if _, serr := os.Lstat(bin); serr != nil || !hasGit(p.buildTreeDir()) {
		p.cfg.BuildTimeout = p.cfg.WarmTimeout
	}

	if ierr := p.installBuild(ctx, bin, out); ierr != nil {
		return ierr
	}

	_, _ = fmt.Fprintf(out, "patrol: starting %s %s\n", bin, dispatch.CmdRun)

	// bin/patrol run takes the flock itself.
	unclaim()

	err = p.execFunc()(bin, []string{bin, dispatch.CmdRun}, loopEnv(os.Environ()))

	return fmt.Errorf("exec %s: %w", bin, err)
}

const smallMacAdvice = `patrol: this Mac has %d cores and %d GB of RAM. The defaults suit a bigger one:
  the checks of one issue start three heavy commands at once, and the linter alone can take 8 GB.
  Once patrol runs, its agents propose lighter settings in Your move; you apply or reject each.
  No check is dropped. The price of lighter settings is speed.
  Nothing is changed for you: until you apply them patrol runs on the defaults.
  Docker's virtual machine is not counted: its memory limit is a setting of OrbStack or Docker Desktop.`

// startAdvice is what a first start says of this Mac's size.
func (p *Patrol) startAdvice(ctx context.Context) string {
	run := p.sysctl
	if run == nil {
		run = proc.Output
	}

	size, err := machine.ReadSize(ctx, run)
	if err != nil {
		return fmt.Sprintf("patrol: the cores and RAM of this Mac cannot be read: %v", err)
	}

	gb := size.Memory >> 30 //nolint:mnd // bytes to GB

	if size.Small() {
		return fmt.Sprintf(smallMacAdvice, size.Cores, gb)
	}

	return fmt.Sprintf("patrol: this Mac has %d cores and %d GB of RAM: the defaults fit it.", size.Cores, gb)
}

// startRefusal names a missing need or the dirty root checkout; nil lets the start go on.
func (p *Patrol) startRefusal(ctx context.Context) error {
	look := p.lookPath
	if look == nil {
		look = exec.LookPath
	}

	for _, need := range startNeeds() {
		if _, err := look(need); err != nil {
			return fmt.Errorf("%s: %w", need, errNeed)
		}
	}

	status, err := proc.Git(ctx, p.paths.Root, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("main checkout: %w", err)
	}

	if status = strings.TrimRight(status, "\n"); status != "" {
		return fmt.Errorf("%w:\n%s", errDirtyRoot, status)
	}

	return nil
}

// installBuild builds HEAD and puts it at bin once its config check passes, all under one hold of the main lock; the
// pending landed config.yml the build accepts is written first, and the build it replaces stays as bin.prev.
func (p *Patrol) installBuild(ctx context.Context, bin string, out io.Writer) error {
	if err := os.MkdirAll(filepath.Dir(bin), buildDirMode); err != nil {
		return fmt.Errorf("build: %w", err)
	}

	unlock, err := issueflow.LockMain(p.paths.Work)
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}

	defer unlock()

	if _, err = p.buildLocked(ctx, bin); err != nil {
		return err
	}

	if _, serr := os.Lstat(bin); serr == nil {
		if err = keepPrevious(bin); err != nil {
			_ = os.Remove(bin + ".tmp")

			return err
		}
	}

	pending := p.startPendingConfig(ctx, bin+".tmp")

	rctx, cancel := context.WithTimeout(ctx, p.cfg.BuildTimeout)
	defer cancel()

	if err = replaceBinary(rctx, bin+".tmp", bin, nil); err != nil {
		return errors.Join(err, pending)
	}

	if pending != nil {
		_, _ = fmt.Fprintf(out, "patrol: the landed config.yml was not written: %v\n", pending)
	}

	return nil
}

// startPendingConfig writes the pending landed config.yml that the build at built accepts, through patrol.db opened
// without a migration and closed again; no database, as on a first run, is no pending file.
func (p *Patrol) startPendingConfig(ctx context.Context, built string) error {
	if p.paths.DB == "" {
		return nil
	}

	if _, err := os.Stat(p.paths.DB); err != nil {
		return nil
	}

	db, err := store.OpenUnmigrated(p.paths)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}

	defer func() { _ = db.Close() }()

	if p.proposals, err = proposal.Unmigrated(ctx, db); err != nil {
		return err
	}

	defer func() { p.proposals = nil }()

	return p.writePendingConfig(ctx, built, nil)
}

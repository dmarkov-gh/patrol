package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"

	"patrol/internal/app"
	"patrol/internal/checkprofile"
	"patrol/internal/proc"
)

const (
	stressCountMax    = 20
	stressParallelMax = 128
)

var errStressBusy = errors.New("another stress run is going")

// ChecksStress is `patrol checks stress`.
type ChecksStress struct {
	Package  string   `arg:"" name:"package" help:"one Go package under app/, such as ./internal/patrol"`
	Pattern  string   `name:"run" help:"a regexp over top-level test names: only these tests are shown; this or --tests"`
	Tests    []string `name:"tests" help:"exact test names, as TestA,TestB: only these are shown; use instead of --run"`
	Count    int      `default:"5" help:"how many times each test runs, 1 to 20"`
	Parallel int      `default:"64" help:"tests running at once, 1 to 128"`
	Race     bool     `help:"build with -race"`
}

// Run runs the whole package of the issue's worktree under load and prints the named tests; one run at a time on the Mac.
func (c *ChecksStress) Run(k *Ctx) error {
	run, err := c.check()
	if err != nil {
		return exitError{err, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := stressLane(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	unlock, err := stressLock(a)
	if err != nil {
		return exitError{err, 1}
	}
	defer unlock()

	ctx, stop := signal.NotifyContext(k.Context, syscall.SIGTERM)
	defer stop()

	if terr := k.useHostEnv(ctx); terr != nil {
		return terr
	}

	err = checkprofile.Stress(ctx, checkprofile.StressOptions{Lane: lane, Pkg: c.Package, Run: run, Count: c.Count,
		Parallel: c.Parallel, Race: c.Race}, os.Stdout)
	if errors.Is(err, checkprofile.ErrFailed) {
		return exitError{err, 1}
	}

	return err
}

// check vets the arguments before anything is built.
func (c *ChecksStress) check() (*regexp.Regexp, error) {
	if err := profilePkg(c.Package); err != nil {
		return nil, err
	}

	if c.Count < 1 || c.Count > stressCountMax || c.Parallel < 1 || c.Parallel > stressParallelMax {
		return nil, fmt.Errorf("%w: --count is 1 to %d and --parallel 1 to %d", errUsage, stressCountMax, stressParallelMax)
	}

	if (c.Pattern == "") == (len(c.Tests) == 0) {
		return nil, fmt.Errorf("%w: give one of --run and --tests", errUsage)
	}

	pattern := c.Pattern

	if len(c.Tests) > 0 {
		if slices.Contains(c.Tests, "") {
			return nil, fmt.Errorf("%w: --tests holds an empty name", errUsage)
		}

		pattern = checkprofile.NamesPattern(c.Tests)
	}

	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("%w: --run: %w", errUsage, err)
	}

	return re, nil
}

// stressLane is the worktree of the calling coder's issue step, in its own git dir.
func stressLane(ctx context.Context, a *app.App, who caller) (string, error) {
	lane, role, err := profileStepDir(ctx, a, who)
	if err != nil {
		return "", err
	}

	if role != "coder" {
		return "", fmt.Errorf("%w: only an issue's code step runs this", errUsage)
	}

	if cerr := proc.CheckCommonDir(ctx, lane, filepath.Join(a.Paths.Root, ".git")); cerr != nil {
		return "", cerr
	}

	return lane, nil
}

// stressLock takes the Mac's one stress run, failing at once when another holds it.
func stressLock(a *app.App) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(a.Paths.Run, "stress.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("stress lock: %w", err)
	}

	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("%w: wait for it to end", errStressBusy)
	}

	return func() { proc.UnlockClose(f) }, nil
}

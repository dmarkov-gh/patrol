package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"patrol/internal/devkube"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// ChecksLint is `patrol checks lint`.
type ChecksLint struct {
	Packages []string `arg:"" name:"package" help:"Go packages under app/, such as ./internal/cli"`
}

var errLintFailed = errors.New("lint failed")

const lintKeyTarget = "checks lint"

// Run runs app-vet and app-lint of the issue's worktree on the packages.
func (c *ChecksLint) Run(k *Ctx) error {
	// the packages reach a make recipe run outside the sandbox
	for _, p := range c.Packages {
		if err := testoverlapPkg(p); err != nil {
			return exitError{err, exitUsage}
		}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(k.Context, syscall.SIGTERM)
	defer stop()

	lane, err := stressLane(ctx, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	if terr := k.useHostEnv(ctx); terr != nil {
		return terr
	}

	lb := longBuilds{dir: filepath.Join(a.Paths.Work, "shared", "make"), start: startLongBuild, wait: a.Gate.LongWait(),
		poll: makeLongPoll}

	return lintLong(ctx, lb, k.caller().session, lane, c.Packages)
}

// lintLong lints the packages of lane detached, or joins the run going, and waits up to lb.wait.
func lintLong(ctx context.Context, lb longBuilds, sess, lane string, pkgs []string) error {
	data, err := json.Marshal(pkgs)
	if err != nil {
		return fmt.Errorf("lint packages: %w", err)
	}

	key, err := longKey(ctx, lane, lintKeyTarget, pkgs, nil)
	if err != nil {
		return exitError{err, 2}
	}

	n, _ := tracker.ParseStepSession(sess)

	return lb.run(ctx, &devkube.LongBuild{Key: key, Worktree: lane, Target: lintKeyTarget, Lint: data, Item: n.Item,
		Limit: measureLimit}, sess)
}

// lintJob is the detached lint run of b, written to w.
func lintJob(ctx context.Context, b *devkube.LongBuild, lr *longRun, items itemGetter, w io.Writer,
	run func(ctx context.Context, lane string, pkgs []string, w io.Writer) error) error {
	var pkgs []string
	if err := json.Unmarshal(b.Lint, &pkgs); err != nil {
		return exitError{fmt.Errorf("lint packages: %w", err), 2}
	}

	return measureJob(ctx, b, lr, items, errLintFailed, func(ctx context.Context) error {
		return run(ctx, b.Worktree, pkgs, w)
	})
}

// runLaneLint runs the lane's make in its own group, so a cancel ends make's children too.
func runLaneLint(ctx context.Context, lane string, pkgs []string, w io.Writer) error {
	cmd := exec.CommandContext(ctx, proc.Binary(ctx, "make"), "-C", lane, "app-vet", "app-lint", //nolint:forbidigo // make, not git
		"PKGS="+strings.Join(pkgs, " "))
	cmd.Stdout, cmd.Stderr = w, w

	err := proc.RunGroup(cmd)
	if err == nil || errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}

	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return fmt.Errorf("%w: %w", errLintFailed, ee)
	}

	return fmt.Errorf("make app-vet app-lint: %w", err)
}

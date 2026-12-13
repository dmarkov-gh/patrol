package engine

import (
	"cmp"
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
	"time"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// MakePart runs those of targets, tasks.make.after_review, the part's worktree has, one at a time, as a make step
// outside the tick bounded by timeout, zero the ship timeout; with none of them the part's shape drops the step.
func (r *Engine) MakePart(ctx context.Context, in *flow.Input, targets []string, timeout time.Duration) error {
	i, tree := in.Item, in.Tree
	wt := r.Checkout(i.Kind).Dir(&i)

	targets = flow.MakefileTargets(wt, targets)
	if len(targets) == 0 {
		i.Shape.Make = false
		if err := r.t.SetShape(ctx, i.ID, &i.Shape); err != nil {
			return err
		}

		r.Wake()

		return nil
	}

	return r.FlyFor(ctx, &i, tracker.StepMake, cmp.Or(timeout, r.tun.ShipTimeout), func(wctx context.Context, step int64) tracker.End {
		end := r.RunTargets(wctx, &i, wt, targets, step)
		end.Tree = tree

		return end
	}, nil, nil)
}

// RunTargets makes each target, its output kept as a log artifact; the first failure ends the step with that log.
func (r *Engine) RunTargets(ctx context.Context, i *tracker.Item, wt string, targets []string, step int64) tracker.End {
	failed := func(report string) tracker.End {
		return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Report: report}}
	}

	dir := filepath.Join(r.paths.Cards(), i.Task)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return failed("log dir: " + err.Error())
	}

	for _, target := range targets {
		log := filepath.Join(dir, fmt.Sprintf("make-%s-%s-%d.log", cmp.Or(i.Name, "part"), target, step))

		f, err := os.Create(log)
		if err != nil {
			return failed("log: " + err.Error())
		}

		runErr := r.MakeRun(WithMark(ctx, proc.Label{Name: "make " + target, Item: i.ID, Step: tracker.StepMake}),
			wt, target, 0, f)
		cerr := f.Close()

		if _, aerr := r.t.AddArtifact(ctx, &tracker.Artifact{Item: i.ID, Step: step, Kind: tracker.ArtLog, Path: log,
			Label: "make " + target}); aerr != nil {
			r.Problem(ctx, i.ID, "make log: "+aerr.Error())
		}

		if runErr = cmp.Or(runErr, cerr); runErr != nil {
			rel, _ := filepath.Rel(r.paths.Root, log)

			return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Log: rel,
				Report: fmt.Sprintf("make %s failed: %v", target, runErr)}}
		}
	}

	return tracker.End{Result: tracker.ResPassed, Output: tracker.Output{Report: "made " + strings.Join(targets, ", ")}}
}

// ErrMakeRunning is `patrol make`'s still-running exit: its detached build goes on, and the same call joins it.
var ErrMakeRunning = errors.New("still running")

// exitMakeRunning is the exit code of ErrMakeRunning.
const exitMakeRunning = 75

// patrolMake runs `patrol make W T` as the user would, outside any session; checks runs it for that item's checks step.
func (r *Engine) patrolMake(ctx context.Context, wt, target string, checks int64, log io.Writer) error {
	args := []string{wt, target}
	if checks != 0 {
		args = append([]string{"--checks", strconv.FormatInt(checks, 10)}, args...)
	}

	args = append([]string{"make"}, args...)

	err := r.Stoppable(ctx, func(ctx context.Context) error {
		cmd := exec.CommandContext(ctx, filepath.Join(r.paths.Root, "bin", "patrol"), args...)
		cmd.Dir = r.paths.Root
		cmd.Stdout, cmd.Stderr = log, log
		cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, session.Env+"=") })

		var release func()

		defer func() {
			if release != nil {
				release()
			}
		}()

		return proc.RunGroupStarted(cmd, func(pid int) { release = proc.From(ctx).Mark(pid, MarkOf(ctx, "make "+target)) })
	})
	if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() == exitMakeRunning {
		return fmt.Errorf("make %s: %w", target, ErrMakeRunning)
	}

	if err != nil {
		return fmt.Errorf("make %s: %w", target, err)
	}

	return nil
}

type markKey struct{}

// WithMark has the commands run with the ctx marked label while they run.
func WithMark(ctx context.Context, label proc.Label) context.Context {
	return context.WithValue(ctx, markKey{}, label)
}

// MarkOf is the label of ctx, else one that names the command only.
func MarkOf(ctx context.Context, name string) proc.Label {
	if l, ok := ctx.Value(markKey{}).(proc.Label); ok {
		return l
	}

	return proc.Label{Name: name}
}

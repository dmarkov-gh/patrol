package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"patrol/internal/engine"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// passStep is the step whose run of target may stand for its checks: a coder's plain attached run.
func passStep(long map[string]time.Duration, target, work string, who caller, vars []string, fresh bool) (int64, bool) {
	n, ok := tracker.ParseStepSession(who.session)
	if !ok || n.Role != tracker.RoleCoder || who.checks != 0 || len(vars) > 0 || fresh {
		return 0, false
	}

	if _, detached := longTarget(long, target, work, who); detached {
		return 0, false
	}

	return n.Step, true
}

// keepingPass is run that forgets the step's pass of target first and keeps a new one when run reports a clean pass
// through waits.passed and leaves w's tree as it was. A failure to record only warns.
func keepingPass(ctx context.Context, t *tracker.Store, step int64, target, w string, waits *makeWaits,
	run func(vars []string) error) func(vars []string) error {
	warn := func(err error) { fmt.Fprintf(os.Stderr, "patrol make: the pass is not kept: %v\n", err) }

	return func(vars []string) error {
		if err := t.DropMakePass(ctx, step, target); err != nil {
			warn(err)
		}

		before, terr := engine.ScratchTree(ctx, w)
		if terr != nil {
			warn(terr)

			return run(vars)
		}

		var log string

		waits.passed = func(path string) { log = path }

		if err := run(vars); err != nil || log == "" {
			return err
		}

		// The run may have changed the config git is about to read.
		if err := proc.CheckConfig(ctx, w); err != nil {
			warn(err)

			return nil
		}

		after, err := engine.ScratchTree(ctx, w)
		if err == nil && after == before {
			err = t.KeepMakePass(ctx, step, target, before, log)
		}

		if err != nil {
			warn(err)
		}

		return nil
	}
}

// copyMatches reports that no file git does not ignore in w differs from the copy s; a diff that did not complete
// says no.
func copyMatches(ctx context.Context, s, w string) bool {
	ctx, cancel := context.WithTimeout(ctx, copyDiffTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, proc.Binary(ctx, "diff"), "-rq", "--no-dereference", //nolint:forbidigo // diff, not git
		"--exclude=.git", "--exclude=vendor", "--exclude=node_modules", "--exclude=.cache", s, w)
	cmd.WaitDelay = time.Second

	out, err := cmd.Output()
	if ee, ok := errors.AsType[*exec.ExitError](err); (err != nil && !ok) || (ok && ee.ExitCode() != 1) || ctx.Err() != nil {
		return false
	}

	if proc.CheckConfig(ctx, w) != nil {
		return false
	}

	// A file not yet added is tracked by the time of the checks step.
	files := trackedPaths(ctx, w, "--cached", "--others", "--exclude-standard")

	return len(files) > 0 && !filesDiffer(string(out), s, w, files)
}

// filesDiffer reports a `diff -rq` line about one of files; a file only in the copy is none, an unknown line is one.
func filesDiffer(out, s, w string, files map[string]bool) bool {
	for line := range strings.SplitSeq(strings.TrimRight(out, "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "Only in "+s+":") || strings.HasPrefix(line, "Only in "+s+"/") {
			continue
		}

		p, ok := diffPath(line, s, w)
		if !ok || files[p] {
			return true
		}

		for f := range files {
			if strings.HasPrefix(f, p+"/") {
				return true
			}
		}
	}

	return false
}

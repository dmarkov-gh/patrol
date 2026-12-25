package cli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/containers"
	"patrol/internal/devkube"
)

const (
	retryTimeoutArg = " --testTimeout 30000"
	failingSummary  = "Summary of all failing tests:"
	codeFramePrefix = ">"
	// retryStoppedExit is the exit of a run patrol stopped, or one with no exit code of its own.
	retryStoppedExit = 2
)

var (
	ansiRe         = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	failEntryRe    = regexp.MustCompile(`^ FAIL {2}(.+?) > `)
	failAnyRe      = regexp.MustCompile(`^\s*FAIL\s`)
	timeoutErrorRe = regexp.MustCompile(`^Error: test timed out in \d+ms`)
	failedFilesRe  = regexp.MustCompile(`^\s*Test Files\s+(\d+) failed\b`)
	failedTestsRe  = regexp.MustCompile(`^\s*Tests\s+(\d+) failed\b`)
)

// timeoutEntries are the entries of a failing summary read so far, timed saying the last one has its timeout line.
type timeoutEntries struct {
	files []string
	timed bool
}

// add takes one non-blank summary line; false for one a summary of timeouts only cannot hold.
func (e *timeoutEntries) add(l string) bool {
	if entry := failEntryRe.FindStringSubmatch(l); entry != nil {
		if len(e.files) > 0 && !e.timed {
			return false
		}

		e.files, e.timed = append(e.files, entry[1]), false

		return true
	}

	if len(e.files) == 0 || failAnyRe.MatchString(l) {
		return false
	}

	if timeoutErrorRe.MatchString(l) {
		e.timed = true

		return true
	}

	return strings.HasPrefix(l, " ") || strings.HasPrefix(l, codeFramePrefix)
}

// footer is the failed files when the last entry is a timeout and the counts of filesLine and the line after it match.
func (e *timeoutEntries) footer(filesLine string, rest []string) []string {
	i := slices.IndexFunc(rest, func(l string) bool { return strings.TrimSpace(l) != "" })
	if !e.timed || i < 0 {
		return nil
	}

	files := slices.Compact(slices.Sorted(slices.Values(e.files)))
	f, t := failedFilesRe.FindStringSubmatch(filesLine), failedTestsRe.FindStringSubmatch(rest[i])

	if t == nil || f[1] != strconv.Itoa(len(files)) || t[1] != strconv.Itoa(len(e.files)) {
		return nil
	}

	return files
}

// timedOutFiles is the files of rstest's failing summary in out when every failure there is a test timeout and its
// counts match the entries; nil for anything else.
func timedOutFiles(out string) []string {
	_, block, found := strings.Cut(ansiRe.ReplaceAllString(out, ""), failingSummary)
	if !found || strings.Contains(block, failingSummary) {
		return nil
	}

	var entries timeoutEntries

	lines := strings.Split(block, "\n")

	for i, l := range lines {
		l = strings.TrimRight(l, " \r")

		switch {
		case l == "":
		case failedFilesRe.MatchString(l):
			return entries.footer(l, lines[i+1:])
		case !entries.add(l):
			return nil
		}
	}

	return nil
}

// runRetrying is runIn, then with retry the rerun of the files of a run that failed on test timeouts only.
func (q *makeQuiet) runRetrying(ctx context.Context, stepDir string, c *makeCopies, env, argv, vars []string, retry bool) error {
	out, err := q.runIn(ctx, stepDir, env, argv)
	if !retry || err == nil || !reachedExit(ctx, err) {
		return err
	}

	files := timedOutFiles(out)
	if len(files) == 0 {
		return err
	}

	return retryTimeouts(ctx, c.w, q.target, files, err, func(file string) error {
		return q.retryFile(ctx, stepDir, c, vars, file)
	})
}

// retryFile runs the target for one file in its own vetted clone: an earlier run's container can write its copy.
func (q *makeQuiet) retryFile(ctx context.Context, stepDir string, c *makeCopies, vars []string, file string) error {
	s, env, drop, err := c.vetted(ctx)
	if err != nil {
		return exitError{err, retryStoppedExit}
	}

	defer drop()

	if err = safeTest(s, q.target, file); err != nil {
		return exitError{err, retryStoppedExit}
	}

	argv, err := retryArgv(s, q.target, vars, file)
	if err != nil {
		return exitError{err, retryStoppedExit}
	}

	q.run, q.long = containers.RunID(s), q.long.withCopy(filepath.Dir(s))

	_, err = q.runIn(ctx, stepDir, env, argv)

	return err
}

// retryArgv is the make run of file in copyDir, the caller's FILTER replaced.
func retryArgv(copyDir, target string, vars []string, file string) ([]string, error) {
	kept := slices.DeleteFunc(slices.Clone(vars), func(v string) bool { return strings.HasPrefix(v, filterVar) })

	argv, err := devkube.MakeTarget(copyDir, target, []string{target}, kept)
	if err != nil {
		return nil, fmt.Errorf("retry: %w", err)
	}

	// Appended after MakeTarget, whose value check refuses the space.
	return append(argv, filterVar+file+retryTimeoutArg), nil
}

// retryTimeouts runs each file once, nil when all pass; one unsafe path in w means no run and first, and a run without
// an exit code stops the rest.
func retryTimeouts(ctx context.Context, w, target string, files []string, first error, run func(file string) error) error {
	// The recipe expands FILTER unquoted, and the paths come from the branch's own output.
	for _, f := range files {
		if safeTest(w, target, f) != nil {
			return first
		}
	}

	fmt.Printf("patrol make: every failure is a test timeout, retrying %d test files one at a time with%s\n",
		len(files), retryTimeoutArg)

	var failed error

	for _, f := range files {
		rerr := run(f)
		if _, unrun := errors.AsType[exitError](rerr); unrun {
			fmt.Printf("patrol make: %s: not retried\n", f)

			failed = rerr

			break
		}

		stopped := !reachedExit(ctx, rerr)

		if rerr == nil && !stopped {
			fmt.Printf("patrol make: %s: passed on retry\n", f)

			continue
		}

		if rerr != nil {
			fmt.Printf("patrol make: %s: failed again\n", f)

			failed = rerr
		}

		if stopped {
			if failed = rerr; failed == nil {
				failed = first
			}

			break
		}
	}

	fmt.Printf("patrol make: after the retry the exit code is %d\n", retryExit(failed))

	return failed
}

// retryExit is the exit code `patrol make` gives for err.
func retryExit(err error) int {
	if err == nil {
		return 0
	}

	if _, own := errors.AsType[exitError](err); own {
		return exitCode(err)
	}

	if ee, ok := errors.AsType[*exec.ExitError](err); ok && !stoppedByPatrol(err) {
		return max(ee.ExitCode(), 1)
	}

	return retryStoppedExit
}

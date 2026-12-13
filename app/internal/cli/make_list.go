package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/devkube"
)

const (
	nameVar     = "NAME="
	nameChanged = "changed"
	imageFile   = "Dockerfile"
)

// makeSets is the var set of each run: the last NAME=a,b or NAME=changed gives one set per value, NAME last in it;
// list is false for any other vars, which stay one set.
func makeSets(vars []string, changed func() ([]string, error)) (sets [][]string, list bool, err error) {
	var last string

	var others []string

	for _, v := range vars {
		if value, ok := strings.CutPrefix(v, nameVar); ok {
			last = value
		} else {
			others = append(others, v)
		}
	}

	var values []string

	switch {
	case last == nameChanged:
		values, err = changed()
	case strings.Contains(last, ","):
		values, err = listValues(last)
	default:
		return [][]string{vars}, false, nil
	}

	if err != nil {
		return nil, true, err
	}

	for _, value := range values {
		sets = append(sets, slices.Concat(others, []string{nameVar + value}))
	}

	return sets, true, nil
}

// listValues are the items of a comma list in order, duplicates dropped.
func listValues(list string) (values []string, err error) {
	for value := range strings.SplitSeq(list, ",") {
		if value == "" || value == nameChanged {
			return nil, exitError{fmt.Errorf("%w: %s%s: a list holds no empty item and no `%s`",
				errUsage, nameVar, list, nameChanged), exitUsage}
		}

		if !slices.Contains(values, value) {
			values = append(values, value)
		}
	}

	return values, nil
}

// expandMakeSets is makeSets of w's vars, checked; it says so when NAME=changed leaves nothing to run.
func expandMakeSets(ctx context.Context, w, target string, allowed, vars []string) (sets [][]string, list bool, err error) {
	var base string

	sets, list, err = makeSets(vars, func() (dirs []string, derr error) {
		if dirs, base, derr = changedImageDirs(ctx, w); derr != nil {
			return nil, exitError{derr, 2}
		}

		return dirs, nil
	})
	if err != nil {
		return nil, list, err
	}

	if err = checkMakeSets(w, target, allowed, sets); err != nil {
		return nil, list, exitError{err, exitUsage}
	}

	if len(sets) == 0 {
		fmt.Printf("patrol make: nothing to run for %s%s: the diff from %.*s changes no top directory with a %s\n",
			nameVar, nameChanged, shortBase, base, imageFile)
	}

	return sets, list, nil
}

// checkMakeSets refuses the target, even with no set, or the first set with a bad value.
func checkMakeSets(w, target string, allowed []string, sets [][]string) error {
	for _, vars := range slices.Concat([][]string{nil}, sets) {
		if _, err := devkube.MakeTarget(w, target, allowed, vars); err != nil {
			return err
		}
	}

	return nil
}

// changedImageDirs is the top directories of the branch's diff that hold a Dockerfile in w, and the diff's base.
func changedImageDirs(ctx context.Context, w string) (dirs []string, base string, err error) {
	base, changed, _, err := branchDiff(ctx, w)
	if err != nil {
		return nil, "", err
	}

	for _, p := range changed {
		dir, _, under := strings.Cut(p, "/")
		if !under {
			continue
		}

		if info, serr := os.Lstat(filepath.Join(w, dir, imageFile)); serr == nil && info.Mode().IsRegular() {
			dirs = append(dirs, dir)
		}
	}

	slices.Sort(dirs)

	return slices.Compact(dirs), base, nil
}

// makeRuns is the runs of one call: attached, or a tasks.make.long build when long is set.
type makeRuns struct {
	target, sess string
	sets         [][]string
	list         bool
	wait         time.Duration // how long a list waits for its detached builds
	attached     func(vars []string) error
	long         func(vars []string, shared *longList) error
}

func (r *makeRuns) run(ctx context.Context) error {
	one := r.attached

	var shared *longList

	if r.long != nil {
		if r.list {
			shared = &longList{until: time.Now().Add(r.wait)}
		}

		one = func(vars []string) error { return r.long(vars, shared) }
	}

	if !r.list {
		return one(r.sets[0])
	}

	err := runMakeList(ctx, r.target, r.sets, one)
	if shared == nil {
		return err
	}

	return shared.settle(ctx, longBuilds{}, r.sess, err)
}

// runMakeList runs the sets in turn past a failed one, then prints each exit; a still-running build or a cancel stops it.
func runMakeList(ctx context.Context, target string, sets [][]string, run func(vars []string) error) error {
	var summary, failed []string

	first := 0

	for _, vars := range sets {
		if ctx.Err() != nil {
			return exitError{ctx.Err(), 2}
		}

		name := vars[len(vars)-1]
		fmt.Printf("patrol make: %s %s\n", target, name)

		err := run(vars)
		code := exitCode(err)

		if code == exitMakeRunning || (err != nil && ctx.Err() != nil) {
			return err
		}

		summary = append(summary, fmt.Sprintf("%s: exit %d", name, code))

		if err == nil {
			continue
		}

		fmt.Fprintf(os.Stderr, "patrol make: %s: %v\n", name, err)

		failed = append(failed, name)

		if first == 0 {
			first = code
		}
	}

	fmt.Println(strings.Join(summary, "\n"))

	if len(failed) == 0 {
		return nil
	}

	return exitError{errors.New("make " + target + " failed for " + strings.Join(failed, ", ")), first}
}

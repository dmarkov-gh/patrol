package checks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proc"
)

// Planned are the named test functions and files: a Touch file is to be changed, a Touch function changed or there,
// an Exist name there.
type Planned struct{ Touch, Exist []string }

// MissingTests are the planned tests the worktree wt lacks, sorted: a Touch file unchanged against the lane base, or
// a name no test file holds. A removed function counts as changed; a name in both lists is judged as Touch.
func (r *Checks) MissingTests(ctx context.Context, wt string, p Planned) ([]string, error) {
	if len(p.Touch)+len(p.Exist) == 0 {
		return nil, nil
	}

	base, err := r.host.LaneBase(ctx, wt)
	if err != nil {
		return nil, fmt.Errorf("lane base: %w", err)
	}

	changed, err := changedPaths(ctx, wt, base)
	if err != nil {
		return nil, err
	}

	touched := touchedTests(ctx, wt, base, changed)

	var missing, untouched []string

	for _, name := range p.Touch {
		switch {
		case isTestFile(name) && !holdsFile(changed, name):
			missing = append(missing, name)
		case !isTestFile(name) && !touched[name]:
			untouched = append(untouched, name)
		}
	}

	if len(untouched) > 0 {
		unwritten, uerr := absentTests(ctx, wt, untouched)
		if uerr != nil {
			return nil, uerr
		}

		missing = append(missing, unwritten...)
	}

	exist := slices.DeleteFunc(slices.Clone(p.Exist), func(n string) bool { return slices.Contains(p.Touch, n) })
	if len(exist) > 0 {
		absent, aerr := absentTests(ctx, wt, exist)
		if aerr != nil {
			return nil, aerr
		}

		missing = append(missing, absent...)
	}

	slices.Sort(missing)

	return slices.Compact(missing), nil
}

func isTestFile(name string) bool {
	return strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".test.ts") || strings.HasSuffix(name, ".test.tsx")
}

// holdsFile says files has name, a path or the tail of one.
func holdsFile(files []string, name string) bool {
	return slices.ContainsFunc(files, func(f string) bool { return f == name || strings.HasSuffix(f, "/"+name) })
}

// touchedTests are the test functions of the changed Go test files that are new, edited or removed against base.
func touchedTests(ctx context.Context, wt, base string, changed []string) map[string]bool {
	out := map[string]bool{}

	for _, f := range changed {
		if !strings.HasSuffix(f, "_test.go") {
			continue
		}

		old, _ := proc.GitRaw(ctx, wt, "show", base+":"+f) // a new file is not at base
		src, _ := os.ReadFile(filepath.Join(wt, f))        // a removed one is not in the worktree
		was, now := testNames(f, []byte(old)), testNames(f, src)

		for n, body := range now {
			if was[n] != body {
				out[n] = true
			}
		}

		for n := range was {
			if _, ok := now[n]; !ok {
				out[n] = true
			}
		}
	}

	return out
}

// absentTests are the names no test file of the worktree holds, as a file or as a function.
func absentTests(ctx context.Context, wt string, names []string) ([]string, error) {
	list, err := proc.GitRaw(ctx, wt, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("worktree files: %w", err)
	}

	var files []string

	for f := range strings.SplitSeq(list, "\x00") {
		if isTestFile(f) {
			if _, serr := os.Stat(filepath.Join(wt, f)); serr == nil {
				files = append(files, f)
			}
		}
	}

	left := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return isTestFile(n) && holdsFile(files, n) })

	for _, f := range files {
		if len(left) == 0 {
			break
		}

		if !strings.HasSuffix(f, "_test.go") {
			continue
		}

		src, rerr := os.ReadFile(filepath.Join(wt, f))
		if rerr != nil {
			return nil, fmt.Errorf("test file: %w", rerr)
		}

		if !slices.ContainsFunc(left, func(n string) bool { return strings.Contains(string(src), n) }) {
			continue
		}

		have := testNames(f, src)
		left = slices.DeleteFunc(left, func(n string) bool { return have[n] != "" })
	}

	return left, nil
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/devkube"
	"patrol/internal/proc"
)

const (
	filterVar  = "FILTER="
	testsDir   = "__tests__"
	shortBase  = 12
	fullRunWhy = "patrol make: full run, the tests are not narrowed to the diff: "

	gitDiffVerb    = "diff"
	gitNUL         = "-z"
	gitNotExcluded = "--exclude-standard"
	gitUntracked   = "--others"
	gitLsFiles     = "ls-files"
)

var jsTestRe = regexp.MustCompile(`\.(test|spec)\.(ts|tsx|js|jsx|mjs|cjs)$`)

var errUnsafeTest = errors.New("test path not safe to pass to make")

// relatedTests picks, from the worktree's test files, those the changed paths touch: a changed test file itself, for
// another path every test of the nearest directory holding any. No files means a full run, for the reason why.
func relatedTests(changed, tests []string) (files []string, why string) {
	for _, c := range changed {
		switch {
		case strings.HasSuffix(c, ".md"):
		case slices.Contains(tests, c):
			files = append(files, c)
		default:
			near := nearTests(c, tests)
			if len(near) == 0 {
				return nil, "no directory below the repo root holds tests for " + c
			}

			files = append(files, near...)
		}
	}

	if len(files) == 0 {
		return nil, "the diff selects no test file"
	}

	slices.Sort(files)

	return slices.Compact(files), ""
}

// nearTests walks up from changed's directory, never to the repo root, to the first one with tests under it.
func nearTests(changed string, tests []string) []string {
	dir := path.Dir(changed)

	if parts := strings.Split(dir, "/"); slices.Contains(parts, testsDir) {
		dir = path.Join(".", path.Join(parts[:slices.Index(parts, testsDir)]...))
	}

	for ; dir != "." && dir != "/"; dir = path.Dir(dir) {
		var under []string

		for _, t := range tests {
			if strings.HasPrefix(t, dir+"/") {
				under = append(under, t)
			}
		}

		if len(under) > 0 {
			return under
		}
	}

	return nil
}

// announcedFilter is diffFilter with its line printed.
func announcedFilter(ctx context.Context, who caller, w, target string, diffTests, vars []string) []string {
	filled, note := diffFilter(ctx, who, w, target, diffTests, vars)
	if note != "" {
		fmt.Println(note)
	}

	return filled
}

// diffFilter is the FILTER patrol fills for a part's checks of a diffTests target without a caller's FILTER, and the
// line saying how the tests run; both are empty when it does not apply.
func diffFilter(ctx context.Context, who caller, w, target string, diffTests, vars []string) (filled []string, note string) {
	if who.checks == 0 || !slices.Contains(diffTests, target) ||
		slices.ContainsFunc(vars, func(v string) bool { return strings.HasPrefix(v, filterVar) }) {
		return nil, ""
	}

	base, changed, tests, err := branchDiff(ctx, w)
	if err != nil {
		return nil, fullRunWhy + err.Error()
	}

	files, why := relatedTests(changed, tests)
	if why != "" {
		return nil, fullRunWhy + why
	}

	for _, f := range files {
		if err = safeTest(w, target, f); err != nil {
			return nil, fullRunWhy + err.Error()
		}
	}

	list := strings.Join(files, " ")

	return []string{filterVar + list}, fmt.Sprintf("patrol make: narrowed to %d test files of the diff from %.*s, "+
		"the full run is CI's: %s", len(files), shortBase, base, list)
}

// safeTest refuses a path the recipe, which expands FILTER unquoted, could read as anything but this one file.
func safeTest(w, target, f string) error {
	refused := fmt.Errorf("%w: %q", errUnsafeTest, f)
	if !filepath.IsLocal(f) || strings.HasPrefix(f, "-") {
		return refused
	}

	if info, err := os.Lstat(filepath.Join(w, f)); err != nil || !info.Mode().IsRegular() {
		return refused
	}

	if _, err := devkube.MakeTarget(w, target, []string{target}, []string{filterVar + f}); err != nil {
		return refused
	}

	return nil
}

// branchDiff is the merge-base of origin's default branch and HEAD, the paths that differ from it (uncommitted and
// untracked included) and the test files on disk.
func branchDiff(ctx context.Context, w string) (base string, changed, tests []string, err error) {
	if base, err = proc.Git(ctx, w, "merge-base", "refs/remotes/origin/HEAD", "HEAD"); err != nil {
		return "", nil, nil, fmt.Errorf("diff base: %w", err)
	}

	lists := [3][]string{}

	for i, args := range [][]string{
		{gitDiffVerb, "--name-only", "--no-renames", gitNUL, base, gitSep},
		{gitLsFiles, gitNUL, gitUntracked, gitNotExcluded},
		{gitLsFiles, gitNUL, "--cached", gitUntracked, gitNotExcluded},
	} {
		out, gerr := proc.Git(ctx, w, args...)
		if gerr != nil {
			return "", nil, nil, fmt.Errorf("diff: %w", gerr)
		}

		lists[i] = slices.DeleteFunc(strings.Split(out, "\x00"), func(p string) bool { return p == "" })
	}

	tests = slices.DeleteFunc(lists[2], func(p string) bool {
		if !jsTestRe.MatchString(p) {
			return true
		}

		_, serr := os.Lstat(filepath.Join(w, p))

		return errors.Is(serr, fs.ErrNotExist)
	})

	return base, slices.Concat(lists[0], lists[1]), tests, nil
}

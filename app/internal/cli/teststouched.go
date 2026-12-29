package cli

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/issueflow/checks"
	"patrol/internal/proc"
	"patrol/internal/touched"
)

// TestsCmd is `patrol tests`.
type TestsCmd struct {
	Touched TestsTouchedCmd `cmd:"" help:"for an issue's code step: the Go tests the worktree adds or changes since its merge-base with main, committed or not, one line per package under app/ with a -run pattern; a test that only moved to another file of its package is not listed; the repo-wide contract tests are listed too, changed or not"`
}

// TestsTouchedCmd is `patrol tests touched`.
type TestsTouchedCmd struct{}

// Run prints each package with the pattern of its new, changed and contract tests.
func (c *TestsTouchedCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := laneStepDir(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	if cerr := proc.CheckCommonDir(k.Context, lane, filepath.Join(a.Paths.Root, ".git")); cerr != nil {
		return cerr
	}

	base, err := proc.Git(k.Context, lane, "merge-base", mainRef, "HEAD")
	if err != nil {
		return err
	}

	pkgs, err := touched.Tests(k.Context, lane, base)
	if err != nil {
		return err
	}

	for _, p := range withContract(lane, pkgs) {
		fmt.Printf("%s\t^(%s)$\n", p.Pkg, strings.Join(p.Tests, "|"))
	}

	return nil
}

// withContract is pkgs joined with the lane's contract tests, one entry per package, both sorted.
func withContract(lane string, pkgs []touched.Pkg) []touched.Pkg {
	byDir := map[string][]string{}

	for _, p := range slices.Concat(pkgs, checks.ContractTests(lane)) {
		byDir[p.Pkg] = append(byDir[p.Pkg], p.Tests...)
	}

	out := make([]touched.Pkg, 0, len(byDir))

	for _, dir := range slices.Sorted(maps.Keys(byDir)) {
		slices.Sort(byDir[dir])
		out = append(out, touched.Pkg{Pkg: dir, Tests: slices.Compact(byDir[dir])})
	}

	return out
}

package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"patrol/internal/testoverlap"
)

// TestoverlapCmd is `testoverlap`.
type TestoverlapCmd struct {
	Package string `arg:"" help:"a Go package path under app/, such as ./internal/cli"`
}

var testoverlapPkgRe = regexp.MustCompile(`^\./[A-Za-z0-9_./-]+$`)

// testoverlapPkg refuses an argument that go could read as an option or that leaves app/.
func testoverlapPkg(p string) error {
	plain := strings.ReplaceAll(p, "...", "")
	if !testoverlapPkgRe.MatchString(plain) || strings.Contains(plain, "..") {
		return fmt.Errorf("%w: package %q must be ./PATH under app/", errUsage, p)
	}

	return nil
}

// Run lists the tests of the package in the issue coder's worktree whose coverage another test's covers.
func (c *TestoverlapCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	lane, err := laneStepDir(k.Context, a, k.caller())
	if err != nil {
		return laneExit(err)
	}

	if err = testoverlapPkg(c.Package); err != nil {
		return laneExit(err)
	}

	if terr := k.useHostEnv(k.Context); terr != nil {
		return terr
	}

	list, err := testoverlap.Run(k.Context, filepath.Join(lane, "app"), c.Package)
	if err != nil {
		return err
	}

	for _, cand := range list {
		fmt.Printf("%s\tcovered by\t%s\n", cand.Test, cand.Covered)
	}

	return nil
}

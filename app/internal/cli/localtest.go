package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/app"
	"patrol/internal/issueflow"
	"patrol/internal/localfeatures"
	"patrol/internal/localtest"
	"patrol/internal/proposal"
)

// LocalTestCmd is `localtest`.
type LocalTestCmd struct {
	Name    string `arg:"" help:"a local feature's name, as its config.yml key"`
	Pattern string `name:"run" help:"run only the tests matching this pattern"`
}

// localTestName refuses a name that is no single dir name or that go could read as an option.
func localTestName(n string) error {
	if n == "" || n == "." || strings.ContainsAny(n, `/\`) || strings.Contains(n, "..") || strings.HasPrefix(n, "-") {
		return fmt.Errorf("%w: feature %q must be one dir name", errUsage, n)
	}

	return nil
}

// localRows are the local features of the root's config.yml as it is now.
func localRows(a *app.App) ([]localfeatures.Row, error) {
	return localfeatures.ReadRows(filepath.Join(a.Paths.Root, proposal.ConfigFile), a.Manifest.Names())
}

// externalSources are the source dirs outside local/features of the enabled local features.
func externalSources(a *app.App) ([]string, error) {
	rows, err := localRows(a)
	if err != nil {
		return nil, err
	}

	var out []string

	for i := range rows {
		if rows[i].Enable && rows[i].External() {
			out = append(out, rows[i].Source(a.Paths.Root))
		}
	}

	return out, nil
}

// localSource is the dir of the live files of the local feature name: its config row's, the default one for no row.
func localSource(a *app.App, name string) (string, error) {
	rows, err := localRows(a)
	if err != nil {
		return "", err
	}

	row := localfeatures.Row{Name: name}
	if i := slices.IndexFunc(rows, func(r localfeatures.Row) bool { return r.Name == name }); i >= 0 {
		row = rows[i]
	}

	return row.Source(a.Paths.Root), nil
}

// Run tests the feature's proposed files over its live ones on the issue coder's worktree.
func (c *LocalTestCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	who := k.caller()

	lane, err := laneStepDir(k.Context, a, who)
	if err != nil {
		return laneExit(err)
	}

	if err = localTestName(c.Name); err != nil {
		return laneExit(err)
	}

	live, err := localSource(a, c.Name)
	if err != nil {
		return err
	}

	id, _ := coderItem(who.session)

	if terr := k.useHostEnv(k.Context); terr != nil {
		return terr
	}

	err = localtest.Run(k.Context, lane, live, issueflow.ProposedLocalDir(a.Paths.Work, id), c.Name, c.Pattern, os.Stdout)

	if ee, ok := errors.AsType[*localtest.ExitError](err); ok {
		return exitError{err, ee.Code}
	}

	return err
}

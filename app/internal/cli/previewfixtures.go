//go:build preview

package cli

import (
	"patrol/internal/app"
	"patrol/internal/features"
	"patrol/internal/patrol"
	"patrol/internal/roles"
	"patrol/internal/web"
)

// hasFixtures says this build holds the preview's fixtures.
const hasFixtures = true

// fixtureBoard is the fixture board and its desk.
func fixtureBoard() (func() web.Dashboard, web.Desk, error) {
	man, err := app.NewManifest()
	if err != nil {
		return nil, nil, err
	}

	tb, err := roles.New(man)
	if err != nil {
		return nil, nil, err
	}

	view, desk := web.Preview(tb, man, patrol.NewConfig(man).Areas)

	return view, desk, nil
}

// dumpBoard is the board and desk the dump d serves.
func dumpBoard(d *web.Dump) (func() web.Dashboard, web.Desk, error) {
	view, desk := web.DumpPreview(d)

	return view, desk, nil
}

// fixtureModules are the preview's page commands, board sections and config view.
func fixtureModules() ([]features.Command, []features.BoardSection, *web.ConfigView, error) {
	cmds, secs, err := app.PreviewModules()
	if err != nil {
		return nil, nil, nil, err
	}

	return cmds, secs, app.SampleView(), nil
}

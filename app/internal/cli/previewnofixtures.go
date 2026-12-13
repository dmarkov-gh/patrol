//go:build !preview

package cli

import (
	"errors"

	"patrol/internal/features"
	"patrol/internal/web"
)

// hasFixtures says this build holds the preview's fixtures.
const hasFixtures = false

var errNoFixtures = errors.New("preview: this build holds no fixtures; build with -tags preview")

func fixtureBoard() (func() web.Dashboard, web.Desk, error) { return nil, nil, errNoFixtures }

func dumpBoard(*web.Dump) (func() web.Dashboard, web.Desk, error) { return nil, nil, errNoFixtures }

func fixtureModules() ([]features.Command, []features.BoardSection, *web.ConfigView, error) {
	return nil, nil, nil, errNoFixtures
}

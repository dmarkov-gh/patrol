package dashboard_test

import (
	"patrol/internal/dashboard"
	"patrol/internal/featurelist"
)

//nolint:gochecknoinits // the internal tests read the built-in manifest
func init() {
	man, err := featurelist.Manifest(nil)
	if err != nil {
		panic(err)
	}

	dashboard.UseManifest(man)
}

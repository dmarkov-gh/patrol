package web_test

import (
	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/roles/rolestest"
	"patrol/internal/web"
)

//nolint:gochecknoinits // the internal tests read the built-in manifest
func init() {
	web.UseRoles(rolestest.Must())

	web.UseManifest(func() *features.Manifest {
		man, err := featurelist.Manifest(nil)
		if err != nil {
			panic(err)
		}

		return man
	})
}

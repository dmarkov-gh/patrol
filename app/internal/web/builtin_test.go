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

	var phone []string

	mods := featurelist.Declarations()
	for i := range mods {
		for _, c := range mods[i].Commands {
			if c.Page && c.Entries.Serves(features.EntryTailnet) {
				phone = append(phone, c.Name)
			}
		}
	}

	web.UsePhoneCommands(phone)
}

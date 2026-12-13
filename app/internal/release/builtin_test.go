package release_test

import (
	"patrol/internal/release"
	"patrol/internal/roles/rolestest"
)

//nolint:gochecknoinits // the table is handed over before the first test reads it
func init() { release.UseRoles(rolestest.Must()) }

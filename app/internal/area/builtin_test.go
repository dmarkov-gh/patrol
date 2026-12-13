package area_test

import (
	"patrol/internal/area"
	"patrol/internal/roles/rolestest"
)

//nolint:gochecknoinits // the table is handed over before the first test reads it
func init() { area.UseRoles(rolestest.Must()) }

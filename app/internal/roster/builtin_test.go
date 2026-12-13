package roster_test

import (
	"patrol/internal/roles/rolestest"
	"patrol/internal/roster"
)

//nolint:gochecknoinits // the table is handed over before the first test reads it
func init() { roster.UseRoles(rolestest.Must()) }

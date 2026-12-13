package sandboxset_test

import (
	"patrol/internal/roles/rolestest"
	"patrol/internal/sandboxset"
)

//nolint:gochecknoinits // the table is handed over before the first test reads it
func init() { sandboxset.UseRoles(rolestest.Must()) }

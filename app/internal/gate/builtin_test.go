package gate_test

import (
	"patrol/internal/gate"
	"patrol/internal/roles/rolestest"
)

//nolint:gochecknoinits // the table is handed over before the first test reads it
func init() { gate.UseRoles(rolestest.Must()) }

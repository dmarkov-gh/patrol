package session_test

import (
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
)

//nolint:gochecknoinits // the table is handed over before the first test reads it
func init() { session.UseRoles(rolestest.Must()) }

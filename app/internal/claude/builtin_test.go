package claude_test

import (
	"patrol/internal/claude"
	"patrol/internal/roles/rolestest"
)

//nolint:gochecknoinits // the table is handed over before the first test reads it
func init() { claude.UseRoles(rolestest.Must()) }

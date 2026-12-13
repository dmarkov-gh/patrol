package tasks_test

import (
	"patrol/internal/roles/rolestest"
	"patrol/internal/tasks"
)

//nolint:gochecknoinits // the table is handed over before the first test reads it
func init() { tasks.UseRoles(rolestest.Must()) }

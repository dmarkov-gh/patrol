package sandboxset

import "patrol/internal/roles"

var testRoles *roles.Table

// UseRoles hands the internal tests the compiled features' grant table, which this package's tests cannot import.
func UseRoles(tb *roles.Table) { testRoles = tb }

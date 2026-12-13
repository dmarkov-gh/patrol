package session

import "patrol/internal/roles"

var testRoles *roles.Table

// UseRoles hands the internal tests the compiled features' grant table, which this package's tests cannot import.
func UseRoles(tb *roles.Table) { testRoles = tb }

// testModels are the default models on the handed-over grant table.
func testModels() *Models { return NewModels().WithRoles(testRoles) }

// Package rolestest gives tests the grant table of the compiled features.
package rolestest

import (
	"sync"
	"testing"

	"patrol/internal/featurelist"
	"patrol/internal/roles"
)

var table = sync.OnceValues(func() (*roles.Table, error) { //nolint:gochecknoglobals // one table per test binary, frozen
	man, err := featurelist.Manifest(nil)
	if err != nil {
		return nil, err
	}

	return roles.New(man)
})

// Table is the grant table built from the compiled features, one per test binary.
func Table(tb testing.TB) *roles.Table {
	tb.Helper()

	t, err := table()
	if err != nil {
		tb.Fatal(err)
	}

	return t
}

// Must is Table for an init, which has no test: it panics when the table does not build.
func Must() *roles.Table {
	tb, err := table()
	if err != nil {
		panic(err)
	}

	return tb
}

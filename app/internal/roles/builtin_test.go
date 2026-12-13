package roles_test

import (
	"sync"
	"testing"

	"patrol/internal/featurelist"
	"patrol/internal/roles"
)

var builtinOnce = sync.OnceValues(func() (*roles.Table, error) {
	man, err := featurelist.Manifest(nil)
	if err != nil {
		return nil, err
	}

	roles.UseBuiltin(man)

	return roles.New(man)
})

//nolint:gochecknoinits // the internal tests read the manifest this hands over
func init() {
	if _, err := builtinOnce(); err != nil {
		panic(err)
	}
}

func builtinTable(t *testing.T) *roles.Table {
	t.Helper()

	tb, err := builtinOnce()
	if err != nil {
		t.Fatal(err)
	}

	return tb
}

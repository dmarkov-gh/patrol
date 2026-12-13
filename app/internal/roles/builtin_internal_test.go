package roles

import (
	"sync"
	"testing"

	"patrol/internal/features"
)

var (
	builtinMan  *features.Manifest
	builtinOnce sync.Once
	builtinTab  *Table
)

// UseBuiltin hands the internal tests the compiled features' manifest, which this package cannot import.
func UseBuiltin(man *features.Manifest) { builtinMan = man }

// builtinSet is a copy of the compiled features' rows.
func builtinSet(t *testing.T) features.Set {
	t.Helper()

	if builtinMan == nil {
		t.Fatal("no manifest handed over")
	}

	return builtinMan.Builtin()
}

// testTable is the grant table of the compiled features.
func testTable(t *testing.T) *Table {
	t.Helper()

	builtinOnce.Do(func() {
		var err error

		if builtinTab, err = New(builtinMan); err != nil {
			panic(err)
		}
	})

	return builtinTab
}

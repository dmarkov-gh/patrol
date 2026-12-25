package roles_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/area"
	"patrol/internal/repotest"
	"patrol/internal/roles"
)

const briefGoldenPath = "testdata/brief.golden.txt"

// areaRow is the area-run row of agent, its run output bounded by its built-in area.
func areaRow(t *testing.T, tb *roles.Table, agent string) *roles.Row {
	t.Helper()

	a, ok := area.Builtin().Get(agent)
	if !ok {
		t.Fatalf("no area %s", agent)
	}

	row := tb.For(agent, roles.Area)
	row.Outputs = a.BoundOutputs(row.Outputs, a.Scope != area.ScopePatrol)

	return row
}

func TestBriefGolden(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	tb := builtinTable(t)

	var b strings.Builder

	for _, c := range []struct {
		name string
		row  *roles.Row
	}{
		{"area renovator", areaRow(t, tb, "renovator")},
		{"leader steward", areaRow(t, tb, "steward")},
		{"step coder", tb.For("coder", roles.Step)},
		{"agent chat renovator", tb.For("renovator", roles.Session)},
		{"empty", &roles.Row{}},
	} {
		b.WriteString("=== " + c.name + "\n" + tb.Brief(c.row))
	}

	if flag.Lookup("update").Value.String() == "true" {
		if err := os.WriteFile(filepath.FromSlash(briefGoldenPath), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(filepath.FromSlash(briefGoldenPath))
	if err != nil {
		t.Fatal(err)
	}

	if b.String() != string(want) {
		t.Errorf("briefs differ from %s; rerun with -update:\n%s", briefGoldenPath, b.String())
	}
}

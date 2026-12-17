package patrol

import (
	"bytes"
	"encoding/json"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/area"
	"patrol/internal/features"
	"patrol/internal/roles/rolestest"
)

var updateSchema = flag.Bool("update", false, "rewrite testdata/schema.golden.json and testdata/prompts")

func TestAreaSchemaGolden(t *testing.T) {
	t.Parallel()

	got := map[string]json.RawMessage{}

	declared := testRegistry(t).Targets()

	areas := area.Builtin()
	for i := range areas {
		var targets []string
		for _, tg := range features.ProposableBy(declared, areas[i].Agent) {
			targets = append(targets, tg.ID)
		}

		got[areas[i].Agent] = json.RawMessage(areaSchema(rolestest.Must(), areas[i].Agent, &areas[i], nil, targets))
	}

	raw, err := json.MarshalIndent(got, "", "  ")
	noErr(t, err)

	path := filepath.Join("testdata", "schema.golden.json")
	if *updateSchema {
		noErr(t, os.WriteFile(path, append(raw, '\n'), 0o644))
	}

	data, err := os.ReadFile(path)
	noErr(t, err)

	want := map[string]json.RawMessage{}
	noErr(t, json.Unmarshal(data, &want))

	if g, w := slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)); !slices.Equal(g, w) {
		t.Fatalf("agents %v, golden %v", g, w)
	}

	for _, agent := range slices.Sorted(maps.Keys(want)) {
		var g, w any

		noErr(t, json.Unmarshal(got[agent], &g))
		noErr(t, json.Unmarshal(want[agent], &w))

		gotRow, err := json.Marshal(g)
		noErr(t, err)

		wantRow, err := json.Marshal(w)
		noErr(t, err)

		if !bytes.Equal(gotRow, wantRow) {
			t.Errorf("%s:\n got %s\nwant %s", agent, gotRow, wantRow)
		}
	}
}

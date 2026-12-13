package patrol

import (
	"context"
	"slices"
	"testing"

	"patrol/internal/featurelist"
	"patrol/internal/features"
)

// A feature the core knows nothing of registers through its module alone: its job starts before the loops and its
// command resolves, with no core file naming either.
func TestFixtureFeatureJoinsWithoutCoreEdit(t *testing.T) {
	t.Parallel()

	man := testManifest()

	if err := man.SetLocal(features.Set{"fixture": {What: "x", Jobs: []string{"fixture/tick"}}}); err != nil {
		t.Fatal(err)
	}

	mod := features.Module{
		Name: "fixture",
		Jobs: []features.Job{{
			ID: "fixture/tick", Class: features.JobClassLocal, Label: "Fixture tick",
			Run: func(context.Context) error { return nil },
		}},
		Commands: []features.Command{{Name: "fixture-ping", Run: func(context.Context, string) (bool, error) { return false, nil }}},
	}

	reg, err := Registry(man, append(featurelist.Declarations(), mod)...)
	if err != nil {
		t.Fatal(err)
	}

	jobs := reg.Jobs()

	at := slices.IndexFunc(jobs, func(j features.Job) bool { return j.ID == "fixture/tick" })
	if at < 0 || jobs[at+1].Class != features.JobClassLoop {
		t.Errorf("the fixture job is not the last before the loops: index %d of %d", at, len(jobs))
	}

	if _, ok := reg.Command("fixture-ping"); !ok {
		t.Error("the fixture command is not registered")
	}
}

package features_test

import (
	"errors"
	"slices"
	"testing"

	"patrol/internal/features"
)

func TestRowsOfAddsModuleJobs(t *testing.T) {
	t.Parallel()

	mod := features.Module{
		Name: "f", Feature: features.Feature{Jobs: []string{"a/script"}},
		Jobs: []features.Job{spec("tick", features.JobClassLocal)},
	}

	rows, err := features.RowsOf([]features.Module{mod})
	if err != nil {
		t.Fatal(err)
	}

	if got := rows["f"].Jobs; !slices.Equal(got, []string{"a/script", "tick"}) {
		t.Errorf("jobs = %v, want the row's then the module's", got)
	}

	mod.Feature.Jobs = []string{"tick"}

	if _, err := features.RowsOf([]features.Module{mod}); !errors.Is(err, features.ErrModule) {
		t.Errorf("a job in row and module: err = %v, want ErrModule", err)
	}
}

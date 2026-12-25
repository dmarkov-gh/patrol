package featurelist_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"patrol/internal/features"
	"patrol/internal/repotest"
)

// directNeeds are the needs a feature keeps although another need implies them: its behaviour reads that feature's state.
var directNeeds = map[string][]string{"reviews": {"os"}} // review intake pauses while the screen is locked

// redundantNeeds lists, sorted, each need a feature states that another of its needs already implies.
func redundantNeeds(set features.Set) []string {
	var faults []string

	reach := func(from string) map[string]bool {
		seen := map[string]bool{}

		var walk func(n string)

		walk = func(n string) {
			for _, m := range set[n].Needs {
				if !seen[m] {
					seen[m] = true

					walk(m)
				}
			}
		}
		walk(from)

		return seen
	}

	for _, name := range slices.Sorted(maps.Keys(set)) {
		for _, n := range set[name].Needs {
			for _, m := range set[name].Needs {
				if m != n && reach(m)[n] && !slices.Contains(directNeeds[name], n) {
					faults = append(faults, fmt.Sprintf("%s: need %q is implied by need %q", name, n, m))
				}
			}
		}
	}

	return faults
}

func TestNoRedundantNeeds(t *testing.T) {
	repotest.Contract(t)
	man := newManifest(t)
	t.Parallel()

	for _, fault := range redundantNeeds(man.Builtin()) {
		t.Error(fault)
	}

	set := features.Set{"a": {Needs: []string{"b", "c"}}, "b": {Needs: []string{"c"}}, "c": {}}
	if got := redundantNeeds(set); len(got) != 1 {
		t.Errorf("redundantNeeds = %q, want one fault", got)
	}
}

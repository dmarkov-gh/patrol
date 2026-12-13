package checkprofile

import "slices"

// medianGit is the per-key median of the runs that have counts, nil when none has; a key a run lacks counts as 0 there,
// and a key with a median of 0 is dropped.
func medianGit(runs []*gitCounts) *gitCounts {
	var counted []*gitCounts

	for _, r := range runs {
		if r != nil {
			counted = append(counted, r)
		}
	}

	if len(counted) == 0 {
		return nil
	}

	calls := make([]map[gitCall]int, len(counted))
	names := map[string]bool{}

	for i, r := range counted {
		calls[i] = r.calls

		for name := range r.tests {
			names[name] = true
		}
	}

	out := &gitCounts{tests: map[string]map[string]int{}, calls: medianCounts(calls)}

	for name := range names {
		byArg := make([]map[string]int, len(counted))
		for i, r := range counted {
			byArg[i] = r.tests[name]
		}

		if m := medianCounts(byArg); len(m) > 0 {
			out.tests[name] = m
		}
	}

	return out
}

// medianCounts rounds a half up.
func medianCounts[K comparable](runs []map[K]int) map[K]int {
	seen := map[K][]int{}

	for i, r := range runs {
		for k, n := range r {
			if seen[k] == nil {
				seen[k] = make([]int, len(runs))
			}

			seen[k][i] = n
		}
	}

	out := map[K]int{}

	for k, v := range seen {
		slices.Sort(v)

		if m := (v[(len(v)-1)/2] + v[len(v)/2] + 1) / pairMean; m > 0 {
			out[k] = m
		}
	}

	return out
}

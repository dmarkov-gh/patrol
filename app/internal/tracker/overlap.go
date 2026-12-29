package tracker

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// overlapCommon is the most other issues one shared path may have before it is common.
const overlapCommon = 5

// Overlap is another open issue that shares files with the asked ones.
type Overlap struct {
	ID    int64
	State State
	Taken bool
	Files []string
}

// Overlaps compares files with those of every other open issue not yet landed: taken ones first, then by id. A common
// path is dropped from untaken matches and counted in common.
func (s *Store) Overlaps(ctx context.Context, id int64, files []string) (matches []Overlap, common map[string]int, err error) {
	if len(files) == 0 {
		return nil, nil, nil
	}

	matches, err = s.sharing(ctx, id, files)
	if err != nil {
		return nil, nil, err
	}

	matches, common = collapse(matches)

	slices.SortStableFunc(matches, func(a, b Overlap) int {
		if a.Taken != b.Taken {
			if a.Taken {
				return -1
			}

			return 1
		}

		return cmp.Compare(a.ID, b.ID)
	})

	return matches, common, nil
}

// sharing is a match, by id, per other open issue not yet landed that shares a path.
func (s *Store) sharing(ctx context.Context, id int64, files []string) ([]Overlap, error) {
	states := slices.DeleteFunc(OpenStates(), func(st State) bool { return st == StateLanded })

	others, err := s.List(ctx, Filter{Kinds: []Kind{KindIssue}, States: states})
	if err != nil {
		return nil, err
	}

	var matches []Overlap

	for k := range others {
		o := &others[k]
		if o.ID == id {
			continue
		}

		steps, serr := s.Steps(ctx, o.ID, 0)
		if serr != nil {
			return nil, serr
		}

		if shared := sharedPaths(files, TouchedPaths(steps, o.Files)); len(shared) > 0 {
			matches = append(matches, Overlap{ID: o.ID, State: o.State, Taken: o.Attempt > 0, Files: shared})
		}
	}

	return matches, nil
}

// collapse drops each common path from the untaken matches, and a match left with none.
func collapse(matches []Overlap) (kept []Overlap, common map[string]int) {
	holders := map[string]int{}

	for _, m := range matches {
		for _, f := range m.Files {
			holders[f]++
		}
	}

	common = map[string]int{}

	for f, n := range holders {
		if n > overlapCommon {
			common[f] = n
		}
	}

	for k := range matches {
		if !matches[k].Taken {
			matches[k].Files = slices.DeleteFunc(matches[k].Files, func(f string) bool { return common[f] > 0 })
		}
	}

	return slices.DeleteFunc(matches, func(m Overlap) bool { return len(m.Files) == 0 }), common
}

// TouchedPaths is the files the newest done code step that recorded any changed, else PlannedPaths.
func TouchedPaths(steps []Step, groomFiles []string) []string {
	for k := range slices.Backward(steps) {
		st := &steps[k]
		if st.Step == StepCode && st.Result == ResDone && len(st.Output.Changed) > 0 {
			return st.Output.Changed
		}
	}

	return PlannedPaths(steps, groomFiles)
}

// lastDoneCode is the newest done code step, which a later blocked one does not hide; nil when none.
func lastDoneCode(steps []Step) *Step {
	for k := range slices.Backward(steps) {
		if steps[k].Step == StepCode && steps[k].Result == ResDone {
			return &steps[k]
		}
	}

	return nil
}

// sharedPaths is the paths both lists cover, the more specific of each pair, sorted.
func sharedPaths(a, b []string) []string {
	var out []string

	for _, x := range a {
		for _, y := range b {
			switch {
			case x == y, strings.HasSuffix(y, "/") && strings.HasPrefix(x, y):
				out = append(out, x)
			case strings.HasSuffix(x, "/") && strings.HasPrefix(y, x):
				out = append(out, y)
			}
		}
	}

	slices.Sort(out)

	return slices.Compact(out)
}

// OverlapText is a line per match, then one per common path; "" when there is neither.
func OverlapText(matches []Overlap, common map[string]int) string {
	var b strings.Builder

	for _, m := range matches {
		taken := ""
		if m.Taken {
			taken = ", taken"
		}

		fmt.Fprintf(&b, "- #%d (%s%s): %s\n", m.ID, m.State, taken, strings.Join(m.Files, ", "))
	}

	for _, f := range slices.Sorted(maps.Keys(common)) {
		fmt.Fprintf(&b, "- %s: common to %d issues, untaken ones not listed for it\n", f, common[f])
	}

	return strings.TrimRight(b.String(), "\n")
}

func briefOverlap(ctx context.Context, b *brief) error {
	if b.item.Kind != KindIssue {
		return nil
	}

	b.linef("before answering, run `scripts/patrol issue overlap %d PATH…` on every file of your fix or plan; "+
		"for an issue it names, weigh a dep on it or a merge with it", b.item.ID)

	matches, common, err := b.s.Overlaps(ctx, b.item.ID, TouchedPaths(b.steps, b.item.Files))
	if err != nil {
		return err
	}

	if text := OverlapText(matches, common); text != "" {
		b.linef("open issues with the same files:\n%s", text)
	}

	return nil
}

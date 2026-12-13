package land

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"testing"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// wordChecks holds a token as the checks do: a match no letter, digit or underscore touches.
type wordChecks struct{}

func (wordChecks) Batch(context.Context, *tracker.Item, string, []string, time.Duration) (tracker.End, []Broken) {
	return tracker.End{}, nil
}

func (wordChecks) QueueWarm(bool)           {}
func (wordChecks) Excerpts([]Broken) string { return "" }

func (wordChecks) HoldsToken(text, name string) bool {
	return regexp.MustCompile(`(^|[^\pL\pN_])` + regexp.QuoteMeta(name) + `($|[^\pL\pN_])`).MatchString(text)
}

func TestCulprits(t *testing.T) {
	t.Parallel()

	const (
		ownTest = "app/internal/a/a_test.go"
		file    = "app/internal/b/b.go"
		shared  = "app/internal/s/s_test.go"
	)

	r := &Land{checks: wordChecks{}}
	member := func(id int64, changed ...string) Member {
		return NewMember(&flow.Input{Item: tracker.Item{ID: id}, Changed: changed}, &flow.Decision{})
	}
	members := []Member{member(1, ownTest, shared), member(2, file, shared, "app/main.go")}
	flaky := map[string][]int64{"TestOthers": {9}, "TestMine": {2}}

	for name, c := range map[string]struct {
		test Broken
		want int64
	}{
		"own test file":          {Broken{File: ownTest}, 1},
		"full path":              {Broken{Text: "x_test.go:1: " + file + ":3"}, 2},
		"absolute path":          {Broken{Text: "/w/batch/" + file + ":3"}, 2},
		"without app/":           {Broken{Text: "internal/b/b.go pins"}, 2},
		"end of another path":    {Broken{Text: "ui/internal/b/b.go pins"}, 0},
		"longer name":            {Broken{Text: "internal/b/b.gox"}, 0},
		"bare file name":         {Broken{Text: "b.go:3 and main.go:4"}, 0},
		"shared test file":       {Broken{File: shared, Text: shared}, 0},
		"shared file, one named": {Broken{File: shared, Text: file}, 2},
		"two owners":             {Broken{Text: ownTest + " " + file}, 0},
		"another issue's flaky":  {Broken{Name: "TestOthers", File: ownTest}, 0},
		"the member's own flaky": {Broken{Name: "TestMine", File: file}, 2},
	} {
		got := slices.Collect(maps.Keys(r.culprits([]Broken{c.test}, members, flaky)))

		want := []int64{c.want}
		if c.want == 0 {
			want = nil
		}

		if !slices.Equal(got, want) {
			t.Errorf("%s: blamed %v, want %v", name, got, want)
		}
	}
}

func TestLandSubject(t *testing.T) {
	t.Parallel()

	code := func(result, subject string) tracker.Step {
		return tracker.Step{Step: tracker.StepCode, Result: result, Output: tracker.Output{Subject: subject}}
	}

	for _, tc := range []struct {
		name  string
		steps []tracker.Step
		want  string
	}{
		{"newest", []tracker.Step{code(tracker.ResDone, "Add feature"), code(tracker.ResDone, " Add remote ")}, "Add remote"},
		{"blank later skipped", []tracker.Step{code(tracker.ResDone, "Add feature"), code(tracker.ResDone, "  ")}, "Add feature"},
		{"unfinished skipped", []tracker.Step{code(tracker.ResDone, "Add feature"), code(tracker.ResFailed, "Broken")}, "Add feature"},
		{"other step skipped", []tracker.Step{{Step: tracker.StepReview, Result: tracker.ResDone, Output: tracker.Output{Subject: "Review"}}}, "Fix steward issue #7"},
		{"none", nil, "Fix steward issue #7"},
		{"only non-ASCII", []tracker.Step{code(tracker.ResDone, "Не включать фичу")}, "Fix steward issue #7"},
		{"non-ASCII later", []tracker.Step{code(tracker.ResDone, "Gate feature"), code(tracker.ResDone, "Не включать фичу")}, "Gate feature"},
	} {
		got, passed := Subject(&flow.Input{Item: tracker.Item{ID: 7}, Steps: tc.steps}, func(string) bool { return true })
		if got != tc.want || !passed {
			t.Errorf("%s: subject %q %t, want %q", tc.name, got, passed, tc.want)
		}
	}
}

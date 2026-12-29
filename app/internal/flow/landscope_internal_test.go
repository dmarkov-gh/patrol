package flow

import (
	"slices"
	"testing"

	"patrol/internal/tracker"
)

func TestStandingLandStillReloads(t *testing.T) {
	t.Parallel()

	h := landedThenResolved(&uiM).changed("ui/src/a.tsx", ".claude/a.md")
	h.in.LandStands, h.in.LandReload = true, true
	h.in.Approved = TapReasons(&h.in)

	h.step(tracker.StepChecks, tracker.ResPassed, &tracker.Output{})
	expect(t, h, "the new tree is reviewed", steps(tracker.StepReview))
	h.do(tracker.StepReview, tracker.ResClean)
	expect(t, h, "and its design checked", steps(tracker.StepDesign))
	h.do(tracker.StepDesign, tracker.ResClean)
	expect(t, h, "then it lands with the reload the user switched on", func(d Decision) bool { return d.Kind == Land && d.Reload })
}

func TestScopeCoversFilesOneToOne(t *testing.T) {
	t.Parallel()

	const first, second = "app/internal/store/migrations/20260101000000_x.sql", "app/internal/store/migrations/20260102000000_x.sql"

	patch := func(sum string) FilePatch {
		return FilePatch{Name: "app/internal/store/migrations/STAMP_x.sql", Sum: sum}
	}
	in := func(change func(in *Input)) *Input {
		h := issue(&small).changed(first).passed()
		h.in.Patches = map[string]FilePatch{first: patch("a")}
		h.in.Plain, h.in.PlainSums = []string{"~/a.yml"}, map[string]string{"~/a.yml": "1"}
		h.in.GateReplay = nil
		change(&h.in)

		return &h.in
	}
	asked := in(func(*Input) {})
	scope := ScopeOf(asked, TapReasons(asked))

	for name, c := range map[string]struct {
		change  func(in *Input)
		covered []string
		dropped int
	}{
		"as asked": {func(*Input) {}, []string{ReasonRisky, ReasonPlain}, 0},
		"a second migration of the same name and text": {func(in *Input) {
			in.Changed = []string{first, second}
			in.Patches[second] = patch("a")
		}, []string{ReasonPlain}, 0},
		"no patches read":                 {func(in *Input) { in.Patches = nil }, []string{ReasonPlain}, 1},
		"another file outside git":        {func(in *Input) { in.PlainSums["~/a.yml"] = "2" }, []string{ReasonRisky}, 0},
		"a file outside git withdrawn":    {func(in *Input) { in.Plain, in.PlainSums = nil, nil }, []string{ReasonRisky}, 1},
		"one that waits for its build":    {func(in *Input) { in.Plain = nil }, []string{ReasonRisky}, 0},
		"a migration out of the change":   {func(in *Input) { in.Changed, in.Patches = []string{"docs/a.md"}, nil }, []string{ReasonPlain}, 1},
		"a risky file no longer a reason": {func(in *Input) { in.Changed = []string{"docs/a.md"} }, []string{ReasonPlain}, 0},
	} {
		approved, dropped := scope.Covers(in(c.change))
		if !slices.Equal(reasonKinds(approved), c.covered) || len(dropped) != c.dropped {
			t.Errorf("%s: covers %v, dropped %q, want %v and %d dropped", name, reasonKinds(approved), dropped, c.covered, c.dropped)
		}
	}
}

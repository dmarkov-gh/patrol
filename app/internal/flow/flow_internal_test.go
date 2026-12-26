package flow

import (
	"cmp"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/contract"
	pathspkg "patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

const tree = "t1"

type hist struct {
	in   Input
	next int64
}

func issue(sh *tracker.Shape) *hist {
	i := tracker.Item{ID: 1, Kind: tracker.KindIssue, State: tracker.StateWorking, Size: tracker.SizeM, Shape: *sh}

	return &hist{in: Input{Item: i, Tree: tree, GateReplay: &tracker.GateReplay{Tree: tree, Judged: 1}}}
}

func (h *hist) changed(files ...string) *hist {
	h.in.Changed = files

	return h
}

// step appends an ended step on the current tree.
func (h *hist) step(step, result string, out *tracker.Output) *hist {
	h.next++
	h.in.Steps = append(h.in.Steps, tracker.Step{ID: h.next, Step: step, Result: result, Output: *out, Tree: h.in.Tree, Base: h.in.Base,
		Started: h.next * 10, Ended: h.next*10 + 1})

	if step == tracker.StepGroom && result == tracker.ResGroomed {
		g := h.in.Steps[len(h.in.Steps)-1]
		h.in.Groom = &g
	}

	return h
}

func (h *hist) do(step, result string) *hist { return h.step(step, result, &tracker.Output{}) }

func (h *hist) blockers() *hist {
	return h.step(tracker.StepReview, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "nil deref"}}})
}

func (h *hist) nits(step string) *hist {
	return h.step(step, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityNit, Text: "wrap"}}})
}

// quickPassed is a passed quick checks round on the current tree.
func (h *hist) quickPassed() *hist {
	return h.step(tracker.StepChecks, tracker.ResPassed, &tracker.Output{Quick: true})
}

func (h *hist) passed() *hist {
	return h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
}

// asked puts an ask on the last step, answered with key when key is set.
func (h *hist) asked(options []tracker.Option, key string) *hist {
	last := h.in.Steps[len(h.in.Steps)-1]
	a := tracker.Ask{ID: int64(len(h.in.Asks) + 1), Step: last.ID, Options: options}

	if key != "" {
		a.Answered, a.AnswerKey = last.Ended+1, key
	}

	h.in.Asks = append(h.in.Asks, a)

	return h
}

// legacyOptions is what an ask saved before the Change key became Rework holds.
func legacyOptions(opts []tracker.Option) []tracker.Option {
	out := slices.Clone(opts)
	for i := range out {
		if out[i].Key == keyRework {
			out[i].Key = "Change"
		}
	}

	return out
}

var (
	small  = tracker.Shape{Review: tracker.ReviewSonnet, Rounds: 1, Design: tracker.DesignNone, Land: tracker.LandAuto}
	medium = tracker.Shape{Plan: true, Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignNone, Land: tracker.LandAuto}
	uiM    = tracker.Shape{Plan: true, Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignCheck, Land: tracker.LandAuto}
	major  = tracker.Shape{Plan: true, Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignMockup, Land: tracker.LandAuto}
	prose  = tracker.Shape{Review: tracker.ReviewNone, Design: tracker.DesignNone, Land: tracker.LandAuto}
)

func launches(step string) Decision { return Decision{Kind: Launch, Step: step} }

func TestNext(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		h    *hist
		want Decision
	}{
		{"S starts coding", issue(&small), launches(tracker.StepCode)},
		{"M starts planning", issue(&medium), launches(tracker.StepPlan)},
		{"plan then code", issue(&medium).do(tracker.StepPlan, tracker.ResPlan), launches(tracker.StepCode)},
		{"code then review", issue(&small).do(tracker.StepCode, tracker.ResDone), launches(tracker.StepReview)},
		{"prose code then checks", issue(&prose).do(tracker.StepCode, tracker.ResDone), launches(tracker.StepChecks)},
		{"checks then review", issue(&small).passed(), launches(tracker.StepReview)},
		{"clean review lands", issue(&small).passed().do(tracker.StepReview, tracker.ResClean), Decision{Kind: Land}},
		{"prose skips review", issue(&prose).passed(), Decision{Kind: Land}},
		{"failed checks recode", issue(&small).do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed),
			launches(tracker.StepCode)},
		{"blockers recode", issue(&medium).passed().blockers(), launches(tracker.StepCode)},
		{"blockers at the cap go to the lead", issue(&medium).passed().blockers().passed().blockers(),
			launches(tracker.StepGroom)},
		{"nits never recode", issue(&small).passed().nits(tracker.StepReview), Decision{Kind: Land}},
		{"a question goes to the steward", issue(&small).do(tracker.StepCode, tracker.ResQuestion), Decision{Kind: Leader}},
		{"an open plan goes to the steward", issue(&medium).do(tracker.StepPlan, tracker.ResOpen), Decision{Kind: Leader}},
		{"a retired sage step goes to the steward", issue(&small).do(tracker.StepCode, tracker.ResQuestion).do("sage", "decision"),
			Decision{Kind: Leader}},
		{"a lost step reruns once", issue(&small).do(tracker.StepCode, tracker.ResLost), launches(tracker.StepCode)},
		{"blocked coder goes to the steward", issue(&small).do(tracker.StepCode, tracker.ResBlocked), Decision{Kind: Leader}},
		{"a wontfix plan asks", issue(&medium).do(tracker.StepPlan, tracker.ResWontfix), Decision{Kind: AskUser}},
		{"a dropped wontfix closes", issue(&medium).do(tracker.StepPlan, tracker.ResWontfix).asked(wontfixOptions(), "Close"),
			Decision{Kind: Drop}},
		{"protected files ask", issue(&small).changed(".claude/agents/coder.md").passed().do(tracker.StepReview, tracker.ResClean),
			Decision{Kind: AskUser}},
		{"an unmet done-when goes to the leader", issue(&prose).step(tracker.StepCode, tracker.ResDone, &tracker.Output{Unmet: []string{"fresh clone"}}).
			do(tracker.StepChecks, tracker.ResPassed), Decision{Kind: Leader}},
	} {
		if got := Next(&c.h.in); got.Kind != c.want.Kind || got.Step != c.want.Step {
			t.Errorf("%s: %+v, want %s %s", c.name, got, c.want.Kind, c.want.Step)
		}
	}
}

func TestRaisedReviewForCodeFiles(t *testing.T) {
	t.Parallel()

	code := func() *hist { return issue(&prose).changed("docs/a.md", "app/x.go").passed() }

	h := code()
	expect(t, h, "a code file is reviewed", func(d Decision) bool {
		return d.Kind == Launch && d.Step == tracker.StepReview && d.Tier.Model == tracker.ReviewSonnet
	})

	if landable(&h.in) == "" {
		t.Fatal("landable without a review")
	}

	lands := func(d Decision) bool { return d.Kind == Land }
	expect(t, h.do(tracker.StepReview, tracker.ResClean), "a clean review lands", lands)

	skipped := code()
	skipped.in.Item.Extra.Skips = map[string]string{tracker.StepReview: "skipped"}
	expect(t, skipped, "a skipped review lands", lands)
	expect(t, issue(&prose).changed("docs/a.md").passed(), "prose lands", lands)
}

func TestDesignLines(t *testing.T) {
	t.Parallel()

	code := func(unmet, design []string) *hist {
		return issue(&uiM).changed("ui/src/a.tsx").
			step(tracker.StepCode, tracker.ResDone, &tracker.Output{Unmet: unmet, DesignLines: design}).
			do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean)
	}

	landed := code(nil, []string{"tone"}).do(tracker.StepDesign, tracker.ResClean)
	if got := Next(&landed.in); got.Kind == Leader {
		t.Fatalf("design line after a clean design: %+v", got)
	}

	open := code(nil, []string{"tone"}).step(tracker.StepDesign, tracker.ResFindings,
		&tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "clipped"}}})
	if got := unmetOf(&open.in); !slices.Equal(got, []string{"tone"}) {
		t.Fatalf("design line without a clean design: %v", got)
	}

	notes := notesOf(&open.in)
	has := func(text string) bool {
		return slices.ContainsFunc(notes, func(f contract.Finding) bool { return f.Text == text })
	}

	if !has("not checked: tone") || has("not met: tone") {
		t.Fatalf("notes of an unchecked design line: %+v", notes)
	}

	code1 := code([]string{"fresh clone"}, []string{"tone"}).do(tracker.StepDesign, tracker.ResClean)

	got := Next(&code1.in)
	if got.Kind != Leader || !strings.Contains(got.Reason, "fresh clone") || strings.Contains(got.Reason, "tone") {
		t.Fatalf("unmet line after a clean design: %+v", got)
	}

	lines := &tracker.Output{DesignLines: []string{"tone"}}
	blocked := &tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "clipped"}}}
	plain := issue(&small).changed("app/x.go").step(tracker.StepCode, tracker.ResDone, lines).
		do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean)
	expect(t, plain, "design lines without a ui file launch design", steps(tracker.StepDesign))

	plain.do(tracker.StepDesign, tracker.ResClean)
	expect(t, plain, "a clean round meets them", func(d Decision) bool { return d.Kind == Land })

	fixed := issue(&small).changed("app/x.go").step(tracker.StepCode, tracker.ResDone, lines).
		do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean).
		step(tracker.StepDesign, tracker.ResFindings, blocked)
	fixed.in.Tree = "t2"
	fixed.passed().do(tracker.StepReview, tracker.ResClean)
	expect(t, fixed, "open design blockers rerun design", steps(tracker.StepDesign))

	carried := code(nil, []string{"tone"}).do(tracker.StepDesign, tracker.ResClean)
	carried.in.Tree, carried.in.Carried = "t2", true

	skipped := code(nil, []string{"tone"})
	skipped.in.Item.Extra.Skips = map[string]string{tracker.StepDesign: "looked at it"}

	for name, h := range map[string]*hist{"carried Land": carried, "skipped design": skipped} {
		if got := unmetOf(&h.in); len(got) != 0 {
			t.Errorf("%s: unmet %v", name, got)
		}
	}
}

func TestTapReasons(t *testing.T) {
	t.Parallel()

	tap := small
	tap.Land = tracker.LandTap
	drift := tracker.GateReplay{NewlyAllowed: []tracker.GateDrift{{Command: "scripts/patrol issue drop 4", Was: "deny", Now: "allow"}}}
	failed := tracker.GateReplay{Error: "build failed"}

	for _, c := range []struct {
		name string
		h    *hist
		want []string
	}{
		{"none", issue(&small).passed(), []string{}},
		{"protected", issue(&small).changed("app/x.go", ".claude/a.md").passed(), []string{ReasonProtected}},
		{"risky", issue(&small).changed("app/x.go", "app/internal/gate/policy.go").passed(), []string{ReasonRisky, ReasonGateReplay}},
		{"gate diff, no drift", issue(&small).changed("app/internal/gate/x_test.go", "app/internal/gate/x.go").passed(),
			[]string{ReasonRisky, ReasonGateReplay}},
		{"a feature diff, no drift", issue(&small).changed("app/features/issues/issues.go").passed(), []string{}},
		{"a feature diff, nothing judged",
			issue(&small).changed("app/features/issues/issues.go").replayed(&tracker.GateReplay{}).passed(), []string{ReasonGateReplay}},
		{"a grant change, no drift",
			issue(&small).changed("app/features/issues/issues.go", "app/internal/roles/testdata/resolved.golden.json").passed(),
			[]string{ReasonRisky}},
		{"the golden alone", issue(&small).changed("app/internal/roles/testdata/resolved.golden.json").passed(), []string{}},
		{"grants diff, newly allowed", issue(&small).changed("app/features/issues/issues.go").replayed(&drift).passed(),
			[]string{ReasonGateReplay}},
		{"sandboxset diff, failed", issue(&small).changed("app/internal/sandboxset/x.go").replayed(&failed).passed(),
			[]string{ReasonRisky, ReasonGateReplay}},
		{"docs diff, drift", issue(&small).changed("docs/a.md").replayed(&drift).passed(), []string{}},
		{"land tap alone lands", issue(&tap).passed(), []string{}},
		{"mockup", issue(&major).passed(), []string{ReasonMockup}},
		{"unmet is the leader's", issue(&small).step(tracker.StepCode, tracker.ResDone, &tracker.Output{Unmet: []string{"x"}}), []string{}},
		{"removed", issue(&small).step(tracker.StepCode, tracker.ResDone, &tracker.Output{Removed: []string{"y"}}),
			[]string{ReasonRemoved}},
	} {
		got := TapReasons(&c.h.in)
		kinds := make([]string, 0, len(got))

		for _, r := range got {
			kinds = append(kinds, r.Kind)
		}

		if !slices.Equal(kinds, c.want) {
			t.Errorf("%s: %v, want %v", c.name, kinds, c.want)
		}
	}

	h := issue(&small).changed("app/x.go", ".claude/a.md").passed()
	if got := TapReasons(&h.in); len(got) != 1 || !slices.Equal(got[0].Items, []string{".claude/a.md"}) {
		t.Errorf("protected paths: %+v", got)
	}

	const pin = "app/internal/session/x_internal_test.go"

	stopped := issue(&small).changed(pin).passed()
	stopped.in.Stops = []string{pin}

	if got := TapReasons(&stopped.in); len(got) != 1 || got[0].Kind != ReasonRisky || !slices.Equal(got[0].Items, []string{pin}) {
		t.Errorf("a changed test stop: %+v", got)
	}
}

// replayed gives the change the gate replay g of its tree; nil leaves it pending.
func (h *hist) replayed(g *tracker.GateReplay) *hist {
	h.in.GateReplay = nil

	if g != nil {
		r := *g
		r.Tree = h.in.Tree
		h.in.GateReplay = &r
	}

	return h
}

func reasonKinds(rs []Reason) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Kind)
	}

	return out
}

func TestGateReplayPending(t *testing.T) {
	t.Parallel()

	const file = "app/features/issues/issues.go"

	pending := issue(&small).changed(file).replayed(nil).passed().do(tracker.StepReview, tracker.ResClean)
	if d := Next(&pending.in); d.Kind != Hold || d.Reason != ReasonReplayRuns {
		t.Fatalf("a pending replay: %+v", d)
	}

	stale := issue(&small).changed(file).replayed(nil).do(tracker.StepCode, tracker.ResDone).
		do(tracker.StepReview, tracker.ResClean)
	if d := Next(&stale.in); d.Kind != Hold || d.Reason != ReasonReplayRuns {
		t.Fatalf("no checks before a pending replay ends: %+v", d)
	}

	stale.in.GateReplay = &tracker.GateReplay{Tree: tree, Judged: 1}
	if !Passed(&stale.in) {
		t.Fatal("review and replay pass without checks")
	}

	behind := issue(&small).changed(file).replayed(nil).passed().do(tracker.StepReview, tracker.ResClean)
	behind.in.Behind = true

	if d := Next(&behind.in); d.Kind != Launch || d.Step != tracker.StepChecks || !d.Refresh || d.Queued {
		t.Fatalf("a pending replay behind main: %+v", d)
	}

	answered := issue(&small).changed(file).replayed(nil).passed().do(tracker.StepReview, tracker.ResClean).
		asked(finalOptions(false, false, false), keyLand)
	if d := Next(&answered.in); d.Kind != Hold || d.Reason != ReasonReplayRuns {
		t.Fatalf("a Land answer with a pending replay: %+v", d)
	}

	for _, files := range [][]string{{"docs/a.md"}, {"app/internal/x/x_test.go", "app/internal/x/testdata/a.json"}} {
		h := issue(&small).changed(files...).replayed(nil).passed().do(tracker.StepReview, tracker.ResClean)
		if ReplayPending(&h.in) || Next(&h.in).Kind != Land {
			t.Errorf("%q: pending %t, %+v", files, ReplayPending(&h.in), Next(&h.in))
		}
	}

	if d := Next(&issue(&small).changed(file).passed().do(tracker.StepReview, tracker.ResClean).in); d.Kind != Land {
		t.Errorf("a feature diff with no drift: %+v", d)
	}
}

func TestGateReplayAsk(t *testing.T) {
	t.Parallel()

	many := tracker.GateReplay{Judged: 30, Skipped: 2, Commit: "abc", NewlyAllowed: []tracker.GateDrift{
		{Command: "git status", Was: "deny"}, {Command: "git log", Was: "deny", Now: "allow"},
	}}
	for i := range gateReplayListMax + 3 {
		many.NewlyRefused = append(many.NewlyRefused, tracker.GateDrift{Command: fmt.Sprintf("cmd %d", i), Was: "allow", Now: "deny"})
	}

	h := issue(&small).changed("app/internal/gate/x.go").replayed(&many).passed().do(tracker.StepReview, tracker.ResClean)
	d := Next(&h.in)
	i := slices.IndexFunc(d.Ask.Reasons, func(r Reason) bool { return r.Kind == ReasonGateReplay })

	if d.Kind != AskUser || i < 0 {
		t.Fatalf("a gate diff: %+v", d)
	}

	items := d.Ask.Reasons[i].Items
	for _, want := range []string{
		"newly allowed: 2", "`git status` (was deny, now rules)", "`git log` (was deny)", "newly refused: 23", "and 3 more",
		"30 recent calls judged, 2 skipped",
	} {
		if !slices.ContainsFunc(items, func(it string) bool { return strings.HasPrefix(it, want) }) {
			t.Errorf("items lack %q: %q", want, items)
		}
	}

	if slices.ContainsFunc(items, func(it string) bool { return strings.Contains(it, "cmd 20") }) {
		t.Errorf("items list more than %d commands: %q", gateReplayListMax, items)
	}

	h.in.Approved = d.Ask.Reasons
	if got := Next(&h.in); got.Kind != Land {
		t.Fatalf("the approved replay of the tree: %+v", got)
	}

	h.in.Tree = "t9"
	h.replayed(&many)
	h.do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean)

	if got := Next(&h.in); got.Kind != AskUser {
		t.Fatalf("an approval of another tree's replay lands: %+v", got)
	}
}

func TestTapReasonsReload(t *testing.T) {
	t.Parallel()

	reload := small
	reload.Reload = true

	h := issue(&reload).passed().do(tracker.StepReview, tracker.ResClean)
	if got := TapReasons(&h.in); len(got) != 1 || got[0].Kind != ReasonReload {
		t.Fatalf("reasons %+v, want the reload reason alone", got)
	}

	if got := Next(&h.in); got.Kind != AskUser {
		t.Fatalf("a reload issue does not land alone: %+v", got)
	}
}

// landToggle is the reload switch of the ask h reaches, nil when it has none.
func landToggle(t *testing.T, h *hist) *tracker.Option {
	t.Helper()

	ask := Next(&h.in)
	if ask.Kind != AskUser || ask.Ask == nil {
		t.Fatalf("the issue does not ask: %+v", ask)
	}

	i := slices.IndexFunc(ask.Ask.Options, func(o tracker.Option) bool { return o.Key == KeyLandReload })
	if i < 0 {
		return nil
	}

	if o := ask.Ask.Options; i != 1 || o[0].Key != keyLand || !o[i].Switch {
		t.Fatalf("the switch %d in %+v", i, o)
	}

	return &ask.Ask.Options[i]
}

func TestFinalOptionsLandReload(t *testing.T) {
	t.Parallel()

	reload := small
	reload.Reload = true

	if got := landToggle(t, issue(&reload).passed().do(tracker.StepReview, tracker.ResClean)); got == nil || !got.On {
		t.Errorf("a reload issue's toggle: %+v, want it on", got)
	}

	app := issue(&small).changed("app/x.go", ".claude/a.md").passed().do(tracker.StepReview, tracker.ResClean)
	if got := landToggle(t, app); got == nil || got.On {
		t.Errorf("an app/ change's toggle: %+v, want it off", got)
	}

	docs := issue(&small).changed("docs/x.md", ".claude/a.md").passed().do(tracker.StepReview, tracker.ResClean)
	if got := landToggle(t, docs); got != nil {
		t.Errorf("a docs/ change offers the toggle: %+v", got)
	}

	for key, want := range map[string]bool{"Land": false, KeyLandReload: true} {
		h := issue(&reload).passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(true, true, false), key)

		if got := Next(&h.in); got.Kind != Land || got.Reload != want {
			t.Errorf("%s answered: %+v, want a Land with reload %v", key, got, want)
		}
	}
}

const migrationFile = "app/internal/store/migrations/20000101000000_probe.sql"

func TestLandOptionsMigrationRequiresReload(t *testing.T) {
	t.Parallel()

	added := issue(&small).changed(migrationFile, ".claude/a.md").passed().do(tracker.StepReview, tracker.ResClean)
	if got := landToggle(t, added); got == nil || !got.On || !got.Required {
		t.Errorf("a migration's toggle: %+v, want a required switch that is on", got)
	}

	app := issue(&small).changed("app/internal/store/store.go", ".claude/a.md").passed().do(tracker.StepReview, tracker.ResClean)
	if got := landToggle(t, app); got == nil || got.On || got.Required {
		t.Errorf("a change without a migration: %+v, want an optional switch that is off", got)
	}
}

func TestIssueFinishMigrationLandReloads(t *testing.T) {
	t.Parallel()

	for file, want := range map[string]bool{migrationFile: true, "app/internal/store/store.go": false} {
		h := issue(&small).changed(file).passed().do(tracker.StepReview, tracker.ResClean)
		h.in.Approved = TapReasons(&h.in)

		if got := Next(&h.in); got.Kind != Land || got.Reload != want {
			t.Errorf("%s: %+v, want a Land with reload %v", file, got, want)
		}
	}
}

func TestLandOptionsRequiredReload(t *testing.T) {
	t.Parallel()

	reload := small
	reload.Reload = true

	got := landToggle(t, issue(&reload).passed().do(tracker.StepReview, tracker.ResClean))
	if got == nil || !got.Switch || !got.On || !got.Required {
		t.Errorf("a reload issue's toggle: %+v, want a required switch that is on", got)
	}

	app := issue(&small).changed("app/x.go", ".claude/a.md").passed().do(tracker.StepReview, tracker.ResClean)
	if got := landToggle(t, app); got == nil || !got.Switch || got.On || got.Required {
		t.Errorf("an app/ change's toggle: %+v, want an optional switch that is off", got)
	}

	docs := issue(&small).changed("docs/x.md", ".claude/a.md").passed().do(tracker.StepReview, tracker.ResClean)
	if got := landToggle(t, docs); got != nil {
		t.Errorf("a docs/ change offers the toggle: %+v", got)
	}
}

func removing(items ...string) *tracker.Output { return &tracker.Output{Removed: items} }

func itemsOf(in *Input, kind string) []string {
	for _, r := range TapReasons(in) {
		if r.Kind == kind {
			return r.Items
		}
	}

	return nil
}

func TestTapReasonsRemovalFixedLater(t *testing.T) {
	t.Parallel()

	h := issue(&small).step(tracker.StepCode, tracker.ResDone, removing()).
		step(tracker.StepReview, tracker.ResFindings, removing("crew rule", "banter rule")).
		step(tracker.StepReview, tracker.ResClean, removing()).
		step(tracker.StepCode, tracker.ResDone, removing("one phrase"))

	if got := itemsOf(&h.in, ReasonRemoved); !slices.Equal(got, []string{"one phrase"}) {
		t.Errorf("removed %v", got)
	}

	if got := itemsOf(&h.in, ReasonUnasked); got != nil {
		t.Errorf("unasked %v", got)
	}
}

func TestTapReasonsRemovalRepeated(t *testing.T) {
	t.Parallel()

	h := issue(&small).step(tracker.StepCode, tracker.ResDone, removing("old check")).
		step(tracker.StepReview, tracker.ResFindings, removing()).
		step(tracker.StepCode, tracker.ResDone, removing("old check"))

	if got := itemsOf(&h.in, ReasonRemoved); !slices.Equal(got, []string{"old check"}) {
		t.Errorf("removed %v", got)
	}
}

func TestRemovedOfIgnoresBlockedRound(t *testing.T) {
	t.Parallel()

	h := issue(&small).step(tracker.StepCode, tracker.ResDone, removing("old check")).
		step(tracker.StepCode, tracker.ResBlocked, removing("blocked item")).
		step(tracker.StepCode, tracker.ResQuestion, removing("asked item"))

	if got := RemovedOf(&h.in); !slices.Equal(got, []string{"old check"}) {
		t.Errorf("removed %v", got)
	}

	if got := RemovedOf(&issue(&small).do(tracker.StepCode, tracker.ResBlocked).in); got != nil {
		t.Errorf("no done round: %v", got)
	}
}

func TestUnaskedOfDroppedAfterCode(t *testing.T) {
	t.Parallel()

	h := issue(&small).do(tracker.StepCode, tracker.ResDone).
		step(tracker.StepReview, tracker.ResFindings, removing("dropped rule"))

	if got := UnaskedOf(&h.in); !slices.Equal(got, []string{"dropped rule"}) {
		t.Errorf("before the fix %v", got)
	}

	h.do(tracker.StepCode, tracker.ResBlocked)

	if got := UnaskedOf(&h.in); !slices.Equal(got, []string{"dropped rule"}) {
		t.Errorf("after a blocked round %v", got)
	}

	h.do(tracker.StepCode, tracker.ResDone)

	if got := UnaskedOf(&h.in); got != nil {
		t.Errorf("after a done round %v", got)
	}
}

func TestTapReasonsUnaskedAndRemoved(t *testing.T) {
	t.Parallel()

	h := issue(&small).step(tracker.StepCode, tracker.ResDone, removing("both", "coder only")).
		step(tracker.StepReview, tracker.ResFindings, removing("both", "reviewer only"))

	reasons := TapReasons(&h.in)
	kinds := make([]string, 0, len(reasons))

	for _, r := range reasons {
		kinds = append(kinds, r.Kind)
	}

	if !slices.Equal(kinds, []string{ReasonUnasked, ReasonRemoved}) {
		t.Errorf("kinds %v", kinds)
	}

	if got := itemsOf(&h.in, ReasonUnasked); !slices.Equal(got, []string{"both", "reviewer only"}) {
		t.Errorf("unasked %v", got)
	}

	if got := itemsOf(&h.in, ReasonRemoved); !slices.Equal(got, []string{"coder only"}) {
		t.Errorf("removed %v", got)
	}

	if got := TapReasons(&issue(&small).step(tracker.StepCode, tracker.ResDone, removing()).in); len(got) != 0 {
		t.Errorf("empty list: %+v", got)
	}
}

func TestNextPerKind(t *testing.T) {
	t.Parallel()

	h := issue(&tracker.Shape{})
	h.in.Item.Kind = ""

	if d := Next(&h.in); d.Kind != Hold {
		t.Errorf("no kind: %+v, want hold", d)
	}

	if d := Next(&review(tracker.LevelReview).in); d.Kind != Launch || d.Step != tracker.StepReview {
		t.Errorf("review: %+v, want review", d)
	}

	if d := Next(&issue(&tracker.Shape{}).in); d.Kind != Launch || d.Step != tracker.StepCode {
		t.Errorf("issue: %+v, want code", d)
	}

	if d := Next(&part(&tracker.Shape{}).in); d.Kind != Launch || d.Step != tracker.StepCode {
		t.Errorf("part: %+v, want code", d)
	}
}

func TestNextHolds(t *testing.T) {
	t.Parallel()

	running := issue(&small)
	running.in.Steps = []tracker.Step{{ID: 1, Step: tracker.StepCode}}

	commented := issue(&small).do(tracker.StepCode, tracker.ResDone)
	commented.in.Unanswered = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, Body: "why?"}}

	for name, c := range map[string]struct {
		h    *hist
		want string
	}{
		"a running step holds":        {running, Hold},
		"an unanswered ask holds":     {issue(&small).passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), ""), Hold},
		"a user comment is steward's": {commented, Leader},
		"lost twice is steward's":     {issue(&small).do(tracker.StepCode, tracker.ResLost).do(tracker.StepCode, tracker.ResLost), Leader},
		"stopped is steward's":        {issue(&small).do(tracker.StepCode, tracker.ResStopped), Leader},
		"three failed checks": {issue(&small).do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed).
			do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed).
			do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed), Leader},
	} {
		if got := Next(&c.h.in); got.Kind != c.want {
			t.Errorf("%s: %+v, want %s", name, got, c.want)
		}
	}
}

func TestCommentOnAnIdleReviewOrPart(t *testing.T) {
	t.Parallel()

	comment := []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, Body: "why?"}}
	idle := map[string]tracker.State{"new": tracker.StateNew, "waiting": tracker.StateWaiting}

	for _, kind := range []string{"review", "part"} {
		for name, state := range idle {
			build := func() *hist {
				h := review("")
				if kind == "part" {
					h = part(&partS)
				}

				h.in.Item.State = state

				return h
			}

			held := build()
			if got := Next(&held.in); got.Kind != Hold {
				t.Errorf("%s %s without a comment: %+v, want Hold", name, kind, got)
			}

			commented := build()
			commented.in.Unanswered = comment

			if got := Next(&commented.in); got.Kind != Leader || got.Reason != reasonComment {
				t.Errorf("%s %s with a comment: %+v, want the leader", name, kind, got)
			}

			open := build()
			open.in.Unanswered = comment
			open.in.Steps = []tracker.Step{{ID: 1, Step: tracker.StepReview}}

			if got := Next(&open.in); got.Kind != Hold {
				t.Errorf("%s %s with an open step: %+v, want Hold first", name, kind, got)
			}
		}
	}
}

// #968: a major UI change shows its mockup before code and its result after the design check.
func expect(t *testing.T, h *hist, what string, ok func(Decision) bool) {
	t.Helper()

	if got := Next(&h.in); !ok(got) {
		t.Fatalf("%s: %+v", what, got)
	}
}

func steps(step string) func(Decision) bool { return func(d Decision) bool { return d.Step == step } }

func asks(kind string) func(Decision) bool {
	return func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == kind && d.Ask.Shots }
}

func TestMockupFirst(t *testing.T) {
	t.Parallel()

	h := issue(&major).changed("ui/src/hero.tsx").do(tracker.StepPlan, tracker.ResPlan)
	expect(t, h, "after the plan", steps(tracker.StepMockup))
	expect(t, h.do(tracker.StepMockup, tracker.ResDone), "after the mockup", asks(AskMockup))
	expect(t, h.asked(mockupOptions(), keyRework), "a rework of the mockup redraws it", steps(tracker.StepMockup))
	expect(t, h.asked(legacyOptions(mockupOptions()), "Change"), "an old Change on the mockup redraws it", steps(tracker.StepMockup))
	expect(t, h.do(tracker.StepMockup, tracker.ResDone).asked(mockupOptions(), "Approve"), "an approved mockup codes", steps(tracker.StepCode))
	expect(t, h.passed().do(tracker.StepReview, tracker.ResClean), "a clean review checks the design", steps(tracker.StepDesign))
	expect(t, h.do(tracker.StepDesign, tracker.ResClean), "the result is shown before landing", asks(AskFinal))
}

func TestSketchMockupAsksApproval(t *testing.T) {
	t.Parallel()

	expect(t, issue(&major).do(tracker.StepMockup, tracker.ResDone), "a recorded sketch mockup is put to the user", asks(AskMockup))
}

func TestSketchMockupApprovedPlans(t *testing.T) {
	t.Parallel()

	approved := func(sh *tracker.Shape) *hist {
		return issue(sh).do(tracker.StepMockup, tracker.ResDone).asked(mockupOptions(), "Approve")
	}

	expect(t, approved(&major), "an approved sketch mockup plans first", steps(tracker.StepPlan))
	expect(t, approved(&major).do(tracker.StepPlan, tracker.ResPlan), "the plan then codes without a new mockup", steps(tracker.StepCode))

	noPlan := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignMockup, Land: tracker.LandAuto}
	expect(t, approved(&noPlan), "a shape with no plan codes", steps(tracker.StepCode))
}

var mockupOnly = tracker.Shape{MockupOnly: true, Review: tracker.ReviewNone, Design: tracker.DesignMockup, Land: tracker.LandAuto}

func closes() func(Decision) bool {
	return func(d Decision) bool { return d.Kind == Done && d.Step == "" }
}

func TestMockupOnlyApprovalSettlesDone(t *testing.T) {
	t.Parallel()

	h := issue(&mockupOnly)
	expect(t, h, "a mockup-only issue draws first", steps(tracker.StepMockup))
	expect(t, h.do(tracker.StepMockup, tracker.ResDone), "the mockup is put to the user", asks(AskMockup))
	expect(t, h.asked(mockupOnlyOptions(), "Approve"), "the approval settles the issue", closes())
}

func TestMockupOnlyReworkRedraws(t *testing.T) {
	t.Parallel()

	h := issue(&mockupOnly).do(tracker.StepMockup, tracker.ResDone).asked(mockupOnlyOptions(), keyRework)
	expect(t, h, "a rework redraws the mockup", steps(tracker.StepMockup))
}

func TestMockupOnlyRedrawAfterApproval(t *testing.T) {
	t.Parallel()

	h := issue(&mockupOnly).do(tracker.StepMockup, tracker.ResDone).asked(mockupOnlyOptions(), "Approve")
	expect(t, h.groomed(false), "an amend without redraw still closes", closes())
	expect(t, h.groomed(true), "an amend with redraw draws again", steps(tracker.StepMockup))
}

func TestMockupOnlyAskSaysItCloses(t *testing.T) {
	t.Parallel()

	label := func(h *hist) string {
		d := Next(&h.in)
		if d.Ask == nil {
			t.Fatalf("no ask: %+v", d)
		}

		return d.Ask.Options[0].Label
	}

	only := issue(&mockupOnly).do(tracker.StepMockup, tracker.ResDone)
	if got := label(only); got != "Approve the mockup and close the issue" {
		t.Errorf("mockup-only label %q", got)
	}

	plain := issue(&major).changed("ui/src/hero.tsx").do(tracker.StepPlan, tracker.ResPlan).do(tracker.StepMockup, tracker.ResDone)
	if got := label(plain); got != "Approve the mockup and write the code" {
		t.Errorf("plain label %q", got)
	}
}

// #959: the groom quoted ui/, the diff has none; #840/#930: nits at the cap skipped the design check.
func TestDesignFollowsTheDiff(t *testing.T) {
	t.Parallel()

	docs := issue(&uiM).changed("docs/a.md").passed().do(tracker.StepReview, tracker.ResClean)

	if got := Next(&docs.in); got.Kind != Land {
		t.Fatalf("a docs-only diff wants design: %+v", got)
	}

	ui := issue(&small).changed("ui/src/header.tsx").passed().nits(tracker.StepReview)

	got := Next(&ui.in)
	if got.Step != tracker.StepDesign {
		t.Fatalf("a ui diff with nits skipped the design check: %+v", got)
	}

	ui.nits(tracker.StepDesign)

	if got = Next(&ui.in); got.Kind != Land || len(got.Notes) != 2 {
		t.Fatalf("nits ride along the land: %+v", got)
	}

	if why := landable(&issue(&small).changed("ui/src/a.tsx").passed().do(tracker.StepReview, tracker.ResClean).in); why == "" {
		t.Fatal("a ui diff without a design check is landable")
	}
}

func TestDesignSkipsNonVisualUI(t *testing.T) {
	t.Parallel()

	skips := [][]string{
		{"ui/src/api/tracker.ts", "ui/src/x.test.tsx"},
		{"ui/src/api/tracker.ts"},
		{"ui/src/lib/y.test.ts"},
		{"ui/src/test-setup.ts"},
		{"ui/package-lock.json"},
		{"ui/eslint.config.js"},
		{"ui/tsconfig.json", "a.go"},
		{"docs/ui/design.md", "docs/ui/ux.md", "ui/check.mjs", "ui/package.json", "ui/vite.config.ts"},
		{"ui/src/test-menu.ts", "ui/src/sdk/testing.ts", "ui/src/pages/kit/pages-test-kit.tsx"},
	}

	for _, files := range skips {
		h := issue(&small).changed(files...).passed().do(tracker.StepReview, tracker.ResClean)

		got := Next(&h.in)
		if got.Kind != Land || got.Step == tracker.StepDesign {
			t.Fatalf("%v wants no design check: %+v", files, got)
		}
	}

	checks := [][]string{
		{"ui/src/a.tsx"},
		{"ui/src/index.css"},
		{"ui/src/fixtures/fixture.ts"},
		{"ui/index.html"},
		{"ui/src/api/tracker.ts", "ui/src/a.tsx"},
	}

	for _, files := range checks {
		expect(t, issue(&small).changed(files...).passed().do(tracker.StepReview, tracker.ResClean), "design check for "+files[len(files)-1], launchesStep(tracker.StepDesign))
	}

	mock := issue(&major).changed("ui/src/api/tracker.ts").passed().do(tracker.StepReview, tracker.ResClean)
	expect(t, mock, "a mockup shape keeps the design check", launchesStep(tracker.StepDesign))

	carried := resolvedAfterReview(&uiM, "ui/src/api/tracker.ts")
	carried.do(tracker.StepReview, tracker.ResClean)
	expect(t, carried, "resolved generated files keep the carried design check", func(d Decision) bool { return d.Kind == Land })
}

// #966: an approved final ask lands without a rerun; an edit after the review makes it stale.
func TestAnswersAndStaleness(t *testing.T) {
	t.Parallel()

	approved := issue(&small).changed("CLAUDE.md").passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), "Land")
	if got := Next(&approved.in); got.Kind != Land {
		t.Fatalf("approved: %+v", got)
	}

	changed := issue(&small).changed("CLAUDE.md").passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), keyRework)
	if got := Next(&changed.in); got.Step != tracker.StepCode {
		t.Fatalf("a rework request: %+v", got)
	}

	old := issue(&small).changed("CLAUDE.md").passed().do(tracker.StepReview, tracker.ResClean).asked(legacyOptions(finalOptions(false, false, false)), "Change")
	if got := Next(&old.in); got.Step != tracker.StepCode {
		t.Fatalf("an ask stored with Change: %+v", got)
	}

	stale := issue(&small).passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), "Land")
	stale.in.Tree = "t2"

	if got := Next(&stale.in); got.Step != tracker.StepReview {
		t.Fatalf("approved on another tree: %+v", got)
	}

	stale.do(tracker.StepReview, tracker.ResClean)

	if got := Next(&stale.in); got.Step != tracker.StepChecks {
		t.Fatalf("approved on another tree, reviewed again: %+v", got)
	}

	edited := issue(&small).passed()
	edited.in.Tree = "t2"
	edited.do(tracker.StepReview, tracker.ResClean)
	edited.in.Steps[1].Tree = "t0"

	if got := Next(&edited.in); got.Step != tracker.StepChecks {
		t.Fatalf("checks of another tree: %+v", got)
	}
}

// An answer restarts the round count.
func TestRoundsAfterAnswer(t *testing.T) {
	t.Parallel()

	h := issue(&small).changed("CLAUDE.md").passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), keyRework).
		passed().blockers()

	if got := Next(&h.in); got.Step != tracker.StepGroom || got.Reason != ReasonDispute {
		t.Fatalf("S has one blocker round: %+v", got)
	}

	h = issue(&medium).passed().blockers().passed().do(tracker.StepReview, tracker.ResClean).
		asked(finalOptions(false, false, false), keyRework).passed().blockers()

	if got := Next(&h.in); got.Step != tracker.StepCode {
		t.Fatalf("rounds before the answer counted: %+v", got)
	}
}

func TestGroomAsksFirst(t *testing.T) {
	t.Parallel()

	g := &tracker.Step{ID: 100, Step: tracker.StepGroom, Result: tracker.ResGroomed,
		Output: tracker.Output{Groom: &tracker.Groom{Asks: []string{"instruction add too?"}}}}
	groomAsk := func(key string) *hist {
		h := issue(&medium)
		h.in.Groom = g

		if key != "\x00" {
			a := tracker.Ask{ID: 1, Step: g.ID, Options: groomOptions()}
			if key != "" {
				a.Answered, a.AnswerKey = 1, key
			}

			h.in.Asks = []tracker.Ask{a}
		}

		return h
	}

	quiet := issue(&medium)
	quiet.in.Groom = &tracker.Step{ID: 100, Step: tracker.StepGroom, Output: tracker.Output{Groom: &tracker.Groom{}}}

	renovator := func(key string) *hist {
		h := issue(&medium)
		h.in.Item.Approvals = []tracker.Approval{{Bind: tracker.BindAfterGroom, By: tracker.ApproveUser}}
		h.in.Groom = quiet.in.Groom

		if key != "\x00" {
			a := tracker.Ask{ID: 1, Step: h.in.Groom.ID, Options: groomOptions()}
			if key != "" {
				a.Answered, a.AnswerKey = 1, key
			}

			h.in.Asks = []tracker.Ask{a}
		}

		return h
	}

	filed := issue(&medium)
	filed.in.Item.Origin, filed.in.Groom = tracker.OriginRenovator, quiet.in.Groom

	// the user answered the ask of an earlier groom that declined the issue
	declined := func() *hist {
		h := renovator("\x00")
		regroom := *h.in.Groom
		regroom.Result, regroom.Started, regroom.Ended = tracker.ResGroomed, 4, 5
		h.in.Groom = &regroom
		h.in.Steps = append(h.in.Steps,
			tracker.Step{ID: 90, Step: tracker.StepGroom, Result: tracker.ResWontfix, Started: 1, Ended: 2}, regroom)
		h.in.Asks = []tracker.Ask{{ID: 1, Step: 90, Options: TriageOptions(tracker.StepGroom), Answered: 3, AnswerKey: keyAnswer,
			AnswerText: "it still crashes"}}

		return h
	}

	for name, c := range map[string]struct {
		h    *hist
		want Decision
	}{
		"an answered wontfix still asks": {declined(), Decision{Kind: AskUser}},
		"groom asks are put first":       {groomAsk("\x00"), Decision{Kind: AskUser}},
		"a user's approval without asks": {renovator("\x00"), Decision{Kind: AskUser}},
		"its unanswered ask":             {renovator(""), Decision{Kind: Hold}},
		"its Go goes on":                 {renovator("Go"), launches(tracker.StepPlan)},
		"its Drop closes":                {renovator(keyDrop), Decision{Kind: Drop}},
		"an unanswered groom ask":        {groomAsk(""), Decision{Kind: Hold}},
		"approved goes on":               {groomAsk("Go"), launches(tracker.StepPlan)},
		"answered goes on":               {groomAsk(keyRework), launches(tracker.StepPlan)},
		"dropped closes":                 {groomAsk(keyDrop), Decision{Kind: Drop}},
		"no asks, no ask":                {quiet, launches(tracker.StepPlan)},
		"a renovator's issue goes on":    {filed, launches(tracker.StepPlan)},
	} {
		got := Next(&c.h.in)
		if got.Kind != c.want.Kind || got.Step != c.want.Step || got.Kind == AskUser && got.Ask.Kind != AskGroom {
			t.Errorf("%s: %+v, want %s %s", name, got, c.want.Kind, c.want.Step)
		}
	}
}

// A reply to a Go ask is taken into the card: the regroom asks again only for a question no answered ask held.
func TestGoReplyIsNotAskedAgain(t *testing.T) {
	t.Parallel()

	regroomed := func(origin string, before, after []string) *hist {
		h := issue(&medium)
		h.in.Item.Origin = origin
		old := tracker.Step{ID: 90, Step: tracker.StepGroom, Result: tracker.ResGroomed, Ended: 2,
			Output: tracker.Output{Groom: &tracker.Groom{Asks: before}}}
		h.in.Steps = append(h.in.Steps, old)
		h.in.Asks = []tracker.Ask{{ID: 1, Step: old.ID, Options: groomOptions(), Answered: 3, AnswerKey: keyRework,
			AnswerText: "use the flag"}}
		h.in.Groom = &tracker.Step{ID: 100, Step: tracker.StepGroom, Result: tracker.ResGroomed, Started: 4, Ended: 5,
			Output: tracker.Output{Groom: &tracker.Groom{Asks: after}}}
		h.in.Steps = append(h.in.Steps, *h.in.Groom)

		return h
	}

	for name, c := range map[string]struct {
		h    *hist
		want Decision
	}{
		"a renovator's answered issue goes on": {regroomed(tracker.OriginRenovator, nil, nil), launches(tracker.StepPlan)},
		"the same question is not put again":   {regroomed("", []string{"flag?"}, []string{"flag?"}), launches(tracker.StepPlan)},
		"a new question is put":                {regroomed("", []string{"flag?"}, []string{"flag?", "name?"}), Decision{Kind: AskUser}},
	} {
		if got := Next(&c.h.in); got.Kind != c.want.Kind || got.Step != c.want.Step {
			t.Errorf("%s: %+v, want %s %s", name, got, c.want.Kind, c.want.Step)
		}
	}
}

func TestRetryAfterThreeFailedChecks(t *testing.T) {
	t.Parallel()

	failed := func() *hist {
		return issue(&small).do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed).
			do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed).
			do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed)
	}

	retried := func(h *hist, step string) *hist {
		h.in.RetriedAfter, h.in.OthersRetriedAfter, h.in.RetryStep = h.next, h.next, step

		return h
	}

	expect(t, failed(), "three fails go to the steward", func(d Decision) bool { return d.Kind == Leader })

	infra := issue(&small).do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed).
		do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed).
		do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResBlocked).do(tracker.StepChecks, tracker.ResFailed)
	expect(t, infra, "a round that could not run counts for neither", func(d Decision) bool { return d.Kind == Leader })
	expect(t, retried(failed(), tracker.StepCode), "a retry reruns code", steps(tracker.StepCode))
	expect(t, retried(failed(), tracker.StepReview), "a retry reruns the step it names", steps(tracker.StepReview))

	again := retried(failed(), tracker.StepCode)
	again.next++
	again.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed)
	expect(t, again, "one fail after a retry recodes", steps(tracker.StepCode))
}

func TestChecksBlockedRerunOnceThenLeader(t *testing.T) {
	t.Parallel()

	blocked := func() *hist {
		return issue(&small).do(tracker.StepCode, tracker.ResDone).
			step(tracker.StepChecks, tracker.ResBlocked, &tracker.Output{Report: "timed out after 20m0s: make -C w app-test"})
	}

	expect(t, blocked(), "blocked checks rerun", func(d Decision) bool {
		return d.Kind == Launch && d.Step == tracker.StepChecks
	})

	twice := blocked().step(tracker.StepChecks, tracker.ResBlocked, &tracker.Output{Report: "timed out"})
	expect(t, twice, "blocked twice goes to the leader", func(d Decision) bool {
		return d.Kind == Leader && strings.Contains(d.Reason, "could not run twice")
	})

	after := blocked().do(tracker.StepChecks, tracker.ResFailed).
		step(tracker.StepChecks, tracker.ResBlocked, &tracker.Output{Report: "timed out"})
	expect(t, after, "a failure between resets the count", steps(tracker.StepChecks))

	retried := blocked().step(tracker.StepChecks, tracker.ResBlocked, &tracker.Output{})
	retried.in.RetriedAfter = retried.next
	retried.next++
	retried.step(tracker.StepChecks, tracker.ResBlocked, &tracker.Output{})
	expect(t, retried, "a leader's retry resets the count", steps(tracker.StepChecks))

	accepted := blocked()
	accepted.in.Accepted = &tracker.Accepted{}
	expect(t, accepted, "an accepted issue reruns blocked checks", steps(tracker.StepChecks))

	three := blocked().step(tracker.StepChecks, tracker.ResBlocked, &tracker.Output{Report: "timed out"})
	three.in.Limits = DefaultLimits()
	three.in.Limits.ChecksBlocked = 3
	expect(t, three, "a limit of 3 reruns the second blocked run", steps(tracker.StepChecks))

	three.step(tracker.StepChecks, tracker.ResBlocked, &tracker.Output{Report: "timed out"})
	expect(t, three, "a limit of 3 stops at the third", func(d Decision) bool {
		return d.Kind == Leader && strings.Contains(d.Reason, "could not run 3 times in a row")
	})
}

func TestChecksFailedAsMainHold(t *testing.T) {
	t.Parallel()

	red := &tracker.Output{MainRed: "abc"}
	held := func() *hist {
		h := issue(&small).do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed).
			do(tracker.StepCode, tracker.ResDone).step(tracker.StepChecks, tracker.ResFailed, red).
			step(tracker.StepChecks, tracker.ResFailed, red)
		h.in.Base = red.MainRed

		return h
	}

	expect(t, held(), "checks failing as main does hold", func(d Decision) bool {
		return d.Kind == Hold && d.Reason == ReasonMainRed
	})

	moved := held()
	moved.in.Behind = true
	expect(t, moved, "a moved main reruns the checks", func(d Decision) bool {
		return d.Kind == Launch && d.Step == tracker.StepChecks && d.Refresh
	})

	rebased := held()
	rebased.in.Base = "def"
	expect(t, rebased, "a worktree rebased past the red commit reruns the checks", func(d Decision) bool {
		return d.Kind == Launch && d.Step == tracker.StepChecks && d.Refresh
	})

	fixed := held().step(tracker.StepChecks, tracker.ResFailed, &tracker.Output{})
	expect(t, fixed, "a failure as main does is no fail in a row", steps(tracker.StepCode))
}

func TestRetryDue(t *testing.T) {
	t.Parallel()

	for _, step := range []string{tracker.StepCode, tracker.StepGroom} {
		due := func() *hist {
			h := issue(&small).do(tracker.StepCode, tracker.ResBlocked)
			h.in.RetriedAfter, h.in.RetryStep = h.next, step

			return h
		}

		expect(t, due(), "a due "+step+" retry starts its step", steps(step))

		open := due()
		open.in.Unanswered = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, Body: "why?"}}
		expect(t, open, "a due "+step+" retry waits for the comment", func(d Decision) bool { return d.Kind == Leader && d.Reason == reasonComment })

		read := due()
		read.in.Groom = &tracker.Step{Started: 10}
		read.in.Comments = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, At: 20}, {ID: 2, Author: tracker.RoleSteward, At: 21, ReplyTo: 1}}
		expect(t, read, "a due "+step+" retry runs its step on an answered comment newer than the groom", steps(step))
	}

	news := issue(&small).do(tracker.StepCode, tracker.ResDone)
	news.in.Groom = &tracker.Step{Started: 10}
	news.in.Comments = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, At: 20}}
	expect(t, news, "a comment newer than the groom without a retry still rereads the card", steps(tracker.StepGroom))
}

func TestResumes(t *testing.T) {
	t.Parallel()

	stopped := func(step, result string) *hist {
		h := issue(&small).do(tracker.StepCode, tracker.ResDone).do(step, result)
		h.in.RetryStep, h.in.RetriedAfter = step, h.next

		return h
	}
	blocked := func() *hist { return stopped(tracker.StepChecks, tracker.ResBlocked) }
	with := func(change func(in *Input)) *hist {
		h := blocked()
		change(&h.in)

		return h
	}
	noCode := issue(&small).do(tracker.StepChecks, tracker.ResBlocked)
	noCode.in.RetryStep, noCode.in.RetriedAfter = tracker.StepChecks, noCode.next

	for name, c := range map[string]struct {
		h    *hist
		want bool
	}{
		"blocked checks":    {blocked(), true},
		"questioned checks": {stopped(tracker.StepChecks, tracker.ResQuestion), true},
		"blocked review":    {stopped(tracker.StepReview, tracker.ResBlocked), true},
		"questioned design": {stopped(tracker.StepDesign, tracker.ResQuestion), true},
		"a later groom":     {blocked().do(tracker.StepGroom, tracker.ResGroomed), true},
		"a steward comment": {with(func(in *Input) { in.Comments = []tracker.Comment{{Author: tracker.RoleSteward, At: 99}} }), true},
		"a stopped plan":    {stopped(tracker.StepPlan, tracker.ResBlocked), false},
		"a stopped code":    {stopped(tracker.StepCode, tracker.ResBlocked), false},
		"failed checks":     {stopped(tracker.StepChecks, tracker.ResFailed), false},
		"no retry":          {with(func(in *Input) { in.RetryStep = "" }), false},
		"another's retry":   {with(func(in *Input) { in.RetryStep = tracker.StepReview }), false},
		"a served retry":    {with(func(in *Input) { in.RetriedAfter = 0 }), false},
		"no done code":      {noCode, false},
		"a user comment":    {with(func(in *Input) { in.Comments = []tracker.Comment{{Author: tracker.AuthorUser, At: 11}} }), false},
		"a text answer":     {with(func(in *Input) { in.Asks = []tracker.Ask{{Answered: 11, AnswerText: "no"}} }), false},
	} {
		since, ok := Resumes(&c.h.in)
		if ok != c.want || ok && since != 10 {
			t.Errorf("%s: since %d, %v, want %v since the code step", name, since, ok, c.want)
		}
	}
}

func conflicted(h *hist, files ...string) *hist {
	h.in.Conflict = files

	return h
}

func TestConflictGoesToTheCoder(t *testing.T) {
	t.Parallel()

	retried := conflicted(issue(&small).passed().do(tracker.StepReview, tracker.ResClean), "a.go")
	retried.in.RetriedAfter, retried.in.RetryStep = retried.next, tracker.StepChecks

	expect(t, retried, "a retry on a conflict codes first", func(d Decision) bool { return d.Step == tracker.StepCode && !d.Refresh })
	expect(t, conflicted(issue(&small).passed().do(tracker.StepReview, tracker.ResClean), "a.go"), "a conflict after a clean review codes",
		steps(tracker.StepCode))
	expect(t, conflicted(issue(&small).do(tracker.StepCode, tracker.ResBlocked), "a.go", "b.go"), "markers left go to the steward",
		func(d Decision) bool { return d.Kind == Leader && strings.Contains(d.Reason, "a.go, b.go") })
	blocked := conflicted(issue(&small), "a.go")
	blocked.step(tracker.StepCode, tracker.ResBlocked, &tracker.Output{Report: "the two changes clash"})

	expect(t, blocked, "the coder's own report reaches the steward", func(d Decision) bool {
		return d.Kind == Leader && strings.Contains(d.Reason, "coder blocked: the two changes clash")
	})
	expect(t, conflicted(issue(&small).do(tracker.StepCode, tracker.ResStopped), "a.go"), "a stopped step stays the steward's",
		func(d Decision) bool { return d.Kind == Leader })

	again := conflicted(issue(&small).do(tracker.StepCode, tracker.ResBlocked), "a.go")
	again.in.RetriedAfter, again.in.RetryStep = again.next, tracker.StepCode

	expect(t, again, "a retry after left markers codes again", steps(tracker.StepCode))

	answered := conflicted(issue(&small).do(tracker.StepCode, tracker.ResBlocked), "a.go").groomed(false)

	expect(t, answered, "a groom after the block codes again", steps(tracker.StepCode))

	answered.step(tracker.StepCode, tracker.ResBlocked, &tracker.Output{Report: "still clash"})
	expect(t, answered, "a block newer than the card goes to the steward", func(d Decision) bool {
		return d.Kind == Leader && strings.Contains(d.Reason, "coder blocked: still clash")
	})
}

func TestUnmetOfAnOlderCardRerunsCode(t *testing.T) {
	t.Parallel()

	unmet := func(lines ...string) *tracker.Output { return &tracker.Output{Unmet: lines} }
	checked := func(h *hist) *hist {
		return h.do(tracker.StepChecks, tracker.ResPassed).do(tracker.StepReview, tracker.ResClean)
	}

	h := checked(issue(&small).step(tracker.StepCode, tracker.ResDone, unmet("old line", "kept line")).groomed(false))
	expect(t, h, "unmet of an older card codes", steps(tracker.StepCode))

	repeat := checked(h.step(tracker.StepCode, tracker.ResDone, unmet("kept line")))
	expect(t, repeat, "a repeated line goes to the leader", func(d Decision) bool {
		return d.Kind == Leader && strings.HasSuffix(d.Reason, "unmet: kept line")
	})

	met := checked(issue(&small).step(tracker.StepCode, tracker.ResDone, unmet("old line")).groomed(false).
		do(tracker.StepCode, tracker.ResDone))
	expect(t, met, "a report with no unmet lands", func(d Decision) bool { return d.Kind == Land })

	design := checked(issue(&small).step(tracker.StepCode, tracker.ResDone, &tracker.Output{DesignLines: []string{"tone"}}).groomed(false))
	expect(t, design, "design lines of an older card code", steps(tracker.StepCode))

	accepted := checked(issue(&small).step(tracker.StepCode, tracker.ResDone, unmet("old line")).groomed(false))
	accepted.in.Accepted = &tracker.Accepted{}
	expect(t, accepted, "a standing accept asks about the line", func(d Decision) bool { return d.Kind == AskUser })
}

func TestBlockedCodeAnsweredByGroom(t *testing.T) {
	t.Parallel()

	blocked := func(h *hist, report string) *hist {
		return h.step(tracker.StepCode, tracker.ResBlocked, &tracker.Output{Report: report})
	}

	for _, c := range []struct {
		name string
		h    *hist
		want string
	}{
		{"no plan in the shape", blocked(issue(&small), "stuck").groomed(false), tracker.StepCode},
		{"a plan older than the card", blocked(issue(&medium).replanned(), "stuck").groomed(false), tracker.StepPlan},
		{"no plan step yet", blocked(issue(&medium), "stuck").groomed(false), tracker.StepPlan},
	} {
		if got := Next(&c.h.in); got.Kind != Launch || got.Step != c.want {
			t.Errorf("%s: %+v, want %s", c.name, got, c.want)
		}
	}

	leader := func(name string, h *hist, reason string) {
		if got := Next(&h.in); got.Kind != Leader || got.Reason != reason {
			t.Errorf("%s: %+v, want the leader with %q", name, got, reason)
		}
	}

	leader("no groom", blocked(issue(&small), "stuck"), "coder blocked: stuck")

	back := blocked(issue(&small), "stuck").do(tracker.StepGroom, tracker.ResBack)
	expect(t, back, "a groom sent back", func(d Decision) bool { return d.Kind == Leader })

	again := blocked(blocked(issue(&small), "stuck").groomed(false), "stuck again")
	leader("a block after the rerun", again, "coder blocked: stuck again")

	again.in.RetriedAfter, again.in.RetryStep = again.next, tracker.StepCode
	blocked(again, "stuck still")
	leader("a block after a retry", again, "coder blocked: stuck still")
}

func TestConflictRoundsGoToTheLeader(t *testing.T) {
	t.Parallel()

	resolved := &tracker.Output{Conflict: []string{"a.go"}}
	h := issue(&small).passed()
	h.step(tracker.StepCode, tracker.ResDone, resolved)
	expect(t, conflicted(h, "a.go"), "a second conflict codes", steps(tracker.StepCode))

	h.step(tracker.StepCode, tracker.ResDone, resolved)
	expect(t, conflicted(h, "b.go"), "a third conflict goes to the leader", func(d Decision) bool {
		return d.Kind == Leader && strings.Contains(d.Reason, "after 2 resolved rounds") && strings.Contains(d.Reason, "b.go")
	})

	h.in.RetriedAfter, h.in.RetryStep = h.next, tracker.StepCode
	expect(t, h, "the leader's retry codes once more", steps(tracker.StepCode))

	h.step(tracker.StepCode, tracker.ResDone, resolved)
	h.in.RetryStep = ""
	expect(t, h, "the retry starts the count anew", steps(tracker.StepCode))
}

func TestAcceptedResolutionsDoNotCount(t *testing.T) {
	t.Parallel()

	finding := func(severity contract.Severity) *tracker.Output {
		return &tracker.Output{Findings: []contract.Finding{{Severity: severity, Text: "x"}}}
	}

	for _, c := range []struct {
		name   string
		after  func(h *hist) *hist
		capped bool
	}{
		{"clean review", func(h *hist) *hist { return h.do(tracker.StepReview, tracker.ResClean) }, false},
		{"nits only", func(h *hist) *hist { return h.nits(tracker.StepReview) }, false},
		{"shoulds only", func(h *hist) *hist {
			return h.step(tracker.StepReview, tracker.ResFindings, finding(contract.SeverityShould))
		}, false},
		{"passed checks", func(h *hist) *hist { return h.do(tracker.StepChecks, tracker.ResPassed) }, false},
		{"blocking review", func(h *hist) *hist { return h.blockers() }, true},
		{"failed checks", func(h *hist) *hist { return h.do(tracker.StepChecks, tracker.ResFailed) }, true},
	} {
		h := issue(&small).passed()
		for range conflictCodeRounds {
			c.after(h.step(tracker.StepCode, tracker.ResDone, &tracker.Output{Conflict: []string{"a.go"}}))
		}

		got := Next(&conflicted(h, "a.go").in)
		if capped := got.Kind == Leader; capped != c.capped || !capped && got.Step != tracker.StepCode {
			t.Errorf("%s: %+v, want capped %v", c.name, got, c.capped)
		}
	}
}

func TestDesignCarriesOverChainedResolutions(t *testing.T) {
	t.Parallel()

	// resolve is a done code step that resolved a conflict from the current tree into to.
	resolve := func(h *hist, to string, repatched ...string) *hist {
		from := h.in.Tree
		h.in.Tree = to
		h.in.Resolved = &Resolution{Tree: from, Files: repatched}

		return h.step(tracker.StepCode, tracker.ResDone,
			&tracker.Output{Conflict: []string{"a.go"}, SetAside: from, Repatched: repatched})
	}
	designed := func() *hist {
		return issue(&uiM).changed("ui/src/a.tsx", "a.go").passed().do(tracker.StepReview, tracker.ResClean).
			do(tracker.StepDesign, tracker.ResClean)
	}

	for _, c := range []struct {
		name    string
		h       func() *hist
		carried bool
	}{
		{"no ui file", func() *hist { return resolve(resolve(designed(), "t2", "a.go"), "t3", "a.go") }, true},
		{"ui file in the earlier one", func() *hist {
			return resolve(resolve(designed(), "t2", "ui/src/a.tsx"), "t3", "a.go")
		}, false},
		{"ordinary code step between", func() *hist {
			h := resolve(designed(), "t2", "a.go")
			h.in.Tree = "fixed"

			return resolve(h.do(tracker.StepCode, tracker.ResDone), "t3", "a.go")
		}, false},
		{"link without set aside", func() *hist {
			h := resolve(designed(), "t2", "a.go")
			h.in.Steps[len(h.in.Steps)-1].Output.SetAside = ""

			return resolve(h, "t3", "a.go")
		}, false},
		{"set aside equals the tree", func() *hist {
			h := designed()
			h.in.Tree = "t2"

			return resolve(resolve(h, "t2", "a.go"), "t3", "a.go")
		}, false},
		{"mockup shape", func() *hist {
			h := resolve(resolve(designed(), "t2", "a.go"), "t3", "a.go")
			h.in.Item.Shape.Design = tracker.DesignMockup

			return h
		}, false},
	} {
		if got := resolvedCarry(&c.h().in, tracker.StepDesign); got != c.carried {
			t.Errorf("%s: carried %v, want %v", c.name, got, c.carried)
		}
	}
}

func TestResolvedConflictReruns(t *testing.T) {
	t.Parallel()

	h := issue(&small).passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), "Land").do(tracker.StepCode, tracker.ResDone)
	h.in.Tree = "t2"

	expect(t, h, "the new tree is reviewed", steps(tracker.StepReview))

	h.step(tracker.StepReview, tracker.ResClean, &tracker.Output{})
	expect(t, h, "then checked", steps(tracker.StepChecks))

	if landable(&h.in) == "" {
		t.Fatal("landable before the checks")
	}

	h.step(tracker.StepChecks, tracker.ResPassed, &tracker.Output{})
	expect(t, h, "then landed", func(d Decision) bool { return d.Kind == Land })

	if why := landable(&h.in); why != "" {
		t.Fatalf("not landable after both: %s", why)
	}
}

// landedThenResolved is a Land answered on a reviewed tree, then a conflict the coder resolved into the tree t2.
func landedThenResolved(sh *tracker.Shape) *hist {
	h := issue(sh).passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), "Land").do(tracker.StepCode, tracker.ResDone)
	h.in.Tree = "t2"

	return h
}

func TestCarriedLandSkipsReviewAndDesign(t *testing.T) {
	t.Parallel()

	h := landedThenResolved(&uiM)
	h.in.Carried = true
	h.in.Changed = []string{"ui/src/a.tsx"}

	expect(t, h, "the resolved tree is checked", steps(tracker.StepChecks))

	h.step(tracker.StepChecks, tracker.ResPassed, &tracker.Output{})
	expect(t, h, "passed checks land with no review, design or ask", func(d Decision) bool { return d.Kind == Land })

	if why := landable(&h.in); why != "" {
		t.Fatalf("not landable on passed checks: %s", why)
	}

	h.in.Tree = "t3"
	expect(t, h, "a stale check reruns", steps(tracker.StepChecks))

	if landable(&h.in) == "" {
		t.Fatal("landable on a stale check")
	}

	h.in.Tree = "t2"
	h.in.Changed = []string{"ui/src/a.tsx", "app/internal/gate/x.go"}

	expect(t, h, "a new tap reason asks", func(d Decision) bool {
		return d.Kind == AskUser && slices.Equal(reasonKinds(d.Ask.Reasons), []string{ReasonRisky, ReasonGateReplay})
	})
}

func TestCarriedLandAndReloadStillReloads(t *testing.T) {
	t.Parallel()

	reload := small
	reload.Reload = true

	h := issue(&reload).passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(true, true, false), KeyLandReload).do(tracker.StepCode, tracker.ResDone)
	h.in.Tree = "t2"
	h.in.Carried = true
	h.in.Approved = []Reason{{Kind: ReasonReload}}
	h.in.LandReload = true

	expect(t, h, "the resolved tree is checked", steps(tracker.StepChecks))

	h.step(tracker.StepChecks, tracker.ResPassed, &tracker.Output{})
	expect(t, h, "passed checks land with a reload", func(d Decision) bool { return d.Kind == Land && d.Reload })

	h.in.LandReload = false
	expect(t, h, "a plain Land earlier does not reload", func(d Decision) bool { return d.Kind == Land && !d.Reload })
}

func TestCarriedLandAndReloadWithoutStaffing(t *testing.T) {
	t.Parallel()

	h := issue(&small).changed("app/x.go", ".claude/a.md").passed().do(tracker.StepReview, tracker.ResClean).
		asked(finalOptions(true, false, false), KeyLandReload).do(tracker.StepCode, tracker.ResDone)
	h.in.Tree = "t2"
	h.in.Carried = true
	h.in.Approved = TapReasons(&h.in)
	h.in.LandReload = true

	h.step(tracker.StepChecks, tracker.ResPassed, &tracker.Output{})
	expect(t, h, "passed checks land with the reload the user switched on", func(d Decision) bool { return d.Kind == Land && d.Reload })
}

func TestCarriedLandSurvivesAChecksFix(t *testing.T) {
	t.Parallel()

	h := landedThenResolved(&small)
	h.in.Carried = true

	h.step(tracker.StepChecks, tracker.ResFailed, &tracker.Output{}).do(tracker.StepCode, tracker.ResDone).
		step(tracker.StepChecks, tracker.ResPassed, &tracker.Output{})
	expect(t, h, "a fix after failed checks lands on passed checks", func(d Decision) bool { return d.Kind == Land })
}

func TestUncarriedLandReviewsAndAsksAgain(t *testing.T) {
	t.Parallel()

	h := landedThenResolved(&uiM).changed(".claude/a.md", "ui/src/a.tsx")
	h.step(tracker.StepChecks, tracker.ResPassed, &tracker.Output{})

	expect(t, h, "the resolved tree is reviewed", steps(tracker.StepReview))

	if landable(&h.in) == "" {
		t.Fatal("landable without a review")
	}

	h.do(tracker.StepReview, tracker.ResClean)
	expect(t, h, "then designed", steps(tracker.StepDesign))

	h.do(tracker.StepDesign, tracker.ResClean)
	expect(t, h, "then the user is asked", func(d Decision) bool { return d.Kind == AskUser })
}

func TestApprovedReasonsAreNotAskedAgain(t *testing.T) {
	t.Parallel()

	h := issue(&small).changed(".claude/a.md").passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Approved = []Reason{{Kind: ReasonProtected, Items: []string{".claude/a.md"}}}

	expect(t, h, "an approved reason lands", func(d Decision) bool { return d.Kind == Land })

	h.in.Changed = []string{".claude/a.md", "CLAUDE.md"}

	expect(t, h, "a new protected file asks", func(d Decision) bool {
		return d.Kind == AskUser && slices.ContainsFunc(d.Ask.Reasons, func(r Reason) bool {
			return r.Kind == ReasonProtected && slices.Equal(r.Items, []string{".claude/a.md", "CLAUDE.md"})
		})
	})

	h.in.Changed = []string{".claude/a.md", "app/internal/gate/x.go"}

	expect(t, h, "a new kind asks", func(d Decision) bool {
		return d.Kind == AskUser && slices.Equal(reasonKinds(d.Ask.Reasons), []string{ReasonRisky, ReasonGateReplay})
	})
}

// said answers the last ask with text.
func (h *hist) said(text string) *hist {
	h.in.Asks[len(h.in.Asks)-1].AnswerText = text

	return h
}

// A card that gained work after the code goes back to code before anything checks or lands it.
func TestReworkedCardRecodes(t *testing.T) {
	t.Parallel()

	planned := small
	planned.Plan = true

	moves := map[string]func(*tracker.Shape) *hist{
		"review": func(sh *tracker.Shape) *hist { return issue(sh).changed("a.go").passed() },
		"checks": func(sh *tracker.Shape) *hist {
			return issue(sh).changed("a.go").do(tracker.StepCode, tracker.ResDone).do(tracker.StepReview, tracker.ResClean)
		},
		"design": func(sh *tracker.Shape) *hist {
			s := *sh
			s.Design = tracker.DesignCheck

			return issue(&s).changed("ui/src/hero.tsx").passed().do(tracker.StepReview, tracker.ResClean)
		},
		"land": func(sh *tracker.Shape) *hist {
			return issue(sh).changed("a.go").passed().do(tracker.StepReview, tracker.ResClean)
		},
		"final ask": func(sh *tracker.Shape) *hist {
			return issue(sh).changed(".claude/agents/coder.md").passed().do(tracker.StepReview, tracker.ResClean)
		},
		"code, blockers": func(sh *tracker.Shape) *hist {
			s := *sh
			s.Rounds = 2

			return issue(&s).changed("a.go").passed().blockers()
		},
		"code, failed checks": func(sh *tracker.Shape) *hist {
			return issue(sh).changed("a.go").do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed)
		},
	}

	for name, build := range moves {
		before := Next(&build(&small).in)

		got := before.Step

		switch before.Kind {
		case Land:
			got = "land"
		case AskUser:
			got = before.Ask.Kind + " ask"
		default:
		}

		if want, _, _ := strings.Cut(name, ","); got != want {
			t.Fatalf("%s: before the rework %+v", name, before)
		}

		rework := func(sh *tracker.Shape, planAt func(workAt int64) int64) Decision {
			h := build(sh)
			h.in.WorkAt = lastEndedAt(h)
			h.in.CardAt = h.in.WorkAt
			h.in.PlanAt = planAt(h.in.WorkAt)

			return Next(&h.in)
		}

		for _, c := range []struct {
			shape  *tracker.Shape
			planAt func(int64) int64
			want   string
		}{
			{&small, func(int64) int64 { return 0 }, tracker.StepCode},
			{&planned, func(int64) int64 { return 0 }, tracker.StepPlan},
			{&planned, func(at int64) int64 { return at - 1 }, tracker.StepPlan},
			{&planned, func(at int64) int64 { return at + 1 }, tracker.StepCode},
		} {
			if got := rework(c.shape, c.planAt); got.Kind != Launch || got.Step != c.want {
				t.Fatalf("%s: got %+v, want %s", name, got, c.want)
			}
		}

		kept := build(&small)
		kept.in.WorkAt, kept.in.CardAt = 1, lastEndedAt(kept)

		fresh := build(&small)
		fresh.in.CardAt = lastEndedAt(fresh)

		if got, want := Next(&kept.in), Next(&fresh.in); got.Kind != want.Kind || got.Step != want.Step {
			t.Fatalf("%s: work older than the code: got %+v, want %+v", name, got, want)
		}
	}
}

// The lead rewrites the card before any move the user's words since may change.
func TestCardAmend(t *testing.T) {
	t.Parallel()

	rework := func() *hist {
		h := issue(&small).changed("a.go").passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), keyRework).
			said("keep the old flag")
		h.in.CardAt = 1

		return h
	}

	read := rework().do(tracker.StepGroom, tracker.ResGroomed)

	replanned := issue(&medium).do(tracker.StepPlan, tracker.ResPlan).passed().do(tracker.StepReview, tracker.ResClean).
		asked(finalOptions(false, false, false), keyRework).said("x").do(tracker.StepGroom, tracker.ResGroomed)
	replanned.in.PlanAt, replanned.in.CardAt = 11, replanned.in.Steps[len(replanned.in.Steps)-1].Ended

	commented := issue(&small).passed()
	commented.in.CardAt = 1
	commented.in.Comments = []tracker.Comment{{ID: 1, At: 50, Author: tracker.AuthorUser, Body: "also b"}}

	stale := issue(&small).changed("a.go").passed().do(tracker.StepReview, tracker.ResClean)
	stale.in.CardAt = 100

	regroom := issue(&small).passed()
	regroom.in.RetryStep, regroom.in.RetriedAfter = tracker.StepGroom, 2

	// The groom of an earlier attempt ran from 10 to 15; the current attempt holds only its work.
	inGroom := func() *hist {
		h := issue(&small).do(tracker.StepGroom, tracker.ResGroomed)
		h.in.Groom.Ended, h.in.CardAt, h.in.Steps = 15, 15, nil

		return h.passed()
	}
	userSaid := func(at int64) []tracker.Comment {
		return []tracker.Comment{{ID: 1, At: at, Author: tracker.AuthorUser, Body: "also b"}}
	}

	// A groom retry against the earlier attempt's groom, with no step yet in the current one.
	retriedAt := func(offset int64) *hist {
		h := issue(&small).do(tracker.StepGroom, tracker.ResGroomed)
		h.in.Groom.Ended, h.in.CardAt, h.in.Steps = 15, 15, nil
		h.in.RetryStep, h.in.RetriedAfter = tracker.StepGroom, h.in.Groom.ID+offset

		return h
	}

	commentInGroom := inGroom()
	commentInGroom.in.Comments = userSaid(12)

	answerInGroom := inGroom().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), keyRework).said("x")
	answerInGroom.in.Asks[0].Answered = 12

	commentBeforeGroom := inGroom()
	commentBeforeGroom.in.Comments = userSaid(5)

	regroomedSame := inGroom().do(tracker.StepGroom, tracker.ResGroomed)
	regroomedSame.in.Comments = userSaid(12)

	regroomedChanged := inGroom().do(tracker.StepGroom, tracker.ResGroomed)
	regroomedChanged.in.Comments, regroomedChanged.in.CardAt = userSaid(12), regroomedChanged.in.Groom.Ended

	newsBeforeBack := issue(&small).do(tracker.StepGroom, tracker.ResBack).passed()
	newsBeforeBack.in.Comments, newsBeforeBack.in.RetriedAfter = userSaid(5), 1

	newsAfterBack := issue(&small).do(tracker.StepGroom, tracker.ResBack).passed()
	newsAfterBack.in.Comments, newsAfterBack.in.RetriedAfter = userSaid(1000), 1

	said := func(h *hist, author string, kind tracker.CommentKind, at int64) *hist {
		h.in.Comments = []tracker.Comment{{ID: 1, At: at, Author: author, Kind: kind, Body: "also b"}}

		return h
	}
	merged := func(h *hist, at int64) *hist { return said(h, tracker.RoleSteward, tracker.CmtMerged, at) }
	// The groom runs from 10 to 11; a later step n runs from n*10 to n*10+1.
	groomed := func(sh *tracker.Shape) *hist {
		h := issue(sh).do(tracker.StepGroom, tracker.ResGroomed)
		h.in.CardAt = 11

		return h
	}
	planned := func() *hist {
		h := groomed(&medium).do(tracker.StepPlan, tracker.ResPlan)
		h.in.PlanAt = 21

		return h
	}
	retried := func(h *hist, step string) *hist {
		h.in.RetryStep, h.in.RetriedAfter = step, h.next

		return h
	}

	retryRead := func(h *hist, step string) *hist {
		return retried(merged(h, 15), step).do(tracker.StepGroom, tracker.ResGroomed)
	}

	mergedInPlanRewritten := merged(planned(), 20).do(tracker.StepGroom, tracker.ResGroomed)
	mergedInPlanRewritten.in.CardAt = mergedInPlanRewritten.in.Groom.Ended

	for name, c := range map[string]struct {
		h    *hist
		want Decision
	}{
		"a steward merge before the first plan":    {merged(groomed(&medium), 15), launches(tracker.StepGroom)},
		"a lead merge before code":                 {said(groomed(&small), tracker.RoleLead, tracker.CmtMerged, 15), launches(tracker.StepGroom)},
		"a merge over a due plan retry":            {retried(merged(planned(), 25), tracker.StepPlan), launches(tracker.StepGroom)},
		"a merge over a due code retry":            {retried(merged(planned(), 25), tracker.StepCode), launches(tracker.StepGroom)},
		"a read merge lets the plan retry go":      {retryRead(planned(), tracker.StepPlan), launches(tracker.StepPlan)},
		"a read merge lets the code retry go":      {retryRead(planned(), tracker.StepCode), launches(tracker.StepCode)},
		"a merge during plan amends":               {merged(planned(), 20), launches(tracker.StepGroom)},
		"a card rewritten after plan replans":      {mergedInPlanRewritten, launches(tracker.StepPlan)},
		"a merge during code amends before checks": {merged(groomed(&small).do(tracker.StepCode, tracker.ResDone), 20), launches(tracker.StepGroom)},
		"another steward comment goes on":          {said(groomed(&small), tracker.RoleSteward, "", 15), launches(tracker.StepCode)},

		"news before a back groom goes on":           {newsBeforeBack, launches(tracker.StepReview)},
		"news after a back groom amends":             {newsAfterBack, launches(tracker.StepGroom)},
		"a rework with text first rewrites the card": {rework(), launches(tracker.StepGroom)},
		"a read card lets the rework go on":          {read, launches(tracker.StepCode)},
		"a card newer than the plan replans":         {replanned, launches(tracker.StepPlan)},
		"a user comment rewrites the card":           {commented, launches(tracker.StepGroom)},
		"a review older than the card reruns":        {stale, launches(tracker.StepReview)},
		"a regroom asked for":                        {regroom, launches(tracker.StepGroom)},
		"a retry the earlier groom served goes on":   {retriedAt(-1), launches(tracker.StepCode)},
		"a retry after the card amends":              {retriedAt(0), launches(tracker.StepGroom)},
		"a comment inside an earlier groom amends":   {commentInGroom, launches(tracker.StepGroom)},
		"an answer inside an earlier groom amends":   {answerInGroom, launches(tracker.StepGroom)},
		"a comment before the groom goes on":         {commentBeforeGroom, launches(tracker.StepReview)},
		"a later groom, card kept, goes on":          {regroomedSame, launches(tracker.StepReview)},
		"a later groom, card changed, goes on":       {regroomedChanged, launches(tracker.StepReview)},
	} {
		got := Next(&c.h.in)
		if got.Kind != c.want.Kind || got.Step != c.want.Step {
			t.Errorf("%s: %+v, want %s %s", name, got, c.want.Kind, c.want.Step)
		}

		if got.Step == tracker.StepGroom && got.Role != tracker.RoleLead {
			t.Errorf("%s: the card goes to %q", name, got.Role)
		}
	}
}

// A rewritten card's questions go to the user; an amend that failed goes to the steward.
func TestCardAmendAsksAndFails(t *testing.T) {
	t.Parallel()

	asking := func(key string) *hist {
		h := issue(&small).passed().step(tracker.StepGroom, tracker.ResGroomed,
			&tracker.Output{Groom: &tracker.Groom{Asks: []string{"drop the flag?"}}})
		if key != "\x00" {
			h.asked(groomOptions(), key)
		}

		return h
	}

	failed := issue(&small).passed().do(tracker.StepGroom, tracker.ResLost)

	declined := func(key string) *hist {
		return issue(&small).passed().do(tracker.StepGroom, tracker.ResWontfix).asked(TriageOptions(tracker.StepGroom), key)
	}

	for name, c := range map[string]struct {
		h    *hist
		want string
	}{
		"its questions are put":       {asking("\x00"), AskUser},
		"an unanswered one holds":     {asking(""), Hold},
		"approved goes on":            {asking("Go"), Launch},
		"dropped closes":              {asking(keyDrop), Drop},
		"a failed amend":              {failed, Leader},
		"an unanswered wontfix holds": {declined(""), Hold},
		"a dropped wontfix closes":    {declined(keyDrop), Drop},
		"a drop with text closes it":  {declined(keyDrop).said("not needed"), Drop},
	} {
		if got := Next(&c.h.in); got.Kind != c.want || got.Kind == AskUser && got.Ask.Kind != AskGroom {
			t.Errorf("%s: %+v, want %s", name, got, c.want)
		}
	}
}

// A land that writes a file outside git waits for the user's tap.
func TestConfigLandIsTapped(t *testing.T) {
	t.Parallel()

	h := issue(&small).changed("a.go").passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Plain = []string{"config.yml"}

	if got := Next(&h.in); got.Kind != AskUser || !slices.ContainsFunc(got.Ask.Reasons, func(r Reason) bool {
		return r.Kind == ReasonPlain
	}) {
		t.Fatalf("%+v", got)
	}
}

// The steward reads what the step left open in the reason.
func TestStewardReasons(t *testing.T) {
	t.Parallel()

	q := issue(&small).step(tracker.StepCode, tracker.ResQuestion, &tracker.Output{Report: "stuck", Question: "keep the flag?"})
	if got := Next(&q.in); got.Reason != "code asks: keep the flag?" {
		t.Errorf("question: %q", got.Reason)
	}

	o := issue(&medium).step(tracker.StepPlan, tracker.ResOpen,
		&tracker.Output{Report: "two ways", Plan: &tracker.Plan{Options: []string{"split the hook", "keep one hook"}}})
	if got := Next(&o.in); got.Reason != "the plan is open: two ways; split the hook; keep one hook" {
		t.Errorf("open plan: %q", got.Reason)
	}

	r := issue(&medium).passed().blockers().passed().blockers().step(tracker.StepGroom, tracker.ResGroomed,
		&tracker.Output{Groom: &tracker.Groom{}})
	if got := Next(&r.in); got.Reason != "review still blocked after 2 rounds; "+KeptCard {
		t.Errorf("rounds: %q", got.Reason)
	}
}

func TestStepQuestionAnsweredByGroom(t *testing.T) {
	t.Parallel()

	planned := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 1, Plan: true, Design: tracker.DesignNone, Land: tracker.LandAuto}
	asked := func(h *hist, step, result string) *hist {
		return h.step(step, result, &tracker.Output{Question: "a or b?"})
	}
	withPlan := func() *hist { return issue(&planned).replanned() }

	for _, c := range []struct {
		name string
		h    *hist
		want string
	}{
		{"no plan in the shape", asked(issue(&small), tracker.StepCode, tracker.ResQuestion).groomed(false), tracker.StepCode},
		{"a plan older than the card", asked(withPlan(), tracker.StepCode, tracker.ResQuestion).groomed(false), tracker.StepPlan},
		{"a kept card", asked(withPlan(), tracker.StepCode, tracker.ResQuestion).
			step(tracker.StepGroom, tracker.ResGroomed, &tracker.Output{Groom: &tracker.Groom{}}), tracker.StepCode},
		{"no plan step yet", asked(issue(&planned), tracker.StepCode, tracker.ResQuestion).groomed(false), tracker.StepPlan},
		{"an open plan", asked(issue(&planned), tracker.StepPlan, tracker.ResOpen).groomed(false), tracker.StepPlan},
	} {
		if got := Next(&c.h.in); got.Kind != Launch || got.Step != c.want {
			t.Errorf("%s: %+v, want %s", c.name, got, c.want)
		}
	}

	back := asked(issue(&small), tracker.StepCode, tracker.ResQuestion).do(tracker.StepGroom, tracker.ResBack)
	if got := Next(&back.in); got.Kind != Leader {
		t.Errorf("a groom sent back: %+v, want the leader", got)
	}
}

func needsAsk(h *hist, needs ...string) *hist {
	return h.step(tracker.StepCode, tracker.ResQuestion, &tracker.Output{Question: "a file is missing", Needs: needs})
}

func TestCodeAskReplansInScopeFiles(t *testing.T) {
	t.Parallel()

	planned := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 1, Plan: true, Design: tracker.DesignNone, Land: tracker.LandAuto}

	for _, c := range []struct {
		name  string
		h     *hist
		step  string
		files []string
	}{
		{"plan", needsAsk(issue(&planned).replanned(), "app/a.go"), tracker.StepPlan, []string{"app/a.go"}},
		{"three files", needsAsk(issue(&planned).replanned(), "a.go", "b.go", "c.go"), tracker.StepPlan, []string{"a.go", "b.go", "c.go"}},
		{"no plan in the shape", needsAsk(issue(&small), "app/a.go"), tracker.StepGroom, []string{"app/a.go"}},
		{"other files than the earlier replan", needsAsk(needsAsk(issue(&planned).replanned(), "a.go").do(tracker.StepPlan, tracker.ResPlan), "b.go"),
			tracker.StepPlan, []string{"b.go"}},
	} {
		got := Next(&c.h.in)
		if got.Kind != Launch || got.Step != c.step || !slices.Equal(got.Add, c.files) {
			t.Errorf("%s: %+v, want %s adding %v", c.name, got, c.step, c.files)
		}
	}
}

func TestCodeAskOutOfScopeGoesToSteward(t *testing.T) {
	t.Parallel()

	planned := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 1, Plan: true, Design: tracker.DesignNone, Land: tracker.LandAuto}
	withPlan := func() *hist { return issue(&planned).replanned() }

	for _, c := range []struct {
		name string
		h    *hist
	}{
		{"protected", needsAsk(withPlan(), ".claude/agents/coder.md")},
		{"risky", needsAsk(withPlan(), "app/internal/gate/x.go")},
		{"four files", needsAsk(withPlan(), "a.go", "b.go", "c.go", "d.go")},
		{"no needs", needsAsk(withPlan())},
		{"absolute", needsAsk(withPlan(), "/etc/a.go")},
		{"outside the repo", needsAsk(withPlan(), "../a.go")},
		{"duplicate", needsAsk(withPlan(), "a.go", "a.go")},
		{"same files again", needsAsk(needsAsk(withPlan(), "a.go").do(tracker.StepPlan, tracker.ResPlan), "a.go")},
		{"in the plan", needsAsk(issue(&planned).step(tracker.StepPlan, tracker.ResPlan,
			&tracker.Output{Plan: &tracker.Plan{Files: []contract.File{{Path: "a.go"}}}}), "a.go")},
		{"blocked", issue(&planned).replanned().step(tracker.StepCode, tracker.ResBlocked, &tracker.Output{Needs: []string{"a.go"}})},
	} {
		if got := Next(&c.h.in); got.Kind != Leader || got.Add != nil {
			t.Errorf("%s: %+v, want the leader", c.name, got)
		}
	}
}

// After the dispute amend an issue's leader reason names plan-check paths and still ends with KeptCard.
func TestDisputePlanCheckBlockers(t *testing.T) {
	t.Parallel()

	outside := contract.Finding{Check: contract.CheckPlan, Severity: contract.SeverityBlocker, Path: "a.go", Text: "outside the plan"}
	other := contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Text: "nil deref"}
	groomed := &tracker.Output{Groom: &tracker.Groom{}}

	review := func(findings ...contract.Finding) *hist {
		return issue(&small).passed().step(tracker.StepReview, tracker.ResFindings, &tracker.Output{Findings: findings}).
			step(tracker.StepGroom, tracker.ResGroomed, groomed)
	}

	only := review(outside, outside)
	if got := Next(&only.in); got.Kind != Leader || got.Reason != "review still blocked after 1 rounds; only plan-check blockers "+
		"(a.go): retry plan with these paths in text, or retry code to revert them; "+KeptCard {
		t.Errorf("plan-check only: %+v", got)
	}

	mixed := review(outside, other)
	if got := Next(&mixed.in); got.Reason != "review still blocked after 1 rounds; "+KeptCard {
		t.Errorf("mixed: %q", got.Reason)
	}
}

// Blockers past the rounds go to the lead with the blockers; news since rides along with the same amend.
func TestDisputeGoesToLead(t *testing.T) {
	t.Parallel()

	h := issue(&small).passed().blockers()

	got := Next(&h.in)
	if got.Kind != Launch || got.Step != tracker.StepGroom || got.Role != tracker.RoleLead || got.Reason != ReasonDispute ||
		len(got.Dispute) != 1 || got.Dispute[0].Text != "nil deref" {
		t.Fatalf("%+v", got)
	}

	h.in.Comments = []tracker.Comment{{Author: tracker.AuthorUser, At: 100}}
	if got = Next(&h.in); got.Reason != ReasonDispute {
		t.Fatalf("a comment since dropped the dispute: %+v", got)
	}
}

// A large issue's rounds reach rounds_steward together with its dispute rounds: the lead's amend still comes first.
func TestLargeDisputeBeforeTheCap(t *testing.T) {
	t.Parallel()

	large := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 3, Design: tracker.DesignNone, Land: tracker.LandAuto}
	h := issue(&large).passed().blockers().passed().blockers().passed().blockers()

	if got := Next(&h.in); got.Step != tracker.StepGroom || got.Reason != ReasonDispute {
		t.Fatalf("%+v", got)
	}
}

func TestDesignDisputeGoesToLead(t *testing.T) {
	t.Parallel()

	design := issue(&uiM).changed("ui/src/a.tsx").passed().do(tracker.StepReview, tracker.ResClean)
	for range DefaultLimits().DesignRounds {
		design.step(tracker.StepDesign, tracker.ResFindings,
			&tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "clipped"}}})
	}

	if got := Next(&design.in); got.Reason != ReasonDispute || got.Dispute[0].Text != "clipped" {
		t.Fatalf("design: %+v", got)
	}
}

// A dispute amend that kept the card hands the issue to the steward; one that failed is the card's own failure.
func TestKeptCardGoesToSteward(t *testing.T) {
	t.Parallel()

	kept := issue(&small).passed().blockers().step(tracker.StepGroom, tracker.ResGroomed, &tracker.Output{Groom: &tracker.Groom{}})
	if got := Next(&kept.in); got.Kind != Leader || !strings.HasSuffix(got.Reason, KeptCard) {
		t.Fatalf("kept: %+v", got)
	}

	lost := issue(&small).passed().blockers().do(tracker.StepGroom, tracker.ResLost)
	if got := Next(&lost.in); got.Kind != Leader || strings.HasSuffix(got.Reason, KeptCard) {
		t.Fatalf("lost: %+v", got)
	}

	again := issue(&small).passed().blockers().step(tracker.StepGroom, tracker.ResGroomed, &tracker.Output{Groom: &tracker.Groom{}}).
		passed().blockers()
	if got := Next(&again.in); got.Reason != ReasonDispute {
		t.Fatalf("a new round past the kept card disputes again: %+v", got)
	}
}

// A card the dispute changed restarts the rounds: the coder works to the new card.
func TestChangedCardRestartsRounds(t *testing.T) {
	t.Parallel()

	h := issue(&small).passed().blockers().step(tracker.StepGroom, tracker.ResGroomed, &tracker.Output{Groom: &tracker.Groom{}})
	h.in.CardAt = h.in.Steps[len(h.in.Steps)-1].Ended

	if got := Next(&h.in); got.Kind != Launch || got.Step != tracker.StepCode {
		t.Fatalf("changed card: %+v", got)
	}

	h.passed().blockers()

	if got := Next(&h.in); got.Reason != ReasonDispute {
		t.Fatalf("a blocked round after the new card: %+v", got)
	}
}

func lastEndedAt(h *hist) int64 { return h.in.Steps[len(h.in.Steps)-1].Ended }

// approvedMockup is a major shape whose plan and mockup are done and the mockup approved.
func approvedMockup(sh *tracker.Shape) *hist {
	h := issue(sh).changed("ui/src/hero.tsx")
	if sh.Plan {
		h.do(tracker.StepPlan, tracker.ResPlan)
		h.in.PlanAt = lastEndedAt(h)
	}

	return h.do(tracker.StepMockup, tracker.ResDone).asked(mockupOptions(), "Approve")
}

// groomed adds the lead's amend that changed the card.
func (h *hist) groomed(redraw bool) *hist {
	h.step(tracker.StepGroom, tracker.ResGroomed, &tracker.Output{Groom: &tracker.Groom{Redraw: redraw}})
	h.in.CardAt = lastEndedAt(h)

	return h
}

// replanned adds a plan that reads the card as it stands.
func (h *hist) replanned() *hist {
	h.do(tracker.StepPlan, tracker.ResPlan)
	h.in.PlanAt = lastEndedAt(h)

	return h
}

func designBlockers(h *hist) *hist {
	for range DefaultLimits().DesignRounds {
		h.step(tracker.StepDesign, tracker.ResFindings,
			&tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "clipped"}}})
	}

	return h
}

func notMockup() func(Decision) bool {
	return func(d Decision) bool {
		return d.Step != tracker.StepMockup && (d.Kind != AskUser || d.Ask.Kind != AskMockup)
	}
}

// Blockers past the rounds change the card, not the approved mockup: the plan reruns and the coder goes on.
func TestApprovedMockupSurvivesDisputes(t *testing.T) {
	t.Parallel()

	review := approvedMockup(&major).passed().blockers().passed().blockers()
	if got := Next(&review.in); got.Reason != ReasonDispute {
		t.Fatalf("review blockers past the rounds: %+v", got)
	}

	design := designBlockers(approvedMockup(&major).passed().do(tracker.StepReview, tracker.ResClean))
	if got := Next(&design.in); got.Reason != ReasonDispute {
		t.Fatalf("design blockers past the rounds: %+v", got)
	}

	for name, h := range map[string]*hist{"review": review, "design": design} {
		h.groomed(false)
		expect(t, h, name+": a changed card replans", steps(tracker.StepPlan))
		expect(t, h.replanned(), name+": the new plan codes without a new mockup", steps(tracker.StepCode))
		expect(t, h, name+": no mockup is asked", notMockup())
	}
}

func TestRedrawLaunchesMockup(t *testing.T) {
	t.Parallel()

	h := approvedMockup(&major).passed().blockers().passed().blockers().groomed(true)
	expect(t, h, "a redraw card replans", steps(tracker.StepPlan))
	expect(t, h.replanned(), "the new plan draws again", steps(tracker.StepMockup))
	expect(t, h.do(tracker.StepMockup, tracker.ResDone), "the redraw is put to the user", asks(AskMockup))

	h.asked(mockupOptions(), "Approve")
	expect(t, h, "the approved redraw codes", steps(tracker.StepCode))

	h.passed().blockers().passed().blockers().groomed(false)
	expect(t, h, "a later dispute without redraw replans", steps(tracker.StepPlan))
	expect(t, h.replanned(), "and then codes, keeping the redraw", steps(tracker.StepCode))
	expect(t, h, "without a new mockup", notMockup())

	noPlan := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignMockup, Land: tracker.LandAuto}
	expect(t, approvedMockup(&noPlan).groomed(true), "a redraw card without a plan draws", steps(tracker.StepMockup))
	expect(t, approvedMockup(&noPlan).groomed(false), "a card without redraw codes", steps(tracker.StepCode))

	unanswered := issue(&major).changed("ui/src/hero.tsx").do(tracker.StepPlan, tracker.ResPlan).do(tracker.StepMockup, tracker.ResDone)
	expect(t, unanswered.do(tracker.StepPlan, tracker.ResPlan), "an unapproved mockup is drawn after a plan", steps(tracker.StepMockup))

	reworked := issue(&major).changed("ui/src/hero.tsx").do(tracker.StepPlan, tracker.ResPlan).do(tracker.StepMockup, tracker.ResDone).
		asked(mockupOptions(), keyRework)
	expect(t, reworked.do(tracker.StepPlan, tracker.ResPlan), "a reworked mockup is drawn after a plan", steps(tracker.StepMockup))
}

func TestMockupApprovalSettlesBeforeCode(t *testing.T) {
	t.Parallel()

	noPlan := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignMockup, Land: tracker.LandAuto}
	drawn := func(sh *tracker.Shape, by string) *hist {
		h := issue(sh).changed("ui/src/hero.tsx").groomed(false)
		h.in.Item.Approvals = []tracker.Approval{{Bind: tracker.BindBefore + tracker.StepCode, By: by}}

		if sh.Plan {
			h.replanned()
		}

		return h.do(tracker.StepMockup, tracker.ResDone).asked(mockupOptions(), "Approve")
	}
	holds := func(h *hist, what string, want bool) {
		t.Helper()

		d := Next(&h.in)
		if d.Step != tracker.StepCode {
			t.Fatalf("%s: next is not code: %+v", what, d)
		}

		if f := DecideMove(&h.in, &d); (f.Effects.Approval != nil) != want {
			t.Fatalf("%s: approval %+v, want asked %v", what, f.Effects.Approval, want)
		}
	}

	holds(drawn(&major, tracker.ApproveUser), "an approved mockup", false)
	holds(drawn(&noPlan, tracker.ApproveUser), "an approved mockup without a plan", false)
	holds(drawn(&noPlan, tracker.ApproveUser).groomed(false), "an amend without redraw", false)
	holds(drawn(&major, tracker.ApproveUser).replanned(), "a plan newer than the mockup", true)
	holds(drawn(&major, "guard"), "an agent's approval", true)

	redrawn := drawn(&major, tracker.ApproveUser).groomed(true).replanned().do(tracker.StepMockup, tracker.ResDone)
	expect(t, redrawn, "the redraw is put to the user", asks(AskMockup))
	holds(redrawn.asked(mockupOptions(), "Approve"), "an approved redraw", false)

	deputy := drawn(&major, tracker.ApproveUser)
	deputy.in.Asks[0].By = tracker.AuthorDeputy
	holds(deputy, "the deputy's Approve", true)

	plain := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 2, Plan: true, Land: tracker.LandAuto}
	unDrawn := issue(&plain).groomed(false).replanned()
	unDrawn.in.Item.Approvals = []tracker.Approval{{Bind: tracker.BindBefore + tracker.StepCode, By: tracker.ApproveUser}}
	holds(unDrawn, "an issue without a mockup", true)
}

func TestRegroomToMockupDrawsFirst(t *testing.T) {
	t.Parallel()

	for name, files := range map[string][]string{"clean": nil, "conflicted": {"a.go"}} {
		sh := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignCheck, Land: tracker.LandAuto}
		h := issue(&sh).changed("ui/src/hero.tsx", "CLAUDE.md").passed().do(tracker.StepReview, tracker.ResClean).
			do(tracker.StepDesign, tracker.ResClean)
		expect(t, h, name+": the result is shown", asks(AskFinal))

		h.asked(finalOptions(false, false, false), keyRework)
		h.in.Item.Shape.Design = tracker.DesignMockup
		conflicted(h.groomed(false), files...)
		expect(t, h, name+": the new card draws before code", steps(tracker.StepMockup))
		expect(t, h.do(tracker.StepMockup, tracker.ResDone), name+": the mockup is put to the user", asks(AskMockup))
		expect(t, h.asked(mockupOptions(), "Approve"), name+": the approved mockup codes", steps(tracker.StepCode))
	}
}

var (
	capShape   = tracker.Shape{Review: tracker.ReviewOpus, Rounds: 9, Design: tracker.DesignCheck, Land: tracker.LandAuto}
	capNoRev   = tracker.Shape{Review: tracker.ReviewNone, Rounds: 9, Design: tracker.DesignCheck, Land: tracker.LandAuto}
	capBlocker = []contract.Finding{{Severity: contract.SeverityBlocker, Text: "nil deref"}}
)

// capped is an issue changing ui/ with room for many rounds before the lead is asked.
func capped(sh *tracker.Shape) *hist {
	h := issue(sh).changed("ui/src/a.tsx")
	h.in.Limits = DefaultLimits()
	h.in.Limits.DesignRounds = 9

	return h
}

// cycle adds a code, a passed checks and a round of the check with a blocker.
func (h *hist) cycle(check string) *hist {
	return h.passed().step(check, tracker.ResFindings, &tracker.Output{Findings: capBlocker})
}

// cycles adds n cycles of review with blockers.
func (h *hist) cycles(n int) *hist {
	for range n {
		h.cycle(tracker.StepReview)
	}

	return h
}

// retried records a retry of code at the newest step.
func (h *hist) retried() *hist {
	h.in.RetryStep, h.in.RetriedAfter = tracker.StepCode, h.next
	h.in.RetrySeq++

	return h
}

func handsOver(prefix string) func(Decision) bool {
	return func(d Decision) bool {
		return d.Kind == Leader && strings.HasPrefix(d.Reason, prefix) && strings.Contains(d.Reason, "`retry`") &&
			strings.Contains(d.Reason, "`accept`")
	}
}

func asksCap() func(Decision) bool {
	return func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskCap }
}

func launchesStep(step string) func(Decision) bool {
	return func(d Decision) bool { return d.Kind == Launch && d.Step == step }
}

func TestCapsTable(t *testing.T) {
	t.Parallel()

	cleanRounds := func(n int) *hist {
		h := capped(&capShape)

		for k := range n {
			h.in.Tree = "tree" + strings.Repeat("x", k)
			h.passed().do(tracker.StepReview, tracker.ResClean)
		}

		h.in.Tree = "tree-new"

		return h.passed()
	}

	designRounds := func(n int) *hist {
		h := capped(&capNoRev)

		for range n {
			h.cycle(tracker.StepDesign)
		}

		return h
	}

	// cleaned adds a clean review of the tree as it stands, then moves the tree.
	cleaned := func(h *hist) *hist {
		h.do(tracker.StepReview, tracker.ResClean)
		h.in.Tree += "x"

		return h
	}
	movedAfterClean := func(blocked int) *hist {
		return cleaned(capped(&capShape).cycles(blocked).passed()).passed()
	}
	designAfterClean := func() *hist {
		h := capped(&capShape).cycles(2).passed().do(tracker.StepReview, tracker.ResClean).
			step(tracker.StepDesign, tracker.ResFindings, &tracker.Output{Findings: capBlocker})
		h.in.Tree = "tree-new"

		return h.passed()
	}
	mixed := func(n int) *hist {
		h := capped(&capShape)
		for range n {
			cleaned(h.cycles(1).passed())
		}

		return h
	}

	for name, c := range map[string]struct {
		h  *hist
		ok func(Decision) bool
	}{
		"three blockers then a clean one, new tree": {movedAfterClean(3), launchesStep(tracker.StepReview)},
		"six blockers then a clean one, new tree":   {movedAfterClean(6), launchesStep(tracker.StepReview)},
		"a design blocker after a clean review":     {designAfterClean(), launchesStep(tracker.StepReview)},
		"a first blocker after clean rounds":        {cleanRounds(5).step(tracker.StepReview, tracker.ResFindings, &tracker.Output{Findings: capBlocker}), launchesStep(tracker.StepCode)},
		"blockers between clean rounds hand over":   {mixed(2).cycles(1), handsOver("review reached 3 rounds")},
		"a sixth blocker between clean rounds asks": {mixed(5).retried().cycles(1), asksCap()},
		"should rounds count": {capped(&capShape).cycles(2).passed().shoulds(tracker.StepReview).passed(),
			handsOver("review reached 3 rounds")},
		"review below the first cap codes":   {capped(&capShape).cycles(2), launchesStep(tracker.StepCode)},
		"review at the first cap hands over": {capped(&capShape).cycles(3), handsOver("review reached 3 rounds")},
		"design below the first cap codes":   {designRounds(2), launchesStep(tracker.StepCode)},
		"design at the first cap hands over": {designRounds(3), handsOver("design reached 3 rounds")},
		"clean rounds pass the cap, review":  {cleanRounds(3), launchesStep(tracker.StepReview)},
		"two clean rounds launch another":    {cleanRounds(2), launchesStep(tracker.StepReview)},
		"review at the second cap asks":      {capped(&capShape).cycles(3).retried().cycles(3), asksCap()},
		"design at the second cap asks":      {designRounds(3).retried().cycle(tracker.StepDesign).cycle(tracker.StepDesign).cycle(tracker.StepDesign), asksCap()},
		"between the caps a retry goes on":   {capped(&capShape).cycles(3).retried().cycles(2), launchesStep(tracker.StepCode)},
		"a due retry passes the first cap":   {capped(&capShape).cycles(3).retried(), launchesStep(tracker.StepCode)},
		"a due retry passes the second cap":  {capped(&capShape).cycles(6).retried(), launchesStep(tracker.StepCode)},
		"a lost review reruns at the cap": {capped(&capShape).cycles(3).passed().do(tracker.StepReview, tracker.ResLost),
			launchesStep(tracker.StepReview)},
	} {
		if got := Next(&c.h.in); !c.ok(got) {
			t.Errorf("%s: %+v", name, got)
		}
	}

	narrow := capped(&capShape).cycles(2)
	narrow.in.Limits.RoundsSteward, narrow.in.Limits.RoundsUser = 2, 4

	expect(t, narrow, "a lowered first cap hands over", handsOver("review reached 2 rounds"))

	if err := (&Config{Issues: IssueLimits{DesignRounds: 1, CheckFails: 1, SentBack: 1, RoundsSteward: 3, RoundsUser: 3},
		Parts: PartLimits{CheckFails: 1, CIFails: 1}}).Validate(); err == nil {
		t.Error("equal caps are valid")
	}

	if err := DefaultConfig().Validate(); err != nil {
		t.Errorf("default config: %v", err)
	}
}

func TestCapRetryGoesOn(t *testing.T) {
	t.Parallel()

	h := capped(&capShape).cycles(3)
	expect(t, h, "the first cap hands over", handsOver("review reached 3 rounds"))

	h.retried()
	expect(t, h, "the retry reruns code", launchesStep(tracker.StepCode))
	expect(t, h.passed(), "the next round runs", launchesStep(tracker.StepReview))

	// Each cycle adds a review round and a design round; design reaches three after the retry.
	h.do(tracker.StepReview, tracker.ResClean)
	expect(t, h, "design starts", launchesStep(tracker.StepDesign))

	h.step(tracker.StepDesign, tracker.ResFindings, &tracker.Output{Findings: capBlocker})
	expect(t, h, "design one codes", launchesStep(tracker.StepCode))
	h.passed().do(tracker.StepReview, tracker.ResClean).step(tracker.StepDesign, tracker.ResFindings, &tracker.Output{Findings: capBlocker})
	expect(t, h, "design two codes", launchesStep(tracker.StepCode))
	h.passed().do(tracker.StepReview, tracker.ResClean).step(tracker.StepDesign, tracker.ResFindings, &tracker.Output{Findings: capBlocker})
	expect(t, h, "design three hands over again", handsOver("design reached 3 rounds"))
}

func TestCapNotReset(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(*hist){
		"a retry older than the rounds": func(h *hist) { h.in.RetryStep, h.in.RetriedAfter = tracker.StepCode, 1 },
		"a new card":                    func(h *hist) { h.in.CardAt = 1 << 20 },
		"a new groom":                   func(h *hist) { h.in.Groom = &tracker.Step{ID: 99, Step: tracker.StepGroom, Started: 1 << 20} },
	} {
		h := capped(&capShape).cycles(3)
		change(h)

		if got := Next(&h.in); !handsOver("review reached 3 rounds")(got) {
			t.Errorf("%s: %+v", name, got)
		}
	}

	// Two rounds in an earlier attempt and one in this one reach the cap.
	past := capped(&capShape).cycles(2)
	prev := past.in.Steps
	past.in.Steps, past.in.Past, past.in.Item.Attempt = nil, prev, 1
	past.next += 5
	past.cycles(1)

	expect(t, past, "the rounds of an earlier attempt count", handsOver("review reached 3 rounds"))
}

func TestCapContinueRestarts(t *testing.T) {
	t.Parallel()

	h := capped(&capShape).cycles(3).retried().cycles(3)
	expect(t, h, "six rounds ask the user", asksCap())

	h.asked(capOptions(), "Continue")
	expect(t, h, "Continue goes on with the coder", launchesStep(tracker.StepCode))

	h.cycles(2)
	expect(t, h, "two new rounds go on", launchesStep(tracker.StepCode))

	h.cycles(1)
	expect(t, h, "the third new round hands over again", handsOver("review reached 3 rounds"))
}

// The deputy's Continue of a capped check starts the round count anew; no other answer of the deputy does.
func TestDeputyReworkKeepsRounds(t *testing.T) {
	t.Parallel()

	reworked := func(h *hist, by string) *hist {
		h.passed().do(tracker.StepReview, tracker.ResClean).do(tracker.StepDesign, tracker.ResClean)
		h.asked(finalOptions(false, false, false), keyRework)
		h.in.Asks[len(h.in.Asks)-1].By = by

		return h
	}

	for by, want := range map[string]func(Decision) bool{
		tracker.AuthorUser:   launchesStep(tracker.StepCode),
		tracker.AuthorDeputy: handsOver("review reached 3 rounds"),
	} {
		expect(t, reworked(capped(&capShape).cycles(2), by).cycles(1), "the third round, after a Rework by "+by, want)
	}

	for by, want := range map[string]string{tracker.AuthorUser: tracker.StepCode, tracker.AuthorDeputy: tracker.StepGroom} {
		expect(t, reworked(issue(&medium).passed().blockers(), by).passed().blockers(), "two rounds around a Rework by "+by, launchesStep(want))
	}

	h := capped(&capShape).cycles(3).retried().cycles(3).asked(capOptions(), "Continue")
	h.in.Asks[0].By = tracker.AuthorDeputy

	expect(t, h, "the deputy's Continue goes on with the coder", launchesStep(tracker.StepCode))
	expect(t, h.cycles(2), "two new rounds go on", launchesStep(tracker.StepCode))
}

func TestRetryRefused(t *testing.T) {
	t.Parallel()

	at := capped(&capShape).cycles(3).retried().cycles(3)

	for step, want := range map[string]bool{
		tracker.StepReview: true, tracker.StepCode: true, tracker.StepPlan: true, tracker.StepGroom: true,
		tracker.StepChecks: false, tracker.StepDesign: false,
	} {
		if got := RetryRefused(&at.in, step) != ""; got != want {
			t.Errorf("retry %s at the second cap: refused %t, want %t", step, got, want)
		}
	}

	below := capped(&capShape).cycles(5)
	for _, step := range []string{tracker.StepReview, tracker.StepCode, tracker.StepPlan, tracker.StepGroom} {
		if msg := RetryRefused(&below.in, step); msg != "" {
			t.Errorf("retry %s below the second cap: %s", step, msg)
		}
	}

	clean := capped(&capShape)
	for k := range 6 {
		clean.in.Tree = "tree" + strings.Repeat("x", k)
		clean.passed().do(tracker.StepReview, tracker.ResClean)
	}

	mixed := capped(&capShape)
	for k := range 5 {
		mixed.cycles(1).passed().do(tracker.StepReview, tracker.ResClean)
		mixed.in.Tree = "tree" + strings.Repeat("x", k)
	}

	mixed.cycles(1)

	for name, c := range map[string]struct {
		h    *hist
		step string
		want bool
	}{
		"code after clean rounds":                    {clean, tracker.StepCode, false},
		"review after six clean rounds":              {clean, tracker.StepReview, false},
		"review after blockers between clean rounds": {mixed, tracker.StepReview, true},
		"a part's review":                            {part(&partS), tracker.StepReview, false},
		"a pull request's groom":                     {placed(), tracker.StepGroom, true},
		"a pull request's plan":                      {placed(), tracker.StepPlan, true},
		"a pull request's code":                      {placed(), tracker.StepCode, true},
		"a pull request's review":                    {placed(), tracker.StepReview, false},
		"a pull request's checks":                    {placed(), tracker.StepChecks, false},
	} {
		if msg := RetryRefused(&c.h.in, c.step); msg != "" != c.want {
			t.Errorf("%s: refused %q, want %t", name, msg, c.want)
		}
	}
}

func accepts(h *hist) *hist {
	h.in.Accepted = &tracker.Accepted{Seq: 5, After: h.next, Ask: int64(len(h.in.Asks)), Attempt: h.in.Item.Attempt}

	return h
}

func TestCapAcceptAnswer(t *testing.T) {
	t.Parallel()

	h := capped(&capShape).cycles(3).retried().cycles(3)
	h.asked(capOptions(), keySkip)
	expect(t, h, "an answered Skip to Land accepts", func(d Decision) bool { return d.Kind == Accept })

	accepts(h)
	expect(t, h, "after the accept the answered ask is not followed", func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal })
}

func TestTapReasonsAcceptedNamesActor(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{"good enough": "steward: good enough", "": "steward"} {
		h := accepts(issue(&small).passed())
		h.in.Accepted.Actor, h.in.Accepted.Text = tracker.RoleSteward, text

		var items []string

		for _, r := range TapReasons(&h.in) {
			if r.Kind == ReasonAccepted {
				items = r.Items
			}
		}

		if !slices.Equal(items, []string{want}) {
			t.Errorf("text %q: items %q, want %q", text, items, want)
		}
	}
}

func TestAcceptedGoesToLand(t *testing.T) {
	t.Parallel()

	for name, h := range map[string]*hist{
		"blockers": accepts(issue(&small).passed().blockers()),
		"clean":    accepts(issue(&small).passed().do(tracker.StepReview, tracker.ResClean)),
		"nothing":  accepts(issue(&small).passed()),
		"design":   accepts(capped(&capShape).passed().do(tracker.StepReview, tracker.ResClean).step(tracker.StepDesign, tracker.ResFindings, &tracker.Output{Findings: capBlocker})),
	} {
		// A comment after the card was read would start the lead.
		h.in.Groom = &tracker.Step{ID: 90, Step: tracker.StepGroom, Started: 1}
		h.in.Comments = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, At: 1 << 20}}

		got := Next(&h.in)
		if got.Kind != AskUser || got.Ask.Kind != AskFinal || !slices.ContainsFunc(got.Ask.Reasons, func(r Reason) bool { return r.Kind == ReasonAccepted }) {
			t.Errorf("%s: %+v", name, got)
		}
	}

	h := accepts(issue(&small).passed().blockers())
	if msg := landable(&h.in); msg != "" {
		t.Errorf("landable after an accept: %s", msg)
	}

	h.in.Tree = "other"
	if msg := landable(&h.in); msg == "" {
		t.Error("landable on a tree the checks have not passed on")
	}

	h = accepts(issue(&small).passed().blockers())
	h.asked(finalOptions(false, false, false), tracker.ActLand)
	h.in.Asks[0].AnswerKey = "Land"

	if got := Next(&h.in); got.Kind != Land {
		t.Errorf("an answered Land lands: %+v", got)
	}

	h = accepts(issue(&small).passed().blockers())
	h.in.Asks = []tracker.Ask{{ID: 3, Step: h.in.Steps[len(h.in.Steps)-1].ID, Options: finalOptions(false, false, false), Answered: 1 << 20, AnswerKey: "Land"}}

	if got := Next(&h.in); got.Kind != Land {
		t.Errorf("a Land answered after the accept lands: %+v", got)
	}

	h = accepts(issue(&small).passed().blockers())
	h.in.Asks = []tracker.Ask{{ID: 3, Step: h.in.Steps[len(h.in.Steps)-1].ID, Options: finalOptions(false, false, false)}}
	expect(t, h, "an open question holds", func(d Decision) bool { return d.Kind == Hold })

	h = accepts(issue(&small).passed().blockers())
	h.in.Unanswered = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, Body: "later"}}
	expect(t, h, "a comment after the accept goes to the steward", func(d Decision) bool { return d.Kind == Leader })
}

func TestAcceptedChecks(t *testing.T) {
	t.Parallel()

	h := accepts(issue(&small).passed().blockers())
	h.in.Tree = "t2"
	expect(t, h, "a changed tree runs checks", launchesStep(tracker.StepChecks))

	h.do(tracker.StepChecks, tracker.ResPassed)
	expect(t, h, "then the Land question", func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal })

	same := accepts(issue(&small).passed().blockers())
	expect(t, same, "the same tree goes straight to the question", func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal })

	failed := accepts(issue(&small).passed().blockers().do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed))
	expect(t, failed, "failed checks go to the coder", launchesStep(tracker.StepCode))

	coded := accepts(issue(&small).passed().blockers())
	coded.in.Accepted.After = 0
	coded.do(tracker.StepCode, tracker.ResDone)
	coded.in.Tree = "t2"
	expect(t, coded, "a coder fix reruns the checks", launchesStep(tracker.StepChecks))

	conflict := accepts(issue(&small).passed().blockers())
	conflict.in.Conflict = []string{"a.go"}
	expect(t, conflict, "a conflict goes to the coder", launchesStep(tracker.StepCode))

	blocked := accepts(issue(&small).passed().blockers())
	blocked.in.Accepted.After = 0
	blocked.do(tracker.StepCode, tracker.ResBlocked)
	expect(t, blocked, "a blocked coder goes to the steward", func(d Decision) bool { return d.Kind == Leader })

	fails := accepts(issue(&small).passed().blockers())
	fails.in.Accepted.After = 0

	for range 3 {
		fails.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed)
	}

	expect(t, fails, "failed checks in a row go to the steward", func(d Decision) bool { return d.Kind == Leader })
}

func TestAcceptedStoppedStep(t *testing.T) {
	t.Parallel()

	bare := issue(&small).passed().blockers().do(tracker.StepReview, tracker.ResStopped)
	expect(t, bare, "a stopped step is the steward's without an accept", func(d Decision) bool { return d.Kind == Leader })

	h := accepts(issue(&small).passed().blockers().do(tracker.StepReview, tracker.ResStopped))
	expect(t, h, "a step the accept stopped hands over to nobody", func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal })

	late := accepts(issue(&small).passed().blockers())
	late.do(tracker.StepChecks, tracker.ResStopped)
	expect(t, late, "a step stopped after the accept is the steward's", func(d Decision) bool { return d.Kind == Leader })

	old := issue(&small).passed().blockers()
	old.asked(capOptions(), "Continue")
	expect(t, accepts(old), "an old closed ask is not followed", func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal })
}

func TestAcceptedAfterCodeQuestion(t *testing.T) {
	t.Parallel()

	isFinal := func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal }

	h := accepts(issue(&small).passed().blockers().do(tracker.StepCode, tracker.ResQuestion))
	expect(t, h, "a code question the accept answered goes to the Land question", isFinal)

	h.in.Tree = "t2"
	expect(t, h, "a changed tree runs checks", launchesStep(tracker.StepChecks))

	late := accepts(issue(&small).passed().blockers())
	late.do(tracker.StepCode, tracker.ResQuestion)
	expect(t, late, "a code question after the accept goes to the steward", func(d Decision) bool { return d.Kind == Leader })
}

func TestAcceptedAfterCodeBlocked(t *testing.T) {
	t.Parallel()

	h := accepts(issue(&small).passed().blockers().do(tracker.StepCode, tracker.ResBlocked))
	expect(t, h, "a blocked coder the accept answered goes to the Land question",
		func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal })

	late := accepts(issue(&small).passed().blockers())
	late.in.Accepted.After = 0
	late.do(tracker.StepCode, tracker.ResBlocked)
	expect(t, late, "a blocked coder after the accept goes to the steward", func(d Decision) bool { return d.Kind == Leader })
}

func TestAcceptVoided(t *testing.T) {
	t.Parallel()

	inLoop := func(d Decision) bool { return d.Kind == Launch && d.Step != tracker.StepChecks }

	rework := accepts(issue(&small).passed().blockers())
	rework.asked(finalOptions(false, false, false), keyRework)
	expect(t, rework, "a Rework voids the accept", launchesStep(tracker.StepCode))

	cut := accepts(issue(&small).passed().blockers().do(tracker.StepReview, tracker.ResStopped))
	cut.in.Asks = []tracker.Ask{{ID: 1, Step: LastEnded(cut.in.Steps, tracker.StepChecks).ID, Options: finalOptions(false, false, false), Answered: 1 << 20, AnswerKey: keyRework}}
	expect(t, cut, "a Rework voids it past the step the accept stopped", launchesStep(tracker.StepCode))

	retried := accepts(issue(&small).passed().blockers())
	retried.in.RetrySeq, retried.in.AcceptRetrySeq = 99, 99
	expect(t, retried, "a newer retry voids it", inLoop)

	fresh := accepts(issue(&small).passed().blockers())
	fresh.in.Item.Attempt = 1
	expect(t, fresh, "a new attempt voids it", inLoop)
}

func TestAcceptSurvivesPatrolRetry(t *testing.T) {
	t.Parallel()

	h := accepts(issue(&small).passed().blockers())
	h.asked(finalOptions(false, false, false), keyLand)
	h.in.Carried = true
	h.in.Approved = TapReasons(&h.in)
	h.in.RetryStep, h.in.RetriedAfter, h.in.RetrySeq, h.in.AcceptRetrySeq = tracker.StepCode, h.next, 99, 0
	expect(t, h, "a patrol retry past the accept still reruns the coder", launchesStep(tracker.StepCode))

	h.do(tracker.StepCode, tracker.ResDone)
	h.in.Tree = "t2"
	expect(t, h, "the resolved tree is checked", launchesStep(tracker.StepChecks))

	h.do(tracker.StepChecks, tracker.ResPassed)
	expect(t, h, "clean checks after the retry land", func(d Decision) bool { return d.Kind == Land })
}

func TestCapOptionsReadSkipToLand(t *testing.T) {
	t.Parallel()

	for _, o := range capOptions() {
		if o.Action == tracker.ActAccept && o.Key != "Skip to Land" {
			t.Errorf("the accept option reads %q", o.Key)
		}
	}
}

func TestStandingChecksStopAtTheNewestCodeRound(t *testing.T) {
	t.Parallel()

	old := issue(&small).passed().blockers().do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
	if got := StandingChecks(old.in.Steps); len(got) != 0 {
		t.Errorf("a finding older than the newest code round: %+v", got)
	}

	fresh := issue(&small).passed().blockers().do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed).blockers()
	if got := StandingChecks(fresh.in.Steps); len(got) != 1 {
		t.Errorf("a finding newer than the newest code round: %+v", got)
	}

	for _, result := range []string{tracker.ResStopped, tracker.ResBlocked} {
		cut := issue(&small).passed().blockers().do(tracker.StepCode, result)
		if got := StandingChecks(cut.in.Steps); len(got) != 1 {
			t.Errorf("a %s code round hides the finding: %+v", result, got)
		}
	}

	design := issue(&small).passed().step(tracker.StepDesign, tracker.ResFindings, &tracker.Output{Findings: capBlocker}).
		do(tracker.StepCode, tracker.ResDone)
	if got := StandingChecks(design.in.Steps); len(got) != 0 {
		t.Errorf("a design finding older than the newest code round: %+v", got)
	}
}

func TestAcceptedNotes(t *testing.T) {
	t.Parallel()

	plain := issue(&small).passed().nits(tracker.StepReview)
	if got := Next(&plain.in); got.Kind != Land || len(got.Notes) != 1 {
		t.Errorf("nits without an accept: %+v", got)
	}

	h := accepts(issue(&small).passed().nits(tracker.StepReview))
	if got := Next(&h.in); len(got.Notes) != 0 {
		t.Errorf("nits after an accept: %+v", got.Notes)
	}

	stopped := issue(&small).passed().blockers().do(tracker.StepReview, tracker.ResStopped)
	if got := StandingChecks(stopped.in.Steps); len(got) != 1 || got[0].Text != "nil deref" {
		t.Errorf("a stopped round hides the verdict: %+v", got)
	}

	both := issue(&small).passed().blockers().step(tracker.StepDesign, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityNit, Text: "pad"}}})
	if got := StandingChecks(both.in.Steps); len(got) != 2 {
		t.Errorf("review and design findings: %+v", got)
	}
}

func TestRebasedMainRerunsChecksButKeepsCleanReview(t *testing.T) {
	t.Parallel()

	for name, h := range map[string]*hist{
		"review": issue(&small).changed("docs/a.md"),
		"design": issue(&uiM).changed("ui/src/a.tsx"),
	} {
		h.in.Base = "b1"
		h.passed().do(tracker.StepReview, tracker.ResClean)

		if name == "design" {
			h.do(tracker.StepDesign, tracker.ResClean)
		}

		expect(t, h, name+": unmoved main lands", func(d Decision) bool { return d.Kind == Land })

		h.in.Base = "b2"

		expect(t, h, name+": moved main reruns checks", launchesStep(tracker.StepChecks))

		if landable(&h.in) == "" {
			t.Fatalf("%s: a lane on a moved main is landable", name)
		}

		h.do(tracker.StepChecks, tracker.ResPassed)

		expect(t, h, name+": rerun checks land with no new check", func(d Decision) bool { return d.Kind == Land })

		if why := landable(&h.in); why != "" {
			t.Fatalf("%s: not landable after the rerun: %s", name, why)
		}
	}
}

func TestMovedContextKeepsTheReviewVerdict(t *testing.T) {
	t.Parallel()

	// moved is a lane whose reviewed change main's context moved; after changes it past the review before the checks.
	moved := func(cycles int, verdict func(*hist), after func(h *hist, review int64)) *hist {
		h := issue(&small).changed("docs/a.md")
		h.in.Base = "b1"
		h.cycles(cycles).passed()
		verdict(h)

		review := h.next
		h.in.Base, h.in.Tree, h.in.SameReview = "b2", "t2", review
		after(h, review)

		return h.do(tracker.StepChecks, tracker.ResPassed)
	}
	clean := func(h *hist) { h.do(tracker.StepReview, tracker.ResClean) }
	nothing := func(*hist, int64) {}
	lands := func(d Decision) bool { return d.Kind == Land }
	said := func(author string) func(*hist, int64) {
		return func(h *hist, review int64) {
			h.in.Comments = []tracker.Comment{{Author: author, At: review*10 + 5}}
		}
	}
	answered := func(action string) func(*hist, int64) {
		return func(h *hist, review int64) {
			h.in.Asks = []tracker.Ask{{ID: 1, Step: review, Answered: review*10 + 5, AnswerKey: "k",
				Options: []tracker.Option{{Key: "k", Action: action}}}}
		}
	}

	atCap := DefaultLimits().RoundsSteward - 1

	for name, h := range map[string]*hist{
		"clean":            moved(0, clean, nothing),
		"at the round cap": moved(atCap, clean, nothing),
		"nits only":        moved(0, func(h *hist) { h.nits(tracker.StepReview) }, nothing),
		"patrol comment":   moved(0, clean, said(tracker.RolePatrol)),
		"a Land answer":    moved(0, clean, answered(tracker.ActLand)),
	} {
		expect(t, h, name+": the verdict stands", lands)
	}

	expect(t, moved(atCap, clean, func(h *hist, _ int64) { h.in.SameReview = 0 }), "no match at the cap",
		launchesStep(tracker.StepReview))
	expect(t, moved(0, clean, func(h *hist, _ int64) { h.in.SameReview = 0 }), "no match",
		launchesStep(tracker.StepReview))

	expect(t, moved(0, clean, func(h *hist, _ int64) { h.do(tracker.StepReview, tracker.ResLost) }), "a later lost review",
		launchesStep(tracker.StepReview))

	for name, h := range map[string]*hist{
		"a changed card": moved(0, clean, func(h *hist, review int64) { h.in.CardAt = review*10 + 5 }),
		"a changed plan": moved(0, clean, func(h *hist, review int64) { h.in.PlanAt = review*10 + 5 }),
		"a code step":    moved(0, clean, func(h *hist, _ int64) { h.do(tracker.StepCode, tracker.ResStopped) }),
		"a steward text": moved(0, clean, said(tracker.RoleSteward)),
		"a user comment": moved(0, clean, said(tracker.AuthorUser)),
		"a reply answer": moved(0, clean, answered(tracker.ActReply)),
		"a code retry": moved(0, clean, func(h *hist, review int64) {
			h.in.RetryStep, h.in.RetriedAfter = tracker.StepCode, review
		}),
		"a review retry": moved(0, clean, func(h *hist, review int64) {
			h.in.RetryStep, h.in.RetriedAfter = tracker.StepReview, review
		}),
		"a should":                 moved(0, func(h *hist) { h.shoulds(tracker.StepReview) }, nothing),
		"a blocker":                moved(0, func(h *hist) { h.blockers() }, nothing),
		"another round's snapshot": moved(0, clean, func(h *hist, review int64) { h.in.SameReview = review - 1 }),
	} {
		if cleanFor(&h.in, tracker.StepReview) {
			t.Errorf("%s: the verdict still stands", name)
		}
	}
}

func TestRebasedMainRerunsChecksOnRetryRefresh(t *testing.T) {
	t.Parallel()

	h := issue(&small)
	h.in.Base = "b1"
	h.passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Base = "b2"
	h.in.RetryStep, h.in.RetriedAfter = tracker.StepReview, h.next
	h.in.RetrySeq++

	expect(t, h, "the retry launches first", launchesStep(tracker.StepReview))

	h.do(tracker.StepReview, tracker.ResClean)

	expect(t, h, "then the checks", launchesStep(tracker.StepChecks))

	h.do(tracker.StepChecks, tracker.ResPassed)

	expect(t, h, "then land", func(d Decision) bool { return d.Kind == Land })
}

func TestCodeAfterReviewReviewsAfterRebase(t *testing.T) {
	t.Parallel()

	h := issue(&small)
	h.in.Base = "b1"
	h.passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Base = "b2"
	h.passed()

	expect(t, h, "a code step after the review", launchesStep(tracker.StepReview))

	lost := issue(&small).passed().do(tracker.StepReview, tracker.ResLost).do(tracker.StepChecks, tracker.ResPassed)

	expect(t, lost, "a lost review is not carried", launchesStep(tracker.StepReview))
}

var refreshesChecks = func(d Decision) bool {
	return d.Kind == Launch && d.Step == tracker.StepChecks && d.Refresh
}

func TestChecksLaunchRefreshes(t *testing.T) {
	t.Parallel()

	expect(t, issue(&small).do(tracker.StepCode, tracker.ResDone).do(tracker.StepReview, tracker.ResClean), "after a clean review",
		refreshesChecks)
	expect(t, issue(&small).do(tracker.StepCode, tracker.ResDone).do(tracker.StepReview, tracker.ResClean).
		do(tracker.StepChecks, tracker.ResFailed).do(tracker.StepCode, tracker.ResDone).do(tracker.StepReview, tracker.ResClean),
		"after a fix of failed checks", refreshesChecks)

	stale := issue(&small)
	stale.in.Base = "b1"
	stale.passed().do(tracker.StepReview, tracker.ResClean)
	stale.in.Base = "b2"

	expect(t, stale, "a stale check reruns", refreshesChecks)
}

func TestCleanIssueQueuesItsChecks(t *testing.T) {
	t.Parallel()

	queued := func(d Decision) bool { return refreshesChecks(d) && d.Queued }
	unqueued := func(d Decision) bool { return refreshesChecks(d) && !d.Queued }
	reviewed := func(files ...string) *hist {
		return issue(&small).changed(files...).do(tracker.StepCode, tracker.ResDone).do(tracker.StepReview, tracker.ResClean)
	}
	blockedRun := func(files ...string) *hist { return reviewed(files...).do(tracker.StepChecks, tracker.ResBlocked) }
	retried := func(files ...string) *hist {
		h := reviewed(files...).do(tracker.StepChecks, tracker.ResFailed)
		h.in.RetryStep, h.in.RetriedAfter = tracker.StepChecks, h.next

		return h
	}
	// answered is a Land answered on a tree whose checks went stale as main moved.
	answered := func(approved bool) *hist {
		h := issue(&small).changed(".claude/agents/coder.md")
		h.in.Base = "b1"
		h.passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), keyLand)
		h.in.Base = "b2"

		if approved {
			h.in.Approved = TapReasons(&h.in)
		}

		return h
	}

	for name, h := range map[string]*hist{
		"finish": reviewed("docs/a.md"), "blocked rerun": blockedRun("docs/a.md"), "retry": retried("docs/a.md"),
		"answered Land": answered(true),
	} {
		expect(t, h, name+" is queued", queued)
	}

	accepted := reviewed("docs/a.md")
	accepted.in.Accepted = &tracker.Accepted{Actor: tracker.AuthorUser, After: accepted.next}

	for name, h := range map[string]*hist{
		"blocked rerun": blockedRun(".claude/a.md"), "retry": retried(".claude/a.md"),
	} {
		expect(t, h, name+" with a tap reason is not queued", unqueued)
	}

	for name, h := range map[string]*hist{
		"finish": reviewed(".claude/a.md"), "uncovered answered Land": answered(false), "accept": accepted,
	} {
		expect(t, h, name+" with a tap reason asks before the checks", func(d Decision) bool { return d.Kind == AskUser })
	}

	unreviewed := answered(true)
	unreviewed.in.Tree = "t2"
	expect(t, unreviewed, "a missing review comes first", launchesStep(tracker.StepReview))

	undesigned := uiM
	undesigned.Review = tracker.ReviewNone
	design := issue(&undesigned).changed("ui/src/a.tsx").passed().do(tracker.StepDesign, tracker.ResClean).
		asked(finalOptions(true, false, false), keyLand)
	design.in.Tree = "t2"
	design.in.Item.Extra.Skips = map[string]string{tracker.StepReview: "skipped"}
	expect(t, design, "a missing design comes first", launchesStep(tracker.StepDesign))

	unmet := issue(&small).step(tracker.StepCode, tracker.ResDone, &tracker.Output{Unmet: []string{"works"}}).
		do(tracker.StepReview, tracker.ResClean)
	expect(t, unmet, "unmet lines come first", func(d Decision) bool { return d.Kind == Leader })
}

func TestIssueReviewsBeforeChecks(t *testing.T) {
	t.Parallel()

	lands := func(d Decision) bool { return d.Kind == Land }
	coded := func(sh *tracker.Shape) *hist { return issue(sh).do(tracker.StepCode, tracker.ResDone) }

	h := coded(&uiM).changed("ui/src/a.tsx").quickPassed()
	expect(t, h, "code goes to review", launchesStep(tracker.StepReview))

	h.do(tracker.StepReview, tracker.ResClean)
	expect(t, h, "a clean review goes to design", launchesStep(tracker.StepDesign))

	h.do(tracker.StepDesign, tracker.ResClean)
	expect(t, h, "then the checks", refreshesChecks)

	if landable(&h.in) == "" {
		t.Fatal("landable before the checks")
	}

	h.do(tracker.StepChecks, tracker.ResPassed)
	expect(t, h, "passed checks land with no second review", lands)

	expect(t, coded(&prose), "no review goes to the checks", refreshesChecks)

	unreviewed := uiM
	unreviewed.Review = tracker.ReviewNone
	skipped := coded(&unreviewed).changed("ui/src/a.tsx").quickPassed()
	skipped.in.Item.Extra.Skips = map[string]string{tracker.StepReview: "skipped"}
	expect(t, skipped, "no review goes to design", launchesStep(tracker.StepDesign))

	failed := coded(&small).do(tracker.StepReview, tracker.ResClean).do(tracker.StepChecks, tracker.ResFailed)
	expect(t, failed, "failed checks go to code", launchesStep(tracker.StepCode))

	failed.in.Tree = "t2"
	failed.do(tracker.StepCode, tracker.ResDone)
	expect(t, failed, "the fixed tree is reviewed", launchesStep(tracker.StepReview))

	failed.do(tracker.StepReview, tracker.ResClean)
	expect(t, failed, "then checked", refreshesChecks)

	should := coded(&small).shoulds(tracker.StepReview)
	expect(t, should, "a should goes to code", launchesStep(tracker.StepCode))
	expect(t, should.do(tracker.StepCode, tracker.ResDone), "the should round is reviewed", launchesStep(tracker.StepReview))

	asked := coded(&small)
	asked.in.StepAsks = []tracker.StepAsk{{ID: 7, Text: "x", Bind: tracker.BindBefore + tracker.StepChecks}}
	expect(t, asked, "a before:checks ask lets the review run", launchesStep(tracker.StepReview))
	expect(t, asked.do(tracker.StepReview, tracker.ResClean), "and holds the checks",
		func(d Decision) bool { return d.Kind == Hold && d.UserAsk })

	carried := coded(&small)
	carried.in.Carried = true
	expect(t, carried, "a carried Land goes to the checks", refreshesChecks)
}

func TestQuickChecksBeforeReview(t *testing.T) {
	t.Parallel()

	quickRun := func(d Decision) bool { return d.Kind == Launch && d.Step == tracker.StepChecks && d.Quick && !d.Queued }
	coded := func(files ...string) *hist {
		return issue(&small).changed(files...).do(tracker.StepCode, tracker.ResDone)
	}
	failedQuick := func(h *hist, result string) *hist {
		return h.step(tracker.StepChecks, result, &tracker.Output{Quick: true, Log: "lint: x.go:1"})
	}

	h := coded("app/x.go")
	expect(t, h, "done code is checked quick first", quickRun)

	expect(t, failedQuick(coded("app/x.go"), tracker.ResFailed), "a failed quick round goes back to code", launchesStep(tracker.StepCode))
	expect(t, failedQuick(coded("app/x.go"), tracker.ResBlocked), "a blocked quick round reruns quick", quickRun)

	h = failedQuick(coded("app/x.go"), tracker.ResFailed).do(tracker.StepCode, tracker.ResDone)
	expect(t, h, "the fixing round is checked quick again", quickRun)

	h = coded("app/x.go").quickPassed()
	expect(t, h, "a passed quick round goes to review", launchesStep(tracker.StepReview))

	if !checksStale(&h.in) {
		t.Fatal("a passed quick round stands for a full pass")
	}

	h.do(tracker.StepReview, tracker.ResClean)
	expect(t, h, "the full checks still run after review", func(d Decision) bool {
		return d.Kind == Launch && d.Step == tracker.StepChecks && !d.Quick
	})

	asked := coded("app/x.go")
	asked.in.StepAsks = []tracker.StepAsk{{ID: 7, Text: "x", Bind: tracker.BindBefore + tracker.StepChecks}}
	expect(t, asked, "a before:checks ask does not hold the quick round", quickRun)
	expect(t, asked.quickPassed(), "nor the review", launchesStep(tracker.StepReview))
	expect(t, asked.do(tracker.StepReview, tracker.ResClean), "but holds the full checks",
		func(d Decision) bool { return d.Kind == Hold && d.UserAsk })

	expect(t, coded("docs/a.md"), "no Go or page file skips quick", launchesStep(tracker.StepReview))
	expect(t, coded(".claude/agents/coder.md"), "a .claude change is checked quick", quickRun)
	expect(t, issue(&small).changed("app/x.go").passed().do(tracker.StepCode, tracker.ResDone), "a passed tree skips quick",
		launchesStep(tracker.StepReview))

	carried := coded("app/x.go")
	carried.in.Carried = true
	expect(t, carried, "a carried Land skips quick", func(d Decision) bool { return !d.Quick })
}

// passedThenBlockers is passed checks on tree t1 and base b1, a review with blockers and a code round leaving both.
func passedThenBlockers(sh *tracker.Shape) *hist {
	h := issue(sh)
	h.in.Base = "b1"

	return h.passed().blockers().do(tracker.StepCode, tracker.ResDone)
}

func TestCodeOnAPassedTreeSkipsChecks(t *testing.T) {
	t.Parallel()

	h := passedThenBlockers(&small)

	expect(t, h, "a code round on the passed tree reviews", launchesStep(tracker.StepReview))

	if checksStale(&h.in) {
		t.Fatal("a passed round on this tree and base is stale")
	}

	if c := PassedChecks(&h.in); c == nil || c.ID != 2 {
		t.Fatalf("passed checks %+v, want step 2", c)
	}

	older := passedThenBlockers(&small).do(tracker.StepChecks, tracker.ResFailed)

	if checksStale(&older.in) {
		t.Fatal("an older passed round stands after a newer failed one")
	}
}

func TestChecksRetryTextAfterPassRerunsChecks(t *testing.T) {
	t.Parallel()

	h := passedThenBlockers(&small).do(tracker.StepReview, tracker.ResClean)
	h.in.ChecksRetriedAfter = 2

	expect(t, h, "a retry text at the pass reruns checks", launchesStep(tracker.StepChecks))

	h.in.ChecksRetriedAfter = h.next

	expect(t, h, "a retry text past the pass reruns checks", launchesStep(tracker.StepChecks))

	h.in.ChecksRetriedAfter = 1

	expect(t, h, "a retry text before the pass skips checks", func(d Decision) bool { return d.Kind == Land })

	if checksStale(&h.in) {
		t.Fatal("a retry text before the pass makes it stale")
	}
}

func TestChangedTreeOrBaseRerunsChecks(t *testing.T) {
	t.Parallel()

	moved := passedThenBlockers(&small)
	moved.in.Base = "b2"
	moved.do(tracker.StepReview, tracker.ResClean)

	expect(t, moved, "a moved base reruns checks", launchesStep(tracker.StepChecks))

	edited := passedThenBlockers(&small)
	edited.in.Tree = "t2"
	edited.do(tracker.StepReview, tracker.ResClean)

	expect(t, edited, "a changed tree reruns checks", launchesStep(tracker.StepChecks))
}

func TestCodeOnAPassedTreeKeepsPartChecks(t *testing.T) {
	t.Parallel()

	h := part(&partS)
	h.in.Base = "b1"
	h.passed().blockers().do(tracker.StepCode, tracker.ResDone)

	expect(t, h, "a part's code round reruns checks", launchesStep(tracker.StepChecks))
}

func TestNoRefreshDuringAConflict(t *testing.T) {
	t.Parallel()

	for name, h := range map[string]*hist{
		"after a code round": conflicted(issue(&small).do(tracker.StepCode, tracker.ResDone), "a.go"),
		"after a clean pass": conflicted(issue(&small).passed().do(tracker.StepReview, tracker.ResClean), "a.go"),
		"after a fix":        conflicted(issue(&small).do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed), "a.go"),
	} {
		expect(t, h, name+": no refresh", func(d Decision) bool { return !d.Refresh })
	}
}

func TestIssueLaunchFlagsRefreshPlanAndCode(t *testing.T) {
	t.Parallel()

	refreshes := func(d Decision) bool { return d.Refresh }

	expect(t, issue(&medium), "plan launch", refreshes)
	expect(t, issue(&medium).do(tracker.StepPlan, tracker.ResPlan), "code launch", refreshes)
	expect(t, issue(&small).do(tracker.StepCode, tracker.ResDone), "review launch",
		func(d Decision) bool { return d.Step == tracker.StepReview && d.Refresh })
	expect(t, conflicted(issue(&medium).do(tracker.StepPlan, tracker.ResPlan), "a.go"), "code launch in a conflict",
		func(d Decision) bool { return !d.Refresh })
}

func TestBehindRerunsChecksBeforeTheLandQuestion(t *testing.T) {
	t.Parallel()

	protected := issue(&small).changed(".claude/agents/coder.md").do(tracker.StepCode, tracker.ResDone).quickPassed().
		do(tracker.StepReview, tracker.ResClean)
	protected.in.Behind = true

	quickRound := func(d Decision) bool { return refreshesChecks(d) && d.Quick && !d.Queued }
	finalAsk := func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal }

	expect(t, protected, "behind main a quick round runs first, never the full checks", quickRound)

	protected.in.Behind = false

	expect(t, protected, "on main the user is asked", finalAsk)

	protected.in.Tree, protected.in.SameReview = "t2", protected.in.Steps[len(protected.in.Steps)-1].ID
	protected.in.GateReplay.Tree = "t2"

	expect(t, protected, "a tree no step saw gets a quick round", quickRound)
	expect(t, protected.quickPassed(), "then the user is asked", finalAsk)

	alone := issue(&small).changed("docs/a.md").passed().do(tracker.StepReview, tracker.ResClean)
	alone.in.Behind = true

	expect(t, alone, "a land-alone issue still lands", func(d Decision) bool { return d.Kind == Land })
}

func TestLandQuestionComesBeforeFullChecks(t *testing.T) {
	t.Parallel()

	h := issue(&small).changed(".claude/agents/coder.md").do(tracker.StepCode, tracker.ResDone).quickPassed().
		do(tracker.StepReview, tracker.ResClean)
	finalAsk := func(d Decision) bool { return d.Kind == AskUser && d.Ask.Kind == AskFinal }

	expect(t, h, "asked with no passed checks", finalAsk)

	h.asked(finalOptions(false, false, false), "Land")
	h.in.Approved, h.in.Carried = TapReasons(&h.in), true

	expect(t, h, "the full checks run queued after Land",
		func(d Decision) bool { return d.Step == tracker.StepChecks && !d.Quick && d.Queued })
	expect(t, h.do(tracker.StepChecks, tracker.ResPassed), "passed checks land", func(d Decision) bool { return d.Kind == Land })

	h.in.Steps = h.in.Steps[:len(h.in.Steps)-1]
	h.do(tracker.StepChecks, tracker.ResFailed)

	expect(t, h, "failed checks go to code", func(d Decision) bool { return d.Step == tracker.StepCode })

	h.in.Tree, h.in.Approved, h.in.Carried = "t2", nil, false
	h.in.GateReplay.Tree = "t2"
	h.do(tracker.StepCode, tracker.ResDone).quickPassed().do(tracker.StepReview, tracker.ResClean)

	expect(t, h, "the changed code asks again", finalAsk)
}

// landFailed is a code round whose quick checks and review pass, then an answered Land and failed full checks.
func (h *hist) landFailed() *hist {
	h.do(tracker.StepCode, tracker.ResDone).quickPassed().do(tracker.StepReview, tracker.ResClean).
		asked(finalOptions(false, false, false), "Land")

	return h.do(tracker.StepChecks, tracker.ResFailed)
}

func TestFailedFullChecksCapAcrossLands(t *testing.T) {
	t.Parallel()

	capped := func(d Decision) bool { return d.Kind == Leader }
	codes := launchesStep(tracker.StepCode)
	twice := func() *hist { return issue(&small).changed(".claude/agents/coder.md").landFailed().landFailed() }

	expect(t, twice(), "under the cap", codes)
	expect(t, twice().landFailed(), "the cap reaches the leader", capped)

	patrol := twice()
	patrol.in.RetryStep, patrol.in.RetriedAfter = tracker.StepCode, patrol.next
	expect(t, patrol.landFailed(), "a patrol retry keeps the count", capped)

	steward := twice()
	steward.in.RetryStep, steward.in.RetriedAfter, steward.in.OthersRetriedAfter = tracker.StepCode, steward.next, steward.next
	expect(t, steward.landFailed(), "a steward retry restarts the count", codes)

	rework := twice().do(tracker.StepCode, tracker.ResDone).quickPassed().do(tracker.StepReview, tracker.ResClean).
		asked(finalOptions(false, false, false), "Rework")
	expect(t, rework.landFailed(), "a Rework restarts the count", codes)

	passed := twice().do(tracker.StepChecks, tracker.ResPassed)
	expect(t, passed.landFailed(), "a passed full round restarts the count", codes)

	red := twice().step(tracker.StepChecks, tracker.ResFailed, &tracker.Output{MainRed: "b1"})
	red.in.Base = "b2"
	expect(t, red.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResFailed), "the third counted failure",
		capped)

	onlyRed := issue(&small).landFailed().step(tracker.StepChecks, tracker.ResFailed, &tracker.Output{MainRed: "b1"})
	expect(t, onlyRed.landFailed(), "a red main failure does not count", codes)
}

// resolvedAfterReview is a clean review on tree t1, then a code round that resolved a conflict into t2 with passed checks.
func resolvedAfterReview(sh *tracker.Shape, files ...string) *hist {
	h := issue(sh).changed("ui/src/a.tsx", "a.go").passed().do(tracker.StepReview, tracker.ResClean)
	if sh.Design == tracker.DesignCheck {
		h.do(tracker.StepDesign, tracker.ResClean)
	}

	h.in.Tree = "t2"
	h.in.Resolved = &Resolution{Tree: tree, Files: files}

	return h.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
}

func TestResolvedConflictNarrowsTheReview(t *testing.T) {
	t.Parallel()

	h := resolvedAfterReview(&medium, "a.go")

	expect(t, h, "the review is narrowed to the resolved files", func(d Decision) bool {
		return d.Step == tracker.StepReview && slices.Equal(d.Narrow, []string{"a.go"})
	})

	h.in.Resolved = nil

	expect(t, h, "no resolution reviews the whole change", func(d Decision) bool { return d.Step == tracker.StepReview && len(d.Narrow) == 0 })
}

// blocked is a review with a blocker on main commit b1, the newest step.
func blocked() *hist {
	h := issue(&small)
	h.in.Base = "b1"

	return h.passed().blockers()
}

func TestReviewDeltaAfterBlockers(t *testing.T) {
	t.Parallel()

	h := blocked()
	round := h.next

	h.passed()

	expect(t, h, "the review reads the change since the blocking round", func(d Decision) bool {
		return d.Kind == Launch && d.Step == tracker.StepReview && len(d.Narrow) == 0 && d.Delta != nil && d.Delta.Step == round &&
			len(d.Delta.Findings) == 1 && d.Delta.Findings[0].Text == "nil deref"
	})
}

func TestReviewDeltaAcrossARebase(t *testing.T) {
	t.Parallel()

	h := blocked()
	round := h.next
	h.in.Base = "b2"

	h.passed()

	expect(t, h, "a rebase alone keeps the delta, on the round's base", func(d Decision) bool {
		return d.Delta != nil && d.Delta.Step == round && d.Delta.Base == "b1"
	})
}

func TestReviewDeltaWholeCases(t *testing.T) {
	t.Parallel()

	for name, h := range map[string]*hist{
		"threads rework": blocked().asked(threadsOptions(), keyRework),
		"user comment": func() *hist {
			h := blocked()
			h.in.Comments = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, At: 1000}}

			return h
		}(),
		"code retry": func() *hist {
			h := blocked()
			h.in.RetryStep, h.in.RetriedAfter = tracker.StepCode, h.next

			return h
		}(),
		"review retry": func() *hist {
			h := blocked()
			h.in.RetryStep, h.in.RetriedAfter = tracker.StepReview, h.next

			return h
		}(),
		"new groom": func() *hist {
			h := blocked()
			h.in.CardAt = lastEndedAt(h) + 1

			return h
		}(),
		"resolved conflict": func() *hist {
			h := blocked()
			h.in.Resolved = &Resolution{Tree: tree, Files: []string{"a.go"}}

			return h
		}(),
		"open conflict": conflicted(blocked(), "a.go"),
		"new attempt":   {in: Input{Item: issue(&small).in.Item, Tree: tree, Base: "b1"}},
		"review without a base": func() *hist {
			h := issue(&small)

			return h.passed().blockers()
		}(),
		"new groom and a conflict": func() *hist {
			h := conflicted(blocked(), "a.go")
			h.in.CardAt = lastEndedAt(h) + 1

			return h
		}(),
	} {
		h.passed()

		want := map[string]Cause{"new groom": CauseCard, "resolved conflict": CauseConflict, "open conflict": CauseConflict,
			"new groom and a conflict": CauseConflict, "review without a base": CauseNoBase}[name]
		if want == "" {
			want = CauseAnswer
		}

		got := deltaOf(&h.in)

		switch {
		case name == "new attempt":
			if got != nil {
				t.Errorf("%s: delta %+v, want none without an earlier round", name, got)
			}
		case got == nil || got.Whole == "" || got.Cause != want:
			t.Errorf("%s: delta %+v, want the earlier round with the cause %q", name, got, want)
		case (got.CardSince != 0) != strings.HasPrefix(name, "new groom"):
			t.Errorf("%s: card since %d", name, got.CardSince)
		}
	}
}

func TestReviewDeltaAfterRework(t *testing.T) {
	t.Parallel()

	for name, options := range map[string][]tracker.Option{
		"land ask": finalOptions(false, false, false),
		"ship ask": shipOptions(nil),
	} {
		h := blocked().asked(options, keyRework)
		h.in.Asks[len(h.in.Asks)-1].AnswerText = "rename the flag"
		h.passed()

		if d := deltaOf(&h.in); d == nil || d.Whole != "" ||
			!strings.Contains(d.Back, "rename the flag") || !strings.Contains(d.Back, "findings") {
			t.Errorf("%s: delta %+v, want a delta naming the findings and the Rework text", name, d)
		}
	}
}

func TestReviewDeltaAfterCleanAndNitRounds(t *testing.T) {
	t.Parallel()

	based := func() *hist {
		h := issue(&small)
		h.in.Base = "b1"

		return h.passed()
	}

	for name, h := range map[string]*hist{
		"clean round": based().do(tracker.StepReview, tracker.ResClean),
		"nits only":   based().nits(tracker.StepReview),
	} {
		round := h.next
		h.passed()

		expect(t, h, name+": a delta review with nothing to settle", func(d Decision) bool {
			return d.Delta != nil && d.Delta.Step == round && d.Delta.Whole == "" && !contract.Blocking(d.Delta.Findings)
		})
	}
}

func TestPartReviewDeltaAfterShipAndPost(t *testing.T) {
	t.Parallel()

	for _, answer := range []struct{ key, action string }{{"", ""}, {keyShip, tracker.ActShip}, {keyPost, tracker.ActPost}} {
		h := part(&partS)
		h.in.Base = "b1"
		h.passed().do(tracker.StepReview, tracker.ResClean)
		round := h.in.Steps[len(h.in.Steps)-1].ID

		if answer.key != "" {
			h.asked([]tracker.Option{{Key: answer.key, Action: answer.action}}, answer.key)
		}

		if d := deltaOf(&h.in); d == nil || d.Step != round || d.Whole != "" {
			t.Errorf("answer %q: delta %+v, want the round with no Whole", answer.key, d)
		}
	}
}

func TestReviewDeltaNamesWhyCodeRanAgain(t *testing.T) {
	t.Parallel()

	h := issue(&uiM)
	h.in.Base = "b1"
	h.passed().do(tracker.StepReview, tracker.ResClean).step(tracker.StepDesign, tracker.ResFindings,
		&tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "nil deref"}}}).passed()

	if d := deltaOf(&h.in); d == nil || !strings.Contains(d.Back, "design round") || !strings.Contains(d.Back, "nil deref") {
		t.Fatalf("delta %+v, want the design blockers as the reason code ran again", d)
	}
}

func TestReviewDeltaSkipsRoundsWithoutAVerdict(t *testing.T) {
	t.Parallel()

	h := blocked()
	round := h.next
	h.passed().do(tracker.StepReview, tracker.ResLost)

	if d := deltaOf(&h.in); d == nil || d.Step != round {
		t.Fatalf("delta %+v, want the round with a verdict before the lost one", d)
	}
}

func TestReviewDeltaMarksTheLastRoundBeforeRoundsSteward(t *testing.T) {
	t.Parallel()

	h := blocked()
	h.passed()

	if d := deltaOf(&h.in); d == nil || d.Last {
		t.Errorf("delta %+v after one blocked round of the default three, want a round that is not the last", d)
	}

	h.in.Limits.RoundsSteward, h.in.Limits.RoundsUser = 2, 4

	if d := deltaOf(&h.in); d == nil || !d.Last {
		t.Errorf("delta %+v with rounds_steward 2 after one blocked round, want the last round", d)
	}
}

func TestReviewNarrowedCarriesTheEarlierRound(t *testing.T) {
	t.Parallel()

	h := resolvedAfterReview(&small, "a.go")

	expect(t, h, "a narrowed review carries the earlier round", func(d Decision) bool {
		return len(d.Narrow) > 0 && d.Delta != nil && d.Delta.Whole != ""
	})
}

func TestResolvedConflictKeepsDesign(t *testing.T) {
	t.Parallel()

	h := resolvedAfterReview(&uiM, "a.go")
	h.do(tracker.StepReview, tracker.ResClean)

	expect(t, h, "a resolved non-ui file keeps the design check", func(d Decision) bool { return d.Kind == Land })

	ui := resolvedAfterReview(&uiM, "a.go", "ui/src/a.tsx")
	ui.do(tracker.StepReview, tracker.ResClean)

	expect(t, ui, "a resolved ui file reruns the design check", steps(tracker.StepDesign))

	mock := resolvedAfterReview(&uiM, "a.go")
	mock.do(tracker.StepReview, tracker.ResClean)
	mock.in.Item.Shape.Design = tracker.DesignMockup

	if resolvedCarry(&mock.in, tracker.StepDesign) {
		t.Fatal("a mockup shape keeps the design check carried")
	}
}

func TestResolvedConflictReviewsWholeAfterBlockersOrRework(t *testing.T) {
	t.Parallel()

	wholeAndDesign := func(name string, h *hist) {
		t.Helper()

		if got := narrowed(&h.in); len(got) > 0 {
			t.Errorf("%s: review narrowed to %v", name, got)
		}

		if resolvedCarry(&h.in, tracker.StepDesign) {
			t.Errorf("%s: design carried", name)
		}
	}

	blocked := issue(&uiM).changed("ui/src/a.tsx", "a.go").passed().blockers()
	blocked.in.Tree = "t2"
	blocked.in.Resolved = &Resolution{Tree: tree, Files: []string{"a.go"}}
	blocked.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
	wholeAndDesign("blockers", blocked)

	rework := issue(&uiM).changed("ui/src/a.tsx", "a.go").passed().do(tracker.StepReview, tracker.ResClean).do(tracker.StepDesign, tracker.ResClean).
		asked(finalOptions(false, false, false), keyRework)
	rework.in.Tree = "t2"
	rework.in.Resolved = &Resolution{Tree: tree, Files: []string{"a.go"}}
	rework.do(tracker.StepCode, tracker.ResDone).do(tracker.StepChecks, tracker.ResPassed)
	wholeAndDesign("rework", rework)

	comment := resolvedAfterReview(&uiM, "a.go")
	comment.in.Comments = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, At: 1000}}
	wholeAndDesign("comment", comment)

	retry := resolvedAfterReview(&uiM, "a.go")
	retry.in.RetryStep, retry.in.RetriedAfter = tracker.StepCode, retry.next
	wholeAndDesign("retry", retry)
}

// codeOutside ends a done code step that left the files outside the plan.
func (h *hist) codeOutside(paths ...string) *hist {
	findings := make([]contract.Finding, 0, len(paths))

	for _, p := range paths {
		findings = append(findings, contract.Finding{Check: contract.CheckPlan, Severity: contract.SeverityBlocker, Path: p, Text: "x"})
	}

	return h.step(tracker.StepCode, tracker.ResDone, &tracker.Output{Findings: findings})
}

func TestCodeOutsidePlan(t *testing.T) {
	t.Parallel()

	groomed := func(files ...string) *hist {
		h := issue(&small).codeOutside("x.go", "y.go").codeOutside("x.go", "y.go").do(tracker.StepGroom, tracker.ResGroomed)
		h.in.Item.Files = files

		return h
	}

	for _, c := range []struct {
		name   string
		h      *hist
		kind   string
		step   string
		reason string
	}{
		{"a later groom names every file", groomed("x.go", "y.go"), Launch, tracker.StepReview, ""},
		{"a later groom names one file", groomed("y.go"), Leader, "", "again: x.go;"},
		{"unplanned file goes back to code", issue(&small).codeOutside("x.go"), Launch, tracker.StepCode, ""},
		{"planned files go to review", issue(&small).do(tracker.StepCode, tracker.ResDone), Launch, tracker.StepReview, ""},
		{"no plan keeps checks", issue(&prose).do(tracker.StepCode, tracker.ResDone), Launch, tracker.StepChecks, ""},
		{"same file twice goes to the leader", issue(&small).codeOutside("x.go").codeOutside("x.go", "y.go"), Leader, "", "x.go"},
		{"another file launches code again", issue(&small).codeOutside("x.go").codeOutside("y.go"), Launch, tracker.StepCode, ""},
		{"checks between rounds start over", issue(&small).codeOutside("x.go").do(tracker.StepChecks, tracker.ResFailed).codeOutside("x.go"),
			Launch, tracker.StepCode, ""},
	} {
		d := nextIssue(&c.h.in)

		if d.Kind != c.kind || d.Step != c.step || !strings.Contains(d.Reason, c.reason) {
			t.Errorf("%s: %+v", c.name, d)
		}

		if c.kind == Leader && strings.Contains(d.Reason, "y.go") {
			t.Errorf("%s: reason names the new file: %q", c.name, d.Reason)
		}
	}
}

func TestIssueLaunchHoldsOnOpenBeforeAsk(t *testing.T) {
	t.Parallel()

	held := issue(&small)
	held.in.StepAsks = []tracker.StepAsk{{ID: 7, Text: "apply the migration", Bind: tracker.BindBefore + tracker.StepCode}}

	if d := Next(&held.in); d.Kind != Hold || !strings.Contains(d.Reason, "apply the migration") || !d.UserAsk {
		t.Errorf("open before:code ask: %+v, want a user-ask hold naming the ask", d)
	}

	agent := issue(&small)
	agent.in.StepAsks = []tracker.StepAsk{{ID: 8, Agent: "keeper", Text: "read", Bind: tracker.BindBefore + tracker.StepCode}}

	if d := Next(&agent.in); d.Kind != Hold || d.UserAsk {
		t.Errorf("open agent check: %+v, want a hold without UserAsk", d)
	}

	other := issue(&small)
	other.in.StepAsks = []tracker.StepAsk{{ID: 7, Text: "x", Bind: tracker.BindBefore + tracker.StepReview}}

	if d := Next(&other.in); d.Kind != Launch || d.Step != tracker.StepCode {
		t.Errorf("before:review ask: %+v, want code", d)
	}

	if d := Next(&issue(&small).in); d.Kind != Launch || d.Step != tracker.StepCode {
		t.Errorf("no ask: %+v, want code", d)
	}
}

func TestIssueLandedWaitsForAfterLandAsk(t *testing.T) {
	t.Parallel()

	h := issue(&small).passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Item.State = tracker.StateLanded
	h.in.StepAsks = []tracker.StepAsk{{ID: 3, Text: "run the deploy", Bind: tracker.BindAfterLand}}

	if d := Next(&h.in); d.Kind != Hold || !strings.Contains(d.Reason, "run the deploy") {
		t.Errorf("open after:land ask: %+v, want a hold naming the ask", d)
	}

	h.in.StepAsks = nil

	if d := Next(&h.in); d.Kind != Done {
		t.Errorf("no open ask: %+v, want done", d)
	}
}

func TestLandedBreakageAwaitsBuild(t *testing.T) {
	t.Parallel()

	h := issue(&small).passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Item.State = tracker.StateLanded
	h.in.AwaitsBuild = true

	if d := Next(&h.in); d.Kind != Hold || d.Reason != ReasonAwaitsBuild {
		t.Errorf("awaiting its build: %+v, want a hold for the reload", d)
	}

	h.in.StepAsks = []tracker.StepAsk{{ID: 3, Text: "run the deploy", Bind: tracker.BindAfterLand}}

	if d := Next(&h.in); d.Kind != Hold || !strings.Contains(d.Reason, "run the deploy") {
		t.Errorf("open after:land ask: %+v, want a hold naming the ask", d)
	}

	h.in.StepAsks, h.in.AwaitsBuild = nil, false

	if d := Next(&h.in); d.Kind != Done {
		t.Errorf("built: %+v, want done", d)
	}
}

func TestBuildFailedWaitsForLeader(t *testing.T) {
	t.Parallel()

	const failure = "go: exit status 1: build failed"

	plain := issue(&small).passed().do(tracker.StepReview, tracker.ResClean)
	answered := issue(&small).passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), tracker.ActLand)

	for name, h := range map[string]*hist{"plain": plain, "accepted": accepts(issue(&small).passed()), "answered Land": answered} {
		h.in.BuildFailed = failure

		if d := Next(&h.in); d.Kind != Leader || d.Reason != ReasonBuildFailed+failure {
			t.Errorf("%s: %+v, want the steward told the build error", name, d)
		}
	}

	plain.in.BuildFailed = ""
	plain.in.RetryStep, plain.in.RetriedAfter = tracker.StepCode, plain.next

	expect(t, plain, "a code retry launches code", launchesStep(tracker.StepCode))
}

func TestIssueLandedWaitsForCheck(t *testing.T) {
	t.Parallel()

	h := issue(&small).passed().do(tracker.StepReview, tracker.ResClean)
	h.in.Item.State = tracker.StateLanded
	h.in.StepAsks = []tracker.StepAsk{{ID: 3, Text: "read the log", Bind: tracker.BindAfterReload, Agent: "steward"}}

	if d := Next(&h.in); d.Kind != Hold || !strings.Contains(d.Reason, "steward's check: read the log") {
		t.Errorf("open after:reload check: %+v, want a hold naming the agent and the check", d)
	}
}

func (h *hist) shoulds(step string) *hist {
	return h.step(step, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityShould, Text: "gap"}}})
}

func TestIssueReviewShouldSendsBackToCode(t *testing.T) {
	t.Parallel()

	expect(t, issue(&small).passed().shoulds(tracker.StepReview), "a should round recodes", launchesStep(tracker.StepCode))
}

func TestIssueReviewShouldRoundsCapped(t *testing.T) {
	t.Parallel()

	h := issue(&small).passed().shoulds(tracker.StepReview).passed().shoulds(tracker.StepReview)
	if got := Next(&h.in); got.Kind != Land {
		t.Fatalf("past should_rounds: %+v", got)
	}

	h = issue(&small).passed().shoulds(tracker.StepReview).passed().shoulds(tracker.StepReview)
	h.in.Limits = DefaultLimits()
	h.in.Limits.ShouldRounds = 2

	expect(t, h, "a raised limit sends back again", launchesStep(tracker.StepCode))
}

func TestIssueReviewShouldSkippedReviewFinishes(t *testing.T) {
	t.Parallel()

	h := issue(&small).passed().shoulds(tracker.StepReview)
	h.in.Item.Extra.Skips = map[string]string{tracker.StepReview: "skipped"}

	if got := Next(&h.in); got.Kind != Land {
		t.Fatalf("%+v", got)
	}
}

func TestIssueReviewNitOnlyFinishes(t *testing.T) {
	t.Parallel()

	if got := Next(&issue(&small).passed().nits(tracker.StepReview).in); got.Kind != Land {
		t.Fatalf("%+v", got)
	}
}

func TestPartReviewShouldDoesNotSendBack(t *testing.T) {
	t.Parallel()

	got := Next(&part(&partS).passed().shoulds(tracker.StepReview).in)
	if got.Kind == Launch && got.Step == tracker.StepCode {
		t.Fatalf("%+v", got)
	}
}

func TestIssueDesignShouldDoesNotSendBack(t *testing.T) {
	t.Parallel()

	h := issue(&uiM).changed("ui/src/a.tsx").passed().do(tracker.StepReview, tracker.ResClean).shoulds(tracker.StepDesign)
	if got := Next(&h.in); got.Kind == Launch && got.Step == tracker.StepCode {
		t.Fatalf("%+v", got)
	}
}

func TestFlowConfigRejectsNegativeShouldRounds(t *testing.T) {
	t.Parallel()

	c := DefaultConfig()
	c.Issues.ShouldRounds = -1

	if err := c.Validate(); err == nil {
		t.Error("a negative should_rounds is valid")
	}

	in := Input{Limits: Limits{DesignRounds: 1}}
	if got := in.limits().ShouldRounds; got != DefaultLimits().ShouldRounds {
		t.Errorf("zero should_rounds filled with %d", got)
	}
}

// The step an ask follows stands until the reply exists: Asks of a real store holds the decision, then lets it move on.
func TestStepHeldUntilReply(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := tracker.New(must(storetest.Open(t, &pathspkg.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})))

	var tick atomic.Int64

	s.SetClock(func() time.Time { return time.Unix(1_000_000+tick.Add(1), 0) })

	id := must(s.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"}))

	for _, state := range []tracker.State{tracker.StateGroomed, tracker.StateWorking} {
		must(true, s.SetState(ctx, id, tracker.RolePatrol, state, tracker.Waiting{}))
	}

	opus := tracker.Tier{Model: "opus"}
	gs := must(s.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, opus))
	must(s.EndStep(ctx, gs.ID, &tracker.End{Result: tracker.ResGroomed, Output: tracker.Output{Groom: &tracker.Groom{Cause: "c"}}}))

	st := must(s.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, opus))
	must(s.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResQuestion, Output: tracker.Output{Report: "?"}}))

	ask := must(s.AskUser(ctx, &tracker.Ask{Item: id, Step: st.ID, Question: "which?",
		Options: []tracker.Option{{Key: "Answer", Label: "reply", Action: tracker.ActReply}}}))

	decide := func() Decision {
		item := must(s.Get(ctx, id))
		steps := must(s.Steps(ctx, id, item.Attempt))
		asks := must(s.Asks(ctx, id))

		item.Shape, item.Size = small, tracker.SizeM

		return Next(&Input{Item: item, Steps: steps, Groom: LastEnded(steps, tracker.StepGroom), Asks: asks, Tree: tree})
	}

	if d := decide(); d.Kind != Hold {
		t.Fatalf("an open question: %+v, want a hold", d)
	}

	must(s.Answer(ctx, ask, "Answer", "this one"))

	if d := decide(); d.Kind != Launch || d.Step != tracker.StepGroom {
		t.Fatalf("an answer the card lacks: %+v, want the groom step", d)
	}

	rg := must(s.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, opus))
	must(s.EndStep(ctx, rg.ID, &tracker.End{Result: tracker.ResGroomed, Output: tracker.Output{Groom: &tracker.Groom{Cause: "c"}}}))

	if d := decide(); d.Kind != Launch || d.Step != tracker.StepCode {
		t.Fatalf("an answered question: %+v, want the code step", d)
	}
}

// must returns v, or panics on err: the test fails with it.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}

	return v
}

func TestConfigLimitsByKind(t *testing.T) {
	t.Parallel()

	c := DefaultConfig()
	c.Issues.CheckFails, c.Parts.CheckFails, c.Parts.CIFails = 5, 1, 7

	issue, part := c.For(tracker.KindIssue), c.For(tracker.KindPart)
	if issue.CheckFails != 5 || part.CheckFails != 1 || part.CIFails != 7 || issue.RoundsUser != DefaultLimits().RoundsUser {
		t.Errorf("issue %+v, part %+v", issue, part)
	}
}

func TestMovedPlainProposalGoesToCode(t *testing.T) {
	t.Parallel()

	moved := func(ids ...int64) []MovedFile {
		out := make([]MovedFile, 0, len(ids))
		for _, id := range ids {
			out = append(out, MovedFile{Proposal: id, Shown: "config.yml"})
		}

		return out
	}
	codes := func(want ...int64) func(Decision) bool {
		return func(d Decision) bool {
			return d.Kind == Launch && d.Step == tracker.StepCode && d.Refresh && slices.Equal(d.Moved, moved(want...))
		}
	}

	h := issue(&small).changed("a.go").passed()
	expect(t, h, "no moved file", steps(tracker.StepReview))

	h.in.Moved = moved(7)
	expect(t, h, "a moved file", codes(7))

	h.in.Comments = []tracker.Comment{{Author: tracker.RolePatrol, Body: MovedNote(moved(7)[0]), At: h.next*10 + 5}}
	h.passed()
	expect(t, h, "the same proposal still moved after the code step", func(d Decision) bool {
		return d.Kind == Leader && strings.Contains(d.Reason, "config.yml (proposal 7)")
	})

	h.in.Moved = moved(8)
	expect(t, h, "a new proposal moved", codes(8))

	other := issue(&small).changed("a.go").passed()
	other.in.Moved = moved(5)
	other.in.Comments = []tracker.Comment{{Author: tracker.RolePatrol, Body: MovedNote(moved(53)[0]), At: 1000}}
	other.passed()
	expect(t, other, "a note of proposal 53 is not one of 5", codes(5))

	accepted := issue(&small).changed("a.go").passed()
	accepted.in.Moved = moved(7)
	accepted.in.Accepted = &tracker.Accepted{}
	expect(t, accepted, "an accepted issue", func(d Decision) bool { return len(d.Moved) == 0 })
}

func TestKnownWait(t *testing.T) {
	t.Parallel()

	code := Decision{Kind: Launch, Step: tracker.StepCode}
	land := Decision{Kind: Land}
	busy := SlotGate{Busy: 1, Limit: 1, Holders: []int64{3}}

	for _, c := range []struct {
		name string
		d    Decision
		g    Gates
		appr []tracker.Approval
		want bool
	}{
		{"slot", code, Gates{Slot: busy}, nil, true},
		{"step's own limit", code, Gates{Slot: SlotGate{Free: true, LimitFull: true, LimitHolders: "#5"}}, nil, true},
		{"Mac", code, Gates{Slot: SlotGate{Mac: "memory"}}, nil, true},
		{"update", Decision{Kind: Launch, Step: tracker.StepChecks}, Gates{Slot: SlotGate{Free: true, UpdateHolds: true}}, nil, true},
		{"reload or off intake", code, Gates{Held: HeldIntake}, nil, true},
		{"land ticket", land, Gates{Land: LandGate{Queued: "#4"}}, nil, true},
		{"land delay", land, Gates{Land: LandGate{Delayed: true}}, nil, true},
		{"land queue", land, Gates{Land: LandGate{Ahead: true}}, nil, true},
		{"user's Stop", code, Gates{Held: HeldStop}, nil, false},
		{"approval", code, Gates{Slot: SlotGate{Free: true}},
			[]tracker.Approval{{Bind: tracker.BindBefore + tracker.StepCode, By: tracker.ApproveUser, Open: true}}, false},
		{"ask", Decision{Kind: Hold, Reason: reasonWaiting}, Gates{}, nil, false},
		{"proposal", Decision{Kind: Wait, Reason: ReasonProposals}, Gates{}, nil, false},
		{"hand-over", Decision{Kind: Leader, Reason: reasonComment}, Gates{}, nil, false},
		{"red main", Decision{Kind: Hold, Reason: ReasonMainRed}, Gates{}, nil, false},
	} {
		in := &Input{Item: tracker.Item{ID: 1, Kind: tracker.KindIssue, State: tracker.StateWorking, Approvals: c.appr},
			Groom: &tracker.Step{ID: 3, Step: tracker.StepGroom}, Gates: c.g}

		if f := DecideMove(in, &c.d); f.Reason == "" || KnownWait(f.Reason) != c.want {
			t.Errorf("%s: reason %q, known wait %t, want %t", c.name, f.Reason, !c.want, c.want)
		}
	}

	for _, reason := range []string{ReasonOutsideTick, ReasonCacheClean, ReasonStepEnding, StartedNext + SlotWait + "1 of 1 busy",
		string(tracker.KindIssue) + NotReady + "docker is down"} {
		if !KnownWait(reason) {
			t.Errorf("%q is no known wait", reason)
		}
	}

	if KnownWait("") {
		t.Error("no reason is a known wait")
	}
}

func TestDecide(t *testing.T) {
	t.Parallel()

	code := Decision{Kind: Launch, Step: tracker.StepCode}
	checks := Decision{Kind: Launch, Step: tracker.StepChecks}
	queued := Decision{Kind: Launch, Step: tracker.StepChecks, Queued: true}
	quickChecks := Decision{Kind: Launch, Step: tracker.StepChecks, Quick: true}
	beforeChecks := []tracker.Approval{{Bind: tracker.BindBefore + tracker.StepChecks, By: tracker.ApproveUser, Open: true}}
	land := Decision{Kind: Land}
	free := SlotGate{Free: true}
	groom := &tracker.Step{ID: 3, Step: tracker.StepGroom}
	p, problem := "land failed", "problem: land failed"
	ask := func(by string, open bool) []tracker.Approval {
		return []tracker.Approval{{Bind: tracker.BindBefore + tracker.StepCode, By: by, Open: open}}
	}

	for _, c := range []struct {
		name    string
		kind    tracker.Kind
		d       Decision
		g       Gates
		appr    []tracker.Approval
		move    string // the kind of the move carried out
		fact    string // what the reason names; "" for a move that starts work
		effects Effects
	}{
		{"review chat", tracker.KindReview, code, Gates{ChatOpen: true, Held: HeldStop, Slot: free}, nil, "", "chat", Effects{}},
		{"chat of an issue", tracker.KindIssue, code, Gates{ChatOpen: true, Exempt: true, Slot: free}, nil, Launch, "", Effects{}},
		{"breakage", tracker.KindIssue, code, Gates{Breakage: []int64{5}, BreakHeld: true, Held: HeldStop}, nil, "", "#5",
			Effects{Freeze: tracker.StepCode}},
		{"breakage holds lands", tracker.KindIssue, land, Gates{Breakage: []int64{5}, BreakLand: true}, nil, "", "#5",
			Effects{Freeze: Land, BreakHeld: true}},
		{"breakage holds queued checks", tracker.KindIssue, queued, Gates{Breakage: []int64{5}, BreakLand: true}, nil, "", "#5",
			Effects{Freeze: tracker.StepChecks, BreakHeld: true}},
		{"exempt from the breakage", tracker.KindIssue, land, Gates{Breakage: []int64{5}, BreakLand: true, Exempt: true}, nil,
			Land, "", Effects{Ticket: TicketTake}},
		{"user's Stop", tracker.KindIssue, code, Gates{Exempt: true, Held: HeldStop, Feature: "docker"}, nil, "", "Stop",
			Effects{Freeze: tracker.StepCode}},
		{"off intake", tracker.KindPart, code, Gates{Held: HeldIntake}, nil, "", "intake", Effects{Freeze: tracker.StepCode}},
		{"retried through the Stop", tracker.KindIssue, code, Gates{Exempt: true, Held: HeldStop, Retried: true, Slot: free}, nil,
			Launch, "", Effects{}},
		{"stopped step reruns", tracker.KindPart, Decision{Kind: Leader, Reason: "x"}, Gates{Stopped: tracker.StepCode}, nil,
			"", tracker.StepCode, Effects{Rerun: tracker.StepCode}},
		{"stopped step held", tracker.KindPart, Decision{Kind: Leader, Reason: "x"}, Gates{Stopped: tracker.StepTest, Held: HeldStop},
			nil, "", tracker.StepTest, Effects{Freeze: tracker.StepTest}},
		{"leader", tracker.KindIssue, Decision{Kind: Leader, Reason: "coder blocked"}, Gates{}, nil, Leader, "coder blocked", Effects{}},
		{"review waits for its author", tracker.KindReview, Decision{Kind: WaitAuthor}, Gates{}, nil, WaitAuthor,
			"waits for the author's push or reply", Effects{}},
		{"feature not ready", tracker.KindPart, code, Gates{Feature: "docker", Slot: SlotGate{Mac: "memory"}}, nil, Hold, "docker",
			Effects{Release: true, Wait: &tracker.Waiting{Reason: tracker.WaitFeature, Ref: "docker"}}},
		{"user action", tracker.KindPart, Decision{Kind: Wait, Reason: ReasonProposals}, Gates{}, nil, Hold, ReasonProposals,
			Effects{Release: true, Wait: &tracker.Waiting{Reason: tracker.WaitUserAction, Ref: ReasonProposals}}},
		{"agent approval asked", tracker.KindIssue, code, Gates{Exempt: true, Slot: free}, ask("guard", false), Hold, "guard",
			Effects{Release: true, Arm: "before:code", Approval: &ApprovalAsk{Bind: "before:code", Cover: groom.ID}}},
		{"user approval open", tracker.KindIssue, code, Gates{Exempt: true, Slot: SlotGate{Mac: "memory"}},
			ask(tracker.ApproveUser, true), Hold, "user", Effects{Release: true, AskWait: "waits for user's approval before:code"}},
		{"user approval before checks holds them", tracker.KindIssue, checks, Gates{Exempt: true, Slot: free},
			beforeChecks, Hold, "user", Effects{Release: true, AskWait: "waits for user's approval before:checks"}},
		{"user approval before checks lets the quick round run", tracker.KindIssue, quickChecks, Gates{Exempt: true, Slot: free},
			beforeChecks, Launch, "", Effects{}},
		{"main red", tracker.KindIssue, Decision{Kind: Hold, Reason: ReasonMainRed}, Gates{}, nil, Hold, ReasonMainRed,
			Effects{Release: true, MainHeld: true}},
		{"Mac", tracker.KindReview, code, Gates{Slot: SlotGate{Mac: "memory"}}, nil, Launch, "memory", Effects{Slot: MacWaits}},
		{"Mac busy", tracker.KindReview, code, Gates{Slot: SlotGate{Mac: "cpu"}}, nil, Launch, "CPU is over", Effects{Slot: MacWaits}},
		{"Mac hot", tracker.KindReview, code, Gates{Slot: SlotGate{Mac: "thermal"}}, nil, Launch, "too hot",
			Effects{Slot: MacWaits}},
		{"Mac before the limit", tracker.KindIssue, checks,
			Gates{Exempt: true, Slot: SlotGate{Free: true, LimitFull: true, Mac: "memory"}}, nil, Launch, "memory",
			Effects{Slot: MacWaits, LimitMark: true}},
		{"step's own limit", tracker.KindIssue, checks,
			Gates{Exempt: true, Slot: SlotGate{Free: true, LimitFull: true, LimitBusy: 2, StepLimit: 2, LimitHolders: "#1, #2"}}, nil,
			Launch, "#1, #2", Effects{Slot: LimitWaits, LimitMark: true}},
		{"slotless checks within the limit", tracker.KindIssue, checks,
			Gates{Exempt: true, Slot: SlotGate{Slotless: true, LimitFull: true}}, nil, Launch, "own limit",
			Effects{Slot: LimitWaits, LimitMark: true}},
		{"no slot", tracker.KindIssue, code, Gates{Exempt: true, Slot: SlotGate{Busy: 1, Limit: 1, Holders: []int64{3}, LimitFull: true}},
			nil, Launch, "#3", Effects{Slot: SlotWaits}},
		{"free slots kept", tracker.KindIssue, code, Gates{Exempt: true, Slot: SlotGate{Busy: 1, Limit: 3, Holders: []int64{3},
			Kept: []int64{8, 9}}}, nil, Launch, "1 of 3 busy, held by #3; 2 free kept for #8, #9", Effects{Slot: SlotWaits}},
		{"full pool keeps none", tracker.KindIssue, code, Gates{Exempt: true, Slot: SlotGate{Busy: 1, Limit: 1, Holders: []int64{3},
			Kept: []int64{8}}}, nil, Launch, "1 of 1 busy, held by #3", Effects{Slot: SlotWaits}},
		{"no slot for a part", tracker.KindPart, code, Gates{Slot: SlotGate{Busy: 2, Limit: 2}}, nil, Launch, "2 of 2",
			Effects{Slot: SlotWaits}},
		{"a part at its step's limit", tracker.KindPart, code, Gates{Slot: SlotGate{Free: true, LimitFull: true,
			LimitHolders: "#5"}}, nil, Launch, "#5", Effects{Slot: LimitWaits}},
		{"a make at its limit", tracker.KindPart, Decision{Kind: Make, Step: tracker.StepMake}, Gates{Slot: SlotGate{
			LimitFull: true, LimitHolders: "#5"}}, nil, Make, "#5", Effects{Slot: LimitWaits}},
		{"a make needs no slot", tracker.KindPart, Decision{Kind: Make, Step: tracker.StepMake}, Gates{Slot: SlotGate{
			Busy: 2, Limit: 2, Mac: "memory"}}, nil, Make, "", Effects{}},
		{"update holds checks", tracker.KindIssue, checks, Gates{Exempt: true, Slot: SlotGate{Free: true, UpdateHolds: true}}, nil,
			Launch, "update", Effects{}},
		{"land ticket queued", tracker.KindIssue, land, Gates{Exempt: true, Land: LandGate{Queued: "#4", Delayed: true}}, nil,
			Land, "#4", Effects{Ticket: TicketQueued}},
		{"claim bars the land", tracker.KindIssue, land, Gates{Exempt: true, Land: LandGate{ClaimBars: "claim of #6", Queued: "#4"}},
			nil, Land, "#6", Effects{Ticket: TicketBarred}},
		{"land delay", tracker.KindIssue, land, Gates{Exempt: true, Land: LandGate{Delayed: true, Dirty: "a.md"}}, nil, Land,
			"attempt", Effects{Ticket: TicketDelayed}},
		{"dirty local/ edit", tracker.KindIssue, land, Gates{Exempt: true, Land: LandGate{Dirty: "a.md"}}, nil, Land, "a.md",
			Effects{Ticket: TicketDelayed}},
		{"an issue ahead in the queue", tracker.KindIssue, land, Gates{Exempt: true, Land: LandGate{Ahead: true}}, nil, Land,
			"ahead", Effects{Ticket: TicketAhead}},
		{"queued checks wait for the ticket first", tracker.KindIssue, queued,
			Gates{Exempt: true, Land: LandGate{Queued: "#4"}, Slot: SlotGate{Mac: "memory"}}, nil, Launch, "#4",
			Effects{Ticket: TicketQueued}},
		{"queued checks with the ticket wait for a slot", tracker.KindIssue, queued,
			Gates{Exempt: true, Slot: SlotGate{Limit: 1, Busy: 1}}, nil, Launch, "1 of 1", Effects{Ticket: TicketTake, Slot: SlotWaits}},
		{"launch starts", tracker.KindIssue, code, Gates{Exempt: true, Slot: free}, nil, Launch, "", Effects{}},
		{"part waits for the user", tracker.KindPart, Decision{Kind: Hold, Reason: reasonWaiting}, Gates{}, nil, Hold,
			"waits for the user's answer", Effects{Release: true}},
		{"issue waits for the user", tracker.KindIssue, Decision{Kind: Hold, Reason: reasonWaiting}, Gates{}, nil, Hold,
			"waits for the user's answer", Effects{Release: true}},
		{"part handed on a comment", tracker.KindPart, Decision{Kind: Leader, Reason: reasonComment}, Gates{}, nil, Leader,
			"handed to the foreman: a new comment from the user", Effects{}},
		{"review handed on a comment", tracker.KindReview, Decision{Kind: Leader, Reason: reasonComment}, Gates{}, nil, Leader,
			"handed to the inspector: a new comment from the user", Effects{}},
		{"problem over the land ticket", tracker.KindIssue, land, Gates{Exempt: true, Problem: p, Land: LandGate{Queued: "#4"}},
			nil, Land, problem, Effects{Ticket: TicketQueued}},
		{"problem over a claim", tracker.KindIssue, land, Gates{Exempt: true, Problem: p, Land: LandGate{ClaimBars: "claim of #6"}},
			nil, Land, problem, Effects{Ticket: TicketBarred}},
		{"problem over a land delay", tracker.KindIssue, land, Gates{Exempt: true, Problem: p, Land: LandGate{Delayed: true}}, nil,
			Land, problem, Effects{Ticket: TicketDelayed}},
		{"problem over an update hold", tracker.KindIssue, checks,
			Gates{Exempt: true, Problem: p, Slot: SlotGate{Free: true, UpdateHolds: true}}, nil, Launch, problem, Effects{}},
		{"problem over a comment", tracker.KindPart, Decision{Kind: Leader, Reason: reasonComment}, Gates{Problem: p}, nil, Leader,
			problem, Effects{}},
		{"problem with no move", tracker.KindIssue, Decision{}, Gates{Problem: p}, nil, "", problem, Effects{}},
		{"Stop over a problem", tracker.KindIssue, code, Gates{Exempt: true, Held: HeldStop, Problem: p}, nil, "", "Stop",
			Effects{Freeze: tracker.StepCode}},
		{"chat over a problem", tracker.KindReview, code, Gates{ChatOpen: true, Problem: p, Slot: free}, nil, "", "chat", Effects{}},
		{"slot over a problem", tracker.KindIssue, code, Gates{Exempt: true, Problem: p, Slot: SlotGate{Busy: 1, Limit: 1,
			Holders: []int64{3}}}, nil, Launch, "#3", Effects{Slot: SlotWaits}},
		{"Mac over a problem", tracker.KindReview, code, Gates{Problem: p, Slot: SlotGate{Mac: "memory"}}, nil, Launch, "memory",
			Effects{Slot: MacWaits}},
		{"limit over a problem", tracker.KindIssue, checks, Gates{Exempt: true, Problem: p, Slot: SlotGate{Free: true,
			LimitFull: true, LimitHolders: "#1, #2"}}, nil, Launch, "#1, #2", Effects{Slot: LimitWaits, LimitMark: true}},
		{"blocked coder over a problem", tracker.KindIssue, Decision{Kind: Leader, Reason: "coder blocked"}, Gates{Problem: p}, nil,
			Leader, "coder blocked", Effects{}},
		{"user approval over a problem", tracker.KindIssue, code, Gates{Exempt: true, Problem: p, Slot: free},
			ask(tracker.ApproveUser, true), Hold, "user", Effects{Release: true, AskWait: "waits for user's approval before:code"}},
		{"launch with a problem starts", tracker.KindIssue, code, Gates{Exempt: true, Problem: p, Slot: free}, nil, Launch, "",
			Effects{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			in := &Input{Item: tracker.Item{ID: 1, Kind: c.kind, State: tracker.StateWorking, Approvals: c.appr}, Groom: groom,
				Gates: c.g}
			f := DecideMove(in, &c.d)

			if f.Move.Kind != c.move || !reflect.DeepEqual(f.Effects, c.effects) {
				t.Errorf("move %q, effects %+v; want %q, %+v", f.Move.Kind, f.Effects, c.move, c.effects)
			}

			if c.fact == "" && f.Reason != "" || !strings.Contains(f.Reason, c.fact) || !reflect.DeepEqual(f.Next, c.d) {
				t.Errorf("reason %q, next %+v; want one naming %q, next %+v", f.Reason, f.Next, c.fact, c.d)
			}

			if wait := c.effects.AskWait; wait != "" && f.Reason != wait {
				t.Errorf("reason %q, want the ask's wording %q alone", f.Reason, wait)
			}

			if strings.Contains(f.Reason, reasonWaiting) || strings.Contains(f.Reason, reasonComment) {
				t.Errorf("reason %q holds Next's internal wording", f.Reason)
			}

			if f.Step != cmp.Or(c.d.Step, c.d.Kind) {
				t.Errorf("step %q, want %q", f.Step, cmp.Or(c.d.Step, c.d.Kind))
			}
		})
	}
}

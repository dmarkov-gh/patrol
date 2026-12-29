package flow

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

// optionFuncs are the functions of the package that return an ask's options, as its source declares them.
func optionFuncs(t *testing.T) []string {
	t.Helper()

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	var out []string

	fset := token.NewFileSet()

	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}

		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}

		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if ok && fn.Type.Results != nil && len(fn.Type.Results.List) == 1 &&
				types.ExprString(fn.Type.Results.List[0].Type) == "[]tracker.Option" {
				out = append(out, fn.Name.Name)
			}
		}
	}

	slices.Sort(out)

	return out
}

// phoneKeys are the keys of options PhoneMay passes; every refusal must be a line for the phone.
func phoneKeys(t *testing.T, name string, kind tracker.Kind, step string, options []tracker.Option) []string {
	t.Helper()

	var keys []string

	for _, key := range append([]string{"no such key", ""}, optionKeys(options)...) {
		err := tracker.PhoneMay(kind, step, options, key)
		if err == nil {
			keys = append(keys, key)

			continue
		}

		if why, ok := errors.AsType[tracker.PhoneError](err); !ok || why == "" || strings.Contains(string(why), "\n") {
			t.Errorf("%s: %q of a %s on %q refused with %q, want one line", name, key, kind, step, err)
		}
	}

	return keys
}

func optionKeys(options []tracker.Option) []string {
	out := make([]string, len(options))
	for k := range options {
		out[k] = options[k].Key
	}

	return out
}

// TestPhoneMayOptionSets: of every option set the flow asks with, a phone gets an issue's groom and mockup approve, the
// replies, Continue and the plain Land alone.
func TestPhoneMayOptionSets(t *testing.T) {
	t.Parallel()

	picks := QuestionOptions([]tracker.Option{{Key: "A", Action: tracker.ActLand}, {Key: "B"}})
	reload := &Input{Item: tracker.Item{Shape: tracker.Shape{Reload: true}}}
	sets := []struct {
		name, step string
		options    []tracker.Option
		keys       []string // what a phone may answer an issue's ask with
	}{
		{"groomOptions", tracker.StepGroom, groomOptions(), []string{"Go", keyRework}},
		{"TriageOptions", tracker.StepGroom, TriageOptions(tracker.StepGroom), []string{keyAnswer}},
		{"TriageOptions", tracker.StepTriage, TriageOptions(tracker.StepTriage), []string{keyAnswer}},
		{"mockupOptions", tracker.StepMockup, mockupOptions(), []string{"Approve", keyRework}},
		{"mockupOnlyOptions", tracker.StepMockup, mockupOnlyOptions(), []string{"Approve", keyRework}},
		{"finalOptions", tracker.StepReview, finalOptions(false, false, false), []string{keyLand}},
		{"finalOptions", tracker.StepReview, finalOptions(true, true, false), []string{keyLand}},
		{"finalOptions", tracker.StepChecks, finalOptions(true, true, true), nil},
		{"landOptions", tracker.StepReview, landOptions(reload), nil},
		{"landOptions", tracker.StepReview, landOptions(&Input{Changed: []string{"app/main.go"}}), []string{keyLand}},
		{"StuckOptions", tracker.StepCode, StuckOptions(), []string{keyAnswer}},
		{"capOptions", tracker.StepReview, capOptions(), []string{"Continue"}},
		{"wontfixOptions", tracker.StepPlan, wontfixOptions(), []string{"Plan"}},
		{"QuestionOptions", tracker.StepCode, picks, []string{"A", "B"}},
		{"QuestionOptions", tracker.StepMockup, picks, []string{"A", "B"}},
		{"pullOptions", tracker.StepReview, pullOptions(), nil},
		{"pullStuckOptions", tracker.StepReview, pullStuckOptions(tracker.StepReview), []string{"Review again"}},
		{"pullStuckOptions", tracker.StepCode, pullStuckOptions(tracker.StepCode), []string{"Retry"}},
		{"pullStuckOptions", tracker.StepChecks, pullStuckOptions(tracker.StepChecks), []string{"Retry checks"}},
		{"shipOptions", tracker.StepDraft, shipOptions([]string{"anna"}), nil},
		{"ciOptions", tracker.StepCI, ciOptions(), nil},
		{"doneOptions", tracker.StepReview, doneOptions(), nil},
		{"threadsOptions", tracker.StepDraft, threadsOptions(), nil},
		{"blockedOptions", tracker.StepReview, blockedOptions(), nil},
		{"approvedOptions", tracker.StepReview, approvedOptions(), nil},
		{"pickOptions", tracker.StepReview, pickOptions(), nil},
	}

	parts := []string{"shipOptions", "doneOptions", "threadsOptions", "blockedOptions", "approvedOptions", "pickOptions", "ciOptions"}
	named := map[string]bool{}

	for _, set := range sets {
		named[set.name] = true

		if !slices.Contains(parts, set.name) {
			if got := phoneKeys(t, set.name, tracker.KindIssue, set.step, set.options); !slices.Equal(got, set.keys) {
				t.Errorf("%s on %s: a phone may answer %q, want %q", set.name, set.step, got, set.keys)
			}
		}

		for _, kind := range []tracker.Kind{tracker.KindPart, tracker.KindReview} {
			if got := phoneKeys(t, set.name, kind, set.step, set.options); got != nil {
				t.Errorf("%s of a %s: a phone may answer %q", set.name, kind, got)
			}
		}
	}

	if got, want := slices.Sorted(maps.Keys(named)), optionFuncs(t); !slices.Equal(got, want) {
		t.Errorf("the table holds %q, the package declares %q", got, want)
	}

	for _, action := range []string{tracker.ActShip, tracker.ActPost, tracker.ActDone, tracker.ActRework, tracker.ActDrop, tracker.ActAccept, ""} {
		for _, step := range []string{"", tracker.StepGroom, tracker.StepMockup, tracker.StepReview} {
			if got := phoneKeys(t, action, tracker.KindIssue, step, []tracker.Option{{Key: "k", Action: action}}); got != nil {
				t.Errorf("a phone may answer %q on step %q", action, step)
			}
		}
	}
}

const phoneFile = "app/internal/flow/state.go"

// landAsked is an issue of shape sh reviewed clean on files and waiting for its Land.
func landAsked(sh *tracker.Shape, files ...string) *hist {
	return issue(sh).changed(files...).passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(true, false, false), "")
}

// phoneLanded answers the last ask with a phone's Land for the current tree.
func (h *hist) phoneLanded() *hist {
	a := &h.in.Asks[len(h.in.Asks)-1]
	a.Answered, a.AnswerKey, a.Tree = h.next*10+2, keyLand, h.in.Tree

	return h
}

func (h *hist) with(edit func(in *Input)) *hist {
	edit(&h.in)

	return h
}

func lastStep(in *Input) *tracker.Step { return &in.Steps[len(in.Steps)-1] }

func TestNewestAnswerOfOneSecond(t *testing.T) {
	t.Parallel()

	asks := []tracker.Ask{{ID: 1, Answered: 5}, {ID: 2, Answered: 5}, {ID: 3}}
	if a := NewestAnswer(asks); a == nil || a.ID != 2 {
		t.Errorf("newest answer %+v, want ask 2", a)
	}
}

func TestPhoneLandRefusals(t *testing.T) {
	t.Parallel()

	blocker := []contract.Finding{{Severity: contract.SeverityBlocker, Text: "nil deref"}}

	// Each edit keeps the tree of the ask's step, so nothing but its own rule refuses it.
	refused := map[string]func(in *Input){
		"protected":            func(in *Input) { in.Changed = append(in.Changed, ".claude/agents/coder.md") },
		"risky":                func(in *Input) { in.Changed = append(in.Changed, "scripts/start") },
		"plain":                func(in *Input) { in.Plain = []string{"/w/config.yml"} },
		"unasked":              func(in *Input) { lastStep(in).Output.Removed = []string{"the retry"} },
		"removed":              func(in *Input) { in.Steps[0].Output.Removed = []string{"the retry"} },
		"accepted":             func(in *Input) { in.Accepted = &tracker.Accepted{Actor: "user"} },
		"gate replay":          func(in *Input) { in.GateReplay.Error = "no build" },
		"the shape reloads":    func(in *Input) { in.Item.Shape.Reload = true },
		"a required switch":    func(in *Input) { in.Asks[0].Options = finalOptions(true, true, true) },
		"the level reloads":    func(in *Input) { in.LevelReload = true },
		"a migration":          func(in *Input) { in.Changed = append(in.Changed, "app/internal/store/migrations/20260101000000_x.sql") },
		"a standing blocker":   func(in *Input) { lastStep(in).Output.Findings = blocker },
		"a web file":           func(in *Input) { in.Changed = append(in.Changed, "app/internal/web/web.go") },
		"a web file in caps":   func(in *Input) { in.Changed = append(in.Changed, "app/Internal/Web/web.go") },
		"a remote file":        func(in *Input) { in.Changed = append(in.Changed, "app/internal/remote/device.go") },
		"a rename out of them": func(in *Input) { in.Changed = []string{"app/internal/flow/moved.go", "app/internal/web/moved.go"} },
		"a conflict":           func(in *Input) { in.Conflict = []string{phoneFile} },
		"no tree":              func(in *Input) { in.Tree, lastStep(in).Tree = "", "" },
		"a moved tree":         func(in *Input) { in.Tree = "t2" },
		"a later code step": func(in *Input) {
			in.Steps = append(in.Steps, tracker.Step{ID: 99, Step: tracker.StepCode, Tree: in.Tree})
		},
		"another attempt": func(in *Input) { in.Asks[0].Step = 77 },
		"a part":          func(in *Input) { in.Item.Kind = tracker.KindPart },
		"no land ask":     func(in *Input) { in.Asks[0].Options = mockupOptions() },
	}

	for name, edit := range refused {
		h := landAsked(&major, phoneFile).with(edit)

		err := PhoneLand(&h.in, &h.in.Asks[0])
		if why, ok := errors.AsType[tracker.PhoneError](err); !ok || why == "" {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}

	h := landAsked(&small, phoneFile).phoneLanded()
	if h.in.Asks[0].Tree = "t0"; PhoneLand(&h.in, &h.in.Asks[0]) == nil {
		t.Error("an answer for another tree passes")
	}

	for _, kind := range []string{ReasonLandTap, ReasonUnmet, ReasonDropped, "a new reason"} {
		if phoneReason([]Reason{{Kind: ReasonMockup}, {Kind: kind}}) == nil {
			t.Errorf("the reason %q passes", kind)
		}
	}

	for name, sh := range map[string]*tracker.Shape{"plain": &small, "an approved mockup": &major} {
		h := landAsked(sh, phoneFile, "app/internal/webhook/hook.go")
		if err := PhoneLand(&h.in, &h.in.Asks[0]); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestVoidedPhoneLandAsksAgain: a phone's or the deputy's Land that no longer holds is no answer, each by its own rules;
// the Mac's on the same change is one.
func TestVoidedPhoneLandAsksAgain(t *testing.T) {
	t.Parallel()

	landed := func() *hist { return landAsked(&small, phoneFile).phoneLanded() }

	if got := Next(&landed().in); got.Kind != Land || got.Reload {
		t.Fatalf("a standing phone land: %+v, want a plain Land", got)
	}

	carried := landed().with(func(in *Input) { in.Base, in.Carried = "b2", true })
	if got := Next(&carried.in); got.Kind != Launch || got.Step != tracker.StepChecks || !got.Queued {
		t.Fatalf("a standing phone land on a new base: %+v, want its checks", got)
	}

	if got := Next(&carried.do(tracker.StepChecks, tracker.ResPassed).in); got.Kind != Land || got.Reload {
		t.Fatalf("after those checks: %+v, want a plain Land", got)
	}

	voids := map[string]func(in *Input){
		"a web file":        func(in *Input) { in.Changed = append(in.Changed, "app/internal/web/web.go") },
		"the level reloads": func(in *Input) { in.LevelReload = true },
	}

	for name, edit := range voids {
		h := landed().with(edit)
		if len(TapReasons(&h.in)) > 0 {
			t.Fatalf("%s: tap reasons %+v, want none", name, TapReasons(&h.in))
		}

		got := Next(&h.in)
		if got.Kind != AskUser || got.Ask.Kind != AskFinal || len(got.Ask.Options) < 3 {
			t.Errorf("%s: %+v, want a new land ask", name, got)
		}

		h.in.Base, h.in.Behind = "b2", true

		if got = Next(&h.in); got.Step != tracker.StepChecks || !got.Quick || got.Queued {
			t.Errorf("%s behind main: %+v, want a quick round", name, got)
		}

		mac := landed().with(edit)
		if mac.in.Asks[0].Tree = ""; Next(&mac.in).Kind != Land {
			t.Errorf("%s: the Mac's Land gives %+v, want Land", name, Next(&mac.in))
		}
	}

	voidedByChange(t, landed)
	deputyVoided(t, landed, voids)
}

// deputyVoided checks the deputy's Land on what voids a phone's one, which leaves it standing, and on its own voids.
func deputyVoided(t *testing.T, landed func() *hist, voids map[string]func(in *Input)) {
	t.Helper()

	deputys := func() *hist {
		return landed().with(func(in *Input) { in.Asks[0].By, in.Asks[0].Basis = tracker.AuthorDeputy, []string{tracker.RoleSage} })
	}

	for name, edit := range voids {
		if got := Next(&deputys().with(edit).in); got.Kind != Land {
			t.Errorf("%s: the deputy's Land gives %+v, want Land", name, got)
		}
	}

	void := deputys().with(func(in *Input) { in.DeputyVoid = true })
	if got := Next(&void.in); got.Kind != AskUser || got.Ask.Kind != AskFinal {
		t.Errorf("the deputy's Land the rules no longer give: %+v, want a new land ask", got)
	}

	void.in.Base, void.in.Behind = "b2", true
	if got := Next(&void.in); got.Step != tracker.StepChecks || !got.Quick || got.Queued {
		t.Errorf("a void Land of the deputy behind main: %+v, want a quick round", got)
	}

	voidedByChange(t, deputys)
}

// voidedByChange checks a phone's or the deputy's Land after its tree moved and after a blocker came.
func voidedByChange(t *testing.T, landed func() *hist) {
	t.Helper()

	moved := landed().with(func(in *Input) { in.Tree, in.GateReplay = "t2", &tracker.GateReplay{Tree: "t2", Judged: 1} })
	if got := Next(&moved.in); got.Kind == Land || got.Queued {
		t.Errorf("a moved tree: %+v", got)
	}

	again := moved.do(tracker.StepCode, tracker.ResDone).do(tracker.StepReview, tracker.ResClean).do(tracker.StepChecks, tracker.ResPassed)
	if got := Next(&again.in); got.Kind != AskUser || got.Ask.Kind != AskFinal {
		t.Errorf("a moved tree reviewed and checked: %+v, want a new land ask", got)
	}

	blocked := landed().with(func(in *Input) {
		in.Steps[len(in.Steps)-1].Output.Findings = []contract.Finding{{Severity: contract.SeverityBlocker, Text: "nil deref"}}
	})
	if got := Next(&blocked.in); got.Kind == Land || got.Queued {
		t.Errorf("a blocker after the answer: %+v", got)
	}
}

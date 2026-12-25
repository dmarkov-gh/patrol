package contract

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// okAll covers every check of a mode but those named.
func okAll(mode Mode, except ...string) []OK {
	var out []OK

	for _, c := range Checks(mode) {
		if !slices.Contains(except, c) {
			out = append(out, OK{Check: c, Read: "x"})
		}
	}

	return out
}

func TestNormalize(t *testing.T) {
	t.Parallel()

	findings := []Finding{
		{Check: "tests", Severity: SeverityNit, Text: "name", Confidence: 90},
		{Check: "correctness", Severity: SeverityBlocker, Path: "a.go", Line: 3, Text: "nil", Confidence: 95, Verified: true},
		{Check: "correctness", Severity: SeverityShould, Path: "a.go", Line: 3, Text: "wrap", Confidence: 85, Fix: "wrap it"},
		{Check: "security", Severity: SeverityBlocker, Path: "b.go", Text: "guess", Confidence: 90},
		{Check: "prose", Severity: SeverityShould, Text: "vague", Confidence: 79},
	}

	kept, dropped, err := Normalize(ModeIssue, findings, okAll(ModeIssue, "tests", "correctness", "security", "prose"))
	if err != nil {
		t.Fatal(err)
	}

	want := []Finding{
		{Check: "correctness", Severity: SeverityBlocker, Path: "a.go", Line: 3, Text: "nil; wrap", Fix: "wrap it", Confidence: 95,
			Verified: true},
		{Check: "security", Severity: SeverityShould, Path: "b.go", Text: "guess", Confidence: 90},
		{Check: "tests", Severity: SeverityNit, Text: "name", Confidence: 90},
	}
	if !reflect.DeepEqual(kept, want) {
		t.Errorf("kept %+v\nwant %+v", kept, want)
	}

	if len(dropped) != 1 || dropped[0].Text != "vague" {
		t.Errorf("dropped %+v, want the 79 one", dropped)
	}

	if Verdict(kept) != VerdictNeedWork || Verdict(kept[1:]) != VerdictNeedWork || Verdict(kept[2:]) != VerdictApprove {
		t.Errorf("verdicts %s %s %s", Verdict(kept), Verdict(kept[1:]), Verdict(kept[2:]))
	}

	here := Finding{Check: "correctness", Severity: SeverityShould, Path: "a.go", Line: 3, Text: "nil", Confidence: 90}
	away := Finding{Check: "correctness", Severity: SeverityBlocker, Path: "a.go", Line: 3, Text: "log", Confidence: 90,
		Verified: true, Routed: "docs"}
	nit, filed := away, away
	nit.Severity, filed.Severity, filed.Instruction = SeverityNit, SeverityNit, 7
	nit.Instruction = 7

	kept, _, err = Normalize(ModePart, []Finding{here, away, filed}, okAll(ModePart, "correctness"))
	if want := []Finding{here, nit}; err != nil || !reflect.DeepEqual(kept, want) {
		t.Errorf("part kept %+v %v\nwant %+v", kept, err, want)
	}

	kept, _, err = Normalize(ModeIssue, []Finding{filed}, okAll(ModeIssue, "correctness"))
	if err != nil || len(kept) != 1 || kept[0].Routed != "" || kept[0].Instruction != 0 {
		t.Errorf("issue kept %+v %v, want the route cleared", kept, err)
	}
}

func TestVerdict(t *testing.T) {
	t.Parallel()

	f := func(s Severity) Finding { return Finding{Severity: s} }

	for _, c := range []struct {
		name     string
		kept     []Finding
		verdict  string
		sendBack bool
	}{
		{"none", nil, VerdictApprove, false},
		{"nits", []Finding{f(SeverityNit), f(SeverityNit)}, VerdictApprove, false},
		{"question", []Finding{f(SeverityQuestion), f(SeverityNit)}, VerdictNeedWork, false},
		{"should", []Finding{f(SeverityShould)}, VerdictNeedWork, true},
		{"blocker", []Finding{f(SeverityBlocker)}, VerdictNeedWork, true},
	} {
		if got := Verdict(c.kept); got != c.verdict {
			t.Errorf("%s: verdict %s, want %s", c.name, got, c.verdict)
		}

		if got := SendsBack(c.kept); got != c.sendBack {
			t.Errorf("%s: SendsBack %v, want %v", c.name, got, c.sendBack)
		}
	}
}

func TestOutsidePlanBlocks(t *testing.T) {
	t.Parallel()

	p := Plan{Files: []File{{Path: "a.go", Op: OpChange}, {Path: "old.go", Op: OpRename, To: "new.go"}}}
	out := Outside([]string{"a.go", "new.go", "old.go", "extra.go"}, p.Paths(), nil, anyFile)

	if len(out) != 1 || out[0].Path != "extra.go" || out[0].Check != CheckPlan || !out[0].Verified ||
		Outside([]string{"x.go"}, nil, nil, anyFile) != nil {
		t.Fatalf("outside %+v", out)
	}
}

func anyFile(string) bool { return true }

func TestOutsideCoversPlannedDir(t *testing.T) {
	t.Parallel()

	const refused = "src/guarded.go"

	coverable := func(f string) bool { return f != refused }
	changed := []string{"src/a.go", "src/b/c/d.go", "srcx/a.go", refused}

	for _, dir := range []string{"src", "src/"} {
		var got []string
		for _, f := range Outside(changed, []string{dir}, nil, coverable) {
			got = append(got, f.Path)
		}

		if want := []string{"srcx/a.go", refused}; !slices.Equal(got, want) {
			t.Errorf("%s: outside %q, want %q", dir, got, want)
		}
	}

	if out := Outside([]string{refused}, []string{"src", refused}, nil, coverable); out != nil {
		t.Errorf("named exactly: %+v", out)
	}
}

func TestNamedBlockerPaths(t *testing.T) {
	t.Parallel()

	findings := []Finding{
		{Severity: SeverityBlocker, Path: "a/b.go", Fix: "edit `ui/src/x.tsx:12` and `ui/src/y.tsx:3-8`, see c.go and `lib`"},
		{Severity: SeverityShould, Path: "d.go", Fix: "`e.go`"},
	}

	for path, want := range map[string]bool{
		"a/b.go": true, "ui/src/x.tsx": true, "ui/src/y.tsx": true,
		"c.go": false, "ui/src": false, "x.tsx": false, "d.go": false, "e.go": false, "ui/src/x": false,
	} {
		if got := Named(findings, path); got != want {
			t.Errorf("Named(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestOutsideMatchesMigrationStamp(t *testing.T) {
	t.Parallel()

	const dir = "app/internal/store/migrations/"

	planned := []string{dir + "20261111130000_area_run_item.sql", "migrations/20261111_120000_x.sql"}
	changed := []string{dir + "20261111152137_area_run_item.sql", "migrations/20261111_151751_x.sql"}

	if out := Outside(changed, planned, nil, anyFile); out != nil {
		t.Errorf("stamp only: %+v", out)
	}
}

func TestOutsideMatchesMigrationPlaceholder(t *testing.T) {
	t.Parallel()

	const dir = "app/internal/store/migrations/"

	for _, name := range []string{"<timestamp>_x.sql", "<new timestamp>_x.sql", "<new>_x.sql", "YYYYMMDDHHMMSS_x.sql"} {
		if out := Outside([]string{dir + "20261114184439_x.sql"}, []string{dir + name}, nil, anyFile); out != nil {
			t.Errorf("%s: %+v", name, out)
		}
	}
}

func TestOutsideBlocksPlaceholderOtherMigration(t *testing.T) {
	t.Parallel()

	const dir = "app/internal/store/migrations/"

	for _, tc := range []struct{ planned, changed string }{
		{dir + "<timestamp>_y.sql", dir + "20261114184439_x.sql"},
		{dir + "YYYYMMDDHHMMSS_y.sql", dir + "20261114184439_x.sql"},
		{dir + "<timestamp>_x.sql", "other/dir/20261114184439_x.sql"},
		{dir + "<timestamp>_x.sql", dir + "x.sql"},
		{dir + "<timestamp>_x.sql", dir + "<timestamp>_x.sql"},
	} {
		if tc.changed != tc.planned {
			if out := Outside([]string{tc.changed}, []string{tc.planned}, nil, anyFile); len(out) != 1 {
				t.Errorf("%s: %+v", tc.changed, out)
			}
		}
	}
}

func TestOutsideBlocksOtherMigration(t *testing.T) {
	t.Parallel()

	const dir = "app/internal/store/migrations/"

	planned := []string{dir + "20261111130000_area_run_item.sql"}

	for _, f := range []string{dir + "20261111160000_other.sql", "other/dir/20261111152137_area_run_item.sql",
		dir + "area_run_item.sql"} {
		if out := Outside([]string{f}, planned, nil, anyFile); len(out) != 1 {
			t.Errorf("%s: %+v", f, out)
		}
	}
}

func TestOutsideSkipsDerivedFiles(t *testing.T) {
	t.Parallel()

	gen := map[string][]string{"ui/src/api/web.ts": {"app/internal/web/task.go"}}
	planned := []string{"app/internal/web/other.go"}
	derived := []string{"ui/src/api/web.ts", "app/go.sum", "ui/package-lock.json", "vendor/m/a.go", "app/y_test.go",
		"ui/src/y.test.tsx", "app/internal/x/testdata/a.json", "test/Unit/FooTest.php", "test/Stub/Bar.php",
		"tests/a.php", "src/__tests__/a.ts", "src/FooTest.php", "x.spec.ts", "pkg/test_a.py", "pkg/a_test.py",
		"composer.lock", "yarn.lock", "pnpm-lock.yaml", "poetry.lock", "uv.lock"}

	if out := Outside(derived, planned, gen, anyFile); out != nil {
		t.Errorf("derived files: %+v", out)
	}

	blocked := []string{"ui/src/api/web.ts", "app/go.mod", "src/Foo.php", "src/Contest.php", "src/test", "latest/a.php",
		"pkg/test_a.txt"}
	if out := Outside(blocked, planned, nil, anyFile); len(out) != len(blocked) {
		t.Errorf("no tygo config, not tests: %+v", out)
	}
}

func TestOutsideSkipsKitDoc(t *testing.T) {
	t.Parallel()

	const catalog, other = "ui/src/features/page/catalog.ts", "docs/ui/design.md"

	gen := Generated(fstest.MapFS{"app/tygo.yaml": {}})
	out := Outside([]string{catalog, "docs/ui/kit.md", other}, []string{catalog}, gen, anyFile)

	if len(out) != 1 || out[0].Path != other {
		t.Errorf("outside %+v, want only %s", out, other)
	}
}

func TestGeneratedParsesTygo(t *testing.T) {
	t.Parallel()

	cfg := "packages:\n" +
		"  - path: patrol/internal/web\n    output_path: ../ui/src/api/web.ts\n    include_files: [a.go, b.go]\n" +
		"  - path: patrol/internal/roster\n    output_path: ../ui/src/api/roster.ts\n"
	fsys := fstest.MapFS{
		"app/tygo.yaml":                    {Data: []byte(cfg)},
		"app/internal/roster/dept.go":      {},
		"app/internal/roster/dept_test.go": {},
		"app/internal/roster/note.txt":     {},
	}

	want := map[string][]string{
		"ui/src/api/web.ts":      {"app/internal/web/a.go", "app/internal/web/b.go"},
		"ui/src/api/roster.ts":   {"app/internal/roster/dept.go"},
		"ui/src/api/needs.json":  {"app/internal/featurelist/needs.go"},
		"ui/src/api/manifest.ts": {"app/internal/featurelist/manifest.go"},
		"docs/ui/kit.md":         {"ui/src/features/page/catalog.ts"},
	}
	if got := Generated(fsys); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	if got := Generated(fstest.MapFS{}); len(got) != 0 {
		t.Errorf("missing: %v", got)
	}

	if got := Generated(fstest.MapFS{"app/tygo.yaml": {Data: []byte("packages: [")}}); len(got) != 0 {
		t.Errorf("malformed: %v", got)
	}
}

func TestPlanOnly(t *testing.T) {
	t.Parallel()

	out := func(path string) Finding {
		return Finding{Check: CheckPlan, Severity: SeverityBlocker, Path: path, Text: "x"}
	}
	other := Finding{Check: "correctness", Severity: SeverityBlocker, Text: "x"}
	should := Finding{Check: CheckPlan, Severity: SeverityShould, Path: "s.go", Text: "x"}

	for _, c := range []struct {
		name     string
		findings []Finding
		want     []string
	}{
		{"only plan-check", []Finding{out("a.go"), out("b.go")}, []string{"a.go", "b.go"}},
		{"a repeated path", []Finding{out("a.go"), out("b.go"), out("a.go")}, []string{"a.go", "b.go"}},
		{"below blocker is ignored", []Finding{out("a.go"), should}, []string{"a.go"}},
		{"mixed", []Finding{out("a.go"), other}, nil},
		{"no path", []Finding{{Check: CheckPlan, Severity: SeverityBlocker, Text: "x"}}, nil},
		{"should beside another blocker", []Finding{should, other}, nil},
		{"no blocker", []Finding{should}, nil},
		{"none", nil, nil},
	} {
		if got := PlanOnly(c.findings); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func blocker(verified bool, confidence int) Finding {
	return Finding{Check: checkPlanned, Severity: SeverityBlocker, Path: "a.go", Text: "off plan", Confidence: confidence, Verified: verified}
}

func TestNormalizeKeepsBlockedPartial(t *testing.T) {
	t.Parallel()

	f := blocker(true, 95)

	kept, _, err := Normalize(ModePart, []Finding{f}, okAll(ModePart, checkPlanned, checkCorrectness, "user-flow"))
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(kept, []Finding{f}) || Verdict(kept) != VerdictNeedWork {
		t.Errorf("kept %+v, verdict %s; want the blocker, need-work", kept, Verdict(kept))
	}

	if err := Covered(ModePart, []Finding{f}, okAll(ModePart, checkPlanned, checkCorrectness, "user-flow")); err == nil ||
		!strings.Contains(err.Error(), "no finding or ok for correctness, user-flow") {
		t.Errorf("Covered stays strict: %v", err)
	}
}

func TestNormalizeRefuses(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name     string
		mode     Mode
		findings []Finding
		ok       []OK
		want     string
	}{
		{"uncovered check", ModeIssue, nil, okAll(ModeIssue, "tests", "prose"), "no finding or ok for tests, prose"},
		{"question outside mr", ModeIssue, []Finding{{Check: "tests", Severity: SeverityQuestion, Text: "why", Confidence: 90}},
			okAll(ModeIssue), `no severity "question"`},
		{"unknown check", ModeDesign, []Finding{{Check: "tests", Severity: SeverityNit, Text: "x", Confidence: 90}}, okAll(ModeDesign),
			`no check "tests"`},
		{"ok of an unknown check", ModeMR, nil, append(okAll(ModeMR), OK{Check: "prose"}), `no check "prose"`},
		{"confidence above 100", ModeMR, []Finding{{Check: "tests", Severity: SeverityNit, Text: "x", Confidence: 101}}, okAll(ModeMR),
			"confidence 101"},
		{"no text", ModeMR, []Finding{{Check: "tests", Severity: SeverityNit, Confidence: 90}}, okAll(ModeMR), "no text"},
		{"unknown mode", "pr", nil, nil, `mode "pr"`},
		{"unverified blocker", ModePart, []Finding{blocker(false, 95)}, okAll(ModePart, "correctness"), "no finding or ok for correctness"},
		{"blocker below MinConfidence", ModePart, []Finding{blocker(true, MinConfidence-1)}, okAll(ModePart, "correctness"),
			"no finding or ok for correctness"},
		{"only a should", ModePart, []Finding{{Check: checkPlanned, Severity: SeverityShould, Text: "x", Confidence: 95, Verified: true}},
			okAll(ModePart, "correctness"), "no finding or ok for correctness"},
		{"verified blocker, unknown check", ModePart, []Finding{blocker(true, 95)}, append(okAll(ModePart, "correctness"), OK{Check: "x"}),
			`no check "x"`},
		{"verified blocker, no text", ModePart, []Finding{blocker(true, 95), {Check: "tests", Severity: SeverityNit, Confidence: 90}},
			okAll(ModePart, "correctness"), "no text"},
	} {
		_, _, err := Normalize(c.mode, c.findings, c.ok)
		if !errors.Is(err, ErrReview) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}

	q := []Finding{{Check: "intent", Severity: SeverityQuestion, Text: "why", Confidence: 90}}
	if kept, _, err := Normalize(ModeMR, q, okAll(ModeMR, "intent")); err != nil || Verdict(kept) != VerdictNeedWork {
		t.Errorf("an mr question: %v, verdict %s; want need-work", err, Verdict(kept))
	}
}

func TestDesignChecksAcceptUX(t *testing.T) {
	t.Parallel()

	f := []Finding{{Check: "ux", Severity: SeverityShould, Text: "near-target · #/issues/board · Kind hangs apart", Confidence: 90}}

	kept, _, err := Normalize(ModeDesign, f, okAll(ModeDesign, "ux"))
	if err != nil || !reflect.DeepEqual(kept, f) {
		t.Errorf("a ux finding: kept %+v, %v", kept, err)
	}

	if err := Covered(ModeDesign, nil, okAll(ModeDesign)); err != nil {
		t.Errorf("an ok line for ux covers it: %v", err)
	}
}

func TestDesignReviewMissingUX(t *testing.T) {
	t.Parallel()

	_, _, err := Normalize(ModeDesign, nil, okAll(ModeDesign, "ux"))
	if !errors.Is(err, ErrReview) || !strings.Contains(err.Error(), "no finding or ok for ux") {
		t.Errorf("a design review with no ux: %v", err)
	}
}

func TestDesignWaivedMockup(t *testing.T) {
	t.Parallel()

	if _, _, err := Normalize(ModeDesign, nil, okAll(ModeDesign, CheckMockup), CheckMockup); err != nil {
		t.Errorf("a design with mockup waived: %v", err)
	}

	_, _, err := Normalize(ModeDesign, nil, okAll(ModeDesign, CheckMockup))
	if !errors.Is(err, ErrReview) || !strings.Contains(err.Error(), "no finding or ok for mockup") {
		t.Errorf("a design with no mockup waived: %v", err)
	}

	_, _, err = Normalize(ModeDesign, nil, okAll(ModeDesign, CheckMockup, "ux"), CheckMockup)
	if !errors.Is(err, ErrReview) || !strings.Contains(err.Error(), "no finding or ok for ux") {
		t.Errorf("a waived mockup hides ux: %v", err)
	}
}

func TestDesignWaivedMockupStillAccepted(t *testing.T) {
	t.Parallel()

	if _, _, err := Normalize(ModeDesign, nil, okAll(ModeDesign), CheckMockup); err != nil {
		t.Errorf("an ok on the waived mockup: %v", err)
	}

	f := []Finding{{Check: CheckMockup, Severity: SeverityShould, Text: "differs", Confidence: 90}}

	kept, _, err := Normalize(ModeDesign, f, okAll(ModeDesign, CheckMockup), CheckMockup)
	if err != nil || !reflect.DeepEqual(kept, f) {
		t.Errorf("a finding on the waived mockup: kept %+v, %v", kept, err)
	}
}

func TestLineWaived(t *testing.T) {
	t.Parallel()

	if got := Line(ModeDesign, CheckMockup); strings.Contains(got, CheckMockup) || !strings.Contains(got, "design-md, states") {
		t.Errorf("Line with mockup waived: %q", got)
	}

	if got := Line(ModeDesign); !strings.Contains(got, "design-md, mockup, states") {
		t.Errorf("Line: %q", got)
	}
}

func TestDesignFindingRuleIDRejected(t *testing.T) {
	t.Parallel()

	f := []Finding{{Check: "stable", Severity: SeverityBlocker, Text: "x", Confidence: 90}}

	_, _, err := Normalize(ModeDesign, f, okAll(ModeDesign))
	if !errors.Is(err, ErrReview) || !strings.Contains(err.Error(), `no check "stable"`) {
		t.Errorf("a docs/ui/ux.md rule id as check: %v", err)
	}
}

func TestDesignLayoutFinding(t *testing.T) {
	t.Parallel()

	f := []Finding{{Check: "layout", Severity: SeverityShould, Text: "title-wrap · #/issues/board · row title wraps", Confidence: 90}}

	kept, _, err := Normalize(ModeDesign, f, okAll(ModeDesign, "layout"))
	if err != nil || !reflect.DeepEqual(kept, f) {
		t.Errorf("a layout finding: kept %+v, %v", kept, err)
	}
}

func TestDesignLayoutOK(t *testing.T) {
	t.Parallel()

	_, _, err := Normalize(ModeDesign, nil, okAll(ModeDesign, "layout"))
	if !errors.Is(err, ErrReview) || !strings.Contains(err.Error(), "no finding or ok for layout") {
		t.Errorf("a design review with no layout: %v", err)
	}
}

func TestDesignLayoutNameAsCheck(t *testing.T) {
	t.Parallel()

	f := []Finding{{Check: "title-wrap", Severity: SeverityShould, Text: "x", Confidence: 90}}

	_, _, err := Normalize(ModeDesign, f, okAll(ModeDesign))
	if !errors.Is(err, ErrReview) || !strings.Contains(err.Error(), `no check "title-wrap"`) {
		t.Errorf("a layout check name as check: %v", err)
	}
}

func TestInstructionsSchemaIsFlat(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(InstructionsSchema([]string{"a.b", "c.d"}))
	if err != nil {
		t.Fatal(err)
	}

	var s struct {
		Items struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"items"`
	}

	if err = json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(raw), "oneOf") || !slices.Equal(s.Items.Properties["target"].Enum, []string{"a.b", "c.d"}) ||
		!slices.Equal(s.Items.Required, []string{"target", "text"}) {
		t.Errorf("instructions schema %s, want one flat object with the target enum and target, text required", raw)
	}

	for _, mode := range []Mode{ModePart, ModeMR} {
		if strings.Contains(Schema(mode, nil), `"instructions"`) {
			t.Errorf("%s without targets has instructions", mode)
		}
	}
}

func TestSchema(t *testing.T) {
	t.Parallel()

	for mode, extra := range map[Mode][]string{
		ModeIssue: {"handoff", "removed", "unrun"}, ModePart: {"handoff", "instructions", "removed", "unrun"},
		ModeMR: {"instructions", "unrun"}, ModeDesign: {"handoff", "rules", "shots"},
	} {
		extra = append(extra, "ask_off", "patrol_notes")

		var s struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Items struct {
					Properties map[string]struct {
						Enum []string `json:"enum"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"properties"`
		}

		if err := json.Unmarshal([]byte(Schema(mode, []string{"a.b"})), &s); err != nil {
			t.Fatal(err)
		}

		keys := make([]string, 0, len(s.Properties))
		for k := range s.Properties {
			keys = append(keys, k)
		}

		slices.Sort(keys)

		want := append([]string{"findings", "ok", "report", "result"}, extra...)
		slices.Sort(want)

		if !slices.Equal(keys, want) {
			t.Errorf("%s: properties %v, want %v", mode, keys, want)
		}

		finding := s.Properties["findings"].Items.Properties
		if !slices.Equal(finding["check"].Enum, Checks(mode)) {
			t.Errorf("%s: checks %v", mode, finding["check"].Enum)
		}

		_, routed := finding["routed"]
		if _, filed := finding["instruction"]; routed != (mode == ModePart) || filed != routed {
			t.Errorf("%s: routed %t, instruction %t", mode, routed, filed)
		}

		if got := slices.Contains(finding["severity"].Enum, string(SeverityQuestion)); got != (mode == ModeMR) {
			t.Errorf("%s: question allowed %t", mode, got)
		}

		for _, k := range []string{"ask_off", "instructions", "handoff"} {
			if slices.Contains(s.Required, k) {
				t.Errorf("%s: %s is required", mode, k)
			}
		}
	}
}

func TestSchemaListsUnrun(t *testing.T) {
	t.Parallel()

	for _, mode := range []Mode{ModeIssue, ModePart, ModeMR, ModeDesign} {
		var s struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Items struct {
					Required []string `json:"required"`
				} `json:"items"`
			} `json:"properties"`
		}

		if err := json.Unmarshal([]byte(Schema(mode, nil)), &s); err != nil {
			t.Fatal(err)
		}

		unrun, ok := s.Properties["unrun"]
		if want := mode != ModeDesign; ok != want {
			t.Errorf("%s: unrun listed %t", mode, ok)
		}

		if !ok {
			continue
		}

		if slices.Contains(s.Required, "unrun") {
			t.Errorf("%s: unrun is required", mode)
		}

		if want := []string{"cause", "check", "repo"}; !slices.Equal(unrun.Items.Required, want) {
			t.Errorf("%s: unrun requires %v, want %v", mode, unrun.Items.Required, want)
		}
	}
}

func TestPlanSchemaRequiresTests(t *testing.T) {
	t.Parallel()

	required, _ := PlanSchema()["required"].([]string)

	for _, k := range []string{"tests", "no_tests"} {
		if !slices.Contains(required, k) {
			t.Errorf("%s not required: %v", k, required)
		}
	}

	for _, k := range []string{"signatures", "not_doing", "options"} {
		if slices.Contains(required, k) {
			t.Errorf("%s required: %v", k, required)
		}
	}
}

func TestRefuteSchemaOffersAskOff(t *testing.T) {
	t.Parallel()

	var s struct {
		Required   []string       `json:"required"`
		Properties map[string]any `json:"properties"`
	}

	if err := json.Unmarshal([]byte(RefuteSchema()), &s); err != nil {
		t.Fatal(err)
	}

	for _, k := range []string{"ask_off", "patrol_notes"} {
		if _, ok := s.Properties[k]; !ok || slices.Contains(s.Required, k) {
			t.Errorf("%s: properties %v, required %v", k, s.Properties, s.Required)
		}
	}
}

func TestPlanMarkdown(t *testing.T) {
	t.Parallel()

	p := Plan{
		Cause: "app/a.go:12",
		Files: []File{
			{Path: "app/a.go", Op: OpChange, Change: "guard nil", Serves: "item 1"},
			{Path: "app/old.go", Op: OpRename, To: "app/new.go", Change: "name it"},
			{Path: "docs/", Op: OpChange, Change: "every page"},
		},
		Signatures: []string{"func A() error"},
		Tests:      []Test{{Name: "TestA", Covers: "a nil guard"}},
		NotDoing:   []string{"B"},
	}

	if err := p.Check(false); err != nil {
		t.Fatal(err)
	}

	md := p.Markdown()
	for _, want := range []string{"Cause: app/a.go:12\n", "- `app/old.go` → `app/new.go` — rename — name it\n",
		"- `app/a.go` — change — guard nil — item 1\n", "## Tests\n- TestA — a nil guard\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}

	p.Tests, p.NoTests = nil, "a rename"
	if md = p.Markdown(); !strings.Contains(md, "- none — a rename\n") {
		t.Errorf("no_tests:\n%s", md)
	}
}

func TestPlanCheck(t *testing.T) {
	t.Parallel()

	file := []File{{Path: "a.go", Op: OpChange, Change: "x"}}
	tests := []Test{{Name: "TestA", Covers: "a"}}

	for _, c := range []struct {
		name string
		plan Plan
		open bool
		want string
	}{
		{"no cause", Plan{Files: file, Tests: tests}, false, "no cause"},
		{"no file", Plan{Cause: "a.go:1", Tests: tests}, false, "no file"},
		{"no tests", Plan{Cause: "a.go:1", Files: file}, false, "neither tests"},
		{"outside path", Plan{Cause: "a.go:1", Files: []File{{Path: "../a.go", Op: OpChange, Change: "x"}}, Tests: tests}, false,
			"repo-relative"},
		{"bad op", Plan{Cause: "a.go:1", Files: []File{{Path: "a.go", Op: "move", Change: "x"}}, Tests: tests}, false, "op"},
		{"rename without target", Plan{Cause: "a.go:1", Files: []File{{Path: "a.go", Op: OpRename, Change: "x"}}, NoTests: "x"},
			false, "no target"},
		{"options on a plan", Plan{Cause: "a.go:1", Files: file, Tests: tests, Options: []string{"a"}}, false, "not open"},
		{"open without options", Plan{}, true, "no option"},
	} {
		if err := c.plan.Check(c.open); !errors.Is(err, ErrPlan) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}

	open := Plan{Options: []string{"a", "b"}}
	if err := open.Check(true); err != nil {
		t.Errorf("open plan: %v", err)
	}

	p := Plan{Cause: "a.go:1", Files: []File{{Path: " ./src//a.go ", Op: OpChange, Change: "x"}}, Tests: tests}
	if err := p.Check(false); err != nil || p.Files[0].Path != "src/a.go" {
		t.Errorf("clean path: %v %q", err, p.Files[0].Path)
	}

	checkControlPaths(t, tests)
	checkGlobPaths(t, tests)
}

func checkGlobPaths(t *testing.T, tests []Test) {
	t.Helper()

	for _, bad := range []string{"app/**/*.go", "a?.go", "app/{a,b}.go"} {
		for _, f := range []File{
			{Path: bad, Op: OpChange, Change: "x"},
			{Path: "a.go", Op: OpRename, To: bad, Change: "x"},
		} {
			p := Plan{Cause: "a.go:1", Files: []File{f}, Tests: tests}
			if err := p.Check(false); !errors.Is(err, ErrPlan) || !strings.Contains(err.Error(), bad) {
				t.Errorf("path %q to %q: %v", f.Path, f.To, err)
			}
		}
	}

	names := []string{"ui/[id].tsx", "db/<stamp>_x.sql", "tpl/{{name}}.go"}

	files := make([]File, 0, len(names))
	for _, name := range names {
		files = append(files, File{Path: name, Op: OpChange, Change: "x"})
	}

	p := Plan{Cause: "a.go:1", Files: files, Tests: tests}
	if err := p.Check(false); err != nil {
		t.Errorf("plain names: %v", err)
	}
}

func checkControlPaths(t *testing.T, tests []Test) {
	t.Helper()

	line, paragraph := "a"+string(rune(0x2028))+".go", "a"+string(rune(0x2029))+".go"

	for _, bad := range []string{"a\nb.go", "a.go\n", "\ta.go", "a\r.go", "a\x00.go", line, paragraph} {
		for _, f := range []File{
			{Path: bad, Op: OpChange, Change: "x"},
			{Path: "a.go", Op: OpRename, To: bad, Change: "x"},
		} {
			p := Plan{Cause: "a.go:1", Files: []File{f}, Tests: tests}
			if err := p.Check(false); !errors.Is(err, ErrPlan) || !strings.Contains(err.Error(), "control character") {
				t.Errorf("path %q to %q: %v", f.Path, f.To, err)
			}
		}
	}
}

func TestPlanReadsBareTestNames(t *testing.T) {
	t.Parallel()

	var p Plan
	if err := json.Unmarshal([]byte(`{"tests":["TestA",{"name":"TestB","covers":"b"}]}`), &p); err != nil {
		t.Fatal(err)
	}

	if want := []Test{{Name: "TestA"}, {Name: "TestB", Covers: "b"}}; !reflect.DeepEqual(p.Tests, want) {
		t.Fatalf("tests %+v, want %+v", p.Tests, want)
	}
}

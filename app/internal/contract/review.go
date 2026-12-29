// Package contract is what every reviewer answers and every planner writes, whoever calls them.
package contract

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

var ErrReview = errors.New("bad review")

// Severity is how much a finding holds the change back.
type Severity string

const (
	SeverityBlocker  Severity = "blocker"  // sends the change back and forbids approve
	SeverityShould   Severity = "should"   // a real gap; in mode mr it sends the MR back like a blocker
	SeverityNit      Severity = "nit"      // never a round, never posted on its own
	SeverityQuestion Severity = "question" // mr only: posted, holds approve, asks no changes
)

// Mode is what a review looks at.
type Mode string

const (
	ModeIssue  Mode = "issue"
	ModePart   Mode = "part"
	ModeMR     Mode = "mr"
	ModeDesign Mode = "design"
	ModeRefute Mode = "refute" // a fresh reviewer tries to refute an mr review's findings
)

const (
	VerdictApprove  = "approve"
	VerdictNeedWork = "need-work"
)

// MinConfidence is the confidence below which Normalize drops a finding.
const MinConfidence = 80

const maxConfidence = 100

// Finding is one point a reviewer makes; Confidence is 0–100, Verified a reproduction by command, test, rule line or
// path:line trace.
type Finding struct {
	Check      string   `json:"check,omitempty"`
	Severity   Severity `json:"severity,omitempty"`
	Path       string   `json:"path,omitempty"`
	Line       int      `json:"line,omitempty"`
	Text       string   `json:"text"`
	Fix        string   `json:"fix,omitempty"`
	Confidence int      `json:"confidence,omitempty"`
	Verified   bool     `json:"verified,omitempty"`
	Shot       string   `json:"shot,omitempty"`
	// Routed is the repo under REPOS or `#ID` of the part that fixes it, Instruction the request filed for it.
	Routed      string `json:"routed,omitempty"`
	Instruction int64  `json:"instruction,omitempty"`
}

// OK is a check that found nothing, with what was read or run for it.
type OK struct {
	Check string `json:"check"`
	Read  string `json:"read"`
}

// PageCheck is what a step saw walking a page line of the card: N its number among the done-when lines, from 1, Line its
// text, set by patrol.
type PageCheck struct {
	N      int    `json:"n"`
	Line   string `json:"line,omitempty"`
	Saw    string `json:"saw"`
	Passed bool   `json:"passed"`
}

// CheckPlan is the check a code step's file outside the plan fails; a review's own plan check is checkPlanned.
const CheckPlan = "plan-check"

// CheckMockup is the design check of an approved mockup; a design with none waives it.
const CheckMockup = "mockup"

// CheckDesignMD is the design check of docs/ui/design.md's rules.
const CheckDesignMD = "design-md"

const (
	checkPlanned     = "plan"
	checkCorrectness = "correctness"
	checkRules       = "rules"
	checkTests       = "tests"
)

// Checks are what a review in a mode must cover, each by a finding or an OK.
func Checks(mode Mode) []string {
	issue := []string{checkPlanned, checkCorrectness, "security", "user-flow", "done-when", checkTests, "prose"}

	switch mode {
	case ModeIssue:
		return append(issue, "simplicity")
	case ModePart:
		return append(issue, "repo-rules", "report-assumptions")
	case ModeMR:
		return []string{checkRules, checkCorrectness, "intent", "history", checkTests}
	case ModeDesign:
		return []string{CheckDesignMD, CheckMockup, "states", "430px", "ux", "layout"}
	case ModeRefute:
	}

	return nil
}

// Line is the prompt line naming a review's mode and checks, leaving out the waived ones.
func Line(mode Mode, waived ...string) string {
	checks := slices.DeleteFunc(Checks(mode), func(c string) bool { return slices.Contains(waived, c) })

	return fmt.Sprintf("Mode: %s. Checks: %s.", mode, strings.Join(checks, ", "))
}

func severities(mode Mode) []Severity {
	if mode == ModeMR {
		return []Severity{SeverityBlocker, SeverityShould, SeverityNit, SeverityQuestion}
	}

	return []Severity{SeverityBlocker, SeverityShould, SeverityNit}
}

// Normalize settles a review's findings: an unverified blocker becomes a should, one below MinConfidence is dropped,
// those on one check and line merge. Missing checks, the waived ones apart, refuse it unless a verified blocker stands.
func Normalize(mode Mode, findings []Finding, ok []OK, waived ...string) (kept, dropped []Finding, err error) {
	missing, err := covered(mode, findings, ok, waived)
	if err != nil {
		return nil, nil, err
	}

	findings = slices.Clone(findings)

	for k := range findings {
		switch f := &findings[k]; {
		case mode != ModePart: // only a part's review routes
			f.Routed, f.Instruction = "", 0
		case f.Routed != "":
			f.Severity = SeverityNit
		}
	}

	if !slices.ContainsFunc(findings, func(f Finding) bool { return f.settles() }) {
		if err := errMissing(missing); err != nil {
			return nil, nil, err
		}
	}

	for i := range findings {
		f := findings[i]
		if f.Severity == SeverityBlocker && !f.Verified {
			f.Severity = SeverityShould
		}

		if f.Confidence < MinConfidence {
			dropped = append(dropped, f)

			continue
		}

		if k := slices.IndexFunc(kept, func(g Finding) bool { return f.sameSpot(&g) }); k >= 0 {
			kept[k].merge(&f)

			continue
		}

		kept = append(kept, f)
	}

	slices.SortStableFunc(kept, func(a, b Finding) int { return cmp.Compare(rank(a.Severity), rank(b.Severity)) })

	return kept, dropped, nil
}

// Covered says every check of the mode has a finding or an OK.
func Covered(mode Mode, findings []Finding, ok []OK) error {
	missing, err := covered(mode, findings, ok, nil)
	if err != nil {
		return err
	}

	return errMissing(missing)
}

// Refuted is a finding a refute pass disproved: N its number in the list the pass read, from 1.
type Refuted struct {
	N      int    `json:"n"`
	Reason string `json:"reason"`
}

// Refute splits findings into those that stand and those the pass refuted, each refuted once with its reason.
func Refute(findings []Finding, refuted []Refuted) (kept, dropped []Finding, err error) {
	gone := map[int]bool{}

	for _, r := range refuted {
		switch {
		case r.N < 1 || r.N > len(findings):
			return nil, nil, fmt.Errorf("%w: no finding %d to refute", ErrReview, r.N)
		case gone[r.N]:
			return nil, nil, fmt.Errorf("%w: finding %d refuted twice", ErrReview, r.N)
		case strings.TrimSpace(r.Reason) == "":
			return nil, nil, fmt.Errorf("%w: finding %d refuted without a reason", ErrReview, r.N)
		}

		gone[r.N] = true
	}

	for k := range findings {
		if gone[k+1] {
			dropped = append(dropped, findings[k])
		} else {
			kept = append(kept, findings[k])
		}
	}

	return kept, dropped, nil
}

// covered checks each finding and OK is well formed and returns the unwaived checks with neither.
func covered(mode Mode, findings []Finding, ok []OK, waived []string) (missing []string, err error) {
	checks := Checks(mode)
	if checks == nil {
		return nil, fmt.Errorf("%w: mode %q", ErrReview, mode)
	}

	seen := map[string]bool{}

	for k := range findings {
		if err := findings[k].check(mode, checks); err != nil {
			return nil, err
		}

		seen[findings[k].Check] = true
	}

	for _, o := range ok {
		if !slices.Contains(checks, o.Check) {
			return nil, fmt.Errorf("%w: %s has no check %q", ErrReview, mode, o.Check)
		}

		seen[o.Check] = true
	}

	return slices.DeleteFunc(slices.Clone(checks), func(c string) bool { return seen[c] || slices.Contains(waived, c) }), nil
}

func errMissing(missing []string) error {
	if len(missing) == 0 {
		return nil
	}

	return fmt.Errorf("%w: no finding or ok for %s", ErrReview, strings.Join(missing, ", "))
}

// settles says a finding that survives Normalize as a blocker.
func (f *Finding) settles() bool {
	return f.Severity == SeverityBlocker && f.Verified && f.Confidence >= MinConfidence
}

func (f *Finding) check(mode Mode, checks []string) error {
	switch {
	case !slices.Contains(checks, f.Check):
		return fmt.Errorf("%w: %s has no check %q", ErrReview, mode, f.Check)
	case !slices.Contains(severities(mode), f.Severity):
		return fmt.Errorf("%w: %s has no severity %q", ErrReview, mode, f.Severity)
	case f.Confidence < 0 || f.Confidence > maxConfidence:
		return fmt.Errorf("%w: confidence %d", ErrReview, f.Confidence)
	case strings.TrimSpace(f.Text) == "":
		return fmt.Errorf("%w: a %s finding has no text", ErrReview, f.Check)
	}

	return nil
}

func (f *Finding) sameSpot(g *Finding) bool {
	return f.Path != "" && f.Check == g.Check && f.Path == g.Path && f.Line == g.Line && f.Routed == g.Routed
}

// SameFinding says two findings are one point of the user's: severity, path and text match, the line may have moved.
func SameFinding(a, b *Finding) bool {
	return a.Severity == b.Severity && a.Path == b.Path && a.Text == b.Text
}

// merge folds g into f: the graver severity, the higher confidence, both texts.
func (f *Finding) merge(g *Finding) {
	if rank(g.Severity) < rank(f.Severity) {
		f.Severity = g.Severity
	}

	if g.Text != f.Text {
		f.Text += "; " + g.Text
	}

	f.Confidence = max(f.Confidence, g.Confidence)
	f.Verified = f.Verified || g.Verified
	f.Fix = cmp.Or(f.Fix, g.Fix)
	f.Shot = cmp.Or(f.Shot, g.Shot)
	f.Instruction = cmp.Or(f.Instruction, g.Instruction)
}

func rank(s Severity) int {
	return slices.Index([]Severity{SeverityBlocker, SeverityShould, SeverityQuestion, SeverityNit}, s)
}

// Only is the findings of the given severities.
func Only(findings []Finding, sevs ...Severity) []Finding {
	var out []Finding

	for i := range findings {
		if slices.Contains(sevs, findings[i].Severity) {
			out = append(out, findings[i])
		}
	}

	return out
}

// FixList is the list an answer puts its fix picks in.
func FixList(fs []Finding) string {
	return "Fix these findings:\n- " + strings.Join(Lines(fs), "\n- ")
}

// Lines is one line per finding: where, what, and the fix.
func Lines(fs []Finding) []string {
	out := make([]string, 0, len(fs))

	for i := range fs {
		f := &fs[i]
		at := f.Path

		if f.Line > 0 {
			at = fmt.Sprintf("%s:%d", f.Path, f.Line)
		}

		if at != "" {
			at += " — "
		}

		text := at + f.Text
		if f.Fix != "" {
			text += " (fix: " + f.Fix + ")"
		}

		out = append(out, text)
	}

	return out
}

// Blocking says any of the findings is a blocker.
func Blocking(findings []Finding) bool {
	return slices.ContainsFunc(findings, func(f Finding) bool { return f.Severity == SeverityBlocker })
}

// PlanOnly is the distinct paths of the blockers when all are plan-check blockers with a path, else nil.
func PlanOnly(findings []Finding) []string {
	var paths []string

	blockers := Only(findings, SeverityBlocker)
	for i := range blockers {
		f := &blockers[i]
		if f.Check != CheckPlan || f.Path == "" {
			return nil
		}

		if !slices.Contains(paths, f.Path) {
			paths = append(paths, f.Path)
		}
	}

	return paths
}

// SendsBack says any of the findings is a blocker or a should: an MR review requests changes for it.
func SendsBack(findings []Finding) bool {
	return slices.ContainsFunc(findings, func(f Finding) bool {
		return f.Severity == SeverityBlocker || f.Severity == SeverityShould
	})
}

// Verdict is need-work when a kept finding is a blocker, should or question, else approve.
func Verdict(kept []Finding) string {
	if len(Only(kept, SeverityBlocker, SeverityShould, SeverityQuestion)) > 0 {
		return VerdictNeedWork
	}

	return VerdictApprove
}

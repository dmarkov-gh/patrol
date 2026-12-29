package issueflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

// The rules a sweep measures the layout by, as issues.layout_rules names them.
const (
	LayoutTitle  = "title"
	LayoutTarget = "target"
	LayoutFade   = "fade"
	LayoutRow    = "row"
	// LayoutSeparator is two horizontal lines drawn as a double one.
	LayoutSeparator = "separator"
)

const (
	checkLayout = "layout"
	// measured is the confidence of a finding a script measured.
	measured = 100
)

// LayoutRules are the names issues.layout_rules takes.
func LayoutRules() []string {
	return []string{LayoutTitle, LayoutTarget, LayoutFade, LayoutRow, LayoutSeparator}
}

// layoutName is what docs/ui and the designer's brief call the rule.
func layoutName(rule string) string {
	switch rule {
	case LayoutTitle:
		return "title-wrap"
	case LayoutTarget:
		return "target-size/phone-targets"
	case LayoutFade:
		return "scroll-fade"
	case LayoutRow:
		return "control-out-of-row"
	case LayoutSeparator:
		return "one-separator"
	}

	return rule
}

// layoutScope is what previewlayout.js, previewlayoutboxes.js and previewlayoutlines.js measure for the rule.
func layoutScope(rule string) string {
	switch rule {
	case LayoutTitle:
		return "`h1` to `h4` and `.text-title` outside markdown"
	case LayoutTarget:
		return "the size of each control, 44x44 only on the `?state=tailnet` routes at 390; whether neighbours overlap is yours"
	case LayoutFade:
		return "only a missing fade on an edge that hides content, of each scroller outside markdown but `main`, `pre` and " +
			"`textarea`; the rest of the rule is yours"
	case LayoutRow:
		return "controls in `li`, `tr`, `[role=row]` and `[data-record-row]`"
	case LayoutSeparator:
		return "only two horizontal borders of different elements up to 2px apart, not both of framed boxes, outside " +
			"markdown; the rest of the rule is yours"
	}

	return ""
}

// LayoutBreach is an element of the change's page that breaks a layout rule at a window size where main's page does not.
type LayoutBreach struct {
	Rule    string `json:"rule"`
	Route   string `json:"route"`
	Size    string `json:"size"`
	Element string `json:"element"`
	What    string `json:"what"`
}

// LayoutReport is what a sweep measured of the layout, kept in LayoutFile.
type LayoutReport struct {
	Breaches []LayoutBreach `json:"breaches"`
	Failed   []string       `json:"failed"` // `ROUTE: why` of each route not measured
	Diff     time.Duration  `json:"diff"`   // how long each run of the sweep took
	Shift    time.Duration  `json:"shift"`
}

// LayoutFile is the layout report beside preview-diff.txt at diffReport.
func LayoutFile(diffReport string) string {
	return filepath.Join(filepath.Dir(diffReport), "preview-layout.json")
}

// ReadLayout is the layout report beside diffReport, nil when none was written.
func ReadLayout(diffReport string) (*LayoutReport, error) {
	raw, err := os.ReadFile(LayoutFile(diffReport))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // a sweep without a layout report has no breaches
	}

	if err != nil {
		return nil, fmt.Errorf("layout report: %w", err)
	}

	var rep LayoutReport
	if err = json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("layout report: %w", err)
	}

	return &rep, nil
}

// WriteLayout writes the layout report beside diffReport.
func WriteLayout(diffReport string, rep *LayoutReport) error {
	raw, err := json.Marshal(rep)
	if err == nil {
		err = os.WriteFile(LayoutFile(diffReport), raw, 0o600)
	}

	if err != nil {
		return fmt.Errorf("layout report: %w", err)
	}

	return nil
}

// split parts the breaches into those of the enforced rules and the rest.
func (l *LayoutReport) split(enforced []string) (held, shadow []LayoutBreach) {
	for _, b := range l.Breaches {
		if slices.Contains(enforced, b.Rule) {
			held = append(held, b)
		} else {
			shadow = append(shadow, b)
		}
	}

	return held, shadow
}

// layoutGroup is one breach of an element and every place it was found at, `ROUTE SIZE`.
type layoutGroup struct {
	LayoutBreach

	places []string
}

// groupBreaches joins the breaches of one element by one rule over routes and sizes, in first-seen order.
func groupBreaches(list []LayoutBreach) []layoutGroup {
	var out []layoutGroup

	for _, b := range list {
		place := b.Route + " " + b.Size

		k := slices.IndexFunc(out, func(g layoutGroup) bool { return g.Rule == b.Rule && g.Element == b.Element })
		if k < 0 {
			out = append(out, layoutGroup{LayoutBreach: b, places: []string{place}})
		} else if !slices.Contains(out[k].places, place) {
			out[k].places = append(out[k].places, place)
		}
	}

	return out
}

// text is the breach as `NAME · route · what looks wrong`.
func (g *layoutGroup) text() string {
	return fmt.Sprintf("%s · %s · %#q %s; at %s", layoutName(g.Rule), g.Route, g.Element, g.What, strings.Join(g.places, ", "))
}

// noteLayout notes on the issue, once its design step runs, the sweep's breaches of the rules not enforced, the routes it
// did not measure and how long its runs took.
func (r *Runner) noteLayout(ctx context.Context, id int64, sw *Sweep) {
	rep := r.layoutOf(id, sw)
	if rep == nil {
		return
	}

	round, ok := r.designRound(ctx, id)
	if !ok {
		return
	}

	var b strings.Builder

	_, shadow := rep.split(r.layoutRules)

	fmt.Fprintf(&b, "Design round %d, layout rules on trial: ", round)

	if len(shadow) == 0 {
		b.WriteString("no new breach.")
	} else {
		fmt.Fprintf(&b, "%d new breaches.", len(shadow))
	}

	fmt.Fprintf(&b, " preview diff %s, preview shift %s.\n", rep.Diff.Round(time.Second), rep.Shift.Round(time.Second))

	groups := groupBreaches(shadow)
	for k := range groups {
		b.WriteString("- " + groups[k].text() + "\n")
	}

	for _, f := range rep.Failed {
		b.WriteString("- not measured: " + f + "\n")
	}

	r.noteKind(ctx, id, tracker.CmtLayout, nil, b.String())
}

// layoutOf is the layout report of the issue's sweep, nil without one; an unreadable one is logged.
func (r *Runner) layoutOf(id int64, sw *Sweep) *LayoutReport {
	if sw == nil || sw.File == "" {
		return nil
	}

	rep, err := ReadLayout(sw.File)
	if err != nil {
		r.sayf("#%d: %v", id, err)
	}

	return rep
}

// layoutPrompt names the enforced rules to the designer; "" when none is or the sweep measured nothing.
func layoutPrompt(rep *LayoutReport, enforced []string) string {
	if rep == nil || len(enforced) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString("Layout rules that are patrol's on the built-in routes of the fixture page, for the page as it loads and what " +
		"each line names; patrol adds their findings to yours:\n")

	for _, rule := range enforced {
		b.WriteString("- `" + layoutName(rule) + "`: " + layoutScope(rule) + "\n")
	}

	b.WriteString("Yours to check for them: every state a click opens and every element no line names.\n")

	if len(rep.Failed) > 0 {
		b.WriteString("Not measured, so yours to check for them too:\n- " + strings.Join(rep.Failed, "\n- ") + "\n")
	}

	return b.String()
}

// sweptFile is the preview-diff.txt of the sweep stored for the tree a step ended on, "" for none; an empty tree takes any.
func (r *Runner) sweptFile(ctx context.Context, id int64, tree string) (string, error) {
	kept, ok, err := r.t.StoredSweep(ctx, id)
	if err != nil || !ok || tree != "" && kept.Tree != tree {
		return "", err
	}

	return kept.File, nil
}

// enforcedFindings are the findings of the enforced rules' breaches in the sweep stored for the tree the step ended on.
func (r *Runner) enforcedFindings(ctx context.Context, id int64, tree string) ([]contract.Finding, error) {
	if len(r.layoutRules) == 0 {
		return nil, nil
	}

	file, err := r.sweptFile(ctx, id, tree)
	if err != nil || file == "" {
		return nil, err
	}

	rep, err := ReadLayout(file)
	if err != nil || rep == nil {
		return nil, err
	}

	held, _ := rep.split(r.layoutRules)
	groups := groupBreaches(held)
	out := make([]contract.Finding, len(groups))

	for k := range groups {
		out[k] = contract.Finding{Check: checkLayout, Severity: contract.SeverityShould, Text: groups[k].text(),
			Confidence: measured, Verified: true}
	}

	return out, nil
}

// addLayout adds the enforced rules' findings to a design step's normalized end.
func (r *Runner) addLayout(ctx context.Context, st *tracker.Step, end *tracker.End, tree string) error {
	found, err := r.enforcedFindings(ctx, st.Item, tree)
	if err != nil || len(found) == 0 {
		return err
	}

	end.Output.Findings = append(end.Output.Findings, found...)
	end.Result = tracker.ResFindings

	return nil
}

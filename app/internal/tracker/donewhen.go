package tracker

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/lang"
)

// The ways a DoneLine is checked.
const (
	ByTest = "test"
	ByPage = "page"
	ByCode = "code"
)

// The page layouts a DoneLine names.
const (
	LayoutLookout = "Lookout"
	LayoutBridge  = "Bridge"
)

const fixturesDir = "ui/src/fixtures/"

var fixtureState = regexp.MustCompile(`^[a-z0-9-]*$`)

// DoneLine is one done_when line of a groom and how it is checked; a stored string is a line with Text alone.
type DoneLine struct {
	Text   string `json:"text"`
	By     string `json:"by,omitempty"`
	Test   string `json:"test,omitempty"`
	Route  string `json:"route,omitempty"` // of a page line, from `#/`
	State  string `json:"state,omitempty"` // the fixture page's `?state=`
	Layout string `json:"layout,omitempty"`
	Steps  string `json:"steps,omitempty"` // the keys or clicks
	See    string `json:"see,omitempty"`
	New    bool   `json:"new,omitempty"` // the view exists only with the change
}

func (l *DoneLine) UnmarshalJSON(data []byte) error {
	var text string
	if json.Unmarshal(data, &text) == nil {
		*l = DoneLine{Text: text}

		return nil
	}

	type plain DoneLine

	if err := json.Unmarshal(data, (*plain)(l)); err != nil {
		return fmt.Errorf("done_when line: %w", err)
	}

	return nil
}

// Address is what follows the page's own address: the fixture state and the route.
func (l *DoneLine) Address() string {
	if l.State == "" {
		return l.Route
	}

	return "?state=" + l.State + l.Route
}

// Way is how the line is checked, "" when it does not say.
func (l *DoneLine) Way() string {
	switch l.By {
	case ByTest:
		return "test `" + l.Test + "`"
	case ByCode:
		return "code"
	case ByPage:
		way := []string{"page `" + l.Address() + "`"}
		if l.New {
			way = append(way, "new view")
		}

		return strings.Join(append(way, l.Walk()...), "; ")
	}

	return ""
}

// Walk is a page line's layout, steps and what must be seen, those it has.
func (l *DoneLine) Walk() []string {
	var out []string

	if l.Layout != "" {
		out = append(out, l.Layout)
	}

	if l.Steps != "" {
		out = append(out, "do: "+l.Steps)
	}

	if l.See != "" {
		out = append(out, "see: "+l.See)
	}

	return out
}

// String is the text, then its way of checking in brackets.
func (l *DoneLine) String() string {
	way := l.Way()
	if way == "" {
		return l.Text
	}

	return l.Text + " [" + way + "]"
}

// DoneTexts are the lines' texts.
func DoneTexts(lines []DoneLine) []string {
	if len(lines) == 0 {
		return nil
	}

	out := make([]string, len(lines))
	for k := range lines {
		out[k] = lines[k].Text
	}

	return out
}

// DoneStrings are the lines with their ways of checking.
func DoneStrings(lines []DoneLine) []string {
	out := make([]string, len(lines))
	for k := range lines {
		out[k] = lines[k].String()
	}

	return out
}

// lint checks the texts of the line a user reads.
func (l *DoneLine) lint() error {
	for _, s := range []string{l.Text, l.Steps, l.See} {
		if err := lang.CheckText(s); err != nil {
			return invalid("groom done_when: %v", err)
		}
	}

	return nil
}

// check says the line names a full way of checking.
func (l *DoneLine) check() error {
	if l.New && l.By != ByPage {
		return invalid("done_when %q: new is only for a line by page", l.Text)
	}

	switch l.By {
	case ByCode:
		return nil
	case ByTest:
		if strings.TrimSpace(l.Test) == "" {
			return invalid("done_when %q: by test names no test", l.Text)
		}

		return nil
	case ByPage:
		return l.checkPage()
	}

	return invalid("done_when %q: by %q is none of test, page, code", l.Text, l.By)
}

func (l *DoneLine) checkPage() error {
	switch {
	case !strings.HasPrefix(l.Route, "#/") || strings.ContainsAny(l.Route, " ()`") || contract.BreaksLine(l.Route):
		return invalid("done_when %q: route %q must begin with `#/` (`#/patrol/runtime`) and hold no space, parenthesis or backtick",
			l.Text, l.Route)
	case !fixtureState.MatchString(l.State):
		return invalid("done_when %q: state %q holds more than a-z, 0-9 and -", l.Text, l.State)
	case !slices.Contains([]string{"", LayoutLookout, LayoutBridge}, l.Layout):
		return invalid("done_when %q: layout %q is neither %s nor %s", l.Text, l.Layout, LayoutLookout, LayoutBridge)
	case strings.TrimSpace(l.See) == "":
		return invalid("done_when %q: by page does not say what is seen", l.Text)
	}

	return nil
}

// ChangesPage says a fix of the groom may show on the page, its fixtures aside.
func (g *Groom) ChangesPage() bool {
	return !g.MockupOnly && slices.ContainsFunc(g.Fix, func(f Fix) bool {
		p, err := cleanPath(f.Path)

		return err == nil && DesignPath(p) && !strings.HasPrefix(p, fixturesDir)
	})
}

// HasPageLine says a done_when line is checked on the page.
func (g *Groom) HasPageLine() bool {
	return slices.ContainsFunc(g.DoneWhen, func(l DoneLine) bool { return l.By == ByPage })
}

// pageLines are the done_when numbers of the page lines.
func (g *Groom) pageLines() []string {
	var out []string

	for k := range g.DoneWhen {
		if g.DoneWhen[k].By == ByPage {
			out = append(out, strconv.Itoa(k+1))
		}
	}

	return out
}

// CheckAnswered refuses a lead's groom with a done_when line that does not say how it is checked, two lines of one
// text, or a change of the page without a page line. A stored groom need not pass it.
func (g *Groom) CheckAnswered() error {
	seen := map[string]bool{}

	for k := range g.DoneWhen {
		l := &g.DoneWhen[k]
		if err := l.check(); err != nil {
			return err
		}

		if text := strings.TrimSpace(l.Text); text == "" || seen[text] {
			return invalid("done_when line %d is empty or repeats another", k+1)
		}

		seen[strings.TrimSpace(l.Text)] = true
	}

	if g.ChangesPage() && !g.HasPageLine() {
		return invalid("fix changes the page and no done_when line is by page")
	}

	return nil
}

// CheckPages returns the checks of page lines with their Line set, dropping the rest, and refuses a page line that lacks
// a result, is answered twice or does not say what was seen.
func (g *Groom) CheckPages(checks []contract.PageCheck) ([]contract.PageCheck, error) {
	seen := map[int]bool{}

	var kept []contract.PageCheck

	for _, c := range checks {
		switch {
		case c.N < 1 || c.N > len(g.DoneWhen) || g.DoneWhen[c.N-1].By != ByPage:
			continue
		case seen[c.N]:
			return nil, invalid("page_checks: line %d is answered twice", c.N)
		case strings.TrimSpace(c.Saw) == "":
			return nil, invalid("page_checks: line %d does not say what was seen", c.N)
		}

		seen[c.N], c.Line = true, g.DoneWhen[c.N-1].Text
		kept = append(kept, c)
	}

	for k := range g.DoneWhen {
		if g.DoneWhen[k].By == ByPage && !seen[k+1] {
			return nil, invalid("page_checks: no result for done_when line %d: %s", k+1, g.DoneWhen[k].Text)
		}
	}

	return kept, nil
}

// PageResult is the result of the page line with the text, nil for none.
func PageResult(checks []contract.PageCheck, text string) *contract.PageCheck {
	for k := range checks {
		if checks[k].Line == text {
			return &checks[k]
		}
	}

	return nil
}

func numbered(lines []string) []string {
	out := make([]string, len(lines))
	for k, l := range lines {
		out[k] = fmt.Sprintf("%d. %s", k+1, l)
	}

	return out
}

func pageCheckLines(checks []contract.PageCheck) []string {
	out := make([]string, len(checks))

	for k := range checks {
		out[k] = fmt.Sprintf("%s: %s — %s", PageVerdict(&checks[k]), checks[k].Line, checks[k].Saw)
	}

	return out
}

// PageVerdict says whether the line passed, in words.
func PageVerdict(c *contract.PageCheck) string {
	if c.Passed {
		return ResPassed
	}

	return "not " + ResPassed
}

// briefPageChecks lists the coder's page results for the reviewer and designer, for the coder those that did not pass in
// the design round it has yet to answer.
func briefPageChecks(_ context.Context, b *brief) error {
	if b.role != RoleCoder {
		if st := lastDoneCode(b.steps); st != nil {
			b.list("page lines the coder walked (the coder's own answer)", pageCheckLines(st.Output.PageChecks))
		}

		return nil
	}

	for _, c := range openRounds(b.steps) {
		if c.Step == StepDesign {
			failed := slices.DeleteFunc(slices.Clone(c.Output.PageChecks), func(p contract.PageCheck) bool { return p.Passed })
			b.roundList(c, "page lines to fix, they did not pass", pageCheckLines(failed))
		}
	}

	return nil
}

package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"patrol/internal/cmux"
	"patrol/internal/issueflow"
	"patrol/internal/preview"
)

const (
	// phoneSize is the window size at which a paired phone's routes are held to phoneTarget.
	phoneSize   = "390x844"
	phoneTarget = 44
	mouseTarget = 24
	// targetSlack absorbs fractional boxes, rowSlack a control whose hit area bleeds over its row's edge.
	targetSlack = 0.5
	rowSlack    = 4
	// layoutSides are the pages a route is measured on: main's and the change's.
	layoutSides = 2
)

// layoutMeasure is what previewlayout.js, previewlayoutboxes.js and previewlayoutlines.js measured of one element at one
// window size: Rule says which of the other fields it has.
type layoutMeasure struct {
	Rule string `json:"rule"`
	Size string `json:"size"`
	Key  string `json:"key"` // nearest id, tag and name, the same on both pages

	Lines int     `json:"lines"` // title: lines drawn
	Clamp int     `json:"clamp"` // title: its line-clamp, 0 for none
	Over  float64 `json:"over"`  // title: px cut off; row: px a control reaches out of its row

	W     float64 `json:"w"` // target: the hit box
	H     float64 `json:"h"`
	Still bool    `json:"still"` // target: keeps its size on a phone

	Edges []string `json:"edges"` // fade: sides that hide content without a fade

	With string  `json:"with"` // separator: the element whose line is above
	Gap  float64 `json:"gap"`  // separator: px between the two lines
	Text string  `json:"text"` // separator: the element's text or classes, shown and not compared
}

// element names the measured element in a breach.
func (m *layoutMeasure) element() string {
	if text := strings.Join(strings.Fields(m.Text), " "); text != "" {
		return m.Key + " " + strconv.Quote(text)
	}

	return m.Key
}

// layoutRead is one page's measurements; Failed says why they are not whole.
type layoutRead struct {
	List   []layoutMeasure `json:"list"`
	Failed string          `json:"failed"`
}

// layoutFault is one breach of a measure; kind tells apart the breaches one element can have of a rule.
type layoutFault struct{ kind, what string }

// pairedRoute says the route shows the page of a paired phone.
func pairedRoute(route string) bool { return strings.Contains(route, "state=tailnet") }

// faults judges the measure by its rule.
func (m *layoutMeasure) faults(route string) []layoutFault {
	paired := pairedRoute(route)

	switch m.Rule {
	case issueflow.LayoutTitle:
		return m.titleFaults(paired)
	case issueflow.LayoutTarget:
		least := float64(mouseTarget)
		if paired && m.Size == phoneSize && !m.Still {
			least = phoneTarget
		}

		if min(m.W, m.H) < least-targetSlack {
			return []layoutFault{{"small", fmt.Sprintf("has a hit box of %.0fx%.0f, under %.0fx%.0f", m.W, m.H, least, least)}}
		}
	case issueflow.LayoutFade:
		out := make([]layoutFault, len(m.Edges))
		for i, side := range m.Edges {
			out[i] = layoutFault{side, "hides content past its " + side + " edge without a fade"}
		}

		return out
	case issueflow.LayoutRow:
		if m.Over > rowSlack {
			return []layoutFault{{"out", fmt.Sprintf("reaches %.0fpx out of its row", m.Over)}}
		}
	case issueflow.LayoutSeparator:
		return []layoutFault{{"double", fmt.Sprintf("has its line %.0fpx from the line of %#q", max(0, m.Gap), m.With)}}
	}

	return nil
}

// titleFaults judges a title: a one-line one neither wraps nor is cut; on a paired phone any title may wrap and none is cut.
func (m *layoutMeasure) titleFaults(paired bool) []layoutFault {
	oneLine := m.Clamp <= 1

	switch {
	case m.Over > 1 && (oneLine || paired):
		return []layoutFault{{"cut", fmt.Sprintf("is cut by %.0fpx", m.Over)}}
	case oneLine && !paired && m.Lines > 1:
		return []layoutFault{{"wrap", fmt.Sprintf("wraps to %d lines", m.Lines)}}
	}

	return nil
}

// newBreaches are the breaches of after that before lacks at the same size, rule and element: elements that share a key
// are counted, and only those past before's count are new.
func newBreaches(route string, before, after []layoutMeasure) []issueflow.LayoutBreach {
	key := func(m *layoutMeasure, f layoutFault) string {
		return m.Size + "\x00" + m.Rule + "\x00" + f.kind + "\x00" + m.Key
	}
	had := map[string]int{}

	for i := range before {
		for _, f := range before[i].faults(route) {
			had[key(&before[i], f)]++
		}
	}

	var out []issueflow.LayoutBreach

	for i := range after {
		m := &after[i]

		for _, f := range m.faults(route) {
			k := key(m, f)
			if had[k] > 0 {
				had[k]--

				continue
			}

			out = append(out, issueflow.LayoutBreach{Rule: m.Rule, Route: route, Size: m.Size, Element: m.element(), What: f.what})
		}
	}

	return out
}

// routeLayout is the layout report of one route from its trees, or why it was not measured.
func routeLayout(route string, trees *pageTrees, err error) issueflow.LayoutReport {
	failed := func(why string) issueflow.LayoutReport {
		return issueflow.LayoutReport{Failed: []string{route + ": " + why}}
	}

	switch {
	case err != nil:
		return failed("the route was not compared")
	case trees.installErr != nil:
		return failed(trees.installErr.Error())
	case len(trees.Layout) != layoutSides || trees.Layout[0] == nil || trees.Layout[1] == nil:
		return failed("the page scripts returned no measurements")
	}

	for i, page := range []string{"main's page", "the change's page"} {
		if why := trees.Layout[i].Failed; why != "" {
			return failed(page + ": " + why)
		}
	}

	return issueflow.LayoutReport{Breaches: newBreaches(route, trees.Layout[0].List, trees.Layout[1].List)}
}

// layoutSessions installs the layout scripts once per REPL session, whose globals outlive an eval.
type layoutSessions struct{ installed sync.Map }

func (l *layoutSessions) install(ctx context.Context, repl string) error {
	if _, ok := l.installed.Load(repl); ok {
		return nil
	}

	for _, script := range []string{preview.LayoutBoxesScript, preview.LayoutLinesScript, preview.LayoutScript} {
		if _, err := cmux.ReplEval(ctx, &cmux.Repl{Session: repl, Code: scriptCode(script, nil), Timeout: closeTimeout,
			MaxOutput: diffMaxOutput}); err != nil {
			return fmt.Errorf("install the layout scripts: %w", err)
		}
	}

	l.installed.Store(repl, true)

	return nil
}

// forget has the next route of the session install the scripts again.
func (l *layoutSessions) forget(repl string) { l.installed.Delete(repl) }

// dropLayoutFile removes the layout report an earlier run left beside report.
func dropLayoutFile(report string) { _ = os.Remove(issueflow.LayoutFile(report)) }

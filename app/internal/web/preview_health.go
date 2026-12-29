//go:build preview

//nolint:goconst,mnd // canned fixture data
package web

import (
	"context"
	"fmt"
	"slices"
	"time"

	"patrol/internal/tracker"
)

const previewBugs = "bugs"

func previewFigures(rounds string, off bool) []HealthFigure {
	return []HealthFigure{
		{Name: "rounds", Label: "rounds per item", Value: rounds, Usual: "2.6", Off: off},
		{Name: "failed-checks", Label: "failed checks", Value: "14%", Usual: "15%"},
		{Name: "take-to-close", Label: "take to close", Value: "5.3h", Usual: "4.8h"},
		{Name: "queue-growth", Label: "queue growth", Value: "+12", Usual: "+9"},
	}
}

// previewForemanFigures has one figure with too little data among full ones.
func previewForemanFigures() []HealthFigure {
	figures := previewFigures("2.4", false)
	figures[2].Value, figures[2].Usual = "", ""

	return figures
}

// previewIssueFigures are the steward's: better and worse in both directions, one with no usual level yet and one with
// no sample in the week.
func previewIssueFigures() []HealthFigure {
	const ui, noUI = "UI", "no UI"

	return []HealthFigure{
		{Name: "own-time-ui", Label: "own time", Group: ui, Value: "22.1m", Usual: "25.8m", Better: true},
		{Name: "code-rounds-ui", Label: "code rounds", Group: ui, Value: "2.63", Usual: "2.20"},
		{Name: "first-review-ui", Label: "first review", Group: ui, Value: "31%", Usual: "49%", More: true, Off: true},
		{Name: "questions-ui", Label: "your answers", Group: ui, Value: "0.84", Usual: "0.90"},
		{Name: "reworks-ui", Label: "your Rework", Group: ui, Value: "0.31", Usual: "0.33"},
		{Name: "first-design-ui", Label: "first design", Group: ui, Value: "57%", Usual: "44%", More: true, Better: true},
		{Name: "tokens-s-ui", Label: "tokens", Group: ui, Size: "S", Value: "410k", Usual: "520k", Better: true},
		{Name: "tokens-m-ui", Label: "tokens", Group: ui, Size: "M", Value: "1.2M", Usual: "1.1M"},
		{Name: "tokens-l-ui", Label: "tokens", Group: ui, Size: "L", Value: "4.8M"},
		{Name: "own-time-no-ui", Label: "own time", Group: noUI, Value: "9.4m", Usual: "9.0m"},
		{Name: "code-rounds-no-ui", Label: "code rounds", Group: noUI, Value: "1.57", Usual: "1.52"},
		{Name: "first-review-no-ui", Label: "first review", Group: noUI, Value: "62%", Usual: "60%", More: true},
		{Name: "questions-no-ui", Label: "your answers", Group: noUI, Value: "1.40", Usual: "0.62", Off: true},
		{Name: "reworks-no-ui", Label: "your Rework", Group: noUI, Value: "0.10", Usual: "0.21", Better: true},
		{Name: "tokens-s-no-ui", Label: "tokens", Group: noUI, Size: "S", Value: "230k", Usual: "240k"},
		{Name: "tokens-m-no-ui", Label: "tokens", Group: noUI, Size: "M", Value: "640k", Usual: "610k"},
		{Name: "tokens-l-no-ui", Label: "tokens", Group: noUI, Size: "L"},
	}
}

// previewExpected has each verdict and wait: more settled ones of deleted issues than a list shows at first, one past its
// due with no verdict yet, one whose due moved, one that has not landed.
func previewExpected(now int64) []tracker.Expected {
	const day = 86400

	expect := func(figure, label, from, to string) tracker.Expect {
		return tracker.Expect{Figure: figure, Label: label, From: from, To: to, Days: 7}
	}

	settled := []tracker.Expected{
		{Expect: expect("own-time-ui", "own time · with UI", "25.8m", "18.0m"), Item: 94, Title: "Stale token after restart",
			Landed: now - 10*day, Due: now - 2*day, Verdict: tracker.GainWorse, Value: "31.4m", N: 14, Settled: now - 2*day},
		{Expect: expect("tokens-m-no-ui", "tokens size M · no UI", "640k", "500k"), Item: 72,
			Title:  "Cut the brief of a repeated round to what changed since the last answer of the same step and leave out the plan",
			Landed: now - 13*day, Due: now - 5*day, Verdict: tracker.GainMissed, Value: "610k", N: 21, Settled: now - 5*day, Gone: true},
		{Expect: expect("failed-checks", "failed checks", "15%", "8%"), Item: previewPullLanded, Title: "Pull request #4 by monalisa",
			Landed: now - 14*day, Due: now - 6*day, Verdict: tracker.GainMet, Value: "7%", N: 90, Settled: now - 6*day},
		{Expect: expect("first-design-ui", "first design · with UI", "44%", "70%"), Item: 71, Title: "Draw both themes before the first design",
			Landed: now - 23*day, Due: now - 8*day, Extended: true,
			Verdict: tracker.GainScant, Value: "50%", N: 4, Settled: now - 8*day, Gone: true},
	}

	for k := range int64(12) {
		at := now - (9+k)*day
		settled = append(settled, tracker.Expected{Expect: expect("own-time-ui", "own time · with UI", "30.2m", "26.0m"), Item: 60 - k,
			Title: fmt.Sprintf("Start a step sooner (case %d)", k+1), Landed: at - 8*day, Due: at,
			Verdict: tracker.GainMet, Value: "25.8m", N: 12, Settled: at, Gone: true})
	}

	return append(settled, []tracker.Expected{
		{Expect: expect("reworks-ui", "your Rework · with UI", "0.33", "0.20"), Item: previewBulkStart + previewBulkOpen,
			Title:  "The Board cuts the title of a queued issue and hides its author behind the kind badge (case 101)",
			Landed: now - 8*day, Due: now - 1800},
		{Expect: expect("own-time-ui", "own time · with UI", "25.8m", "20.0m"), Item: 84, Title: "A paired phone keeps the old token",
			Landed: now - 2*day, Due: now + 5*day},
		{Expect: expect("code-rounds-no-ui", "code rounds · no UI", "1.57", "1.20"), Item: 106,
			Title: "Stale token after restart on a second tab", Landed: now - 6*day, Due: now + 9*day, Extended: true, N: 6},
		{Expect: expect("rounds", "rounds per item", "4.2", "3.0"), Item: 97, Title: "Worktree holder keeps a dropped issue's edits"},
	}...)
}

func previewExpectedByItem(now int64) map[int64]*tracker.Expected {
	list := previewExpected(now)
	out := make(map[int64]*tracker.Expected, len(list))

	for k := range list {
		out[list[k].Item] = &list[k]
	}

	return out
}

func previewStewardHealth(now int64) *BoardHealth {
	finding := func(rule, subject string, age int64, format string) HealthFinding {
		return HealthFinding{Rule: rule, Subject: subject, Since: now - age, Text: fmt.Sprintf(format, previewClock(now-age))}
	}

	return &BoardHealth{
		Figures: append(append(previewFigures("4.2", true), previewIssueFigures()...),
			HealthFigure{Name: previewBugs, Label: "bugs brought", Value: "3 of 14", Usual: "8% of landed"}),
		Expected: previewExpected(now),
		Findings: []HealthFinding{
			finding("figures", "rounds", 2*86400, "the count of step rounds of an item is 4.2 since %s"),
			finding("figures", "first-review-ui", 86400, "the share of first reviews of issues with UI is 31%% since %s"),
			finding("same-input", "#104 checks", 8*3600,
				"#104: rounds 2 and 3 of the checks step ran on the same tree and brief, the first at %s"),
			finding("needs-you-again", "#105 land", 5*3600, "#105 needed you 2 times since %s: the lane has edits that no step made"),
			finding("retried-twice", "#97 checks", 3600, "#97: the checks step was retried 2 times since %s"),
			finding("nothing-runs", "board", 2100, "the intake is on and no step runs since %s, but there is work:\n"+
				"  #95 Workers can rename _work/.git: patrol stored no reason\n"+
				"  #111 Badge counts the folded rows too: problem: the take failed\n"+
				"  #96 Steward hero shows the running duty: main is red: its fix #104 is open"),
		},
	}
}

// previewBugWeeks read `N of M`, their items the causes with their counts.
func previewBugWeeks(items []HealthItem) []HealthWeek {
	items[0].Value, items[1].Value = "2", "1"
	weeks := []HealthWeek{{N: 14, Items: items[:2]}, {N: 14}, {}, {N: 17}, {N: 12, Gone: 12}, {N: 11, Gone: 11}}
	brought := []int{3, 1, 0, 0, 1, 1}

	for n := range weeks {
		if weeks[n].N > 0 {
			weeks[n].Value = fmt.Sprintf("%d of %d", brought[n], weeks[n].N)
		}
	}

	return weeks
}

// HealthFigure is six weeks of a fixture figure: the last one long, the third with no sample, the oldest of deleted
// issues; a figure with neither a value nor a usual level has no week.
func (d *previewDesk) HealthFigure(_ context.Context, agent, name string) (*HealthFigureDetail, error) {
	i := slices.IndexFunc(d.areas, func(c AreaCard) bool { return c.Area.Agent == agent && c.Health != nil })
	if i < 0 {
		return nil, ErrNoArea
	}

	figures := d.areas[i].Health.Figures

	k := slices.IndexFunc(figures, func(f HealthFigure) bool { return f.Name == name })
	if k < 0 {
		return nil, fmt.Errorf("%w: figure %s of %s", errNoFixture, name, agent)
	}

	f := figures[k]
	if f.Value == "" && f.Usual == "" {
		return &HealthFigureDetail{Figure: f, Weeks: []HealthWeek{}}, nil
	}

	items := []HealthItem{
		{ID: 94, Title: "Landed rows keep their spinner"},
		{ID: 93, Title: "The wait line says who holds the lane"},
		{ID: 92, Title: "Lane keeps a dead preview"},
		{ID: 91, Title: "Old groups show an empty head"},
		{ID: 90, Title: "Crew tiles cut long titles at wide and leave the last word of the second line out of sight"},
		{ID: 89, Title: "The groom names its files twice"},
		{ID: 88, Title: "The board keeps its place after a reload"},
		{ID: 87, Title: "A stopped check frees its slot"},
	}

	for n := range items {
		items[n].Value = f.Value
	}

	weeks := []HealthWeek{
		{Value: f.Value, N: 8, Items: items}, {Value: f.Usual, N: 14, Items: items[:3], Gone: 11}, {},
		{Value: f.Usual, N: 17, Gone: 17}, {Value: f.Usual, N: 12, Gone: 12}, {Value: f.Usual, N: 11, Gone: 11},
	}
	if name == previewBugs {
		weeks = previewBugWeeks(items)
	}

	const day = 24 * 60 * 60

	end := (time.Now().Unix()/day + 1) * day
	out := &HealthFigureDetail{Figure: f, Expected: slices.DeleteFunc(slices.Clone(d.areas[i].Health.Expected),
		func(e tracker.Expected) bool { return e.Figure != name })}

	for n, w := range weeks {
		w.To = end - int64(7*n*day)
		w.From = w.To - 7*day

		if w.Value == "" {
			w.N, w.Items, w.Gone = 0, nil, 0
		}

		out.Weeks = append(out.Weeks, w)
	}

	return out, nil
}

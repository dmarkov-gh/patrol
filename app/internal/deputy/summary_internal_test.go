package deputy

import (
	"slices"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/tracker"
)

const hour = 3600

// night is a window of ten hours with issue #7 open all through and a step up to the end.
func night(change func(d *tracker.SummaryData)) *tracker.SummaryData {
	d := &tracker.SummaryData{Since: 0, Until: 10 * hour, Open: []tracker.SummaryOpen{{Item: 7}},
		Steps: []tracker.OverlapStep{{Item: 7, Kind: tracker.KindIssue, Ended: 10 * hour}}}
	change(d)

	return d
}

func TestSummaryFacts(t *testing.T) {
	t.Parallel()

	stoodFrom := func(from int64) []tracker.OverlapStep {
		return []tracker.OverlapStep{{Item: 7, Kind: tracker.KindIssue, Ended: from},
			{Item: 8, Kind: tracker.KindPart, Started: from, Ended: 10 * hour}}
	}

	for name, c := range map[string]struct {
		change  func(d *tracker.SummaryData)
		section string
		items   []int64
		has     []string
		quiet   bool
	}{
		"nothing": {change: func(*tracker.SummaryData) {}},
		"failed checks of one issue": {func(d *tracker.SummaryData) {
			d.Failed = []tracker.SummaryEvent{{Item: 7, At: 1, Title: "Lane", Text: "failed: make lint"},
				{Item: 7, At: 5, Title: "Lane", Text: "failed: make check-ui\nmore", Passed: true}}
		}, SectionMistakes, []int64{7}, []string{"Lane", "2 times", "make check-ui", "passed"}, false},
		"rework after the deputy's Land": {func(d *tracker.SummaryData) {
			d.Rework = []tracker.SummaryEvent{{Item: 7, At: 1, Title: "Lane", Text: "review findings"}}
		}, SectionMistakes, []int64{7}, []string{"Lane", "once", "review findings"}, false},
		"a stall": {func(d *tracker.SummaryData) {
			d.Stalls = []tracker.DeputyToldRow{{Item: 7, Pick: "code", Outcome: tracker.ToldDid, Why: "no step for 24 min"}}
		}, SectionMistakes, []int64{7}, []string{"code", "no step for 24 min"}, false},
		"a land": {func(d *tracker.SummaryData) {
			d.Landed = []tracker.SummaryEvent{{Item: 7, Text: "The lane says who holds it", Title: "Lane", Reload: true}}
		}, SectionLanded, []int64{7}, []string{"The lane says who holds it"}, false},
		"a decision": {func(d *tracker.SummaryData) {
			d.Decided = []tracker.DeputyDialogue{{Item: 7, Ask: 3, Title: "Lane", Label: "land it", Grounds: "on guard's verdict"}}
		}, SectionDecided, []int64{7}, []string{"Lane", "land it"}, false},
		"an open ask": {func(d *tracker.SummaryData) {
			d.Asks = []tracker.SummaryAsk{{Ask: 3, Item: 7, At: 5, Title: "Lane", Question: "Which one?", Why: "guard is unsure"}}
		}, SectionWaiting, []int64{7}, []string{"Lane", "Which one?", "guard is unsure"}, false},
		"an answered ask": {change: func(d *tracker.SummaryData) {
			d.Asks = []tracker.SummaryAsk{{Ask: 3, Item: 7, At: 5, Answered: 6}}
		}},
		"a short gap": {change: func(d *tracker.SummaryData) { d.Steps = stoodFrom(10*hour - 29*60) }},
		"a gap with no reason": {func(d *tracker.SummaryData) { d.Steps = stoodFrom(8*hour + 600) },
			SectionStops, []int64{7}, []string{"1h 50m", "patrol stored no reason"}, false},
		"a gap on an ask": {func(d *tracker.SummaryData) {
			d.Steps = stoodFrom(8 * hour)
			d.Asks = []tracker.SummaryAsk{{Ask: 3, Item: 9, At: 8*hour + 5, Answered: 10*hour - 1}}
		}, SectionStops, []int64{9}, []string{"2h", "#9"}, false},
		"a gap the steward explains": {func(d *tracker.SummaryData) {
			d.Steps = stoodFrom(8 * hour)
			d.Findings = []tracker.SummaryFinding{{Item: 5, Text: "#5 waits for a slot", Since: 9 * hour}}
		}, SectionStops, []int64{5}, []string{"#5 waits for a slot"}, false},
		"a gap inside an off intake": {func(d *tracker.SummaryData) {
			d.Steps = stoodFrom(hour)
			d.Off = []tracker.SummaryOff{{From: hour / 2, To: 10 * hour, By: "user"}}
		}, SectionStops, []int64{7}, []string{"9h", "intake was off", "by user"}, true},
		"a gap partly in an off intake": {func(d *tracker.SummaryData) {
			d.Steps = stoodFrom(4 * hour)
			d.Off = []tracker.SummaryOff{{From: 0, To: hour}, {From: 3 * hour, To: 6 * hour, By: "user"}}
		}, SectionStops, []int64{7}, []string{"6h", "off for 2h"}, false},
		"a gap with nothing open": {change: func(d *tracker.SummaryData) {
			d.Steps, d.Open = stoodFrom(8*hour), []tracker.SummaryOpen{{Item: 7, To: 9 * hour}}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := SummaryFacts(night(c.change))
			if c.section == "" {
				if len(got) != 0 {
					t.Errorf("facts %+v, want none", got)
				}

				return
			}

			if len(got) != 1 || got[0].Section != c.section || !slices.Equal(got[0].Items, c.items) || got[0].Key == "" {
				t.Fatalf("facts %+v, want one of %s on %v", got, c.section, c.items)
			}

			if got[0].Quiet != c.quiet {
				t.Errorf("fact %+v, want quiet %t", got[0], c.quiet)
			}

			for _, want := range c.has {
				if !strings.Contains(got[0].Text, want) {
					t.Errorf("text %q, want %q in it", got[0].Text, want)
				}
			}
		})
	}
}

func TestSummaryTitle(t *testing.T) {
	t.Parallel()

	seen := map[string]int{}
	russian := map[string]string{
		mainTitle:                          "Ленивец на Троне",
		"He on the Branch":                 "Он на Ветке",
		"the Ever-Dozing":                  "Бессменно Дремлющий",
		"He Who Sits upon the Soft Throne": "Тот, кто восседает на Мягком Троне",
		"the All-Sloth":                    "Вселенивец",
		"the Omnisloth":                    "Омнилень",
	}

	for n := range 10 {
		title := SummaryTitle(n)
		seen[title]++

		if (title == mainTitle) != (n%2 == 0) {
			t.Errorf("summary %d is under %q", n, title)
		}

		prompt := SummaryPrompt([]tracker.SummaryFact{{Key: "landed-1", Items: []int64{7}, Text: "it works"}}, "Russian", title)
		for _, other := range append(otherTitles(), mainTitle) {
			if strings.Contains(prompt, `"`+other+`"`) != (other == title) {
				t.Errorf("the prompt under %q and %q", title, other)
			}

			if strings.Contains(prompt, russian[other]) != (other == title) {
				t.Errorf("the prompt under %q and the form %q", title, russian[other])
			}
		}

		for _, want := range []string{agents.Of(tracker.AuthorDeputy).Nick, "Russian", `"#7"`} {
			if !strings.Contains(prompt, want) {
				t.Errorf("the prompt lacks %q", want)
			}
		}
	}

	for _, other := range otherTitles() {
		if seen[other] != 1 {
			t.Errorf("%q came %d times in ten summaries", other, seen[other])
		}
	}
}

func TestSummaryAnswer(t *testing.T) {
	t.Parallel()

	facts := []tracker.SummaryFact{
		{Key: "mistakes-1", Section: SectionMistakes, Items: []int64{5}, Text: "checks failed 2 times"},
		{Key: "landed-1", Section: SectionLanded, Items: []int64{7}, Text: "it works", Reload: true},
		{Key: "landed-2", Section: SectionLanded, Items: []int64{8}, Text: "that works"},
	}

	for name, c := range map[string]struct {
		raw, opening string
		texts        []string // in patrol's words with a leading =
	}{
		"whole": {`{"opening":"Over #5.","lines":[{"keys":["landed-1","landed-2"],"text":"#7 and #8"},{"keys":["mistakes-1"],"text":"twice"}]}`,
			"Over #5.", []string{"twice", "#7 and #8"}},
		"an issue outside the line's facts": {`{"opening":"o","lines":[{"keys":["landed-1"],"text":"with #8"},{"keys":["landed-2"],"text":"b"}]}`,
			"o", []string{"=checks failed 2 times", "b", "=it works"}},
		"an unknown key": {`{"opening":"o","lines":[{"keys":["landed-1","landed-9"],"text":"a"},{"keys":["landed-2"],"text":"b"}]}`,
			"o", []string{"=checks failed 2 times", "b", "=it works"}},
		"a mistake under a land": {`{"opening":"o","lines":[{"keys":["landed-1","mistakes-1"],"text":"all is well"}]}`,
			"o", []string{"=checks failed 2 times", "=it works", "=that works"}},
		"an opening on no fact": {`{"opening":"Hail #9","lines":[{"keys":["mistakes-1"],"text":"twice"}]}`,
			"", []string{"twice", "=it works", "=that works"}},
		"no answer": {`nothing`, "", []string{"=checks failed 2 times", "=it works", "=that works"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			opening, lines := SummaryAnswer([]byte(c.raw), facts)

			texts, linked := make([]string, 0, len(lines)), map[int64]bool{}
			for _, l := range lines {
				mark := ""
				if l.Plain {
					mark = "="
				}

				texts = append(texts, mark+l.Text)

				for _, id := range l.Items {
					linked[id] = true
				}
			}

			if opening != c.opening || !slices.Equal(texts, c.texts) || len(linked) != len(facts) {
				t.Errorf("opening %q, lines %q on %v; want %q and %q", opening, texts, linked, c.opening, c.texts)
			}
		})
	}
}

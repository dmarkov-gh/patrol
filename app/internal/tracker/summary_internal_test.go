package tracker

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
)

func TestSummarize(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("word ", 40) + "tail"
	land := []Option{{Key: "Land", Action: ActLand}, {Key: "Rework", Action: ActReply}}
	groom := Step{ID: 1, Attempt: 1, Step: StepGroom, Started: 100, Ended: 110, Result: "done"}
	code := Step{ID: 2, Attempt: 1, Step: StepCode, Started: 200, Ended: 300, Result: "done", Tokens: 5, Minutes: 2,
		Session: "s", Tree: "t", Output: Output{Subject: "Fix it\nmore", Report: "r"}}
	review := Step{ID: 3, Attempt: 1, Step: StepReview, Started: 400, Output: Output{Findings: []contract.Finding{
		{Severity: contract.SeverityShould, Text: "a should"}, {Severity: contract.SeverityBlocker, Text: "a blocker"},
		{Severity: contract.SeverityBlocker, Text: "another"}}}}

	for _, tc := range []struct {
		name    string
		v       ItemView
		check   func(s *ItemSummary) bool
		landing bool
	}{
		{"trail without output", ItemView{Steps: []Step{code}}, func(s *ItemSummary) bool {
			h := s.Trail[0]

			return len(s.Trail) == 1 && h.ID == 2 && h.Step == StepCode && h.Tokens == 5 && h.Minutes == 2 && h.Said == "Fix it"
		}, false},
		{"said falls to the report", ItemView{Steps: []Step{{Output: Output{Report: "only report"}}}},
			func(s *ItemSummary) bool { return s.Trail[0].Said == "only report" }, false},
		{"said falls to a blocker and counts blockers", ItemView{Steps: []Step{review}},
			func(s *ItemSummary) bool { return s.Trail[0].Said == "a blocker" && s.Trail[0].Blockers == 2 }, false},
		{"said falls to the lines", ItemView{Steps: []Step{{Output: Output{Lines: []string{"line one", "two"}}}}},
			func(s *ItemSummary) bool { return s.Trail[0].Said == "line one" }, false},
		{"said cut at a word", ItemView{Steps: []Step{{Output: Output{Subject: long}}}}, func(s *ItemSummary) bool {
			said := s.Trail[0].Said

			return strings.HasSuffix(said, "word…") && len([]rune(said)) <= saidRunes+1
		}, false},
		{"open and groom asks", ItemView{Steps: []Step{groom, code}, Asks: []Ask{
			{ID: 1, Step: 1, Answered: 120}, {ID: 2, Step: 2}, {ID: 3, Step: 1}}}, func(s *ItemSummary) bool {
			return s.Ask != nil && s.Ask.ID == 2 && s.GroomAsk != nil && s.GroomAsk.ID == 3
		}, false},
		{"open land ask", ItemView{Asks: []Ask{{ID: 1, Options: land}}}, nil, true},
		{"land picked after the last step", ItemView{Attempt: 1, Steps: []Step{code},
			Asks: []Ask{{ID: 1, Answered: 250, AnswerKey: "Land", Options: land}}}, nil, true},
		{"land picked before the last step", ItemView{Attempt: 1, Steps: []Step{code},
			Asks: []Ask{{ID: 1, Answered: 150, AnswerKey: "Land", Options: land}}}, nil, false},
		{"rework picked after the last step", ItemView{Attempt: 1, Steps: []Step{code},
			Asks: []Ask{{ID: 1, Answered: 250, AnswerKey: "Rework", Options: land}}}, nil, false},
		{"cause and result", ItemView{Docs: map[string]json.RawMessage{
			DocGroom:  json.RawMessage(`{"cause":"the cause","fix":[],"done_when":[]}`),
			DocResult: json.RawMessage(`{"subject":"s","lines":["one","two"],"changed_note":"now it works"}`)}}, func(s *ItemSummary) bool {
			return s.Cause == "the cause" && slices.Equal(s.Result, []string{"one", "two"}) && s.ChangedNote == "now it works"
		}, false},
		{"settled after dropLean", ItemView{State: StateDone, Steps: []Step{code}},
			func(s *ItemSummary) bool { return s.Trail == nil }, false},
	} {
		views := []ItemView{tc.v}
		Summarize(&views[0])
		dropLean(views)
		v := views[0]

		if tc.check != nil && !tc.check(&v.ItemSummary) {
			t.Errorf("%s: summary %+v", tc.name, v.ItemSummary)
		}

		if v.Landing != tc.landing {
			t.Errorf("%s: landing %v, want %v", tc.name, v.Landing, tc.landing)
		}
	}
}

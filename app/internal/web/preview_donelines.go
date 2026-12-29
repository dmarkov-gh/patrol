//go:build preview

package web

import (
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/tracker"
)

// previewDone are done_when lines only the code shows.
func previewDone(texts ...string) []tracker.DoneLine {
	out := make([]tracker.DoneLine, len(texts))
	for k, t := range texts {
		out[k] = tracker.DoneLine{Text: t, By: tracker.ByCode}
	}

	return out
}

// The page lines of the fixture cards whose mockup and Land asks list them, their numbers in the card and their route.
const (
	previewAgeLine  = "the hero keeps the duty age when the steward rests"
	previewKeysLine = "going to a row and back leaves the age as it was"
	previewGoneLine = "the age goes when the duty ends"
	previewAgeN     = 2
	previewKeysN    = 3
	previewGoneN    = 4
	previewRoute    = "#/issues"
)

func previewPageGroom(size string) *tracker.Groom {
	g := previewGroom(size, "ui/src/pages/steward/hero.tsx")
	g.DoneWhen = []tracker.DoneLine{
		{Text: "the age counts from the start of the duty", By: tracker.ByTest, Test: "TestDutyAge"},
		{Text: previewAgeLine, By: tracker.ByPage, Route: previewRoute, State: "intake-off", Layout: tracker.LayoutLookout,
			See: "the age beside the word resting"},
		{Text: previewKeysLine, By: tracker.ByPage, Route: previewRoute, Layout: tracker.LayoutBridge,
			Steps: "press ↓, Enter, then Esc", See: "the same age in the hero"},
		{Text: previewGoneLine, By: tracker.ByPage, Route: previewRoute, See: "the hero without an age"},
		{Text: "no second timer is started for the age", By: tracker.ByCode},
	}

	return g
}

// previewPageCode and previewPageDesign are the results of the page lines: the coder did not pass one, the designer did
// and has no result for the last.
func previewPageCode() tracker.Output {
	const saw = "Esc closed the row, the age was cut at the edge"

	return tracker.Output{Unmet: []string{previewKeysLine + " — " + saw}, PageChecks: []contract.PageCheck{
		{N: previewAgeN, Line: previewAgeLine, Saw: "resting · 4h in the hero", Passed: true},
		{N: previewKeysN, Line: previewKeysLine, Saw: saw},
		{N: previewGoneN, Line: previewGoneLine, Saw: "resting alone in the hero", Passed: true},
	}}
}

func previewPageDesign() tracker.Output {
	return tracker.Output{Report: "the hero keeps the duty age at 430px and at wide", PageChecks: []contract.PageCheck{
		{N: previewAgeN, Line: previewAgeLine, Saw: "the age stands beside resting at 430px", Passed: true},
		{N: previewKeysN, Line: previewKeysLine, Saw: "4h before and after Esc, whole at 1440px", Passed: true},
	}}
}

// The live pages of the fixture cards whose asks link them.
const (
	previewMockupLive = "http://[::1]:7363/patrol/"
	previewLandLive   = "http://[::1]:7364/patrol/"
)

// previewMockupQuestion is a mockup question with the card's page lines beneath, linked to its live page.
func previewMockupQuestion(report string) string {
	return report + "\n\n" + engine.PageList(previewPageGroom(tracker.SizeL), previewMockupLive, "", nil, nil) +
		"\n\n" + engine.StartLine()
}

// previewPageQuestion is the Land question of the card, held for its defaults, with its page lines beneath.
func previewPageQuestion() string {
	code, design := tracker.Step{Output: previewPageCode()}, tracker.Step{Output: previewPageDesign()}

	return previewDefaultsQuestion(previewDefaultItems(previewDefaults())...) + "\n\n" +
		engine.PageList(previewPageGroom(tracker.SizeM), previewLandLive, engine.StartLine(), &code, &design)
}

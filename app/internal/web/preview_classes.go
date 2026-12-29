//go:build preview

package web

import "patrol/internal/tracker"

// previewClasses is a finding class in every state the page draws.
//
//nolint:goconst,mnd // canned fixture data
func previewClasses(now int64) []tracker.FindingClass {
	const day = 86400

	rows := []tracker.FindingClass{
		{Key: "states", Kind: "check", CountOnly: true, State: tracker.ClassStateCounted, Filed: 91,
			Items: []int64{84, 85, 87, 88, 90, 96, 97, 101, 103, 105, 107, 108, 110}},
		{Key: "phone-targets", Kind: "rule", State: tracker.ClassStateReturned, Before: 5, Was: 94,
			Items: []int64{84, 85, 87, 88, 90, 96, 97, 101, 103, 107, 108, 110}},
		{Key: "layout", Kind: "check", CountOnly: true, State: tracker.ClassStateCounted, Items: []int64{97, 99, 102, 104, 105}},
		{Key: "TestFeatureImportsStayWithinDeclaredNeeds/issues_without_team", Kind: "test", State: tracker.ClassStateSent, Before: 4,
			Sent: now - 2*day, Items: []int64{97, 102, 104, 105}},
		{Key: "one-line-title", Kind: "rule", State: tracker.ClassStateCounted, Items: []int64{90, 101, 107, 110}},
		{Key: "control-out-of-row", Kind: "rule", State: tracker.ClassStateFiled, Before: 3, Sent: now - 9*day, Filed: 109, Was: 88,
			Items: []int64{96, 103, 108}},
		{Key: "error-dropped", Kind: "named", Name: "correctness · error dropped", State: tracker.ClassStateFiled, Before: 3, Sent: now - 9*day,
			Filed: 99, Items: []int64{97, 102, 105}},
		{Key: "simplicity", Kind: "check", CountOnly: true, State: tracker.ClassStateCounted, Items: []int64{98, 99, 104}},
		{Key: "tone-meanings", Kind: "rule", State: tracker.ClassStateFiled, Before: 3, Sent: now - 12*day, Filed: 106, Landed: now - 5*day,
			Items: []int64{84, 90, 94}},
		{Key: "badge-and-clamp", Kind: "rule", State: tracker.ClassStateFiled, Before: 4, Sent: now - 20*day, Filed: 87, Landed: now - 15*day,
			Items: []int64{96, 103}},
		{Key: "narrow-first", Kind: "rule", State: tracker.ClassStateCounted, Items: []int64{107, 110}},
		{Key: "input-by-layout", Kind: "rule", CountOnly: true, State: tracker.ClassStateCounted, Items: []int64{96, 101}},
		{Key: "plain-tips", Kind: "rule", State: tracker.ClassStateResolved, Before: 5, Filed: 84, Landed: now - 20*day, Items: []int64{101}},
		{Key: "TestClockSkew", Kind: "test", State: tracker.ClassStateDismissed, Before: 3, Sent: now - 9*day,
			Why: "The three failures were one slow machine, and the test passes since.", Items: []int64{97}},
		{Key: "src/pages/board.test.tsx", Kind: "test", State: tracker.ClassStateCounted, Items: []int64{88}},
	}

	for k := range rows {
		rows[k].ID, rows[k].Issues = int64(k+1), len(rows[k].Items)
	}

	return rows
}

package flow

import (
	"slices"

	"patrol/internal/tracker"
)

// reviewReturns is the newest review round when it sends the change back and no done code step answered it: it left
// blockers, or only shoulds within should_rounds; nil otherwise or when the review is skipped.
func reviewReturns(in *Input) *tracker.Step {
	r := lastVerdict(in.Steps)
	if r == nil || r.Result != tracker.ResFindings || in.Item.Extra.Skips[tracker.StepReview] != "" {
		return nil
	}

	if slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepCode && s.Result == tracker.ResDone && s.ID > r.ID
	}) {
		return nil
	}

	if blocking(r) || shouldsReturn(in, r) {
		return r
	}

	return nil
}

// shouldsReturn says a round left only shoulds and its check is within should_rounds, for a round with later steps as
// counted when it ended.
func shouldsReturn(in *Input, c *tracker.Step) bool {
	if !shouldOnly(c) {
		return false
	}

	if last := LastEnded(in.Steps, ""); last.ID != c.ID {
		in = countedAt(in, c)
	}

	return shouldRounds(in, c.Step) <= in.limits().ShouldRounds
}

// countedAt is in without the answers, retry and card that came after round c and would start its count anew.
func countedAt(in *Input, c *tracker.Step) *Input {
	at := *in
	at.Asks = slices.DeleteFunc(slices.Clone(in.Asks), func(a tracker.Ask) bool { return a.Answered > c.Ended })

	if at.RetriedAfter >= c.ID {
		at.RetriedAfter = 0
	}

	if at.CardAt > c.Started {
		at.CardAt = 0
	}

	return &at
}

// returnMove is the move of a review round that sends the change back.
func returnMove(in *Input, review *tracker.Step) Decision {
	if blocking(review) {
		return disputeLadder(in, review)
	}

	return launch(in, tracker.StepCode)
}

// designFirst puts a due design round before the code launch d of a review round, so one code step gets the findings of
// both. A move other than code, a capped check, an open conflict, a newer card or a failed page leaves d.
func designFirst(in *Input, review *tracker.Step, d *Decision) Decision {
	codes := func(m *Decision) bool { return m.Kind == Launch && m.Step == tracker.StepCode }

	if !codes(d) || len(in.Conflict) > 0 || in.PageFailed || review.Started < in.CardAt || !DesignDue(in) ||
		len(roundsOf(in, tracker.StepDesign)) >= in.roundsFor(tracker.StepDesign).steward {
		return *d
	}

	if gated := capGate(in, review, d); !codes(&gated) {
		return *d
	}

	return launch(in, tracker.StepDesign)
}

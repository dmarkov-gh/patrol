package engine

import (
	"context"
	"slices"
	"time"

	"patrol/internal/session"
	"patrol/internal/tracker"
)

// promptCacheTTL is how long the cache of a conversation's context lives; a resume after it writes the context again.
const promptCacheTTL = time.Hour

// Chained says whether a step may resume its role's previous conversation.
func Chained(step string) bool {
	switch step {
	case tracker.StepCode, tracker.StepReview, tracker.StepMockup, tracker.StepDesign, tracker.StepGroom, tracker.StepPlan:
		return true
	}

	return false
}

// ChainConversation is the conversation and profile of the previous round of the step's role (the attempt's code round,
// the item's review round); none when full or past the cache TTL.
func (r *Engine) ChainConversation(ctx context.Context, st *tracker.Step) (claudeID, profile string, err error) {
	steps, err := r.t.AllSteps(ctx, st.Item)
	if err != nil {
		return "", "", err
	}

	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == st.ID })
	if k < 0 {
		k = len(steps)
	}

	var prev *tracker.Step

	switch st.Step {
	case tracker.StepReview:
		prev = r.previousReview(steps[:k], st)
	case tracker.StepMockup, tracker.StepDesign, tracker.StepGroom, tracker.StepPlan:
		prev = previousRoleStep(steps[:k], st)
	default:
		if prev = PreviousStep(steps[:k], tracker.StepCode, st.Attempt); prev != nil && !session.SameModel(prev.Model, st.Model) {
			prev = nil
		}
	}

	if prev == nil {
		return "", "", nil
	}

	row, err := r.sessions.Get(ctx, SessionName(prev))
	if err != nil || row == nil || row.ClaudeID == "" {
		return "", "", err
	}

	if st.Started-prev.Ended >= int64(promptCacheTTL/time.Second) ||
		r.sessions.ContextPercent(row, r.StepLog(prev)) >= r.ContextSave {
		return "", "", nil
	}

	return row.ClaudeID, row.Profile, nil
}

// roleSteps groups the steps one agent role runs; a step resumes the newest ended step of its group.
func roleSteps(step string) []string {
	switch step {
	case tracker.StepMockup, tracker.StepDesign:
		return []string{tracker.StepMockup, tracker.StepDesign}
	default:
		return []string{step}
	}
}

// previousRoleStep is the item's newest ended step of st's role group, any attempt, when it ran on the same model;
// nil otherwise.
func previousRoleStep(steps []tracker.Step, st *tracker.Step) *tracker.Step {
	group := roleSteps(st.Step)

	for k := range slices.Backward(steps) {
		s := &steps[k]
		if s.Ended == 0 || !slices.Contains(group, s.Step) {
			continue
		}

		if !session.SameModel(s.Model, st.Model) {
			return nil
		}

		return s
	}

	return nil
}

// previousReview is the item's newest ended review round when the starting round may resume it and ran on the same
// model; nil otherwise.
func (r *Engine) previousReview(steps []tracker.Step, st *tracker.Step) *tracker.Step {
	r.toldMu.Lock()
	ok := r.Resumable[st.Item]
	delete(r.Resumable, st.Item)
	r.toldMu.Unlock()

	if !ok {
		return nil
	}

	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Step == tracker.StepReview && s.Ended != 0 {
			if !session.SameModel(s.Model, st.Model) {
				return nil
			}

			return s
		}
	}

	return nil
}

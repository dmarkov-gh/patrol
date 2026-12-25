package engine

import (
	"context"
	"slices"
	"time"

	"patrol/internal/flow"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// promptCacheTTL is how long the cache of a conversation's context lives; a resume after it writes the context again.
const promptCacheTTL = time.Hour

// Chained says whether a step may resume its role's previous conversation.
func Chained(step string) bool {
	switch step {
	case tracker.StepCode, tracker.StepReview, tracker.StepTest, tracker.StepMockup, tracker.StepDesign, tracker.StepGroom,
		tracker.StepPlan:
		return true
	}

	return false
}

// Why a step starts a conversation of its own, as stored on it.
const (
	freshNoPrevious  = "no_previous"
	freshModel       = "model"
	freshTTL         = "ttl"
	freshContextSave = "context_save"
	freshConflict    = string(flow.CauseConflict)
	freshNoBase      = string(flow.CauseNoBase)
	freshNoSnapshot  = "no_snapshot"
	freshLastRound   = "last_round"
)

// ChainConversation is the conversation and profile of the previous round of the step's role (the attempt's code round,
// the item's review round); none when full or past the cache TTL, and the step records why.
func (r *Engine) ChainConversation(ctx context.Context, st *tracker.Step) (claudeID, profile string, err error) {
	claudeID, profile, why, err := r.chain(ctx, st)
	if err != nil || why == "" {
		return claudeID, profile, err
	}

	return "", "", r.t.SetFresh(ctx, st.ID, why)
}

// chain is ChainConversation with why it has none; "" for a review start patrol did not judge.
func (r *Engine) chain(ctx context.Context, st *tracker.Step) (claudeID, profile, why string, err error) {
	steps, err := r.t.AllSteps(ctx, st.Item)
	if err != nil {
		return "", "", "", err
	}

	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == st.ID })
	if k < 0 {
		k = len(steps)
	}

	var prev *tracker.Step

	switch st.Step {
	case tracker.StepReview:
		prev, why = r.previousReview(steps[:k], st)
	case tracker.StepTest, tracker.StepMockup, tracker.StepDesign, tracker.StepGroom, tracker.StepPlan:
		prev, why = previousRoleStep(steps[:k], st)
	default:
		switch prev = PreviousStep(steps[:k], tracker.StepCode, st.Attempt); {
		case prev == nil:
			why = freshNoPrevious
		case !session.SameModel(prev.Model, st.Model):
			prev, why = nil, freshModel
		}
	}

	if prev == nil {
		return "", "", why, nil
	}

	row, err := r.sessions.Get(ctx, SessionName(prev))

	switch {
	case err != nil:
		return "", "", "", err
	case row == nil || row.ClaudeID == "":
		return "", "", freshNoPrevious, nil
	case st.Started-prev.Ended >= int64(promptCacheTTL/time.Second):
		return "", "", freshTTL, nil
	case r.sessions.ContextPercent(row, r.StepLog(prev)) >= r.ContextSave:
		return "", "", freshContextSave, nil
	}

	return row.ClaudeID, row.Profile, "", nil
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

// previousRoleStep is the item's newest ended agent step of st's role group, any attempt, when it ran on the same
// model; else nil and why.
func previousRoleStep(steps []tracker.Step, st *tracker.Step) (prev *tracker.Step, why string) {
	group := roleSteps(st.Step)

	for k := range slices.Backward(steps) {
		s := &steps[k]
		if s.Ended == 0 || s.Role == tracker.RolePatrol || !slices.Contains(group, s.Step) {
			continue
		}

		if !session.SameModel(s.Model, st.Model) {
			return nil, freshModel
		}

		return s, ""
	}

	return nil, freshNoPrevious
}

// previousReview is the item's newest ended review round when the starting round may resume it and ran on the same
// model; else nil and why.
func (r *Engine) previousReview(steps []tracker.Step, st *tracker.Step) (prev *tracker.Step, why string) {
	r.toldMu.Lock()
	refused, judged := r.Resumable[st.Item]
	delete(r.Resumable, st.Item)
	r.toldMu.Unlock()

	for k := range slices.Backward(steps) {
		s := &steps[k]
		if s.Step != tracker.StepReview || s.Ended == 0 {
			continue
		}

		switch {
		case !judged || refused != "":
			return nil, refused
		case !session.SameModel(s.Model, st.Model):
			return nil, freshModel
		}

		return s, ""
	}

	return nil, freshNoPrevious
}

package patrol

import (
	"context"
	"strings"

	"patrol/internal/dashboard"
	"patrol/internal/journal"
)

// prunedPayload is the payload of a feature's pruned event.
type prunedPayload struct {
	Feature string `json:"feature"`
	Text    string `json:"text"`
}

// notePrune journals a prune or sweep of the feature that removed something; empty text is nothing removed.
func (p *Patrol) notePrune(ctx context.Context, feature, text string) {
	if text == "" {
		return
	}

	_, _ = journal.Record(ctx, p.db, &journal.Event{Kind: dashboard.PrunedKind(feature), Actor: patrolName, Text: text,
		Payload: journal.JSON(prunedPayload{Feature: feature, Text: text})})
}

func sweepText(keys []string) string {
	switch len(keys) {
	case 0:
		return ""
	case 1:
		return "swept empty card dir " + keys[0]
	}

	return "swept empty card dirs " + strings.Join(keys, ", ")
}

package bus

import (
	"context"
	"fmt"

	"patrol/internal/store"
)

// decision is the condition that row a is an agent's decision ask: an item-less action to the user with a question block.
const decision = `a.kind = 'action' AND a.recipient = 'user' AND a.item = 0 AND a.blocks -> '$.question' IS NOT NULL`

// answeredDecisions selects the ids of the decision asks the user answered; one closed with no reply is not among them.
const answeredDecisions = `SELECT a.id FROM delivery a JOIN delivery r ON r.reply_to = a.id AND r.kind = 'reply'
	WHERE a.conversation = 'answered' AND ` + decision

// OpenDecision is the id of the agent's open decision ask, one held from the user included; 0 for none.
func OpenDecision(ctx context.Context, q store.Querier, agent string) (int64, error) {
	id, err := store.One(ctx, q, scanOne[int64], `SELECT coalesce(min(a.id), 0) FROM delivery a
		WHERE a.conversation = 'open' AND a.sender = ? AND `+decision, agent)
	if err != nil {
		return 0, fmt.Errorf("open decision ask of %s: %w", agent, err)
	}

	return id, nil
}

// DecisionAnswered tells whether the user answered a decision ask of the agent with this text.
func DecisionAnswered(ctx context.Context, q store.Querier, agent, text string) (bool, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT count(*) FROM (`+answeredDecisions+`
		AND a.sender = ? AND `+bodyOf("a.")+` = ?)`, agent, text)
	if err != nil {
		return false, fmt.Errorf("answered decision asks of %s: %w", agent, err)
	}

	return n > 0, nil
}

// ReleaseLanded shows the user the held decision asks whose `landed` issue the running build holds; it returns how many.
func ReleaseLanded(ctx context.Context, q store.Querier, now int64) (int64, error) {
	return count(ctx, q, "release landed asks", `UPDATE delivery AS a SET not_before = ?
		WHERE a.conversation = 'open' AND a.not_before = ? AND `+decision+`
			AND EXISTS (SELECT 1 FROM item i WHERE i.id = a.payload ->> '$.landed'
				AND i.state IN ('landed', 'done') AND i.awaits_build = 0)`, now, Unbound)
}

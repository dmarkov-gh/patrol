package bus

import (
	"context"
	"fmt"

	"patrol/internal/store"
)

// WaitingRow is a row that waits for the user's answer, waiting since Since; Action is its first option's action.
type WaitingRow struct {
	ID, Since, Item  int64
	Kind             string
	ItemKind, Action string
	// Sender is planner for a task question, whose sender is the task's key.
	Sender string
	Task   bool
	Offer  bool
}

// AskingItems is the subquery of the items with an ask that waits for the user.
func AskingItems() string {
	return `SELECT item FROM delivery WHERE kind IN ('` + KindQuestion + `', '` + KindAction + `') AND ` + waitsForUser("")
}

// MessageEnded is the condition that the delivery whose id is in idColumn was read, failed or is deleted.
func MessageEnded(idColumn string) string {
	return `NOT EXISTS (SELECT 1 FROM delivery d WHERE d.id = ` + idColumn + `
		AND d.transport NOT IN ('` + TransportRead + `', '` + TransportFailed + `'))`
}

// Waiting is every row that waits for the user's answer, without the unread messages ToUser lists, oldest first.
func Waiting(ctx context.Context, q store.Querier) ([]WaitingRow, error) {
	out, err := store.All(ctx, q, func(sc store.Scanner) (WaitingRow, error) {
		var w WaitingRow

		err := sc.Scan(&w.ID, &w.Since, &w.Item, &w.Kind, &w.ItemKind, &w.Action, &w.Sender, &w.Task, &w.Offer)

		return w, err
	}, `SELECT d.id, max(d.at, d.not_before) AS since, d.item, d.kind, coalesce(i.kind, ''),
		coalesce(d.blocks ->> '$.question.options[0].action', ''),
		CASE WHEN d.task <> '' AND d.sender = d.task THEN 'planner' ELSE coalesce(nullif(r.area, ''), d.sender) END,
		d.task <> '' OR coalesce(i.task, '') <> '', d.ref LIKE 'offer:%'
		FROM delivery d LEFT JOIN item i ON i.id = d.item LEFT JOIN area_run r ON r.id = d.about_run
		WHERE `+waitsForUser("d.")+`
		ORDER BY since, d.id`)
	if err != nil {
		return nil, fmt.Errorf("waiting deliveries: %w", err)
	}

	return out, nil
}

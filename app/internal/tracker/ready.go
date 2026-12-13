package tracker

import (
	"context"
	"encoding/json"
	"fmt"
)

// ReadyLands is the step id of the first passed checks step of each issue's current attempt; an issue with none, or
// whose checks failed on their own since the last pass, is absent. A batch's or red main's failure is not its own.
func (s *Store) ReadyLands(ctx context.Context, ids []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(ids) == 0 {
		return out, nil
	}

	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("ready lands: %w", err)
	}

	rows, err := s.readDB().QueryContext(ctx, `SELECT s.item, min(CASE WHEN s.result = ?1 THEN s.id END)
		FROM item_step s JOIN item i ON i.id = s.item AND i.attempt = s.attempt
		WHERE s.item IN (SELECT value FROM json_each(?3)) AND s.step = ?4 AND (s.result = ?1
			OR s.result = ?2 AND coalesce(s.output ->> 'batch', s.output ->> 'main_red') IS NULL)
		GROUP BY s.item
		HAVING max(CASE WHEN s.result = ?1 THEN s.id END) > coalesce(max(CASE WHEN s.result = ?2 THEN s.id END), 0)`,
		ResPassed, ResFailed, string(list), StepChecks)
	if err != nil {
		return nil, fmt.Errorf("ready lands: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var id, step int64

		if err = rows.Scan(&id, &step); err != nil {
			return nil, fmt.Errorf("ready lands: %w", err)
		}

		out[id] = step
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("ready lands: %w", err)
	}

	return out, nil
}

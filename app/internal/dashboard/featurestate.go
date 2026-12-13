package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"patrol/internal/store"
	"patrol/internal/web"
)

// SaveFeatureStates stores the feature rows patrol published at beat (a unix time, every seconds apart) and drops the
// features no longer in rows.
func SaveFeatureStates(ctx context.Context, q store.Querier, rows []web.FeatureRow, beat int64, every time.Duration) error {
	names := make([]string, 0, len(rows))

	for i := range rows {
		r := &rows[i]

		data, err := json.Marshal(r)
		if err != nil {
			return fmt.Errorf("feature state %s: %w", r.Name, err)
		}

		if _, err := q.ExecContext(ctx, `INSERT INTO feature_state (feature, state, at, every) VALUES (?, ?, ?, ?)
			ON CONFLICT (feature) DO UPDATE SET state = excluded.state, at = excluded.at, every = excluded.every`,
			r.Name, string(data), beat, int64(every/time.Second)); err != nil {
			return fmt.Errorf("feature state %s: %w", r.Name, err)
		}

		names = append(names, r.Name)
	}

	list, err := json.Marshal(names)
	if err != nil {
		return fmt.Errorf("feature state names: %w", err)
	}

	if _, err = q.ExecContext(ctx, `DELETE FROM feature_state WHERE feature NOT IN (SELECT value FROM json_each(?))`,
		string(list)); err != nil {
		return fmt.Errorf("feature state prune: %w", err)
	}

	return nil
}

// SaveCheckStates stores the check rows the board shows and drops the checks no longer in rows.
func SaveCheckStates(ctx context.Context, q store.Querier, rows []web.CheckRow) error {
	names := make([]string, 0, len(rows))

	for i := range rows {
		r := &rows[i]

		data, err := json.Marshal(r)
		if err != nil {
			return fmt.Errorf("check state %s: %w", r.Name, err)
		}

		if _, err := q.ExecContext(ctx, `INSERT INTO check_state (name, state) VALUES (?, ?)
			ON CONFLICT (name) DO UPDATE SET state = excluded.state`, r.Name, string(data)); err != nil {
			return fmt.Errorf("check state %s: %w", r.Name, err)
		}

		names = append(names, r.Name)
	}

	list, err := json.Marshal(names)
	if err != nil {
		return fmt.Errorf("check state names: %w", err)
	}

	if _, err = q.ExecContext(ctx, `DELETE FROM check_state WHERE name NOT IN (SELECT value FROM json_each(?))`,
		string(list)); err != nil {
		return fmt.Errorf("check state prune: %w", err)
	}

	return nil
}

// LoadCheckStates are the saved check rows, by name; nil when unreadable.
func LoadCheckStates(ctx context.Context, q store.Querier) []web.CheckRow {
	rows, err := store.All(ctx, q, func(s store.Scanner) (web.CheckRow, error) {
		var (
			data string
			r    web.CheckRow
		)

		if err := s.Scan(&data); err != nil {
			return r, err
		}

		if err := json.Unmarshal([]byte(data), &r); err != nil {
			return r, fmt.Errorf("check state: %w", err)
		}

		return r, nil
	}, `SELECT state FROM check_state ORDER BY name`)
	if err != nil {
		return nil
	}

	return rows
}

// LoadFeatureStates are the saved feature rows; live is false when there are none or the newest beat is older than three
// heartbeats (patrol is stopped).
func LoadFeatureStates(ctx context.Context, q store.Querier, now time.Time) (rows []web.FeatureRow, live bool) {
	type saved struct {
		state     string
		at, every int64
	}

	got, err := store.All(ctx, q, func(s store.Scanner) (saved, error) {
		var r saved

		err := s.Scan(&r.state, &r.at, &r.every)

		return r, err
	}, `SELECT state, at, every FROM feature_state ORDER BY feature`)
	if err != nil || len(got) == 0 {
		return nil, false
	}

	newest := got[0]
	for _, g := range got[1:] {
		if g.at > newest.at {
			newest = g
		}
	}

	every := time.Duration(newest.every) * time.Second
	if every == 0 {
		every = defaultHeartbeat
	}

	if now.Sub(time.Unix(newest.at, 0)) > 3*every {
		return nil, false
	}

	for _, g := range got {
		var r web.FeatureRow
		if json.Unmarshal([]byte(g.state), &r) != nil {
			return nil, false
		}

		rows = append(rows, r)
	}

	return rows, true
}

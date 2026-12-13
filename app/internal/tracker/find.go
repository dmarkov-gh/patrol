package tracker

import (
	"context"
	"fmt"
	"strings"
)

// deferredPrefix starts the report of a triage that put an issue off to the steward's backlog.
const deferredPrefix = "deferred:"

// Find is the issues, settled ones too, whose title, body, groom or triage wontfix report holds every word, any case.
func (s *Store) Find(ctx context.Context, words []string) ([]Item, error) {
	var q strings.Builder

	q.WriteString(`SELECT ` + itemColumns + ` FROM item i WHERE kind = 'issue'`)

	args := make([]any, 0, len(words))

	for _, w := range words {
		q.WriteString(` AND (instr(lower(title), ?) OR instr(lower(body), ?) OR EXISTS (SELECT 1 FROM item_doc d
			WHERE d.item = i.id AND instr(lower(d.body), ?)) OR EXISTS (SELECT 1 FROM item_step t
			WHERE t.item = i.id AND t.step = ? AND t.result = ? AND instr(lower(json_extract(t.output, '$.report')), ?)))`)

		lw := strings.ToLower(w)
		args = append(args, lw, lw, lw, StepTriage, ResWontfix, lw)
	}

	rows, err := s.db.QueryContext(ctx, q.String()+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("find: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Item

	for rows.Next() {
		i, scanErr := scanItem(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("find: %w", scanErr)
		}

		out = append(out, i)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("find: %w", err)
	}

	return out, nil
}

// Deferral is an issue its triage deferred, with that triage's report.
type Deferral struct {
	ID            int64
	Title, Report string
}

// Deferred is the issues closed wontfix at or after since whose newest ended triage deferred them, by id.
func (s *Store) Deferred(ctx context.Context, since int64) ([]Deferral, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.id, i.title, json_extract(t.output, '$.report') FROM item i
		JOIN item_step t ON t.id = (SELECT max(id) FROM item_step WHERE item = i.id AND step = ? AND ended != 0)
		WHERE i.kind = 'issue' AND i.state = ? AND i.closed >= ? AND t.result = ?
			AND instr(json_extract(t.output, '$.report'), ?) = 1
		ORDER BY i.id`, StepTriage, StateWontfix, since, ResWontfix, deferredPrefix)
	if err != nil {
		return nil, fmt.Errorf("deferred: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Deferral

	for rows.Next() {
		var d Deferral
		if err = rows.Scan(&d.ID, &d.Title, &d.Report); err != nil {
			return nil, fmt.Errorf("deferred: %w", err)
		}

		out = append(out, d)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("deferred: %w", err)
	}

	return out, nil
}

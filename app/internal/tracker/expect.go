package tracker

import (
	"context"
	"encoding/json"
	"fmt"

	"patrol/internal/store"
)

// EventExpect journals an issue's expectation set, corrected and settled; its state is `set` or the verdict.
const EventExpect = "item.expect"

// ExpectSamples is how many samples a figure needs before it is compared.
const ExpectSamples = 10

// Gain is the verdict on an expectation.
type Gain string

// The figure reached To, did not, moved from From to the bad side, or had too few samples.
const (
	GainMet    Gain = "met"
	GainMissed Gain = "missed"
	GainWorse  Gain = "worse"
	GainScant  Gain = "scant"
)

const daySeconds = 24 * 60 * 60

// Expect is the gain an issue promises: a Health figure's value before and after it, read Days days after the land.
type Expect struct {
	Figure string `json:"figure"`
	Label  string `json:"label,omitempty"`
	From   string `json:"from"`
	To     string `json:"to"`
	Days   int    `json:"days"`
}

// Expected is an issue's expectation with what patrol read at Due; Verdict is "" until then.
type Expected struct {
	Expect `tstype:",extends"`

	Item     int64  `json:"item"`
	Title    string `json:"title"`
	Filer    string `json:"-"`
	Landed   int64  `json:"landed,omitempty"`
	Due      int64  `json:"due,omitempty"`
	Extended bool   `json:"extended,omitempty"` // the due moved once, N the samples found then
	Verdict  Gain   `json:"verdict,omitempty"`
	Value    string `json:"value,omitempty"`
	N        int    `json:"n,omitempty"`
	Settled  int64  `json:"settled,omitempty"`
	Gone     bool   `json:"gone,omitempty"` // the issue is deleted
}

// SetExpect sets or corrects the expectation of an issue that has not landed; the caller has checked it against Health.
func (s *Store) SetExpect(ctx context.Context, id int64, e *Expect) error {
	return s.change(ctx, func(t *txn) error { return t.setExpect(ctx, id, e) })
}

func (t *txn) setExpect(ctx context.Context, id int64, e *Expect) error {
	kind, state, err := t.kindState(ctx, id)
	if err != nil {
		return err
	}

	switch {
	case kind != KindIssue:
		return invalid("a %s takes no expectation", kind)
	case state == StateLanded || settled(state):
		return fmt.Errorf("%w: #%d is %s", ErrState, id, state)
	}

	_, err = t.ExecContext(ctx, `INSERT INTO issue_expect (item, title, filer, figure, label, was, target, days)
		SELECT id, title, origin, ?, ?, ?, ?, ? FROM item WHERE id = ?
		ON CONFLICT (item) DO UPDATE SET title = excluded.title, figure = excluded.figure, label = excluded.label,
			was = excluded.was, target = excluded.target, days = excluded.days`,
		e.Figure, e.Label, e.From, e.To, e.Days, id)
	if err != nil {
		return fmt.Errorf("expectation of #%d: %w", id, err)
	}

	return nil
}

// moveExpect follows an issue's move to a state: a land sets the due, a wontfix drops the expectation, a return to work
// waits for the next land.
func (t *txn) moveExpect(ctx context.Context, id int64, to State) error {
	query, args := `UPDATE issue_expect SET landed = 0, due = 0, extended = 0, verdict = '', value = '', n = 0, settled = 0
		WHERE item = ? AND landed > 0`, []any{id}

	switch to { //nolint:exhaustive // the others go back to work
	case StateLanded, StateDone:
		query, args = `UPDATE issue_expect SET landed = ?1, due = (?1 / ?2 + days + 1) * ?2,
			title = (SELECT title FROM item WHERE id = ?3) WHERE item = ?3 AND landed = 0`, []any{t.at, daySeconds, id}
	case StateWontfix:
		query = `DELETE FROM issue_expect WHERE item = ?`
	}

	if _, err := t.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("expectation of #%d: %w", id, err)
	}

	return nil
}

// mergeExpect gives the expectation of id to into, which keeps its own.
func (t *txn) mergeExpect(ctx context.Context, id, into int64) error {
	_, err := t.ExecContext(ctx, `INSERT INTO issue_expect (item, title, filer, figure, label, was, target, days)
		SELECT i.id, i.title, e.filer, e.figure, e.label, e.was, e.target, e.days
		FROM issue_expect e JOIN item i ON i.id = ? WHERE e.item = ? AND i.state != ? ON CONFLICT DO NOTHING`, into, id, StateLanded)
	if err == nil {
		_, err = t.ExecContext(ctx, `DELETE FROM issue_expect WHERE item = ?`, id)
	}

	if err != nil {
		return fmt.Errorf("expectation of #%d into #%d: %w", id, into, err)
	}

	return nil
}

// ExpectRows are the expectations the clause after WHERE picks; e is issue_expect, i its item.
func ExpectRows(ctx context.Context, q store.Querier, where string, args ...any) ([]Expected, error) {
	out, err := store.All(ctx, q, func(r store.Scanner) (e Expected, err error) {
		err = r.Scan(&e.Item, &e.Title, &e.Filer, &e.Figure, &e.Label, &e.From, &e.To, &e.Days, &e.Landed, &e.Due, &e.Extended,
			&e.Verdict, &e.Value, &e.N, &e.Settled, &e.Gone)

		return e, err
	}, `SELECT e.item, coalesce(i.title, e.title), e.filer, e.figure, e.label, e.was, e.target, e.days, e.landed, e.due, e.extended,
			e.verdict, e.value, e.n, e.settled, i.id IS NULL
		FROM issue_expect e LEFT JOIN item i ON i.id = e.item WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("expectations: %w", err)
	}

	return out, nil
}

// ExpectOf is the issue's expectation, nil for none.
func (s *Store) ExpectOf(ctx context.Context, id int64) (*Expected, error) {
	rows, err := ExpectRows(ctx, s.readDB(), `e.item = ?`, id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// withExpects sets each view's expectation, read after the card caches, which never hold one.
func (s *Store) withExpects(ctx context.Context, views []ItemView) error {
	ids := make([]int64, len(views))
	for k := range views {
		ids[k] = views[k].ID
	}

	list, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("expectations: %w", err)
	}

	rows, err := ExpectRows(ctx, s.readDB(), `e.item IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return err
	}

	by := make(map[int64]*Expected, len(rows))
	for k := range rows {
		by[rows[k].Item] = &rows[k]
	}

	for k := range views {
		views[k].Expect = by[views[k].ID]
	}

	return nil
}

package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"patrol/internal/journal"
)

// EventPullLanded journals a pull request's commit on main as a LandedPull, on no item: deleting the item keeps it for
// the release.
const EventPullLanded = "patrol.pull-landed"

// LandedPull is the payload of EventPullLanded.
type LandedPull struct {
	Item   int64  `json:"item"`
	Number int    `json:"number"`
	Author string `json:"author"`
	Head   string `json:"head"`
	SHA    string `json:"sha"`
}

// The Check of a Pull that decides its move; any other value is a check not finished.
const (
	PullCheckPassed = "passed"
	PullCheckFailed = "failed"
)

// Pull is the pull request an issue item lands. Base is the merge base of Head and origin's main, Check the GitHub
// check of Head, Refused why patrol does not take Head and Accepted the head the user accepted.
type Pull struct {
	Item        int64  `json:"item"`
	Number      int    `json:"number"`
	URL         string `json:"url"`
	Login       string `json:"login"`
	Title       string `json:"title"`
	Base        string `json:"base"`
	Head        string `json:"head"`
	Check       string `json:"check"`
	AuthorName  string `json:"author_name"`
	AuthorEmail string `json:"author_email"`
	Refused     string `json:"refused"`
	Accepted    string `json:"accepted"`
}

// PullItem is a pull request with its item's state and commit and the newest step with its result.
type PullItem struct {
	Pull

	State        State
	SHA          string
	Step, Result string
}

const pullColumns = `p.item, p.number, p.url, p.login, p.title, p.base, p.head, p.gh_check, p.author_name, p.author_email,
	p.refused, p.accepted`

func (p *Pull) fields() []any {
	return []any{&p.Item, &p.Number, &p.URL, &p.Login, &p.Title, &p.Base, &p.Head, &p.Check, &p.AuthorName, &p.AuthorEmail,
		&p.Refused, &p.Accepted}
}

// TakePull files the issue item of the pull request, groomed and started; it refuses a number an open item holds and a
// head that landed.
func (s *Store) TakePull(ctx context.Context, p *Pull) (int64, error) {
	shape, merr := json.Marshal(&Shape{Pull: true, Review: ReviewOpus, Design: DesignNone, Land: LandAuto})
	if merr != nil {
		return 0, fmt.Errorf("pull request #%d: %w", p.Number, merr)
	}

	var id int64

	err := s.change(ctx, func(t *txn) error {
		ferr := t.pullFree(ctx, p)
		if ferr != nil {
			return ferr
		}

		id, ferr = t.file(ctx, &NewItem{Kind: KindIssue, Category: CategoryFriction, Origin: OriginUser, Body: p.URL,
			Title: fmt.Sprintf("Pull request #%d by %s", p.Number, p.Login)})
		if ferr != nil {
			return ferr
		}

		_, err := t.ExecContext(ctx, `INSERT INTO item_pull (item, number, url, login, title, base, head, gh_check, author_name,
			author_email) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, p.Number, p.URL, p.Login, p.Title, p.Base, p.Head, p.Check, p.AuthorName, p.AuthorEmail)
		if err != nil {
			return fmt.Errorf("pull request #%d: %w", p.Number, err)
		}

		if _, err = t.ExecContext(ctx, `UPDATE item SET shape = ?, run = ? WHERE id = ?`, string(shape), RunStart, id); err != nil {
			return fmt.Errorf("pull request #%d: %w", p.Number, err)
		}

		return t.setState(ctx, id, RolePatrol, StateGroomed, Waiting{})
	})

	return id, err
}

func (t *txn) pullFree(ctx context.Context, p *Pull) error {
	rows, err := t.QueryContext(ctx, `SELECT i.id, i.state, i.sha, p.head FROM item_pull p JOIN item i ON i.id = p.item
		WHERE p.number = ?`, p.Number)
	if err != nil {
		return fmt.Errorf("pull request #%d: %w", p.Number, err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			i    Item
			head string
		)

		if err = rows.Scan(&i.ID, &i.State, &i.SHA, &head); err != nil {
			return fmt.Errorf("pull request #%d: %w", p.Number, err)
		}

		switch {
		case i.SHA != "" && head == p.Head:
			return fmt.Errorf("%w: this head of pull request #%d landed as #%d", ErrState, p.Number, i.ID)
		case i.Open():
			return fmt.Errorf("%w: pull request #%d is taken as #%d", ErrState, p.Number, i.ID)
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("pull request #%d: %w", p.Number, err)
	}

	return nil
}

// PullOf is the pull request of the item, nil for an item without one.
func (s *Store) PullOf(ctx context.Context, item int64) (*Pull, error) {
	return pullOf(ctx, s.db, item)
}

func pullOf(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, item int64,
) (*Pull, error) {
	var p Pull

	err := q.QueryRowContext(ctx, `SELECT `+pullColumns+` FROM item_pull p WHERE p.item = ?`, item).Scan(p.fields()...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // no row: the item is no pull request
	}

	if err != nil {
		return nil, fmt.Errorf("pull request of #%d: %w", item, err)
	}

	return &p, nil
}

// PullItems are the newest item of each taken pull request, by number.
func (s *Store) PullItems(ctx context.Context) ([]PullItem, error) {
	var out []PullItem

	err := s.eachRow(ctx, `SELECT `+pullColumns+`, i.state, i.sha, coalesce(st.step, ''), coalesce(st.result, '')
		FROM item_pull p JOIN item i ON i.id = p.item
		LEFT JOIN item_step st ON st.id = (SELECT max(id) FROM item_step WHERE item = p.item AND attempt = i.attempt)
		WHERE p.item = (SELECT max(item) FROM item_pull WHERE number = p.number) ORDER BY p.number`, nil,
		func(scan func(...any) error) error {
			var pi PullItem

			if err := scan(append(pi.fields(), &pi.State, &pi.SHA, &pi.Step, &pi.Result)...); err != nil {
				return err
			}

			out = append(out, pi)

			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("pull requests: %w", err)
	}

	return out, nil
}

// SetPullHead stores the new base, head, check, author, title and refusal of the open item's pull request; the accept of the
// old head is gone and its questions are closed.
func (s *Store) SetPullHead(ctx context.Context, p *Pull) error {
	return s.change(ctx, func(t *txn) error {
		_, st, err := t.kindState(ctx, p.Item)
		if err != nil {
			return err
		}

		if settled(st) || st == StateLanded {
			return fmt.Errorf("%w: #%d is %s", ErrState, p.Item, st)
		}

		_, err = t.ExecContext(ctx, `UPDATE item_pull SET base = ?, head = ?, gh_check = ?, title = ?, author_name = ?,
			author_email = ?, refused = ?, accepted = '' WHERE item = ?`,
			p.Base, p.Head, p.Check, p.Title, p.AuthorName, p.AuthorEmail, p.Refused, p.Item)
		if err != nil {
			return fmt.Errorf("pull request of #%d: %w", p.Item, err)
		}

		if cerr := t.closeAsks(ctx, p.Item); cerr != nil {
			return cerr
		}

		return t.touch(ctx, p.Item)
	})
}

// SetPullCheck stores the GitHub check of the item's pull request.
func (s *Store) SetPullCheck(ctx context.Context, item int64, check string) error {
	return s.change(ctx, func(t *txn) error {
		res, err := t.ExecContext(ctx, `UPDATE item_pull SET gh_check = ? WHERE item = ? AND gh_check <> ?`, check, item, check)
		if err != nil {
			return fmt.Errorf("pull request of #%d: %w", item, err)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}

		return t.touch(ctx, item)
	})
}

// AcceptPull records that the user accepted head; a pull request that moved to another one refuses it.
func (s *Store) AcceptPull(ctx context.Context, item int64, head string) error {
	return s.change(ctx, func(t *txn) error {
		res, err := t.ExecContext(ctx, `UPDATE item_pull SET accepted = head WHERE item = ? AND head = ? AND refused = ''`, item, head)
		if err != nil {
			return fmt.Errorf("pull request of #%d: %w", item, err)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: the pull request of #%d has another head", ErrState, item)
		}

		return nil
	})
}

// landedPull journals the commit of an item that lands a pull request.
func (t *txn) landedPull(ctx context.Context, item int64, sha string) error {
	p, err := pullOf(ctx, t, item)
	if err != nil || p == nil {
		return err
	}

	return t.record(ctx, &journal.Event{At: t.at, Kind: EventPullLanded, Actor: RolePatrol,
		Text: fmt.Sprintf("pull request #%d by %s landed as %s", p.Number, p.Login, sha)},
		&LandedPull{Item: item, Number: p.Number, Author: p.Login, Head: p.Head, SHA: sha})
}

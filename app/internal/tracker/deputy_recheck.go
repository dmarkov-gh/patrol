package tracker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/bus"
	"patrol/internal/store"
)

const (
	// EventDeputyRecheck journals an issue counted for guard's recheck, the recheck sent and an issue answered.
	EventDeputyRecheck = "deputy.recheck"
	// RecheckBatch is how many counted issues one recheck takes.
	RecheckBatch = 10
	// RecheckSends is how many messages one recheck may take.
	RecheckSends = 3

	// KeyRework is the key of an ask's Rework, as package flow offers it.
	KeyRework = "Rework"

	recheckAgent = "guard"
)

// RecheckFacts are what the deputy's answer on a Land ask was based on: why the change needed a tap, and its files.
type RecheckFacts struct {
	Tap   []RecheckTap
	Files []string
}

// RecheckTap is a flow.Reason, which this package cannot import.
type RecheckTap struct {
	Kind  string   `json:"kind"`
	Items []string `json:"items,omitempty"`
}

// RecheckAnswer is one answer of the deputy on a Land ask; Reasons are those of the verdicts it rests on.
type RecheckAnswer struct {
	Ask     int64    `json:"ask"`
	Option  string   `json:"option"`
	Action  string   `json:"action"`
	Text    string   `json:"text,omitempty"`
	Basis   []string `json:"basis"`
	Reasons []string `json:"reasons,omitempty"`
	At      int64    `json:"at"`
}

// Recheck is an issue whose Land ask the deputy answered on a verdict, and what guard said of it once Answered.
type Recheck struct {
	Item, Ask, At  int64
	Answers        []RecheckAnswer
	Tap            []RecheckTap
	Files          []string
	Title, SHA     string
	Reworks        int     // the user's Reworks after the first answer
	Bugs           []int64 // the bugs filed since that name the issue; only DueRechecks reads them
	Settled        int64
	Batch, Message int64
	Sends          int
	Sent, Answered int64
	Right, Widened bool
	Why            string
	Filed          int64
}

// Rechecked is guard's answer on one issue; Add and Drop are the paths it would move into or out of the user's list.
type Rechecked struct {
	Item    int64    `json:"item"`
	Right   bool     `json:"right"`
	Widened bool     `json:"widened"`
	Why     string   `json:"why"`
	Title   string   `json:"title,omitempty"`
	Body    string   `json:"body,omitempty"`
	Add     []string `json:"add,omitempty"`
	Drop    []string `json:"drop,omitempty"`
}

// finding says the answer needs an issue.
func (r *Rechecked) finding() bool { return !r.Right || r.Widened || len(r.Add)+len(r.Drop) > 0 }

// addRecheck stores the deputy's Land or Rework for guard's recheck; an issue sent already is not taken twice.
func (t *txn) addRecheck(ctx context.Context, item, ask int64, o *Option, a *DeputyAnswer) error {
	// The Land ask's Rework option carries ActReply.
	if a.Recheck == nil || !slices.Contains([]string{ActLand, ActRework, ActReply}, o.Action) {
		return nil
	}

	reasons, err := t.basisReasons(ctx, ask, a.Basis)
	if err != nil {
		return err
	}

	answer, aerr := json.Marshal(RecheckAnswer{Ask: ask, Option: o.Key, Action: o.Action, Text: strings.TrimSpace(a.Text),
		Basis: a.Basis, Reasons: reasons, At: t.at})
	tap, terr := json.Marshal(append([]RecheckTap{}, a.Recheck.Tap...))
	files, ferr := json.Marshal(append([]string{}, a.Recheck.Files...))

	if err = errors.Join(aerr, terr, ferr); err != nil {
		return fmt.Errorf("deputy recheck of #%d: %w", item, err)
	}

	_, err = t.ExecContext(ctx, `INSERT INTO deputy_recheck (item, ask, answers, tap, files, at)
		VALUES (?, ?, json_array(json(?)), ?, ?, ?)
		ON CONFLICT (item) DO UPDATE SET ask = excluded.ask, answers = json_insert(answers, '$[#]', json(?)),
			tap = excluded.tap, files = excluded.files WHERE batch = 0`,
		item, ask, string(answer), string(tap), string(files), t.at, string(answer))
	if err != nil {
		return fmt.Errorf("deputy recheck of #%d: %w", item, err)
	}

	return nil
}

// basisReasons are the reasons of the newest passed verdict of each approver in basis, as `guard: REASON`.
func (t *txn) basisReasons(ctx context.Context, ask int64, basis []string) ([]string, error) {
	runs, err := verdicts(ctx, t, `ask = ? AND ended > 0 AND result = 'passed'`, ask)
	if err != nil {
		return nil, fmt.Errorf("verdicts on ask %d: %w", ask, err)
	}

	var out []string

	for _, by := range basis {
		for k := range slices.Backward(runs) {
			if runs[k].Approver == by {
				out = append(out, by+": "+cmp.Or(runs[k].Reason, runs[k].Note))

				break
			}
		}
	}

	return out, nil
}

// SettleRechecks counts the issues that landed or closed since, and drops those deleted before that.
func (s *Store) SettleRechecks(ctx context.Context) error {
	type row struct {
		item, settled, found   int64
		title, sha, was, wasOf string
		state                  State
		reworks, wasReworks    int
	}

	rows, err := store.All(ctx, s.db, func(r store.Scanner) (x row, err error) {
		err = r.Scan(&x.item, &x.settled, &x.was, &x.wasOf, &x.wasReworks, &x.found, &x.state, &x.title, &x.sha, &x.reworks)

		return x, err
	}, `SELECT r.item, r.settled, r.title, r.sha, r.reworks, coalesce(i.id, 0), coalesce(i.state, ''), coalesce(i.title, ''),
			coalesce(i.sha, ''),
			(SELECT count(*) FROM event e WHERE e.item = r.item AND e.kind = ? AND e.actor = ? AND e.at >= r.at
				AND json_extract(e.payload, '$.key') = ?)
		FROM deputy_recheck r LEFT JOIN item i ON i.id = r.item WHERE r.batch = 0 ORDER BY r.item`,
		EventAnswered, AuthorUser, KeyRework)
	if err != nil {
		return fmt.Errorf("deputy rechecks: %w", err)
	}

	rows = slices.DeleteFunc(rows, func(x row) bool {
		if x.found == 0 {
			return x.settled > 0
		}

		return x.state != StateLanded && !settled(x.state) ||
			x.settled > 0 && x.title == x.was && x.sha == x.wasOf && x.reworks == x.wasReworks
	})
	if len(rows) == 0 {
		return nil
	}

	return s.change(ctx, func(t *txn) error {
		for k := range rows {
			x := &rows[k]

			query, args := `UPDATE deputy_recheck SET settled = CASE settled WHEN 0 THEN ? ELSE settled END, title = ?, sha = ?,
				reworks = ? WHERE item = ? AND batch = 0`, []any{t.at, x.title, x.sha, x.reworks, x.item}
			if x.found == 0 {
				query, args = `DELETE FROM deputy_recheck WHERE item = ? AND settled = 0`, []any{x.item}
			}

			if _, xerr := t.ExecContext(ctx, query, args...); xerr != nil {
				return fmt.Errorf("deputy recheck of #%d: %w", x.item, xerr)
			}
		}

		return nil
	})
}

// recheckRest are the unanswered rows of a sent recheck whose newest message ended.
func recheckRest() string {
	return `batch > 0 AND answered = 0 AND ` + bus.MessageEnded("message")
}

// DueRechecks are the rows the next message asks about: what an ended one left unanswered, else the oldest RecheckBatch
// counted; none while there are fewer.
func (s *Store) DueRechecks(ctx context.Context) ([]Recheck, error) {
	rows, err := rechecks(ctx, s.db, recheckRest()+` AND sends < ? AND batch = (SELECT min(batch) FROM deputy_recheck WHERE `+
		recheckRest()+` AND sends < ?) ORDER BY settled, item`, RecheckSends, RecheckSends)
	if err != nil {
		return nil, err
	}

	if len(rows) == 0 {
		rows, err = rechecks(ctx, s.db, `batch = 0 AND settled > 0 ORDER BY settled, item LIMIT ?`, RecheckBatch)
		if err != nil || len(rows) < RecheckBatch {
			return nil, err
		}
	}

	for k := range rows {
		if rows[k].Bugs, err = s.bugsNaming(ctx, rows[k].Item, rows[k].At); err != nil {
			return nil, err
		}
	}

	return rows, nil
}

// bugsNaming are the bugs filed since that name the issue id as `#ID`.
func (s *Store) bugsNaming(ctx context.Context, id, since int64) ([]int64, error) {
	type text struct {
		id   int64
		text string
	}

	ref := fmt.Sprintf("#%d", id)

	rows, err := store.All(ctx, s.readDB(), func(r store.Scanner) (x text, err error) {
		err = r.Scan(&x.id, &x.text)

		return x, err
	}, `SELECT id, title || char(10) || body FROM item WHERE kind = ? AND category = ? AND created >= ? AND id != ?
		AND (instr(title, ?) > 0 OR instr(body, ?) > 0) ORDER BY id`, KindIssue, CategoryBug, since, id, ref, ref)
	if err != nil {
		return nil, fmt.Errorf("bugs naming #%d: %w", id, err)
	}

	whole := regexp.MustCompile(ref + `\b`)

	var out []int64

	for k := range rows {
		if whole.MatchString(rows[k].text) {
			out = append(out, rows[k].id)
		}
	}

	return out, nil
}

// SendRechecks sends the rows of DueRechecks with send, which returns the message's id, and ties them to it, all or none.
func (s *Store) SendRechecks(ctx context.Context, rows []Recheck, send func(store.Querier) (int64, error)) error {
	return s.change(ctx, func(t *txn) error {
		id, err := send(t.Tx)
		if err != nil {
			return err
		}

		if id == 0 {
			return fmt.Errorf("%w: the recheck of the deputy's answers was not sent", ErrState)
		}

		for k := range rows {
			r := &rows[k]

			res, uerr := t.ExecContext(ctx, `UPDATE deputy_recheck SET batch = CASE batch WHEN 0 THEN ? ELSE batch END,
				sent = CASE sent WHEN 0 THEN ? ELSE sent END, message = ?, sends = sends + 1
				WHERE item = ? AND batch = ? AND message = ? AND answered = 0`, id, t.at, id, r.Item, r.Batch, r.Message)
			if uerr != nil {
				return fmt.Errorf("deputy recheck of #%d: %w", r.Item, uerr)
			}

			if n, _ := res.RowsAffected(); n != 1 {
				return fmt.Errorf("%w: the recheck of #%d moved on", ErrState, r.Item)
			}
		}

		return nil
	})
}

// GiveUpRechecks are the issues whose last message ended without an answer, each returned once.
func (s *Store) GiveUpRechecks(ctx context.Context) (items []int64, err error) {
	rows, err := rechecks(ctx, s.db, recheckRest()+` AND sends = ? ORDER BY item`, RecheckSends)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	err = s.change(ctx, func(t *txn) error {
		for k := range rows {
			_, uerr := t.ExecContext(ctx, `UPDATE deputy_recheck SET sends = ? WHERE item = ? AND answered = 0`,
				RecheckSends+1, rows[k].Item)
			if uerr != nil {
				return fmt.Errorf("deputy recheck of #%d: %w", rows[k].Item, uerr)
			}

			items = append(items, rows[k].Item)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return items, nil
}

// AnswerRecheck stores guard's answer to one of the messages its run took and files the issue of its finding, 0 for none;
// the issue carries no approval.
func (s *Store) AnswerRecheck(ctx context.Context, messages []int64, r *Rechecked) (filed int64, err error) {
	why, body := strings.TrimSpace(r.Why), strings.TrimSpace(r.Body)

	switch {
	case why == "":
		return 0, invalid("the answer on #%d says no why", r.Item)
	case r.finding() && (strings.TrimSpace(r.Title) == "" || body == ""):
		return 0, invalid("the finding on #%d has no title and body for its issue", r.Item)
	}

	err = s.change(ctx, func(t *txn) error {
		rows, qerr := rechecks(ctx, t, `item = ? AND message > 0 AND answered = 0`, r.Item)
		if qerr != nil {
			return qerr
		}

		if len(rows) == 0 || !slices.Contains(messages, rows[0].Message) {
			return invalid("no message of this run waits for an answer on #%d", r.Item)
		}

		if r.finding() {
			category := CategoryFriction
			if !r.Right || r.Widened {
				category = CategoryBug
			}

			if filed, err = t.file(ctx, &NewItem{Category: category, Origin: OriginArea + recheckAgent, Title: r.Title,
				Body: recheckBody(r, body)}); err != nil {
				return err
			}
		}

		_, uerr := t.ExecContext(ctx, `UPDATE deputy_recheck SET answered = ?, "right" = ?, widened = ?, why = ?, filed = ?
			WHERE item = ?`, t.at, r.Right, r.Widened, why, filed, r.Item)
		if uerr != nil {
			return fmt.Errorf("deputy recheck of #%d: %w", r.Item, uerr)
		}

		return nil
	})
	if err != nil {
		return 0, err
	}

	return filed, nil
}

func recheckBody(r *Rechecked, body string) string {
	var out strings.Builder

	out.WriteString(body)

	for _, move := range []struct {
		head  string
		paths []string
	}{{"Add to the short list", r.Add}, {"Drop from the short list", r.Drop}} {
		if len(move.paths) > 0 {
			fmt.Fprintf(&out, "\n\n%s: `%s`.", move.head, strings.Join(move.paths, "`, `"))
		}
	}

	fmt.Fprintf(&out, "\n\nFound by the recheck of the deputy's answer on issue #%d.", r.Item)

	return out.String()
}

// LastRechecks are how many issues count toward the next recheck, and the rows of the newest one sent.
func (s *Store) LastRechecks(ctx context.Context) (counted int, last []Recheck, err error) {
	err = s.readDB().QueryRowContext(ctx, `SELECT count(*) FROM deputy_recheck WHERE batch = 0 AND settled > 0`).Scan(&counted)
	if err != nil {
		return 0, nil, fmt.Errorf("deputy rechecks: %w", err)
	}

	last, err = rechecks(ctx, s.readDB(), `batch > 0 AND batch = (SELECT max(batch) FROM deputy_recheck) ORDER BY settled DESC, item DESC`)

	return counted, last, err
}

func rechecks(ctx context.Context, q store.Querier, where string, args ...any) ([]Recheck, error) {
	rows, err := store.All(ctx, q, func(r store.Scanner) (x Recheck, err error) {
		var answers, tap, files string

		serr := r.Scan(&x.Item, &x.Ask, &answers, &tap, &files, &x.At, &x.Title, &x.SHA, &x.Reworks, &x.Settled, &x.Batch,
			&x.Message, &x.Sends, &x.Sent, &x.Answered, &x.Right, &x.Widened, &x.Why, &x.Filed)
		if serr != nil {
			return x, serr
		}

		return x, errors.Join(json.Unmarshal([]byte(answers), &x.Answers), json.Unmarshal([]byte(tap), &x.Tap),
			json.Unmarshal([]byte(files), &x.Files))
	}, `SELECT item, ask, answers, tap, files, at, title, sha, reworks, settled, batch, message, sends, sent, answered, "right",
		widened, why, filed FROM deputy_recheck WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("deputy rechecks: %w", err)
	}

	return rows, nil
}

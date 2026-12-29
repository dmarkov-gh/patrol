package bus

import (
	"context"
	"fmt"

	"patrol/internal/store"
)

// openToUser is the condition that a row to the user is open, one not shown to them yet too.
const openToUser = `recipient = 'user' AND conversation = 'open'`

// heldFromUser is the condition that the row under alias is open and not shown to the user yet.
func heldFromUser(alias string) string {
	return alias + `recipient = 'user' AND coalesce(` + alias + `conversation, '') = 'open' AND ` + alias + `not_before > unixepoch()`
}

// Action is a row of kind action to the user, with how the user settled it: State is open, done, refused or answered,
// and Answer the reply's text.
type Action struct {
	ID, Run, Item, At, AnsweredAt           int64
	Sender, Bind, Body, Command, Dir, Tried string
	State, Answer                           string
	URL                                     string // the `page` fact of the ask
	Shots                                   int    // its file refs
	Question                                *QuestionBlock
	Held                                    bool // open and not shown to the user yet
}

// ActionFilter narrows Actions: ID one row, Item the rows of an item, Agent the item-less rows the agent sent, Open the
// ones the user has not answered; with Item those held from the user too.
type ActionFilter struct {
	ID, Item int64
	Agent    string
	Open     bool
}

// Actions are the rows of kind action to the user that f selects, oldest first.
func Actions(ctx context.Context, q store.Querier, f ActionFilter) ([]Action, error) {
	where, args := ``, []any(nil)

	switch {
	case f.Open && f.Item != 0:
		where += `AND a.conversation = 'open' `
	case f.Open:
		where += `AND ` + waitsForUser("a.") + ` `
	}

	if f.ID != 0 {
		where += `AND a.id = ? `

		args = append(args, f.ID)
	}

	if f.Agent != "" {
		where += `AND a.sender = ? AND a.item = 0 `

		args = append(args, f.Agent)
	}

	if f.Item != 0 {
		where += `AND a.item = ? `

		args = append(args, f.Item)
	}

	return store.All(ctx, q, func(sc store.Scanner) (Action, error) {
		var (
			a Action
			b Blocks
		)

		err := sc.Scan(&a.ID, &a.Sender, &a.Run, &a.Item, &a.Bind, &a.At, &a.Body, &a.Command, &a.Dir, &a.Tried, &a.State,
			&a.Answer, &a.AnsweredAt, &a.URL, &a.Shots, column(&b), &a.Held)
		a.Question = b.Question

		return a, err
	}, `SELECT a.id, a.sender, a.about_run, a.item, coalesce(json_extract(a.payload, '$.bind'), ''), a.at, `+bodyOf("a.")+`,
		`+commandOf("a.")+`, coalesce(a.blocks ->> '$.commands[0].dir', ''),
		coalesce(json_extract(a.payload, '$.tried'), ''),
		CASE WHEN a.conversation != 'answered' THEN 'open' ELSE CASE r.blocks ->> '$.answer.option'
			WHEN 'done' THEN 'done' WHEN 'refused' THEN 'refused' ELSE 'answered' END END,
		coalesce(json_extract(r.payload, '$.text'), ''), a.answered_at,
		coalesce(a.blocks ->> '$.facts.page', ''),
		(SELECT count(*) FROM json_each(a.blocks, '$.refs') WHERE value ->> '$.kind' = '`+RefFile+`'), a.blocks,
		`+heldFromUser("a.")+`
		FROM delivery a LEFT JOIN delivery r ON r.reply_to = a.id AND r.kind = 'reply'
		WHERE a.kind = 'action' AND a.recipient = 'user' `+where+`ORDER BY a.id`, args...)
}

// OpenAction is the action id, with its Sender, Item, Bind, Body, Command, Dir and Question, while the user has not
// answered it, with held one not shown to them yet too; store.ErrNotFound when there is none.
func OpenAction(ctx context.Context, q store.Querier, id int64, held bool) (Action, error) {
	waits := waitsForUser("")
	if held {
		waits = openToUser
	}

	return store.One(ctx, q, func(sc store.Scanner) (Action, error) {
		var b Blocks

		a := Action{ID: id}

		err := sc.Scan(&a.Sender, &a.Item, &a.Bind, &a.Body, &a.Command, &a.Dir, column(&b))
		a.Question = b.Question

		return a, err
	}, `SELECT sender, item, coalesce(json_extract(payload, '$.bind'), ''), `+bodyOf("")+`,
		`+commandOf("")+`, coalesce(blocks ->> '$.commands[0].dir', ''), blocks
		FROM delivery WHERE id = ? AND kind = 'action' AND `+waits, id)
}

// OpenActionDup tells whether the item, or the agent for an item-less ask, has an open action to the user with the same
// command, or with the same text when neither has a command; an item's held one counts.
func OpenActionDup(ctx context.Context, q store.Querier, item int64, agent, command, text string) (bool, error) {
	owner, who, waits := `item = ?`, any(item), openToUser
	if item == 0 {
		owner, who, waits = `item = 0 AND sender = ?`, agent, waitsForUser("")
	}

	open := `SELECT count(*) FROM delivery WHERE kind = 'action' AND ` + waits + ` AND `

	query, key := open+owner+` AND `+commandOf("")+` = '' AND `+bodyOf("")+` = ?`, text
	if command != "" {
		query, key = open+owner+` AND `+commandOf("")+` = ?`, command
	}

	n, err := store.One(ctx, q, scanOne[int], query, who, key)
	if err != nil {
		return false, fmt.Errorf("open actions: %w", err)
	}

	return n > 0, nil
}

// WaitsListed tells whether an action that waits for the user lists the item in payload.waits.
func WaitsListed(ctx context.Context, q store.Querier, item int64) (bool, error) {
	n, err := store.One(ctx, q, scanOne[int], `SELECT EXISTS (SELECT 1 FROM delivery d,
		json_each(coalesce(nullif(d.payload, ''), '{}'), '$.waits') w
		WHERE d.kind = 'action' AND `+waitsForUser("d.")+` AND w.value = ?)`, item)
	if err != nil {
		return false, fmt.Errorf("asks waiting on #%d: %w", item, err)
	}

	return n > 0, nil
}

// ReleaseBound shows the user the item's asks held at bind; it returns how many.
func ReleaseBound(ctx context.Context, q store.Querier, item int64, bind string, now int64) (int64, error) {
	return count(ctx, q, "release bound asks", `UPDATE delivery SET not_before = ?
		WHERE kind = 'action' AND `+openToUser+` AND not_before = ? AND item = ?
			AND json_extract(payload, '$.bind') = ?`, now, Unbound, item, bind)
}

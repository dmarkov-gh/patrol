package journal

import (
	"context"
	"encoding/json"
	"fmt"

	"patrol/internal/store"
)

// CallEvents is the allowed and passed Bash calls after call.id after as events, oldest first, and the last id read (after
// when none). A denied call is a journal row of its own and is skipped; the events carry Seq 0.
func CallEvents(ctx context.Context, db store.Querier, after int64, limit int) ([]Event, int64, error) {
	type row struct {
		e       Event
		id      int64
		verdict string
	}

	rows, err := store.All(ctx, db, func(s store.Scanner) (row, error) {
		var r row

		err := s.Scan(&r.id, &r.e.At, &r.e.Session, &r.e.Text, &r.verdict, &r.e.Task)

		return r, err
	}, `SELECT c.id, c.at, c.session, c.command, c.verdict, coalesce(s.task_key, '')
		FROM call c LEFT JOIN session s ON s.name = c.session
		WHERE c.id > ? AND c.tool = 'Bash' AND c.verdict != 'deny' ORDER BY c.id LIMIT ?`, after, limit)
	if err != nil {
		return nil, after, fmt.Errorf("call events: %w", err)
	}

	events := make([]Event, 0, len(rows))
	last := after

	for i := range rows {
		e := &rows[i].e
		last = rows[i].id
		setCallKind(e, rows[i].verdict)
		e.Actor = CallActor(e.Session)
		e.Payload = callPayload(rows[i].id)

		events = append(events, *e)
	}

	return events, last, nil
}

// CallActor is the member of the session that made a call: the user for none, patrol for a name no member fits.
func CallActor(session string) string {
	if session == "" {
		return "user"
	}

	if m := Member(session); m != "" {
		return m
	}

	return patrolActor()
}

func patrolActor() string { return Member("duty:") }

func callPayload(id int64) json.RawMessage { return JSON(map[string]int64{"call": id}) }

func setCallKind(e *Event, verdict string) {
	e.Kind = CallPassed

	if verdict == "allow" {
		e.Kind = CallAllowed
	}
}

// SessionCalls is the newest limit Bash calls of session at [from, to] (to 0: no bound), deny skipped, as events oldest first,
// each followed by its answer. Seq is 2*id+1-1<<52 for a call, 2*id+2-1<<52 for its answer: negative, rising with id.
func SessionCalls(ctx context.Context, db store.Querier, session string, from, to int64, limit int) ([]Event, error) {
	type row struct {
		id, at           int64
		command, verdict string
		result, task     string
	}

	rows, err := store.All(ctx, db, func(s store.Scanner) (row, error) {
		var r row

		err := s.Scan(&r.id, &r.at, &r.command, &r.verdict, &r.result, &r.task)

		return r, err
	}, `SELECT c.id, c.at, c.command, c.verdict, c.result, coalesce(s.task_key, '')
		FROM call c LEFT JOIN session s ON s.name = c.session
		WHERE c.session = ? AND c.tool = 'Bash' AND c.verdict != 'deny' AND c.at >= ? AND (? = 0 OR c.at <= ?)
		ORDER BY c.id DESC LIMIT ?`, session, from, to, to, limit)
	if err != nil {
		return nil, fmt.Errorf("session calls: %w", err)
	}

	events := make([]Event, 0, len(rows))

	for i := len(rows) - 1; i >= 0; i-- {
		r := &rows[i]
		payload := callPayload(r.id)

		call := Event{Seq: 2*r.id + 1 - 1<<52, At: r.at, Actor: CallActor(session), Text: r.command, Session: session, Task: r.task,
			Payload: payload}
		setCallKind(&call, r.verdict)

		events = append(events, call)

		if r.result != "" {
			events = append(events, Event{Seq: 2*r.id + 2 - 1<<52, At: r.at, Kind: CallAnswered, Actor: patrolActor(), Text: r.result,
				Session: session, Task: r.task, Payload: payload})
		}
	}

	return events, nil
}

// LastCall is the newest call.id, 0 for none.
func LastCall(ctx context.Context, db store.Querier) (int64, error) {
	id, err := store.One(ctx, db, func(s store.Scanner) (int64, error) {
		var n int64

		err := s.Scan(&n)

		return n, err
	}, `SELECT coalesce(max(id), 0) FROM call`)
	if err != nil {
		return 0, fmt.Errorf("last call: %w", err)
	}

	return id, nil
}

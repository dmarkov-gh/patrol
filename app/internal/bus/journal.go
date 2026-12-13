package bus

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"patrol/internal/journal"
	"patrol/internal/store"
)

// Unpassed is the SQL guard that no open subscription has passed event.seq.
//
//nolint:gosec // SQL, no credential
const Unpassed = `NOT EXISTS (SELECT 1 FROM subscription WHERE state = 'open' AND at = 0 AND seq <= event.seq)`

// Journal reads one database's journal and fills the deliveries of the events a query asks them for.
type Journal struct {
	journal.Log
}

// callsMax caps the calls one List merges.
const callsMax = 1000

// List is journal.List, with Deliveries filled when q.Deliveries is set and a session's calls merged in.
func (j Journal) List(ctx context.Context, q *journal.Query) ([]journal.Event, error) {
	events, err := journal.List(ctx, j.DB, q)
	if err != nil {
		return nil, err
	}

	if q.Deliveries && len(events) > 0 {
		if aerr := AttachDeliveries(ctx, j.DB, events); aerr != nil {
			return nil, aerr
		}
	}

	return j.withCalls(ctx, q, events)
}

// withCalls merges the calls of q.Session in the time window of events that q admits, as events of negative Seq.
func (j Journal) withCalls(ctx context.Context, q *journal.Query, events []journal.Event) ([]journal.Event, error) {
	if q.Session == "" || q.Item != 0 || len(q.Items) > 0 || len(q.ItemKinds) > 0 || len(q.Payload) > 0 || q.Agent != "" {
		return events, nil
	}

	from, to := j.callWindow(ctx, q, events)

	calls, err := journal.SessionCalls(ctx, j.DB, q.Session, from, to, callsMax)
	if err != nil {
		return nil, err
	}

	calls = slices.DeleteFunc(calls, func(e journal.Event) bool { return !admits(q, &e) })
	if len(calls) == 0 {
		return events, nil
	}

	events = append(events, calls...)

	slices.SortStableFunc(events, func(a, b journal.Event) int {
		return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.Seq, b.Seq))
	})

	return events, nil
}

// callWindow is the at range [from, to] the page events covers, to 0 for no upper bound.
func (j Journal) callWindow(ctx context.Context, q *journal.Query, events []journal.Event) (from, to int64) {
	if q.Before != 0 {
		to = j.eventAt(ctx, q.Before)
	}

	full := q.Limit > 0 && len(events) >= q.Limit

	switch {
	case full && q.Newest:
		from = events[0].At
	case full:
		to = events[len(events)-1].At
	case q.After != 0:
		from = j.eventAt(ctx, q.After)
	}

	return from, to
}

// eventAt is the at of event seq, 0 when it is gone.
func (j Journal) eventAt(ctx context.Context, seq int64) int64 {
	at, _ := store.One(ctx, j.DB, func(s store.Scanner) (int64, error) {
		var n int64

		err := s.Scan(&n)

		return n, err
	}, `SELECT at FROM event WHERE seq = ?`, seq)

	return at
}

// admits is whether q's kinds, skips and task let the event e through.
func admits(q *journal.Query, e *journal.Event) bool {
	if slices.Contains(q.Skip, e.Kind) || q.Task != "" && e.Task != q.Task {
		return false
	}

	if len(q.Kinds) == 0 && len(q.KindPrefixes) == 0 {
		return true
	}

	return slices.Contains(q.Kinds, e.Kind) || slices.ContainsFunc(q.KindPrefixes, func(p string) bool { return strings.HasPrefix(e.Kind, p) })
}

// AttachDeliveries fills the Deliveries of events in one query: the rows an event caused, and a `say` event's own
// session row named by payload.message, taken only when it still says the same (an older id may be renumbered).
func AttachDeliveries(ctx context.Context, db store.Querier, events []journal.Event) error {
	bySeq := make(map[int64]int, len(events))
	seqs := make([]int64, len(events))

	for i := range events {
		bySeq[events[i].Seq] = i
		seqs[i] = events[i].Seq
	}

	say := sayMessages(events)

	query, args := deliveriesQuery(seqs, slices.Collect(maps.Keys(say)))

	rows, err := store.All(ctx, db, scanDelivery, query, args...)
	if err != nil {
		return fmt.Errorf("journal deliveries: %w", err)
	}

	for i := range rows {
		d := journal.Delivery{ID: rows[i].id, Recipient: rows[i].recipient, Channel: rows[i].channel,
			Transport: rows[i].transport, Conversation: rows[i].conversation, Attempts: rows[i].attempts}

		for _, at := range rows[i].targets(events, bySeq, say) {
			events[at].Deliveries = append(events[at].Deliveries, d)
		}
	}

	return nil
}

// deliveriesQuery is the rows of events seqs and of ids messages; `cause_event > 0` and a UNION keep both on an index.
func deliveriesQuery(seqs, messages []int64) (query string, args []any) {
	const columns = `SELECT id, cause_event, channel, recipient, sender, body, transport, coalesce(conversation, ''), attempts
		FROM delivery WHERE `

	query = columns + `cause_event > 0 AND cause_event IN (?` + strings.Repeat(", ?", len(seqs)-1) + `)`

	args = make([]any, 0, len(seqs)+len(messages))
	for _, s := range seqs {
		args = append(args, s)
	}

	if len(messages) > 0 {
		query += ` UNION ` + columns + `id IN (?` + strings.Repeat(", ?", len(messages)-1) + `)`

		for _, id := range messages {
			args = append(args, id)
		}
	}

	return query + ` ORDER BY id`, args
}

// sayMessages maps the delivery id a `say` event names to the event's index.
func sayMessages(events []journal.Event) map[int64]int {
	say := map[int64]int{}

	for i := range events {
		var p struct {
			Message int64 `json:"message"`
		}

		if events[i].Kind == journal.Say && json.Unmarshal(events[i].Payload, &p) == nil && p.Message > 0 {
			say[p.Message] = i
		}
	}

	return say
}

type deliveryRow struct {
	id, event, attempts                                       int64
	channel, recipient, sender, body, transport, conversation string
}

// targets are the indexes of the events r belongs to: the one it records, and the `say` event naming it that it still matches.
func (r *deliveryRow) targets(events []journal.Event, bySeq, say map[int64]int) []int {
	var at []int

	caused, isCaused := bySeq[r.event]
	if isCaused {
		at = append(at, caused)
	}

	named, isNamed := say[r.id]
	if !isNamed || isCaused && caused == named {
		return at
	}

	if e := &events[named]; r.channel == "session" && journal.Member(r.sender) == e.Actor && r.recipient == e.Session && r.body == e.Text {
		at = append(at, named)
	}

	return at
}

func scanDelivery(s store.Scanner) (deliveryRow, error) {
	var r deliveryRow

	err := s.Scan(&r.id, &r.event, &r.channel, &r.recipient, &r.sender, &r.body, &r.transport, &r.conversation, &r.attempts)

	return r, err
}

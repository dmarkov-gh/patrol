package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"

	"patrol/internal/bus"
	"patrol/internal/store"
)

// Event is a message for a session, kept until that session has it.
type Event struct {
	ID     int64
	At     int64
	Target string
	Sender string
	Text   string
	// Delivered is when the message was handed over, in seconds.
	Delivered int64
	Transport string
	// Attempts counts the redeliveries; TimeoutAt is when the next is due, in seconds, 0 for the channel's default.
	Attempts  int
	TimeoutAt int64
}

// Tagged is the text a session reads: led by #ID, which marks the message.
func (e *Event) Tagged() string {
	return fmt.Sprintf("#%d %s", e.ID, e.Text)
}

// Say stores a message for target and hands it over at once when target runs; otherwise Deliver or Replay will.
func (m *Sessions) Say(ctx context.Context, target, sender, text string) (bool, error) {
	return m.SayRow(ctx, &bus.Row{Recipient: target, Sender: sender, Blocks: bus.TextBlocks(text), Expects: bus.ExpectsFrom(sender, target)})
}

// SayRow is Say for a row of its own shape: it sets the session channel and the time, then stores and hands it over.
func (m *Sessions) SayRow(ctx context.Context, r *bus.Row) (bool, error) {
	_, handed, err := m.SayFiles(ctx, r, nil)

	return handed, err
}

// SayFiles is SayRow with uploads stored on the row, whose body then names their paths; it returns the row's id.
func (m *Sessions) SayFiles(ctx context.Context, r *bus.Row, ups []bus.Upload) (id int64, handed bool, err error) {
	r.At, r.Channel = m.now().Unix(), bus.ChannelSession
	r.Blocks.Refs = append(r.Blocks.Refs, bus.UploadRefs(ups)...)

	id, body, err := m.insertWith(ctx, ups, func(ctx context.Context, q store.Querier) (int64, error) {
		return bus.Insert(ctx, q, r)
	})
	if err != nil {
		return 0, false, fmt.Errorf("say %s: %w", r.Recipient, err)
	}

	handed, err = m.handOver(ctx, id, r.Recipient, r.Sender, body)

	return id, handed, err
}

// Reply stores r as a reply to a session, whatever its Channel says, and hands it over like Say; ups are stored on it.
func (m *Sessions) Reply(ctx context.Context, r *bus.ReplyRow, ups ...bus.Upload) (id int64, handed bool, err error) {
	r.Channel = bus.ChannelSession
	if r.At == 0 {
		r.At = m.now().Unix()
	}

	r.Refs = append(r.Refs, bus.UploadRefs(ups)...)

	id, body, err := m.insertWith(ctx, ups, func(ctx context.Context, q store.Querier) (int64, error) {
		return bus.Reply(ctx, q, r)
	})
	if err != nil {
		return 0, false, fmt.Errorf("reply %s: %w", r.To, err)
	}

	handed, err = m.handOver(ctx, id, r.To, r.From, body)

	return id, handed, err
}

// insertWith inserts a row and stores ups on it in one transaction; it returns the row's id and stored body.
func (m *Sessions) insertWith(ctx context.Context, ups []bus.Upload,
	insert func(context.Context, store.Querier) (int64, error)) (id int64, final string, err error) {
	err = store.Tx(ctx, m.db, func(ctx context.Context, tx *sql.Tx) error {
		var ierr error

		if id, ierr = insert(ctx, tx); ierr != nil {
			return ierr
		}

		if _, ierr = bus.Attach(ctx, tx, m.paths.Work, id, ups); ierr != nil {
			return ierr
		}

		final, ierr = bus.SessionBody(ctx, tx, id)

		return ierr
	})
	if err != nil {
		if id != 0 {
			_ = os.RemoveAll(bus.Dir(m.paths.Work, id))
		}

		return 0, "", err
	}

	return id, final, nil
}

func (m *Sessions) handOver(ctx context.Context, id int64, target, sender, text string) (bool, error) {
	s, err := m.Get(ctx, target)
	// A stop or a pending clear holds; the session gets its messages after its next start.
	if err != nil || s == nil || !m.alive(s) || s.Workspace == "" || held(s) {
		return false, err
	}

	return true, m.deliver(ctx, s, &Event{ID: id, Sender: sender, Text: text})
}

// Sent logs a message already handed over straight through cmux, so the page shows it beside the stored ones.
func (m *Sessions) Sent(ctx context.Context, target, sender, text string) {
	m.log(ctx, target, sender, text, bus.TransportDelivered)
}

// Typed is Sent for text that needs no mark: its row is read at once.
func (m *Sessions) Typed(ctx context.Context, target, sender, text string) {
	m.log(ctx, target, sender, text, bus.TransportRead)
}

func (m *Sessions) log(ctx context.Context, target, sender, text, transport string) {
	if m == nil || m.db == nil {
		return
	}

	_, _ = bus.Insert(ctx, m.db, &bus.Row{At: m.now().Unix(), Channel: bus.ChannelSession, Recipient: target,
		Sender: sender, Blocks: bus.TextBlocks(text), Expects: bus.ExpectsFrom(sender, target), Transport: transport})
}

// Deliver hands every pending message to its target when that session runs; a target whose send fails keeps its later messages in order.
func (m *Sessions) Deliver(ctx context.Context) error {
	events, err := m.Pending(ctx, "")
	if err != nil {
		return err
	}

	alive := map[string]*Session{}

	var errs []error

	for i := range events {
		e := &events[i]

		s, ok := alive[e.Target]
		if !ok {
			s, err = m.reachable(ctx, e.Target)
			if err != nil {
				return err
			}

			alive[e.Target] = s
		}

		if s == nil {
			continue
		}

		err = m.deliver(ctx, s, e)
		if err != nil {
			errs = append(errs, err)
			alive[e.Target] = nil
		}
	}

	return errors.Join(errs...)
}

// held: a stop, or a clear set to run; a clear patrol only asked for leaves messages flowing.
func held(s *Session) bool { return s.Wind != "" || s.Clear == clearReady || s.Clear == clearClearing }

// reachable is the named session when it runs in a workspace and is not held, else nil.
func (m *Sessions) reachable(ctx context.Context, name string) (*Session, error) {
	s, err := m.Get(ctx, name)
	if err != nil {
		return nil, err
	}

	if s != nil && (!m.alive(s) || s.Workspace == "" || held(s)) {
		s = nil
	}

	return s, nil
}

// deliver claims the event before sending, so Say, Deliver and a replay never send it twice; a failed send gives it back.
func (m *Sessions) deliver(ctx context.Context, s *Session, e *Event) error {
	ok, err := m.claim(ctx, e.ID)
	if err != nil || !ok {
		return err
	}

	err = m.message(ctx, s.Target(), e.Sender, e.Tagged())
	if err != nil {
		return errors.Join(err, m.unclaim(ctx, e.ID))
	}

	return nil
}

// Pending lists the messages not handed over yet, everyone's when target is empty; a replay marks each Delivered after showing it.
func (m *Sessions) Pending(ctx context.Context, target string) ([]Event, error) {
	q, args := `transport = ?`, []any{bus.TransportQueued}
	if target != "" {
		q, args = q+` AND recipient = ?`, append(args, target)
	}

	return m.events(ctx, q, args...)
}

// Open lists every session message still queued or delivered, oldest first.
func (m *Sessions) Open(ctx context.Context) ([]Event, error) {
	return m.events(ctx, `transport IN (?, ?)`, bus.TransportQueued, bus.TransportDelivered)
}

func (m *Sessions) events(ctx context.Context, where string, args ...any) ([]Event, error) {
	rows, err := bus.SessionRows(ctx, m.db, where, args...)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}

	var out []Event

	for i := range rows {
		r := &rows[i]

		out = append(out, Event{ID: r.ID, At: r.At, Target: r.Recipient, Sender: r.Sender, Text: r.Body, Delivered: r.DeliveredAt,
			Transport: r.Transport, Attempts: int(r.Attempts), TimeoutAt: r.TimeoutAt})
	}

	return out, nil
}

// Delivered marks a message seen by the session, a replay at its start or a wait that returned it; it stays delivered until marked.
func (m *Sessions) Delivered(ctx context.Context, id int64) error {
	if _, err := (bus.SessionInbox{}).ReadOne(ctx, m.db, id, m.now().Unix()); err != nil {
		return fmt.Errorf("event %d: %w", id, err)
	}

	return nil
}

// Read marks the messages handed to the session as read by the turn its prompt starts.
func (m *Sessions) Read(ctx context.Context, name string) error {
	if _, err := (bus.SessionInbox{}).ReadTurn(ctx, m.db, name, m.now().Unix()); err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}

	return nil
}

// Ack closes a message without a turn end.
func (m *Sessions) Ack(ctx context.Context, id int64) error {
	if _, err := (bus.SessionInbox{}).Ack(ctx, m.db, id, m.now().Unix()); err != nil {
		return fmt.Errorf("ack %d: %w", id, err)
	}

	return nil
}

// Reopen queues the messages handed to a session that is gone and still under attempts, so its next start replays them.
func (m *Sessions) Reopen(ctx context.Context, name string, attempts int) error {
	return bus.SessionInbox{}.Reopen(ctx, m.db, name, attempts)
}

// Attempted counts a redelivery of the messages ids and sets when the next is due, in unix seconds.
func (m *Sessions) Attempted(ctx context.Context, ids []int64, deadline int64) error {
	return bus.Attempted(ctx, m.db, ids, deadline)
}

func (m *Sessions) claim(ctx context.Context, id int64) (bool, error) {
	ok, err := bus.Delivered(ctx, m.db, id, m.now().Unix())
	if err != nil {
		return false, fmt.Errorf("event %d: %w", id, err)
	}

	return ok, nil
}

func (m *Sessions) unclaim(ctx context.Context, id int64) error {
	err := bus.Requeue(ctx, m.db, id)
	if err != nil {
		return fmt.Errorf("event %d: %w", id, err)
	}

	return nil
}

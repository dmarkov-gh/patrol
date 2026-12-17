package instruction

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/bus"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/session"
	"patrol/internal/store"
)

// The states of an offer: open waits for the user, started has its chat, declined holds the user's reason, closed lost
// its last request before an answer.
const (
	OfferOpen     = "open"
	OfferStarted  = "started"
	OfferDeclined = "declined"
	OfferClosed   = "closed"
)

// EventOffer is the journal kind of every change of an offer's state.
const EventOffer = "instruction.offer"

// FactWhy names the fact of an offer's delivery that holds its why.
const FactWhy = "why"

// keyReason is the reason in an event's payload.
const keyReason = "reason"

var (
	ErrNoOffer   = errors.New("no offer")
	ErrNoRequest = errors.New("an offer needs a request")
	ErrNotFree   = errors.New("no free request of a repo")
)

// Offer is a task proposed to the user from Requests; Session is the chat Start opened for it.
type Offer struct {
	ID                                 int64
	Title, Why, State, Session, Reason string
	Requests                           []Instruction
}

// Free reports whether a task, an open offer and a running chat all leave the mark alone.
func (m *Mark) Free() bool { return m.DoneAt == 0 && m.Task == "" && m.Offer == 0 && m.Chat == "" }

func (x *Instruction) hasFree() bool {
	for i := range x.Marks {
		if x.Marks[i].Free() {
			return true
		}
	}

	return false
}

func offerRef(id int64) string { return fmt.Sprintf("offer:%d", id) }

// offered reports whether x is a request an area run turns into tasks.
func offered(targets []features.Target, x *Instruction) bool {
	t := findTarget(targets, x.Target)

	return t != nil && t.Lifecycle == features.LifecycleRequest &&
		slices.ContainsFunc(t.Readers, func(r features.TargetReader) bool { return r.Run != "" })
}

// Startable reports whether the user may start a task from x: a live or proposed request an area run reads, free in a repo.
func Startable(targets []features.Target, x *Instruction) bool {
	return (x.Live() || x.State == StateProposed) && offered(targets, x) && x.hasFree()
}

// Startable is Startable over the targets w knows.
func (w *Instructions) Startable(x *Instruction) bool { return Startable(w.declared(), x) }

// IsGuide reports whether x is a request no area run reads: the planner takes it into a design.
func IsGuide(targets []features.Target, x *Instruction) bool {
	t := findTarget(targets, x.Target)

	return t != nil && t.Lifecycle == features.LifecycleRequest && !offered(targets, x)
}

// offerMarks are the repos of x the foreman may offer: the free ones of a request, the free ones of a guide that stayed
// untaken since its creation or last Not now for the guide period.
func (w *Instructions) offerMarks(x *Instruction) []Mark {
	targets := w.declared()

	switch {
	case offered(targets, x):
		return slices.DeleteFunc(slices.Clone(x.Marks), func(m Mark) bool { return !m.Free() })
	case !IsGuide(targets, x) || w.guideAfter <= 0:
		return nil
	}

	cut := w.now().Add(-w.guideAfter).Unix()

	return slices.DeleteFunc(slices.Clone(x.Marks), func(m Mark) bool { return !m.Free() || max(x.CreatedAt, m.SnoozedAt) > cut })
}

// FreeFor is the live requests r reads that are free in a repo, oldest first, and the live guides, which only the planner
// reads, that are free and untaken for the guide period.
func (w *Instructions) FreeFor(ctx context.Context, r *Reader) (requests, guides []Instruction, err error) {
	all, err := w.List(ctx)
	if err != nil {
		return nil, nil, err
	}

	targets := w.declared()

	for i := range all {
		x := all[i]

		if x.Live() && IsGuide(targets, &x) {
			if x.Marks = w.offerMarks(&x); len(x.Marks) > 0 {
				guides = append(guides, x)
			}

			continue
		}

		if _, ok := reaches(targets, &x, r); ok && Startable(targets, &x) {
			requests = append(requests, x)
		}
	}

	return requests, guides, nil
}

// Offer proposes one task from the requests ids to the user as by and holds their free repos; a request that is not
// free refuses the whole offer.
func (w *Instructions) Offer(ctx context.Context, by, title, why string, ids []int64) (int64, error) {
	title, err := clean(title)
	if err != nil {
		return 0, fmt.Errorf("title: %w", err)
	}

	if why, err = clean(why); err != nil {
		return 0, fmt.Errorf("why: %w", err)
	}

	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 {
		return 0, ErrNoRequest
	}

	var id int64

	err = store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) (terr error) {
		at := w.now().Unix()

		if id, terr = w.hold(ctx, tx, at, &Offer{Title: title, Why: why, State: OfferOpen}, ids); terr != nil {
			return terr
		}

		blocks := bus.TextBlocks(title)
		blocks.Facts = bus.Facts{FactWhy: why}

		_, terr = bus.Insert(ctx, tx, &bus.Row{At: at, Channel: bus.ChannelNote, Recipient: userActor, Sender: by, Blocks: blocks,
			Expects: bus.ExpectsAnswer, Transport: bus.TransportRead, Kind: bus.KindInstruction, Ref: offerRef(id)})
		if terr != nil {
			return fmt.Errorf("ask the user: %w", terr)
		}

		return recordOffer(ctx, tx, at, id, OfferOpen, by, "")
	})
	if err != nil {
		return 0, fmt.Errorf("offer %q: %w", title, err)
	}

	return id, nil
}

// hold stores o and puts it on the free marks of the live requests ids; it names every id that has none.
func (w *Instructions) hold(ctx context.Context, tx *sql.Tx, at int64, o *Offer, ids []int64) (int64, error) {
	var (
		list []Instruction
		errs []error
	)

	for _, id := range ids {
		x, err := load(ctx, tx, id)

		switch {
		case err != nil:
			errs = append(errs, err)
		case !x.Live() || len(w.offerMarks(&x)) == 0:
			errs = append(errs, fmt.Errorf("#%d: %w", id, ErrNotFree))
		default:
			x.Marks = w.offerMarks(&x)
			list = append(list, x)
		}
	}

	if err := errors.Join(errs...); err != nil {
		return 0, err
	}

	res, err := tx.ExecContext(ctx, `INSERT INTO request_offer (title, why, state, session, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		o.Title, o.Why, o.State, o.Session, at, at)
	if err != nil {
		return 0, fmt.Errorf("insert offer: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read offer id: %w", err)
	}

	for i := range list {
		for _, m := range list[i].Marks {
			if !m.Free() {
				continue
			}

			_, err = tx.ExecContext(ctx, `UPDATE instruction_repo SET offer = ? WHERE instruction_id = ? AND repo = ?`, id, list[i].ID, m.Repo)
			if err != nil {
				return 0, fmt.Errorf("hold request %d: %w", list[i].ID, err)
			}
		}
	}

	return id, nil
}

// recordOffer journals offer id reaching state by who.
func recordOffer(ctx context.Context, tx *sql.Tx, at, id int64, state, who, reason string) error {
	requests, err := heldBy(ctx, tx, id)
	if err != nil {
		return err
	}

	actor, by := journal.By(who)

	_, err = journal.Record(ctx, tx, &journal.Event{At: at, Kind: EventOffer, Actor: actor, Session: by, Text: reason,
		Payload: journal.JSON(map[string]any{"offer": id, "state": state, "requests": requests, keyReason: reason})})

	return err
}

// heldBy is the ids of the requests offer was put on last.
func heldBy(ctx context.Context, tx *sql.Tx, offer int64) ([]int64, error) {
	ids, err := store.All(ctx, tx, scanID, `SELECT DISTINCT instruction_id FROM instruction_repo WHERE offer = ? ORDER BY 1`, offer)
	if err != nil {
		return nil, fmt.Errorf("requests of offer %d: %w", offer, err)
	}

	return ids, nil
}

func scanID(sc store.Scanner) (int64, error) {
	var id int64

	err := sc.Scan(&id)

	return id, err
}

// OfferByID is the offer with the requests whose repos it was put on last.
func (w *Instructions) OfferByID(ctx context.Context, id int64) (Offer, error) {
	o, err := loadOffer(ctx, w.db, id)
	if err != nil {
		return o, err
	}

	o.Requests, err = w.list(ctx, `WHERE id IN (SELECT instruction_id FROM instruction_repo WHERE offer = ?)`, id)

	return o, err
}

func loadOffer(ctx context.Context, q store.Querier, id int64) (Offer, error) {
	o, err := store.One(ctx, q, func(sc store.Scanner) (o Offer, err error) {
		err = sc.Scan(&o.ID, &o.Title, &o.Why, &o.State, &o.Session, &o.Reason)

		return o, err
	}, `SELECT id, title, why, state, session, reason FROM request_offer WHERE id = ?`, id)
	if errors.Is(err, store.ErrNotFound) {
		return o, fmt.Errorf("%w %d", ErrNoOffer, id)
	}

	if err != nil {
		return o, fmt.Errorf("offer %d: %w", id, err)
	}

	return o, nil
}

// checkOpen refuses an offer that no longer waits for the user.
func checkOpen(ctx context.Context, tx *sql.Tx, id int64) error {
	o, err := loadOffer(ctx, tx, id)
	if err == nil && o.State != OfferOpen {
		err = fmt.Errorf("offer %d is %s: %w", id, o.State, ErrAskState)
	}

	return err
}

// HoldOffer names the chat about to open for the offer, which stays open until StartOffer.
func (w *Instructions) HoldOffer(ctx context.Context, id int64, chat string) error {
	return store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		if err := checkOpen(ctx, tx, id); err != nil {
			return err
		}

		if err := dropChat(ctx, tx, chat); err != nil {
			return err
		}

		_, err := tx.ExecContext(ctx, `UPDATE request_offer SET session = ?, updated_at = ? WHERE id = ?`, chat, w.now().Unix(), id)
		if err != nil {
			return fmt.Errorf("hold offer %d: %w", id, err)
		}

		return nil
	})
}

// dropChat takes the name of a chat that is about to open off every offer whose launch under it failed.
func dropChat(ctx context.Context, tx *sql.Tx, chat string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE request_offer SET session = '' WHERE session = ?`, chat); err != nil {
		return fmt.Errorf("free the name %s: %w", chat, err)
	}

	return nil
}

// StartOffer is the user's Start once the offer's chat runs: it answers the question.
func (w *Instructions) StartOffer(ctx context.Context, id int64) error {
	return store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		if err := checkOpen(ctx, tx, id); err != nil {
			return err
		}

		return settleOffer(ctx, tx, w.now().Unix(), id, OfferStarted, userActor, "")
	})
}

// settleOffer moves an open offer to state and answers its question.
func settleOffer(ctx context.Context, tx *sql.Tx, at, id int64, state, who, reason string) error {
	_, err := tx.ExecContext(ctx, `UPDATE request_offer SET state = ?, reason = ?, updated_at = ? WHERE id = ?`, state, reason, at, id)
	if err != nil {
		return fmt.Errorf("offer %d: %w", id, err)
	}

	if _, err = bus.AnswerRef(ctx, tx, offerRef(id), at); err != nil {
		return err
	}

	return recordOffer(ctx, tx, at, id, state, who, reason)
}

// StartRequest holds the live request id for chat, about to open, with no question asked.
func (w *Instructions) StartRequest(ctx context.Context, id int64, chat string) error {
	return store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		x, err := load(ctx, tx, id)
		if err != nil {
			return err
		}

		if derr := dropChat(ctx, tx, chat); derr != nil {
			return derr
		}

		at := w.now().Unix()

		offer, err := w.hold(ctx, tx, at, &Offer{Title: x.Text, State: OfferStarted, Session: chat}, []int64{id})
		if err != nil {
			return err
		}

		return recordOffer(ctx, tx, at, offer, OfferStarted, userActor, "")
	})
}

// DeclineOffer is the user's No: a request held whole goes off with the reason, one with another open repo loses only the
// held ones. A guide stays open and its period restarts.
func (w *Instructions) DeclineOffer(ctx context.Context, id int64, reason string) error {
	reason, err := clean(reason)
	if err != nil {
		return err
	}

	return store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		if oerr := checkOpen(ctx, tx, id); oerr != nil {
			return oerr
		}

		ids, lerr := heldBy(ctx, tx, id)
		if lerr != nil {
			return lerr
		}

		at := w.now().Unix()

		for _, rid := range ids {
			x, xerr := load(ctx, tx, rid)
			if xerr != nil {
				return xerr
			}

			if IsGuide(w.declared(), &x) {
				_, uerr := tx.ExecContext(ctx, `UPDATE instruction_repo SET snoozed_at = ? WHERE instruction_id = ? AND offer = ?
					AND task_key = '' AND done_at = 0`, at, rid, id)
				if uerr != nil {
					return fmt.Errorf("keep guide %d: %w", rid, uerr)
				}

				continue
			}

			if derr := declineRequest(ctx, tx, at, &x, id, reason); derr != nil {
				return derr
			}
		}

		return settleOffer(ctx, tx, at, id, OfferDeclined, userActor, reason)
	})
}

const clearAsk = `, reason = '', asker = '', repo = ''`

// declineRequest closes the repos of x the offer holds.
func declineRequest(ctx context.Context, tx *sql.Tx, at int64, x *Instruction, offer int64, reason string) error {
	var (
		held []string
		left bool
	)

	for _, m := range x.Marks {
		switch {
		case m.Offer == offer:
			held = append(held, m.Repo)
		case m.DoneAt == 0:
			left = true
		}
	}

	switch {
	case !x.Live() || len(held) == 0:
		return nil
	case !left:
		return changeState(ctx, tx, at, x, StateOff, userActor, "", reason, clearAsk+`, rejected = ?`, reason)
	}

	for _, repo := range held {
		_, err := tx.ExecContext(ctx, `UPDATE instruction_repo SET done_at = ?, note = ? WHERE instruction_id = ? AND repo = ?`,
			at, "declined: "+reason, x.ID, repo)
		if err != nil {
			return fmt.Errorf("decline request %d in %s: %w", x.ID, repo, err)
		}
	}

	if x.State == StateOffAsked && slices.Contains(held, x.Repo) {
		return changeState(ctx, tx, at, x, StateOn, userActor, x.Repo, reason, clearAsk)
	}

	return recordChange(ctx, tx, at, x.ID, x.State, x.State, userActor, strings.Join(held, " "), reason)
}

// TakeChat marks the repos chat holds taken by task and returns their requests; an offer still open is started.
func (w *Instructions) TakeChat(ctx context.Context, chat, task string) ([]int64, error) {
	if chat == "" || task == "" {
		return nil, nil
	}

	const held = ` FROM instruction_repo r JOIN request_offer o ON o.id = r.offer JOIN instruction i ON i.id = r.instruction_id
		WHERE o.session = ? AND o.state IN ('open', 'started') AND r.task_key = '' AND r.done_at = 0 AND i.state IN ('on', 'off-asked')`

	var ids []int64

	err := store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) (terr error) {
		if ids, terr = store.All(ctx, tx, scanID, `SELECT DISTINCT r.instruction_id`+held+` ORDER BY 1`, chat); terr != nil {
			return terr
		}

		_, terr = tx.ExecContext(ctx, `UPDATE instruction_repo SET task_key = ? WHERE rowid IN (SELECT r.rowid`+held+`)`, task, chat)
		if terr != nil {
			return fmt.Errorf("mark requests: %w", terr)
		}

		open, terr := store.All(ctx, tx, scanID, `SELECT id FROM request_offer WHERE session = ? AND state = 'open'`, chat)
		if terr != nil {
			return terr
		}

		for _, id := range open {
			if serr := settleOffer(ctx, tx, w.now().Unix(), id, OfferStarted, userActor, ""); serr != nil {
				return serr
			}
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("take the requests of %s for %s: %w", chat, task, err)
	}

	return ids, nil
}

// closeEmptyOffers closes the open offers that hold no open repo of a live request any more.
func closeEmptyOffers(ctx context.Context, tx *sql.Tx, at int64) error {
	ids, err := store.All(ctx, tx, scanID, `SELECT id FROM request_offer o WHERE state = 'open' AND NOT EXISTS (
		SELECT 1 FROM instruction_repo r JOIN instruction i ON i.id = r.instruction_id
		WHERE r.offer = o.id AND r.task_key = '' AND r.done_at = 0 AND i.state IN ('on', 'off-asked'))`)
	if err != nil {
		return fmt.Errorf("select empty offers: %w", err)
	}

	for _, id := range ids {
		if serr := settleOffer(ctx, tx, at, id, OfferClosed, patrolActor, ""); serr != nil {
			return serr
		}
	}

	return nil
}

// releaseMarks takes every offer off x's marks once its target is no request an offer holds.
func (w *Instructions) releaseMarks(ctx context.Context, tx *sql.Tx, id int64, target string) error {
	if x := (&Instruction{Target: target}); offered(w.declared(), x) || IsGuide(w.declared(), x) {
		return nil
	}

	if _, err := tx.ExecContext(ctx, `UPDATE instruction_repo SET offer = NULL WHERE instruction_id = ?`, id); err != nil {
		return fmt.Errorf("release the repos of instruction %d: %w", id, err)
	}

	return nil
}

// fillMarks reads the marks of list; an open mark names the open offer or the running chat that holds it.
func fillMarks(ctx context.Context, q store.Querier, list []Instruction) error {
	type row struct {
		Mark

		id int64
	}

	rows, err := store.All(ctx, q, func(sc store.Scanner) (r row, err error) {
		err = sc.Scan(&r.id, &r.Repo, &r.Task, &r.MR, &r.DoneAt, &r.Note, &r.Offer, &r.Chat, &r.SnoozedAt)

		return r, err
	}, `SELECT r.instruction_id, r.repo, r.task_key, r.mr_url, r.done_at, r.note,
			CASE WHEN o.state = 'open' THEN o.id ELSE 0 END,
			CASE WHEN o.state = 'started' AND s.name IS NOT NULL THEN s.name ELSE '' END,
				r.snoozed_at
		FROM instruction_repo r
		LEFT JOIN request_offer o ON o.id = r.offer AND r.task_key = '' AND r.done_at = 0
		LEFT JOIN session s ON s.name = o.session AND s.state = ?
		ORDER BY r.instruction_id, r.repo`, session.StateRunning)
	if err != nil {
		return fmt.Errorf("instruction marks: %w", err)
	}

	at := map[int64]int{}
	for i := range list {
		at[list[i].ID] = i
	}

	for i := range rows {
		if k, ok := at[rows[i].id]; ok {
			list[k].Marks = append(list[k].Marks, rows[i].Mark)
		}
	}

	return nil
}

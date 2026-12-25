package bus

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/store"
)

const (
	subOpen      = "open"
	subFired     = "fired"
	subCancelled = "cancelled"
	subExpired   = "expired"
	subFailed    = "failed"
	// SubAuthor is the author of a message a subscription delivers.
	SubAuthor = "subscription"
	// JobAuthorPrefix starts the author of a message that tells an agent its job run failed.
	JobAuthorPrefix = "job:"
	subBatch        = 100

	jobFailedText = "A job of yours failed with output its last run did not print."
	subColumns    = `id, subscriber, kind, item, task, match, delay, at, text, standing, seq, state, due, created, fingerprint, fixed,
		closed_at, reason, fired_count, last_fired_at, failures, expires_at, quiet`

	// DeliverCap is the most deliveries one Deliver pass makes; the rest wait for the next pass.
	DeliverCap = 100
	// SubscriberUser gets an ask in Your move; SubscriberPatrol runs the handler its subscription's Text names.
	SubscriberUser   = "user"
	SubscriberPatrol = "patrol"
)

// EventRunDone is the journal kind of an area run's end.
const EventRunDone = "area.run.done"

// OpenSubscriptionsCount counts the open subscriptions.
const OpenSubscriptionsCount = `SELECT count(*) FROM subscription WHERE state = 'open'`

// ErrSubscription is a subscription that cannot be stored.
var ErrSubscription = errors.New("subscription")

// Handler is what a `patrol` subscription runs on an event, in the delivery's transaction.
type Handler func(ctx context.Context, q store.Querier, e *journal.Event) error

// UserAsk is an ask in the user's Your move: written at At, shown from NotBefore on, caused by Subscription (0 for none).
type UserAsk struct {
	At, NotBefore, Subscription int64
	Body                        string
}

// Subs stores subscriptions and delivers them. AskUser puts a on q, a duplicate swallowed.
type Subs struct {
	DB       *sql.DB
	Now      func() time.Time
	Handlers map[string]Handler
	AskUser  func(ctx context.Context, q store.Querier, a UserAsk) error
	// FailLimit is the failed deliveries in a row after which a subscription is failed; 0 for no limit.
	FailLimit int
	// OnFailed hears of each subscription that just became failed.
	OnFailed func(ctx context.Context, s *Subscription)
	// Published says some feature publishes the kind and gives its payload keys; nil checks no kind.
	Published func(kind string) ([]string, bool)
}

// Subscription messages Subscriber when a journal event matches, Delay after the event, or at At when it has no event
// filter. Seq is its cursor: the last event handled. State is open until it ends as fired, cancelled, expired or failed.
type Subscription struct {
	ID         int64
	Subscriber string
	Kind       string
	Item       int64
	Task       string
	// Match holds payload keys and the values, any of which the event may have.
	Match    map[string][]string
	Delay    time.Duration
	At       int64
	Text     string
	Standing bool
	Seq      int64
	State    string
	// Due is when the matched event waiting out its delay is due, 0 for none.
	Due     int64
	Created int64
	// Fingerprint is the content of the last event a standing subscription delivered.
	Fingerprint string
	// Fixed is a subscription patrol seeds: nobody closes it.
	Fixed bool
	// ClosedAt is when it left open, 0 while open; Reason says why, or while open holds the last delivery error.
	ClosedAt int64
	Reason   string
	// FiredCount and LastFiredAt count its deliveries; Failures counts the failed ones in a row.
	FiredCount  int64
	LastFiredAt int64
	Failures    int
	// ExpiresAt is when an open subscription closes unfired, 0 for never.
	ExpiresAt int64
	// Quiet deliveries start no run: the message is read in the next run another cause starts.
	Quiet bool
}

// Check refuses a subscription that cannot be stored.
func (s *Subscription) Check() error {
	if err := s.checkKindAndExpiry(); err != nil {
		return err
	}

	switch {
	case s.Subscriber == "" || s.Text == "":
		return fmt.Errorf("%w: subscriber and text are required", ErrSubscription)
	case s.Delay < 0:
		return fmt.Errorf("%w: negative delay", ErrSubscription)
	case s.timeOnly():
		return s.checkTimeOnly()
	case s.At != 0:
		return fmt.Errorf("%w: an event filter and a time do not combine", ErrSubscription)
	}

	for k, want := range s.Match {
		if len(want) == 0 {
			return fmt.Errorf("%w: payload match %q lists no value", ErrSubscription, k)
		}
	}

	return nil
}

func (s *Subscription) checkKindAndExpiry() error {
	switch {
	case s.ExpiresAt < 0 || (s.ExpiresAt != 0 && s.At != 0 && s.ExpiresAt <= s.At):
		return fmt.Errorf("%w: expires_at must come after the time it fires", ErrSubscription)
	case refusedKind(s.Kind, s.Match):
		return fmt.Errorf("%w: kind %q is refused: its deliveries are events again", ErrSubscription, s.Kind)
	case strings.Contains(s.Kind, "*") && !globKind(s.Kind):
		return fmt.Errorf("%w: kind %q: a glob is `prefix.*`", ErrSubscription, s.Kind)
	}

	return nil
}

// refusedKind tells the kinds a subscription would feed itself on; `say.read` and `say.answered` of listed message ids pass.
func refusedKind(kind string, match map[string][]string) bool {
	if (kind == journal.Say+".read" || kind == journal.Say+".answered") && messageIDs(match["message"]) {
		return false
	}

	return kind == journal.Say || strings.HasPrefix(kind, journal.Say+".")
}

func messageIDs(ids []string) bool {
	for _, id := range ids {
		if n, err := strconv.ParseInt(id, 10, 64); err != nil || n <= 0 {
			return false
		}
	}

	return len(ids) > 0
}

// globKind tells a `prefix.*` kind: one star at the end of a non-empty prefix ending in a dot.
func globKind(kind string) bool {
	prefix, ok := strings.CutSuffix(kind, "*")

	return ok && len(prefix) > 1 && strings.HasSuffix(prefix, ".") && !strings.Contains(prefix, "*")
}

func (s *Subscription) timeOnly() bool { return s.Kind == "" && s.Item == 0 && s.Task == "" }

func (s *Subscription) checkTimeOnly() error {
	switch {
	case s.At <= 0:
		return fmt.Errorf("%w: needs an event filter or a time", ErrSubscription)
	case s.Subscriber == SubscriberPatrol:
		return fmt.Errorf("%w: a patrol subscription waits for an event, not a time", ErrSubscription)
	case s.Delay != 0 || len(s.Match) > 0 || s.Standing:
		return fmt.Errorf("%w: a time-only subscription is one-shot with no delay or payload match", ErrSubscription)
	}

	return nil
}

// Subscribe stores s; only events after this call count. It returns the subscription's id.
func (b *Subs) Subscribe(ctx context.Context, s *Subscription) (int64, error) {
	if err := s.Check(); err != nil {
		return 0, err
	}

	if err := checkPublished(b.Published, s); err != nil {
		return 0, err
	}

	if err := b.checkRecipient(s); err != nil {
		return 0, err
	}

	var id int64

	now := b.Now().Unix()

	err := store.Tx(ctx, b.DB, func(ctx context.Context, tx *sql.Tx) error {
		var err error

		if id, err = SubscribeOn(ctx, tx, s, now); err != nil || !s.timeOnly() || s.Subscriber != SubscriberUser {
			return err
		}

		if b.AskUser == nil {
			return fmt.Errorf("%w: no way to ask the user", ErrSubscription)
		}

		return b.AskUser(ctx, tx, UserAsk{At: now, NotBefore: s.At, Subscription: id, Body: s.Text})
	})
	if err != nil {
		return 0, fmt.Errorf("subscribe %s: %w", s.Subscriber, err)
	}

	return id, nil
}

// checkPublished refuses a kind no feature publishes and a match key outside the kind's keys.
func checkPublished(published func(string) ([]string, bool), s *Subscription) error {
	if published == nil || s.Kind == "" {
		return nil
	}

	keys, ok := published(s.Kind)
	if !ok {
		return fmt.Errorf("%w: kind %q is published by no feature", ErrSubscription, s.Kind)
	}

	if len(keys) == 0 {
		return nil
	}

	for _, k := range slices.Sorted(maps.Keys(s.Match)) {
		if !slices.Contains(keys, k) {
			return fmt.Errorf("%w: kind %q has no payload key %q", ErrSubscription, s.Kind, k)
		}
	}

	return nil
}

// CheckFilter refuses an event filter of kind and match that a `patrol` subscription cannot take.
func CheckFilter(published func(string) ([]string, bool), kind string, match map[string][]string) error {
	s := &Subscription{Subscriber: SubscriberPatrol, Kind: kind, Match: match, Text: kind}
	if err := s.Check(); err != nil {
		return err
	}

	return checkPublished(published, s)
}

// EventFits tells whether e is of kind with a payload that match allows.
func EventFits(kind string, match map[string][]string, e *journal.Event) bool {
	s := &Subscription{Kind: kind, Match: match}

	return s.kindMatches(e.Kind) && s.matches(e)
}

// SubscribeOn inserts s on q, so it joins the caller's transaction; a time-only agent also gets its timer row at s.At.
func SubscribeOn(ctx context.Context, q store.Querier, s *Subscription, now int64) (int64, error) {
	seq, err := journal.Last(ctx, q)
	if err != nil {
		return 0, err
	}

	res, err := store.Exec(ctx, q,
		`INSERT INTO subscription (subscriber, kind, item, task, match, delay, at, text, standing, seq, created, expires_at, quiet)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Subscriber, s.Kind, s.Item, s.Task, store.JSON[map[string][]string]{V: s.Match}, int64(s.Delay/time.Second), s.At,
		s.Text, s.Standing, seq, now, s.ExpiresAt, s.Quiet)
	if err != nil {
		return 0, err
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("insert id: %w", err)
	}

	if !s.timeOnly() || s.At <= 0 || s.Subscriber == SubscriberUser || s.Subscriber == SubscriberPatrol {
		return id, nil
	}

	_, err = Insert(ctx, q, &Row{At: now, Channel: ChannelRun, Recipient: s.Subscriber, Sender: SubAuthor, Blocks: TextBlocks(s.Text),
		Expects: ExpectsAck, NotBefore: s.At, CauseSubscription: id})
	if err != nil {
		return 0, err
	}

	return id, nil
}

// Subscriptions are the open ones, oldest first.
func (b *Subs) Subscriptions(ctx context.Context) ([]Subscription, error) {
	list, err := store.All(ctx, b.DB, scanSubscription,
		`SELECT `+subColumns+` FROM subscription WHERE state = ? ORDER BY id`, subOpen)
	if err != nil {
		return nil, fmt.Errorf("subscriptions: %w", err)
	}

	return list, nil
}

// SubscriptionsOf are the open ones of subscriber, oldest first.
func (b *Subs) SubscriptionsOf(ctx context.Context, subscriber string) ([]Subscription, error) {
	list, err := store.All(ctx, b.DB, scanSubscription,
		`SELECT `+subColumns+` FROM subscription WHERE state = ? AND subscriber = ? ORDER BY id`, subOpen, subscriber)
	if err != nil {
		return nil, fmt.Errorf("subscriptions of %s: %w", subscriber, err)
	}

	return list, nil
}

// EnsureJobFailed gives the agent its fixed subscription to the failures of its jobs; one that exists stays as it is.
func (b *Subs) EnsureJobFailed(ctx context.Context, agent string) error {
	err := store.Tx(ctx, b.DB, func(ctx context.Context, tx *sql.Tx) error {
		seq, err := journal.Last(ctx, tx)
		if err != nil {
			return err
		}

		_, err = store.Exec(ctx, tx,
			`INSERT OR IGNORE INTO subscription (subscriber, kind, match, text, standing, fixed, seq, created)
			 VALUES (?, ?, ?, ?, 1, 1, ?, ?)`,
			agent, jobrun.EventFailed, store.JSON[map[string][]string]{V: map[string][]string{"owner": {agent}}},
			jobFailedText, seq, b.Now().Unix())

		return err
	})
	if err != nil {
		return fmt.Errorf("job subscription of %s: %w", agent, err)
	}

	return nil
}

// PatrolSub is a handler patrol hears events of Kind with, those fitting Match.
type PatrolSub struct {
	Handler, Kind string
	Match         map[string][]string
}

// SeedPatrol makes subs the fixed standing `patrol` subscriptions, keeps an open one's cursor and deletes the others.
func (b *Subs) SeedPatrol(ctx context.Context, subs []PatrolSub) error {
	for i := range subs {
		s := Subscription{Subscriber: SubscriberPatrol, Kind: subs[i].Kind, Match: subs[i].Match, Text: subs[i].Handler, Standing: true}
		if err := s.Check(); err != nil {
			return err
		}

		if err := b.checkRecipient(&s); err != nil {
			return err
		}
	}

	err := store.Tx(ctx, b.DB, func(ctx context.Context, tx *sql.Tx) error {
		seq, err := journal.Last(ctx, tx)
		if err != nil {
			return err
		}

		kinds := make([]any, 0, len(subs)+1)
		kinds = append(kinds, SubscriberPatrol)

		for i := range subs {
			kinds = append(kinds, subs[i].Kind)

			_, err = store.Exec(ctx, tx,
				`INSERT INTO subscription (subscriber, kind, match, text, standing, fixed, seq, created) VALUES (?, ?, ?, ?, 1, 1, ?, ?)
				 ON CONFLICT (subscriber, kind) WHERE fixed = 1 DO UPDATE SET text = excluded.text, match = excluded.match,
				 seq = CASE WHEN state = ? THEN seq ELSE excluded.seq END,
				 failures = CASE WHEN state = ? THEN failures ELSE 0 END,
				 reason = CASE WHEN state = ? THEN reason ELSE '' END,
				 due = CASE WHEN state = ? THEN due ELSE 0 END, closed_at = 0, state = ?`,
				SubscriberPatrol, subs[i].Kind, store.JSON[map[string][]string]{V: subs[i].Match}, subs[i].Handler, seq,
				b.Now().Unix(), subOpen, subOpen, subOpen, subOpen, subOpen)
			if err != nil {
				return err
			}
		}

		_, err = store.Exec(ctx, tx,
			`DELETE FROM subscription WHERE subscriber = ? AND fixed = 1 AND kind NOT IN (''`+strings.Repeat(", ?", len(kinds)-1)+`)`,
			kinds...)

		return err
	})
	if err != nil {
		return fmt.Errorf("seed patrol subscriptions: %w", err)
	}

	return nil
}

// JobAuthor is the author of the message that tells the agent its job run failed.
func JobAuthor(run int64) string { return JobAuthorPrefix + strconv.FormatInt(run, 10) }

// JobRun is the job run a message of author tells of; false when author is no such message's.
func JobRun(author string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimPrefix(author, JobAuthorPrefix), 10, 64)

	return id, strings.HasPrefix(author, JobAuthorPrefix) && err == nil && id > 0
}

// Unsubscribe closes the open subscription id of subscriber, so it never fires; another's, a fixed or a closed one is refused.
func (b *Subs) Unsubscribe(ctx context.Context, subscriber string, id int64) error {
	now := b.Now().Unix()

	return store.Tx(ctx, b.DB, func(ctx context.Context, tx *sql.Tx) error {
		res, err := store.Exec(ctx, tx,
			`UPDATE subscription SET state = ?, reason = 'unsubscribed', closed_at = ?, due = 0
			 WHERE id = ? AND subscriber = ? AND state = ? AND fixed = 0`,
			subCancelled, now, id, subscriber, subOpen)
		if err != nil {
			return fmt.Errorf("unsubscribe %d: %w", id, err)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: no open subscription %d of %s", ErrSubscription, id, subscriber)
		}

		return cancelTimer(ctx, tx, id, subscriber, now)
	})
}

// cancelTimer ends the still-waiting timer row of subscription sub as read with reason cancelled: an agent's queued run
// message, the user's ask not yet shown.
func cancelTimer(ctx context.Context, q store.Querier, sub int64, by string, at int64) error {
	_, err := store.Exec(ctx, q, `UPDATE delivery SET transport = 'read', read_at = ?, closed_at = ?, reason = ?, closed_by = ?,
		conversation = CASE WHEN conversation IS NULL THEN NULL ELSE 'closed' END,
		delivered_at = CASE WHEN delivered_at = 0 THEN ? ELSE delivered_at END
		WHERE cause_subscription = ? AND cause_event = 0
			AND ((recipient <> 'user' AND transport = 'queued') OR (recipient = 'user' AND conversation = 'open' AND not_before > ?))`,
		at, at, ReasonCancelled, by, at, sub, at)
	if err != nil {
		return fmt.Errorf("cancel timer of subscription %d: %w", sub, err)
	}

	return nil
}

// CancelAbout cancels the open subscriptions about t with reason, none of the fixed ones; it returns how many.
func CancelAbout(ctx context.Context, q store.Querier, t Topic, reason string, at int64) (int64, error) {
	column, key := t.column()

	return count(ctx, q, "cancel subscriptions about "+column, `UPDATE subscription SET state = ?, reason = ?, closed_at = ?, due = 0
		WHERE state = ? AND fixed = 0 AND `+column+` = ?`, subCancelled, reason, at, subOpen, key)
}

// CancelSpentCheckSubs cancels the counting `patrol` subscriptions of handler that no open check still short of its count
// holds.
func CancelSpentCheckSubs(ctx context.Context, q store.Querier, handler string, at int64) error {
	_, err := store.Exec(ctx, q, `UPDATE subscription SET state = ?, reason = 'spent', closed_at = ?, due = 0
		WHERE state = ? AND subscriber = ? AND text = ? AND standing = 1 AND fixed = 0
		AND id NOT IN (SELECT json_extract(payload, '$.sub') FROM delivery
			WHERE kind = 'action' AND recipient != 'user' AND conversation = 'open' AND json_extract(payload, '$.sub') > 0
			AND coalesce(json_array_length(payload, '$.seen'), 0) < json_extract(payload, '$.on.count'))`,
		subCancelled, at, subOpen, SubscriberPatrol, handler)
	if err != nil {
		return fmt.Errorf("cancel spent %s subscriptions: %w", handler, err)
	}

	return nil
}

// FailedSubscriptions are the subscriptions in state failed, oldest first.
func FailedSubscriptions(ctx context.Context, q store.Querier) ([]Subscription, error) {
	list, err := store.All(ctx, q, scanSubscription, `SELECT `+subColumns+` FROM subscription WHERE state = ? ORDER BY id`, subFailed)
	if err != nil {
		return nil, fmt.Errorf("failed subscriptions: %w", err)
	}

	return list, nil
}

// RetrySubscription opens the failed subscription id again with no failures; false when it is not failed.
func RetrySubscription(ctx context.Context, q store.Querier, id int64) (bool, error) {
	return leaveFailed(ctx, q, `UPDATE subscription SET state = ?, failures = 0, reason = '', closed_at = 0
		WHERE id = ? AND state = ?`, subOpen, id, subFailed)
}

// CancelSubscription cancels the failed or open subscription id; false for no such row or a fixed one.
func CancelSubscription(ctx context.Context, q store.Querier, id, at int64) (bool, error) {
	ok, err := leaveFailed(ctx, q, `UPDATE subscription SET state = ?, reason = 'cancelled', closed_at = ?, due = 0
		WHERE id = ? AND fixed = 0 AND state IN (?, ?)`, subCancelled, at, id, subFailed, subOpen)
	if err != nil || !ok {
		return false, err
	}

	return true, cancelTimer(ctx, q, id, SubscriberPatrol, at)
}

// ListSubscriptions lists the open and failed subscriptions and those closed since closedSince, newest first.
func ListSubscriptions(ctx context.Context, q store.Querier, closedSince int64) ([]Subscription, error) {
	list, err := store.All(ctx, q, scanSubscription, `SELECT `+subColumns+` FROM subscription
		WHERE state IN (?, ?) OR closed_at >= ? ORDER BY id DESC`, subOpen, subFailed, closedSince)
	if err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}

	return list, nil
}

// Firing is a delivery a subscription made: its state and the event that caused it, with that event's kind, item and task.
type Firing struct {
	Subscription, Delivery, At, Event, EventItem int64
	State, EventKind, EventItemKind, EventTask   string
}

// ListFirings lists for each subscription of ids its newest per deliveries, newest first.
func ListFirings(ctx context.Context, q store.Querier, ids []int64, per int) (map[int64][]Firing, error) {
	out := map[int64][]Firing{}
	if len(ids) == 0 {
		return out, nil
	}

	args := make([]any, 0, len(ids)+1)
	for _, id := range ids {
		args = append(args, id)
	}

	args = append(args, per)

	list, err := store.All(ctx, q, func(sc store.Scanner) (Firing, error) {
		var f Firing

		var reason string

		err := sc.Scan(&f.Subscription, &f.Delivery, &f.At, &f.State, &reason, &f.Event, &f.EventKind, &f.EventItem, &f.EventTask,
			&f.EventItemKind)
		if f.State == TransportRead && reason == ReasonCancelled {
			f.State = ReasonCancelled
		}

		return f, err
	}, `SELECT sub, id, at, transport, reason, cause_event, ekind, eitem, etask, ikind FROM (
			SELECT d.cause_subscription AS sub, d.id AS id, d.at AS at, d.transport AS transport, d.reason AS reason,
				d.cause_event AS cause_event, coalesce(e.kind, '') AS ekind, coalesce(e.item, 0) AS eitem,
				coalesce(e.task, '') AS etask, coalesce(i.kind, '') AS ikind,
				row_number() OVER (PARTITION BY d.cause_subscription ORDER BY d.id DESC) AS n
			FROM delivery d LEFT JOIN event e ON e.seq = d.cause_event AND d.cause_event > 0
				LEFT JOIN item i ON i.id = e.item AND e.item > 0
			WHERE d.cause_subscription IN (?`+strings.Repeat(", ?", len(ids)-1)+`))
		WHERE n <= ? ORDER BY sub, id DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("list firings: %w", err)
	}

	for i := range list {
		out[list[i].Subscription] = append(out[list[i].Subscription], list[i])
	}

	return out, nil
}

func leaveFailed(ctx context.Context, q store.Querier, query string, args ...any) (bool, error) {
	res, err := store.Exec(ctx, q, query, args...)
	if err != nil {
		return false, fmt.Errorf("leave failed subscription: %w", err)
	}

	n, _ := res.RowsAffected()

	return n > 0, nil
}

const closed = `FROM subscription WHERE state <> 'open' AND fixed = 0 AND closed_at < ?`

// StaleClosed counts the closed subscriptions closed before the unix time, which PruneClosed drops.
func StaleClosed(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	var n int64

	if err := db.QueryRowContext(ctx, `SELECT count(*) `+closed, before).Scan(&n); err != nil {
		return 0, fmt.Errorf("count closed subscriptions: %w", err)
	}

	return n, nil
}

// PruneClosed drops the closed subscriptions closed before the unix time and returns how many.
func PruneClosed(ctx context.Context, db *sql.DB, before int64) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE `+closed, before)
	if err != nil {
		return 0, fmt.Errorf("prune closed subscriptions: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune closed subscriptions: %w", err)
	}

	return n, nil
}

func scanSubscription(sc store.Scanner) (Subscription, error) {
	var (
		s     Subscription
		match store.JSON[map[string][]string]
		delay int64
	)

	err := sc.Scan(&s.ID, &s.Subscriber, &s.Kind, &s.Item, &s.Task, &match, &delay, &s.At, &s.Text, &s.Standing, &s.Seq,
		&s.State, &s.Due, &s.Created, &s.Fingerprint, &s.Fixed, &s.ClosedAt, &s.Reason, &s.FiredCount, &s.LastFiredAt,
		&s.Failures, &s.ExpiresAt, &s.Quiet)
	s.Match = match.V
	s.Delay = time.Duration(delay) * time.Second

	return s, err
}

// Deliver expires, closes the woken time subscriptions, then walks the journal once and hands each event to the
// subscriptions its kind, item or task names. A delivery and its cursor share a transaction; a failing one holds back no other.
func (b *Subs) Deliver(ctx context.Context) error {
	p := &pass{b: b, now: b.Now().Unix(), failed: map[int64]bool{}}

	p.expire(ctx)
	p.closeDue(ctx)
	p.walk(ctx)
	p.settled(ctx)

	return errors.Join(p.errs...)
}

// pass is one Deliver call: the deliveries made (at most DeliverCap), the subscriptions that failed and the errors.
type pass struct {
	b      *Subs
	now    int64
	n      int
	failed map[int64]bool
	errs   []error
}

// fail records err, held against subscription id unless it is 0: that one counts the failure and, at FailLimit, fails.
func (p *pass) fail(ctx context.Context, id int64, err error) {
	if id == 0 {
		p.errs = append(p.errs, err)

		return
	}

	p.failed[id] = true
	p.errs = append(p.errs, fmt.Errorf("subscription %d: %w", id, err))
	p.count(ctx, id, err)
}

// count adds a failure to the open subscription id, keeping err as its reason; the one past FailLimit becomes failed.
func (p *pass) count(ctx context.Context, id int64, cause error) {
	var failures int

	err := p.b.DB.QueryRowContext(ctx,
		`UPDATE subscription SET failures = failures + 1, reason = ? WHERE id = ? AND state = ? RETURNING failures`,
		cause.Error(), id, subOpen).Scan(&failures)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}

	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("count failure of subscription %d: %w", id, err))

		return
	}

	if p.b.FailLimit <= 0 || failures < p.b.FailLimit {
		return
	}

	res, err := p.b.DB.ExecContext(ctx, `UPDATE subscription SET state = ?, closed_at = ?, due = 0 WHERE id = ? AND state = ?`,
		subFailed, p.now, id, subOpen)
	if err != nil {
		p.errs = append(p.errs, fmt.Errorf("fail subscription %d: %w", id, err))

		return
	}

	if n, _ := res.RowsAffected(); n == 0 || p.b.OnFailed == nil {
		return
	}

	list, err := store.All(ctx, p.b.DB, scanSubscription, `SELECT `+subColumns+` FROM subscription WHERE id = ?`, id)
	if err != nil || len(list) == 0 {
		return
	}

	p.b.OnFailed(ctx, &list[0])
}

// expire closes the open subscriptions past their expires_at as expired and cancels their waiting timer rows.
func (p *pass) expire(ctx context.Context) {
	err := store.Tx(ctx, p.b.DB, func(ctx context.Context, tx *sql.Tx) error {
		ids, err := store.All(ctx, tx, scanOne[int64],
			`SELECT id FROM subscription WHERE state = ? AND at > 0 AND expires_at > 0 AND expires_at <= ?`, subOpen, p.now)
		if err != nil {
			return err
		}

		for _, id := range ids {
			if cerr := cancelTimer(ctx, tx, id, SubscriberPatrol, p.now); cerr != nil {
				return cerr
			}
		}

		_, err = store.Exec(ctx, tx,
			`UPDATE subscription SET state = ?, reason = 'expired', closed_at = ?, due = 0
			 WHERE state = ? AND expires_at > 0 AND expires_at <= ?`,
			subExpired, p.now, subOpen, p.now)

		return err
	})
	if err != nil {
		p.fail(ctx, 0, fmt.Errorf("expire subscriptions: %w", err))
	}
}

// closeDue closes an open time subscription once its timer row left the queue: cancelled when the row was, else fired.
func (p *pass) closeDue(ctx context.Context) {
	const woken = `UPDATE subscription SET state = ?, reason = ?, closed_at = ?, due = 0`

	_, err := store.Exec(ctx, p.b.DB, woken+` WHERE state = ? AND at > 0 AND fixed = 0 AND EXISTS (
			SELECT 1 FROM delivery d WHERE d.cause_subscription = subscription.id AND d.cause_event = 0
				AND d.transport = 'read' AND d.reason = ?)`,
		subCancelled, ReasonCancelled, p.now, subOpen, ReasonCancelled)
	if err != nil {
		p.fail(ctx, 0, fmt.Errorf("cancel woken subscriptions: %w", err))
	}

	// The user's timer row is its ask, due at `at`.
	_, err = store.Exec(ctx, p.b.DB, woken+`, fired_count = fired_count + 1, last_fired_at = ?, failures = 0
		WHERE state = ? AND at > 0 AND fixed = 0 AND (
			subscriber = ? AND at <= ? OR subscriber <> ? AND EXISTS (
				SELECT 1 FROM delivery d WHERE d.cause_subscription = subscription.id AND d.cause_event = 0 AND d.transport <> 'queued'))`,
		subFired, subFired, p.now, p.now, subOpen, SubscriberUser, p.now, SubscriberUser)
	if err != nil {
		p.fail(ctx, 0, fmt.Errorf("close woken subscriptions: %w", err))
	}
}

// checkRecipient refuses a subscriber that is no agent, leader, `user` or `patrol`, and a `patrol` Text naming no handler.
func (b *Subs) checkRecipient(s *Subscription) error {
	switch s.Subscriber {
	case SubscriberUser:
		return nil
	case SubscriberPatrol:
		if b.Handlers[s.Text] == nil {
			return fmt.Errorf("%w: patrol has no handler %q", ErrSubscription, s.Text)
		}

		return nil
	}

	if agents.Of(s.Subscriber).Area == nil {
		return fmt.Errorf("%w: %q cannot be subscribed: only areas, leaders, user and patrol", ErrSubscription, s.Subscriber)
	}

	return nil
}

// floor is the lowest cursor of the open event subscriptions not waiting out a delay; false when there is none.
func (p *pass) floor(ctx context.Context) (seq int64, ok bool, err error) {
	var low sql.NullInt64

	err = p.b.DB.QueryRowContext(ctx, `SELECT min(seq) FROM subscription WHERE state = ? AND at = 0 AND due <= ?`, subOpen, p.now).
		Scan(&low)
	if err != nil {
		return 0, false, fmt.Errorf("subscription floor: %w", err)
	}

	return low.Int64, low.Valid, nil
}

// walk hands every event past the floor to its subscriptions, then moves the idle cursors to the last event it finished.
func (p *pass) walk(ctx context.Context) {
	pos, ok, err := p.floor(ctx)
	if err != nil {
		p.fail(ctx, 0, err)

		return
	}

	if !ok {
		return
	}

	for {
		events, lerr := journal.List(ctx, p.b.DB, &journal.Query{After: pos, Limit: subBatch})
		if lerr != nil {
			p.fail(ctx, 0, lerr)

			break
		}

		for i := range events {
			if !p.event(ctx, &events[i]) {
				p.advance(ctx, pos)

				return
			}

			pos = events[i].Seq
		}

		if len(events) < subBatch {
			break
		}
	}

	p.advance(ctx, pos)
}

// settled cancels the idle event subscriptions of a done, wontfix or merged item that have seen its newest event.
func (p *pass) settled(ctx context.Context) {
	_, err := p.b.DB.ExecContext(ctx,
		`UPDATE subscription SET state = ?, reason = ?, closed_at = ?
		 WHERE state = ? AND fixed = 0 AND at = 0 AND due = 0
		   AND item IN (SELECT id FROM item WHERE state IN ('done', 'wontfix', 'merged'))
		   AND seq >= (SELECT coalesce(max(seq), 0) FROM event WHERE event.item = subscription.item)`,
		subCancelled, ReasonItemSettled, p.now, subOpen)
	if err != nil {
		p.fail(ctx, 0, fmt.Errorf("cancel settled subscriptions: %w", err))
	}
}

// event hands e to the subscriptions the indexes name; false when the walk must stop at e.
func (p *pass) event(ctx context.Context, e *journal.Event) bool {
	query, args := candidatesQuery(e)

	list, err := store.All(ctx, p.b.DB, scanSubscription, query, args...)
	if err != nil {
		p.fail(ctx, 0, err)

		return false
	}

	for i := range list {
		s := &list[i]
		if p.failed[s.ID] || e.Seq <= s.Seq || s.Due > p.now || !s.accepts(e) {
			continue
		}

		if !p.offer(ctx, s, e) {
			return false
		}
	}

	return true
}

// offer delivers e to s: a match still in its delay only sets the due time, a repeated content of a standing one only
// moves the cursor, a one-shot closes. False when the cap stops the walk.
func (p *pass) offer(ctx context.Context, s *Subscription, e *journal.Event) bool {
	if at := e.At + int64(s.Delay/time.Second); at > p.now {
		p.hold(ctx, s, e.Seq-1, at)

		return true
	}

	fp := fingerprint(e)
	// A check's counting subscription takes identical events apart.
	dup := s.Standing && s.Fingerprint == fp && (s.Fixed || s.Subscriber != SubscriberPatrol)

	if !dup && p.n >= DeliverCap {
		return false
	}

	update, args := offerUpdate(s, e.Seq, fp, dup, p.now)

	err := store.Tx(ctx, p.b.DB, func(ctx context.Context, tx *sql.Tx) error {
		if !dup {
			if err := p.b.notify(ctx, tx, s, e, p.now, s.Text+"\n"+eventLine(e)); err != nil {
				return err
			}
		}

		_, err := store.Exec(ctx, tx, update, args...)

		return err
	})
	if err != nil {
		p.fail(ctx, s.ID, err)

		return true
	}

	if !dup {
		p.n++
	}

	return true
}

// offerUpdate is the statement that moves s to the cursor seq after an offer: a repeat only moves it, a delivery also
// counts, a one-shot closes as fired.
func offerUpdate(s *Subscription, seq int64, fp string, dup bool, now int64) (query string, args []any) {
	query, args = `UPDATE subscription SET seq = ?, due = 0, fingerprint = ?`, []any{seq, fp}

	if !dup {
		query += `, fired_count = fired_count + 1, last_fired_at = ?, failures = 0, reason = ''`

		args = append(args, now)
	}

	if !s.Standing {
		query += `, state = ?, reason = 'fired', closed_at = ?`

		args = append(args, subFired, now)
	}

	return query + ` WHERE id = ?`, append(args, s.ID)
}

// hold parks s on the event after seq until due.
func (p *pass) hold(ctx context.Context, s *Subscription, seq, due int64) {
	if s.Seq == seq && s.Due == due {
		return
	}

	if _, err := store.Exec(ctx, p.b.DB, `UPDATE subscription SET seq = ?, due = ? WHERE id = ?`, seq, due, s.ID); err != nil {
		p.fail(ctx, s.ID, err)
	}
}

// advance moves the cursor of every open event subscription that is idle, not failed and behind seq up to seq.
func (p *pass) advance(ctx context.Context, seq int64) {
	query := `UPDATE subscription SET seq = ? WHERE state = ? AND at = 0 AND due = 0 AND seq < ?`
	args := []any{seq, subOpen, seq}

	if ids := slices.Sorted(maps.Keys(p.failed)); len(ids) > 0 {
		query += ` AND id NOT IN (?` + strings.Repeat(", ?", len(ids)-1) + `)`

		for _, id := range ids {
			args = append(args, id)
		}
	}

	if _, err := store.Exec(ctx, p.b.DB, query, args...); err != nil {
		p.fail(ctx, 0, fmt.Errorf("advance subscriptions: %w", err))
	}
}

// candidatesQuery selects the open event subscriptions whose kind, item or task e carries, one index lookup for each.
func candidatesQuery(e *journal.Event) (query string, args []any) {
	const head = `SELECT ` + subColumns + ` FROM subscription WHERE `

	// A glob's prefix starts the event's kind; comparing substrings keeps the event kind's `_` from acting as a wildcard.
	selects := []string{
		head + `kind = ? AND state = ? AND at = 0`,
		head + `kind LIKE '%.*' AND state = ? AND at = 0 AND substr(?, 1, length(kind) - 1) = substr(kind, 1, length(kind) - 1)`,
	}
	args = []any{e.Kind, subOpen, subOpen, e.Kind}

	if e.Item != 0 {
		selects, args = append(selects, head+`item = ? AND state = ? AND at = 0`), append(args, e.Item, subOpen)
	}

	if e.Task != "" {
		selects, args = append(selects, head+`task = ? AND state = ? AND at = 0`), append(args, e.Task, subOpen)
	}

	return strings.Join(selects, ` UNION `) + ` ORDER BY id`, args
}

// notify hands body to the subscriber: the `user` an ask, `patrol` its handler, an agent a message.
func (b *Subs) notify(ctx context.Context, tx *sql.Tx, s *Subscription, e *journal.Event, now int64, body string) error {
	switch s.Subscriber {
	case SubscriberUser:
		if b.AskUser == nil {
			return fmt.Errorf("%w: no way to ask the user", ErrSubscription)
		}

		return b.AskUser(ctx, tx, UserAsk{At: now, Subscription: s.ID, Body: body})
	case SubscriberPatrol:
		h := b.Handlers[s.Text]
		if h == nil {
			return fmt.Errorf("%w: patrol has no handler %q", ErrSubscription, s.Text)
		}

		if err := h(ctx, tx, e); err != nil {
			return fmt.Errorf("handler %s: %w", s.Text, err)
		}

		return nil
	}

	author := SubAuthor

	if s.Fixed {
		var payload struct {
			Run int64 `json:"run"`
		}

		if json.Unmarshal(e.Payload, &payload) == nil && payload.Run > 0 {
			author = JobAuthor(payload.Run)
		}
	}

	expects := ExpectsAck

	switch {
	case e.Kind == errorEventKind:
		expects = ExpectsAnswer
	case s.Quiet:
		expects = ExpectsNone
	}

	_, err := Insert(ctx, tx, &Row{At: now, Channel: ChannelRun, Recipient: s.Subscriber, Sender: author, Blocks: TextBlocks(body),
		Expects: expects, CauseEvent: e.Seq, CauseSubscription: s.ID})

	return err
}

// errorEventKind is the journal kind of an error the mechanic's subscription delivers; each such message owes a verdict.
const errorEventKind = "patrol.error"

// fingerprint is the content of e a standing subscription dedupes on: kind, item, task and payload.
func fingerprint(e *journal.Event) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s\x00%s", e.Kind, e.Item, e.Task, e.Payload)))

	return hex.EncodeToString(sum[:])
}

// own tells that the subscriber caused e itself, outside its own sessions; `patrol` never does, its handlers react to its
// events. The end of the subscriber's own run is its own, unless the run was deep.
func (s *Subscription) own(e *journal.Event) bool {
	if s.Subscriber == SubscriberPatrol {
		return false
	}

	if e.Kind == EventRunDone {
		var p struct {
			Agent string `json:"agent"`
			Kind  string `json:"kind"`
		}

		_ = json.Unmarshal(e.Payload, &p)

		return p.Agent == s.Subscriber && p.Kind != KindDeep
	}

	if e.Actor != s.Subscriber {
		return false
	}

	by := e.Session
	if e.Kind == journal.Say {
		var p struct {
			Sender string `json:"sender"`
		}

		_ = json.Unmarshal(e.Payload, &p)
		by = p.Sender
	}

	return !strings.HasPrefix(by, "item:") && !strings.HasPrefix(by, "ask:") && !strings.HasPrefix(by, "chat-")
}

// accepts tells whether e fits every filter of s and was not caused by the subscriber.
func (s *Subscription) accepts(e *journal.Event) bool {
	return s.kindMatches(e.Kind) && (s.Item == 0 || s.Item == e.Item) && (s.Task == "" || s.Task == e.Task) &&
		!s.own(e) && s.matches(e)
}

// kindMatches tells whether kind fits the filter: any, equal, or under a `prefix.*` glob.
func (s *Subscription) kindMatches(kind string) bool {
	if prefix, ok := strings.CutSuffix(s.Kind, "*"); ok && globKind(s.Kind) {
		return strings.HasPrefix(kind, prefix)
	}

	return s.Kind == "" || s.Kind == kind
}

// matches tells whether each payload key's event value is any listed one, a non-string compared as JSON text.
func (s *Subscription) matches(e *journal.Event) bool {
	if len(s.Match) == 0 {
		return true
	}

	var payload map[string]json.RawMessage
	if json.Unmarshal(e.Payload, &payload) != nil {
		return false
	}

	for k, want := range s.Match {
		raw, ok := payload[k]
		if !ok {
			return false
		}

		var got string
		if json.Unmarshal(raw, &got) != nil {
			got = string(raw)
		}

		if !slices.Contains(want, got) {
			return false
		}
	}

	return true
}

// eventLine is the event on one line: #seq kind item N task T actor: text payload.
func eventLine(e *journal.Event) string {
	var b strings.Builder

	fmt.Fprintf(&b, "#%d %s", e.Seq, e.Kind)

	if e.Item != 0 {
		fmt.Fprintf(&b, " item %d", e.Item)
	}

	if e.Task != "" {
		fmt.Fprintf(&b, " task %s", e.Task)
	}

	if e.Actor != "" {
		fmt.Fprintf(&b, " %s", e.Actor)
	}

	b.WriteString(":")

	if e.Text != "" {
		fmt.Fprintf(&b, " %s", e.Text)
	}

	if p := string(e.Payload); p != "" && p != "{}" {
		fmt.Fprintf(&b, " %s", p)
	}

	return b.String()
}

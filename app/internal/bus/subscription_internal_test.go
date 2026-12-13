package bus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

const (
	testStart = int64(1_800_000_000)
	testDay   = int64(24 * 3600)
	watcher   = "renovator"
)

var errHandler = errors.New("handler broke")

// testSubs is a Subs on a fresh database whose clock is *now, with a handler `ok` and `flaky` that fails while *failing.
func testSubs(t *testing.T, now *int64, failing *bool) *Subs {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return &Subs{
		DB:  db,
		Now: func() time.Time { return time.Unix(*now, 0) },
		Handlers: map[string]Handler{
			"ok": func(context.Context, store.Querier, *journal.Event) error { return nil },
			"flaky": func(context.Context, store.Querier, *journal.Event) error {
				if *failing {
					return errHandler
				}

				return nil
			},
		},
	}
}

func subscribe(t *testing.T, b *Subs, s *Subscription) int64 {
	t.Helper()

	id, err := b.Subscribe(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func record(t *testing.T, b *Subs, at int64, kind, to string) {
	t.Helper()

	e := &journal.Event{At: at, Kind: kind, Actor: "steward", Payload: journal.JSON(map[string]string{"to": to})}
	if _, err := journal.Record(t.Context(), b.DB, e); err != nil {
		t.Fatal(err)
	}
}

func deliver(t *testing.T, b *Subs) {
	t.Helper()

	if err := b.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, b *Subs, id int64) Subscription {
	t.Helper()

	list, err := store.All(t.Context(), b.DB, scanSubscription, `SELECT `+subColumns+` FROM subscription WHERE id = ?`, id)
	if err != nil || len(list) != 1 {
		t.Fatalf("subscription %d: %v, %v", id, list, err)
	}

	return list[0]
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()

	var n int
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

func TestCandidatesQueryUsesIndexes(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	query, args := candidatesQuery(&journal.Event{Kind: "item.state", Item: 3, Task: "KEY-1"})

	rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()

	var plan strings.Builder

	for rows.Next() {
		var (
			id, parent, unused int
			detail             string
		)

		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}

		plan.WriteString(detail + "\n")
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	for _, index := range []string{"subscription_kind", "subscription_item", "subscription_task"} {
		if !strings.Contains(plan.String(), index) {
			t.Errorf("the plan does not use %s:\n%s", index, plan.String())
		}
	}
}

func TestSubscriptionClosedStates(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	fired := subscribe(t, b, &Subscription{Subscriber: SubscriberPatrol, Kind: "item.state", Text: "ok"})
	unsubscribed := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "step.done", Text: "x"})

	record(t, b, now, "item.state", "done")

	now += 10

	deliver(t, b)

	if err := b.Unsubscribe(t.Context(), watcher, unsubscribed); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64][2]string{
		fired: {subFired, "fired"}, unsubscribed: {subCancelled, "unsubscribed"},
	} {
		if s := load(t, b, id); s.State != want[0] || s.Reason != want[1] || s.ClosedAt != now {
			t.Errorf("subscription %d: state %s, reason %q, closed_at %d; want %s, %q, %d", id, s.State, s.Reason,
				s.ClosedAt, want[0], want[1], now)
		}
	}
}

func TestCancelAboutItemAndTask(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	onItem := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.state", Item: 5, Text: "x"})
	otherItem := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.state", Item: 6, Text: "x"})
	onTask := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.state", Task: "K-1", Text: "x"})
	otherTask := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.state", Task: "K-2", Text: "x"})

	res, err := b.DB.ExecContext(t.Context(), `INSERT INTO subscription (subscriber, kind, item, text, standing, fixed, created)
		VALUES (?, 'item.state', 5, 'x', 1, 1, 1)`, watcher)
	if err != nil {
		t.Fatal(err)
	}

	fixed, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	cancelOne(t, b, Topic{Item: 5}, ReasonItemDeleted)
	cancelOne(t, b, Topic{Task: "K-1"}, ReasonTaskPurged)

	wantSub(t, b, onItem, subCancelled, ReasonItemDeleted)
	wantSub(t, b, onTask, subCancelled, ReasonTaskPurged)

	for _, id := range []int64{otherItem, otherTask, fixed} {
		wantSub(t, b, id, subOpen, "")
	}
}

func cancelOne(t *testing.T, b *Subs, topic Topic, reason string) {
	t.Helper()

	if n, err := CancelAbout(t.Context(), b.DB, topic, reason, b.Now().Unix()); err != nil || n != 1 {
		t.Fatalf("cancelled %d about %+v, %v; want 1", n, topic, err)
	}
}

func wantSub(t *testing.T, b *Subs, id int64, state, reason string) {
	t.Helper()

	s := load(t, b, id)
	if s.State != state || s.Reason != reason || (state != subOpen && s.ClosedAt != b.Now().Unix()) {
		t.Errorf("subscription %d: state %s, reason %q, closed_at %d; want %s, %q", id, s.State, s.Reason, s.ClosedAt, state, reason)
	}
}

func TestDeliverClosesSettledItemSubscriptionAfterEvent(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	for id, state := range map[int]string{1: "done", 2: "working"} {
		_, err := b.DB.ExecContext(t.Context(),
			`INSERT INTO item (id, created, updated, category, origin, title, state) VALUES (?, 1, 1, 'bug', 'user', 'T', ?)`, id, state)
		if err != nil {
			t.Fatal(err)
		}
	}

	settled := subscribe(t, b, &Subscription{Subscriber: watcher, Item: 1, Text: "x", Standing: true})
	open := subscribe(t, b, &Subscription{Subscriber: watcher, Item: 2, Text: "x", Standing: true})

	for _, item := range []int64{1, 2} {
		e := &journal.Event{At: now, Kind: "item.state", Actor: "steward", Item: item, Payload: journal.JSON(map[string]string{"to": "done"})}
		if _, err := journal.Record(t.Context(), b.DB, e); err != nil {
			t.Fatal(err)
		}
	}

	deliver(t, b)

	wantSub(t, b, settled, subCancelled, ReasonItemSettled)
	wantSub(t, b, open, subOpen, "")

	for id, fired := range map[int64]int64{settled: 1, open: 1} {
		if s := load(t, b, id); s.FiredCount != fired {
			t.Errorf("subscription %d fired %d times; want %d", id, s.FiredCount, fired)
		}
	}
}

func TestPruneClosedByClosedAt(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	add := func(kind string, created, closedAt int64) int64 {
		res, err := b.DB.ExecContext(t.Context(), `INSERT INTO subscription (subscriber, kind, text, state, created, closed_at, reason)
			VALUES (?, ?, 'x', 'fired', ?, ?, 'fired')`, watcher, kind, created, closedAt)
		if err != nil {
			t.Fatal(err)
		}

		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	recent, stale := add("a", now-7*testDay, now), add("b", now-40*testDay, now-35*testDay)
	before := now - 30*testDay

	if n, err := StaleClosed(t.Context(), b.DB, before); err != nil || n != 1 {
		t.Fatalf("StaleClosed %d, %v; want 1", n, err)
	}

	if n, err := PruneClosed(t.Context(), b.DB, before); err != nil || n != 1 {
		t.Fatalf("PruneClosed %d, %v; want 1", n, err)
	}

	for id, want := range map[int64]int{recent: 1, stale: 0} {
		if n := countRows(t, b.DB, `SELECT count(*) FROM subscription WHERE id = ?`, id); n != want {
			t.Errorf("subscription %d: %d rows, want %d", id, n, want)
		}
	}
}

func TestSubscriptionExpires(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	byKind := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.state", Text: "x", ExpiresAt: now + 10})
	byTime := subscribe(t, b, &Subscription{Subscriber: watcher, At: now + 5, Text: "x", ExpiresAt: now + 10})

	record(t, b, now, "item.state", "done")

	now += 20

	deliver(t, b)

	for _, id := range []int64{byKind, byTime} {
		if s := load(t, b, id); s.State != subExpired || s.Reason != "expired" || s.ClosedAt != now || s.FiredCount != 0 {
			t.Errorf("subscription %d: %+v", id, s)
		}
	}

	if n := countRows(t, b.DB, `SELECT count(*) FROM delivery WHERE transport = 'queued'`); n != 0 {
		t.Errorf("%d queued deliveries of an expired subscription", n)
	}
}

// wakeRow is the one delivery subscription id caused, as `transport reason not_before closed_by`.
func wakeRow(t *testing.T, b *Subs, id int64) string {
	t.Helper()

	var row string
	if err := b.DB.QueryRowContext(t.Context(),
		`SELECT transport || ' ' || reason || ' ' || not_before || ' ' || closed_by FROM delivery WHERE cause_subscription = ?`, id).
		Scan(&row); err != nil {
		t.Fatal(err)
	}

	return row
}

func TestTimeSubscriptionWritesWakeRow(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)
	at := now + 60

	id := subscribe(t, b, &Subscription{Subscriber: watcher, At: at, Text: "look again"})

	var channel, recipient, sender, expects, body string

	var notBefore, causeEvent int64

	err := b.DB.QueryRowContext(t.Context(), `SELECT channel, recipient, sender, expects, body, not_before, cause_event FROM delivery
		WHERE cause_subscription = ?`, id).Scan(&channel, &recipient, &sender, &expects, &body, &notBefore, &causeEvent)
	if err != nil {
		t.Fatal(err)
	}

	if channel != ChannelRun || recipient != watcher || sender != SubAuthor || expects != string(ExpectsAck) || body != "look again" ||
		notBefore != at || causeEvent != 0 {
		t.Errorf("wake row: %s %s %s %s %q %d %d", channel, recipient, sender, expects, body, notBefore, causeEvent)
	}

	for when, want := range map[int64]int{at - 1: 0, at: 1} {
		list, merr := MessagesTo(t.Context(), b.DB, watcher, 10, true, when)
		if merr != nil || len(list) != want {
			t.Errorf("at %d: %d messages, %v; want %d", when, len(list), merr, want)
		}
	}

	now = at + 10

	deliver(t, b)

	if n := countRows(t, b.DB, `SELECT count(*) FROM event WHERE kind = 'timer'`); n != 0 {
		t.Errorf("%d timer events", n)
	}
}

func TestUnsubscribeCancelsWakeRow(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	unsubscribed := subscribe(t, b, &Subscription{Subscriber: watcher, At: now + 60, Text: "x"})
	cancelled := subscribe(t, b, &Subscription{Subscriber: watcher, At: now + 60, Text: "y"})
	taken := subscribe(t, b, &Subscription{Subscriber: watcher, At: now + 60, Text: "z"})

	if _, err := b.DB.ExecContext(t.Context(), `UPDATE delivery SET transport = 'delivered' WHERE cause_subscription = ?`, taken); err != nil {
		t.Fatal(err)
	}

	now += 10

	if err := b.Unsubscribe(t.Context(), watcher, unsubscribed); err != nil {
		t.Fatal(err)
	}

	if ok, err := CancelSubscription(t.Context(), b.DB, cancelled, now); err != nil || !ok {
		t.Fatalf("cancel: %v, %v", ok, err)
	}

	if err := b.Unsubscribe(t.Context(), watcher, taken); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64]string{
		unsubscribed: "read cancelled " + strconv.FormatInt(testStart+60, 10) + " " + watcher,
		cancelled:    "read cancelled " + strconv.FormatInt(testStart+60, 10) + " " + SubscriberPatrol,
		taken:        "delivered  " + strconv.FormatInt(testStart+60, 10) + " ",
	} {
		if got := wakeRow(t, b, id); got != want {
			t.Errorf("wake row of %d: %q, want %q", id, got, want)
		}
	}

	list, err := MessagesTo(t.Context(), b.DB, watcher, 10, true, now+3600)
	if err != nil || len(list) != 0 {
		t.Errorf("%d queued messages after the cancels, %v", len(list), err)
	}
}

func TestExpireCancelsQueuedWake(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	id := subscribe(t, b, &Subscription{Subscriber: watcher, At: now + 60, ExpiresAt: now + 120, Text: "x"})

	now += 130

	deliver(t, b)

	if s := load(t, b, id); s.State != subExpired {
		t.Errorf("state %s, want expired", s.State)
	}

	if got, want := wakeRow(t, b, id), "read cancelled "+strconv.FormatInt(testStart+60, 10)+" "+SubscriberPatrol; got != want {
		t.Errorf("wake row %q, want %q", got, want)
	}
}

func TestWokenSubscriptionCloses(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	waiting := subscribe(t, b, &Subscription{Subscriber: watcher, At: now + 60, Text: "a"})
	taken := subscribe(t, b, &Subscription{Subscriber: watcher, At: now + 60, Text: "b"})
	paged := subscribe(t, b, &Subscription{Subscriber: watcher, At: now + 60, Text: "c"})

	now += 70

	deliver(t, b)

	if s := load(t, b, waiting); s.State != subOpen {
		t.Errorf("a due wake row nobody took closed its subscription: %s", s.State)
	}

	if _, err := b.DB.ExecContext(t.Context(), `UPDATE delivery SET transport = 'delivered' WHERE cause_subscription = ?`, taken); err != nil {
		t.Fatal(err)
	}

	row, err := store.One(t.Context(), b.DB, scanOne[int64], `SELECT id FROM delivery WHERE cause_subscription = ?`, paged)
	if err != nil {
		t.Fatal(err)
	}

	if ok, cerr := Cancel(t.Context(), b.DB, row, SubscriberUser, now); cerr != nil || !ok {
		t.Fatalf("cancel row: %v, %v", ok, cerr)
	}

	now += 10

	deliver(t, b)

	if s := load(t, b, taken); s.State != subFired || s.Reason != "fired" || s.FiredCount != 1 || s.LastFiredAt != now || s.ClosedAt != now {
		t.Errorf("taken: %+v", s)
	}

	if s := load(t, b, paged); s.State != subCancelled || s.Reason != "cancelled" || s.FiredCount != 0 || s.ClosedAt != now {
		t.Errorf("cancelled on the page: %+v", s)
	}

	if s := load(t, b, waiting); s.State != subOpen {
		t.Errorf("still queued: %s", s.State)
	}

	if n := countRows(t, b.DB, `SELECT count(*) FROM event WHERE kind = 'timer'`); n != 0 {
		t.Errorf("%d timer events", n)
	}
}

func TestPatrolTimeSubscriptionRefused(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	s := Subscription{Subscriber: SubscriberPatrol, At: now + 60, Text: "ok"}
	if _, err := b.Subscribe(t.Context(), &s); !errors.Is(err, ErrSubscription) {
		t.Errorf("err = %v, want ErrSubscription", err)
	}
}

func TestSubscriptionFailsAfterLimit(t *testing.T) {
	t.Parallel()

	now, failing := testStart, true
	b := testSubs(t, &now, &failing)

	var failed []Subscription

	b.FailLimit = 3
	b.OnFailed = func(_ context.Context, s *Subscription) { failed = append(failed, *s) }

	id := subscribe(t, b, &Subscription{Subscriber: SubscriberPatrol, Kind: "item.state", Standing: true, Text: "flaky"})

	record(t, b, now, "item.state", "done")

	prune := func() {
		t.Helper()

		_, err := journal.Prune(t.Context(), b.DB, time.Unix(now, 0).Add(journal.HistoryKeep+time.Hour), journal.HistoryKeep,
			journal.HistoryKeep, Unpassed)
		if err != nil {
			t.Fatal(err)
		}
	}

	for want := 1; want <= 2; want++ {
		if err := b.Deliver(t.Context()); err == nil {
			t.Fatalf("pass %d: no error from a failing handler", want)
		}

		if s := load(t, b, id); s.State != subOpen || s.Failures != want || !strings.Contains(s.Reason, errHandler.Error()) {
			t.Fatalf("pass %d: %+v", want, s)
		}
	}

	prune()

	if n := countRows(t, b.DB, `SELECT count(*) FROM event WHERE kind = 'item.state'`); n != 1 {
		t.Fatalf("an open failing subscription left %d of its events, want 1", n)
	}

	if err := b.Deliver(t.Context()); err == nil {
		t.Fatal("no error from the failing pass")
	}

	if s := load(t, b, id); s.State != subFailed || s.Failures != 3 || s.ClosedAt != now {
		t.Fatalf("after the limit: %+v", s)
	}

	if len(failed) != 1 || failed[0].ID != id || !strings.Contains(failed[0].Reason, errHandler.Error()) {
		t.Fatalf("OnFailed heard %+v, want the subscription once", failed)
	}

	record(t, b, now, "step.done", "later")
	deliver(t, b)

	if len(failed) != 1 {
		t.Errorf("OnFailed heard %d times, want 1", len(failed))
	}

	prune()

	if n := countRows(t, b.DB, `SELECT count(*) FROM event WHERE kind = 'item.state'`); n != 0 {
		t.Errorf("a failed subscription still holds %d events", n)
	}
}

func TestRetryAndCancelSubscription(t *testing.T) {
	t.Parallel()

	now, failing := testStart, true
	b := testSubs(t, &now, &failing)
	b.FailLimit = 1

	retried := subscribe(t, b, &Subscription{Subscriber: SubscriberPatrol, Kind: "item.state", Standing: true, Text: "flaky"})
	cancelled := subscribe(t, b, &Subscription{Subscriber: SubscriberPatrol, Kind: "step.done", Standing: true, Text: "flaky"})

	record(t, b, now, "item.state", "a")
	record(t, b, now, "step.done", "b")

	if err := b.Deliver(t.Context()); err == nil {
		t.Fatal("no error from a failing handler")
	}

	list, err := FailedSubscriptions(t.Context(), b.DB)
	if err != nil || len(list) != 2 || list[0].ID != retried || list[1].ID != cancelled {
		t.Fatalf("failed subscriptions %+v, %v; want both, oldest first", list, err)
	}

	retry := func(id int64) bool {
		ok, rerr := RetrySubscription(t.Context(), b.DB, id)
		if rerr != nil {
			t.Fatal(rerr)
		}

		return ok
	}
	cancel := func(id int64) bool {
		ok, cerr := CancelSubscription(t.Context(), b.DB, id, now)
		if cerr != nil {
			t.Fatal(cerr)
		}

		return ok
	}

	if !retry(retried) {
		t.Fatal("retry of a failed subscription refused")
	}

	if s := load(t, b, retried); s.State != subOpen || s.Failures != 0 || s.Reason != "" || s.ClosedAt != 0 {
		t.Errorf("retried subscription %+v; want it open with no failures", s)
	}

	if !cancel(cancelled) {
		t.Fatal("cancel of a failed subscription refused")
	}

	if s := load(t, b, cancelled); s.State != subCancelled || s.Reason != "cancelled" || s.ClosedAt != now {
		t.Errorf("cancelled subscription %+v", s)
	}

	if retry(retried) || retry(cancelled) || cancel(cancelled) {
		t.Error("retry of an open row or retry or cancel of a cancelled one went through; want a no-op")
	}
}

func TestCancelOpenSubscription(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	open := subscribe(t, b, &Subscription{Subscriber: SubscriberPatrol, Kind: "item.state", Standing: true, Text: "flaky"})
	fixed := subscribe(t, b, &Subscription{Subscriber: SubscriberPatrol, Kind: "step.done", Standing: true, Text: "flaky"})

	if _, err := b.DB.ExecContext(t.Context(), `UPDATE subscription SET fixed = 1 WHERE id = ?`, fixed); err != nil {
		t.Fatal(err)
	}

	if ok, err := CancelSubscription(t.Context(), b.DB, open, now); err != nil || !ok {
		t.Fatalf("cancel of an open subscription: %v, %v", ok, err)
	}

	if s := load(t, b, open); s.State != subCancelled || s.Reason != "cancelled" || s.ClosedAt != now {
		t.Errorf("cancelled subscription %+v", s)
	}

	if ok, err := CancelSubscription(t.Context(), b.DB, fixed, now); err != nil || ok {
		t.Errorf("cancel of a fixed subscription: %v, %v; want a no-op", ok, err)
	}
}

func TestListSubscriptionsRecent(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	if _, err := b.DB.ExecContext(t.Context(), `DELETE FROM subscription`); err != nil {
		t.Fatal(err)
	}

	if _, err := b.DB.ExecContext(t.Context(), `INSERT INTO subscription (id, subscriber, kind, text, state, created, closed_at) VALUES
		(1, 'a', 'k', 't', 'open', 1, 0), (2, 'a', 'k', 't', 'failed', 1, 10), (3, 'a', 'k', 't', 'cancelled', 1, 90),
		(4, 'a', 'k', 't', 'expired', 1, 10)`); err != nil {
		t.Fatal(err)
	}

	list, err := ListSubscriptions(t.Context(), b.DB, 50)
	if err != nil || len(list) != 3 || list[0].ID != 3 || list[1].ID != 2 || list[2].ID != 1 {
		t.Errorf("subscriptions %+v, %v; want 3, 2, 1: the recent, the failed and the open one, newest first", list, err)
	}
}

func TestSubscriptionFailuresResetOnSuccess(t *testing.T) {
	t.Parallel()

	now, failing := testStart, true
	b := testSubs(t, &now, &failing)
	b.FailLimit = 2

	id := subscribe(t, b, &Subscription{Subscriber: SubscriberPatrol, Kind: "item.state", Standing: true, Text: "flaky"})

	record(t, b, now, "item.state", "a")

	if err := b.Deliver(t.Context()); err == nil {
		t.Fatal("no error from a failing handler")
	}

	if s := load(t, b, id); s.Failures != 1 {
		t.Fatalf("failures %d, want 1", s.Failures)
	}

	failing = false

	deliver(t, b)

	if s := load(t, b, id); s.Failures != 0 || s.FiredCount != 1 {
		t.Fatalf("after a success: failures %d, fired %d; want 0 and 1", s.Failures, s.FiredCount)
	}

	failing = true

	record(t, b, now, "item.state", "b")

	if err := b.Deliver(t.Context()); err == nil {
		t.Fatal("no error from a failing handler")
	}

	if s := load(t, b, id); s.State != subOpen || s.Failures != 1 {
		t.Fatalf("a failure after a success: %+v", s)
	}
}

func TestSubscriptionKindGlob(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.*", Standing: true, Text: "glob"})

	for _, kind := range []string{"step.done", "itemx.state", "item.state", "item.step.done"} {
		record(t, b, now, kind, kind)
	}

	deliver(t, b)

	got, err := store.All(t.Context(), b.DB, func(sc store.Scanner) (string, error) {
		var body string

		err := sc.Scan(&body)

		return strings.Fields(strings.SplitN(body, "\n", 2)[1])[1], err
	}, `SELECT body FROM delivery ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}

	if fmt.Sprint(got) != "[item.state item.step.done]" {
		t.Errorf("a glob `item.*` received %v", got)
	}

	for _, kind := range []string{"*", "item*", ".*", "a.*.b", "item.*x", "*.state"} {
		s := Subscription{Subscriber: watcher, Kind: kind, Text: "x"}
		if _, err = b.Subscribe(t.Context(), &s); !errors.Is(err, ErrSubscription) {
			t.Errorf("kind %q: err = %v, want ErrSubscription", kind, err)
		}
	}
}

func TestSubscribeRefusesUnpublishedKind(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)
	sub := func(kind, key string) *Subscription {
		return &Subscription{Subscriber: watcher, Kind: kind, Match: map[string][]string{key: {"x"}}, Text: "x"}
	}

	subscribe(t, b, sub("nothing.happened", "any"))

	b.Published = func(kind string) ([]string, bool) {
		if kind == "item.state" {
			return []string{"to"}, true
		}

		return nil, kind == "step.ended"
	}

	for _, s := range []*Subscription{sub("nothing.happened", "any"), sub("item.state", "from")} {
		if _, err := b.Subscribe(t.Context(), s); !errors.Is(err, ErrSubscription) || !strings.Contains(err.Error(), s.Kind) {
			t.Errorf("kind %q match %v: err = %v, want ErrSubscription naming the kind", s.Kind, s.Match, err)
		}
	}

	subscribe(t, b, sub("item.state", "to"))
	subscribe(t, b, sub("step.ended", "any"))
}

func TestSubscribeRefusesSay(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	for _, kind := range []string{"say", "say.*", "say.sent"} {
		s := Subscription{Subscriber: watcher, Kind: kind, Standing: true, Text: "x"}
		if _, err := b.Subscribe(t.Context(), &s); !errors.Is(err, ErrSubscription) {
			t.Errorf("kind %q: err = %v, want ErrSubscription", kind, err)
		}
	}
}

func TestCheckAllowsSayReadWithMessageMatch(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"say.read", "say.answered"} {
		s := Subscription{Subscriber: watcher, Kind: kind, Match: map[string][]string{"message": {"7"}}, Text: "x"}
		if err := s.Check(); err != nil {
			t.Errorf("kind %q with a message match: %v", kind, err)
		}
	}
}

func TestCheckRefusesSayWithoutMessageMatch(t *testing.T) {
	t.Parallel()

	ids := map[string][]string{"message": {"7"}}
	cases := []struct {
		kind  string
		match map[string][]string
	}{
		{"say.read", nil},
		{"say.answered", nil},
		{"say.read", map[string][]string{"channel": {"note"}}},
		{"say.read", map[string][]string{"message": nil}},
		{"say.read", map[string][]string{"message": {"x"}}},
		{"say.queued", nil},
		{"say.queued", ids},
		{"say.*", ids},
		{"say", ids},
	}

	for _, c := range cases {
		s := Subscription{Subscriber: watcher, Kind: c.kind, Match: c.match, Text: "x"}
		if err := s.Check(); !errors.Is(err, ErrSubscription) {
			t.Errorf("kind %q match %v: err = %v, want ErrSubscription", c.kind, c.match, err)
		}
	}
}

func TestSayReadSubscriptionFiresOnce(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	send := func() int64 {
		t.Helper()

		id, err := Insert(t.Context(), b.DB, &Row{At: now, Channel: ChannelNote, Recipient: SubscriberUser, Sender: watcher,
			Blocks: TextBlocks("b"), Expects: ExpectsAnswer, Transport: TransportDelivered})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}
	read := func(id int64) {
		t.Helper()

		if _, err := (UserInbox{}).Read(t.Context(), b.DB, []int64{id}, now); err != nil {
			t.Fatal(err)
		}

		deliver(t, b)
	}
	heard := func() int {
		return countRows(t, b.DB, `SELECT count(*) FROM delivery WHERE recipient = ? AND sender = ?`, watcher, SubAuthor)
	}

	mine, other := send(), send()
	id := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "say.read", Text: "x",
		Match: map[string][]string{"message": {strconv.FormatInt(mine, 10)}}})

	read(other)

	if n := heard(); n != 0 {
		t.Fatalf("heard %d times of another message's read; want 0", n)
	}

	read(mine)

	if n, s := heard(), load(t, b, id); n != 1 || s.State != subFired {
		t.Fatalf("heard %d times, state %s; want once, fired", n, s.State)
	}

	read(mine)

	if n := heard(); n != 1 {
		t.Errorf("heard %d times after a second pass; want once", n)
	}
}

func TestSubscriptionFiredCount(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	id := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.state", Standing: true, Text: "x"})

	step := func(to string, wantCount, wantAt int64) {
		t.Helper()

		now += 60

		record(t, b, now, "item.state", to)
		deliver(t, b)

		if s := load(t, b, id); s.FiredCount != wantCount || s.LastFiredAt != wantAt || s.State != subOpen {
			t.Fatalf("after %s: fired %d at %d, state %s; want %d at %d", to, s.FiredCount, s.LastFiredAt, s.State, wantCount, wantAt)
		}
	}

	step("a", 1, testStart+60)
	step("a", 1, testStart+60)
	step("b", 2, testStart+180)
}

func TestDeliveryNamesItsSubscription(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	id := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.state", Text: "x"})

	record(t, b, now, "item.state", "done")
	deliver(t, b)

	var cause, event, seq int64

	err := b.DB.QueryRowContext(t.Context(), `SELECT cause_subscription, cause_event FROM delivery WHERE recipient = ?`, watcher).
		Scan(&cause, &event)
	if err != nil {
		t.Fatal(err)
	}

	if err = b.DB.QueryRowContext(t.Context(), `SELECT max(seq) FROM event WHERE kind = 'item.state'`).Scan(&seq); err != nil {
		t.Fatal(err)
	}

	if cause != id || event != seq {
		t.Errorf("cause_subscription %d and cause_event %d, want %d and %d", cause, event, id, seq)
	}
}

func TestNotifyMechanicExpectsAnswer(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	subscribe(t, b, &Subscription{Subscriber: "mechanic", Kind: errorEventKind, Text: "x"})
	subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "job.failed", Text: "x"})

	record(t, b, now, errorEventKind, "boom")
	record(t, b, now, "job.failed", "boom")
	deliver(t, b)

	for recipient, want := range map[string]string{"mechanic": "answer", watcher: "ack"} {
		var got string
		if err := b.DB.QueryRowContext(t.Context(), `SELECT expects FROM delivery WHERE recipient = ?`, recipient).Scan(&got); err != nil {
			t.Fatal(err)
		}

		if got != want {
			t.Errorf("message to %s expects %s; want %s", recipient, got, want)
		}
	}
}

func TestNotifyQuietIsReadOnly(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "job.failed", Text: "quiet", Quiet: true})
	subscribe(t, b, &Subscription{Subscriber: "mechanic", Kind: "job.failed", Text: "loud"})

	record(t, b, now, "job.failed", "boom")
	deliver(t, b)

	for recipient, want := range map[string]string{watcher: "none", "mechanic": "ack"} {
		var got string
		if err := b.DB.QueryRowContext(t.Context(), `SELECT expects FROM delivery WHERE recipient = ?`, recipient).Scan(&got); err != nil {
			t.Fatal(err)
		}

		if got != want {
			t.Errorf("message to %s expects %s; want %s", recipient, got, want)
		}
	}
}

// patrolRow is the one fixed `patrol` subscription to item.state.
func patrolRow(t *testing.T, b *Subs) Subscription {
	t.Helper()

	list, err := store.All(t.Context(), b.DB, scanSubscription,
		`SELECT `+subColumns+` FROM subscription WHERE subscriber = ? AND kind = 'item.state' AND fixed = 1`, SubscriberPatrol)
	if err != nil || len(list) != 1 {
		t.Fatalf("fixed patrol subscription to item.state: %v, %v", list, err)
	}

	return list[0]
}

func seed(t *testing.T, b *Subs, subs ...PatrolSub) {
	t.Helper()

	if err := b.SeedPatrol(t.Context(), subs); err != nil {
		t.Fatal(err)
	}
}

func TestSeedPatrolIdempotent(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)
	sub := PatrolSub{Handler: "ok", Kind: "item.state", Match: map[string][]string{"to": {"landed"}}}

	seed(t, b, sub)

	first := patrolRow(t, b)
	if !first.Fixed || !first.Standing || first.State != subOpen || first.Text != "ok" {
		t.Fatalf("seeded row %+v, want a fixed open standing one naming the handler", first)
	}

	record(t, b, now, "item.state", "working")

	sub.Match = map[string][]string{"to": {"landed", "done"}}
	seed(t, b, sub)

	again := patrolRow(t, b)
	if again.ID != first.ID || again.Seq != first.Seq || len(again.Match["to"]) != 2 {
		t.Errorf("reseeded row %+v, want the same row and cursor with the new match", again)
	}

	if n := countRows(t, b.DB, `SELECT count(*) FROM subscription WHERE subscriber = ?`, SubscriberPatrol); n != 1 {
		t.Errorf("%d patrol rows, want 1", n)
	}

	record(t, b, now, "item.state", "landed")
	seed(t, b, sub)
	deliver(t, b)

	if row := patrolRow(t, b); row.FiredCount != 1 {
		t.Errorf("fired %d times, want the land made before the reseed delivered once", row.FiredCount)
	}
}

// wantReopened expects the item.state subscription open, clean and at the journal's end.
func wantReopened(t *testing.T, b *Subs) {
	t.Helper()

	last, err := journal.Last(t.Context(), b.DB)
	if err != nil {
		t.Fatal(err)
	}

	row := patrolRow(t, b)
	if row.State != subOpen || row.Failures != 0 || row.Reason != "" || row.ClosedAt != 0 || row.Seq != last {
		t.Errorf("reopened row %+v, want open, clean, at the journal end %d", row, last)
	}
}

func TestSeedPatrolDropsUndeclaredAndReopensFailed(t *testing.T) {
	t.Parallel()

	now, failing := testStart, true
	b := testSubs(t, &now, &failing)
	b.FailLimit = 1

	failed := 0
	b.OnFailed = func(context.Context, *Subscription) { failed++ }

	flaky := PatrolSub{Handler: "flaky", Kind: "item.state"}
	seed(t, b, flaky, PatrolSub{Handler: "ok", Kind: "step.ended"})
	record(t, b, now, "item.state", "landed")

	if err := b.Deliver(t.Context()); err == nil || patrolRow(t, b).State != subFailed || failed != 1 {
		t.Fatalf("deliver %v, failed calls %d, want a failed subscription reported once", err, failed)
	}

	record(t, b, now, "item.state", "done")
	deliver(t, b)

	if failed != 1 {
		t.Errorf("a failed subscription ran again: %d failed calls", failed)
	}

	seed(t, b, flaky)
	wantReopened(t, b)

	if n := countRows(t, b.DB, `SELECT count(*) FROM subscription WHERE kind = 'step.ended' AND fixed = 1`); n != 0 {
		t.Errorf("%d rows of the undeclared kind, want none", n)
	}
}

func TestSeedPatrolRefusesUnknownHandler(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	if err := b.SeedPatrol(t.Context(), []PatrolSub{{Handler: "missing", Kind: "item.state"}}); !errors.Is(err, ErrSubscription) {
		t.Errorf("got %v, want ErrSubscription", err)
	}
}

func TestPatrolSubscriptionHearsOwnEvents(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)

	var heard []string

	b.Handlers["hear"] = func(_ context.Context, _ store.Querier, e *journal.Event) error {
		heard = append(heard, e.Actor)

		return nil
	}

	if err := b.SeedPatrol(t.Context(), []PatrolSub{{Handler: "hear", Kind: "item.state"}}); err != nil {
		t.Fatal(err)
	}

	agent := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: "item.state", Text: "watch", Standing: true})

	for _, actor := range []string{SubscriberPatrol, watcher} {
		e := &journal.Event{At: now, Kind: "item.state", Actor: actor, Payload: journal.JSON(map[string]string{"to": actor})}
		if _, err := journal.Record(t.Context(), b.DB, e); err != nil {
			t.Fatal(err)
		}
	}

	deliver(t, b)

	if len(heard) != 2 {
		t.Errorf("patrol heard %v, want both events, its own included", heard)
	}

	if got := load(t, b, agent); got.FiredCount != 1 {
		t.Errorf("the agent was told %d times, want 1: its own event is skipped", got.FiredCount)
	}
}

func TestRunDoneOwnRuns(t *testing.T) {
	t.Parallel()

	now, failing := testStart, false
	b := testSubs(t, &now, &failing)
	id := subscribe(t, b, &Subscription{Subscriber: watcher, Kind: EventRunDone, Text: "watch", Standing: true,
		Match: map[string][]string{"sender": {watcher}}})

	for _, run := range []struct{ agent, kind, sender string }{
		{watcher, "message", watcher}, {watcher, KindDeep, watcher}, {"keeper", "message", watcher}, {"keeper", KindDeep, "user"},
	} {
		e := &journal.Event{At: now, Kind: EventRunDone, Actor: SubscriberPatrol,
			Payload: journal.JSON(map[string]string{"agent": run.agent, "kind": run.kind, "sender": run.sender})}
		if _, err := journal.Record(t.Context(), b.DB, e); err != nil {
			t.Fatal(err)
		}
	}

	deliver(t, b)

	if got := load(t, b, id); got.FiredCount != 2 {
		t.Errorf("fired %d times, want 2: the own deep run and the other agent's run", got.FiredCount)
	}

	if n := countRows(t, b.DB, `SELECT count(*) FROM delivery WHERE recipient = ? AND body LIKE '%"agent":"renovator","kind":"message"%'`,
		watcher); n != 0 {
		t.Errorf("%d messages about the own message run", n)
	}
}

package dashboard

import (
	"reflect"
	"testing"
	"time"

	"patrol/internal/web"
)

func TestSubscriptionsCarryFields(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	if _, err := db.ExecContext(t.Context(), `DELETE FROM subscription`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(t.Context(), `INSERT INTO subscription
		(id, subscriber, kind, item, task, match, delay, at, text, standing, state, due, created, expires_at)
		VALUES (1, 'steward', 'item.state', 9, 'K-1', '{"state":["done","wontfix"]}', 300, 0, 'Settled; update the plan.', 1, 'open',
			500, 100, 9000)`); err != nil {
		t.Fatal(err)
	}

	rows, err := SubscriptionLog{DB: db, Now: func() time.Time { return time.Unix(1000, 0) }}.Subscriptions(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []web.SubscriptionRow{{ID: 1, Subscriber: "steward", Filter: "item.state item 9 task K-1 state=done|wontfix delay 5m0s",
		State: "open", Standing: true, Created: 100, Kind: "item.state", Item: 9, Task: "K-1",
		Match: map[string][]string{"state": {"done", "wontfix"}}, Delay: "5m0s", Due: 500, ExpiresAt: 9000,
		Text: "Settled; update the plan."}}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows %+v, want %+v", rows, want)
	}
}

func TestSubscriptionsFirings(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	ctx := t.Context()

	for _, q := range []string{
		`DELETE FROM subscription`,
		`INSERT INTO subscription (id, subscriber, kind, text, state, created) VALUES
			(1, 'steward', 'job.failed', 't', 'open', 100), (2, 'foreman', 'job.failed', 't', 'open', 100)`,
		`INSERT INTO item (id, created, updated, kind, category, origin, repo, title) VALUES (7, 1, 1, 'review', '', 'user', 'r', 't')`,
		`INSERT INTO event (seq, at, kind, actor, item, task) VALUES (900, 99000, 'job.failed', 'patrol', 7, 'K-1')`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 25)
			INSERT INTO delivery (id, at, channel, recipient, sender, body, transport, kind, reason, cause_event, cause_subscription)
			SELECT i, 1000 + i, 'run', 'steward', 'subscription', 'b', 'delivered', 'message', '', CASE WHEN i = 25 THEN 900 ELSE 0 END, 1
			FROM n`,
		`INSERT INTO delivery (id, at, channel, recipient, sender, body, transport, kind, reason, cause_subscription)
			VALUES (30, 1030, 'run', 'steward', 'subscription', 'b', 'read', 'message', 'cancelled', 1)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := SubscriptionLog{DB: db, Now: func() time.Time { return time.Unix(1000, 0) }}.Subscriptions(ctx)
	if err != nil {
		t.Fatal(err)
	}

	byID := map[int64][]web.SubscriptionFiring{}
	for i := range rows {
		byID[rows[i].ID] = rows[i].Firings
	}

	got := byID[1]
	ids := make([]int64, len(got))

	for i := range got {
		ids[i] = got[i].Delivery
	}

	wantIDs := []int64{30}
	for id := int64(25); id >= 7; id-- {
		wantIDs = append(wantIDs, id)
	}

	if !reflect.DeepEqual(ids, wantIDs) {
		t.Fatalf("firings %v, want the newest 20, newest first: %v", ids, wantIDs)
	}

	event := &web.DeliveryCause{Kind: "event", ID: 900, Label: "job.failed", Item: 7, ItemKind: "review", Task: "K-1"}

	first := []web.SubscriptionFiring{{Delivery: 30, At: 1030, State: "cancelled"},
		{Delivery: 25, At: 1025, State: "delivered", Event: event}}
	if !reflect.DeepEqual(got[:2], first) {
		t.Errorf("first firings %+v, want %+v", got[:2], first)
	}

	if len(byID[2]) != 0 {
		t.Errorf("subscription 2 firings %v, want none", byID[2])
	}
}

func TestSubscriptionRowsFilterText(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	if _, err := db.ExecContext(t.Context(), `DELETE FROM subscription`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(t.Context(), `INSERT INTO subscription
		(id, subscriber, kind, item, task, match, delay, at, text, standing, state, created, closed_at, reason, fired_count, failures)
		VALUES
		(1, 'steward', 'job.failed', 0, '', '{}', 0, 0, 't', 1, 'open', 100, 0, '', 3, 0),
		(2, 'foreman', '', 9, 'K-1', '{}', 0, 0, 't', 0, 'open', 100, 0, '', 0, 0),
		(3, 'bob', 'say', 0, '', '{"to":["a","b"]}', 300, 0, 't', 0, 'failed', 100, 99000, 'boom', 1, 4),
		(4, 'user', '', 0, '', '{}', 0, 5000, 't', 0, 'open', 100, 0, '', 0, 0),
		(5, 'bob', 'say', 0, '', '{}', 0, 0, 't', 0, 'cancelled', 100, 99000, 'cancelled', 0, 0),
		(6, 'bob', 'say', 0, '', '{}', 0, 0, 't', 0, 'cancelled', 100, 50, 'cancelled', 0, 0)`); err != nil {
		t.Fatal(err)
	}

	rows, err := SubscriptionLog{DB: db, Now: func() time.Time { return time.Unix(100000, 0) }}.Subscriptions(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := []struct {
		id     int64
		filter string
	}{{5, "say"}, {4, "at 1970-01-01T01:23:20Z"}, {3, "say to=a|b delay 5m0s"}, {2, "item 9 task K-1"}, {1, "job.failed"}}

	if len(rows) != len(want) {
		t.Fatalf("%d rows, want %d (the old closed one left out)", len(rows), len(want))
	}

	for i, w := range want {
		if rows[i].ID != w.id || rows[i].Filter != w.filter {
			t.Errorf("row %d: id %d filter %q, want %d %q", i, rows[i].ID, rows[i].Filter, w.id, w.filter)
		}
	}

	if r := rows[2]; r.State != "failed" || r.Reason != "boom" || r.Failures != 4 || r.FiredCount != 1 || r.ClosedAt != 99000 {
		t.Errorf("failed row %+v", r)
	}

	if r := rows[4]; !r.Standing || r.FiredCount != 3 {
		t.Errorf("standing row %+v", r)
	}
}

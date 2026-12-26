package dashboard

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/web"
)

func deliveryDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return db
}

func putDelivery(t *testing.T, db *sql.DB, recipient, transport string, attempts int) int64 {
	t.Helper()

	res, err := db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, attempts)
		VALUES (100, 'session', ?, 's', 'b', ?, ?)`, recipient, transport, attempts)
	if err != nil {
		t.Fatal(err)
	}

	id, _ := res.LastInsertId()

	return id
}

func recipients(rows []web.DeliveryRow) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Recipient
	}

	return out
}

func listDeliveries(t *testing.T, db *sql.DB, member string) []web.DeliveryRow {
	t.Helper()

	return filterDeliveries(t, db, &web.DeliveryFilter{Member: member})
}

func filterDeliveries(t *testing.T, db *sql.DB, f *web.DeliveryFilter) []web.DeliveryRow {
	t.Helper()

	log := DeliveryLog{DB: db, Limit: 3, Now: func() time.Time { return time.Unix(100000, 0) }}

	rows, err := log.Deliveries(t.Context(), *f)
	if err != nil {
		t.Fatal(err)
	}

	return rows
}

func TestLiveDeliveriesSkipsUser(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	putDelivery(t, db, "steward", "delivered", 3)
	putDelivery(t, db, "user", "queued", 0)
	putDelivery(t, db, "foreman", "read", 0)
	putDelivery(t, db, "inspector", "failed", 0)
	putDelivery(t, db, "DEMO-1", "queued", 1)

	rows, err := DeliveryLog{DB: db, Limit: 3}.LiveDeliveries(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if got := recipients(rows); !reflect.DeepEqual(got, []string{"steward", "DEMO-1"}) {
		t.Fatalf("recipients %v, want steward then DEMO-1", got)
	}

	if !rows[0].Stuck || rows[1].Stuck {
		t.Errorf("stuck %v %v, want the one at the limit only", rows[0].Stuck, rows[1].Stuck)
	}

	for i := range rows {
		if len(rows[i].History) != 0 {
			t.Errorf("history %+v on a board delivery", rows[i].History)
		}
	}
}

func TestLiveDeliveriesSkipsFutureNotBefore(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	if _, err := db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, not_before) VALUES
		(100, 'run', 'later', 's', 'b', 'queued', 9999999999),
		(100, 'run', 'unbound', 's', 'b', 'queued', 9223372036854775807),
		(100, 'run', 'due', 's', 'b', 'queued', 50)`); err != nil {
		t.Fatal(err)
	}

	rows, err := DeliveryLog{DB: db, Limit: 3}.LiveDeliveries(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if got := recipients(rows); !reflect.DeepEqual(got, []string{"due"}) {
		t.Errorf("recipients %v, want only the due one", got)
	}
}

func TestLiveDeliveriesRecentResult(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	now := time.Unix(100000, 0)

	if _, err := db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, reason, read_at, failed_at) VALUES
		(100, 'run', 'read-new', 's', 'b', 'read', '', 99990, 0),
		(100, 'run', 'failed-new', 's', 'b', 'failed', '', 0, 99980),
		(100, 'run', 'read-old', 's', 'b', 'read', '', 99900, 0),
		(100, 'run', 'cancelled', 's', 'b', 'read', 'cancelled', 99990, 0)`); err != nil {
		t.Fatal(err)
	}

	rows, err := DeliveryLog{DB: db, Limit: 3, Now: func() time.Time { return now }}.LiveDeliveries(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if got := recipients(rows); !reflect.DeepEqual(got, []string{"read-new", "failed-new"}) {
		t.Fatalf("recipients %v, want the two recent results", got)
	}

	if rows[0].Ended != 99990 || rows[1].Ended != 99980 {
		t.Errorf("ended %d %d, want 99990 99980", rows[0].Ended, rows[1].Ended)
	}
}

func TestDeliveriesHeld(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	putDelivery(t, db, "steward", "queued", 0)

	log := DeliveryLog{DB: db, Limit: 3, Held: func(_ context.Context, o *bus.OpenRow) string { return o.Recipient + " waits" }}

	all, err := log.Deliveries(t.Context(), web.DeliveryFilter{})
	if err != nil {
		t.Fatal(err)
	}

	live, err := log.LiveDeliveries(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for _, rows := range [][]web.DeliveryRow{all, live} {
		if len(rows) != 1 || rows[0].Held != "steward waits" {
			t.Errorf("rows %+v, want the one held", rows)
		}
	}
}

func TestDeliveriesOpenOnly(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	for _, transport := range []string{"queued", "delivered", "read", "failed"} {
		putDelivery(t, db, transport, transport, 0)
	}

	got := recipients(listDeliveries(t, db, ""))
	if want := []string{"queued", "delivered"}; !reflect.DeepEqual(got, want) {
		t.Errorf("open deliveries %v, want %v", got, want)
	}

	if rows := listDeliveries(t, db, "nobody"); rows == nil || len(rows) != 0 {
		t.Errorf("rows %v for nobody, want an empty list", rows)
	}
}

func TestDeliveriesSkipSettledConversations(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, kind,
		conversation, item, task) VALUES
		(100, 'note', 'answered', 'steward', 'b', 'delivered', 'action', 'answered', 7, ''),
		(100, 'note', 'closed', 'K-1', 'b', 'delivered', 'question', 'closed', 0, 'K-1'),
		(100, 'note', 'open', 'K-2', 'b', 'delivered', 'question', 'open', 0, 'K-2')`); err != nil {
		t.Fatal(err)
	}

	if got := recipients(listDeliveries(t, db, "")); !reflect.DeepEqual(got, []string{"open"}) {
		t.Errorf("deliveries %v, want only the open question", got)
	}
}

func TestDeliveryRowCarriesNotBefore(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	if _, err := db.ExecContext(t.Context(), `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport, attempts, not_before)
		VALUES (1, 100, 'run', 'keeper', 'user', 'm', 'queued', 0, 5000)`); err != nil {
		t.Fatal(err)
	}

	rows := listDeliveries(t, db, "")
	if len(rows) != 1 || rows[0].NotBefore != 5000 {
		t.Fatalf("rows %+v, want one with NotBefore 5000", rows)
	}
}

// History is the row's own times, with no journal line read.
func TestDeliveryHistoryFromRow(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `DELETE FROM event`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport, attempts,
		delivered_at, read_at, answered_at, closed_at, failed_at) VALUES
		(1, 100, 'session', 'r', 's', 'b', 'delivered', 2, 150, 160, 0, 0, 0),
		(2, 200, 'note', 'user', 'a', 'n', 'delivered', 0, 0, 0, 0, 0, 0),
		(3, 300, 'run', 'keeper', 'user', 'm', 'queued', 1, 0, 0, 0, 0, 0)`); err != nil {
		t.Fatal(err)
	}

	rows := listDeliveries(t, db, "")
	if len(rows) != 3 {
		t.Fatalf("%d rows, want 3 open", len(rows))
	}

	for i, want := range [][]web.DeliveryStep{
		{{At: 100, State: "queued"}, {At: 150, State: "delivered"}, {At: 160, State: "read", Attempts: 2}},
		{{At: 200, State: "queued"}},
		{{At: 300, State: "queued", Attempts: 1}},
	} {
		if !reflect.DeepEqual(rows[i].History, want) {
			t.Errorf("%s history %v, want %v", rows[i].Recipient, rows[i].History, want)
		}
	}
}

func TestDeliveryHistoryOrdersByTime(t *testing.T) {
	t.Parallel()

	steps := history(&bus.OpenRow{At: 100, DeliveredAt: 120, ReadAt: 110, ClosedAt: 120, FailedAt: 130}, 2)

	want := []web.DeliveryStep{{At: 100, State: "queued"}, {At: 110, State: "read"}, {At: 120, State: "delivered"},
		{At: 120, State: "closed"}, {At: 130, State: "failed", Attempts: 2}}
	if !reflect.DeepEqual(steps, want) {
		t.Errorf("history %v, want %v", steps, want)
	}
}

func TestDeliveriesMemberFilter(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	for _, r := range []string{
		"bob", "area:bob:3", "ask:bob:1", "item:12:bob:2",
		"bobby", "area:bobby:1", "ask:alice:1", "item:12:alice:1", "xbob", "K-1",
	} {
		putDelivery(t, db, r, "queued", 0)
	}

	got := recipients(listDeliveries(t, db, "bob"))
	if want := []string{"bob", "area:bob:3", "ask:bob:1", "item:12:bob:2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("bob's deliveries %v, want %v", got, want)
	}

	if got = recipients(listDeliveries(t, db, "K-1")); !reflect.DeepEqual(got, []string{"K-1"}) {
		t.Errorf("K-1's deliveries %v", got)
	}

	if n := len(listDeliveries(t, db, "")); n != 10 {
		t.Errorf("%d deliveries without a member, want 10", n)
	}
}

func TestDeliveriesItemFilter(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)

	for _, c := range []struct {
		recipient, transport string
		item                 int64
	}{{"a", "queued", 7}, {"b", "read", 7}, {"c", "queued", 8}, {"d", "queued", 0}} {
		id := putDelivery(t, db, c.recipient, c.transport, 0)
		if _, err := db.ExecContext(t.Context(), `UPDATE delivery SET item = ?, read_at = 99990 WHERE id = ?`, c.item, id); err != nil {
			t.Fatal(err)
		}
	}

	rows := filterDeliveries(t, db, &web.DeliveryFilter{Item: 7, Settled: true, Runs: true})

	if got := recipients(rows); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Errorf("item 7 deliveries %v, want [b a]", got)
	}

	for i := range rows {
		if rows[i].Item != 7 || rows[i].Source != sourceDelivery {
			t.Errorf("row %+v: want item 7 and no step or run rows", rows[i])
		}
	}
}

func putTaskAndChatDeliveries(t *testing.T, db *sql.DB) {
	t.Helper()

	for _, r := range []string{"DEMO-1", "NOTASK-a", "steward", "user", "K-1", "chat-DEMO-1", "chat-1108-1226"} {
		putDelivery(t, db, r, "queued", 0)
	}
}

func TestDeliveriesPlannerMember(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	putTaskAndChatDeliveries(t, db)

	rows := listDeliveries(t, db, "planner")
	if got, want := recipients(rows), []string{"DEMO-1", "NOTASK-a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("planner's deliveries %v, want %v", got, want)
	}

	for _, r := range rows {
		if r.Member != "planner" {
			t.Errorf("%s has member %q, want planner", r.Recipient, r.Member)
		}
	}
}

func TestDeliveriesChatMember(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	putTaskAndChatDeliveries(t, db)

	rows := listDeliveries(t, db, "chat")
	if got, want := recipients(rows), []string{"chat-DEMO-1", "chat-1108-1226"}; !reflect.DeepEqual(got, want) {
		t.Errorf("chat's deliveries %v, want %v", got, want)
	}

	for _, r := range rows {
		if r.Member != "chat" {
			t.Errorf("%s has member %q, want chat", r.Recipient, r.Member)
		}
	}
}

func TestDeliveriesExactRecipient(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	putTaskAndChatDeliveries(t, db)

	rows := listDeliveries(t, db, "DEMO-1")
	if len(rows) != 1 || rows[0].Recipient != "DEMO-1" || rows[0].Member != "planner" {
		t.Errorf("rows %+v for DEMO-1, want its one row with member planner", rows)
	}
}

func TestDeliveriesHistoryOfMember(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	putTaskAndChatDeliveries(t, db)

	rows := listDeliveries(t, db, "planner")
	if len(rows) != 2 {
		t.Fatalf("%d rows, want 2", len(rows))
	}

	for _, r := range rows {
		if len(r.History) != 1 || r.History[0].State != "queued" {
			t.Errorf("%s history %v, want one queued step", r.Recipient, r.History)
		}
	}
}

func TestDeliveriesStuck(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	putDelivery(t, db, "below", "delivered", 2)
	putDelivery(t, db, "spent", "delivered", 3)

	rows := listDeliveries(t, db, "")
	if len(rows) != 2 || rows[0].Stuck || !rows[1].Stuck || rows[1].Limit != 3 {
		t.Errorf("rows %+v, want only the second stuck at limit 3", rows)
	}
}

func TestDeliveriesCauseAndFilter(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `INSERT INTO event (seq, at, kind, actor, item, task) VALUES (900, 99000, 'job.failed', 'patrol', 7, 'K-1')`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO item (id, created, updated, kind, category, origin, repo, title) VALUES (7, 1, 1, 'review', '', 'user', 'r', 't')`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport, kind, reason, closed_by,
		read_at, cause_event, cause_subscription, cause_delivery, conversation) VALUES
		(1, 99000, 'run', 'area:bob:2', 'patrol', 'a', 'queued', 'message', '', '', 0, 900, 0, 0, NULL),
		(2, 99100, 'run', 'bob', 'patrol', 'b', 'delivered', 'message', '', '', 0, 0, 5, 0, NULL),
		(3, 99200, 'run', 'bob', 'user', 'c', 'read', 'message', 'cancelled', 'user', 99300, 0, 0, 2, NULL),
		(4, 99300, 'run', 'bob', 'user', 'd', 'failed', 'action', '', '', 0, 0, 0, 0, 'closed'),
		(5, 10, 'run', 'bob', 'user', 'old', 'read', 'message', '', '', 20, 0, 0, 0, NULL),
		(6, 99400, 'run', 'alice', 'user', 'e', 'read', 'message', '', '', 99500, 0, 0, 0, NULL)`); err != nil {
		t.Fatal(err)
	}

	byID := func(rows []web.DeliveryRow) map[int64]web.DeliveryRow {
		m := map[int64]web.DeliveryRow{}
		for _, r := range rows {
			m[r.ID] = r
		}

		return m
	}

	if got := filterDeliveries(t, db, &web.DeliveryFilter{}); len(got) != 2 {
		t.Errorf("open only: %d rows, want 2", len(got))
	}

	rows := byID(filterDeliveries(t, db, &web.DeliveryFilter{Member: "bob", Settled: true}))
	if len(rows) != 4 || rows[5].ID != 0 || rows[6].ID != 0 {
		t.Fatalf("bob's rows %v, want 1-4 with the old and alice's left out", rows)
	}

	wantCause := map[int64]*web.DeliveryCause{
		1: {Kind: "event", ID: 900, Label: "job.failed", Item: 7, ItemKind: "review", Task: "K-1"},
		2: {Kind: "subscription", ID: 5},
		3: {Kind: "command", ID: 2},
		4: nil,
	}
	for id, want := range wantCause {
		if !reflect.DeepEqual(rows[id].Cause, want) {
			t.Errorf("row %d cause %+v, want %+v", id, rows[id].Cause, want)
		}
	}

	for id, want := range map[int64]string{1: "queued", 2: "delivered", 3: "cancelled", 4: "failed"} {
		if rows[id].State != want {
			t.Errorf("row %d state %q, want %q", id, rows[id].State, want)
		}
	}

	if r := rows[3]; r.Reason != "cancelled" || r.ClosedBy != "user" || r.Kind != "message" {
		t.Errorf("cancelled row %+v, want reason, closed_by and kind", r)
	}

	if got := filterDeliveries(t, db, &web.DeliveryFilter{Settled: true, State: "cancelled"}); len(got) != 1 || got[0].ID != 3 {
		t.Errorf("cancelled filter %v, want row 3", got)
	}

	if got := filterDeliveries(t, db, &web.DeliveryFilter{Settled: true, Kind: "action"}); len(got) != 1 || got[0].ID != 4 {
		t.Errorf("action filter %v, want row 4", got)
	}
}

func TestCauseEventWithSubscription(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `INSERT INTO event (seq, at, kind, actor, task) VALUES (900, 99000, 'note', 'user', 'K-1')`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport, kind, cause_event,
		cause_subscription) VALUES
		(1, 99000, 'run', 'bob', 'subscription', 'a', 'queued', 'message', 900, 5),
		(2, 99100, 'run', 'bob', 'patrol', 'b', 'queued', 'message', 900, 0)`); err != nil {
		t.Fatal(err)
	}

	rows := listDeliveries(t, db, "bob")

	got := make([]*web.DeliveryCause, len(rows))
	for i := range rows {
		got[i] = rows[i].Cause
	}

	want := []*web.DeliveryCause{
		{Kind: "event", ID: 900, Label: "note", Task: "K-1", Subscription: 5},
		{Kind: "event", ID: 900, Label: "note", Task: "K-1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("causes %+v, want %+v", got, want)
	}
}

func TestCauseStep(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport, kind, item, cause_step)
		VALUES (1, 99000, 'run', 'bob', 'patrol', 'a', 'queued', 'message', 7, 33),
		(2, 99100, 'run', 'bob', 'patrol', 'b', 'queued', 'message', 7, 0)`); err != nil {
		t.Fatal(err)
	}

	rows := listDeliveries(t, db, "bob")

	if want := (&web.DeliveryCause{Kind: "step", ID: 33, Item: 7}); !reflect.DeepEqual(rows[0].Cause, want) || rows[1].Cause != nil {
		t.Errorf("causes %+v and %+v, want the step 33 and none", rows[0].Cause, rows[1].Cause)
	}
}

const runsWork = "/work"

func putItem(t *testing.T, db *sql.DB, id int64) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(), `INSERT INTO item (id, created, updated, category, origin, title, state)
		VALUES (?, 1, 1, 'bug', 'user', 'T', 'working')`, id); err != nil {
		t.Fatal(err)
	}
}

func putStep(t *testing.T, db *sql.DB, step, role, session string, started, ended int64, result string) int64 {
	t.Helper()

	res, err := db.ExecContext(t.Context(), `INSERT INTO item_step (item, attempt, step, round, role, session, started, ended, result)
		VALUES (7, 1, ?, 1, ?, ?, ?, ?, ?)`, step, role, session, started, ended, result)
	if err != nil {
		t.Fatal(err)
	}

	id, _ := res.LastInsertId()

	return id
}

func putAreaRun(t *testing.T, db *sql.DB, agent, kind, session string, started, ended int64, result string) int64 {
	t.Helper()

	res, err := db.ExecContext(t.Context(), `INSERT INTO area_run (area, kind, head, session, started, ended, result)
		VALUES (?, ?, 'head', ?, ?, ?, ?)`, agent, kind, session, started, ended, result)
	if err != nil {
		t.Fatal(err)
	}

	id, _ := res.LastInsertId()

	return id
}

func runRows(t *testing.T, db *sql.DB, f *web.DeliveryFilter) []web.DeliveryRow {
	t.Helper()

	log := DeliveryLog{DB: db, Limit: 3, Work: runsWork, Now: func() time.Time { return time.Unix(100000, 0) }}

	rows, err := log.Deliveries(t.Context(), *f)
	if err != nil {
		t.Fatal(err)
	}

	return rows
}

func sources(rows []web.DeliveryRow) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Source + ":" + rows[i].Member
	}

	return out
}

// seedRuns holds an open and an ended step, an open and an ended deep run, a run a delivery took and a delivery.
func seedRuns(t *testing.T) *sql.DB {
	t.Helper()

	db := deliveryDB(t)
	putItem(t, db, 7)
	putStep(t, db, "code", "coder", "item:7:coder:1", 99000, 0, "")
	putStep(t, db, "review", "reviewer", "item:7:reviewer:2", 80000, 90000, "clean")
	putStep(t, db, "plan", "architect", "item:7:architect:3", 1000, 5000, "plan")
	putAreaRun(t, db, "renovator", "deep", "area:renovator:1", 98000, 0, "")
	putAreaRun(t, db, "renovator", "deep", "area:renovator:2", 85000, 91000, "findings")
	putAreaRun(t, db, "renovator", "deep", "area:renovator:3", 1000, 2000, "clean")
	taken := putAreaRun(t, db, "steward", "message", "area:steward:1", 97000, 0, "")
	putAreaRun(t, db, "scribe", "chat", "chat-agent-scribe", 96000, 0, "")

	if _, err := db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport, taken_by_run)
		VALUES (100, 'run', 'steward', 'user', 'hi', 'delivered', ?)`, taken); err != nil {
		t.Fatal(err)
	}

	return db
}

func TestDeliveriesStepAndRunRows(t *testing.T) {
	t.Parallel()

	db := seedRuns(t)

	if got := sources(runRows(t, db, &web.DeliveryFilter{})); !reflect.DeepEqual(got, []string{"delivery:steward"}) {
		t.Errorf("without Runs %v, want the delivery only", got)
	}

	rows := runRows(t, db, &web.DeliveryFilter{Runs: true})
	if got, want := sources(rows), []string{"step:coder", "run:renovator", "delivery:steward"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("open rows %v, want %v: the taken run and the chat left out, newest first", got, want)
	}

	wantStep := web.DeliveryRow{ID: 1, Source: "step", Kind: "step", Sender: "patrol", Member: "coder", Recipient: "item:7:coder:1",
		Session: "item:7:coder:1", At: 99000, State: "running", Body: "code round 1 · item #7",
		Log:     filepath.Join(runsWork, "shared", "items", "7", "steps", "1-code-1.jsonl"),
		History: []web.DeliveryStep{{At: 99000, State: "started"}}}
	if !reflect.DeepEqual(rows[0], wantStep) {
		t.Errorf("open step row %+v, want %+v", rows[0], wantStep)
	}

	wantRun := web.DeliveryRow{ID: 1, Source: "run", Kind: "run", Sender: "patrol", Member: "renovator", Recipient: "renovator",
		Session: "area:renovator:1", At: 98000, State: "running", Body: "deep · head",
		History: []web.DeliveryStep{{At: 98000, State: "started"}}}
	if !reflect.DeepEqual(rows[1], wantRun) {
		t.Errorf("open run row %+v, want %+v", rows[1], wantRun)
	}
}

func TestDeliveriesSettledStepAndRunRows(t *testing.T) {
	t.Parallel()

	settled := runRows(t, seedRuns(t), &web.DeliveryFilter{Runs: true, Settled: true})

	want := []string{"step:coder", "run:renovator", "run:renovator", "step:reviewer", "delivery:steward"}
	if got := sources(settled); !reflect.DeepEqual(got, want) {
		t.Fatalf("settled rows %v, want %v", got, want)
	}

	wantStep := web.DeliveryRow{ID: 2, Source: "step", Kind: "step", Sender: "patrol", Member: "reviewer", Recipient: "item:7:reviewer:2",
		At: 80000, State: "clean", Body: "review round 1 · item #7",
		Log:     filepath.Join(runsWork, "shared", "items", "7", "steps", "1-review-1.jsonl"),
		History: []web.DeliveryStep{{At: 80000, State: "started"}, {At: 90000, State: "ended"}}}
	if !reflect.DeepEqual(settled[3], wantStep) {
		t.Errorf("ended step row %+v, want %+v", settled[3], wantStep)
	}

	wantRun := web.DeliveryRow{ID: 2, Source: "run", Kind: "run", Sender: "patrol", Member: "renovator", Recipient: "renovator",
		At: 85000, State: "findings", Body: "deep · head",
		History: []web.DeliveryStep{{At: 85000, State: "started"}, {At: 91000, State: "ended"}}}
	if !reflect.DeepEqual(settled[2], wantRun) {
		t.Errorf("ended run row %+v, want %+v", settled[2], wantRun)
	}
}

func TestDeliveriesRunsFilter(t *testing.T) {
	t.Parallel()

	db := seedRuns(t)

	cases := []struct {
		name string
		f    web.DeliveryFilter
		want []string
	}{
		{"member keeps its steps and runs", web.DeliveryFilter{Member: "renovator", Runs: true, Settled: true},
			[]string{"run:renovator", "run:renovator"}},
		{"member of a step", web.DeliveryFilter{Member: "coder", Runs: true}, []string{"step:coder"}},
		{"member by recipient", web.DeliveryFilter{Member: "item:7:coder:1", Runs: true}, []string{"step:coder"}},
		{"member beside its deliveries", web.DeliveryFilter{Member: "steward", Runs: true}, []string{"delivery:steward"}},
		{"kind step", web.DeliveryFilter{Kind: "step", Runs: true, Settled: true}, []string{"step:coder", "step:reviewer"}},
		{"kind run", web.DeliveryFilter{Kind: "run", Runs: true}, []string{"run:renovator"}},
		{"a delivery kind keeps its delivery", web.DeliveryFilter{Kind: "message", Runs: true, Settled: true}, []string{"delivery:steward"}},
		{"another delivery kind", web.DeliveryFilter{Kind: "action", Runs: true, Settled: true}, []string{}},
		{"state running", web.DeliveryFilter{State: "running", Runs: true}, []string{"step:coder", "run:renovator"}},
		{"state of a result", web.DeliveryFilter{State: "clean", Runs: true, Settled: true}, []string{"step:reviewer"}},
		{"open only", web.DeliveryFilter{Member: "reviewer", Runs: true}, []string{}},
		{"settled widens to the day", web.DeliveryFilter{Member: "reviewer", Runs: true, Settled: true}, []string{"step:reviewer"}},
		{"no Runs adds nothing", web.DeliveryFilter{Member: "coder", Settled: true}, []string{}},
	}

	for _, c := range cases {
		if got := sources(runRows(t, db, &c.f)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

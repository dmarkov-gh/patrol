package area_test

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/jobrun"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

const (
	subStart = int64(1_800_000_000)
	subHour  = int64(3600)
	subArea  = "renovator"
)

var errBoom = errors.New("boom")

// subRuns is Runs on the database at path with a clock the test sets.
func subRuns(t *testing.T, path string, now *int64) *area.Runs {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: path})
	if err != nil {
		t.Fatal(err)
	}

	return &area.Runs{DB: db, Now: func() time.Time { return time.Unix(*now, 0) }}
}

func recordState(t *testing.T, r *area.Runs, at, item int64, to string) int64 {
	t.Helper()

	return recordAs(t, r, "steward", "", at, item, to)
}

func recordAs(t *testing.T, r *area.Runs, actor, session string, at, item int64, to string) int64 {
	t.Helper()

	seq, err := journal.Record(t.Context(), r.DB, &journal.Event{
		At: at, Kind: "item.state", Actor: actor, Session: session, Item: item, Payload: journal.JSON(map[string]any{"from": "review", "to": to}),
	})
	if err != nil {
		t.Fatal(err)
	}

	return seq
}

// count is the number of rows query returns as its one number.
func count(t *testing.T, r *area.Runs, query string, args ...any) (n int) {
	t.Helper()

	if err := r.DB.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

func subscribeOK(t *testing.T, r *area.Runs, s *bus.Subscription) int64 {
	t.Helper()

	id, err := r.Bus().Subscribe(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// wantQueued delivers and checks the messages the area has waiting.
func wantQueued(t *testing.T, r *area.Runs, n int) []area.Message {
	t.Helper()

	if err := r.Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	list, err := r.Messages(t.Context(), subArea, 50, true)
	if err != nil {
		t.Fatal(err)
	}

	if len(list) != n {
		t.Fatalf("queued %d messages, want %d: %+v", len(list), n, list)
	}

	return list
}

func cursor(t *testing.T, r *area.Runs) (seq, due int64, state string) {
	t.Helper()

	err := r.DB.QueryRowContext(t.Context(), `SELECT seq, due, state FROM subscription WHERE fixed = 0`).Scan(&seq, &due, &state)
	if err != nil {
		t.Fatal(err)
	}

	return seq, due, state
}

func wantCursor(t *testing.T, r *area.Runs, seq, due int64, state string) {
	t.Helper()

	if s, d, st := cursor(t, r); s != seq || d != due || st != state {
		t.Fatalf("cursor seq %d due %d state %s, want %d %d %s", s, d, st, seq, due, state)
	}
}

func TestDeliverDelaysAMatchAndSurvivesARestart(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "patrol.db")
	now := subStart
	r := subRuns(t, path, &now)

	recordState(t, r, now, 7, "done") // before the subscription: never matches

	_, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{
		Subscriber: subArea, Kind: "item.state", Item: 7, Match: map[string][]string{"to": {"done"}}, Delay: time.Hour,
		Text: "check the land",
	})
	if err != nil {
		t.Fatal(err)
	}

	recordState(t, r, now, 7, "work")
	recordState(t, r, now, 8, "done")
	land := recordState(t, r, now+10, 7, "done")

	now += 20

	wantQueued(t, r, 0)

	now = subStart + 10 + subHour - 1

	wantQueued(t, r, 0)

	// A restart: a fresh database handle and Runs on the same file.
	r = subRuns(t, path, &now)
	now = subStart + 10 + subHour
	got := wantQueued(t, r, 1)

	for _, want := range []string{"check the land\n#", "item.state item 7 steward:", `"to":"done"`} {
		if !strings.Contains(got[0].Body, want) {
			t.Errorf("body %q lacks %q", got[0].Body, want)
		}
	}

	now += 10 * subHour

	wantQueued(t, r, 1)
	wantQueued(t, subRuns(t, path, &now), 1)
	wantCursor(t, r, land, 0, "fired")

	open, err := r.Bus().SubscriptionsOf(t.Context(), subArea)
	if err != nil || len(open) != 0 {
		t.Fatalf("open = %+v, %v; want none", open, err)
	}
}

func TestDeliverTimeOnlyFiresOnceAtItsTime(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	if _, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{Subscriber: subArea, At: subStart + 60, Text: "look again"}); err != nil {
		t.Fatal(err)
	}

	now += 59

	wantQueued(t, r, 0)

	now++

	if got := wantQueued(t, r, 1); got[0].Body != "look again" {
		t.Fatalf("body = %q", got[0].Body)
	}

	now += subHour

	wantQueued(t, r, 1)
	wantCursor(t, r, 0, 0, "open")

	takeWake(t, r)

	wantQueued(t, r, 0)
	wantCursor(t, r, 0, 0, "fired")
}

// takeWake marks every wake row as taken by a run.
func takeWake(t *testing.T, r *area.Runs) {
	t.Helper()

	if _, err := r.DB.ExecContext(t.Context(), `UPDATE delivery SET transport = 'delivered' WHERE cause_subscription > 0`); err != nil {
		t.Fatal(err)
	}
}

func TestDeliverMovesCursorWithTheMessage(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	_, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{
		Subscriber: subArea, Kind: "item.state", Match: map[string][]string{"to": {"done"}}, Delay: time.Minute, Standing: true,
		Text: "landed",
	})
	if err != nil {
		t.Fatal(err)
	}

	skipped := recordState(t, r, now, 1, "work")
	first := recordState(t, r, now, 2, "done")
	second := recordState(t, r, now+30, 3, "done")

	wantQueued(t, r, 0)
	wantCursor(t, r, skipped, now+60, "open")

	now += 60

	wantQueued(t, r, 1)
	wantCursor(t, r, first, now+30, "open")

	now += 30

	got := wantQueued(t, r, 2)

	// an idle cursor moves on past the `say` the first delivery journaled
	var say int64
	if err = r.DB.QueryRowContext(t.Context(), `SELECT min(seq) FROM event WHERE kind = 'say'`).Scan(&say); err != nil || say <= second {
		t.Fatalf("first say seq %d, %v", say, err)
	}

	wantCursor(t, r, say, 0, "open")

	if !strings.Contains(got[0].Body, "item 2") || !strings.Contains(got[1].Body, "item 3") {
		t.Fatalf("messages out of order: %+v", got)
	}

	wantQueued(t, r, 2)
}

func TestSubscriptionMatchAnyOf(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	_, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{
		Subscriber: subArea, Kind: "item.state", Standing: true, Text: "settled",
		Match: map[string][]string{"to": {"done", "wontfix"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	recordState(t, r, now, 1, "working")
	wantQueued(t, r, 0)

	recordState(t, r, now, 2, "wontfix")
	wantQueued(t, r, 1)

	recordState(t, r, now, 3, "done")
	wantQueued(t, r, 2)

	_, err = journal.Record(t.Context(), r.DB, &journal.Event{At: now, Kind: "item.state", Actor: "patrol", Item: 4, Payload: journal.JSON(map[string]any{"from": "working"})})
	if err != nil {
		t.Fatal(err)
	}

	wantQueued(t, r, 2)
}

func TestSubscriptionSurvivesRestart(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "patrol.db")
	now := subStart
	r := subRuns(t, path, &now)

	_, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{
		Subscriber: subArea, Kind: "item.state", Item: 5, Text: "settled", Match: map[string][]string{"to": {"done", "wontfix"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	recordState(t, r, now, 5, "wontfix")

	r = subRuns(t, path, &now)
	wantQueued(t, r, 1)
	wantQueued(t, subRuns(t, path, &now), 1)

	if open, err := r.Bus().SubscriptionsOf(t.Context(), subArea); err != nil || len(open) != 0 {
		t.Fatalf("open = %+v, %v; want none", open, err)
	}
}

func TestDeliverKeepsTheCursorWhenTheMessageFails(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	if _, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{Subscriber: subArea, Kind: "item.state", Text: "landed"}); err != nil {
		t.Fatal(err)
	}

	recordState(t, r, now, 1, "done")

	if _, err := r.DB.ExecContext(t.Context(), `ALTER TABLE delivery RENAME TO delivery_gone`); err != nil {
		t.Fatal(err)
	}

	if err := r.Bus().Deliver(t.Context()); err == nil {
		t.Fatal("Deliver succeeded without a delivery table")
	}

	wantCursor(t, r, 0, 0, "open")

	if _, err := r.DB.ExecContext(t.Context(), `ALTER TABLE delivery_gone RENAME TO delivery`); err != nil {
		t.Fatal(err)
	}

	wantQueued(t, r, 1)
}

func TestSubscribeRejectsBadShapes(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	for name, s := range map[string]bus.Subscription{
		"no filter and no time":    {Subscriber: subArea, Text: "x"},
		"filter with a time":       {Subscriber: subArea, Kind: "item.state", At: subStart, Text: "x"},
		"delay on a time-only one": {Subscriber: subArea, At: subStart, Delay: time.Hour, Text: "x"},
		"standing time-only":       {Subscriber: subArea, At: subStart, Standing: true, Text: "x"},
		"no text":                  {Subscriber: subArea, Kind: "item.state"},
		"no subscriber":            {Kind: "item.state", Text: "x"},
		"match key with no value":  {Subscriber: subArea, Kind: "item.state", Match: map[string][]string{"to": {}}, Text: "x"},
	} {
		if _, err := r.Bus().Subscribe(t.Context(), &s); !errors.Is(err, bus.ErrSubscription) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestSubscribeRequestSubscription(t *testing.T) {
	t.Parallel()

	now := time.Unix(subStart, 0)
	at := now.Add(time.Hour).UTC().Format(time.RFC3339)

	s, err := (&area.SubscribeRequest{Kind: "item.state", Item: 3, Delay: "24h", Text: "x", Standing: true}).Subscription(subArea, now)
	if err != nil || s.Subscriber != subArea || s.Delay != 24*time.Hour || s.Item != 3 || !s.Standing {
		t.Fatalf("filter with a delay: %+v %v", s, err)
	}

	if s, err = (&area.SubscribeRequest{At: at, Text: "x"}).Subscription(subArea, now); err != nil || s.At != subStart+subHour {
		t.Fatalf("time: %+v %v", s, err)
	}

	for name, w := range map[string]area.SubscribeRequest{
		"standing time-only": {At: at, Standing: true, Text: "x"},
		"bad delay":          {Kind: "item.state", Delay: "soon", Text: "x"},
		"bad time":           {At: "tomorrow", Text: "x"},
		"time in the past":   {At: now.Add(-time.Hour).UTC().Format(time.RFC3339), Text: "x"},
		"filter-less delay":  {Delay: "24h", Text: "x"},
		"filter with a time": {Kind: "item.state", At: at, Text: "x"},
		"no text":            {At: at},
	} {
		if _, err = w.Subscription(subArea, now); !errors.Is(err, bus.ErrSubscription) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestSubscriptionRequestExpires(t *testing.T) {
	t.Parallel()

	now := time.Unix(subStart, 0)
	expires := now.Add(2 * time.Hour).UTC().Format(time.RFC3339)

	s, err := (&area.SubscribeRequest{Kind: "item.*", Expires: expires, Text: "x"}).Subscription(subArea, now)
	if err != nil || s.ExpiresAt != subStart+2*subHour {
		t.Fatalf("expiry: %+v %v", s, err)
	}

	for name, w := range map[string]area.SubscribeRequest{
		"expiry in the past":  {Kind: "item.state", Expires: now.Add(-time.Hour).UTC().Format(time.RFC3339), Text: "x"},
		"bad expiry":          {Kind: "item.state", Expires: "later", Text: "x"},
		"expiry before at":    {At: now.Add(3 * time.Hour).UTC().Format(time.RFC3339), Expires: expires, Text: "x"},
		"refused kind":        {Kind: "say.sent", Expires: expires, Text: "x"},
		"glob without prefix": {Kind: "*", Expires: expires, Text: "x"},
	} {
		if _, err = w.Subscription(subArea, now); !errors.Is(err, bus.ErrSubscription) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestUnsubscribeClosesOnlyTheSubscribersOpenOne(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	id, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{Subscriber: subArea, At: subStart + subHour, Text: "x"})
	if err != nil {
		t.Fatal(err)
	}

	if err = r.Bus().Unsubscribe(t.Context(), "guard", id); !errors.Is(err, bus.ErrSubscription) {
		t.Fatalf("another area closed it: %v", err)
	}

	if list, lerr := r.Bus().SubscriptionsOf(t.Context(), subArea); lerr != nil || len(list) != 1 {
		t.Fatalf("open %+v %v", list, lerr)
	}

	if err = r.Bus().Unsubscribe(t.Context(), subArea, id); err != nil {
		t.Fatal(err)
	}

	if err = r.Bus().Unsubscribe(t.Context(), subArea, id); !errors.Is(err, bus.ErrSubscription) {
		t.Fatalf("closed twice: %v", err)
	}

	now += 2 * subHour

	wantQueued(t, r, 0)
}

func TestDeliverFindsSubscriptionsByKindItemAndTask(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	for _, s := range []bus.Subscription{
		{Kind: "build.done", Text: "by kind"},
		{Item: 7, Text: "by item"},
		{Task: "T-1", Text: "by task"},
		{Kind: "build.done", Item: 9, Text: "partial"},
		{Kind: "build.done", Task: "T-2", Text: "partial too"},
	} {
		s.Subscriber = subArea
		subscribeOK(t, r, &s)
	}

	_, err := journal.Record(t.Context(), r.DB, &journal.Event{At: now, Kind: "build.done", Actor: "steward", Item: 7, Task: "T-1"})
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, 0, 3)

	for _, m := range wantQueued(t, r, 3) {
		got = append(got, strings.SplitN(m.Body, "\n", 2)[0])
	}

	if want := []string{"by kind", "by item", "by task"}; !slices.Equal(got, want) {
		t.Fatalf("delivered %q, want %q", got, want)
	}
}

func TestTimeOnlyWakeRowHoldsTheSubscription(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	id := subscribeOK(t, r, &bus.Subscription{Subscriber: subArea, At: subStart + 60, Text: "look again"})

	for _, kind := range []string{"say", "say.*", "say.sent"} {
		s := bus.Subscription{Subscriber: "guard", Kind: kind, Standing: true, Text: "a wake"}
		if _, err := r.Bus().Subscribe(t.Context(), &s); !errors.Is(err, bus.ErrSubscription) {
			t.Errorf("kind %q: err = %v, want ErrSubscription", kind, err)
		}
	}

	if n := count(t, r, `SELECT count(*) FROM delivery WHERE cause_subscription = ? AND cause_event = 0 AND channel = 'run'
		AND recipient = ? AND not_before = ? AND transport = 'queued'`, id, subArea, subStart+60); n != 1 {
		t.Fatalf("%d wake rows, want 1", n)
	}

	now += 60

	wantQueued(t, r, 1)

	if list, err := r.Messages(t.Context(), "guard", 10, true); err != nil || len(list) != 0 {
		t.Fatalf("guard messages %+v, %v", list, err)
	}

	wantQueued(t, r, 1)

	if n := count(t, r, `SELECT count(*) FROM event WHERE kind = 'timer'`); n != 0 {
		t.Errorf("%d timer events, want none", n)
	}
}

func TestSubscribeTimeRollsBackWithItsWakeRow(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	if _, err := r.DB.ExecContext(t.Context(), `ALTER TABLE delivery RENAME TO delivery_gone`); err != nil {
		t.Fatal(err)
	}

	if _, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{Subscriber: subArea, At: subStart + 60, Text: "look again"}); err == nil {
		t.Fatal("Subscribe succeeded without a delivery table")
	}

	if n := count(t, r, `SELECT count(*) FROM subscription WHERE fixed = 0`); n != 0 {
		t.Fatalf("%d subscriptions after a failed wake row", n)
	}
}

func TestUserTimeSubscriptionAsk(t *testing.T) {
	t.Parallel()

	// The page's wait reads the wall clock, so the ask is due at a real time.
	now := time.Now().Unix()
	at := now + subHour
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	id := subscribeOK(t, r, &bus.Subscription{Subscriber: bus.SubscriberUser, At: at, Text: "call the bank"})
	unsubscribed := subscribeOK(t, r, &bus.Subscription{Subscriber: bus.SubscriberUser, At: at, Text: "call the dentist"})

	if n := count(t, r, `SELECT count(*) FROM delivery WHERE kind = 'action' AND not_before = ? AND cause_subscription = ?`, at, id); n != 1 {
		t.Fatalf("%d asks written at once, want 1", n)
	}

	if asks, err := r.OpenAsks(t.Context()); err != nil || len(asks) != 0 {
		t.Fatalf("asks before at: %+v, %v", asks, err)
	}

	if open, err := bus.ToUser(t.Context(), r.DB); err != nil || len(open) != 0 {
		t.Fatalf("Your move before at: %+v, %v", open, err)
	}

	if err := r.Bus().Unsubscribe(t.Context(), bus.SubscriberUser, unsubscribed); err != nil {
		t.Fatal(err)
	}

	if n := count(t, r, `SELECT count(*) FROM delivery WHERE cause_subscription = ? AND conversation = 'closed' AND reason = 'cancelled'`,
		unsubscribed); n != 1 {
		t.Fatalf("%d closed asks after unsubscribe, want 1", n)
	}

	now = at

	if _, err := r.DB.ExecContext(t.Context(), `UPDATE delivery SET not_before = 1 WHERE cause_subscription = ?`, id); err != nil {
		t.Fatal(err)
	}

	if err := r.Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	asks, err := r.OpenAsks(t.Context())
	if err != nil || len(asks) != 1 || asks[0].Text != "call the bank" || asks[0].Agent != bus.SubAuthor {
		t.Fatalf("asks at at: %+v, %v", asks, err)
	}

	if s, serr := r.Bus().SubscriptionsOf(t.Context(), bus.SubscriberUser); serr != nil || len(s) != 0 {
		t.Errorf("open user subscriptions %+v, %v; want fired", s, serr)
	}
}

func TestStandingDedupesByFingerprint(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	subscribeOK(t, r, &bus.Subscription{Subscriber: subArea, Kind: "item.state", Standing: true, Text: "settled"})

	recordState(t, r, now, 1, "done")
	wantQueued(t, r, 1)

	again := recordState(t, r, now, 1, "done")
	wantQueued(t, r, 1)
	wantCursor(t, r, again, 0, "open")

	changed := recordState(t, r, now, 1, "wontfix")
	wantQueued(t, r, 2)
	wantCursor(t, r, changed, 0, "open")
}

func TestDeliverCapHoldsTheRestForTheNextPass(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	subscribeOK(t, r, &bus.Subscription{Subscriber: subArea, Kind: "item.state", Standing: true, Text: "settled"})

	var last int64

	for i := range int64(bus.DeliverCap + 5) {
		last = recordState(t, r, now, i+1, "done")
	}

	if err := r.Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := count(t, r, `SELECT count(*) FROM delivery WHERE channel = 'run'`); n != bus.DeliverCap {
		t.Fatalf("%d messages in the first pass, want %d", n, bus.DeliverCap)
	}

	if seq, _, _ := cursor(t, r); seq != last-5 {
		t.Fatalf("cursor %d after the capped pass, want %d", seq, last-5)
	}

	if err := r.Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	list, err := r.Messages(t.Context(), subArea, 500, true)
	if err != nil || len(list) != bus.DeliverCap+5 {
		t.Fatalf("%d messages after the second pass, %v; want %d", len(list), err, bus.DeliverCap+5)
	}

	seen := map[string]bool{}

	for _, m := range list {
		if seen[m.Body] {
			t.Fatalf("delivered twice: %q", m.Body)
		}

		seen[m.Body] = true
	}
}

func TestSubscriptionSkipsItsOwnEvents(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	subscribeOK(t, r, &bus.Subscription{Subscriber: subArea, Kind: "item.state", Standing: true, Text: "settled"})

	for i, by := range [][2]string{
		{subArea, ""}, {subArea, "area:" + subArea + ":3"}, {"guard", "area:guard:2"}, {"steward", ""},
		{subArea, "item:9:" + subArea + ":1"},
	} {
		recordAs(t, r, by[0], by[1], now, int64(i+1), "done")
	}

	got := wantQueued(t, r, 3)
	if !strings.Contains(got[0].Body, "item 3 guard:") || !strings.Contains(got[1].Body, "item 4 steward:") ||
		!strings.Contains(got[2].Body, "item 5 "+subArea+":") {
		t.Fatalf("delivered %+v", got)
	}
}

func TestDeliverToUserAddsAnAsk(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	subscribeOK(t, r, &bus.Subscription{Subscriber: bus.SubscriberUser, Kind: "item.state", Text: "settled"})
	recordState(t, r, now, 5, "done")

	if err := r.Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	asks, err := r.OpenAsks(t.Context())
	if err != nil || len(asks) != 1 {
		t.Fatalf("asks %+v, %v", asks, err)
	}

	if a := asks[0]; a.Run != 0 || a.Agent != "subscription" || !strings.HasPrefix(a.Text, "settled\n#") || !strings.Contains(a.Text, "item 5") {
		t.Errorf("ask %+v", a)
	}

	var notes int
	if err = r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery WHERE channel = 'note' AND kind != 'action'`).Scan(&notes); err != nil || notes != 0 {
		t.Errorf("note rows %d, %v", notes, err)
	}
}

func TestDeliverToPatrolCallsTheHandler(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	var seen []int64

	fail := true
	r.Handlers = map[string]bus.Handler{"seen": func(_ context.Context, _ store.Querier, e *journal.Event) error {
		seen = append(seen, e.Seq)

		if fail {
			return errBoom
		}

		return nil
	}}

	subscribeOK(t, r, &bus.Subscription{Subscriber: bus.SubscriberPatrol, Kind: "item.state", Text: "seen"})

	land := recordState(t, r, now, 5, "done")

	if err := r.Bus().Deliver(t.Context()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("handler error lost: %v", err)
	}

	wantCursor(t, r, 0, 0, "open")

	fail = false

	if err := r.Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	wantCursor(t, r, land, 0, "fired")

	if !slices.Equal(seen, []int64{land, land}) {
		t.Errorf("handler saw %v", seen)
	}
}

func TestDeliverStoresEventSeq(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)
	r.Handlers = map[string]bus.Handler{"seen": func(context.Context, store.Querier, *journal.Event) error { return nil }}

	subscribeOK(t, r, &bus.Subscription{Subscriber: bus.SubscriberUser, Kind: "item.state", Text: "settled"})
	subscribeOK(t, r, &bus.Subscription{Subscriber: subArea, Kind: "item.state", Text: "settled"})
	subscribeOK(t, r, &bus.Subscription{Subscriber: bus.SubscriberPatrol, Kind: "item.state", Text: "seen"})
	subscribeOK(t, r, &bus.Subscription{Subscriber: "guard", At: subStart + 60, Text: "look again"})

	land := recordState(t, r, now, 5, "done")

	now += 60

	if err := r.Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	rows, err := r.DB.QueryContext(t.Context(), `SELECT channel || ':' || recipient, cause_event FROM delivery WHERE kind != 'action' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()

	got := map[string]int64{}

	for rows.Next() {
		var (
			to  string
			seq int64
		)

		if err = rows.Scan(&to, &seq); err != nil {
			t.Fatal(err)
		}

		got[to] = seq
	}

	if want := (map[string]int64{"run:" + subArea: land, "run:guard": 0}); !maps.Equal(got, want) {
		t.Errorf("event seqs %v, want %v", got, want)
	}
}

func TestSubscribeRefusesARecipient(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)
	r.Handlers = map[string]bus.Handler{"seen": func(context.Context, store.Querier, *journal.Event) error { return nil }}

	for name, who := range map[string][2]string{
		"coder": {"coder", "x"}, "planner": {"planner", "x"}, "sage": {"sage", "x"}, "unknown": {"nobody", "x"},
		"patrol without a handler": {bus.SubscriberPatrol, "gone"},
	} {
		_, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{Subscriber: who[0], Kind: "item.state", Text: who[1]})
		if !errors.Is(err, bus.ErrSubscription) {
			t.Errorf("%s: err = %v", name, err)
		}
	}

	for _, who := range [][2]string{{subArea, "x"}, {area.Steward, "x"}, {bus.SubscriberUser, "x"}, {bus.SubscriberPatrol, "seen"}} {
		if _, err := r.Bus().Subscribe(t.Context(), &bus.Subscription{Subscriber: who[0], Kind: "item.state", Text: who[1]}); err != nil {
			t.Errorf("%s refused: %v", who[0], err)
		}
	}
}

func TestDeliverAdvancesAnIdleCursor(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	subscribeOK(t, r, &bus.Subscription{
		Subscriber: subArea, Kind: "item.state", Match: map[string][]string{"to": {"done"}}, Text: "settled",
	})

	var last int64

	for i := range int64(3) {
		last = recordState(t, r, subStart, i+1, "work")
	}

	later := time.Unix(subStart, 0).Add(2 * 365 * 24 * time.Hour)

	if _, err := journal.Prune(t.Context(), r.DB, later, journal.HistoryKeep, 14*24*time.Hour, bus.Unpassed); err != nil {
		t.Fatal(err)
	}

	if n := count(t, r, `SELECT count(*) FROM event`); n != 3 {
		t.Fatalf("%d events survive an unread cursor, want 3", n)
	}

	wantQueued(t, r, 0)
	wantCursor(t, r, last, 0, "open")

	if _, err := journal.Prune(t.Context(), r.DB, later, journal.HistoryKeep, 14*24*time.Hour, bus.Unpassed); err != nil {
		t.Fatal(err)
	}

	if n := count(t, r, `SELECT count(*) FROM event`); n != 1 {
		t.Fatalf("%d events survive an idle cursor, want the one at it", n)
	}
}

func recordJobFailed(t *testing.T, r *area.Runs, owner string, run int64) {
	t.Helper()

	_, err := journal.Record(t.Context(), r.DB, &journal.Event{At: subStart, Kind: jobrun.EventFailed, Actor: "patrol",
		Payload: journal.JSON(map[string]any{"owner": owner, "job": owner + "/disk", "run": run, "exit": 1, "fingerprint": "f"})})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEnsureJobFailedIsIdempotent(t *testing.T) {
	t.Parallel()

	now := subStart
	path := filepath.Join(t.TempDir(), "patrol.db")
	r := subRuns(t, path, &now)

	for range 3 {
		if err := r.Bus().EnsureJobFailed(t.Context(), subArea); err != nil {
			t.Fatal(err)
		}
	}

	if err := subRuns(t, path, &now).Bus().EnsureJobFailed(t.Context(), subArea); err != nil {
		t.Fatal(err)
	}

	list, err := r.Bus().SubscriptionsOf(t.Context(), subArea)
	if err != nil || len(list) != 1 || !list[0].Fixed || !list[0].Standing || list[0].Kind != jobrun.EventFailed {
		t.Fatalf("subscriptions %+v %v", list, err)
	}
}

func TestEnsureJobFailedGivesEachAgentItsOwn(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	for _, agent := range []string{subArea, "guard"} {
		if err := r.Bus().EnsureJobFailed(t.Context(), agent); err != nil {
			t.Fatal(err)
		}
	}

	if n := count(t, r, `SELECT count(*) FROM subscription WHERE kind = 'job.failed' AND fixed = 1 AND state = 'open'`); n != 2 {
		t.Fatalf("%d fixed subscriptions, want one per agent", n)
	}
}

func TestFixedSubscriptionCannotBeClosed(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	if err := r.Bus().EnsureJobFailed(t.Context(), subArea); err != nil {
		t.Fatal(err)
	}

	list, err := r.Bus().SubscriptionsOf(t.Context(), subArea)
	if err != nil || len(list) != 1 {
		t.Fatalf("subscriptions %+v %v", list, err)
	}

	if err = r.Bus().Unsubscribe(t.Context(), subArea, list[0].ID); !errors.Is(err, bus.ErrSubscription) {
		t.Fatalf("a fixed subscription was closed: %v", err)
	}

	if list, err = r.Bus().SubscriptionsOf(t.Context(), subArea); err != nil || len(list) != 1 {
		t.Fatalf("subscriptions after the refusal %+v %v", list, err)
	}
}

func TestJobFailedRedeliveredAfterRecovery(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	if err := r.Bus().EnsureJobFailed(t.Context(), subArea); err != nil {
		t.Fatal(err)
	}

	recordJobFailed(t, r, subArea, 11)
	recordJobFailed(t, r, "guard", 12)
	wantQueued(t, r, 1)

	recordJobFailed(t, r, subArea, 15)

	list := wantQueued(t, r, 2)

	for i, want := range []int64{11, 15} {
		if run, ok := bus.JobRun(list[i].Author); !ok || run != want {
			t.Errorf("message %d is of run %d %t, want %d", i, run, ok, want)
		}

		if list[i].Author != bus.JobAuthor(want) || !strings.Contains(list[i].Body, `"fingerprint":"f"`) {
			t.Errorf("message %d %+v", i, list[i])
		}
	}

	if _, ok := bus.JobRun("user"); ok {
		t.Error("a message of the user is a job run")
	}
}

const mechanic = "mechanic"

func recordPatrolError(t *testing.T, r *area.Runs, fingerprint string) {
	t.Helper()

	recordRuledError(t, r, fingerprint, "")
}

func recordRuledError(t *testing.T, r *area.Runs, fingerprint, rule string) {
	t.Helper()

	_, err := journal.Record(t.Context(), r.DB, &journal.Event{At: subStart, Kind: "patrol.error", Actor: "patrol",
		Text: "boom", Payload: journal.JSON(map[string]any{"key": "gitlab", "fingerprint": fingerprint, "rule": rule})})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMechanicSkipsRuleErrors(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	recordRuledError(t, r, "f1", "job")

	if got := mechanicMessages(t, r); len(got) != 0 {
		t.Fatalf("a rule's error reached the mechanic: %+v", got)
	}

	recordRuledError(t, r, "f2", "")

	if got := mechanicMessages(t, r); len(got) != 1 {
		t.Fatalf("%d messages for an error no rule answers, want 1: %+v", len(got), got)
	}
}

func mechanicMessages(t *testing.T, r *area.Runs) []area.Message {
	t.Helper()

	if err := r.Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	list, err := r.Messages(t.Context(), mechanic, 50, true)
	if err != nil {
		t.Fatal(err)
	}

	return list
}

func wantMechanicSubscription(t *testing.T, r *area.Runs) {
	t.Helper()

	list, err := r.Bus().SubscriptionsOf(t.Context(), mechanic)
	if err != nil || len(list) != 1 {
		t.Fatalf("subscriptions %+v %v", list, err)
	}

	if s := list[0]; s.Kind != "patrol.error" || !s.Standing || !s.Fixed || s.State != "open" {
		t.Fatalf("subscription %+v", s)
	}
}

func TestMechanicSubscribedToPatrolError(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	wantMechanicSubscription(t, r)

	if got := mechanicMessages(t, r); len(got) != 0 {
		t.Fatalf("messages before any error: %+v", got)
	}

	recordPatrolError(t, r, "f1")

	got := mechanicMessages(t, r)
	if len(got) != 1 || got[0].Author != "subscription" || !strings.Contains(got[0].Body, "patrol.log") ||
		!strings.Contains(got[0].Body, `"fingerprint":"f1"`) {
		t.Fatalf("messages %+v", got)
	}
}

func TestMechanicNewFingerprintOnly(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	recordPatrolError(t, r, "f1")
	recordPatrolError(t, r, "f1")

	if got := mechanicMessages(t, r); len(got) != 1 {
		t.Fatalf("%d messages for one fingerprint, want 1: %+v", len(got), got)
	}

	recordPatrolError(t, r, "f2")

	if got := mechanicMessages(t, r); len(got) != 2 {
		t.Fatalf("%d messages after a new fingerprint, want 2: %+v", len(got), got)
	}
}

func TestMechanicWokenByReturnedError(t *testing.T) {
	t.Parallel()

	now := subStart
	r := subRuns(t, filepath.Join(t.TempDir(), "patrol.db"), &now)

	recordPatrolError(t, r, "f1")

	if got := mechanicMessages(t, r); len(got) != 1 {
		t.Fatalf("%d messages for the first error, want 1: %+v", len(got), got)
	}

	_, err := journal.Record(t.Context(), r.DB, &journal.Event{At: subStart, Kind: "patrol.error", Actor: "patrol",
		Text: "boom", Payload: journal.JSON(map[string]any{"key": "gitlab", "fingerprint": "f1", "rule": "", "previous": subStart - 1})})
	if err != nil {
		t.Fatal(err)
	}

	if got := mechanicMessages(t, r); len(got) != 2 {
		t.Fatalf("%d messages after the error returned, want 2: %+v", len(got), got)
	}
}

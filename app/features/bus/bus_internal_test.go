package bus

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/sdk"
	"patrol/sdk/sdktest"
)

// fakeHost is the module's Host over a real database; agents are the names its registry knows.
type fakeHost struct {
	db     *sql.DB
	board  *dashboard.Keeper
	agents map[string]bool

	mu     sync.Mutex
	pruned []string
}

func (h *fakeHost) AgentKnown(name string) bool { return h.agents[name] }

func (*fakeHost) SessionExists(context.Context, string) (bool, error) { return false, nil }

func (*fakeHost) ItemState(context.Context, int64) (state string, found bool, err error) {
	return "", false, nil
}

func (*fakeHost) TaskStage(context.Context, string) (stage string, stageAt int64, found bool, err error) {
	return "", 0, false, nil
}

func newHost(t *testing.T) (h *fakeHost, work string) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	return &fakeHost{db: db}, pp.Work
}

func (h *fakeHost) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore("test", h.db)
}

func (*fakeHost) CheckRegistry() *checks.Registry { return nil }

func (*fakeHost) Ready(string) bool { return true }

func (*fakeHost) Dismiss(string) {}

func (*fakeHost) Push(...string) {}

func (*fakeHost) RunNow(...string) {}

func (*fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (*fakeHost) Failf(context.Context, string, string, ...any) {}

func (h *fakeHost) Board() *dashboard.Keeper { return h.board }

func (h *fakeHost) Prune(_ context.Context, feature string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.pruned = append(h.pruned, feature)

	return nil
}

// classOf is the class of m named name; the test fails without one.
func classOf(t *testing.T, m *features.Module, name string) *features.Reclaim {
	t.Helper()

	i := slices.IndexFunc(m.Reclaim, func(c features.Reclaim) bool { return c.Class == name })
	if i < 0 {
		t.Fatalf("no class %s", name)
	}

	return &m.Reclaim[i]
}

// addDelivery stores a message row and returns its id.
func addDelivery(t *testing.T, h *fakeHost, channel, transport, task string, item, replyTo, at int64) int64 {
	t.Helper()

	return addRow(t, h, "INSERT INTO delivery (at, channel, recipient, sender, body, transport, task, item, reply_to) "+
		"VALUES (?, ?, 'a', 'b', 'c', ?, ?, ?, ?)", at, channel, transport, task, item, replyTo)
}

// addAsk stores an old row to the user of kind in conversation and returns its id.
func addAsk(t *testing.T, h *fakeHost, kind, conversation string, at int64) int64 {
	t.Helper()

	return addRow(t, h, "INSERT INTO delivery (at, channel, recipient, sender, body, transport, kind, conversation) "+
		"VALUES (?, 'note', 'user', 'b', 'c', 'read', ?, ?)", at, kind, conversation)
}

func addRow(t *testing.T, h *fakeHost, query string, args ...any) int64 {
	t.Helper()

	res, err := h.db.ExecContext(t.Context(), query, args...)
	if err != nil {
		t.Fatal(err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func exists(t *testing.T, h *fakeHost, table string, id int64) bool {
	t.Helper()

	var n int
	if err := h.db.QueryRowContext(t.Context(), `SELECT count(*) FROM `+table+` WHERE id = ?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n == 1
}

func stateOf(t *testing.T, h *fakeHost, table string, id int64) string {
	t.Helper()

	col := "transport"
	if table == "subscription" {
		col = "state"
	}

	var s string
	if err := h.db.QueryRowContext(t.Context(), `SELECT `+col+` FROM `+table+` WHERE id = ?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}

	return s
}

// declaredHost is a fakeHost whose store has only the feature's own capabilities and tables.
type declaredHost struct{ *fakeHost }

func (h declaredHost) Store(string) *sdk.Store {
	m := Declaration()
	tables := slices.Clone(m.Keeps.Tables)

	for i := range m.Reclaim {
		tables = append(tables, m.Reclaim[i].Owns.Tables...)
	}

	owns := func(table string) bool { return slices.Contains(tables, table) }

	return features.NewStore(Name, Row().Caps, owns, h.db, nil, nil)
}

func TestDeliveryReadReadsListedHandoversOnly(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	h, work := newHost(t)
	m := New(declaredHost{h}, Config{Work: work}).Module()

	i := slices.IndexFunc(m.Commands, func(c sdk.Command) bool { return c.Name == sdk.CmdDeliveryRead })
	if i < 0 {
		t.Fatal("no delivery-read command")
	}

	add := func(kind string) int64 {
		t.Helper()

		id, err := bus.Insert(ctx, h.db, &bus.Row{At: 1, Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "s",
			Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAnswer, Kind: kind, Transport: bus.TransportDelivered})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	listed, unlisted, question := add(""), add(""), add(bus.KindQuestion)

	if _, err := m.Commands[i].Run(ctx, strconv.FormatInt(listed, 10)+" "+strconv.FormatInt(question, 10)); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Commands[i].Run(ctx, "x"); err == nil {
		t.Error("a non-numeric id was taken")
	}

	for id, want := range map[int64]string{listed: "read", unlisted: "delivered", question: "delivered"} {
		if got := stateOf(t, h, "delivery", id); got != want {
			t.Errorf("row %d is %q, want %q", id, got, want)
		}
	}
}

func TestBusPruneJobPrunesTheFeature(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work}).Module()

	i := slices.IndexFunc(m.Jobs, func(j features.Job) bool { return j.ID == JobBusPrune })
	if i < 0 {
		t.Fatal("no bus-prune job")
	}

	if err := m.Jobs[i].Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(h.pruned, []string{Name}) {
		t.Errorf("pruned %v; want the bus feature", h.pruned)
	}
}

func TestDeliveriesDropSettledPastKeep(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work}).Module()
	c := classOf(t, &m, classDeliveries)
	old, now := time.Now().Add(-40*24*time.Hour).Unix(), time.Now().Unix()

	read := addDelivery(t, h, "run", "read", "", 0, 0, old)
	note := addDelivery(t, h, "note", "read", "", 0, 0, old)
	failed := addDelivery(t, h, "run", "failed", "", 0, 0, old)
	answered := addAsk(t, h, "question", "answered", old)
	proposal := addAsk(t, h, "proposal", "answered", old)
	youngFailed := addDelivery(t, h, "run", "failed", "", 0, 0, now-3*24*3600)
	openProposal := addAsk(t, h, "proposal", "open", old)
	openQuestion := addAsk(t, h, "question", "open", old)
	queued := addDelivery(t, h, "run", "queued", "", 0, 0, old)
	delivered := addDelivery(t, h, "run", "delivered", "", 0, 0, old)
	session := addDelivery(t, h, "session", "read", "", 0, 0, old)
	recent := addDelivery(t, h, "run", "read", "", 0, 0, now)
	asked := addDelivery(t, h, "run", "read", "", 0, 0, old)
	reply := addDelivery(t, h, "run", "queued", "", 0, asked, old)
	// The rows of a live item and a live task are kept: the item and the task exist.
	live := addRow(t, h, `INSERT INTO item (id, created, updated, origin, title, category) VALUES (7, 1, 1, 'user', 't', 'bug')`)
	_ = live

	addRow(t, h, `INSERT INTO task (key) VALUES ('A-1')`)

	onItem := addDelivery(t, h, "item", "read", "", 7, 0, old)
	onTask := addDelivery(t, h, "run", "read", "A-1", 0, 0, old)

	if got, err := c.Held(t.Context(), time.Now(), c.Keep); err != nil || got.Count != 5 {
		t.Fatalf("held %+v, %v; want the read, session, failed and answered rows", got, err)
	}

	if _, err := c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64]bool{read: false, note: false, failed: false, answered: false, session: false, proposal: true,
		youngFailed: true, openProposal: true, openQuestion: true, queued: true, delivered: true, recent: true, asked: true,
		reply: true, onItem: true, onTask: true} {
		if exists(t, h, "delivery", id) != want {
			t.Errorf("delivery %d kept %t, want %t", id, !want, want)
		}
	}
}

func TestDeliveriesUseTheirTwoKeeps(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work, DeliveryKeep: 48 * time.Hour, DeliveryFailedKeep: 240 * time.Hour}).Module()
	c := classOf(t, &m, classDeliveries)
	days := func(n int64) int64 { return time.Now().Unix() - n*24*3600 }

	settledOld := addDelivery(t, h, "run", "read", "", 0, 0, days(5))
	settledNew := addDelivery(t, h, "run", "read", "", 0, 0, days(1))
	failedKept := addDelivery(t, h, "run", "failed", "", 0, 0, days(5))
	failedOld := addDelivery(t, h, "run", "failed", "", 0, 0, days(11))

	if c.Keep != 48*time.Hour {
		t.Fatalf("keep %s; want the settled keep, 48h", c.Keep)
	}

	if got, err := c.Held(t.Context(), time.Now(), c.Keep); err != nil || got.Count != 2 {
		t.Fatalf("held %+v, %v; want the old settled row and the old failed one", got, err)
	}

	if _, err := c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64]bool{settledOld: false, settledNew: true, failedKept: true, failedOld: false} {
		if exists(t, h, "delivery", id) != want {
			t.Errorf("delivery %d kept %t, want %t", id, !want, want)
		}
	}
}

func TestRowDeleteDropsSettled(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	h.board = dashboard.NewKeeper("", nil, nil)
	b := New(h, Config{Work: work})
	now := time.Now().Unix()

	settled := addDelivery(t, h, "run", "read", "", 0, 0, now)
	queued := addDelivery(t, h, "run", "queued", "", 0, 0, now)

	if err := b.row(t.Context(), CmdDeliveryDelete, strconv.FormatInt(settled, 10)); err != nil {
		t.Fatal(err)
	}

	if err := b.row(t.Context(), CmdDeliveryDelete, strconv.FormatInt(queued, 10)); err != nil {
		t.Fatal(err)
	}

	if exists(t, h, "delivery", settled) || !exists(t, h, "delivery", queued) {
		t.Errorf("settled row kept %t, queued row kept %t; want it dropped and the open one kept",
			exists(t, h, "delivery", settled), exists(t, h, "delivery", queued))
	}
}

func TestDeliveryKeepsDefaultToSevenDays(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work}).Module()

	if c := classOf(t, &m, classDeliveries); c.Keep != 7*24*time.Hour {
		t.Errorf("keep %s; want 168h", c.Keep)
	}
}

func TestBusJobEndsRowsAndListsFailures(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	h.board = dashboard.NewKeeper("", nil, nil)
	h.agents = map[string]bool{"a": true}
	b := New(h, Config{Work: work, Attempts: 3})
	ctx := t.Context()
	old := time.Now().Unix() - 3600

	spent := addDelivery(t, h, "run", "delivered", "", 0, 0, old)
	gone := addDelivery(t, h, "session", "delivered", "", 0, 0, old)
	addRow(t, h, `UPDATE delivery SET attempts = 3 WHERE id = ?`, spent)

	sub := addRow(t, h, `INSERT INTO subscription (subscriber, kind, text, state, created, closed_at, failures, reason)
		VALUES ('a', 'item.state', 't', 'failed', 1, 5, 5, 'boom')`)

	if err := b.sweep(ctx); err != nil {
		t.Fatal(err)
	}

	var got []dashboard.BusFailure

	h.board.View(func(bd *dashboard.Board) { got = bd.BusFailures })

	if len(got) != 2 || got[0].Table != "delivery" || got[0].ID != spent || got[1].Table != "subscription" || got[1].ID != sub {
		t.Fatalf("board failures %+v; want the failed delivery and the failed subscription", got)
	}

	if state := stateOf(t, h, "delivery", spent); state != "failed" {
		t.Errorf("spent row is %s; want failed", state)
	}

	if state := stateOf(t, h, "delivery", gone); state != "read" {
		t.Errorf("row to a gone session is %s; want closed", state)
	}

	if err := b.row(ctx, CmdDeliveryRetry, strconv.FormatInt(spent, 10)); err != nil {
		t.Fatal(err)
	}

	if err := b.row(ctx, CmdSubscriptionCancel, strconv.FormatInt(sub, 10)); err != nil {
		t.Fatal(err)
	}

	h.board.View(func(bd *dashboard.Board) { got = bd.BusFailures })

	if len(got) != 0 {
		t.Errorf("board failures %+v after Retry and Cancel; want none", got)
	}

	if state := stateOf(t, h, "delivery", spent); state != "queued" {
		t.Errorf("retried row is %s; want queued", state)
	}

	if state := stateOf(t, h, "subscription", sub); state != "cancelled" {
		t.Errorf("cancelled subscription is %s", state)
	}

	if err := b.row(ctx, CmdDeliveryRetry, "x"); err == nil {
		t.Error("a bad id went through")
	}
}

func TestSubscriptionsDropClosedPastKeep(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work}).Module()
	c := classOf(t, &m, classSubscriptions)
	old, now := time.Now().Add(-40*24*time.Hour).Unix(), time.Now().Unix()

	add := func(state string, fixed int, created, closedAt int64) int64 {
		return addRow(t, h, `INSERT INTO subscription (subscriber, kind, text, state, fixed, created, closed_at)
			VALUES ('a', 'k' || ?, 't', ?, ?, ?, ?)`, created+int64(fixed)+closedAt, state, fixed, created, closedAt)
	}

	closed, recent, open, fixed := add("fired", 0, old, old), add("fired", 0, old, now), add("open", 0, old, 0), add("fired", 1, old, old)

	if got, err := c.Held(t.Context(), time.Now(), c.Keep); err != nil || got.Count != 1 {
		t.Fatalf("held %+v, %v; want the one closed long ago", got, err)
	}

	if _, err := c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64]bool{closed: false, recent: true, open: true, fixed: true} {
		if exists(t, h, "subscription", id) != want {
			t.Errorf("subscription %d kept %t, want %t", id, !want, want)
		}
	}
}

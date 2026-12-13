package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/sdk"
	"patrol/sdk/sdktest"
)

// fakeHost is the module's Host over a real database.
type fakeHost struct {
	db, readDB *sql.DB
	board      *dashboard.Keeper

	mu   sync.Mutex
	woke []string
}

func newHost(t *testing.T) *fakeHost {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	return &fakeHost{db: db}
}

func (h *fakeHost) Store(string) *sdk.Store {
	if h.readDB != nil {
		return sdktest.OwnStore("test", h.db, h.readDB)
	}

	return sdktest.OwnStore("test", h.db)
}

func (*fakeHost) CheckRegistry() *checks.Registry { return nil }

func (*fakeHost) Ready(string) bool { return true }

func (*fakeHost) Dismiss(string) {}

func (*fakeHost) Push(...string) {}

func (h *fakeHost) RunNow(ids ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.woke = append(h.woke, ids...)
}

func (*fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (*fakeHost) Failf(context.Context, string, string, ...any) {}

func (h *fakeHost) Board() *dashboard.Keeper { return h.board }

func (*fakeHost) Inbox(context.Context) {}

func (*fakeHost) Prune(context.Context, string) error { return nil }

func (h *fakeHost) wokeIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return slices.Clone(h.woke)
}

// The player reads the journal from ReadDB: an event only the read handle holds reaches the board's Now lines.
func TestPlayReadsReadPool(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		h := newHost(t)
		dir := t.TempDir()

		read, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
		if err != nil {
			t.Fatal(err)
		}

		h.readDB = read
		h.board = dashboard.NewKeeper("", nil, nil)
		e := New(h, Config{})

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		go e.play(ctx)

		synctest.Wait()

		ev := &journal.Event{Kind: "session.busy", Actor: "patrol", At: time.Now().Unix(), Task: "K-1", Payload: json.RawMessage(`{}`)}
		if _, err := (journal.Log{DB: read}).Record(ctx, ev); err != nil {
			t.Fatal(err)
		}

		time.Sleep(3 * nowWatch)
		synctest.Wait()

		var got bool

		h.board.View(func(b *dashboard.Board) { _, got = b.Now["K-1"] })

		if !got {
			t.Fatal("the read handle's event never reached the Now lines")
		}
	})
}

// A call row, which journals no event, reaches the Now lines of its session and task.
func TestPlayShowsCallsOnNowLines(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		h := newHost(t)
		h.board = dashboard.NewKeeper("", nil, nil)
		e := New(h, Config{})

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		// The session's journal row carries SQLite's real clock and would outrank the call: it lands before play's marks.
		_, err := h.db.ExecContext(ctx, `INSERT INTO session (name, kind, state, task_key, started_at)
			VALUES ('item:3:coder:1', 'step', 'running', 'K-1', 1)`)
		if err != nil {
			t.Fatal(err)
		}

		go e.play(ctx)

		synctest.Wait()

		_, err = h.db.ExecContext(ctx, `INSERT INTO call (at, session, command, verdict, reason)
			VALUES (?, 'item:3:coder:1', 'git log', 'allow', '')`, time.Now().Unix())
		if err != nil {
			t.Fatal(err)
		}

		time.Sleep(3 * nowWatch)
		synctest.Wait()

		var task, session dashboard.NowLine

		h.board.View(func(b *dashboard.Board) { task, session = b.Now["K-1"], b.Now["item:3:coder:1"] })

		if task.Text != "› git log" || session.Text != "› git log" {
			t.Fatalf("task %q, session %q; the call never reached the Now lines of both", task.Text, session.Text)
		}
	})
}

// wakesOn plays the journal while a delivery of channel is inserted and returns what play woke within a second.
func wakesOn(t *testing.T, channel string) []string {
	t.Helper()

	var woke []string

	synctest.Test(t, func(t *testing.T) {
		h := newHost(t)
		h.board = dashboard.NewKeeper("", nil, nil)
		e := New(h, Config{})

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		go e.play(ctx)

		synctest.Wait()
		addDelivery(t, h, channel, time.Now().Unix())

		time.Sleep(time.Second)
		synctest.Wait()

		woke = h.wokeIDs()
	})

	return woke
}

func TestPlayWakesAreasOnRunDelivery(t *testing.T) {
	t.Parallel()

	if got := wakesOn(t, "run"); !slices.Equal(got, []string{dispatch.JobAreas}) {
		t.Fatalf("woke %v, want [areas]", got)
	}
}

func TestPlayWakesSessionsOnSessionDelivery(t *testing.T) {
	t.Parallel()

	if got := wakesOn(t, "session"); !slices.Equal(got, []string{dispatch.JobSessionUpkeep}) {
		t.Fatalf("woke %v, want [sessions]", got)
	}
}

func TestWakeJobs(t *testing.T) {
	t.Parallel()

	ev := func(kind, payload string) journal.Event {
		return journal.Event{Kind: kind, Payload: json.RawMessage(payload)}
	}

	for name, tc := range map[string]struct {
		list []journal.Event
		want []string
	}{
		"once a batch": {[]journal.Event{ev(journal.Say, `{"channel":"run"}`), ev(journal.SayQueued, `{"channel":"run"}`), ev(journal.Say, `{"channel":"session"}`), ev(journal.Say, `{"channel":"session"}`)}, []string{dispatch.JobAreas, dispatch.JobSessionUpkeep}},
		"item channel": {[]journal.Event{ev(journal.Say, `{"channel":"item"}`)}, nil},
		"other kind":   {[]journal.Event{ev(journal.SayDelivered, `{"channel":"run"}`), ev(journal.SessionBusy, `{"channel":"run"}`)}, nil},
		"bad payload":  {[]journal.Event{ev(journal.Say, `nope`), {Kind: journal.Say}}, nil},
	} {
		if got := deliveryJobs(tc.list); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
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

// addDelivery stores a queued message row of channel.
func addDelivery(t *testing.T, h *fakeHost, channel string, at int64) {
	t.Helper()

	_, err := h.db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, transport)
		VALUES (?, ?, 'a', 'b', 'c', 'queued')`, at, channel)
	if err != nil {
		t.Fatal(err)
	}
}

// settledLines leaves h's journal with lines of a done item 31 and 29 days old.
func settledLines(t *testing.T, h *fakeHost, now time.Time) {
	t.Helper()

	for _, q := range []string{
		`DELETE FROM subscription`,
		`DELETE FROM event`,
		`INSERT INTO item (id, created, updated, category, origin, title, state) VALUES (1, 1, 1, 'bug', 'user', 'shut', 'done')`,
	} {
		if _, err := h.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	for _, days := range []int{31, 29} {
		_, err := h.db.ExecContext(t.Context(), `INSERT INTO event (at, kind, actor, item) VALUES (?, 'item.state', 'lead', 1)`,
			now.Add(-time.Duration(days)*24*time.Hour).Unix())
		if err != nil {
			t.Fatal(err)
		}
	}
}

// The journal class counts through ReadDB: a stale line only the read handle holds is counted.
func TestJournalHeldReadsReadPool(t *testing.T) {
	t.Parallel()

	h := newHost(t)
	dir := t.TempDir()

	read, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	settledLines(t, &fakeHost{db: read}, now)

	h.readDB = read
	m := New(h, Config{JournalKeep: 720 * time.Hour, ChatterKeep: 720 * time.Hour}).Module()
	c := classOf(t, &m, classJournal)

	if got, err := c.Held(t.Context(), now, c.Keep); err != nil || got.Count != 1 {
		t.Fatalf("held %+v, %v; want the 31-day-old line only the read handle holds", got, err)
	}
}

func TestOutcomesKeepPageIDs(t *testing.T) {
	t.Parallel()

	h := newHost(t)
	now := time.Now()
	act := func(kind, id, outcome string, at time.Time) {
		t.Helper()

		payload := map[string]string{"target": "DEMO-1", "outcome": outcome}
		if id != "" {
			payload["id"] = id
		}

		if _, err := journal.Record(t.Context(), h.db, &journal.Event{Kind: kind, Actor: "user", At: at.Unix(),
			Payload: journal.JSON(payload)}); err != nil {
			t.Fatal(err)
		}
	}

	act("act.start", "b-old", "boom", now.Add(-20*time.Minute))
	act("act.dismiss", "b-1", "bad argument", now.Add(-5*time.Minute))

	for i := range outcomeLimit {
		act("act.focus", "b-n"+strconv.Itoa(i), actOK, now.Add(-time.Minute))
	}

	act("act.intake", "", "boom", now)

	m := New(h, Config{}).Module()

	got, err := m.Sections[1].Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if view := m.Sections[1].View; reflect.TypeOf(view) != reflect.TypeOf(got) {
		t.Errorf("View is %T, Build returns %T", view, got)
	}

	list, ok := got.([]Outcome)
	if !ok || len(list) != outcomeLimit-1 {
		t.Fatalf("outcomes %+v, want the %d newest with an id", got, outcomeLimit-1)
	}

	if first, last := list[0], list[len(list)-1]; first.ID != "b-n1" || last.ID != "b-n49" || !last.OK || last.Cmd != "focus" ||
		last.Target != "DEMO-1" || last.Error != "" {
		t.Errorf("first %+v, last %+v", first, last)
	}

	h2 := newHost(t)
	h = h2

	act("act.start", "b-old", "boom", now.Add(-20*time.Minute))
	act("act.dismiss", "b-1", "bad argument", now.Add(-5*time.Minute))

	got, err = New(h2, Config{}).Module().Sections[1].Build(t.Context())
	if list, ok = got.([]Outcome); err != nil || !ok || len(list) != 1 ||
		list[0] != (Outcome{ID: "b-1", Cmd: "dismiss", Target: "DEMO-1", Error: "bad argument", At: now.Add(-5 * time.Minute).Unix()}) {
		t.Errorf("outcomes %+v, %v; want the failed dismiss only", got, err)
	}
}

func TestJournalClassUsesConfiguredKeep(t *testing.T) {
	t.Parallel()

	h := newHost(t)
	m := New(h, Config{JournalKeep: 720 * time.Hour, ChatterKeep: 720 * time.Hour}).Module()
	c := classOf(t, &m, classJournal)
	now := time.Now()

	settledLines(t, h, now)

	if got, err := c.Held(t.Context(), now, c.Keep); c.Keep != 720*time.Hour || err != nil || got.Count != 1 {
		t.Fatalf("keep %s, held %+v, %v; want 720h and the 31-day-old line", c.Keep, got, err)
	}

	if _, err := c.Drop(t.Context(), now, c.Keep); err != nil {
		t.Fatal(err)
	}

	var left, oldest int64
	if err := h.db.QueryRowContext(t.Context(), `SELECT count(*), min(at) FROM event`).Scan(&left, &oldest); err != nil {
		t.Fatal(err)
	}

	if left != 1 || oldest < now.Add(-30*24*time.Hour).Unix() {
		t.Errorf("%d lines left, the oldest at %d; want only the 29-day-old one", left, oldest)
	}
}

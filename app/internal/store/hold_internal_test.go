package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type captureHandler struct {
	mu    sync.Mutex
	lines []string
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

//nolint:gocritic // slog.Handler's signature
func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.lines = append(h.lines, r.Message)

	return nil
}

func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *captureHandler) WithGroup(string) slog.Handler { return h }

func (h *captureHandler) held() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	var out []string

	for _, l := range h.lines {
		if strings.HasPrefix(l, "writer held ") {
			out = append(out, l)
		}
	}

	return out
}

func (h *captureHandler) waits() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	var out []string

	for _, l := range h.lines {
		if strings.HasPrefix(l, "writer wait ") {
			out = append(out, l)
		}
	}

	return out
}

func shortWaits(db *sql.DB, wait, pause time.Duration) {
	s := stateOf(db)
	s.timings.waitLog, s.timings.waitPause = wait, pause
}

// captureLog sends the log lines of the pools to one handler.
func captureLog(dbs ...*sql.DB) *captureHandler {
	h := &captureHandler{}

	for _, db := range dbs {
		stateOf(db).log = slog.New(h)
	}

	return h
}

func shortHolds(db *sql.DB, log, every time.Duration) {
	s := stateOf(db)
	s.timings.holdLog, s.timings.holdLogEvery = log, every
}

// holdRowsOpen keeps a query's Rows open for wait; a hold it opens names holdRowsOpen.
func holdRowsOpen(t *testing.T, q Querier, wait time.Duration) {
	t.Helper()

	rows, err := q.QueryContext(t.Context(), `SELECT 1 UNION ALL SELECT 2`)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	time.Sleep(wait)

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRowsHoldLogged(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		db := openTemp(t)
		logs := captureLog(db)

		rows, err := db.QueryContext(t.Context(), `SELECT 1 UNION ALL SELECT 2`)
		if err != nil {
			t.Fatal(err)
		}

		defer func() { _ = rows.Close() }()

		time.Sleep(1500 * time.Millisecond)

		// The caller inside a bubble is the test's closure.
		got := logs.held()
		if len(got) != 1 || !strings.Contains(got[0], " by store.TestOpenRowsHoldLogged.func1, still open") {
			t.Fatalf("lines while Rows open = %q", got)
		}

		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}

		_ = rows.Close()

		got = logs.held()
		if len(got) != 2 || !strings.HasSuffix(got[1], "s by store.TestOpenRowsHoldLogged.func1") || got[1] == got[0] {
			t.Fatalf("lines after Close = %q, want the final duration", got)
		}
	})
}

func TestHoldLogRateLimited(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		db := openTemp(t)
		logs := captureLog(db)
		shortHolds(db, 50*time.Millisecond, time.Minute)

		if _, err := db.ExecContext(t.Context(), `SELECT 1`); err != nil {
			t.Fatal(err)
		}

		if got := logs.held(); len(got) != 0 {
			t.Fatalf("short hold logged %q", got)
		}

		for range 2 {
			holdRowsOpen(t, db, 100*time.Millisecond)
		}

		got := logs.held()
		if len(got) != 2 || !strings.HasSuffix(got[0], ", still open") || strings.HasSuffix(got[1], ", still open") {
			t.Fatalf("two long holds logged %q, want the first one's open and final lines only", got)
		}
	})
}

func TestTxHoldNamesCaller(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		db := openTemp(t)
		logs := captureLog(db)
		shortHolds(db, 50*time.Millisecond, 0)

		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}

		holdRowsOpen(t, tx, 100*time.Millisecond)

		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}

		// The caller inside a bubble is the test's closure.
		got := logs.held()
		if len(got) != 2 || !strings.HasSuffix(got[0], " by store.TestTxHoldNamesCaller.func1, still open") ||
			!strings.HasSuffix(got[1], " by store.TestTxHoldNamesCaller.func1") {
			t.Fatalf("lines = %q, want the open and the committed Tx hold only", got)
		}
	})
}

// endHold is a Tx hold on db that began took ago and ends now.
func endHold(db *sql.DB, label string, took time.Duration) {
	noteOpen(db, label, time.Now().Add(-took))()
}

func holdLabels(hs []Hold) []string {
	out := make([]string, 0, len(hs))
	for _, h := range hs {
		out = append(out, h.Label)
	}

	return out
}

func TestWriterHoldsKeepsHoldsOver100ms(t *testing.T) {
	t.Parallel()

	db := openTemp(t)

	if got := WriterHolds(db); len(got) != 0 {
		t.Fatalf("holds before any Tx = %+v", got)
	}

	endHold(db, "short", 20*time.Millisecond)
	endHold(db, "long", 150*time.Millisecond)

	got := WriterHolds(db)
	if len(got) != 1 || got[0].Label != "long" || got[0].Open || got[0].Took < 150*time.Millisecond || got[0].At.IsZero() {
		t.Fatalf("holds = %+v, want the long one finished", got)
	}
}

func TestWriterHoldsCapsAt50(t *testing.T) {
	t.Parallel()

	db := openTemp(t)

	for i := range holdRing + 1 {
		endHold(db, fmt.Sprintf("h%d", i), 200*time.Millisecond)
	}

	got := holdLabels(WriterHolds(db))
	if len(got) != holdRing || got[0] != "h50" || got[holdRing-1] != "h1" {
		t.Fatalf("holds = %v, want h50 down to h1", got)
	}
}

func checkOpenFirst(t *testing.T, name string, got []Hold) {
	t.Helper()

	if len(got) < 2 || !got[0].Open || !strings.HasSuffix(got[0].Label, "TestWriterHoldsOpenFirst") ||
		got[0].Took < 20*time.Millisecond || got[1].Open {
		t.Errorf("%s: holds = %+v, want the open Tx first", name, got)
	}
}

func TestWriterHoldsOpenFirst(t *testing.T) {
	t.Parallel()

	db := openTemp(t)
	endHold(db, "done", 300*time.Millisecond)

	for name, fail := range map[string]error{"commit": nil, "rollback": context.Canceled} {
		err := Tx(t.Context(), db, func(context.Context, *sql.Tx) error {
			time.Sleep(20 * time.Millisecond)
			checkOpenFirst(t, name, WriterHolds(db))

			return fail
		})
		if !errors.Is(err, fail) {
			t.Fatalf("%s: Tx = %v", name, err)
		}

		got := WriterHolds(db)
		if len(got) == 0 || got[len(got)-1].Label != "done" {
			t.Fatalf("%s: holds after the Tx = %+v, want done last", name, got)
		}

		for _, h := range got {
			if h.Open {
				t.Fatalf("%s: holds after the Tx = %+v, want none open", name, got)
			}
		}
	}
}

func TestWriterHeldUnchangedByRing(t *testing.T) {
	t.Parallel()

	db := openTemp(t)

	for _, h := range []struct {
		label string
		took  time.Duration
	}{{"a", 300 * time.Millisecond}, {"b", 200 * time.Millisecond}} {
		noteHold(db, h.label, h.took)
		endHold(db, h.label, h.took)
	}

	if label, took := WriterHeld(db); label != "a" || took != 300*time.Millisecond {
		t.Fatalf("WriterHeld = %q, %v, want a, 300ms", label, took)
	}

	if label, took := WriterHeld(db); label != "" || took != 0 {
		t.Fatalf("second WriterHeld = %q, %v, want it reset", label, took)
	}

	if got := holdLabels(WriterHolds(db)); len(got) != 2 || got[0] != "b" || got[1] != "a" {
		t.Fatalf("holds after WriterHeld = %v, want b, a", got)
	}
}

func TestPlainExecHoldNamesCaller(t *testing.T) {
	t.Parallel()

	db := openTemp(t)
	logs := captureLog(db)
	shortHolds(db, time.Millisecond, 0)

	_, err := db.ExecContext(t.Context(),
		`WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 1000000) SELECT count(*) FROM c`)
	if err != nil {
		t.Fatal(err)
	}

	got := logs.held()
	if len(got) == 0 {
		t.Fatal("long Exec logged nothing")
	}

	for _, l := range got {
		if !strings.Contains(l, " by store.TestPlainExecHoldNamesCaller") {
			t.Fatalf("line %q names another caller", l)
		}
	}
}

func TestWriterWaitLoggedPastRateLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		db := openTemp(t)
		logs := captureLog(db)
		shortHolds(db, 50*time.Millisecond, time.Minute)
		shortWaits(db, 200*time.Millisecond, 10*time.Millisecond)

		holdRowsOpen(t, db, 100*time.Millisecond)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			WatchWriter(ctx, db)
			close(done)
		}()

		holdRowsOpen(t, db, time.Second)
		cancel()
		<-done

		if got := logs.held(); len(got) != 2 {
			t.Fatalf("writer held lines %q, want the first hold's two", got)
		}

		got := logs.waits()
		if len(got) != 1 || !strings.Contains(got[0], ", held now by store.holdRowsOpen for ") {
			t.Fatalf("writer wait lines %q, want one naming the open holder", got)
		}
	})
}

func TestPoolsDoNotShareState(t *testing.T) {
	t.Parallel()

	a, b := openTemp(t), openTemp(t)
	noteHold(a, "a.Held", time.Second)
	endHold(a, "a.Done", time.Second)
	noteQuery(a, "a.Query", time.Second)

	tx, err := a.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = tx.Rollback() }()

	done := noteOpen(a, "a.Open", time.Now())
	defer done()

	if label, _ := WriterHeld(b); label != "" {
		t.Errorf("WriterHeld of the other pool = %q", label)
	}

	if got := WriterHolds(b); len(got) != 0 {
		t.Errorf("holds of the other pool = %+v", got)
	}

	if s, ok := statOf(b, "a.Query"); ok {
		t.Errorf("census of the other pool = %+v", s)
	}

	if line := waitLine(b, time.Now(), tally(b)); strings.Contains(line, "held now by") {
		t.Errorf("wait line of the other pool = %q", line)
	}

	if label, _ := WriterHeld(a); label != "a.Held" {
		t.Errorf("WriterHeld = %q, want a.Held", label)
	}

	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	stateOf(a).querySample, stateOf(b).querySample = 2, 2

	for _, db := range []*sql.DB{a, b} {
		censusFast(t, db)

		if s, ok := statOf(db, "store.censusFast"); ok {
			t.Errorf("first of 2 sampled statements counted as %+v", s)
		}
	}
}

func TestWriterWaitSumsShortHolds(t *testing.T) {
	t.Parallel()

	db := openTemp(t)
	before := tally(db)

	for range 2 {
		noteQuery(db, "a.One", time.Second)
	}

	noteQuery(db, "b.Two", 3*time.Second)
	noteQuery(db, "c.Three", 500*time.Millisecond)
	noteQuery(db, "d.Four", 100*time.Millisecond)
	noteQuery(db, "e.Five", 2*time.Second)

	line := waitLine(db, time.Now(), before)

	if want := "most: b.Two 3s in 1; a.One 2s in 2; e.Five 2s in 1"; !strings.Contains(line, want) {
		t.Errorf("line %q, want %q", line, want)
	}

	if strings.Contains(line, "c.Three") || strings.Contains(line, "d.Four") {
		t.Errorf("line %q names more than %d callers", line, waitTop)
	}
}

func TestWriterWaitQuietWhenFree(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		db := openTemp(t)
		logs := captureLog(db)
		shortWaits(db, 200*time.Millisecond, 10*time.Millisecond)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			WatchWriter(ctx, db)
			close(done)
		}()

		time.Sleep(10 * time.Second)
		cancel()
		<-done

		if got := logs.waits(); len(got) != 0 {
			t.Errorf("writer wait lines %q on a free writer", got)
		}
	})
}

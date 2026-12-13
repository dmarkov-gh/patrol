package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
)

const holdRound = 100 * time.Millisecond

// The holdTimings of a pool.
const (
	holdLog      = time.Second
	holdLogEvery = time.Minute
	waitLog      = 5 * time.Second
	waitPause    = 500 * time.Millisecond
)

// holdConnector opens a pool's connections, which count their statements by caller; with logHolds they log holds past holdLog.
type holdConnector struct {
	drv      driver.Driver
	dsn      string
	logHolds bool
	db       *sql.DB // the pool it opens, set once after sql.OpenDB
	state    *poolState

	mu   sync.Mutex
	last time.Time

	openMu sync.Mutex
	opened map[*hold]struct{} // the holds in progress, for the writer watcher
}

func newHoldConnector(dsn string, logHolds bool) (*holdConnector, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlite driver: %w", err)
	}

	drv := db.Driver()
	_ = db.Close()

	c := &holdConnector{drv: drv, dsn: dsn, logHolds: logHolds}
	c.state = &poolState{
		conn:        c,
		timings:     holdTimings{holdLog: holdLog, holdLogEvery: holdLogEvery, waitLog: waitLog, waitPause: waitPause},
		querySample: 1,
		census:      map[string]*QueryStat{},
		migrations:  sync.OnceValues(readMigrations),
	}

	return c, nil
}

func (c *holdConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	return &holdConn{Conn: conn, c: c}, nil
}

func (c *holdConnector) Driver() driver.Driver { return poolDriver{Driver: c.drv, state: c.state} }

type hold struct {
	c     *holdConnector
	label string
	start time.Time
	timer *time.Timer

	mu     sync.Mutex
	ended  bool
	logged bool // the still-open line went out, so the final line passes the rate limit
}

func (c *holdConnector) begin(label string) *hold {
	h := &hold{c: c, label: label, start: time.Now()}
	h.timer = time.AfterFunc(c.state.timings.holdLog, h.stillOpen)

	c.openMu.Lock()
	defer c.openMu.Unlock()

	if c.opened == nil {
		c.opened = map[*hold]struct{}{}
	}

	c.opened[h] = struct{}{}

	return h
}

// oldestOpen is the label and age of the oldest hold in progress at now.
func (c *holdConnector) oldestOpen(now time.Time) (label string, age time.Duration, ok bool) {
	c.openMu.Lock()
	defer c.openMu.Unlock()

	for h := range c.opened {
		if a := now.Sub(h.start); !ok || a > age {
			label, age, ok = h.label, a, true
		}
	}

	return label, age, ok
}

func (h *hold) stillOpen() {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !h.ended {
		h.logged = h.c.log(h.label, time.Since(h.start), true, false)
	}
}

// end closes the hold; a nil hold does nothing.
func (h *hold) end() {
	if h == nil {
		return
	}

	h.timer.Stop()

	h.c.openMu.Lock()
	delete(h.c.opened, h)
	h.c.openMu.Unlock()

	h.mu.Lock()
	ended, logged := h.ended, h.logged
	h.ended = true
	h.mu.Unlock()

	if took := time.Since(h.start); !ended && took > h.c.state.timings.holdLog {
		h.c.log(h.label, took, false, logged)
	}
}

// log writes the line to the pool's logger unless one went out within holdLogEvery and force is off; it reports whether it wrote.
func (c *holdConnector) log(label string, took time.Duration, open, force bool) bool {
	c.mu.Lock()

	now := time.Now()
	if !force && !c.last.IsZero() && now.Sub(c.last) < c.state.timings.holdLogEvery {
		c.mu.Unlock()

		return false
	}

	c.last = now
	c.mu.Unlock()

	msg := fmt.Sprintf("writer held %s by %s", took.Round(holdRound), label)
	if open {
		msg += ", still open"
	}

	c.state.logger().Warn(msg)

	return true
}

// holdConn starts a hold at each statement outside a transaction and at each transaction.
type holdConn struct {
	driver.Conn

	c    *holdConnector
	inTx atomic.Bool
}

func (hc *holdConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	ex, ok := hc.Conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}

	h := hc.begin()
	defer h.end()

	defer hc.c.probe(h).end()

	return ex.ExecContext(ctx, query, args) //nolint:wrapcheck // the driver's own error
}

func (hc *holdConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	q, ok := hc.Conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}

	h := hc.begin()
	p := hc.c.probe(h)

	rows, err := q.QueryContext(ctx, query, args)
	if err != nil || (h == nil && p == nil) {
		h.end()
		p.end()

		return rows, err //nolint:wrapcheck // the driver's own error
	}

	return &holdRows{Rows: rows, h: h, p: p}, nil
}

func (hc *holdConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if p, ok := hc.Conn.(driver.ConnPrepareContext); ok {
		return p.PrepareContext(ctx, query) //nolint:wrapcheck // the driver's own error
	}

	return hc.Prepare(query) //nolint:wrapcheck // the driver's own error
}

func (hc *holdConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	h := hc.hold()

	var (
		tx  driver.Tx
		err error
	)

	if b, ok := hc.Conn.(driver.ConnBeginTx); ok {
		tx, err = b.BeginTx(ctx, opts)
	} else {
		tx, err = hc.Begin()
	}

	if err != nil {
		h.end()

		return nil, err //nolint:wrapcheck // the driver's own error
	}

	hc.inTx.Store(true)

	return &holdTx{Tx: tx, h: h, conn: hc}, nil
}

func (hc *holdConn) Ping(ctx context.Context) error {
	if p, ok := hc.Conn.(driver.Pinger); ok {
		return p.Ping(ctx) //nolint:wrapcheck // the driver's own error
	}

	return nil
}

func (hc *holdConn) ResetSession(ctx context.Context) error {
	if r, ok := hc.Conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx) //nolint:wrapcheck // the driver's own error
	}

	return nil
}

func (hc *holdConn) IsValid() bool {
	if v, ok := hc.Conn.(driver.Validator); ok {
		return v.IsValid()
	}

	return true
}

func (hc *holdConn) CheckNamedValue(nv *driver.NamedValue) error {
	if c, ok := hc.Conn.(driver.NamedValueChecker); ok {
		return c.CheckNamedValue(nv) //nolint:wrapcheck // the driver's own error
	}

	return driver.ErrSkip
}

func (hc *holdConn) begin() *hold {
	if hc.inTx.Load() {
		return nil
	}

	return hc.hold()
}

// hold starts a hold named for the caller; nil when the pool logs none.
func (hc *holdConn) hold() *hold {
	if !hc.c.logHolds {
		return nil
	}

	return hc.c.begin(caller())
}

type holdTx struct {
	driver.Tx

	h    *hold
	conn *holdConn
}

func (t *holdTx) Commit() error {
	defer t.done()

	return t.Tx.Commit() //nolint:wrapcheck // the driver's own error
}

func (t *holdTx) Rollback() error {
	defer t.done()

	return t.Tx.Rollback() //nolint:wrapcheck // the driver's own error
}

func (t *holdTx) done() {
	t.conn.inTx.Store(false)
	t.h.end()
}

// holdRows forwards the column type interfaces with database/sql's own fallbacks.
type holdRows struct {
	driver.Rows

	h *hold
	p *probe
}

func (r *holdRows) Close() error {
	defer r.h.end()
	defer r.p.end()

	return r.Rows.Close() //nolint:wrapcheck // the driver's own error
}

func (r *holdRows) ColumnTypeScanType(index int) reflect.Type {
	if c, ok := r.Rows.(driver.RowsColumnTypeScanType); ok {
		return c.ColumnTypeScanType(index)
	}

	return reflect.TypeFor[any]()
}

func (r *holdRows) ColumnTypeDatabaseTypeName(index int) string {
	if c, ok := r.Rows.(driver.RowsColumnTypeDatabaseTypeName); ok {
		return c.ColumnTypeDatabaseTypeName(index)
	}

	return ""
}

func (r *holdRows) ColumnTypeLength(index int) (int64, bool) {
	if c, ok := r.Rows.(driver.RowsColumnTypeLength); ok {
		return c.ColumnTypeLength(index)
	}

	return 0, false
}

func (r *holdRows) ColumnTypeNullable(index int) (nullable, ok bool) {
	if c, isC := r.Rows.(driver.RowsColumnTypeNullable); isC {
		return c.ColumnTypeNullable(index)
	}

	return false, false
}

func (r *holdRows) ColumnTypePrecisionScale(index int) (precision, scale int64, ok bool) {
	if c, isC := r.Rows.(driver.RowsColumnTypePrecisionScale); isC {
		return c.ColumnTypePrecisionScale(index)
	}

	return 0, 0, false
}

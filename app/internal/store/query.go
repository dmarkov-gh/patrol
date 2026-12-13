package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	busyTries = 20
	busyPause = 50 * time.Millisecond
	// busyBudget ends the retries once the first attempt's wait (the DSN's busy_timeout) has passed.
	busyBudget = 10 * time.Second

	jitterDiv   = 2
	primaryCode = 0xff // the low byte of an extended result code is the primary one
)

// Querier is what a query runs on: the *sql.DB or the *sql.Tx of a Tx call.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Scanner is a *sql.Row or *sql.Rows.
type Scanner interface {
	Scan(dest ...any) error
}

var (
	// ErrNotFound is One's answer to a query that returned no row.
	ErrNotFound = errors.New("not found")

	// ErrDBInTx: the DB holds one connection, so a query on it while a Tx is open on the same context would block forever.
	ErrDBInTx = errors.New("query on the DB inside its open transaction")

	errJSONSource = errors.New("json column: unsupported source")
)

type txKey struct{}

// Tx runs fn in an immediate transaction, committed when fn returns nil and rolled back on an error or a panic.
func Tx(ctx context.Context, db *sql.DB, fn func(ctx context.Context, tx *sql.Tx) error) error {
	if inTx(ctx) {
		return ErrDBInTx
	}

	tx, err := begin(ctx, db, busyTries, busyPause)
	if err != nil {
		return err
	}
	// A recovered panic would otherwise keep the single connection in the transaction.
	defer func() { _ = tx.Rollback() }()

	label, began := caller(), time.Now()
	defer noteOpen(db, label, began)()
	defer func() { noteHold(db, label, time.Since(began)) }()

	err = fn(context.WithValue(ctx, txKey{}, true), tx)
	if err != nil {
		return err
	}

	err = tx.Commit()
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

// begin starts a transaction, retrying while the database is busy: up to tries attempts, pausing pause/2 to 1.5*pause between them.
func begin(ctx context.Context, db *sql.DB, tries int, pause time.Duration) (*sql.Tx, error) {
	var err error

	start := time.Now()

	for attempt := range tries {
		var tx *sql.Tx

		tx, err = db.BeginTx(ctx, nil)
		if err == nil {
			return tx, nil
		}

		if !isBusy(err) || attempt == tries-1 || time.Since(start) >= busyBudget {
			break
		}

		wait := pause/jitterDiv + rand.N(pause) //nolint:gosec // jitter, not security

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("begin: %w", ctx.Err())
		case <-time.After(wait):
		}
	}

	return nil, fmt.Errorf("begin: %w", err)
}

func isBusy(err error) bool {
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}

	code := se.Code() & primaryCode

	return code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED
}

func inTx(ctx context.Context) bool {
	on, _ := ctx.Value(txKey{}).(bool)

	return on
}

func guard(ctx context.Context, q Querier) error {
	if _, isDB := q.(*sql.DB); isDB && inTx(ctx) {
		return ErrDBInTx
	}

	return nil
}

// All runs query and scans every row with scan.
func All[T any](ctx context.Context, q Querier, scan func(Scanner) (T, error), query string, args ...any) ([]T, error) {
	err := guard(ctx, q)
	if err != nil {
		return nil, err
	}

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []T

	for rows.Next() {
		v, serr := scan(rows)
		if serr != nil {
			return nil, serr
		}

		out = append(out, v)
	}

	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("rows: %w", err)
	}

	return out, nil
}

// One runs query and scans its first row with scan; ErrNotFound when there is none.
func One[T any](ctx context.Context, q Querier, scan func(Scanner) (T, error), query string, args ...any) (T, error) {
	var zero T

	err := guard(ctx, q)
	if err != nil {
		return zero, err
	}

	v, err := scan(q.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return zero, ErrNotFound
	}

	return v, err
}

// Exec runs a statement that returns no rows.
func Exec(ctx context.Context, q Querier, query string, args ...any) (sql.Result, error) {
	err := guard(ctx, q)
	if err != nil {
		return nil, err
	}

	return q.ExecContext(ctx, query, args...)
}

// JSON stores V as JSON text; a nil slice or map is written as [] or {}, so a json_valid CHECK holds.
type JSON[T any] struct {
	V T
}

func (j JSON[T]) Value() (driver.Value, error) {
	b, err := json.Marshal(j.V)
	if err != nil {
		return nil, fmt.Errorf("json column: %w", err)
	}

	if string(b) == "null" {
		switch reflect.TypeFor[T]().Kind() { //nolint:exhaustive // only nil-able collections get an empty literal
		case reflect.Map:
			return "{}", nil
		case reflect.Slice:
			return "[]", nil
		}
	}

	return string(b), nil
}

func (j *JSON[T]) Scan(src any) error {
	var b []byte

	switch s := src.(type) {
	case nil:
		return nil
	case string:
		b = []byte(s)
	case []byte:
		b = s
	default:
		return fmt.Errorf("%w: %T", errJSONSource, src)
	}

	if len(b) == 0 {
		return nil
	}

	err := json.Unmarshal(b, &j.V)
	if err != nil {
		return fmt.Errorf("json column: %w", err)
	}

	return nil
}

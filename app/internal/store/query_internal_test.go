package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"patrol/internal/paths"
)

func openTest(t *testing.T, p *paths.Paths) (*sql.DB, error) {
	t.Helper()

	if err := Migrate(t.Context(), p, t.TempDir(), "test"); err != nil {
		return nil, err
	}

	db, err := Open(p)
	if err != nil {
		return nil, err
	}

	t.Cleanup(func() { _ = db.Close() })

	return db, nil
}

func openTemp(t *testing.T) *sql.DB {
	t.Helper()

	db, err := openTest(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return db
}

func scanMark(s Scanner) (string, error) {
	var v string

	err := s.Scan(&v)

	return v, err
}

var errBoom = errors.New("boom")

func TestTxCommitsAndRollsBack(t *testing.T) {
	t.Parallel()

	db, ctx := openTemp(t), t.Context()

	err := Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := Exec(ctx, tx, `INSERT INTO mark (name, value, at) VALUES ('a', 'kept', 0)`)

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	err = Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		_, xerr := Exec(ctx, tx, `INSERT INTO mark (name, value, at) VALUES ('b', 'dropped', 0)`)
		if xerr != nil {
			return xerr
		}

		return errBoom
	})
	if !errors.Is(err, errBoom) {
		t.Fatalf("Tx = %v, want %v", err, errBoom)
	}

	got, err := All(ctx, db, scanMark, `SELECT value FROM mark ORDER BY name`)
	if err != nil || len(got) != 1 || got[0] != "kept" {
		t.Fatalf("marks = %v, %v; want [kept]", got, err)
	}
}

func TestTxRollsBackOnPanic(t *testing.T) {
	t.Parallel()

	db, ctx := openTemp(t), t.Context()

	got := func() (got any) {
		defer func() { got = recover() }()

		_ = Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := Exec(ctx, tx, `INSERT INTO mark (name, value, at) VALUES ('a', 'dropped', 0)`); err != nil {
				t.Error(err)
			}

			panic(errBoom)
		})

		return nil
	}()
	if got != any(errBoom) {
		t.Fatalf("recovered %v, want %v", got, errBoom)
	}

	short, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	err := Tx(short, db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := Exec(ctx, tx, `INSERT INTO mark (name, value, at) VALUES ('b', 'kept', 0)`)

		return err
	})
	if err != nil {
		t.Fatalf("Tx after a panic = %v", err)
	}

	marks, err := All(ctx, db, scanMark, `SELECT value FROM mark`)
	if err != nil || len(marks) != 1 || marks[0] != "kept" {
		t.Fatalf("marks = %v, %v; want [kept]", marks, err)
	}
}

// The DB holds one connection: a query on it inside an open Tx must fail fast instead of blocking.
func TestDBInsideTxFails(t *testing.T) {
	t.Parallel()

	db, ctx := openTemp(t), t.Context()

	err := Tx(ctx, db, func(ctx context.Context, _ *sql.Tx) error {
		if _, err := All(ctx, db, scanMark, `SELECT value FROM mark`); !errors.Is(err, ErrDBInTx) {
			t.Errorf("All on DB in Tx = %v, want ErrDBInTx", err)
		}

		if _, err := Exec(ctx, db, `DELETE FROM mark`); !errors.Is(err, ErrDBInTx) {
			t.Errorf("Exec on DB in Tx = %v, want ErrDBInTx", err)
		}

		return Tx(ctx, db, func(context.Context, *sql.Tx) error { return nil })
	})
	if !errors.Is(err, ErrDBInTx) {
		t.Fatalf("nested Tx = %v, want ErrDBInTx", err)
	}
}

func TestOneNotFound(t *testing.T) {
	t.Parallel()

	db, ctx := openTemp(t), t.Context()

	_, err := One(ctx, db, scanMark, `SELECT value FROM mark WHERE name = 'none'`)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("One = %v, want ErrNotFound", err)
	}
}

func TestJSONEmptyCollections(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		v    driver.Valuer
		want string
	}{
		"nil slice": {JSON[[]string]{}, "[]"},
		"nil map":   {JSON[map[string]int]{}, "{}"},
		"struct":    {JSON[struct{ A int }]{}, `{"A":0}`},
		"values":    {JSON[[]int]{V: []int{1, 2}}, "[1,2]"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := tc.v.Value()
			if err != nil || got != tc.want {
				t.Fatalf("Value = %v, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestJSONRoundTrip(t *testing.T) {
	t.Parallel()

	db, ctx := openTemp(t), t.Context()

	_, err := Exec(ctx, db, `INSERT INTO mark (name, value, at) VALUES ('j', ?, 0)`, JSON[[]string]{V: []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}

	got, err := One(ctx, db, func(s Scanner) ([]string, error) {
		var j JSON[[]string]

		serr := s.Scan(&j)

		return j.V, serr
	}, `SELECT value FROM mark WHERE name = 'j'`)
	if err != nil || len(got) != 2 || got[1] != "b" {
		t.Fatalf("round trip = %v, %v", got, err)
	}
}

// busyHandle opens a second handle on the database of a Tx that holds the writer, answering BUSY within milliseconds.
func busyHandle(t *testing.T) (holder, short *sql.DB) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "patrol.db")

	holder, err := openTest(t, &paths.Paths{DB: path})
	if err != nil {
		t.Fatal(err)
	}

	short, err = sql.Open("sqlite", "file:"+path+"?_txlock=immediate&_pragma=busy_timeout(5)")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = short.Close() })

	return holder, short
}

// holdWriter keeps the writer of db until the returned release runs.
func holdWriter(t *testing.T, db *sql.DB) (release func()) {
	t.Helper()

	held, stop, done := make(chan struct{}), make(chan struct{}), make(chan struct{})

	go func() {
		defer close(done)

		_ = Tx(t.Context(), db, func(context.Context, *sql.Tx) error {
			close(held)
			<-stop

			return nil
		})
	}()

	<-held

	var once sync.Once

	release = func() {
		once.Do(func() { close(stop) })
		<-done
	}
	t.Cleanup(release)

	return release
}

func TestTxRetriesBusy(t *testing.T) {
	t.Parallel()

	holder, short := busyHandle(t)
	release := holdWriter(t, holder)

	if _, err := short.BeginTx(t.Context(), nil); !isBusy(err) {
		t.Fatalf("BEGIN while the writer is held = %v, want BUSY", err)
	}

	done := make(chan error, 1)

	go func() {
		done <- Tx(t.Context(), short, func(ctx context.Context, tx *sql.Tx) error {
			_, err := Exec(ctx, tx, `INSERT INTO mark (name, value, at) VALUES ('a', 'late', 0)`)

			return err
		})
	}()

	// The short handle waits 5ms per attempt, so a Tx still pending after the hold can only be retrying.
	held, stop := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer stop()

	select {
	case err := <-done:
		t.Fatalf("Tx returned %v while the writer was held", err)
	case <-held.Done():
	}

	release()

	if err := <-done; err != nil {
		t.Fatalf("Tx after the writer was released = %v", err)
	}

	got, err := All(t.Context(), short, scanMark, `SELECT value FROM mark`)
	if err != nil || len(got) != 1 || got[0] != "late" {
		t.Fatalf("marks = %v, %v; want [late]", got, err)
	}
}

func TestTxBusyGivesUp(t *testing.T) {
	t.Parallel()

	holder, short := busyHandle(t)
	holdWriter(t, holder)

	if _, err := begin(t.Context(), short, 3, time.Millisecond); !isBusy(err) {
		t.Fatalf("begin after its attempts = %v, want BUSY", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	ran := false

	err := Tx(ctx, short, func(context.Context, *sql.Tx) error {
		ran = true

		return nil
	})
	if !errors.Is(err, context.Canceled) || ran {
		t.Fatalf("Tx on a cancelled ctx = %v, ran %v; want context.Canceled, fn not run", err, ran)
	}
}

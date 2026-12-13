package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
)

func censusFast(t *testing.T, q Querier) {
	t.Helper()

	if _, err := q.ExecContext(t.Context(), `SELECT 1`); err != nil {
		t.Fatal(err)
	}
}

func censusSlow(t *testing.T, q Querier) {
	t.Helper()

	_, err := q.ExecContext(t.Context(),
		`WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 300000) SELECT count(*) FROM c`)
	if err != nil {
		t.Fatal(err)
	}
}

func censusQuery(t *testing.T, q Querier) {
	t.Helper()

	rows, err := q.QueryContext(t.Context(), `SELECT 1 UNION ALL SELECT 2`)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		continue
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func statOf(db *sql.DB, label string) (QueryStat, bool) {
	for _, s := range Queries(db, 1000) {
		if s.Label == label {
			return s, true
		}
	}

	return QueryStat{}, false
}

func TestQueriesRankByTotal(t *testing.T) {
	t.Parallel()

	db := openTemp(t)

	for range 3 {
		censusFast(t, db)
	}

	censusSlow(t, db)

	all := Queries(db, 1000)
	fast, slow := rankOf(all, "store.censusFast"), rankOf(all, "store.censusSlow")

	if fast < 0 || slow < 0 || slow >= fast {
		t.Fatalf("slow ranks %d, fast %d in %+v", slow, fast, all)
	}

	checkTimes(t, all[fast], 3)
	checkTimes(t, all[slow], 1)

	if top := Queries(db, 1); len(top) != 1 || top[0].Label != all[0].Label {
		t.Fatalf("top 1 = %+v", top)
	}

	bare, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = bare.Close() })

	if idle := Queries(bare, 5); idle == nil || len(idle) != 0 {
		t.Fatalf("pool without state = %#v, want an empty list", idle)
	}
}

// checkTimes fails unless s counts n statements whose longest is within [total/n, total].
func checkTimes(t *testing.T, s QueryStat, n int64) {
	t.Helper()

	if s.Count != n || s.Longest*time.Duration(n) < s.Total || s.Longest > s.Total {
		t.Fatalf("%+v, want %d statements", s, n)
	}
}

// rankOf is the index of label in list, or -1.
func rankOf(list []QueryStat, label string) int {
	return slices.IndexFunc(list, func(s QueryStat) bool { return s.Label == label })
}

func TestQueriesInsideTx(t *testing.T) {
	t.Parallel()

	db := openTemp(t)

	err := Tx(t.Context(), db, func(_ context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `SELECT 1`)
		if err != nil {
			return err
		}

		censusQuery(t, tx)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if s, ok := statOf(db, "store.TestQueriesInsideTx.func1"); !ok || s.Count != 1 || s.Total <= 0 {
		t.Fatalf("Exec in Tx body = %+v, %v", s, ok)
	}

	if s, ok := statOf(db, "store.censusQuery"); !ok || s.Count != 1 {
		t.Fatalf("Query in Tx = %+v, %v", s, ok)
	}
}

func TestQueriesReadPool(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	writer, err := openTest(t, p)
	if err != nil {
		t.Fatal(err)
	}

	read, err := OpenRead(p)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = read.Close() })

	logs := captureLog(writer, read)
	shortHolds(writer, time.Millisecond, 0)
	shortHolds(read, time.Millisecond, 0)

	censusFast(t, read)
	holdRowsOpen(t, read, 20*time.Millisecond)

	if got := logs.held(); len(got) != 0 {
		t.Fatalf("read pool logged %q", got)
	}

	if s, ok := statOf(read, "store.censusFast"); !ok || s.Count != 1 {
		t.Fatalf("read pool = %+v, %v", s, ok)
	}

	if _, ok := statOf(read, "store.holdRowsOpen"); !ok {
		t.Fatal("read pool lacks the open Rows statement")
	}

	if _, ok := statOf(writer, "store.censusFast"); ok {
		t.Fatal("writer counted the read pool's statement")
	}

	holdRowsOpen(t, writer, 20*time.Millisecond)

	if len(logs.held()) == 0 {
		t.Fatal("writer logged no hold")
	}
}

func TestQueriesSampled(t *testing.T) {
	t.Parallel()

	db := openTemp(t)
	stateOf(db).querySample = 3

	for range 6 {
		censusFast(t, db)
	}

	if s, ok := statOf(db, "store.censusFast"); !ok || s.Count != 6 {
		t.Fatalf("2 sampled of 6 statements, counted as %+v, %v; want 6", s, ok)
	}
}

// BenchmarkCaller measures what counting costs a statement on the read pool: counted against not sampled.
func BenchmarkCaller(b *testing.B) {
	p := &paths.Paths{DB: filepath.Join(b.TempDir(), "patrol.db")}

	if err := Migrate(b.Context(), p, b.TempDir(), "bench"); err != nil {
		b.Fatal(err)
	}

	writer, err := Open(p)
	if err != nil {
		b.Fatal(err)
	}

	b.Cleanup(func() { _ = writer.Close() })

	read, err := OpenRead(p)
	if err != nil {
		b.Fatal(err)
	}

	b.Cleanup(func() { _ = read.Close() })

	for name, sample := range map[string]int{"counted": 1, "not sampled": 1 << 60} {
		b.Run(name, func(b *testing.B) {
			stateOf(read).querySample = sample

			for b.Loop() {
				if _, err := Exec(b.Context(), read, `SELECT 1`); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

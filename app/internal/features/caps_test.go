package features_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "modernc.org/sqlite"

	"patrol/internal/features"
	"patrol/internal/store"
)

func openMem(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}

	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	for _, q := range []string{`CREATE TABLE mine (id INTEGER)`, `CREATE TABLE other (id INTEGER)`} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func TestStoreChecksCapabilities(t *testing.T) {
	t.Parallel()

	db := openMem(t)
	owns := func(table string) bool { return table == "mine" }

	var heard []error

	st := features.NewStore("probe", []features.Capability{features.CapStoreOwn}, owns, db, db, func(_ context.Context, err error) { heard = append(heard, err) })
	w := st.Write()

	if _, err := w.ExecContext(t.Context(), `INSERT INTO mine VALUES (1)`); err != nil {
		t.Fatalf("own write: %v", err)
	}

	for _, q := range []string{`INSERT INTO other VALUES (1)`, `DELETE FROM other`, `UPDATE other SET id = 2`} {
		if _, err := w.ExecContext(t.Context(), q); !errors.Is(err, features.ErrCapability) {
			t.Fatalf("%s: err = %v, want a capability refusal", q, err)
		}
	}

	if len(heard) != 3 {
		t.Fatalf("heard %d refusals, want 3", len(heard))
	}

	var n int
	if err := w.QueryRowContext(t.Context(), `SELECT count(*) FROM other`).Scan(&n); !errors.Is(err, features.ErrCapability) {
		t.Fatalf("row refusal = %v", err)
	}

	r := st.Read()
	if _, err := r.ExecContext(t.Context(), `DELETE FROM mine`); !errors.Is(err, features.ErrCapability) {
		t.Fatalf("write on a read connection = %v", err)
	}
}

func TestTxRefusalIsHeardAfterCommit(t *testing.T) {
	t.Parallel()

	db := openMem(t)
	inTx, heard := false, 0

	st := features.NewStore("probe", []features.Capability{features.CapStoreOwn}, func(table string) bool { return table == "mine" }, db, db,
		func(context.Context, error) {
			heard++

			if inTx {
				t.Error("refusal heard inside the transaction")
			}
		})

	err := st.Write().Tx(t.Context(), func(ctx context.Context, tx store.Querier) error {
		inTx = true
		defer func() { inTx = false }()

		_, err := tx.ExecContext(ctx, `INSERT INTO other VALUES (1)`)

		return err
	})
	if !errors.Is(err, features.ErrCapability) {
		t.Fatalf("Tx err = %v, want a capability refusal", err)
	}

	if heard != 1 {
		t.Fatalf("heard %d refusals, want 1", heard)
	}
}

func TestStoreWithoutCapabilityIsRefused(t *testing.T) {
	t.Parallel()

	db := openMem(t)
	st := features.NewStore("bare", nil, func(string) bool { return true }, db, db, nil)

	if _, err := st.Write().ExecContext(t.Context(), `INSERT INTO mine VALUES (1)`); !errors.Is(err, features.ErrCapability) {
		t.Fatalf("write = %v", err)
	}

	if err := features.ServiceDB(st.Read(), features.Reads).PingContext(t.Context()); !errors.Is(err, features.ErrCapability) {
		t.Fatalf("raw read = %v", err)
	}
}

func TestServicesNeedOnlyTheConnectionKind(t *testing.T) {
	t.Parallel()

	db := openMem(t)
	none := func(string) bool { return false }
	caps := []features.Capability{features.CapStoreOwn}
	st := features.NewStore("svc", caps, none, db, db, nil)

	for _, a := range []features.Access{features.Reads, features.Writes, features.Deletes, features.AsOpened} {
		if err := features.ServiceDB(st.Write(), a).PingContext(t.Context()); err != nil {
			t.Errorf("access %d on a write connection = %v", a, err)
		}
	}

	if err := features.ServiceDB(st.Read(), features.Reads).PingContext(t.Context()); err != nil {
		t.Errorf("read on a read connection = %v", err)
	}

	for _, a := range []features.Access{features.Writes, features.Deletes} {
		if err := features.ServiceDB(st.Read(), a).PingContext(t.Context()); !errors.Is(err, features.ErrCapability) {
			t.Errorf("access %d through a read connection = %v", a, err)
		}
	}
}

func TestDangerousNeedsTheConfigGrant(t *testing.T) {
	t.Parallel()

	f := features.Feature{Caps: []features.Capability{features.CapStoreOwn, features.CapStoreWrite}}
	set := features.Set{"x": f}

	if got := features.CapLacks(set); len(got) != 1 || got[0].Verb != "store.write" || got[0].By != features.ByConfig {
		t.Fatalf("lacks = %v", got)
	}

	if eff := f.Effective(); len(eff) != 1 || eff[0] != features.CapStoreOwn {
		t.Fatalf("effective = %v", eff)
	}

	f.Allowed = []features.Capability{features.CapStoreWrite}
	if got := features.CapLacks(features.Set{"x": f}); len(got) != 0 || len(f.Effective()) != 2 {
		t.Fatalf("granted: lacks = %v, effective = %v", got, f.Effective())
	}
}

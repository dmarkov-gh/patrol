package features_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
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

	const upsert = ` (id) VALUES (1) ON CONFLICT (id) DO UPDATE SET id = excluded.id`

	if _, err := db.ExecContext(t.Context(), `CREATE UNIQUE INDEX mine_id ON mine (id)`); err != nil {
		t.Fatal(err)
	}

	if _, err := w.ExecContext(t.Context(), `INSERT INTO mine`+upsert); err != nil {
		t.Fatalf("own upsert: %v", err)
	}

	if _, err := w.ExecContext(t.Context(), `INSERT INTO other`+upsert); !errors.Is(err, features.ErrCapability) || !strings.Contains(err.Error(), "other") {
		t.Fatalf("foreign upsert = %v, want a refusal naming other", err)
	}
}

func TestStoreChecksEveryTable(t *testing.T) {
	t.Parallel()

	db := openMem(t)
	owns := func(table string) bool { return table == "mine" }
	w := features.NewStore("probe", []features.Capability{features.CapStoreOwn}, owns, db, db, nil).Write()

	refused := []string{
		`SELECT 1 FROM mine, other`,
		`SELECT 1 FROM mine AS a, other b`,
		`SELECT 1 FROM (SELECT id FROM mine) s, other`,
		`SELECT 1 FROM mine JOIN mine m ON m.id = mine.id, other`,
		`SELECT 1 FROM (mine, other)`,
		`SELECT 1 FROM mine window, other`,
		`SELECT 1 FROM "other"`,
		"SELECT 1 FROM `other`",
		`SELECT 1 FROM [other]`,
		`SELECT 1 FROM 'other'`,
		`SELECT 1 FROM main.other`,
		`SELECT 1 FROM main."other"`,
		`SELECT 1 FROM mine JOIN "other"`,
		`SELECT 1 FROM mine JOIN mine m, other`,
		`INSERT INTO "other" VALUES (1)`,
		`UPDATE [other] SET id = 1`,
		"UPDATE OR IGNORE `other` SET id = 1",
		`SELECT 1 FROM mine WHERE 'a' IN other`,
		`SELECT 1 FROM mine WHERE 'a' NOT IN "other"`,
		`SELECT 1 FROM mine WHERE 'a' IN main.other`,
		`CREATE TABLE mine (id INTEGER REFERENCES other (id))`,
		`SELECT 1 FROM json_each(?), other`,
	}

	for _, q := range refused {
		if _, err := w.ExecContext(t.Context(), q, "[]"); !errors.Is(err, features.ErrCapability) || !strings.HasSuffix(err.Error(), " on other") {
			t.Errorf("%s: err = %v, want a refusal naming other", q, err)
		}
	}

	allowed := []string{
		`SELECT 1 FROM mine WHERE id IN (?, ?)`,
		`SELECT 1 FROM mine WHERE id IN (SELECT id FROM mine)`,
		`SELECT value FROM json_each(?)`,
		`DELETE FROM mine WHERE id IN (SELECT value FROM json_each(?))`,
		`INSERT INTO mine (id) SELECT value FROM json_each(?)`,
		`INSERT INTO mine (id) SELECT id FROM mine WHERE EXISTS (SELECT 1 FROM mine)`,
		`SELECT count(*) OVER w FROM mine WINDOW w AS (ORDER BY id)`,
		`SELECT 'from other' FROM mine /* from other */ -- from other`,
		`SELECT id IS NOT DISTINCT FROM other FROM (SELECT id, id AS other FROM mine)`,
		`SELECT id FROM mine ORDER BY id, id`,
	}

	for _, q := range allowed {
		args := make([]any, strings.Count(q, "?"))
		for i := range args {
			args[i] = "[]"
		}

		if _, err := w.ExecContext(t.Context(), q, args...); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}

	// SQLite rejects the eight columns of json_each after IN, so only the check is asserted.
	if _, err := w.ExecContext(t.Context(), `SELECT 1 FROM mine WHERE id IN json_each(?)`, "[]"); errors.Is(err, features.ErrCapability) {
		t.Errorf("IN json_each: %v", err)
	}
}

func TestStoreChecksEveryWrite(t *testing.T) {
	t.Parallel()

	db := openMem(t)
	owns := func(table string) bool { return strings.HasPrefix(table, "mine") }
	conn := func(caps ...features.Capability) *features.Store {
		return features.NewStore("probe", caps, owns, db, db, nil)
	}
	reader := conn(features.CapStoreOwn, features.CapStoreRead)
	writer := conn(features.CapStoreOwn, features.CapStoreRead, features.CapStoreWrite)

	refused := func(c features.Conn, q, want string) {
		t.Helper()

		if _, err := c.ExecContext(t.Context(), q); !errors.Is(err, features.ErrCapability) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%q: err = %v, want a refusal ending %q", q, err, want)
		}
	}

	for _, q := range []string{
		"DELETE\nFROM other",
		`WITH x AS (SELECT 1) DELETE FROM other`,
		`/* c */ DELETE FROM other`,
		"-- c\nDELETE FROM other",
		`SELECT 1; DELETE FROM other`,
	} {
		refused(reader.Write(), q, "lacks store.write on other")
		refused(writer.Write(), q, "lacks store.delete on other")
		refused(reader.Read(), q, "(read connection)")
	}

	for _, q := range []string{
		`CREATE INDEX i ON other (id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS main.i ON other (id)`,
		`CREATE TRIGGER g AFTER INSERT ON other BEGIN SELECT 1; END`,
		`CREATE TEMP TRIGGER IF NOT EXISTS g BEFORE UPDATE OF id ON main.other BEGIN SELECT 1; END`,
		`CREATE TEMPORARY TRIGGER g AFTER UPDATE ON other BEGIN SELECT 1; END`,
	} {
		refused(reader.Write(), q, "lacks store.write on other")
		refused(reader.Read(), q, "(read connection)")
	}

	for q, name := range map[string]string{
		`DROP INDEX theirs`:                 "theirs",
		`DROP TRIGGER main.theirs`:          "theirs",
		`DROP VIEW IF EXISTS theirs`:        "theirs",
		"SELECT 1;\nDROP\nINDEX \"theirs\"": "theirs",
	} {
		refused(reader.Write(), q, "lacks store.write on "+name)
		refused(reader.Read(), q, "(read connection)")
	}

	for _, q := range []string{
		`PRAGMA user_version = 1`,
		`ATTACH ':memory:' AS a`,
		`DETACH a`,
		`VACUUM`,
		`/* c */ REINDEX`,
		`SELECT 1; VACUUM`,
	} {
		refused(reader.Write(), q, "lacks store.write")
		refused(reader.Read(), q, "(read connection)")
	}

	for _, q := range []string{
		`SELECT replace('delete', 'd', 'D') FROM mine`,
		`SELECT 'drop', id AS "update" FROM mine /* delete */ -- vacuum`,
		`CREATE INDEX IF NOT EXISTS mine_i ON mine (id)`,
		`CREATE TRIGGER mine_g AFTER UPDATE ON mine BEGIN SELECT 1; END`,
		`CREATE TRIGGER mine_of AFTER UPDATE OF id ON mine BEGIN SELECT 1; END`,
		`DROP TRIGGER mine_g`,
		`DROP INDEX IF EXISTS mine_i`,
	} {
		if _, err := reader.Write().ExecContext(t.Context(), q); err != nil {
			t.Errorf("%q: %v", q, err)
		}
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

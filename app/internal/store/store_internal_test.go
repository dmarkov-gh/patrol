package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"patrol/internal/paths"
)

// Read-then-write transactions from parallel goroutines and two handles must queue, not fail with SQLITE_BUSY.
func TestConcurrentWriters(t *testing.T) {
	t.Parallel()
	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	a, err := openTest(t, p)
	if err != nil {
		t.Fatal(err)
	}

	b, err := openTest(t, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()

	var wg sync.WaitGroup

	errs := make(chan error, 40)

	for i := range 40 {
		db := a
		if i%2 == 1 {
			db = b
		}

		wg.Go(func() {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				errs <- err

				return
			}
			defer func() { _ = tx.Rollback() }()

			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM mark`).Scan(&n); err != nil {
				errs <- err

				return
			}

			if _, err := tx.ExecContext(ctx, `INSERT INTO mark (name, value, at) VALUES (?, '', 0)`, i); err != nil {
				errs <- err

				return
			}

			errs <- tx.Commit()
		})
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Concurrent opens of a fresh DB must each succeed and apply every migration once.
func TestConcurrentOpenMigratesOnce(t *testing.T) {
	t.Parallel()
	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	var wg sync.WaitGroup

	dbs := make(chan *sql.DB, 8)
	errs := make(chan error, 8)

	for range 8 {
		wg.Go(func() {
			db, err := openTest(t, p)
			if err != nil {
				errs <- err

				return
			}

			dbs <- db
		})
	}

	wg.Wait()
	close(errs)
	close(dbs)

	for err := range errs {
		t.Fatal(err)
	}

	files, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}

	db := <-dbs

	var total, distinct int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*), count(DISTINCT id) FROM gorp_migrations`).Scan(&total, &distinct); err != nil {
		t.Fatal(err)
	}

	if total != len(files) || distinct != len(files) {
		t.Fatalf("applied %d (%d distinct) migrations, want %d", total, distinct, len(files))
	}
}

// Open of a migrated database returns while another process holds the migration lock.
func TestOpenMigratedSkipsLock(t *testing.T) {
	t.Parallel()
	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	if _, err := openTest(t, p); err != nil {
		t.Fatal(err)
	}

	f, err := os.OpenFile(p.DB+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)

	go func() {
		db, err := Open(p)
		if err == nil {
			_ = db.Close()
		}

		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Open waited for the migration lock")
	}
}

func TestAheadUnknownID(t *testing.T) {
	t.Parallel()

	db, err := openTest(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	ahead, err := Ahead(db)
	if err != nil || len(ahead) != 0 {
		t.Fatalf("Ahead on a migrated db = %v, %v; want none", ahead, err)
	}

	for _, id := range []string{"99999999999999_b.sql", "99999999999998_a.sql"} {
		if _, err = db.ExecContext(t.Context(), `INSERT INTO gorp_migrations (id, applied_at) VALUES (?, datetime('now'))`, id); err != nil {
			t.Fatal(err)
		}
	}

	ahead, err = Ahead(db)
	if err != nil || !slices.Equal(ahead, []string{"99999999999998_a.sql", "99999999999999_b.sql"}) {
		t.Fatalf("Ahead = %v, %v; want the two inserted ids sorted", ahead, err)
	}
}

// behind gives p.DB the baseline's schema recorded under the ids it replaces, and returns them.
func behind(t *testing.T, p *paths.Paths) []string {
	t.Helper()

	baseline := embedded(t)[0]

	db, err := OpenUnmigrated(p)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	if err = applyMigrations(t.Context(), db, []migration{baseline}); err != nil {
		t.Fatal(err)
	}

	if err = seedActors(t.Context(), db, actorNames()); err != nil {
		t.Fatal(err)
	}

	if _, err = db.ExecContext(t.Context(), `DELETE FROM gorp_migrations`); err != nil {
		t.Fatal(err)
	}

	for _, id := range baseline.Replaces {
		if _, err = db.ExecContext(t.Context(), `INSERT INTO gorp_migrations (id, applied_at) VALUES (?, ?)`, id, time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	return baseline.Replaces
}

// schemaDump is db's schema, its triggers in creation order and every row but gorp_migrations', subscription.created masked.
func schemaDump(t *testing.T, db *sql.DB) string {
	t.Helper()

	out := rowsOf(t, db, `SELECT type || ' ' || name || char(10) || coalesce(sql, '') FROM sqlite_master ORDER BY type, name`)

	out = append(out, "-- triggers")
	out = append(out, rowsOf(t, db, `SELECT name FROM sqlite_master WHERE type = 'trigger' ORDER BY rowid`)...)

	tables := rowsOf(t, db, `SELECT name FROM sqlite_master WHERE type = 'table' AND name <> 'gorp_migrations' ORDER BY name`)
	for _, table := range tables {
		cols := rowsOf(t, db, `SELECT name FROM pragma_table_info('`+table+`') ORDER BY cid`)

		for i, c := range cols {
			if table == "subscription" && c == "created" {
				cols[i] = `'*'`
			} else {
				cols[i] = `quote("` + c + `")`
			}
		}

		rows := rowsOf(t, db, `SELECT `+strings.Join(cols, ` || ', ' || `)+` FROM "`+table+`" ORDER BY 1`)
		for _, r := range rows {
			out = append(out, "-- row "+table+": "+r)
		}
	}

	return strings.Join(out, "\n") + "\n"
}

// The baseline gives a fresh database the schema, trigger order and seed rows of the migrations it replaces.
func TestBaselineMatchesGolden(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	if err = applyMigrations(t.Context(), db, embedded(t)[:1]); err != nil {
		t.Fatal(err)
	}

	want, err := os.ReadFile(filepath.Join("testdata", "schema.golden"))
	if err != nil {
		t.Fatal(err)
	}

	got, wantLines := strings.Split(schemaDump(t, db), "\n"), strings.Split(string(want), "\n")
	for i := range min(len(got), len(wantLines)) {
		if got[i] != wantLines[i] {
			t.Fatalf("line %d: %q, want %q", i+1, got[i], wantLines[i])
		}
	}

	if len(got) != len(wantLines) {
		t.Fatalf("%d lines, want %d", len(got), len(wantLines))
	}
}

func embedded(t *testing.T) []migration {
	t.Helper()

	all, err := readMigrations()
	if err != nil {
		t.Fatal(err)
	}

	return all
}

// rowsOf is every row of a one-column query.
func rowsOf(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()

	rows, err := All(t.Context(), db, func(s Scanner) (string, error) {
		var v string

		err := s.Scan(&v)

		return v, err
	}, query)
	if err != nil {
		t.Fatal(err)
	}

	return rows
}

// recordAsGorp replaces gorp_migrations with the table gorp made, holding every embedded id.
func recordAsGorp(t *testing.T, db *sql.DB) {
	t.Helper()

	for _, q := range []string{
		`DROP TABLE gorp_migrations`,
		`create table "gorp_migrations" ("id" varchar(255) not null primary key, "applied_at" datetime)`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	for _, m := range embedded(t) {
		if _, err := db.ExecContext(t.Context(), `INSERT INTO gorp_migrations (id, applied_at) VALUES (?, ?)`, m.ID, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
}

// A database whose gorp_migrations gorp made and filled is migrated, and migrating it changes nothing.
func TestMigrateExistingNoReapply(t *testing.T) {
	t.Parallel()

	db, err := openTest(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	recordAsGorp(t, db)

	const (
		schema  = `SELECT type || ' ' || name || ' ' || coalesce(sql, '') FROM sqlite_master ORDER BY type, name`
		records = `SELECT id || ' ' || applied_at FROM gorp_migrations ORDER BY id`
	)

	wantSchema, wantRecords := rowsOf(t, db, schema), rowsOf(t, db, records)

	done, err := migrated(db)
	if err != nil || !done {
		t.Fatalf("migrated = %v, %v; want true", done, err)
	}

	if err = migrateLocked(t.Context(), db, filepath.Join(t.TempDir(), "lock")); err != nil {
		t.Fatal(err)
	}

	for query, want := range map[string][]string{schema: wantSchema, records: wantRecords} {
		if got := rowsOf(t, db, query); !slices.Equal(got, want) {
			t.Fatalf("%s = %v, want %v", query, got, want)
		}
	}
}

// Without the file lock, two handles applying at once record each migration once.
func TestApplyConcurrentOnce(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	all := embedded(t)
	dbs := make([]*sql.DB, 2)

	for i := range dbs {
		db, err := OpenUnmigrated(p)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = db.Close() })

		if err = db.PingContext(t.Context()); err != nil {
			t.Fatal(err)
		}

		dbs[i] = db
	}

	var wg sync.WaitGroup

	errs := make([]error, len(dbs))

	for i, db := range dbs {
		wg.Go(func() { errs[i] = applyMigrations(t.Context(), db, all) })
	}

	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}

	got := rowsOf(t, dbs[0], `SELECT id FROM gorp_migrations ORDER BY id`)
	if len(got) != len(all) {
		t.Fatalf("recorded %v, want each of %d migrations once", got, len(all))
	}

	for i, m := range all {
		if got[i] != m.ID {
			t.Fatalf("recorded %v, want %s at %d", got, m.ID, i)
		}
	}
}

// A failing migration rolls back the ones applied before it.
func TestApplyRollsBack(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	err = applyMigrations(t.Context(), db, []migration{
		{ID: "1.sql", Up: `CREATE TABLE first (id INTEGER);`},
		{ID: "2.sql", Up: `CREATE TABLE second (id INTEGER); INSERT INTO missing VALUES (1);`},
	})
	if err == nil {
		t.Fatal("applyMigrations of a failing migration succeeded")
	}

	if got := countOf(t, db, `SELECT count(*) FROM sqlite_master`); got != 0 {
		t.Fatalf("%d schema objects left, want none", got)
	}
}

// Migrate refuses a database holding an id this build lacks while it is also behind, and applies nothing.
func TestMigrateRefusesUnknown(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	n := len(behind(t, p)) + 1

	db, err := OpenUnmigrated(p)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	const unknown = "99999999999999_x.sql"

	if _, err = db.ExecContext(t.Context(), `INSERT INTO gorp_migrations (id, applied_at) VALUES (?, datetime('now'))`, unknown); err != nil {
		t.Fatal(err)
	}

	err = Migrate(t.Context(), p, t.TempDir(), "2026-01-05")
	if !errors.Is(err, errUnknownMigration) || !strings.Contains(err.Error(), unknown) {
		t.Fatalf("Migrate = %v, want errUnknownMigration naming %s", err, unknown)
	}

	if got := countOf(t, db, `SELECT count(*) FROM gorp_migrations`); got != n {
		t.Fatalf("database holds %d records, want %d", got, n)
	}
}

// A database holding only some of the replaced ids is refused and stays as it was.
func TestMigrateRefusesPartialReplaced(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	replaced := behind(t, p)

	db, err := OpenUnmigrated(p)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	if _, err = db.ExecContext(t.Context(), `DELETE FROM gorp_migrations WHERE id = ?`, replaced[len(replaced)-1]); err != nil {
		t.Fatal(err)
	}

	const records = `SELECT id || ' ' || applied_at FROM gorp_migrations ORDER BY id`

	wantSchema, wantRecords := schemaDump(t, db), rowsOf(t, db, records)

	err = Migrate(t.Context(), p, t.TempDir(), "2026-01-06")
	if !errors.Is(err, errUnknownMigration) || !strings.Contains(err.Error(), replaced[0]) {
		t.Fatalf("Migrate = %v, want errUnknownMigration naming %s", err, replaced[0])
	}

	if got := rowsOf(t, db, records); !slices.Equal(got, wantRecords) {
		t.Fatalf("records %v, want %v", got, wantRecords)
	}

	if got := schemaDump(t, db); got != wantSchema {
		t.Fatalf("schema and rows changed:\n%s", got)
	}
}

func countOf(t *testing.T, db *sql.DB, query string) int {
	t.Helper()

	var n int
	if err := db.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

// Open refuses a database behind the build with the command to run, and leaves its schema as it was.
func TestOpenDoesNotMigrate(t *testing.T) {
	t.Parallel()

	empty := &paths.Paths{DB: filepath.Join(t.TempDir(), "empty.db")}
	lagging := &paths.Paths{DB: filepath.Join(t.TempDir(), "lagging.db")}
	n := len(behind(t, lagging))

	for _, p := range []*paths.Paths{empty, lagging} {
		db, err := Open(p)
		if !errors.Is(err, ErrNeedsMigrate) || !strings.Contains(err.Error(), "scripts/start") {
			t.Fatalf("Open %s = %v, want ErrNeedsMigrate naming scripts/start", p.DB, err)
		}

		if db != nil {
			t.Fatalf("Open %s returned a handle with its error", p.DB)
		}
	}

	raw, err := OpenUnmigrated(lagging)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = raw.Close() }()

	if got := countOf(t, raw, `SELECT count(*) FROM gorp_migrations`); got != n {
		t.Fatalf("lagging database holds %d migrations after Open, want %d", got, n)
	}

	rawEmpty, err := OpenUnmigrated(empty)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rawEmpty.Close() }()

	if got := countOf(t, rawEmpty, `SELECT count(*) FROM sqlite_master WHERE type = 'table'`); got != 0 {
		t.Fatalf("empty database has %d tables after Open, want none", got)
	}
}

// applyAfterBaseline applies and records the migrations after the baseline, so Migrate only swaps the baseline in.
func applyAfterBaseline(t *testing.T, db *sql.DB) {
	t.Helper()

	err := Tx(t.Context(), db, func(ctx context.Context, tx *sql.Tx) error {
		for _, m := range embedded(t)[1:] {
			if err := applyOne(ctx, tx, m, nil); err != nil {
				return err
			}

			if _, err := tx.ExecContext(ctx, `INSERT INTO gorp_migrations (id, applied_at) VALUES (?, ?)`, m.ID, time.Now()); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func embeddedIDs(t *testing.T) []string {
	t.Helper()

	all := embedded(t)
	ids := make([]string, 0, len(all))

	for _, m := range all {
		ids = append(ids, m.ID)
	}

	return ids
}

// Migrate backs a database with migrations up before it migrates, and writes nothing on a migrated or missing one.
func TestMigrateBacksUpFirst(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	n := len(behind(t, p)) + len(embedded(t)) - 1
	dir := t.TempDir()

	before, oerr := OpenUnmigrated(p)
	if oerr != nil {
		t.Fatal(oerr)
	}

	defer func() { _ = before.Close() }()

	applyAfterBaseline(t, before)

	want := schemaDump(t, before)

	if ahead, aerr := Ahead(before); aerr != nil || len(ahead) != 0 {
		t.Fatalf("Ahead before Migrate = %v, %v; want none", ahead, aerr)
	}

	dated := filepath.Join(dir, "patrol-2025-12-30.db")
	if err := os.WriteFile(dated, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Migrate(t.Context(), p, dir, "2026-01-02"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(dated); err != nil {
		t.Fatalf("Migrate removed an earlier dated backup: %v", err)
	}

	backup := filepath.Join(dir, "patrol-premigrate-2026-01-02.db")

	old, err := sql.Open("sqlite", backup)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = old.Close() }()

	if got := countOf(t, old, `SELECT count(*) FROM gorp_migrations`); got != n {
		t.Fatalf("backup holds %d migrations, want the replaced %d", got, n)
	}

	db, err := Open(p)
	if err != nil {
		t.Fatalf("Open after Migrate = %v", err)
	}

	defer func() { _ = db.Close() }()

	if got := rowsOf(t, db, `SELECT id FROM gorp_migrations ORDER BY id`); !slices.Equal(got, embeddedIDs(t)) {
		t.Fatalf("database records %v, want the baseline and the migrations after it", got)
	}

	if got := schemaDump(t, db); got != want {
		t.Fatalf("Migrate changed schema or rows:\n%s", got)
	}

	if ahead, aerr := Ahead(db); aerr != nil || len(ahead) != 0 {
		t.Fatalf("Ahead after Migrate = %v, %v; want none", ahead, aerr)
	}

	if err = Migrate(t.Context(), p, dir, "2026-01-03"); err != nil {
		t.Fatal(err)
	}

	missing := filepath.Join(dir, "patrol-premigrate-2026-01-03.db")
	if _, err = os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Migrate of a migrated database wrote a backup: %v", err)
	}
}

// OpenUnmigrated creates a missing database file, so the read pool opens beside it before the loop migrates.
func TestOpenUnmigratedCreatesFile(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	db, err := OpenUnmigrated(p)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	read, err := OpenRead(p)
	if err != nil {
		t.Fatalf("OpenRead beside an unmigrated writer = %v", err)
	}

	_ = read.Close()
}

// Migrate of a missing database writes no backup.
func TestMigrateNewWritesNoBackup(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := Migrate(t.Context(), &paths.Paths{DB: filepath.Join(t.TempDir(), "new.db")}, dir, "2026-01-04")
	if err != nil {
		t.Fatal(err)
	}

	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 0 {
		t.Fatalf("Migrate of a new database left %v, %v; want no backup", left, err)
	}
}

// A database with a migration id this build lacks, as an older binary sees it, opens as it is.
func TestOpenAheadOpens(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}

	db, err := openTest(t, p)
	if err != nil {
		t.Fatal(err)
	}

	_, err = db.ExecContext(t.Context(), `INSERT INTO gorp_migrations (id, applied_at) VALUES ('99999999999999_x.sql', datetime('now'))`)
	if err != nil {
		t.Fatal(err)
	}

	again, err := Open(p)
	if err != nil {
		t.Fatalf("Open of a database ahead of the build = %v", err)
	}

	defer func() { _ = again.Close() }()

	if got := countOf(t, again, `SELECT count(*) FROM gorp_migrations WHERE id = '99999999999999_x.sql'`); got != 1 {
		t.Fatalf("unknown id count = %d, want it kept", got)
	}
}

// Only the renovator rule's approval goes: an open renovator issue loses the user's after:groom unless a step added it.
func TestRenovatorApprovalsMigration(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)
	k := slices.IndexFunc(all, func(m migration) bool { return strings.HasSuffix(m.ID, "_renovator_approvals.sql") })

	if err = applyMigrations(t.Context(), db, all[:k]); err != nil {
		t.Fatal(err)
	}

	const (
		rule = `{"bind":"after:groom","by":"user"}`
		code = `{"bind":"before:code","by":"user"}`
	)

	items := []struct {
		id                    int
		origin, state         string
		approvals, want, step string
	}{
		{id: 1, origin: "area:renovator", state: "waiting", approvals: "[" + rule + "," + code + "]", want: "[" + code + "]"},
		{id: 2, origin: "area:renovator", state: "new", approvals: "[" + rule + "]", want: "[]"},
		{id: 3, origin: "user", state: "new", approvals: "[" + rule + "]"},
		{id: 4, origin: "area:renovator", state: "new", approvals: "[" + rule + "]", step: `{"approve":["after:groom:user"]}`},
		{id: 5, origin: "area:renovator", state: "new", approvals: "[" + rule + "]",
			step: `{"others":[{"issue":5,"approve":["after:groom:user"]}]}`},
		{id: 6, origin: "area:renovator", state: "groomed", approvals: "[" + rule + "]", want: "[]"},
		{id: 7, origin: "area:renovator", state: "asking", approvals: "[" + rule + "]"},
		{id: 8, origin: "area:renovator", state: "wontfix", approvals: "[" + rule + "]"},
	}

	for _, i := range items {
		if _, err = db.ExecContext(t.Context(), `INSERT INTO item (id, kind, origin, state, category, title, body, approvals, created, updated, waiting_reason)
			VALUES (?1, 'issue', ?2, ?3, 'friction', 't', '', ?4, 1, 1, iif(?3 = 'waiting', 'dep', ''))`,
			i.id, i.origin, i.state, i.approvals); err != nil {
			t.Fatal(err)
		}

		if i.step == "" {
			continue
		}

		if _, err = db.ExecContext(t.Context(), `INSERT INTO item_step (item, attempt, step, round, role, started, ended, result, output)
			VALUES (?, 0, 'triage', 1, 'steward', 1, 2, 'accept', ?)`, i.id, i.step); err != nil {
			t.Fatal(err)
		}
	}

	if err = applyMigrations(t.Context(), db, all[:k+1]); err != nil {
		t.Fatal(err)
	}

	for _, i := range items {
		var got string
		if err = db.QueryRowContext(t.Context(), `SELECT approvals FROM item WHERE id = ?`, i.id).Scan(&got); err != nil {
			t.Fatal(err)
		}

		if want := cmp.Or(i.want, i.approvals); got != want {
			t.Errorf("#%d approvals = %s, want %s", i.id, got, want)
		}
	}
}

// A new migration is named by the time it was written, so two branches never pick the same name; only 0001 predates it.
func TestMigrationNames(t *testing.T) {
	t.Parallel()

	files, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}

	name := regexp.MustCompile(`^(\d{4}|\d{14})_[a-z0-9_]+\.sql$`)
	seen := map[string]string{}

	for _, f := range files {
		m := name.FindStringSubmatch(f.Name())
		if len(m) < 2 || len(m[1]) == 4 && m[1] > "0001" {
			t.Errorf("%s: want YYYYMMDDHHMMSS_name.sql", f.Name())

			continue
		}

		if other, dup := seen[m[1]]; dup {
			t.Errorf("%s and %s share number %s: rename the newer to the second it was written, `date +%%Y%%m%%d%%H%%M%%S`",
				other, f.Name(), m[1])
		}

		seen[m[1]] = f.Name()
	}
}

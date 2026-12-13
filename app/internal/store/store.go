package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite" // registers the sqlite driver

	"patrol/internal/paths"
	"patrol/internal/proc"
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNeedsMigrate is Open's refusal of a database that lacks migrations this build embeds.
var ErrNeedsMigrate = errors.New("database is behind this build: start patrol with scripts/start or reload it to migrate")

var errUnknownMigration = errors.New("unknown migration in database")

// Open opens p.DB without migrating it; the caller closes it.
// A database behind this build is ErrNeedsMigrate, one ahead of it opens as is.
func Open(p *paths.Paths) (*sql.DB, error) {
	db, err := OpenUnmigrated(p)
	if err != nil {
		return nil, err
	}

	done, err := migrated(db)
	if err != nil {
		_ = db.Close()

		return nil, err
	}

	if !done {
		_ = db.Close()

		return nil, ErrNeedsMigrate
	}

	return db, nil
}

// Migrate migrates p.DB, after a premigrate backup into backupDir when it already holds migrations; only the loop calls it.
func Migrate(ctx context.Context, p *paths.Paths, backupDir, day string) error {
	db, err := OpenUnmigrated(p)
	if err != nil {
		return err
	}

	defer func() { _ = db.Close() }()

	all, err := migrationSource(db)
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}

	// An unreadable or missing table reads as nothing applied: migrate under the lock, with no backup.
	applied, err := appliedIDs(ctx, db)
	if err == nil && len(unapplied(all, applied)) == 0 {
		return seedActors(ctx, db, actorNames())
	}

	if len(applied) > 0 {
		err = premigrateBackup(ctx, p.DB, backupDir, day)
		if err != nil {
			return fmt.Errorf("backup before migrate: %w", err)
		}
	}

	err = migrateLocked(ctx, db, p.DB+".lock")
	if err != nil {
		return fmt.Errorf("migrate %s: %w", p.DB, err)
	}

	return seedActors(ctx, db, actorNames())
}

// premigrateKeep is how many pre-migration copies stay.
const premigrateKeep = 1

// premigrateBackup writes dir/patrol-premigrate-DAY.db, checked under a temp name, and keeps the newest premigrateKeep
// copies; it touches no dated or fresh backup.
func premigrateBackup(ctx context.Context, dbPath, dir, day string) error {
	err := os.MkdirAll(dir, 0o755)
	if err != nil {
		return fmt.Errorf("backup dir: %w", err)
	}

	final := filepath.Join(dir, "patrol-premigrate-"+day+".db")
	tmp := final + ".tmp"

	err = removeCopy(tmp)
	if err == nil {
		err = vacuumInto(ctx, dbPath, tmp)
	}

	if err == nil {
		err = checkIntegrity(ctx, tmp)
	}

	if err == nil {
		err = os.Rename(tmp, final)
	}

	if err != nil {
		_ = removeCopy(tmp)

		return fmt.Errorf("premigrate backup %s: %w", day, err)
	}

	all, err := filepath.Glob(filepath.Join(dir, "patrol-premigrate-????-??-??.db"))
	if err != nil {
		return fmt.Errorf("list backups: %w", err)
	}

	slices.Sort(all)

	var errs []error

	for len(all) > premigrateKeep {
		errs = append(errs, removeCopy(all[0]))
		all = all[1:]
	}

	return errors.Join(errs...)
}

// OpenUnmigrated opens p.DB with no migration check; the caller closes it.
func OpenUnmigrated(p *paths.Paths) (*sql.DB, error) {
	err := os.MkdirAll(filepath.Dir(p.DB), 0o755)
	if err != nil {
		return nil, fmt.Errorf("store dir: %w", err)
	}

	// The connector opens lazily; OpenRead needs the file, and an empty one is a valid database.
	f, err := os.OpenFile(p.DB, os.O_CREATE|os.O_RDONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", p.DB, err)
	}

	_ = f.Close()

	// Immediate transactions lock at BEGIN, where busy_timeout waits; a deferred one upgrading to write fails at once.
	dsn := "file:" + p.DB + "?_txlock=immediate&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)" +
		"&_pragma=journal_size_limit(8388608)"

	conn, err := newHoldConnector(dsn, true)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", p.DB, err)
	}

	db := sql.OpenDB(conn)
	conn.db = db

	// One connection queues the daemon's goroutines instead of making them race for the write lock.
	db.SetMaxOpenConns(1)

	return db, nil
}

// readConns is the read pool's connection count.
const readConns = 4

// readMmap is the bytes of the main file each read connection maps, so a page cache reset after a commit reads from memory, not pread.
const readMmap = 256 << 20

// OpenRead opens p.DB read-only on readConns connections that read the last commit beside the writer; the loop must have migrated it.
func OpenRead(p *paths.Paths) (*sql.DB, error) {
	if _, err := os.Stat(p.DB); err != nil {
		return nil, fmt.Errorf("open read %s: %w", p.DB, err)
	}

	dsn := "file:" + p.DB + "?mode=ro&_pragma=busy_timeout(10000)&_pragma=query_only(1)&_pragma=mmap_size(" + strconv.Itoa(readMmap) + ")"

	conn, err := newHoldConnector(dsn, false)
	if err != nil {
		return nil, fmt.Errorf("open read %s: %w", p.DB, err)
	}

	db := sql.OpenDB(conn)
	conn.db = db

	db.SetMaxOpenConns(readConns)

	return db, nil
}

// Vacuum rebuilds the database on the writer, then truncates the WAL; it returns the size of the file before and after.
func Vacuum(ctx context.Context, db *sql.DB) (before, after int64, err error) {
	before, err = fileSize(ctx, db)
	if err != nil {
		return 0, 0, err
	}

	if _, err = db.ExecContext(ctx, `VACUUM`); err != nil {
		return 0, 0, fmt.Errorf("vacuum: %w", err)
	}

	if _, err = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return 0, 0, fmt.Errorf("checkpoint: %w", err)
	}

	after, err = fileSize(ctx, db)

	return before, after, err
}

// Compact truncates the WAL, and vacuums when free pages are minFree of the file; it returns the file size before and after.
func Compact(ctx context.Context, db *sql.DB, minFree float64) (before, after int64, err error) {
	before, err = fileSize(ctx, db)
	if err != nil {
		return 0, 0, err
	}

	if _, err = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return 0, 0, fmt.Errorf("checkpoint: %w", err)
	}

	var free, total float64

	err = db.QueryRowContext(ctx, `SELECT freelist_count, page_count FROM pragma_freelist_count, pragma_page_count`).Scan(&free, &total)
	if err != nil {
		return 0, 0, fmt.Errorf("free pages: %w", err)
	}

	if total > 0 && free/total >= minFree {
		if _, err = db.ExecContext(ctx, `VACUUM`); err != nil {
			return 0, 0, fmt.Errorf("vacuum: %w", err)
		}

		if _, err = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			return 0, 0, fmt.Errorf("checkpoint: %w", err)
		}
	}

	after, err = fileSize(ctx, db)

	return before, after, err
}

// fileSize is the pages of the database, free ones too, in bytes.
func fileSize(ctx context.Context, db *sql.DB) (int64, error) {
	var size int64
	if err := db.QueryRowContext(ctx, `SELECT page_count * page_size FROM pragma_page_count, pragma_page_size`).Scan(&size); err != nil {
		return 0, fmt.Errorf("database size: %w", err)
	}

	return size, nil
}

// migration is one embedded file: its name, the SQL above its Down marker and the ids its `-- replaces:` line names.
type migration struct {
	ID, Up   string
	Replaces []string
}

// migrationSource is the embedded migrations, read once per pool of this package.
func migrationSource(db *sql.DB) ([]migration, error) {
	if s := stateOf(db); s != nil {
		return s.migrations()
	}

	return readMigrations()
}

// readMigrations reads the embedded migrations, in name order.
func readMigrations() ([]migration, error) {
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return nil, fmt.Errorf("list: %w", err)
	}

	all := make([]migration, 0, len(files))

	for _, f := range files {
		data, err := migrations.ReadFile("migrations/" + f.Name())
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f.Name(), err)
		}

		up, _, _ := strings.Cut(string(data), "\n-- +migrate Down")

		var replaces []string

		for line := range strings.Lines(up) {
			if ids, ok := strings.CutPrefix(line, "-- replaces: "); ok {
				replaces = append(replaces, strings.Fields(ids)...)
			}
		}

		all = append(all, migration{ID: f.Name(), Up: up, Replaces: replaces})
	}

	return all, nil
}

// appliedIDs lists, sorted, the ids gorp_migrations holds.
func appliedIDs(ctx context.Context, q Querier) ([]string, error) {
	return All(ctx, q, func(s Scanner) (string, error) {
		var id string

		err := s.Scan(&id)
		if err != nil {
			return "", fmt.Errorf("scan id: %w", err)
		}

		return id, nil
	}, `SELECT id FROM gorp_migrations ORDER BY id`)
}

// unapplied lists the migrations of all whose id is not in applied.
func unapplied(all []migration, applied []string) []migration {
	var out []migration

	for _, m := range all {
		if !slices.Contains(applied, m.ID) {
			out = append(out, m)
		}
	}

	return out
}

// unknownIDs lists the ids of applied that all neither holds nor replaces, in applied's order.
func unknownIDs(all []migration, applied []string) []string {
	var out []string

	for _, id := range applied {
		if !slices.ContainsFunc(all, func(m migration) bool { return m.ID == id || slices.Contains(m.Replaces, id) }) {
			out = append(out, id)
		}
	}

	return out
}

// migrated reports whether gorp_migrations holds every embedded migration id; it takes no lock, and a missing table is false.
//
//nolint:contextcheck,nolintlint // Open takes no ctx; contextcheck reads this itself
func migrated(db *sql.DB) (bool, error) {
	all, err := migrationSource(db)
	if err != nil {
		return false, fmt.Errorf("migrations: %w", err)
	}

	applied, err := appliedIDs(context.Background(), db)
	if err != nil {
		return false, nil //nolint:nilerr // no table or unreadable: migrate under the lock
	}

	return len(unapplied(all, applied)) == 0, nil
}

// Ahead lists, sorted, the gorp_migrations ids the embedded migrations lack; a missing table gives none.
//
//nolint:contextcheck,nolintlint // takes no ctx; contextcheck reads this itself
func Ahead(db *sql.DB) ([]string, error) {
	all, err := migrationSource(db)
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}

	applied, err := appliedIDs(context.Background(), db)
	if err != nil {
		return nil, nil //nolint:nilerr // no table or unreadable: nothing known to be ahead
	}

	return unknownIDs(all, applied), nil
}

// applyMigrations applies and records, in one immediate transaction, every migration of all the database lacks.
// One whose replaced ids are all applied takes their records and does not run; an unknown id or only some of them is an error.
func applyMigrations(ctx context.Context, db *sql.DB, all []migration) error {
	return Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS gorp_migrations (id VARCHAR(255) NOT NULL PRIMARY KEY, applied_at DATETIME)`)
		if err != nil {
			return fmt.Errorf("create gorp_migrations: %w", err)
		}

		applied, err := appliedIDs(ctx, tx)
		if err != nil {
			return fmt.Errorf("applied migrations: %w", err)
		}

		if unknown := unknownIDs(all, applied); len(unknown) > 0 {
			return fmt.Errorf("%w: %s", errUnknownMigration, strings.Join(unknown, ", "))
		}

		for _, m := range unapplied(all, applied) {
			err = applyOne(ctx, tx, m, applied)
			if err != nil {
				return err
			}

			_, err = tx.ExecContext(ctx, `INSERT INTO gorp_migrations (id, applied_at) VALUES (?, ?)`, m.ID, time.Now())
			if err != nil {
				return fmt.Errorf("record %s: %w", m.ID, err)
			}
		}

		return nil
	})
}

// applyOne runs m, or drops the records of the ids it replaces when applied holds all of them.
func applyOne(ctx context.Context, tx *sql.Tx, m migration, applied []string) error {
	var old []string

	for _, id := range m.Replaces {
		if slices.Contains(applied, id) {
			old = append(old, id)
		}
	}

	switch len(old) {
	case 0:
		_, err := tx.ExecContext(ctx, m.Up)
		if err != nil {
			return fmt.Errorf("apply %s: %w", m.ID, err)
		}
	case len(m.Replaces):
		for _, id := range old {
			_, err := tx.ExecContext(ctx, `DELETE FROM gorp_migrations WHERE id = ?`, id)
			if err != nil {
				return fmt.Errorf("replace %s: %w", id, err)
			}
		}
	default:
		return fmt.Errorf("%w: %s replaces more than %s", errUnknownMigration, m.ID, strings.Join(old, ", "))
	}

	return nil
}

// migrateLocked applies the embedded migrations under the file lock.
func migrateLocked(ctx context.Context, db *sql.DB, lockPath string) error {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open lock: %w", err)
	}
	defer proc.UnlockClose(f)

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	if err != nil {
		return fmt.Errorf("lock %s: %w", lockPath, err)
	}

	all, err := migrationSource(db)
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}

	return applyMigrations(ctx, db, all)
}

// SchemaID is a hash of the migrations, which names the schema a fresh database migrates to.
func SchemaID() (string, error) {
	h := sha256.New()

	err := fs.WalkDir(migrations, "migrations", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		data, err := migrations.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}

		fmt.Fprintf(h, "%s\x00%d\x00", path, len(data))
		_, _ = h.Write(data)

		return nil
	})
	if err != nil {
		return "", fmt.Errorf("migrations: %w", err)
	}

	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var errIntegrity = errors.New("integrity check")

// Backup writes dir/patrol-DAY.db unless it exists and keeps the newest keep copies. The copy is checked under a
// temp name first; a failure leaves the older copies as they are.
func Backup(ctx context.Context, dbPath, dir, day string, keep int) error {
	// VACUUM INTO on a missing path would create an empty database and copy that.
	_, err := os.Stat(dbPath)
	if err != nil {
		return fmt.Errorf("backup source: %w", err)
	}

	err = os.MkdirAll(dir, 0o755)
	if err != nil {
		return fmt.Errorf("backup dir: %w", err)
	}

	final := filepath.Join(dir, "patrol-"+day+".db")

	_, err = os.Stat(final)
	if err == nil {
		return nil
	}

	tmp := final + ".tmp"

	err = removeCopy(tmp)
	if err != nil {
		return fmt.Errorf("backup %s: %w", day, err)
	}

	err = vacuumInto(ctx, dbPath, tmp)
	if err == nil {
		err = checkIntegrity(ctx, tmp)
	}

	if err == nil {
		err = os.Rename(tmp, final)
	}

	if err != nil {
		_ = removeCopy(tmp)

		return fmt.Errorf("backup %s: %w", day, err)
	}

	return PruneBackups(dir, keep)
}

// FreshBackup writes dir/patrol-fresh-DAY.db, checked under a temp name, then removes every other dated or fresh copy.
// A failure leaves the older copies as they are.
func FreshBackup(ctx context.Context, dbPath, dir, day string) (string, error) {
	_, err := os.Stat(dbPath)
	if err != nil {
		return "", fmt.Errorf("backup source: %w", err)
	}

	err = os.MkdirAll(dir, 0o755)
	if err != nil {
		return "", fmt.Errorf("backup dir: %w", err)
	}

	final := filepath.Join(dir, "patrol-fresh-"+day+".db")
	tmp := final + ".tmp"

	err = removeCopy(tmp)
	if err != nil {
		return "", fmt.Errorf("fresh backup %s: %w", day, err)
	}

	err = vacuumInto(ctx, dbPath, tmp)
	if err == nil {
		err = checkIntegrity(ctx, tmp)
	}

	if err == nil {
		err = os.Rename(tmp, final)
	}

	if err != nil {
		_ = removeCopy(tmp)

		return "", fmt.Errorf("fresh backup %s: %w", day, err)
	}

	all, err := Backups(dir)
	if err != nil {
		return final, err
	}

	var errs []error

	for _, f := range all {
		if f != final {
			errs = append(errs, removeCopy(f))
		}
	}

	return final, errors.Join(errs...)
}

// Backups lists every dated, fresh and premigrate copy in dir.
func Backups(dir string) ([]string, error) {
	dated, err := filepath.Glob(filepath.Join(dir, "patrol-????-??-??.db"))
	if err != nil {
		return nil, fmt.Errorf("list backups: %w", err)
	}

	fresh, err := filepath.Glob(filepath.Join(dir, "patrol-fresh-*.db"))
	if err != nil {
		return nil, fmt.Errorf("list backups: %w", err)
	}

	premigrate, err := filepath.Glob(filepath.Join(dir, "patrol-premigrate-*.db"))
	if err != nil {
		return nil, fmt.Errorf("list backups: %w", err)
	}

	return slices.Concat(dated, fresh, premigrate), nil
}

// removeCopy removes a database file and its WAL sidecars; a missing file is fine.
func removeCopy(path string) error {
	var errs []error

	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		err := os.Remove(p)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// vacuumInto copies over a connection of its own, as the daemon's pool holds a single one.
func vacuumInto(ctx context.Context, dbPath, target string) error {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(10000)")
	if err != nil {
		return fmt.Errorf("open %s: %w", dbPath, err)
	}
	defer func() { _ = db.Close() }()

	db.SetMaxOpenConns(1)

	_, err = db.ExecContext(ctx, "VACUUM INTO ?", target)
	if err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}

	return nil
}

func checkIntegrity(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return fmt.Errorf("open copy: %w", err)
	}
	defer func() { _ = db.Close() }()

	db.SetMaxOpenConns(1)

	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var got []string

	for rows.Next() {
		var line string

		err = rows.Scan(&line)
		if err != nil {
			return fmt.Errorf("integrity check: %w", err)
		}

		got = append(got, line)
	}

	err = rows.Err()
	if err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}

	if len(got) != 1 || got[0] != "ok" {
		return fmt.Errorf("%w: %s", errIntegrity, strings.Join(got, "; "))
	}

	return nil
}

// OldBackups lists the dated copies in dir past the newest keep, then the premigrate copies past the newest
// premigrateKeep, each oldest first.
func OldBackups(dir string, keep int) ([]string, error) {
	var old []string

	for _, c := range []struct {
		pattern string
		keep    int
	}{
		{"patrol-????-??-??.db", keep},
		{"patrol-premigrate-????-??-??.db", premigrateKeep},
	} {
		files, err := filepath.Glob(filepath.Join(dir, c.pattern))
		if err != nil {
			return nil, fmt.Errorf("list backups: %w", err)
		}

		slices.Sort(files)

		if len(files) > c.keep {
			old = append(old, files[:len(files)-c.keep]...)
		}
	}

	return old, nil
}

// PruneBackups removes the copies OldBackups lists, with their WAL sidecars.
func PruneBackups(dir string, keep int) error {
	old, err := OldBackups(dir, keep)
	if err != nil {
		return err
	}

	var errs []error

	for _, f := range old {
		errs = append(errs, removeCopy(f))
	}

	return errors.Join(errs...)
}

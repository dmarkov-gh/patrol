// Package storetest opens migrated databases for tests.
package storetest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store"
)

// Open opens p.DB, migrated through store.Migrate when behind, with synchronous=OFF, closed when the test ends;
// a new p.DB starts as a copy of the migrated template.
func Open(tb testing.TB, p *paths.Paths) (*sql.DB, error) {
	tb.Helper()

	if _, err := os.Stat(p.DB); errors.Is(err, fs.ErrNotExist) {
		if src, terr := template(); terr == nil {
			copyFile(src, p.DB)
		}
	}

	db, err := store.Open(p)
	if errors.Is(err, store.ErrNeedsMigrate) {
		err = store.Migrate(tb.Context(), p, tb.TempDir(), "test")
		if err != nil {
			return nil, err
		}

		db, err = store.Open(p)
	}

	if err != nil {
		return nil, err
	}

	tb.Cleanup(func() { _ = db.Close() })

	// Test databases skip the fsync of each commit; store.Open keeps its one connection, which holds the pragma.
	if _, err = db.ExecContext(tb.Context(), `PRAGMA synchronous=OFF`); err != nil {
		return nil, fmt.Errorf("synchronous off: %w", err)
	}

	return db, nil
}

// OpenRead opens the read pool of p.DB, which Open has migrated; closed when the test ends.
func OpenRead(tb testing.TB, p *paths.Paths) (*sql.DB, error) {
	tb.Helper()

	db, err := store.OpenRead(p)
	if err != nil {
		return nil, err
	}

	tb.Cleanup(func() { _ = db.Close() })

	return db, nil
}

// template is a database migrated once per schema, shared by every test process through the temp dir.
var template = sync.OnceValues(func() (string, error) { //nolint:gochecknoglobals // built once per process
	id, err := store.SchemaID()
	if err != nil {
		return "", err
	}

	path := filepath.Join(os.TempDir(), "patrol-storetest-"+id+".db")
	if _, err = os.Stat(path); err == nil {
		return path, nil
	}

	dir, err := os.MkdirTemp("", "patrol-storetest")
	if err != nil {
		return "", fmt.Errorf("template dir: %w", err)
	}

	defer os.RemoveAll(dir)

	fresh := filepath.Join(dir, "patrol.db")

	err = store.Migrate(context.Background(), &paths.Paths{DB: fresh}, dir, "template")
	if err != nil {
		return "", err
	}

	// A WAL left after the close would hold part of the schema; the template is the main file alone.
	if _, err = os.Stat(fresh + "-wal"); err == nil {
		return "", errors.New("migrated database kept its WAL")
	}

	return path, os.Rename(fresh, path)
})

// copyFile copies src to dst; a failure leaves dst missing, which Open migrates from scratch.
func copyFile(src, dst string) {
	data, err := os.ReadFile(src)
	if err != nil {
		return
	}

	if err = os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return
	}

	_ = os.WriteFile(dst, data, 0o600) //nolint:gosec // the test's own database path
}

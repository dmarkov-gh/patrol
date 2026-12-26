package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
)

func TestPinPagesMigration(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)
	k := slices.IndexFunc(all, func(m migration) bool { return strings.HasSuffix(m.ID, "_pin_pages.sql") })

	if err = applyMigrations(t.Context(), db, all[:k]); err != nil {
		t.Fatal(err)
	}

	for _, page := range []string{"patrol", "issues", "tasks", "reviews", "task", "sidebar"} {
		if _, err = db.ExecContext(t.Context(), `INSERT INTO pin (page, route, kind, widget, cols, rows, ord, created)
			VALUES (?, 'patrol/feature/docker', 'feature', 'feature', 1, 1, 1, 1)`, page); err != nil {
			t.Fatal(err)
		}
	}

	if err = applyMigrations(t.Context(), db, all[:k+1]); err != nil {
		t.Fatal(err)
	}

	var got string
	if err = db.QueryRowContext(t.Context(), `SELECT group_concat(page, ' ' ORDER BY page) FROM pin`).Scan(&got); err != nil {
		t.Fatal(err)
	}

	if want := "patrol sidebar"; got != want {
		t.Errorf("pages left = %q, want %q", got, want)
	}
}

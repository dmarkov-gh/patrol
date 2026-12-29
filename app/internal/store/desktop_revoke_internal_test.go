package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
)

func TestDesktopRevokeMigration(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)
	k := slices.IndexFunc(all, func(m migration) bool { return strings.HasSuffix(m.ID, "_desktop_revoke.sql") })

	if err = applyMigrations(t.Context(), db, all[:k]); err != nil {
		t.Fatal(err)
	}

	for _, d := range []struct {
		name, kind string
		revoked    int64
	}{{"live desktop", "desktop", 0}, {"old desktop", "desktop", 5}, {"live phone", "phone", 0}} {
		if _, err = db.ExecContext(t.Context(), `INSERT INTO remote_devices (token_hash, login, node, name, kind, created, last_seen, revoked)
			VALUES (?1, '', '', ?1, ?2, 1, 1, ?3)`, d.name, d.kind, d.revoked); err != nil {
			t.Fatal(err)
		}
	}

	if err = applyMigrations(t.Context(), db, all[:k+1]); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{"live desktop": "now", "old desktop": "before", "live phone": "live"} {
		var got string
		if err = db.QueryRowContext(t.Context(), `SELECT CASE revoked WHEN 0 THEN 'live' WHEN 5 THEN 'before' ELSE 'now' END
			FROM remote_devices WHERE name = ?`, name).Scan(&got); err != nil {
			t.Fatal(err)
		}

		if got != want {
			t.Errorf("%s: revoked %s, want %s", name, got, want)
		}
	}
}

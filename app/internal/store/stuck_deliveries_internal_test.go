package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
)

func TestStuckDeliveriesMigration(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)
	k := slices.IndexFunc(all, func(m migration) bool { return strings.HasSuffix(m.ID, "_stuck_deliveries.sql") })

	if err = applyMigrations(t.Context(), db, all[:k]); err != nil {
		t.Fatal(err)
	}

	if _, err = db.ExecContext(t.Context(), `INSERT INTO area_run (id, area, kind, head, started, ended, result)
		VALUES (1, 'keeper', 'call', '', 1, 2, 'no answer'), (2, 'guard', 'call', '', 1, 0, '')`); err != nil {
		t.Fatal(err)
	}

	for _, row := range []struct {
		id, run int
		expects string
	}{{1, 1, "answer"}, {2, 2, "answer"}, {3, 1, "none"}} {
		if _, err = db.ExecContext(t.Context(), `INSERT INTO delivery
			(id, at, channel, recipient, sender, kind, body, expects, taken_by_run, transport)
			VALUES (?, 1, 'run', 'keeper', 'user', 'message', 'b', ?, ?, 'delivered')`, row.id, row.expects, row.run); err != nil {
			t.Fatal(err)
		}
	}

	if err = applyMigrations(t.Context(), db, all[:k+1]); err != nil {
		t.Fatal(err)
	}

	var got string
	if err = db.QueryRowContext(t.Context(), `SELECT group_concat(transport || ' ' || reason || ' ' || last_error, '; ' ORDER BY id)
		FROM delivery`).Scan(&got); err != nil {
		t.Fatal(err)
	}

	if want := "failed unanswered run 1 ended without answering; delivered  ; delivered  "; got != want {
		t.Errorf("deliveries = %q, want %q", got, want)
	}
}

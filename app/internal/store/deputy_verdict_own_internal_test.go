package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
)

func TestDeputyVerdictRebuildKeepsRows(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)
	k := slices.IndexFunc(all, func(m migration) bool { return strings.HasSuffix(m.ID, "_deputy_verdict_own.sql") })

	if err = applyMigrations(t.Context(), db, all[:k]); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`INSERT INTO item (id, kind, category, origin, title, state, created, updated) VALUES (7, 'issue', 'bug', 'user', 't', 'new', 1, 1)`,
		`INSERT INTO deputy_verdict (id, item, ask, approver, level, mode, started) VALUES (1, 7, 3, 'guard', 2, 'trial', 1)`,
		`INSERT INTO deputy_verdict (id, item, ask, approver, level, mode, started) VALUES (2, 7, 4, 'sage', 3, 'trial', 1)`,
		`DELETE FROM deputy_verdict WHERE id = 2`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	if err = applyMigrations(t.Context(), db, all[:k+1]); err != nil {
		t.Fatal(err)
	}

	var next int64
	if err = db.QueryRowContext(t.Context(), `INSERT INTO deputy_verdict (item, ask, approver, level, mode, started)
		VALUES (7, 5, 'deputy', 3, 'trial', 1) RETURNING id`).Scan(&next); err != nil {
		t.Fatal(err)
	}

	var kept string
	if err = db.QueryRowContext(t.Context(), `SELECT group_concat(approver, ' ' ORDER BY id) FROM deputy_verdict`).Scan(&kept); err != nil {
		t.Fatal(err)
	}

	if kept != "guard deputy" || next != 3 {
		t.Errorf("approvers %q, next id %d; want the kept row and an id past the freed one", kept, next)
	}
}

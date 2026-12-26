package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
)

func TestDeputyInstructionsMigration(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)
	k := slices.IndexFunc(all, func(m migration) bool { return strings.HasSuffix(m.ID, "_deputy_instructions.sql") })

	if err = applyMigrations(t.Context(), db, all[:k]); err != nil {
		t.Fatal(err)
	}

	if _, err = db.ExecContext(t.Context(), `INSERT INTO deputy_standing (id, decision, by, at, ended) VALUES
		(1, 'small lands go', 'user', 10, 0), (2, 'dropped', 'user', 20, 25), (3, 'no new  dependency', 'user', 30, 0)`); err != nil {
		t.Fatal(err)
	}

	if err = applyMigrations(t.Context(), db, all[:k+1]); err != nil {
		t.Fatal(err)
	}

	var (
		got  string
		left int
	)

	if err = db.QueryRowContext(t.Context(), `SELECT group_concat(concat_ws('|', text, target, source, state, created_at, updated_at), '; ' ORDER BY id)
		FROM instruction`).Scan(&got); err != nil {
		t.Fatal(err)
	}

	const want = "small lands go|issues.deputy|user|on|10|10; no new  dependency|issues.deputy|user|on|30|30"
	if got != want {
		t.Errorf("instructions %q, want %q", got, want)
	}

	if err = db.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_schema WHERE name LIKE '%deputy_standing%'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d objects of deputy_standing are left, %v", left, err)
	}
}

package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/paths"
)

func TestFindingClassMigrationSeeds(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)
	k := slices.IndexFunc(all, func(m migration) bool { return strings.HasSuffix(m.ID, "_finding_class.sql") })

	if err = applyMigrations(t.Context(), db, all[:k]); err != nil {
		t.Fatal(err)
	}

	if _, err = db.ExecContext(t.Context(), `INSERT INTO item (id, kind, category, origin, title, state, created, updated, plan_ref) VALUES
		(5, 'issue', 'bug', 'area:renovator', 'copies', 'new', 1, 1, 'flow 3'),
		(6, 'issue', 'bug', 'area:renovator', 'states', 'landed', 1, 1, 'flow 7'),
		(7, 'issue', 'bug', 'user', 'layout', 'new', 1, 1, 'flow 8')`); err != nil {
		t.Fatal(err)
	}

	if err = applyMigrations(t.Context(), db, all[:k+1]); err != nil {
		t.Fatal(err)
	}

	var got string
	if err = db.QueryRowContext(t.Context(), `SELECT group_concat(concat_ws('|', key, count_only, state, filed), '; ' ORDER BY key)
		FROM finding_class`).Scan(&got); err != nil {
		t.Fatal(err)
	}

	const want = "arrows-select|1|counted|6; input-by-layout|1|counted|6; simplicity|1|counted|5; states|1|counted|6"
	if got != want {
		t.Errorf("classes %q, want %q", got, want)
	}
}

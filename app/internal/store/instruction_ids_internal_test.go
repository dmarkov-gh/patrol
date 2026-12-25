package store

import (
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/paths"
)

func TestInstructionIDsMigration(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)

	at := slices.IndexFunc(all, func(m migration) bool { return m.ID == "20261223220000_instruction_ids.sql" })
	if at < 0 {
		t.Fatal("the migration is not embedded")
	}

	if err = applyMigrations(t.Context(), db, all[:at]); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`INSERT INTO instruction (id, text, detail, target, source, state, created_at, updated_at) VALUES
			(1, 'a', 'd', 'tasks.request', 'user', 'on', 1, 2), (2, 'b', '', 'tasks.texts', 'DEMO-1', 'off', 3, 4)`,
		`INSERT INTO request_offer (id, title, state, created_at, updated_at) VALUES (5, 't', 'open', 1, 1)`,
		`INSERT INTO instruction_repo (instruction_id, repo, task_key, mr_url, note, done_at, offer, snoozed_at) VALUES
			(1, 'g/a', 'DEMO-1', 'u', 'n', 7, 5, 8), (2, 'g/b', '', '', '', 0, NULL, 0)`,
		`INSERT INTO event (at, kind, actor, payload) VALUES (1, 'instruction.changed', 'user', '{"instruction":9}')`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	if err = applyMigrations(t.Context(), db, all[:at+1]); err != nil {
		t.Fatal(err)
	}

	if _, err = db.ExecContext(t.Context(),
		`INSERT INTO instruction (text, source, created_at, updated_at) VALUES ('c', 'user', 1, 1)`); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		what, query string
		want        []string
	}{
		{"instructions", `SELECT concat_ws('|', id, text, detail, target, source, state, created_at, updated_at) FROM instruction ORDER BY id`,
			[]string{"1|a|d|tasks.request|user|on|1|2", "2|b||tasks.texts|DEMO-1|off|3|4", "10|c|||user|on|1|1"}},
		{"marks", `SELECT concat_ws('|', instruction_id, repo, task_key, mr_url, note, done_at, ifnull(offer, '-'), snoozed_at)
			FROM instruction_repo ORDER BY 1`,
			[]string{"1|g/a|DEMO-1|u|n|7|5|8", "2|g/b||||0|-|0"}},
		{"foreign keys", `SELECT "table" FROM pragma_foreign_key_check`, nil},
	} {
		if got := rowsOf(t, db, c.query); !slices.Equal(got, c.want) {
			t.Errorf("%s\n got %q\nwant %q", c.what, got, c.want)
		}
	}
}

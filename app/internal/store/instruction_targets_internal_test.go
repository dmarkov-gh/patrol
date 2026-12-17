package store

import (
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/paths"
)

func TestInstructionTargetsMigration(t *testing.T) {
	t.Parallel()

	db, err := OpenUnmigrated(&paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	all := embedded(t)

	at := slices.IndexFunc(all, func(m migration) bool { return m.ID == "20261214201343_instruction_targets.sql" })
	if at < 0 {
		t.Fatal("the migration is not embedded")
	}

	if err = applyMigrations(t.Context(), db, all[:at]); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`INSERT INTO instruction (id, text, target, source, state, reason, asker, repo, rejected, created_at, updated_at) VALUES
			(1, 'a', 'agent:editor', 'user', 'on', '', '', '', '', 1, 1),
			(2, 'b', 'agent:coder agent:editor repo:g/a', 'area:inspector', 'proposed', '', 'inspector', '', '', 1, 1),
			(3, 'c', 'repo:g/a', 'area:inspector', 'proposed', '', 'inspector', '', '', 1, 1),
			(4, 'd', 'agent:coder repo:g/a', 'DEMO-1', 'on', '', '', '', '', 1, 1),
			(5, 'e', 'repo:patrol', 'user', 'on', '', '', '', '', 1, 1),
			(6, 'f', '', 'user', 'off-asked', 'done', 'coder', '', '', 1, 1),
			(7, 'g', 'agent:coder', 'area:inspector', 'proposed', '', 'inspector', '', '', 1, 1),
			(8, 'h', 'agent:coder', 'user', 'off', '', '', '', 'not now', 1, 1)`,
		`INSERT INTO instruction_repo (instruction_id, repo, task_key, done_at) VALUES
			(2, 'g/a', '', 0), (3, 'g/a', '', 0), (4, 'g/a', 'DEMO-1', 0), (4, 'g/b', '', 7), (5, 'patrol', '', 0)`,
		`INSERT INTO delivery (at, channel, recipient, sender, body, conversation, kind, ref) VALUES
			(1, 'note', 'user', 'inspector', 'c', 'open', 'instruction', 'instruction:3'),
			(1, 'note', 'user', 'inspector', 'g', 'open', 'instruction', 'instruction:7')`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	if err = applyMigrations(t.Context(), db, all[:at+1]); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		what, query string
		want        []string
	}{
		{"instructions", `SELECT id || '|' || target || '|' || state || '|' || rejected || '|' || asker || reason FROM instruction ORDER BY id`,
			[]string{"1|tasks.texts|on||", "2|tasks.texts|proposed||inspector", "3|reviews.review|proposed||inspector", "4|tasks.request|on||",
				"5||off|it has no target|", "6||off|it has no target|", "7||off|it has no target|", "8||off|not now|"}},
		{"marks", `SELECT instruction_id || ' ' || repo || ' ' || task_key || ' ' || done_at FROM instruction_repo ORDER BY 1`,
			[]string{"2 g/a  0", "3 g/a  0", "4 g/a DEMO-1 0", "4 g/b  7", "5 patrol  0"}},
		{"deliveries", `SELECT ref || ' ' || conversation || ' ' || (answered_at > 0) FROM delivery ORDER BY id`,
			[]string{"instruction:3 open 0", "instruction:7 answered 1"}},
		{"events", `SELECT (payload ->> '$.instruction') || ' ' || (payload ->> '$.from') || ' ' || (payload ->> '$.to')
			FROM event WHERE kind = 'instruction.changed' ORDER BY seq`,
			[]string{"5 on off", "6 off-asked off", "7 proposed off"}},
	} {
		if got := rowsOf(t, db, c.query); !slices.Equal(got, c.want) {
			t.Errorf("%s\n got %q\nwant %q", c.what, got, c.want)
		}
	}
}

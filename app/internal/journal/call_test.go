package journal_test

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

// calls is a database holding an allowed, a denied, an MCP and a passed call, ids 1 to 4.
func calls(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`INSERT INTO session (name, kind, state, task_key, started_at) VALUES ('item:3:coder:1', 'step', 'running', 'K-1', 1)`,
		`INSERT INTO call (at, session, command, verdict, reason) VALUES (5, 'item:3:coder:1', 'git log', 'allow', '')`,
		`INSERT INTO call (at, session, command, verdict, reason) VALUES (6, 'item:3:coder:1', 'rm x', 'deny', 'no')`,
		`INSERT INTO call (at, session, tool, command, verdict, reason) VALUES (6, 'item:3:coder:1', 'mcp__x__read', '{}', '', '')`,
		`INSERT INTO call (at, session, command, verdict, reason) VALUES (7, '', 'ls', 'pass', '')`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	return db
}

func TestCallEvents(t *testing.T) {
	t.Parallel()

	db := calls(t)

	last, err := journal.LastCall(t.Context(), db)
	if err != nil || last != 4 {
		t.Fatalf("LastCall = %d, %v; want 4", last, err)
	}

	got, cursor, err := journal.CallEvents(t.Context(), db, 0, 2)
	if err != nil || cursor != 4 || len(got) != 2 {
		t.Fatalf("CallEvents = %+v, %d, %v; want the allow and the pass, cursor 4", got, cursor, err)
	}

	want := []journal.Event{
		{Kind: journal.CallAllowed, Text: "git log", Session: "item:3:coder:1", Task: "K-1", Actor: "coder", At: 5, Payload: journal.JSON(map[string]int64{"call": 1})},
		{Kind: journal.CallPassed, Text: "ls", Actor: "user", At: 7, Payload: journal.JSON(map[string]int64{"call": 4})},
	}

	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestCallEventsCursor(t *testing.T) {
	t.Parallel()

	db := calls(t)

	got, cursor, err := journal.CallEvents(t.Context(), db, 0, 1)
	if err != nil || cursor != 1 || len(got) != 1 {
		t.Fatalf("limit 1: %+v, %d, %v", got, cursor, err)
	}

	got, cursor, err = journal.CallEvents(t.Context(), db, 4, 10)
	if err != nil || cursor != 4 || len(got) != 0 {
		t.Fatalf("past the end: %+v, %d, %v; want none, cursor kept", got, cursor, err)
	}
}

func TestLastCallEmpty(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	if last, err := journal.LastCall(t.Context(), db); err != nil || last != 0 {
		t.Fatalf("LastCall = %d, %v; want 0", last, err)
	}
}

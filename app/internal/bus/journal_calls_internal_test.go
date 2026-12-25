package bus

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

// sessionCalls is a database where session S has a passed call at 5, a journal event at 10, an allowed call at 12
// answered ok, a journal event at 20, an allowed call at 25, an MCP call at 26 and a denied call, which journals
// call.denied at once.
func sessionCalls(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`DELETE FROM event`,
		`INSERT INTO call (at, session, command, verdict, reason) VALUES (5, 'S', 'pwd', 'pass', '')`,
		`INSERT INTO event (at, kind, actor, session) VALUES (10, 'session.busy', 'patrol', 'S')`,
		`INSERT INTO call (at, session, command, verdict, reason, result) VALUES (12, 'S', 'git log', 'allow', '', 'ok')`,
		`INSERT INTO event (at, kind, actor, session) VALUES (20, 'session.idle', 'patrol', 'S')`,
		`INSERT INTO call (at, session, command, verdict, reason) VALUES (25, 'S', 'ls -l', 'allow', '')`,
		`INSERT INTO call (at, session, tool, command, verdict, reason) VALUES (26, 'S', 'mcp__x__read', '{}', '', '')`,
		`INSERT INTO call (at, session, command, verdict, reason) VALUES (13, 'S', 'rm x', 'deny', 'no')`,
		`INSERT INTO call (at, session, command, verdict, reason) VALUES (15, 'other', 'ls', 'pass', '')`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	return db
}

func kindsOf(events []journal.Event) []string {
	out := make([]string, len(events))
	for i := range events {
		out[i] = events[i].Kind
	}

	return out
}

func TestJournalListSessionCalls(t *testing.T) {
	t.Parallel()

	j := Journal{DB: sessionCalls(t)}

	got, err := j.List(t.Context(), &journal.Query{Session: "S", Newest: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{journal.CallPassed, "session.busy", journal.CallAllowed, journal.CallAnswered, "session.idle",
		journal.CallAllowed, journal.CallDenied}
	if !slices.Equal(kindsOf(got), want) {
		t.Fatalf("kinds %v, want %v (the denied call once, from the journal; the other session's call is not here)", kindsOf(got), want)
	}

	if got[2].Seq >= 0 || got[3].Seq >= 0 || got[2].Seq == got[3].Seq || got[2].Text != "git log" || got[3].Text != "ok" {
		t.Errorf("call %+v and answer %+v want distinct negative seqs and their texts", got[2], got[3])
	}

	newest, err := journal.SessionCalls(t.Context(), j.DB, "S", 0, 0, 1)
	if err != nil || len(newest) != 1 || newest[0].Text != "ls -l" {
		t.Errorf("limit 1: %+v, %v; want the newest Bash call", newest, err)
	}
}

func TestJournalListSessionCallsSameSecond(t *testing.T) {
	t.Parallel()

	db := sessionCalls(t)

	for _, q := range []string{
		`INSERT INTO call (at, session, command, verdict, reason, result) VALUES (40, 'S', 'first', 'allow', '', 'r1')`,
		`INSERT INTO call (at, session, command, verdict, reason, result) VALUES (40, 'S', 'second', 'allow', '', 'r2')`,
	} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	got, err := Journal{DB: db}.List(t.Context(), &journal.Query{Session: "S", Newest: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}

	pos := map[string]int{}
	for i := range got {
		pos[got[i].Text] = i
	}

	if pos["first"] >= pos["r1"] || pos["r1"] >= pos["second"] || pos["second"] >= pos["r2"] {
		t.Errorf("positions %v want first, r1, second, r2 in order", pos)
	}

	if pos["r1"] != pos["first"]+1 || pos["r2"] != pos["second"]+1 {
		t.Errorf("positions %v want each answer right after its call", pos)
	}
}

func TestJournalListSessionCallsAdmits(t *testing.T) {
	t.Parallel()

	db := sessionCalls(t)
	j := Journal{DB: db}

	var denied, idle int64
	if err := db.QueryRowContext(t.Context(), `SELECT seq FROM event WHERE kind = 'call.denied'`).Scan(&denied); err != nil {
		t.Fatal(err)
	}

	if err := db.QueryRowContext(t.Context(), `SELECT seq FROM event WHERE kind = 'session.idle'`).Scan(&idle); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		q    journal.Query
		want []string
	}{
		"chatter skipped": {journal.Query{Session: "S", Skip: journal.Chatter()}, []string{journal.CallDenied}},
		"kind listed":     {journal.Query{Session: "S", Kinds: []string{journal.CallAllowed}}, []string{journal.CallAllowed, journal.CallAllowed}},
		"prefix": {journal.Query{Session: "S", KindPrefixes: []string{"call."}},
			[]string{journal.CallPassed, journal.CallAllowed, journal.CallAnswered, journal.CallAllowed, journal.CallDenied}},
		"item query": {journal.Query{Session: "S", Item: 5}, nil},
		// The page holds the busy and idle events: the call at 5 is before its window, the one at 25 inside it.
		"older page": {journal.Query{Session: "S", Before: denied, Newest: true, Limit: 2},
			[]string{"session.busy", journal.CallAllowed, journal.CallAnswered, "session.idle", journal.CallAllowed}},
		// Before the idle event at 20 the page is the busy event at 10: calls at 5 and 25 are outside [10, 20].
		"before idle": {journal.Query{Session: "S", Before: idle, Newest: true, Limit: 1},
			[]string{"session.busy", journal.CallAllowed, journal.CallAnswered}},
	} {
		got, err := j.List(t.Context(), &tc.q)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if !slices.Equal(kindsOf(got), tc.want) {
			t.Errorf("%s: kinds %v, want %v", name, kindsOf(got), tc.want)
		}
	}
}

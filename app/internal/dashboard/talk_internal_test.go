package dashboard

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/web"
)

var talkNow = time.Unix(100_000, 0)

func talkOf(talk []web.TalkRow, name string) []web.TalkRow {
	var out []web.TalkRow

	for _, r := range talk {
		if r.Session == name {
			out = append(out, r)
		}
	}

	return out
}

// talkDB holds what patrol and the sessions said around talkNow.
func talkDB(t *testing.T) *sql.DB {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	now := talkNow.Unix()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (?, 'session', 'steward', 'patrol', ?)`,
			[]any{now - 60, "#24 needs you: coder blocked\nmore"}},
		{`INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (?, 'session', 'steward', 'patrol', 'old')`, []any{now - 3600}},
		{`INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (?, 'session', 'DEMO-1', 'patrol', 'not the steward')`,
			[]any{now - 10}},
		{`INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (?, 'session', 'DEMO-1', 'DEMO-1:api', 'plan step 2 is done')`,
			[]any{now - 5}},
		{`INSERT INTO call (at, session, command, verdict, reason, result) VALUES (?, 'steward', ?, '', '', 'commented on #24')`,
			[]any{now - 30, "scripts/patrol issue comment 24 -f x.md"}},
		{`INSERT INTO call (at, session, command, verdict, reason) VALUES (?, 'steward', 'git status', '', '')`,
			[]any{now - 20}},
		{`INSERT INTO call (at, session, command, verdict, reason) VALUES (?, 'steward', 'scripts/patrol ship merge 3', 'deny', 'only the user taps merge')`,
			[]any{now - 15}},
		{`INSERT INTO call (at, session, command, verdict, reason) VALUES (?, 'steward', 'git push origin i82', 'deny', 'git writes run in patrol')`,
			[]any{now - 14}},
		{`INSERT INTO call (at, session, command, verdict, reason) VALUES (?, 'DEMO-1:api', ?, 'allow', '')`,
			[]any{now - 12, "/r/bin/patrol say DEMO-1 done"}},
		{`INSERT INTO call (at, session, command, verdict, reason, result) VALUES (?, 'review:7', 'scripts/patrol review show 7', '', '', '3 findings')`,
			[]any{now - 11}},
		{`INSERT INTO call (at, session, command, verdict, reason, result) VALUES (?, 'DEMO-1', 'scripts/patrol task show DEMO-1', '', '', 'working')`,
			[]any{now - 3600}},
		{`INSERT INTO session (name, kind, task_key, state, started_at, ended_at) VALUES ('DEMO-1', 'planner', 'DEMO-1', 'running', 1, 0)`, nil},
		{`INSERT INTO session (name, kind, task_key, state, started_at, ended_at) VALUES ('DEMO-1:api', 'step', 'DEMO-1', 'ended', 1, ?)`,
			[]any{now - 10}},
		{`INSERT INTO session (name, kind, item_kind, state, started_at, ended_at) VALUES ('item:7:reviewer:1', 'step', 'review', 'ended', 1, ?)`,
			[]any{now - 5}},
		{`INSERT INTO session (name, kind, task_key, state, started_at, ended_at) VALUES ('DEMO-2', 'planner', 'DEMO-2', 'ended', 1, 50)`, nil},
	} {
		if _, err = db.ExecContext(t.Context(), q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func TestSessionTalk(t *testing.T) {
	t.Parallel()

	talk, err := SessionTalk(t.Context(), talkDB(t), "/r", talkNow, DefaultLimits().TalkSpan)
	if err != nil {
		t.Fatal(err)
	}

	// in, denied, shell, from, text, answer
	for session, want := range map[string][]string{
		"steward": {
			"false|true|true||git push origin i82|git writes run in patrol",
			"false|true|false||ship merge 3|only the user taps merge",
			"false|false|false||issue comment 24 -f x.md|commented on #24",
			"true|false|false||#24 needs you: coder blocked|",
		},
		"DEMO-1:api": {"false|false|false||say DEMO-1 done|"},
		"review:7":   {"false|false|false||review show 7|3 findings"},
		"DEMO-1":     {"true|false|false|DEMO-1:api|plan step 2 is done|", "true|false|false||not the steward|"},
	} {
		rows := talkOf(talk, session)
		got := make([]string, 0, len(rows))

		for _, r := range rows {
			got = append(got, fmt.Sprintf("%t|%t|%t|%s|%s|%s", r.In, r.Denied, r.Shell, r.From, r.Text, r.Answer))
		}

		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", session, got, want)
		}
	}
}

func TestPatrolMail(t *testing.T) {
	t.Parallel()

	mail, err := PatrolMail(t.Context(), talkDB(t), talkNow, DefaultLimits().TalkSpan)
	if err != nil || len(mail) != 2 || mail[0].To != "DEMO-1" || mail[0].Kind != "planner" || mail[0].Text != "not the steward" {
		t.Errorf("mail %+v %v", mail, err)
	}
}

func TestEndedSessions(t *testing.T) {
	t.Parallel()

	ended, err := EndedSessions(t.Context(), talkDB(t), talkNow, DefaultLimits().TalkSpan)
	if err != nil || len(ended) != 2 || ended[0].Name != "item:7:reviewer:1" || ended[0].Item != "review" ||
		ended[1].Name != "DEMO-1:api" || ended[1].Kind != "step" || ended[1].Item != "" {
		t.Errorf("ended %+v %v", ended, err)
	}
}

// endedDB holds three review sessions ended within a day, one older, an issue one and an ask call.
func endedDB(t *testing.T) *sql.DB {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	for _, q := range []struct {
		name, kind, item string
		at               int64
	}{
		{"item:1:reviewer:1", "step", "review", now - 300},
		{"item:2:reviewer:1", "step", "review", now - 100},
		{"item:3:reviewer:1", "step", "review", now - 200},
		{"item:4:reviewer:1", "step", "review", now - 25*3600},
		{"item:5:coder:1", "step", "issue", now - 50},
		{"ask:sage:1", "step", "", now - 40},
	} {
		if _, err = db.ExecContext(t.Context(),
			`INSERT INTO session (name, kind, item_kind, state, started_at, ended_at) VALUES (?, ?, ?, 'ended', 1, ?)`,
			q.name, q.kind, q.item, q.at); err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func TestFeatureEndedKeepsTheFeaturesRecentSessions(t *testing.T) {
	t.Parallel()

	db := endedDB(t)

	feature := testMan.OfSession("item:1:reviewer:1", "step", "", "review")
	if feature == "" || feature == testMan.OfSession("item:5:coder:1", "step", "", "issue") {
		t.Fatalf("feature %q", feature)
	}

	for limit, want := range map[int][]string{
		2:  {"item:2:reviewer:1", "item:3:reviewer:1"},
		20: {"item:2:reviewer:1", "item:3:reviewer:1", "item:1:reviewer:1"},
	} {
		got, err := FeatureEnded{DB: db, Manifest: testMan, Span: 24 * time.Hour, Limit: limit}.Ended(t.Context(), feature)
		if err != nil {
			t.Fatal(err)
		}

		names := make([]string, 0, len(got))
		for _, r := range got {
			names = append(names, r.Name)
		}

		if !slices.Equal(names, want) {
			t.Errorf("limit %d: %q, want %q", limit, names, want)
		}
	}
}

func TestTalkDropsStaleWarning(t *testing.T) {
	t.Parallel()

	plain := "patrol: this build is 1 commit behind under app" + web.StaleTail
	dirty := "patrol: this dirty build of abc1234 is 2 commits behind under app" + web.StaleTail
	other := "patrol: something else"

	for name, c := range map[string]struct{ in, drop, answer string }{
		"plain":      {plain + "\nanswer\nmore", "answer\nmore", "answer"},
		"dirty":      {dirty + "\nanswer", "answer", "answer"},
		"only stale": {plain, "", ""},
		"none":       {"answer\nmore", "answer\nmore", "answer"},
		"no tail":    {other + "\nanswer", other + "\nanswer", other},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := dropStale(c.in); got != c.drop {
				t.Errorf("dropStale = %q, want %q", got, c.drop)
			}

			if got := talkLine(dropStale(c.in)); got != c.answer {
				t.Errorf("answer = %q, want %q", got, c.answer)
			}
		})
	}
}

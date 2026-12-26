package dashboard

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"patrol/internal/testkit"
	"patrol/internal/web"
)

func callExec(t *testing.T, db *sql.DB, query string) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(), query); err != nil {
		t.Fatal(err)
	}
}

// callItems adds issue 7, part 8 of DEMO-1 and a chat session of DEMO-1.
func callItems(t *testing.T, db *sql.DB) {
	t.Helper()

	callExec(t, db, `INSERT INTO item (id, created, updated, kind, category, origin, repo, branch, task, title) VALUES
		(7, 1, 1, 'issue', 'bug', 'user', '', '', '', 't'), (8, 1, 1, 'part', '', 'user', 'r', 'b', 'DEMO-1', 't')`)
	callExec(t, db, `INSERT INTO session (name, kind, state, task_key, started_at) VALUES ('chat-1', 'chat', 'running', 'DEMO-1', 1)`)
}

func TestCallsFilters(t *testing.T) {
	t.Parallel()

	db := deliveryDB(t)
	callItems(t, db)
	callExec(t, db, `INSERT INTO call (id, at, session, command, verdict, reason, status, run_ms, kind, target) VALUES
		(1, 100, 'item:7:coder:1', 'git status', 'allow', '', 'ok', 42, 'git', 'lane'),
		(2, 200, 'item:8:coder:2', 'make', 'allow', '', 'failed', 9, 'other', ''),
		(3, 300, 'chat-1', 'ls', 'allow', '', '', NULL, 'other', ''),
		(4, 400, 'DEMO-1', 'git push', 'deny', 'no', '', NULL, 'git', 'origin'),
		(5, 500, 'chat-agent-coder', 'git log', 'allow', '', 'interrupted', 5, 'git', 'lane'),
		(6, 600, '', 'old', '', '', 'background', NULL, '', '')`)

	callExec(t, db, `INSERT INTO db_query (id, target, session, sql, at, status, call_id) VALUES (9, 'pg', 'chat-1', 'select 1', 300, 'ok', 3)`)

	l := CallLog{DB: db}

	for name, c := range map[string]struct {
		f    web.CallFilter
		want []int64
	}{
		"none":                 {web.CallFilter{}, []int64{6, 5, 4, 3, 2, 1}},
		"agent, its chat too":  {web.CallFilter{Agent: "coder"}, []int64{5, 2, 1}},
		"planner":              {web.CallFilter{Agent: "planner"}, []int64{4}},
		"user":                 {web.CallFilter{Agent: "user"}, []int64{6}},
		"task":                 {web.CallFilter{Task: "DEMO-1"}, []int64{4, 3, 2}},
		"issue":                {web.CallFilter{Item: 7}, []int64{1}},
		"session":              {web.CallFilter{Session: "chat-1"}, []int64{3}},
		"kind":                 {web.CallFilter{Kind: "git"}, []int64{5, 4, 1}},
		"target":               {web.CallFilter{Target: "lane"}, []int64{5, 1}},
		"ok":                   {web.CallFilter{Status: "ok"}, []int64{1}},
		"failed":               {web.CallFilter{Status: "failed"}, []int64{2}},
		"interrupted":          {web.CallFilter{Status: "interrupted"}, []int64{5}},
		"background":           {web.CallFilter{Status: "background"}, []int64{6}},
		"denied":               {web.CallFilter{Status: "denied"}, []int64{4}},
		"unknown":              {web.CallFilter{Status: "unknown"}, []int64{3}},
		"time, to exclusive":   {web.CallFilter{From: 200, To: 400}, []int64{3, 2}},
		"agent, task and kind": {web.CallFilter{Agent: "coder", Task: "DEMO-1", Kind: "other"}, []int64{2}},
		"an unknown agent":     {web.CallFilter{Agent: "nobody"}, nil},
	} {
		page, err := l.Calls(t.Context(), &c.f, "", 10)
		if err != nil {
			t.Fatal(name, err)
		}

		var got []int64
		for i := range page.Entries {
			got = append(got, page.Entries[i].ID)
		}

		if !slices.Equal(got, c.want) || page.Total != len(c.want) || page.Before != "" {
			t.Errorf("%s: %v of %d, before %q, want %v", name, got, page.Total, page.Before, c.want)
		}
	}

	for _, f := range []web.CallFilter{{Kind: "nope"}, {Status: "nope"}} {
		if _, err := l.Calls(t.Context(), &f, "", 10); !errors.Is(err, web.ErrCallFilter) {
			t.Errorf("%+v: %v, want ErrCallFilter", f, err)
		}
	}

	checkCallRows(t, l)
}

// checkCallRows fails unless the calls after 500 below the first page name their item, its kind, the task and the status.
func checkCallRows(t *testing.T, l CallLog) {
	t.Helper()

	first, err := l.Calls(t.Context(), &web.CallFilter{}, "", 2)
	if err != nil || len(first.Entries) != 2 || first.Total != 6 {
		t.Fatalf("first portion %+v, %v", first, err)
	}

	next, err := l.Calls(t.Context(), &web.CallFilter{}, first.Before, 10)
	if err != nil || len(next.Entries) != 4 {
		t.Fatalf("second portion %+v, %v", next, err)
	}

	for i, want := range []*web.CallRow{
		{ID: 4, Who: "planner", Status: "denied", Task: "DEMO-1"},
		{ID: 3, Who: "chat", Status: "unknown", Task: "DEMO-1", Query: 9},
		{ID: 2, Who: "coder", Status: "failed", Item: 8, ItemKind: "part", Task: "DEMO-1"},
		{ID: 1, Who: "coder", Status: "ok", Item: 7, ItemKind: "issue"},
	} {
		r := next.Entries[i]
		if got := (web.CallRow{ID: r.ID, Who: r.Who, Status: r.Status, Item: r.Item, ItemKind: r.ItemKind, Task: r.Task, Query: r.Query}); got != *want {
			t.Errorf("row %+v, want %+v", got, *want)
		}

		if (r.RunMS != nil) != (r.ID <= 2) {
			t.Errorf("call %d run time %v", r.ID, r.RunMS)
		}
	}
}

// TestCallsAnswerInTime reads a page and its total over 200,000 calls: a third by coder, 2,000 sessions, one rare target.
func TestCallsAnswerInTime(t *testing.T) {
	t.Parallel()

	const (
		limit = 200 * time.Millisecond
		runs  = 5
	)

	db := deliveryDB(t)
	callItems(t, db)
	callExec(t, db, `WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 200000)
		INSERT INTO call (at, session, command, verdict, reason, env, status, run_ms, kind, target)
		SELECT 1000000 + i * 10,
			CASE i % 3 WHEN 0 THEN 'item:' || (i / 100 % 700 + 1) || ':coder:' || (i / 100 + 1)
				WHEN 1 THEN 'item:' || (i / 100 % 700 + 1) || ':reviewer:' || (i / 100 + 1) ELSE 'DEMO-' || (i / 1000 + 1) END,
			'git -C /work/lanes/i' || i || ' ' || hex(zeroblob(80)), CASE WHEN i % 200 = 0 THEN 'deny' ELSE 'allow' END, 'r',
			'{"root":"' || hex(zeroblob(200)) || '"}', CASE WHEN i % 200 = 0 OR i % 9 = 0 THEN '' WHEN i % 50 = 1 THEN 'failed' ELSE 'ok' END, i % 5000,
			CASE i % 4 WHEN 0 THEN 'git' WHEN 1 THEN 'patrol' WHEN 2 THEN 'other' ELSE 'kubernetes' END,
			CASE WHEN i IN (5, 9000) THEN 'rare' ELSE 'target-' || i % 40 END FROM n`)

	l := CallLog{DB: db}

	for _, c := range []struct {
		name   string
		f      web.CallFilter
		before string
	}{
		{"none", web.CallFilter{}, ""},
		{"none, deep", web.CallFilter{}, web.CallCursor(1_000_500, 50)},
		{"session", web.CallFilter{Session: "item:7:coder:7"}, ""},
		{"agent", web.CallFilter{Agent: "coder"}, ""},
		{"task", web.CallFilter{Task: "DEMO-1"}, ""},
		{"issue", web.CallFilter{Item: 7}, ""},
		{"kind", web.CallFilter{Kind: "git"}, ""},
		{"kind, no call", web.CallFilter{Kind: "database"}, ""},
		{"target", web.CallFilter{Target: "rare"}, ""},
		{"ok", web.CallFilter{Status: "ok"}, ""},
		{"denied", web.CallFilter{Status: "denied"}, ""},
		{"unknown", web.CallFilter{Status: "unknown"}, ""},
		{"time", web.CallFilter{From: 1_500_000, To: 2_500_000}, ""},
		{"agent, kind, status and time", web.CallFilter{Agent: "coder", Kind: "git", Status: "ok", From: 1_100_000}, ""},
	} {
		best := time.Hour
		total := 0

		for range runs {
			start := time.Now()

			page, err := l.Calls(t.Context(), &c.f, c.before, web.DefaultLimits().Window)
			if err != nil {
				t.Fatal(c.name, err)
			}

			best = min(best, time.Since(start))
			total = page.Total
		}

		t.Logf("%s: %s, %d calls", c.name, best.Round(time.Millisecond/10), total)

		if best > testkit.Bound(limit) {
			t.Errorf("%s took %s, want under %s", c.name, best, testkit.Bound(limit))
		}
	}
}

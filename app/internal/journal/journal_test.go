package journal_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

// recorded is a journal of a phase change, an item move and a message, in that order.
func recorded(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range []*journal.Event{
		{Kind: "task.phase", Actor: "planner", Task: "K-1", Text: "working"},
		{Kind: "item.state", Actor: "lead", Item: 7, Session: "steward"},
		{Kind: "say", Actor: "planner", Task: "K-1", Session: "K-1:pay", Payload: journal.JSON(map[string]string{"text": "hi"})},
	} {
		if _, err := journal.Record(t.Context(), db, e); err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func TestListItems(t *testing.T) {
	t.Parallel()

	db := recorded(t)

	if _, err := journal.Record(t.Context(), db, &journal.Event{Kind: "step.started", Actor: "lead", Item: 9}); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct {
		q    journal.Query
		want []string
	}{
		"items alone": {journal.Query{Items: []int64{7, 9}}, []string{"item.state", "step.started"}},
		"with task":   {journal.Query{Task: "K-1", Items: []int64{7}}, []string{"task.phase", "item.state", "say"}},
		"after": {
			journal.Query{Task: "K-1", Items: []int64{7, 9}, After: 1}, []string{"item.state", "say", "step.started"},
		},
		"skip": {
			journal.Query{Task: "K-1", Items: []int64{7, 9}, Skip: []string{"say"}},
			[]string{"task.phase", "item.state", "step.started"},
		},
		"other item": {journal.Query{Items: []int64{8}}, []string{}},
		"no filter":  {journal.Query{After: 3}, []string{"step.started"}},
	} {
		events, err := journal.List(t.Context(), db, &tc.q)
		if err != nil {
			t.Fatal(err)
		}

		got := make([]string, 0, len(events))
		for k := range events {
			got = append(got, events[k].Kind)
		}

		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestListFilters(t *testing.T) {
	t.Parallel()

	db := recorded(t)

	for name, tc := range map[string]struct {
		q    journal.Query
		want []string
	}{
		"all":         {journal.Query{}, []string{"task.phase", "item.state", "say"}},
		"task":        {journal.Query{Task: "K-1"}, []string{"task.phase", "say"}},
		"item":        {journal.Query{Item: 7}, []string{"item.state"}},
		"session":     {journal.Query{Session: "K-1:pay"}, []string{"say"}},
		"after":       {journal.Query{After: 2}, []string{"say"}},
		"kinds":       {journal.Query{Kinds: []string{"say", "task.phase"}}, []string{"task.phase", "say"}},
		"prefixes":    {journal.Query{Kinds: []string{"say"}, KindPrefixes: []string{"item."}}, []string{"item.state", "say"}},
		"prefix only": {journal.Query{KindPrefixes: []string{"task."}}, []string{"task.phase"}},
		"newest two":  {journal.Query{Limit: 2, Newest: true}, []string{"item.state", "say"}},
		"oldest two":  {journal.Query{Limit: 2}, []string{"task.phase", "item.state"}},
		"no such one": {journal.Query{Task: "Z-9"}, []string{}},
	} {
		events, err := journal.List(t.Context(), db, &tc.q)
		if err != nil {
			t.Fatal(err)
		}

		got := make([]string, 0, len(events))
		for k := range events {
			got = append(got, events[k].Kind)
		}

		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// Rows that change state journal themselves, whichever process writes them.
func TestStateChangesJournalThemselves(t *testing.T) {
	t.Parallel()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`INSERT INTO session (name, kind, state, task_key, started_at) VALUES ('item:3:coder:1', 'step', 'running', 'K-1', 1)`,
		`UPDATE session SET busy_at = 10 WHERE name = 'item:3:coder:1'`,
		`UPDATE session SET state = 'running' WHERE name = 'item:3:coder:1'`,
		`INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (1, 'session', 'item:3:coder:1', 'K-1', 'rebase please')`,
		`INSERT INTO call (at, session, command, verdict, reason) VALUES (1, 'item:3:coder:1', 'git push', 'deny', 'not here')`,
		`UPDATE session SET idle_at = 20 WHERE name = 'item:3:coder:1'`,
		`UPDATE session SET state = 'ended' WHERE name = 'item:3:coder:1'`,
	} {
		if _, xerr := db.ExecContext(t.Context(), q); xerr != nil {
			t.Fatalf("%s: %v", q, xerr)
		}
	}

	events, err := journal.List(t.Context(), db, &journal.Query{Task: "K-1"})
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, 0, len(events))
	for k := range events {
		got = append(got, events[k].Kind+" "+events[k].Actor+" "+events[k].Session+" "+events[k].Text)
	}

	const s = "item:3:coder:1"

	want := []string{
		"session.running patrol " + s + " ", "session.busy coder " + s + " ", "say planner " + s + " rebase please",
		"call.denied coder " + s + " git push", "session.idle coder " + s + " ", "session.ended patrol " + s + " ",
	}
	if !slices.Equal(got, want) {
		t.Errorf("journal\n got %q\nwant %q", got, want)
	}
}

func TestStaleMatchesPrune(t *testing.T) {
	t.Parallel()

	db := recorded(t)
	now := time.Now()

	// Seq 4 is month-old chatter, 5 and 6 year-old phases: the cursor at 5 has not passed those two.
	staleFixture(t, db, now)

	stale, err := journal.Stale(t.Context(), db, now, journal.HistoryKeep, twoWeeks, bus.Unpassed)
	if err != nil {
		t.Fatal(err)
	}

	if n, perr := journal.Prune(t.Context(), db, now, journal.HistoryKeep, twoWeeks, bus.Unpassed); perr != nil || n != stale || n != 1 {
		t.Fatalf("pruned %d, %v; want the %d Stale counted: the chatter, not the lines the cursor has not passed", n, perr, stale)
	}

	if left, lerr := journal.Stale(t.Context(), db, now, journal.HistoryKeep, twoWeeks, bus.Unpassed); lerr != nil || left != 0 {
		t.Fatalf("stale %d, %v after the prune, want 0", left, lerr)
	}
}

// staleFixture drops the subscriptions of db, records three old lines and opens a cursor at the second.
func staleFixture(t *testing.T, db *sql.DB, now time.Time) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(), `DELETE FROM subscription`); err != nil {
		t.Fatal(err)
	}

	for _, e := range []*journal.Event{
		{At: now.Add(-30 * 24 * time.Hour).Unix(), Kind: "session.busy", Actor: "planner"},
		{At: now.Add(-400 * 24 * time.Hour).Unix(), Kind: "task.phase", Actor: "planner"},
		{At: now.Add(-400 * 24 * time.Hour).Unix(), Kind: "task.phase", Actor: "planner"},
	} {
		if _, err := journal.Record(t.Context(), db, e); err != nil {
			t.Fatal(err)
		}
	}

	_, err := db.ExecContext(t.Context(), `INSERT INTO subscription (subscriber, kind, text, seq, due, at, state, created)
		VALUES ('renovator', 'item.state', 'x', 5, 0, 0, 'open', 0)`)
	if err != nil {
		t.Fatal(err)
	}
}

const twoWeeks = 14 * 24 * time.Hour

func TestJournalPruneUsesChatterKeep(t *testing.T) {
	t.Parallel()

	db := recorded(t)
	now := time.Now()
	day := 24 * time.Hour

	if _, err := db.ExecContext(t.Context(), `DELETE FROM subscription`); err != nil {
		t.Fatal(err)
	}

	for _, e := range []*journal.Event{
		{At: now.Add(-4 * day).Unix(), Kind: journal.CallPassed, Actor: "planner"},
		{At: now.Add(-4 * day).Unix(), Kind: "step.started", Actor: "planner"},
		{At: now.Add(-day).Unix(), Kind: journal.CallPassed, Actor: "planner"},
	} {
		if _, err := journal.Record(t.Context(), db, e); err != nil {
			t.Fatal(err)
		}
	}

	if n, err := journal.Prune(t.Context(), db, now, 30*day, 3*day, bus.Unpassed); err != nil || n != 1 {
		t.Fatalf("pruned %d, %v; want the 4-day-old call.passed alone", n, err)
	}

	events, err := journal.List(t.Context(), db, &journal.Query{Kinds: []string{journal.CallPassed, "step.started"}})
	if err != nil || len(events) != 2 || events[0].Kind != "step.started" || events[1].Kind != journal.CallPassed {
		t.Fatalf("after prune %+v, %v; want the 4-day-old step.started and the 1-day-old call.passed", events, err)
	}
}

func TestPruneKeepsHistoryLongerThanChatter(t *testing.T) {
	t.Parallel()

	db := recorded(t)
	now := time.Now()

	if _, err := db.ExecContext(t.Context(), `DELETE FROM subscription`); err != nil {
		t.Fatal(err)
	}

	for _, e := range []*journal.Event{
		{At: now.Add(-30 * 24 * time.Hour).Unix(), Kind: "session.busy", Actor: "planner"},
		{At: now.Add(-30 * 24 * time.Hour).Unix(), Kind: "task.phase", Actor: "planner"},
		{At: now.Add(-400 * 24 * time.Hour).Unix(), Kind: "task.phase", Actor: "planner"},
	} {
		if _, err := journal.Record(t.Context(), db, e); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := journal.Prune(t.Context(), db, now, journal.HistoryKeep, twoWeeks, bus.Unpassed); err != nil {
		t.Fatal(err)
	}

	events, err := journal.List(t.Context(), db, &journal.Query{})
	if err != nil || len(events) != 4 || events[3].Kind != "task.phase" || events[3].At > now.Add(-29*24*time.Hour).Unix() {
		t.Fatalf("after prune %+v, %v; want the three recent ones and the month-old phase", events, err)
	}
}

// keepFixture is a journal of an hour-old line for an open item, a settled one, a live task, a done one and none.
func keepFixture(t *testing.T, now time.Time) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`DELETE FROM subscription`,
		`INSERT INTO item (id, created, updated, category, origin, title, state) VALUES (1, 1, 1, 'bug', 'user', 'open', 'working')`,
		`INSERT INTO item (id, created, updated, category, origin, title, state) VALUES (2, 1, 1, 'bug', 'user', 'shut', 'done')`,
		`INSERT INTO task (key, stage) VALUES ('K-1', 'parts'), ('K-2', 'done')`,
		`DELETE FROM event`,
	} {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	at := now.Add(-time.Hour).Unix()

	for _, e := range []*journal.Event{
		{At: at, Kind: "item.state", Actor: "lead", Item: 1},
		{At: at, Kind: "item.state", Actor: "lead", Item: 2},
		{At: at, Kind: "task.phase", Actor: "planner", Task: "K-1"},
		{At: at, Kind: "task.phase", Actor: "planner", Task: "K-2"},
		{At: at, Kind: "task.phase", Actor: "planner"},
	} {
		if _, err = journal.Record(t.Context(), db, e); err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func TestJournalPruneHonorsKeep(t *testing.T) {
	t.Parallel()

	now := time.Now()
	db := keepFixture(t, now)

	year, yerr := journal.Stale(t.Context(), db, now, journal.HistoryKeep, twoWeeks, bus.Unpassed)
	stale, serr := journal.Stale(t.Context(), db, now, 0, twoWeeks, bus.Unpassed)

	if yerr != nil || serr != nil || year != 0 || stale != 3 {
		t.Fatalf("a year's keep holds %d, %v and no keep %d, %v; want none and the three lines", year, yerr, stale, serr)
	}

	if n, perr := journal.Prune(t.Context(), db, now, 0, twoWeeks, bus.Unpassed); perr != nil || n != stale {
		t.Fatalf("pruned %d, %v; want the %d Stale counted: the settled item's, the done task's and the loose line", n, perr, stale)
	}

	wantOpenLines(t, db)
}

// wantOpenLines checks the journal holds only the open item's line and the live task's.
func wantOpenLines(t *testing.T, db *sql.DB) {
	t.Helper()

	events, err := journal.List(t.Context(), db, &journal.Query{})
	if err != nil || len(events) != 2 || events[0].Item != 1 || events[1].Task != "K-1" {
		t.Fatalf("after prune %+v, %v; want the open item's and the live task's line", events, err)
	}
}

// pruned records four year-old events, seq 1 to 4, inserts the subscriptions (seq, due, at, state) and returns the seqs
// that survive Prune.
func pruned(t *testing.T, subs [][4]any) []int64 {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	if _, err = db.ExecContext(t.Context(), `DELETE FROM subscription`); err != nil {
		t.Fatal(err)
	}

	for range 4 {
		e := &journal.Event{At: now.Add(-400 * 24 * time.Hour).Unix(), Kind: "task.phase", Actor: "planner"}
		if _, err = journal.Record(t.Context(), db, e); err != nil {
			t.Fatal(err)
		}
	}

	for _, s := range subs {
		_, err = db.ExecContext(t.Context(), `INSERT INTO subscription (subscriber, kind, text, seq, due, at, state, created)
			VALUES ('renovator', 'item.state', 'x', ?, ?, ?, ?, 0)`, s[0], s[1], s[2], s[3])
		if err != nil {
			t.Fatal(err)
		}
	}

	if _, err = journal.Prune(t.Context(), db, now, journal.HistoryKeep, twoWeeks, bus.Unpassed); err != nil {
		t.Fatal(err)
	}

	events, err := journal.List(t.Context(), db, &journal.Query{})
	if err != nil {
		t.Fatal(err)
	}

	kept := make([]int64, 0, len(events))

	for i := range events {
		kept = append(kept, events[i].Seq)
	}

	return kept
}

func TestPruneKeepsEventsUnderAnOpenCursor(t *testing.T) {
	t.Parallel()

	far := time.Now().Add(time.Hour).Unix()

	for name, c := range map[string]struct {
		subs [][4]any
		want []int64
	}{
		"no subscription":           {nil, nil},
		"cursor in the middle":      {[][4]any{{2, 0, 0, "open"}}, []int64{2, 3, 4}},
		"cursor at the start":       {[][4]any{{0, 0, 0, "open"}}, []int64{1, 2, 3, 4}},
		"the lowest of two":         {[][4]any{{3, 0, 0, "open"}, {1, 0, 0, "open"}}, []int64{1, 2, 3, 4}},
		"a pending delay holds":     {[][4]any{{4, 0, 0, "open"}, {2, far, 0, "open"}}, []int64{2, 3, 4}},
		"an idle cursor at the end": {[][4]any{{4, 0, 0, "open"}}, []int64{4}},
	} {
		if got := pruned(t, c.subs); !slices.Equal(got, c.want) {
			t.Errorf("%s: kept %v, want %v", name, got, c.want)
		}
	}
}

func TestPruneIgnoresTimeOnlyAndClosedSubscriptions(t *testing.T) {
	t.Parallel()

	got := pruned(t, [][4]any{{0, 0, time.Now().Add(time.Hour).Unix(), "open"}, {0, 0, 0, "fired"}})
	if len(got) != 0 {
		t.Errorf("a time subscription or a closed one held %v", got)
	}
}

func TestRecordedFields(t *testing.T) {
	t.Parallel()

	db := recorded(t)

	last, err := journal.Last(t.Context(), db)
	if err != nil || last != 3 {
		t.Fatalf("Last = %d, %v", last, err)
	}

	events, err := journal.List(t.Context(), db, &journal.Query{Kinds: []string{"say"}})
	if err != nil || len(events) != 1 || string(events[0].Payload) != `{"text":"hi"}` || events[0].At == 0 {
		t.Fatalf("say = %+v, %v", events, err)
	}
}

func migrated(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return db
}

func TestListFiltersByAgent(t *testing.T) {
	t.Parallel()

	db := migrated(t)

	for _, e := range [][2]string{
		{"lead", ""}, {"lead", "area:lead:3"}, {"lead", "ask:lead:2"}, {"lead", "item:5:lead:1"}, {"coder", "item:5:coder:1"},
		{"steward", "area:steward:1"}, {"patrol", "item:5:lead:1"},
	} {
		if _, err := journal.Record(t.Context(), db, &journal.Event{Kind: "x", Actor: e[0], Session: e[1]}); err != nil {
			t.Fatal(err)
		}
	}

	events, err := journal.List(t.Context(), db, &journal.Query{Agent: "lead"})
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, 0, len(events))
	for k := range events {
		got = append(got, events[k].Actor+" "+events[k].Session)
	}

	if want := []string{"lead ", "lead area:lead:3", "lead ask:lead:2", "lead item:5:lead:1"}; !slices.Equal(got, want) {
		t.Errorf("agent lead: %q, want %q", got, want)
	}
}

func TestListPayloadFilter(t *testing.T) {
	t.Parallel()

	db := migrated(t)

	for _, p := range []map[string]string{
		{"feature": "docker", "to": "off"}, {"feature": "docker", "to": "ready"}, {"feature": "kind", "to": "off"},
	} {
		if _, err := journal.Record(t.Context(), db, &journal.Event{Kind: "feature.state", Actor: "patrol", Payload: journal.JSON(p)}); err != nil {
			t.Fatal(err)
		}
	}

	for name, tc := range map[string]struct {
		payload map[string]string
		want    int
	}{
		"one key":      {map[string]string{"feature": "docker"}, 2},
		"two keys":     {map[string]string{"feature": "docker", "to": "off"}, 1},
		"no match":     {map[string]string{"feature": "nope"}, 0},
		"bad key":      {map[string]string{"feature') OR 1=1 --": "docker"}, 0},
		"uppercase":    {map[string]string{"Feature": "docker"}, 0},
		"empty filter": {nil, 3},
	} {
		events, err := journal.List(t.Context(), db, &journal.Query{Payload: tc.payload})
		if err != nil || len(events) != tc.want {
			t.Errorf("%s: %d events, %v, want %d", name, len(events), err, tc.want)
		}
	}
}

// probeEvents is a journal of "probe.*" events, one on an issue, a part and a review item each and one on none.
func probeEvents(t *testing.T) *sql.DB {
	t.Helper()

	db := migrated(t)

	for _, it := range []struct{ kind, task, repo string }{{"issue", "", ""}, {"part", "K-1", "repo"}, {"review", "", "repo"}} {
		res, err := db.ExecContext(t.Context(),
			`INSERT INTO item (created, updated, kind, category, origin, task, repo, title) VALUES (1, 1, ?, '', 'test', ?, ?, 'T')`,
			it.kind, it.task, it.repo)
		if err != nil {
			t.Fatal(err)
		}

		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}

		if _, err := journal.Record(t.Context(), db, &journal.Event{Kind: "probe." + it.kind, Actor: "patrol", Item: id}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := journal.Record(t.Context(), db, &journal.Event{Kind: "probe.say", Actor: "patrol"}); err != nil {
		t.Fatal(err)
	}

	return db
}

func TestListItemKinds(t *testing.T) {
	t.Parallel()

	db := probeEvents(t)

	probes := func(q *journal.Query) []string {
		t.Helper()

		events, err := journal.List(t.Context(), db, q)
		if err != nil {
			t.Fatal(err)
		}

		var got []string

		for k := range events {
			if strings.HasPrefix(events[k].Kind, "probe.") {
				got = append(got, events[k].Kind)
			}
		}

		return got
	}

	for name, tc := range map[string]struct {
		q    journal.Query
		want []string
	}{
		"issue alone":    {journal.Query{ItemKinds: []string{"issue"}}, []string{"probe.issue"}},
		"two kinds":      {journal.Query{ItemKinds: []string{"issue", "review"}}, []string{"probe.issue", "probe.review"}},
		"with kinds":     {journal.Query{Kinds: []string{"probe.say"}, ItemKinds: []string{"part"}}, []string{"probe.part", "probe.say"}},
		"with prefix":    {journal.Query{KindPrefixes: []string{"probe.s"}, ItemKinds: []string{"review"}}, []string{"probe.review", "probe.say"}},
		"no item kinds":  {journal.Query{Kinds: []string{"probe.say"}}, []string{"probe.say"}},
		"unknown kind":   {journal.Query{ItemKinds: []string{"nope"}}, nil},
		"kinds, no item": {journal.Query{Kinds: []string{"probe.part"}, ItemKinds: []string{"nope"}}, []string{"probe.part"}},
	} {
		if got := probes(&tc.q); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// twoEvents is a database of two events, the first with a queued run message and a delivered note, the second with none.
func twoEvents(t *testing.T) *sql.DB {
	t.Helper()

	db := migrated(t)

	var first int64

	for i := range 2 {
		seq, err := journal.Record(t.Context(), db, &journal.Event{Kind: "job.failed", Actor: "patrol"})
		if err != nil {
			t.Fatal(err)
		}

		if i == 0 {
			first = seq
		}
	}

	for _, r := range []*bus.Row{
		{At: 1, Channel: bus.ChannelRun, Recipient: "lead", Sender: "patrol", Blocks: bus.TextBlocks("a"), Expects: bus.ExpectsAck,
			CauseEvent: first},
		{At: 2, Channel: bus.ChannelNote, Recipient: "user", Sender: "patrol", Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAck,
			CauseEvent: first, Transport: bus.TransportDelivered},
		{At: 3, Channel: bus.ChannelRun, Recipient: "steward", Sender: "patrol", Blocks: bus.TextBlocks("c"), Expects: bus.ExpectsAck},
	} {
		if _, err := bus.Insert(t.Context(), db, r); err != nil {
			t.Fatal(err)
		}
	}

	for _, q := range []string{`UPDATE delivery SET attempts = 2 WHERE recipient = 'lead'`, `DELETE FROM event WHERE kind GLOB 'say*'`} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func TestListAttachesDeliveries(t *testing.T) {
	t.Parallel()

	db := twoEvents(t)

	events, err := bus.Journal{DB: db}.List(t.Context(), &journal.Query{Deliveries: true})
	if err != nil {
		t.Fatal(err)
	}

	want := []journal.Delivery{
		{ID: 1, Recipient: "lead", Channel: "run", Transport: "queued", Attempts: 2},
		{ID: 2, Recipient: "user", Channel: "note", Transport: "delivered"},
	}
	if len(events) != 2 || !slices.Equal(events[0].Deliveries, want) || len(events[1].Deliveries) != 0 {
		t.Fatalf("deliveries %+v, want %+v on the first event and none on the second", events, want)
	}

	if b, merr := json.Marshal(events[1]); merr != nil || strings.Contains(string(b), "deliveries") {
		t.Errorf("event without deliveries marshals %s, %v", b, merr)
	}
}

func TestListLeavesDeliveriesOutWithoutTheFlag(t *testing.T) {
	t.Parallel()

	events, err := bus.Journal{DB: twoEvents(t)}.List(t.Context(), &journal.Query{})
	if err != nil || len(events) != 2 || events[0].Deliveries != nil {
		t.Errorf("events %+v, %v, want no deliveries", events, err)
	}
}

const sayRow = `INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (1, 'session', 'K-1:pay', 'K-1', 'rebase please')`

func TestSayTriggersTransportAndConversation(t *testing.T) {
	t.Parallel()

	transport := []struct{ query, want string }{
		{`UPDATE delivery SET transport = 'delivered'`, "say.delivered 7 delivered 0"},
		{`UPDATE delivery SET attempts = 1`, "say.delivered 7 delivered 1"},
		{`UPDATE delivery SET delivered_at = 9, transport = 'delivered'`, ""},
		{`UPDATE delivery SET transport = 'read'`, "say.read 7 read 1"},
		{`UPDATE delivery SET transport = 'failed'`, "say.failed 7 failed 1"},
	}
	conversation := []struct{ query, want string }{
		{`UPDATE delivery SET answered_at = 3`, ""},
		{`UPDATE delivery SET conversation = 'answered'`, "say.answered 7 answered 0"},
		{`UPDATE delivery SET conversation = 'answered'`, ""},
		{`UPDATE delivery SET conversation = 'closed'`, "say.closed 7 closed 0"},
	}

	for name, c := range map[string]struct {
		channel, kind string
		conversation  any
		steps         []struct{ query, want string }
	}{
		"run": {"run", "message", nil, transport}, "session": {"session", "message", nil, transport},
		"note": {"note", "message", nil, transport}, "action": {"note", "action", "open", conversation},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db := migrated(t)

			if _, err := db.ExecContext(t.Context(), `INSERT INTO delivery (id, at, channel, recipient, sender, body, kind, conversation)
				VALUES (7, 1, ?, 'r', 'user', 'b', ?, ?)`, c.channel, c.kind, c.conversation); err != nil {
				t.Fatal(err)
			}

			want := []string{"say 7 queued 0"}

			for _, s := range c.steps {
				if _, err := db.ExecContext(t.Context(), s.query); err != nil {
					t.Fatalf("%s: %v", s.query, err)
				}

				if s.want != "" {
					want = append(want, s.want)
				}
			}

			got, err := store.All(t.Context(), db, func(r store.Scanner) (string, error) {
				var s string

				err := r.Scan(&s)

				return s, err
			}, `SELECT kind || ' ' || json_extract(payload, '$.message') || ' ' ||
				CASE kind WHEN 'say' THEN json_extract(payload, '$.transport')
					ELSE coalesce(json_extract(payload, '$.transport'), json_extract(payload, '$.conversation')) END || ' ' ||
				json_extract(payload, '$.attempts') FROM event WHERE kind GLOB 'say*' ORDER BY seq`)
			if err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(got, want) {
				t.Errorf("events %q, want %q", got, want)
			}
		})
	}
}

func TestListAttachesSayDeliveryByMessage(t *testing.T) {
	t.Parallel()

	db := migrated(t)
	ctx := t.Context()

	for _, q := range []string{sayRow, `UPDATE delivery SET delivered_at = 5, transport = 'delivered' WHERE channel = 'session'`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	events, err := bus.Journal{DB: db}.List(ctx, &journal.Query{Deliveries: true})
	if err != nil {
		t.Fatal(err)
	}

	if len(events) != 2 || events[0].Kind != journal.Say || events[0].Actor != "planner" || events[1].Kind != journal.SayDelivered {
		t.Fatalf("events %+v", events)
	}

	want := []journal.Delivery{{ID: 1, Recipient: "K-1:pay", Channel: "session", Transport: "delivered"}}
	if !slices.Equal(events[0].Deliveries, want) || len(events[1].Deliveries) != 0 {
		t.Errorf("say %+v, delivered %+v, want %+v and none", events[0].Deliveries, events[1].Deliveries, want)
	}
}

func TestListKeepsOneRowInBothBranches(t *testing.T) {
	t.Parallel()

	db := migrated(t)
	ctx := t.Context()

	if _, err := db.ExecContext(ctx, sayRow); err != nil {
		t.Fatal(err)
	}

	other, err := journal.Record(ctx, db, &journal.Event{Kind: "job.failed", Actor: "patrol"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = db.ExecContext(ctx, `UPDATE delivery SET cause_event = ?`, other); err != nil {
		t.Fatal(err)
	}

	events, err := bus.Journal{DB: db}.List(ctx, &journal.Query{Deliveries: true})
	if err != nil || len(events) != 2 {
		t.Fatalf("events %+v, %v", events, err)
	}

	want := []journal.Delivery{{ID: 1, Recipient: "K-1:pay", Channel: "session", Transport: "queued"}}
	for _, e := range events {
		if !slices.Equal(e.Deliveries, want) {
			t.Errorf("%s: deliveries %+v, want %+v", e.Kind, e.Deliveries, want)
		}
	}
}

func TestListSkipsRenumberedSayMessage(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]string{
		"channel":   `channel = 'run'`,
		"sender":    `sender = 'other'`,
		"recipient": `recipient = 'K-2:pay'`,
		"body":      `body = 'something else'`,
	} {
		db := migrated(t)

		for _, q := range []string{sayRow, `UPDATE delivery SET ` + change} {
			if _, err := db.ExecContext(t.Context(), q); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}

		events, err := bus.Journal{DB: db}.List(t.Context(), &journal.Query{Deliveries: true})
		if err != nil || len(events) != 1 || len(events[0].Deliveries) != 0 {
			t.Errorf("%s: %+v, %v, want one say without deliveries", name, events, err)
		}
	}
}

func TestRecordRefusesASessionActor(t *testing.T) {
	t.Parallel()

	db := migrated(t)

	for _, actor := range []string{"item:154:coder:1720", "", "K-1", "nobody"} {
		if _, err := journal.Record(t.Context(), db, &journal.Event{Kind: "x", Actor: actor}); !errors.Is(err, journal.ErrActor) {
			t.Errorf("actor %q: %v, want ErrActor", actor, err)
		}
	}

	seq, err := journal.Record(t.Context(), db, &journal.Event{Kind: "x", Actor: "coder", Session: "item:154:coder:1720"})
	if err != nil {
		t.Fatal(err)
	}

	events, err := journal.List(t.Context(), db, &journal.Query{})
	if err != nil || len(events) != 1 || events[0].Seq != seq || events[0].Actor != "coder" || events[0].Session != "item:154:coder:1720" {
		t.Errorf("events %+v, %v, want the coder's row alone", events, err)
	}
}

func TestMemberOfSessionNames(t *testing.T) {
	t.Parallel()

	for name, want := range map[string][2]string{
		"item:154:coder:1720":    {"coder", "item:154:coder:1720"},
		"area:steward":           {"steward", ""},
		"area:steward:46":        {"steward", "area:steward:46"},
		"ask:sage:9":             {"sage", "ask:sage:9"},
		"chat-agent-designer":    {"designer", "chat-agent-designer"},
		"chat-review-12":         {"reviewer", "chat-review-12"},
		"chat-K-1":               {"chat", "chat-K-1"},
		"chat-1111-0930":         {"chat", "chat-1111-0930"},
		"rollout:core:prod:v1.2": {"rollout", "rollout:core:prod:v1.2"},
		"task:K-1":               {"planner", ""},
		"review:7":               {"review", ""},
		"duty:audit":             {"patrol", ""},
		"K-1":                    {"planner", "K-1"},
		"user":                   {"user", ""},
		"deputy":                 {"deputy", ""},
		"chat-agent-deputy":      {"", ""},
		"item:1:deputy:2":        {"", ""},
		"area:deputy":            {"", ""},
		"patrol":                 {"patrol", ""},
		"nobody":                 {"", ""},
		"item:1:nobody:2":        {"", ""},
		"chat-agent-nobody":      {"", ""},
		"":                       {"", ""},
	} {
		if got := journal.Member(name); got != want[0] {
			t.Errorf("Member(%q) = %q, want %q", name, got, want[0])
		}

		if actor, session := journal.By(name); actor != want[0] || session != want[1] {
			t.Errorf("By(%q) = %q, %q, want %q, %q", name, actor, session, want[0], want[1])
		}
	}
}

func TestFingerprintMasksDigits(t *testing.T) {
	t.Parallel()

	if journal.Fingerprint("FAIL x (0.86s)\n") != journal.Fingerprint("FAIL x (12.1s)") ||
		journal.Fingerprint("FAIL x") == journal.Fingerprint("FAIL y") {
		t.Error("fingerprint")
	}
}

func TestFingerprintSkipsDetailLines(t *testing.T) {
	t.Parallel()

	head := "disk class lanes is past its budget: 12G of 5G"
	one := head + "\n" + journal.DetailPrefix + "lanes/i1 400M\n" + journal.DetailPrefix + "lanes/i1/ui 300M"
	two := head + "\n" + journal.DetailPrefix + "lanes/i9 1G"

	if journal.Fingerprint(one) != journal.Fingerprint(two) || journal.Fingerprint(one) != journal.Fingerprint(head) {
		t.Error("detail lines changed the fingerprint")
	}

	if journal.Fingerprint(one) == journal.Fingerprint(one+"\ndisk class make is past its budget: 3G of 2G") {
		t.Error("a new head line kept the fingerprint")
	}
}

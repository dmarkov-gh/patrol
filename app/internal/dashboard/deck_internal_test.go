package dashboard

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/web"
)

var deckNow = time.Date(2026, 11, 20, 15, 0, 0, 0, time.UTC)

func deckDB(t *testing.T) *sql.DB {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return db
}

func deckExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// deckIssue adds an issue and its landing event at the time.
func deckIssue(t *testing.T, db *sql.DB, at time.Time) {
	t.Helper()

	res, err := db.ExecContext(t.Context(), `INSERT INTO item (created, updated, kind, category, origin, title, state)
		VALUES (1, 1, 'issue', 'bug', 'user', 'an issue', 'landed')`)
	if err != nil {
		t.Fatal(err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	deckExec(t, db, `INSERT INTO event (at, kind, actor, item, payload) VALUES (?, 'item.state', 'patrol', ?, '{"from":"working","to":"landed"}')`,
		at.Unix(), id)
}

func deckHas(decks map[string][]web.DeckLine, name, text string) bool {
	return slices.ContainsFunc(decks[name], func(l web.DeckLine) bool { return l.Text == text })
}

func deckHasPrefix(decks map[string][]web.DeckLine, name, prefix string) bool {
	return slices.ContainsFunc(decks[name], func(l web.DeckLine) bool { return strings.HasPrefix(l.Text, prefix) })
}

func TestDecksFacts(t *testing.T) {
	t.Parallel()

	db := deckDB(t)
	today := deckNow.Add(-time.Hour)
	yesterday := deckNow.Add(-30 * time.Hour)

	deckExec(t, db, `INSERT INTO area_run (area, kind, started) VALUES ('renovator', 'deep', ?), ('renovator', 'call', ?), ('renovator', 'call', ?)`,
		today.Unix(), today.Unix(), yesterday.Unix())
	deckExec(t, db, `INSERT INTO item (id, created, updated, kind, category, origin, title) VALUES (50, 1, 1, 'issue', 'bug', 'user', 't')`)
	deckExec(t, db, `INSERT INTO item_step (item, attempt, step, round, role, started) VALUES (50, 1, 'code', 1, 'coder', ?)`, today.Unix())
	deckExec(t, db, `INSERT INTO launch (session, kind, claude_id, transcript, started, tokens) VALUES
		('area:renovator:1', 'area', 'a', '/t/a', ?, 412000), ('area:renovator:2', 'area', 'b', '/t/b', ?, 900000),
		('item:50:coder:1', 'step', 'c', '/t/c', ?, 812)`, today.Unix(), yesterday.Unix(), today.Unix())

	deckIssue(t, db, today)
	deckIssue(t, db, yesterday)
	deckIssue(t, db, deckNow.AddDate(0, 0, -20))

	deckExec(t, db, `INSERT INTO event (at, kind, actor, text) VALUES (?, 'item.problem', 'patrol', 'land: rebase conflict')`,
		deckNow.Add(-3*24*time.Hour).Unix())

	if _, err := bus.Insert(t.Context(), db, &bus.Row{At: deckNow.Add(-50 * time.Hour).Unix(), Channel: bus.ChannelNote,
		Recipient: bus.SubscriberUser, Sender: "renovator", Blocks: bus.TextBlocks("run this"), Expects: bus.ExpectsAnswer,
		Transport: bus.TransportDelivered, Kind: bus.KindAction, Payload: `{}`}); err != nil {
		t.Fatal(err)
	}

	decks, err := Decks(t.Context(), db, deckNow, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ name, text string }{
		{"renovator", "2 runs today"},
		{"renovator", "412k tokens today"},
		{"renovator", "Oldest ask waits 2 days"},
		{"coder", "1 run today"},
		{"coder", "812 tokens today"},
		{"steward", "1 issue landed today"},
		{"steward", "2 issues landed this week"},
		{"steward", "3 days without a failed land"},
		{"user", "Oldest ask waits 2 days"},
		{"user", "2 issues landed this week"},
	} {
		if !deckHas(decks, c.name, c.text) {
			t.Errorf("deck of %s lacks %q: %v", c.name, c.text, decks[c.name])
		}
	}

	for _, c := range []struct{ name, text string }{{"foreman", "1 run today"}, {"user", "2 runs today"}} {
		if deckHas(decks, c.name, c.text) {
			t.Errorf("deck of %s holds %q", c.name, c.text)
		}
	}

	if len(decks["guard"]) != 0 {
		t.Errorf("a member with no fact has a deck: %v", decks["guard"])
	}

	if !slices.ContainsFunc(decks["user"], func(l web.DeckLine) bool { return l.Sub == "from renovator" }) {
		t.Errorf("the user's ask line names no sender: %v", decks["user"])
	}
}

func TestDecksStreakSinceFirstLand(t *testing.T) {
	t.Parallel()

	db := deckDB(t)

	deckIssue(t, db, deckNow.AddDate(0, 0, -9))

	decks, err := Decks(t.Context(), db, deckNow, nil)
	if err != nil {
		t.Fatal(err)
	}

	if !deckHas(decks, "steward", "9 days without a failed land") {
		t.Errorf("steward deck %v lacks the streak since the first land", decks["steward"])
	}

	if deckHasPrefix(decks, "steward", "1 issue landed today") {
		t.Errorf("steward deck %v counts a land of nine days ago as today", decks["steward"])
	}
}

func TestDecksBreakLine(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		minutes int
		want    bool
	}{{89, false}, {90, true}} {
		db := deckDB(t)
		today := deckNow.Add(-time.Hour).Unix()

		deckExec(t, db, `INSERT INTO launch (session, kind, claude_id, transcript, started, minutes) VALUES
			('chat-DEMO-1', 'chat', 'a', '/t/a', ?, ?), ('chat-agent-guard', 'chat', 'b', '/t/b', ?, 0),
			('area:guard:1', 'area', 'c', '/t/c', ?, 500)`, today, c.minutes-30, today, today)
		deckExec(t, db, `INSERT INTO launch (session, kind, claude_id, transcript, started, minutes) VALUES ('chat-DEMO-2', 'chat', 'd', '/t/d', ?, 30)`, today)

		decks, err := Decks(t.Context(), db, deckNow, nil)
		if err != nil {
			t.Fatal(err)
		}

		if got := slices.ContainsFunc(decks["user"], func(l web.DeckLine) bool { return l.Sub == "Time for a break" }); got != c.want {
			t.Errorf("%d chat minutes: break line %v, want %v: %v", c.minutes, got, c.want, decks["user"])
		}
	}
}

func TestDecksSumsLaunchesOfOneConversation(t *testing.T) {
	t.Parallel()

	db := deckDB(t)
	today := deckNow.Add(-time.Hour).Unix()

	deckExec(t, db, `INSERT INTO launch (session, kind, claude_id, transcript, started, tokens, minutes) VALUES
		('area:guard:1', 'area', 'a', '/t/a', ?1, 400000, 0), ('area:guard:2', 'area', 'a', '/t/a', ?1, 12000, 0),
		('chat-DEMO-1', 'chat', 'c', '/t/c', ?1, 0, 60), ('chat-DEMO-2', 'chat', 'c', '/t/c', ?1, 0, 30)`, today)

	decks, err := Decks(t.Context(), db, deckNow, nil)
	if err != nil {
		t.Fatal(err)
	}

	if !deckHas(decks, "guard", "412k tokens today") {
		t.Errorf("guard deck %v lacks the tokens of both launches", decks["guard"])
	}

	if !deckHas(decks, "user", "90 minutes in chat today") {
		t.Errorf("user deck %v lacks the chat minutes of both launches", decks["user"])
	}
}

func TestDecksBreakIgnoresYesterday(t *testing.T) {
	t.Parallel()

	db := deckDB(t)

	deckExec(t, db, `INSERT INTO launch (session, kind, claude_id, transcript, started, minutes) VALUES ('chat-DEMO-1', 'chat', 'a', '/t/a', ?, 200)`,
		deckNow.Add(-30*time.Hour).Unix())

	decks, err := Decks(t.Context(), db, deckNow, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(decks["user"]) != 0 {
		t.Errorf("user deck %v holds yesterday's chat", decks["user"])
	}
}

func TestDecksTip(t *testing.T) {
	t.Parallel()

	db := deckDB(t)
	tips := []string{"scripts/patrol a — one", "scripts/patrol b — two", "scripts/patrol c — three"}

	first, err := Decks(t.Context(), db, deckNow, tips)
	if err != nil {
		t.Fatal(err)
	}

	later, err := Decks(t.Context(), db, deckNow.Add(5*time.Hour), tips)
	if err != nil {
		t.Fatal(err)
	}

	next, err := Decks(t.Context(), db, deckNow.AddDate(0, 0, 1), tips)
	if err != nil {
		t.Fatal(err)
	}

	tip := first["coder"]
	if len(tip) != 1 || tip[0].Sub != "tip" || !slices.Contains(tips, tip[0].Text) {
		t.Fatalf("coder deck %v, want one tip of %v", tip, tips)
	}

	if later["coder"][0] != tip[0] {
		t.Errorf("tip changed within a day: %v, then %v", tip[0], later["coder"][0])
	}

	if next["coder"][0] == tip[0] {
		t.Errorf("tip stayed the next day: %v", tip[0])
	}
}

func TestDecksEmpty(t *testing.T) {
	t.Parallel()

	none, err := Decks(t.Context(), deckDB(t), deckNow, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(none) != 0 {
		t.Errorf("an empty store and no tips give decks %v, want none", none)
	}
}

func TestDeckCacheReuse(t *testing.T) {
	t.Parallel()

	db := deckDB(t)

	var cache DeckCache

	first, err := cache.Get(t.Context(), db, deckNow, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(first) != 0 {
		t.Fatalf("empty store gave decks %v", first)
	}

	deckExec(t, db, `INSERT INTO area_run (area, kind, started) VALUES ('renovator', 'deep', ?)`, deckNow.Add(-time.Minute).Unix())

	again, err := cache.Get(t.Context(), db, deckNow.Add(deckTTL-time.Second), nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(again) != 0 {
		t.Errorf("a Get within %v gave %v, want the stored decks", deckTTL, again)
	}

	fresh, err := cache.Get(t.Context(), db, deckNow.Add(deckTTL), nil)
	if err != nil {
		t.Fatal(err)
	}

	if !deckHas(fresh, "renovator", "1 run today") {
		t.Errorf("a Get past %v gave %v, want it recomputed", deckTTL, fresh)
	}
}

func TestDeckCacheErrorNotStored(t *testing.T) {
	t.Parallel()

	db := deckDB(t)

	var cache DeckCache

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := cache.Get(t.Context(), db, deckNow, nil); err == nil {
		t.Fatal("a closed store gave no error")
	}

	good := deckDB(t)

	deckExec(t, good, `INSERT INTO area_run (area, kind, started) VALUES ('renovator', 'deep', ?)`, deckNow.Add(-time.Minute).Unix())

	decks, err := cache.Get(t.Context(), good, deckNow, nil)
	if err != nil {
		t.Fatal(err)
	}

	if !deckHas(decks, "renovator", "1 run today") {
		t.Errorf("decks %v after an error, want a fresh build", decks)
	}
}

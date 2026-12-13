package journal_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

// trigger drives one journal trigger with name as the session or sender it maps and returns the kind it journals.
type trigger struct {
	name      string
	emptyUser bool // the trigger maps an empty name to the user
	fire      func(ctx context.Context, db *sql.DB, name string) (string, error)
}

func triggers() []trigger {
	session := func(update, kind string) func(context.Context, *sql.DB, string) (string, error) {
		return func(ctx context.Context, db *sql.DB, name string) (string, error) {
			if _, err := db.ExecContext(ctx,
				`INSERT OR IGNORE INTO session (name, kind, state, started_at) VALUES (?, 'step', 'running', 1)`, name); err != nil {
				return "", err
			}

			_, err := db.ExecContext(ctx, update, name)

			return kind, err
		}
	}

	return []trigger{
		{"call", true, func(ctx context.Context, db *sql.DB, name string) (string, error) {
			_, err := db.ExecContext(ctx,
				`INSERT INTO call (at, session, command, verdict, reason) VALUES (1, ?, 'ls', 'deny', '')`, name)

			return "call.denied", err
		}},
		{"busy", false, session(`UPDATE session SET busy_at = busy_at + 1 WHERE name = ?`, "session.busy")},
		{"idle", false, session(`UPDATE session SET idle_at = idle_at + 1 WHERE name = ?`, "session.idle")},
		{"say", true, func(ctx context.Context, db *sql.DB, name string) (string, error) {
			_, err := db.ExecContext(ctx,
				`INSERT INTO delivery (at, channel, recipient, sender, body) VALUES (1, 'session', 'to', ?, 'hi')`, name)

			return "say", err
		}},
		{"instruction", true, func(ctx context.Context, db *sql.DB, name string) (string, error) {
			_, err := db.ExecContext(ctx,
				`INSERT INTO instruction (text, source, created_at, updated_at) VALUES ('t', ?, 1, 1)`, name)

			return "instruction.added", err
		}},
		{"cleared new", true, func(ctx context.Context, db *sql.DB, name string) (string, error) {
			_, err := db.ExecContext(ctx, `INSERT INTO area_cleared (area, run, at, by) VALUES (?, 1, 1, ?)`, "new:"+name, name)

			return "area.cleared", err
		}},
		{"cleared again", true, func(ctx context.Context, db *sql.DB, name string) (string, error) {
			area := "again:" + name
			if _, err := db.ExecContext(ctx, `INSERT INTO area_cleared (area, run, at, by) VALUES (?, 1, 1, 'user')`, area); err != nil {
				return "", err
			}

			_, err := db.ExecContext(ctx, `UPDATE area_cleared SET by = ?, run = 2 WHERE area = ?`, name, area)

			return "area.cleared", err
		}},
	}
}

// actorOf is the actor trigger tr journals for name.
func actorOf(t *testing.T, db *sql.DB, tr trigger, name string) string {
	t.Helper()

	kind, err := tr.fire(t.Context(), db, name)
	if err != nil {
		t.Fatalf("%s %q: %v", tr.name, name, err)
	}

	var actor string
	if err = db.QueryRowContext(t.Context(), `SELECT actor FROM event WHERE kind = ? ORDER BY seq DESC LIMIT 1`, kind).Scan(&actor); err != nil {
		t.Fatalf("%s %q: %v", tr.name, name, err)
	}

	return actor
}

func openTriggerDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return db
}

func TestTriggersMapActorAsMember(t *testing.T) {
	t.Parallel()

	db := openTriggerDB(t)
	names := []string{
		"", "ART-12", "task:ART-12", "A-1-2", "a-1", "coder", "user", "junk name",
		"item:1:coder:2", "item:1:nosuch:2", "item:x:coder:2", "item:1:coder", "item:1:coder:2:3",
		"area:steward:3", "area:steward", "area:nosuch:3", "area:steward:3:4",
		"ask:sage:1", "ask:nosuch:1", "ask:sage",
		"chat-agent-designer", "chat-agent-nosuch", "chat-agent-", "chat-review-4", "chat-ART-12",
		"review:5", "duty:x", "rollout:s:e:r",
	}

	for _, tr := range triggers() {
		for _, name := range names {
			if name == "" && !tr.emptyUser {
				continue
			}

			want := journal.Member(name)
			if want == "" {
				want = "patrol"
			}

			if name == "" {
				want = "user"
			}

			if got := actorOf(t, db, tr, name); got != want {
				t.Errorf("%s: actor of %q = %q, want %q", tr.name, name, got, want)
			}
		}
	}
}

func TestTriggerMembersMatchRegistry(t *testing.T) {
	t.Parallel()

	db := openTriggerDB(t)

	for _, tr := range triggers() {
		for _, a := range agents.All() {
			if got := actorOf(t, db, tr, "item:1:"+a.Name+":2"); got != a.Name {
				t.Errorf("%s: actor of the %s step = %q, want %q: add the member to a migration's list", tr.name, a.Name, got, a.Name)
			}
		}
	}
}

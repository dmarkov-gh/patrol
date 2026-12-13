package bus_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/testkit"
)

func metaOf(t *testing.T, db *sql.DB, id int64) (m bus.Meta, body string) {
	t.Helper()

	var raw string
	if err := db.QueryRowContext(t.Context(), `SELECT blocks, body FROM delivery WHERE id = ?`, id).Scan(&raw, &body); err != nil {
		t.Fatal(err)
	}

	var b bus.Blocks
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatal(err)
	}

	if b.Meta == nil {
		t.Fatalf("row %d has no meta: %s", id, raw)
	}

	return *b.Meta, body
}

func send(ctx context.Context, t *testing.T, db *sql.DB, sender string, at int64) int64 {
	t.Helper()

	id, err := bus.Insert(ctx, db, &bus.Row{At: at, Channel: bus.ChannelRun, Recipient: "r", Sender: sender,
		Blocks: bus.TextBlocks("hi"), Expects: bus.ExpectsFrom(sender, "r")})
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestInsertMetaFromRun(t *testing.T) {
	t.Parallel()

	db := open(t)

	_, err := db.ExecContext(t.Context(), `INSERT INTO launch (session, kind, claude_id, transcript, model, started, tokens, minutes)
		VALUES ('area:renovator:3', 'area', 'c1', 't', 'old', 1, 5, 1), ('area:renovator:3', 'area', 'c2', 't', 'opus', 2, 1200, 4)`)
	if err != nil {
		t.Fatal(err)
	}

	m, body := metaOf(t, db, send(t.Context(), t, db, "area:renovator:3", 9))
	if want := (bus.Meta{At: 9, Model: "opus", Tokens: 1200, Minutes: 4}); m.At != want.At || m.Model != want.Model ||
		m.Tokens != want.Tokens || m.Minutes != want.Minutes || m.Branch != "" || len(m.Files) != 0 {
		t.Errorf("meta %+v, want %+v", m, want)
	}

	if body != "hi" {
		t.Errorf("body %q, want hi", body)
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t",
		"-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// stepSessions is a db with the step session item:5:coder:7 in a linked worktree of branch b with a.txt changed, and
// item:5:coder:8 in its main checkout.
func stepSessions(t *testing.T) *sql.DB {
	t.Helper()

	db, root := open(t), t.TempDir()
	main, wt := filepath.Join(root, "main"), filepath.Join(root, "wt")

	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}

	gitIn(t, main, "init", "-b", "main")

	if err := os.WriteFile(filepath.Join(main, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}

	gitIn(t, main, "add", "a.txt")
	gitIn(t, main, "commit", "-m", "init")
	gitIn(t, main, "worktree", "add", "-b", "b", wt)

	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, cwd := range map[string]string{"item:5:coder:7": wt, "item:5:coder:8": main} {
		_, err := db.ExecContext(t.Context(), `INSERT INTO session (name, kind, cwd, state, started_at) VALUES (?, 'step', ?, 'running', 1)`,
			name, cwd)
		if err != nil {
			t.Fatal(err)
		}
	}

	return db
}

func TestInsertMetaFromStep(t *testing.T) {
	t.Parallel()

	db := stepSessions(t)
	ctx := bus.WithStatusTimeout(t.Context(), testkit.Bound(time.Minute))

	m, _ := metaOf(t, db, send(ctx, t, db, "item:5:coder:7", 3))
	if m.Branch != "b" || !slices.Equal(m.Files, []string{"a.txt"}) {
		t.Errorf("worktree meta branch %q files %v, want b [a.txt]", m.Branch, m.Files)
	}

	m, _ = metaOf(t, db, send(ctx, t, db, "item:5:coder:8", 3))
	if m.Branch != "" || len(m.Files) != 0 {
		t.Errorf("main checkout meta branch %q files %v, want none", m.Branch, m.Files)
	}
}

func TestInsertMetaGitOverCap(t *testing.T) {
	t.Parallel()

	db := stepSessions(t)
	ctx := bus.WithStatusTimeout(t.Context(), time.Nanosecond)

	m, body := metaOf(t, db, send(ctx, t, db, "item:5:coder:7", 3))
	if body != "hi" || m.Branch != "" || len(m.Files) != 0 {
		t.Errorf("body %q, meta branch %q files %v, want hi and none", body, m.Branch, m.Files)
	}
}

func TestInsertRefusesAgentMeta(t *testing.T) {
	t.Parallel()

	db := open(t)
	own := &bus.Meta{At: 5, Model: "mine"}

	_, err := bus.Insert(t.Context(), db, &bus.Row{At: 1, Channel: bus.ChannelRun, Recipient: "r", Sender: "renovator",
		Blocks: bus.Blocks{Text: &bus.Text{Markdown: "x"}, Meta: own}, Expects: bus.ExpectsAnswer})
	if !errors.Is(err, bus.ErrBlock) {
		t.Errorf("agent meta: %v, want %v", err, bus.ErrBlock)
	}

	if n := line(t, db, `SELECT count(*) FROM delivery WHERE id > ?`, 0); n != "0" {
		t.Errorf("rows after a refusal: %s", n)
	}

	id, err := bus.Insert(t.Context(), db, &bus.Row{At: 1, Channel: bus.ChannelRun, Recipient: "r", Sender: bus.SubscriberPatrol,
		Blocks: bus.Blocks{Text: &bus.Text{Markdown: "x"}, Meta: own}, Expects: bus.ExpectsAck})
	if err != nil {
		t.Fatal(err)
	}

	if m, _ := metaOf(t, db, id); m.At != 5 || m.Model != "mine" {
		t.Errorf("patrol meta %+v, want it kept", m)
	}
}

func TestInsertMetaWithoutSession(t *testing.T) {
	t.Parallel()

	db := open(t)

	m, body := metaOf(t, db, send(t.Context(), t, db, "user", 6))
	if m.At != 6 || m.Model != "" || m.Tokens != 0 || m.Minutes != 0 || m.Branch != "" || len(m.Files) != 0 {
		t.Errorf("meta %+v, want the time only", m)
	}

	if body != "hi" {
		t.Errorf("body %q, want hi", body)
	}
}

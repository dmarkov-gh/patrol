package prompts

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/sdk"
	"patrol/sdk/area"
	"patrol/sdk/sdktest"
)

var errAsk = errors.New("ask failed")

type fakeHost struct {
	sdk.CoreHost

	db   *sql.DB
	fail bool
	asks []area.Ask
}

func (h *fakeHost) Store(string) *sdk.Store { return sdktest.OwnStore(Name, h.db) }

func (h *fakeHost) AskUser(_ context.Context, _ string, a *area.Ask) error {
	if h.fail {
		return errAsk
	}

	h.asks = append(h.asks, *a)

	return nil
}

func TestAuditAsksOncePerModel(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	h := &fakeHost{db: db}
	p := New(h, dir)

	launch := func(session, alias, model string) {
		t.Helper()

		_, err := db.ExecContext(t.Context(), `INSERT INTO launch
			(session, kind, task_key, claude_id, profile, transcript, model, effort, started, expected)
			VALUES (?, 'area', '', ?, '', '', ?, '', 0, json_object('model', ?))`, session, session, model, alias)
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(want int) {
		t.Helper()

		if err := p.audit(t.Context()); err != nil {
			t.Fatal(err)
		}

		if len(h.asks) != want {
			t.Fatalf("%d asks, want %d: %v", len(h.asks), want, h.asks)
		}
	}

	launch("seeded-opus", "opus", "claude-opus-5-6")
	launch("seeded-sonnet", "sonnet", "claude-sonnet-5-6")
	launch("other", "sonnet", "claude-haiku-9")
	run(0)

	launch("new-opus", "opus", "claude-opus-9")

	h.fail = true

	if err := p.audit(t.Context()); !errors.Is(err, errAsk) {
		t.Fatalf("audit: %v, want the failed ask", err)
	}

	h.fail = false

	run(1)
	run(1)

	launch("new-sonnet", "sonnet", "claude-sonnet-9")
	run(2)

	first, second := h.asks[0], h.asks[1]
	if !strings.Contains(first.Text, "claude-opus-9") || first.Dir != dir || first.Command == second.Command {
		t.Errorf("asks %+v and %+v, want the model, the root and a command per model", first, second)
	}
}

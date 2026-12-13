package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"patrol/internal/journal"
)

// writerJournal is the writer's journal: any read of it fails the test.
type writerJournal struct{ t *testing.T }

func (w writerJournal) After(context.Context, int64, int) ([]journal.Event, error) {
	w.t.Error("After read the writer's journal")

	return nil, nil
}

func (w writerJournal) Last(context.Context) (int64, error) {
	w.t.Error("Last read the writer's journal")

	return 0, nil
}

func (w writerJournal) List(context.Context, *journal.Query) ([]journal.Event, error) {
	w.t.Error("List read the writer's journal")

	return nil, nil
}

func (writerJournal) Record(context.Context, *journal.Event) (int64, error) { return 1, nil }

// The hub's head poll, its kinds, the stream's events and `/journal` read the read pool's journal, never the writer's.
func TestWebReadsSkipWriterJournal(t *testing.T) {
	t.Parallel()

	s, ctx := seeded(t), t.Context()
	read := &headJournal{events: []journal.Event{{Seq: 1, Kind: "say", Payload: json.RawMessage(`{}`)}}}
	read.head.Store(1)

	s.OnJournal(writerJournal{t})
	s.OnReadJournal(read)

	h := newHub(s)

	if got := h.head(ctx); got != 1 {
		t.Errorf("head %d, want 1", got)
	}

	if kinds, ok := h.kindsSince(ctx, 0, 1); !ok || len(kinds) != 1 || kinds[0] != "say" {
		t.Errorf("kinds %v, %v; want [say]", kinds, ok)
	}

	rec := httptest.NewRecorder()

	if seq, ok := s.sendEvents(ctx, rec, rec, 0, 1); !ok || seq != 1 {
		t.Errorf("sendEvents seq %d, ok %v; want 1, true", seq, ok)
	}

	if rec.Body.Len() == 0 {
		t.Error("sendEvents sent no frame")
	}

	w := httptest.NewRecorder()
	s.journalJSON(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/patrol/api/journal", nil))

	if w.Code != http.StatusOK {
		t.Errorf("/journal status %d: %s", w.Code, w.Body.String())
	}
}

package patrol

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"patrol/internal/areaboard"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/journal"
	"patrol/internal/tracker"
)

// putFineError journals an error under key and has a finished mechanic run answer it with no issue and no ask.
func putFineError(t *testing.T, p *Patrol, key string, n int, overdue bool) {
	t.Helper()

	ctx, now := t.Context(), time.Now().Unix()

	payload := map[string]any{"key": key, "fingerprint": fmt.Sprintf("%s-%d", key, n), "rule": ""}
	if overdue {
		payload["overdue"] = true
	}

	seq, err := journal.Record(ctx, p.db, &journal.Event{Kind: dashboard.EventError, Actor: "patrol", Text: key + " failed", At: now,
		Payload: journal.JSON(payload)})
	if err != nil {
		t.Fatal(err)
	}

	res, err := p.db.ExecContext(ctx, `INSERT INTO area_run (area, kind, started, ended, result, output, outcome)
		VALUES ('mechanic', 'message', ?, ?, 'clean', '{"report":"transient"}', '{}')`, now-60, now-5)
	if err != nil {
		t.Fatal(err)
	}

	run, _ := res.LastInsertId()

	_, err = bus.Insert(ctx, p.db, &bus.Row{CauseEvent: seq, At: now, Channel: "run", Recipient: "mechanic", Sender: "patrol",
		Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAck, Transport: bus.TransportRead, TakenByRun: run})
	if err != nil {
		t.Fatal(err)
	}
}

func TestFileErrorRepeats(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.ErrorRepeat = 2

	putFineError(t, p, "job:x", 1, false)
	putFineError(t, p, "job:x", 2, false)
	putFineError(t, p, "job:y", 1, false)
	putFineError(t, p, "job:stuck", 1, true)
	putFineError(t, p, "job:stuck", 2, true)

	for range 2 {
		if err := p.areaBoard().FileErrorRepeats(ctx); err != nil {
			t.Fatal(err)
		}
	}

	refs, err := p.tracker.PlanRefs(ctx, tracker.OriginArea+agentMechanic, areaboard.RefRepeat)
	if err != nil {
		t.Fatal(err)
	}

	if len(refs) != 1 || !slices.Contains(slices.Collect(maps.Keys(refs)), areaboard.RefRepeat+"job:x") {
		t.Errorf("filed %v, want one issue for job:x", refs)
	}

	items, err := p.tracker.List(ctx, tracker.Filter{})
	if err != nil || len(items) != 1 || items[0].Title != "Ignore or fix the repeating error job:x" {
		t.Errorf("items %+v %v, want the one repeat issue", items, err)
	}
}

package issueflow

import (
	"encoding/json"
	"strings"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/tracker"
)

func TestApplyTriageSetsTitle(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "raw text"})
	noErr(t, err)

	st := &tracker.Step{Item: id, Step: tracker.StepTriage}
	title := func() string {
		i, gerr := r.t.Get(ctx, id)
		noErr(t, gerr)

		return i.Title
	}

	noErr(t, r.applyTriage(ctx, st, &tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Report: "ok"}}))

	if got := title(); got != "raw text" {
		t.Errorf("no title: %q", got)
	}

	bad := &tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Title: "one\ntwo"}}
	if err = r.applyTriage(ctx, st, bad); err == nil || title() != "raw text" {
		t.Errorf("multi-line: %v, %q", err, title())
	}

	noErr(t, r.applyTriage(ctx, st, &tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Title: "Исправить ошибку"}}))

	if got := title(); got != "Исправить ошибку" {
		t.Errorf("title %q", got)
	}
}

func TestTriageSchemaTitle(t *testing.T) {
	t.Parallel()

	s, err := json.Marshal(engine.TriagedSchema(nil, testTargets))
	noErr(t, err)

	if !strings.Contains(string(s), `"title"`) {
		t.Errorf("triage schema: %s", s)
	}
}

package tracker

import (
	"errors"
	"testing"

	"patrol/internal/journal"
)

func setRunJournaled(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	if err := s.SetRun(ctx, id, AuthorUser, Run("pause")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an unknown run: %v, want invalid", err)
	}

	for _, run := range []Run{RunStart, RunStop} {
		noErr(t, s.SetRun(ctx, id, AuthorUser, run))

		if i, err := s.Get(ctx, id); err != nil || i.Run != run {
			t.Fatalf("run %q (%v), want %q", i.Run, err, run)
		}
	}

	es, err := journal.List(ctx, s.db, &journal.Query{Item: id, Kinds: []string{EventControl}})
	if err != nil || len(es) != 2 || es[0].Actor != AuthorUser {
		t.Errorf("journal %+v (%v), want the user's two runs", es, err)
	}
}

func TestSetRunClearedOnSettle(t *testing.T) {
	t.Parallel()

	t.Run("journaled with the author", setRunJournaled)

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	noErr(t, s.SetRun(ctx, id, AuthorUser, RunStart))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))

	if i, err := s.Get(ctx, id); err != nil || i.Run != RunAuto {
		t.Errorf("run %q (%v) of a settled item, want auto", i.Run, err)
	}

	if err := s.SetRun(ctx, id, AuthorUser, RunStop); !errors.Is(err, ErrState) {
		t.Errorf("a run of a settled item: %v, want refused", err)
	}
}

package tracker

import (
	"errors"
	"testing"
)

func TestSetTitleJournalsOldAndNew(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "raw text")

	noErr(t, s.SetTitle(ctx, id, RoleSteward, "  Исправить ошибку  "))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.Title != "Исправить ошибку" {
		t.Errorf("title %q", i.Title)
	}

	if n := eventCount(t, s, `kind = ? AND item = ? AND payload LIKE '%raw text%'`, EventTitle, id); n != 1 {
		t.Errorf("title events: %d", n)
	}
}

func TestSetTitleRefusals(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "keep")

	for _, title := range []string{"", "  ", "one\ntwo"} {
		if err := s.SetTitle(ctx, id, RoleSteward, title); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", title, err)
		}
	}

	if err := s.SetTitle(ctx, id, "nobody", "x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("author: %v", err)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))

	if err := s.SetTitle(ctx, id, RoleSteward, "x"); !errors.Is(err, ErrState) {
		t.Errorf("settled: %v", err)
	}

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.Title != "keep" {
		t.Errorf("title %q", i.Title)
	}
}

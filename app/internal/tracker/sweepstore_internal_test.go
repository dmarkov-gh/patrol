package tracker

import "testing"

func TestStoredSweepGoesWithItsIssue(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	id, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "a"})
	noErr(t, err)

	kept := StoredSweep{Tree: "t", Base: "b", ScriptKey: "k", Report: "r", File: "/f", Empty: true}
	read := func() (StoredSweep, bool) {
		sw, ok, rerr := s.StoredSweep(ctx, id)
		noErr(t, rerr)

		return sw, ok
	}

	noErr(t, s.SaveSweep(ctx, id, &kept))

	if sw, ok := read(); !ok || sw != kept {
		t.Fatalf("stored %v %+v, want %+v", ok, sw, kept)
	}

	_, err = s.db.ExecContext(ctx, `UPDATE item SET state = 'done', closed = 1 WHERE id = ?`, id)
	noErr(t, err)

	if sw, ok := read(); ok {
		t.Errorf("the closed issue keeps %+v", sw)
	}

	noErr(t, s.SaveSweep(ctx, id, &kept))

	if sw, ok := read(); ok {
		t.Errorf("a save after the close left %+v", sw)
	}
}

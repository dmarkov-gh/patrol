package tracker

import (
	"errors"
	"testing"
	"time"
)

func TestExpectFollowsItem(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	at := int64(10*daySeconds + 5)
	s.now = func() time.Time { return time.Unix(at, 0) }

	expect := &Expect{Figure: "own-time-ui", Label: "own time", From: "20.0m", To: "15.0m", Days: 7}

	of := func(id int64) *Expected {
		t.Helper()

		v, err := s.Issue(ctx, id)
		noErr(t, err)

		return v.Expect
	}
	move := func(id int64, to State) {
		t.Helper()
		noErr(t, s.SetState(ctx, id, RolePatrol, to, Waiting{}))
	}

	id, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: "area:keeper", Title: "first", Expect: expect})
	noErr(t, err)

	corrected := *expect
	corrected.To = "14.0m"
	noErr(t, s.SetExpect(ctx, id, &corrected))
	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))
	move(id, StateWorking)

	if got := of(id); got == nil || got.Expect != corrected || got.Filer != "area:keeper" || got.Title != "first" || got.Due != 0 {
		t.Fatalf("before the land %+v", got)
	}

	move(id, StateLanded)

	const due = 18 * daySeconds
	if got := of(id); got.Landed != at || got.Due != due {
		t.Fatalf("landed %+v, want it due at the end of the 7th day after", got)
	}

	if err = s.SetExpect(ctx, id, expect); !errors.Is(err, ErrState) {
		t.Errorf("a correction after the land: %v", err)
	}

	at += 3 * daySeconds

	move(id, StateDone)

	if got := of(id); got.Due != due {
		t.Errorf("done moved the due to %d", got.Due)
	}

	move(id, StateGroomed)

	if got := of(id); got.Landed != 0 || got.Due != 0 {
		t.Errorf("reopened %+v, want no due", got)
	}

	into := file(t, s, "second")
	noErr(t, s.Merge(ctx, id, into, RolePatrol))

	if got := of(into); got == nil || got.Expect != corrected || got.Filer != "area:keeper" || got.Title != "second" || of(id) != nil {
		t.Fatalf("merged %+v, want it on the second issue only", got)
	}

	third, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "third", Expect: expect})
	noErr(t, err)
	noErr(t, s.Merge(ctx, third, into, RolePatrol))

	if got := of(into); got.Expect != corrected {
		t.Errorf("a second merge replaced it with %+v", got)
	}

	move(into, StateWontfix)

	if got := of(into); got != nil {
		t.Errorf("a wontfix issue keeps %+v", got)
	}
}

package tracker

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestFileDuplicatePlanRef(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	first, err := s.File(ctx, &NewItem{Origin: OriginSteward, PlanRef: "dup x", Title: "first", Category: CategoryKnowledge})
	noErr(t, err)

	_, err = s.File(ctx, &NewItem{Origin: OriginSteward, PlanRef: " dup x ", Title: "second", Category: CategoryKnowledge})
	if err == nil {
		t.Fatal("duplicate plan ref filed")
	}

	want := fmt.Sprintf("plan ref %q already filed as #%d (%s)", "dup x", first, StateNew)
	if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "UNIQUE") {
		t.Errorf("error %q, want %q", err, want)
	}

	_, err = s.File(ctx, &NewItem{Origin: OriginUser, PlanRef: "dup x", Title: "user", Category: CategoryKnowledge})
	noErr(t, err)
}

func TestPlanItems(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	ids := make([]int64, 0, 4)

	for _, n := range []NewItem{
		{Origin: OriginRenovator, PlanRef: "p 1", Title: "one"},
		{Origin: OriginRenovator, Title: "loose"},
		{Origin: OriginSteward, PlanRef: "p 9", Title: "other"},
		{Origin: OriginRenovator, PlanRef: "p 2", Title: "two"},
	} {
		n.Category = CategoryFriction
		id, err := s.File(ctx, &n)
		noErr(t, err)

		ids = append(ids, id)
	}

	_, err := s.db.ExecContext(ctx, `UPDATE item SET state = 'done', sha = 'abc' WHERE id = ?`, ids[0])
	noErr(t, err)

	got, err := s.PlanItems(ctx, OriginRenovator)
	noErr(t, err)

	want := []PlanItem{{Ref: "p 1", ID: ids[0], State: StateDone, SHA: "abc"}, {Ref: "p 2", ID: ids[3], State: StateNew}}
	if !slices.Equal(got, want) {
		t.Errorf("items %+v, want %+v", got, want)
	}
}

func TestPlanRefs(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	for _, n := range []NewItem{
		{Origin: OriginSteward, PlanRef: "repos:new a/b", Title: "new"},
		{Origin: OriginSteward, PlanRef: "repos:gone c/d", Title: "gone"},
		{Origin: OriginSteward, PlanRef: "other x", Title: "other"},
		{Origin: OriginUser, PlanRef: "repos:new u/v", Title: "user"},
	} {
		n.Category = CategoryKnowledge
		_, err := s.File(ctx, &n)
		noErr(t, err)
	}

	list, err := s.List(ctx, Filter{})
	noErr(t, err)
	noErr(t, s.SetState(ctx, list[0].ID, RolePatrol, StateWontfix, Waiting{}))

	got, err := s.PlanRefs(ctx, OriginSteward, "repos:new ")
	noErr(t, err)

	if len(got) != 1 || got["repos:new a/b"] != StateWontfix {
		t.Errorf("refs %v, want the settled repos:new a/b only", got)
	}

	got, err = s.PlanRefs(ctx, OriginSteward, "repos:")
	noErr(t, err)

	if len(got) != 2 || got["repos:gone c/d"] != StateNew {
		t.Errorf("refs %v, want both repos: refs of the origin", got)
	}
}

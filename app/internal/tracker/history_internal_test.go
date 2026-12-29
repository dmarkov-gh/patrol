package tracker

import (
	"slices"
	"testing"
	"time"

	"patrol/internal/contract"
)

func wantChanges(t *testing.T, got, want []GroomChange) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Fatalf("changes %+v, want %+v", got, want)
	}
}

func TestGroomChangesCause(t *testing.T) {
	t.Parallel()

	prev, next := groom(SizeS, "a.go"), groom(SizeS, "a.go")
	next.Cause = "another cause"

	wantChanges(t, GroomChanges(prev, next), []GroomChange{{Field: ChangeCause, Op: OpChanged, From: "c", To: "another cause"}})
}

func TestGroomChangesFix(t *testing.T) {
	t.Parallel()

	prev := groom(SizeS, "a.go", "b.go", "c.go")
	next := groom(SizeS, "./a.go", "b.go", "d.go")
	next.Fix[1].Change = "rewrite"

	wantChanges(t, GroomChanges(prev, next), []GroomChange{
		{Field: ChangeFix, Op: OpChanged, Key: "b.go", From: "edit", To: "rewrite"},
		{Field: ChangeFix, Op: OpAdded, Key: "d.go", To: "edit"},
		{Field: ChangeFix, Op: OpRemoved, Key: "c.go", From: "edit"},
	})
}

func TestGroomChangesDoneWhen(t *testing.T) {
	t.Parallel()

	prev, next := groom(SizeS, "a.go"), groom(SizeS, "a.go")
	prev.DoneWhen = []DoneLine{{Text: "one"}, {Text: "two"}}
	next.DoneWhen = []DoneLine{{Text: "three"}, {Text: "one"}}

	wantChanges(t, GroomChanges(prev, next), []GroomChange{
		{Field: ChangeDoneWhen, Op: OpAdded, To: "three"},
		{Field: ChangeDoneWhen, Op: OpRemoved, From: "two"},
	})

	next.DoneWhen = []DoneLine{{Text: "two"}, {Text: "one"}}

	wantChanges(t, GroomChanges(prev, next), nil)

	next.DoneWhen = []DoneLine{{Text: "one", By: ByCode}, {Text: "two", By: ByPage, Route: "#/a", See: "it"}}

	wantChanges(t, GroomChanges(prev, next), nil)

	moved := groom(SizeS, "a.go")
	moved.DoneWhen = slices.Clone(next.DoneWhen)
	moved.DoneWhen[1].Route = "#/b"

	wantChanges(t, GroomChanges(next, moved), []GroomChange{
		{Field: ChangeDoneWhen, Op: OpAdded, To: moved.DoneWhen[1].String()},
		{Field: ChangeDoneWhen, Op: OpRemoved, From: next.DoneWhen[1].String()},
	})
}

func TestGroomChangesScalars(t *testing.T) {
	t.Parallel()

	prev, next := groom(SizeS, "a.go"), groom(SizeM, "a.go")
	prev.Deps = []int64{3, 1}
	next.Deps = []int64{4}
	prev.Title = "old"
	next.Title = "new"

	wantChanges(t, GroomChanges(prev, next), []GroomChange{
		{Field: ChangeSize, Op: OpChanged, From: SizeS, To: SizeM},
		{Field: ChangeDeps, Op: OpChanged, From: "1,3", To: "4"},
		{Field: ChangeTitle, Op: OpChanged, From: "old", To: "new"},
	})
}

func TestGroomChangesSame(t *testing.T) {
	t.Parallel()

	prev, next := groom(SizeS, "a.go"), groom(SizeS, "a.go")
	prev.Deps = []int64{2, 1}
	next.Deps = []int64{1, 2}

	wantChanges(t, GroomChanges(prev, next), nil)
}

func testPlan(cause string, paths ...string) *Plan {
	p := &Plan{Cause: cause, NoTests: "none"}

	for _, path := range paths {
		p.Files = append(p.Files, contract.File{Path: path, Op: contract.OpChange, Change: "edit"})
	}

	return p
}

func TestPlanChanges(t *testing.T) {
	t.Parallel()

	prev := testPlan("a.go:1", "a.go", "b.go", "c.go")
	prev.Tests = []contract.Test{{Name: "TestA", Covers: "one"}, {Name: "TestOld", Covers: "gone"}}
	prev.NotDoing = []string{"x", "y"}

	next := testPlan("a.go:2", "./a.go", "b.go", "d.go")
	next.Files[1].Change = "rewrite"
	next.Tests = []contract.Test{{Name: "TestA", Covers: "one"}, {Name: "TestNew", Covers: "fresh"}}
	next.NotDoing = []string{"y", "z"}

	wantChanges(t, PlanChanges(prev, next), []GroomChange{
		{Field: ChangeCause, Op: OpChanged, From: "a.go:1", To: "a.go:2"},
		{Field: ChangeFix, Op: OpChanged, Key: "b.go", From: "edit", To: "rewrite"},
		{Field: ChangeFix, Op: OpAdded, Key: "d.go", To: "edit"},
		{Field: ChangeFix, Op: OpRemoved, Key: "c.go", From: "edit"},
		{Field: ChangeTests, Op: OpAdded, To: "TestNew: fresh"},
		{Field: ChangeTests, Op: OpRemoved, From: "TestOld: gone"},
		{Field: ChangeNotDoing, Op: OpAdded, To: "z"},
		{Field: ChangeNotDoing, Op: OpRemoved, From: "x"},
	})
}

func TestPlanChangesSame(t *testing.T) {
	t.Parallel()

	prev, next := testPlan("c", "a.go"), testPlan(" c ", "a.go")

	wantChanges(t, PlanChanges(prev, next), nil)
	wantChanges(t, PlanChanges(prev, nil), nil)
}

func TestDocHistoryPlan(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	noErr(t, s.PutDoc(ctx, id, RoleArchitect, testPlan("one", "a.go")))

	got, err := s.DocHistory(ctx, id, DocPlan)
	noErr(t, err)

	if len(got) != 1 || got[0].Changes != nil {
		t.Fatalf("one plan version gave %+v", got)
	}

	noErr(t, s.PutDoc(ctx, id, RoleArchitect, testPlan("two", "a.go", "b.go")))

	got, err = s.DocHistory(ctx, id, DocPlan)
	noErr(t, err)

	if len(got) != 2 || got[0].Changes != nil {
		t.Fatalf("two plan versions gave %+v", got)
	}

	wantChanges(t, got[1].Changes, []GroomChange{
		{Field: ChangeCause, Op: OpChanged, From: "one", To: "two"},
		{Field: ChangeFix, Op: OpAdded, Key: "b.go", To: "edit"},
	})
}

func TestDocHistoryOneVersion(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	got, err := s.DocHistory(ctx, id, DocGroom)
	noErr(t, err)

	if got == nil || len(got) != 0 {
		t.Fatalf("no doc gave %#v", got)
	}

	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))

	got, err = s.DocHistory(ctx, id, DocGroom)
	noErr(t, err)

	if len(got) != 1 || got[0].Version != 1 || got[0].Actor != RoleLead || got[0].Changes != nil {
		t.Fatalf("one version gave %+v", got)
	}
}

func TestWorkAt(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")
	base := time.Unix(1000, 0)
	now := base

	s.SetClock(func() time.Time { return now })

	want := func(at int64) {
		t.Helper()

		got, err := s.WorkAt(ctx, id)
		noErr(t, err)

		if got != at {
			t.Fatalf("work at %d, want %d", got, at)
		}
	}

	put := func(sec int64, cause string, doneWhen []string, files ...string) int64 {
		t.Helper()

		now = base.Add(time.Duration(sec) * time.Second)
		g := groom(SizeS, files...)
		g.Cause, g.DoneWhen = cause, doneLines(doneWhen...)
		noErr(t, s.PutGroom(ctx, id, RoleLead, g))

		return now.Unix()
	}

	want(0)

	first := put(0, "c", []string{"one"}, "a.go")
	want(first)

	put(10, "other", []string{"one"}, "a.go")
	want(first)

	want(put(20, "other", []string{"one", "two"}, "a.go"))
	added := put(30, "other", []string{"one", "two"}, "a.go", "b.go")
	want(added)

	put(40, "other", []string{"one"}, "a.go")
	want(added)

	changed := groom(SizeS, "a.go")
	changed.Cause, changed.DoneWhen = "other", doneLines("one")
	changed.Fix[0].Change = "edit more"
	now = base.Add(50 * time.Second)

	noErr(t, s.PutGroom(ctx, id, RoleLead, changed))

	want(now.Unix())

	last := put(55, "other", []string{"one"}, "a.go")
	want(last)

	now = base.Add(60 * time.Second)

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone, Output: Output{Findings: []contract.Finding{
		{Check: contract.CheckPlan, Severity: contract.SeverityBlocker, Path: "x.go", Text: "outside"}},
		Granted: []string{"o.go"}, GrantedBy: map[string]FileGrant{"o.go": {By: GrantOpen}}}})
	noErr(t, err)
	noErr(t, s.SetState(ctx, id, RolePatrol, StateGroomed, Waiting{}))

	put(70, "other", []string{"one"}, "a.go", "x.go", "o.go")
	want(last)
	want(put(80, "other", []string{"one"}, "a.go", "x.go", "o.go", "y.go"))
}

func TestPutDescriptionVersions(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	for _, text := range []string{"first", "first", "  ", "second", "second"} {
		noErr(t, s.PutDescription(ctx, id, RolePatrol, text))
	}

	docs, err := s.Docs(ctx, id, DocDescription)
	noErr(t, err)

	if len(docs) != 2 || string(docs[0].Body) != `"first"` || string(docs[1].Body) != `"second"` || docs[1].Version != 2 {
		t.Fatalf("description docs %+v, want two string versions", docs)
	}
}

func TestDocHistoryVersions(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeM, "a.go", "b.go")))

	same := groom(SizeM, "a.go", "b.go")
	noErr(t, s.PutGroom(ctx, id, RoleLead, same))

	for v := 1; v <= 2; v++ {
		_, err := s.db.ExecContext(ctx, `INSERT INTO item_doc (item, kind, version, at, actor, body) VALUES (?, ?, ?, 1, 'x', '{}')`,
			id, DocPlan, v)
		noErr(t, err)
	}

	got, err := s.DocHistory(ctx, id, DocGroom)
	noErr(t, err)

	if len(got) != 3 || got[0].Version != 1 || got[1].Version != 2 || got[2].Version != 3 {
		t.Fatalf("versions %+v", got)
	}

	if got[0].Changes != nil || len(got[2].Changes) != 0 {
		t.Fatalf("first or same version has changes: %+v", got)
	}

	wantChanges(t, got[1].Changes, []GroomChange{
		{Field: ChangeFix, Op: OpAdded, Key: "b.go", To: "edit"},
		{Field: ChangeSize, Op: OpChanged, From: SizeS, To: SizeM},
	})

	plans, err := s.DocHistory(ctx, id, DocPlan)
	noErr(t, err)

	if len(plans) != 2 || plans[1].Changes != nil {
		t.Fatalf("plan versions %+v", plans)
	}
}

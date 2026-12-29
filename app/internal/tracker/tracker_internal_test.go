package tracker

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/repotest"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
)

func newStore(t *testing.T) *Store {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return New(db)
}

func TestRolesHaveEntries(t *testing.T) {
	t.Parallel()

	for _, r := range Reg().Roles {
		if r.Critter == "" || r.Name == "" {
			t.Errorf("role %s has no entry in the nick source", r.Key)
		}
	}
}

func TestOneItemEventReadsUseItemIndex(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	one := oneItem(1)
	stats := []any{EventState, EventAnswered, EventExpert}

	for name, q := range map[string]struct {
		sql  string
		args []any
	}{
		"card events": {cardEventsQuery(one, eventsPerItem), one.args},
		"calls":       {callsQuery(one), one.args},
		"stats by id": {statsQuery(one.kindColumn(), `item = ?`), append(slices.Clone(stats), one.args...)},
		"stats in":    {statsQuery(one.kindColumn(), `item IN `+one.sql), append(slices.Clone(stats), one.args...)},
	} {
		var plan []string

		noErr(t, s.eachRow(t.Context(), `EXPLAIN QUERY PLAN `+q.sql, q.args, func(scan func(...any) error) error {
			var (
				id, parent, unused int
				detail             string
			)

			err := scan(&id, &parent, &unused, &detail)
			plan = append(plan, detail)

			return err
		}))

		if got := strings.Join(plan, "\n"); !strings.Contains(got, "event_item") || strings.Contains(got, "event_kind") {
			t.Errorf("%s: plan %q, want event_item", name, got)
		}
	}

	many := idSet{sql: one.sql, args: one.args}
	for _, q := range []string{cardEventsQuery(many, eventsPerItem), callsQuery(many), statsQuery(many.kindColumn(), `item IN `+many.sql)} {
		if strings.Contains(q, "+kind") {
			t.Errorf("a multi-item query hides kind from its index: %s", q)
		}
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func file(t *testing.T, s *Store, title string) int64 {
	t.Helper()

	id, err := s.File(t.Context(), &NewItem{Category: "bug", Origin: OriginUser, Title: title})
	noErr(t, err)

	return id
}

func TestTitleUsesStoreLanguage(t *testing.T) {
	t.Parallel()

	const title = "Fix the lint"

	russian, plain := newStore(t), newStore(t)
	russian.UseLanguage(func() string { return "Russian" })

	spec := PartSpec{Name: "api", Repo: "app", Branch: "K-1-api", Title: title, Items: []string{"a"},
		DoneWhen: []string{"Работает"}, Size: SizeS}

	for s, refused := range map[*Store]bool{russian: true, plain: false} {
		id := file(t, s, title)

		g := groom(SizeS, "a.go")
		g.Title, g.DoneWhen = title, []DoneLine{{Text: "Работает"}}

		err := s.PutGroom(t.Context(), id, RoleLead, g)
		if got := errors.Is(err, ErrInvalid); got != refused {
			t.Errorf("groom, refused %v: %v", refused, err)
		}

		_, err = s.FileParts(t.Context(), "K-1", "planner", []PartSpec{spec})
		if got := errors.Is(err, ErrInvalid); got != refused {
			t.Errorf("part, refused %v: %v", refused, err)
		}
	}
}

func TestGroomCheckLints(t *testing.T) {
	t.Parallel()

	ok := func() Groom {
		return Groom{Cause: "c", Size: SizeS, DoneWhen: []DoneLine{{Text: "Работает"}}, MockupOnly: true}
	}

	g := ok()
	if _, err := g.check(""); err != nil {
		t.Fatalf("clean groom: %v", err)
	}

	g = ok()
	g.Title = "Передать coder'у задачу"

	if _, err := g.check(""); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad title: %v", err)
	}

	g = ok()
	g.DoneWhen = []DoneLine{{Text: "Поле неcommitted"}}

	if _, err := g.check(""); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad done_when: %v", err)
	}
}

func TestPartSpecCheckLints(t *testing.T) {
	t.Parallel()

	ok := func() PartSpec {
		return PartSpec{Name: "api", Repo: "app", Branch: "K-1-api", Title: "Добавить lint", Items: []string{"a"},
			DoneWhen: []string{"Работает"}, Size: SizeS}
	}

	spec := ok()
	if err := spec.check(""); err != nil {
		t.Fatalf("clean spec: %v", err)
	}

	spec.UI, spec.Test = "grp/ui", []string{"the page opens"}
	if err := spec.check(""); err != nil {
		t.Fatalf("spec with ui: %v", err)
	}

	s := newStore(t)

	for name, mod := range map[string]func(*PartSpec){
		"title":       func(p *PartSpec) { p.Title = "Передать coder'у задачу" },
		"too long":    func(p *PartSpec) { p.Title = strings.Repeat("я", 81) },
		"done_when":   func(p *PartSpec) { p.DoneWhen = []string{"Поле неcommitted"} },
		"ui, no test": func(p *PartSpec) { p.UI = "grp/ui" },
		"ui and host": func(p *PartSpec) { p.UI, p.Host, p.Test = "grp/ui", "core", []string{"the page opens"} },
		"ui outside":  func(p *PartSpec) { p.UI, p.Test = "../ui", []string{"the page opens"} },
	} {
		spec = ok()
		mod(&spec)

		if err := spec.check(""); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}

		if _, err := s.FileParts(t.Context(), "K-1", "planner", []PartSpec{spec}); !errors.Is(err, ErrInvalid) {
			t.Errorf("file %s: %v", name, err)
		}

		if err := s.AmendPart(t.Context(), 1, "planner", &spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("amend %s: %v", name, err)
		}
	}
}

func TestFileChecksKind(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	for name, n := range map[string]NewItem{
		"unknown kind":        {Kind: "epic", Category: CategoryBug},
		"issue no category":   {Kind: KindIssue},
		"issue with repo":     {Category: CategoryBug, Repo: "app"},
		"part with category":  {Kind: KindPart, Category: CategoryBug, Task: "K-1", Repo: "app"},
		"part without task":   {Kind: KindPart, Repo: "app"},
		"part without repo":   {Kind: KindPart, Task: "K-1"},
		"review without repo": {Kind: KindReview},
		"review with task":    {Kind: KindReview, Task: "K-1", Repo: "app"},
	} {
		n.Origin, n.Title = OriginUser, "t"
		if _, err := s.File(ctx, &n); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want invalid", name, err)
		}
	}

	for _, n := range []NewItem{
		{Category: CategoryBug},
		{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api"},
		{Kind: KindReview, Repo: "app", Branch: "feature"},
	} {
		n.Origin, n.Title = OriginUser, "t"
		id, err := s.File(ctx, &n)
		noErr(t, err)

		i, err := s.Get(ctx, id)
		noErr(t, err)

		if got := (NewItem{Kind: i.Kind, Category: i.Category, Task: i.Task, Name: i.Name, Repo: i.Repo, Branch: i.Branch,
			Origin: i.Origin, Title: i.Title}); !reflect.DeepEqual(got, NewItem{Kind: cmp.Or(n.Kind, KindIssue), Category: n.Category,
			Task: n.Task, Name: n.Name, Repo: n.Repo, Branch: n.Branch, Origin: n.Origin, Title: n.Title}) {
			t.Errorf("filed %+v, read %+v", n, got)
		}
	}

	_, err := s.db.ExecContext(ctx, `INSERT INTO item (created, updated, kind, origin, title, repo) VALUES (1, 1, 'issue', 'user', 't', 'app')`)
	if err == nil {
		t.Error("the table took an issue with a repo")
	}

	_, err = s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "again"})
	if err == nil {
		t.Error("a second part on the same task, repo and branch")
	}
}

func groom(size string, files ...string) *Groom {
	g := &Groom{Cause: "c", Size: size, DoneWhen: []DoneLine{{Text: "works"}}}
	for _, p := range files {
		g.Fix = append(g.Fix, Fix{Path: p, Change: "edit"})
	}

	return g
}

// working is a groomed issue in work.
func working(t *testing.T, s *Store) int64 {
	t.Helper()

	id := file(t, s, "x")
	noErr(t, s.PutGroom(t.Context(), id, RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWorking, Waiting{}))

	return id
}

func feedKinds(t *testing.T, s *Store) []string {
	t.Helper()

	es, err := s.Feed(t.Context(), 0, 0, 0)
	noErr(t, err)

	out := make([]string, 0, len(es))
	for k := range es {
		out = append(out, es[k].Kind)
	}

	return out
}

func TestFileChecks(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	for _, n := range []NewItem{
		{Category: "nope", Origin: OriginUser, Title: "x"},
		{Category: "bug", Origin: "someone", Title: "x"},
		{Category: "bug", Origin: "review:x", Title: "x"},
		{Category: "bug", Origin: OriginUser, Title: " "},
		{Category: "bug", Origin: OriginUser, Title: "two\nlines"},
	} {
		if _, err := s.File(ctx, &n); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", n, err)
		}
	}

	id, err := s.File(ctx, &NewItem{Category: "friction", Origin: "duty:audit", Title: " slow take ", Body: "seen twice"})
	noErr(t, err)

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.Title != "slow take" || i.State != StateNew || i.Origin != "duty:audit" || i.Files == nil {
		t.Fatalf("filed %+v", i)
	}

	if got := feedKinds(t, s); !slices.Equal(got, []string{EventFiled}) {
		t.Fatalf("feed %v", got)
	}

	if _, err = s.Get(ctx, 99); !errors.Is(err, ErrNoItem) {
		t.Fatal(err)
	}
}

func TestGroomChecks(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	for _, g := range []*Groom{
		{Size: "S", DoneWhen: []DoneLine{{Text: "x"}}, Fix: []Fix{{Path: "a.go", Change: "y"}}},
		groom("XL", "a.go"),
		groom("S"),
		groom("S", "/abs.go"),
		groom("S", "../out.go"),
		groom("S", "a\nb.go"),
		groom("S", "a.go\n"),
		groom("S", "a\r.go"),
		groom("S", "\ta.go"),
		groom("S", "a\x00.go"),
		groom("S", "a"+string(rune(0x2028))+".go"),
		groom("S", "a"+string(rune(0x2029))+".go"),
		groom("S", "app/**/*.go"),
		groom("S", "a?.go"),
		groom("S", "app/{a,b}.go"),
		{Cause: "c", Size: "S", DoneWhen: []DoneLine{{Text: "x"}}, Fix: []Fix{{Path: "a.go"}}},
		{Cause: "c", Size: "S", Fix: []Fix{{Path: "a.go", Change: "y"}}},
		{Cause: "c", Size: "M", DoneWhen: []DoneLine{{Text: "x"}}, UIMajor: true, Fix: []Fix{{Path: "app/a.go", Change: "y"}}},
		{Cause: "c", Size: "S", DoneWhen: []DoneLine{{Text: "x"}}, Deps: []int64{id}, Fix: []Fix{{Path: "a.go", Change: "y"}}},
		{Cause: "c", Size: "S", DoneWhen: []DoneLine{{Text: "x"}}, Title: "two\nlines", Fix: []Fix{{Path: "a.go", Change: "y"}}},
	} {
		if err := s.PutGroom(ctx, id, "lead", g); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", g, err)
		}
	}

	noErr(t, s.PutGroom(ctx, id, "lead", groom("S", "ui/[id].tsx", "db/<stamp>_x.sql", "tpl/{{name}}.go")))
}

func TestGroomTitle(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "raw first line")

	noErr(t, s.PutGroom(ctx, id, "lead", groom("S", "a.go")))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.Title != "raw first line" {
		t.Fatalf("title changed to %q", i.Title)
	}

	g := groom("S", "a.go")
	g.Title = " Fix the title "
	noErr(t, s.PutGroom(ctx, id, "lead", g))

	i, err = s.Get(ctx, id)
	noErr(t, err)

	if i.Title != "Fix the title" {
		t.Fatalf("title %q", i.Title)
	}
}

func TestGroomShapeAndDeps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	dep := file(t, s, "first")
	id := file(t, s, "second")

	g := groom("M", "ui/src/a.tsx", "app/x.go", "ui/src/a.tsx")
	g.Deps = []int64{dep}
	noErr(t, s.PutGroom(ctx, id, "lead", g))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateWaiting || i.Waiting != (Waiting{Reason: WaitDep, Ref: "#1"}) {
		t.Fatalf("not waiting on its dep: %+v", i)
	}

	if !slices.Equal(i.Files, []string{"app/x.go", "ui/src/a.tsx"}) {
		t.Fatalf("files %v", i.Files)
	}

	want := Shape{Plan: true, Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 2, Design: DesignCheck, Land: LandAuto}
	if i.Shape != want {
		t.Fatalf("shape %+v", i.Shape)
	}

	// The dep settles; a regroom with fewer files lowers the shape.
	noErr(t, s.PutGroom(ctx, dep, "lead", groom("S", "docs.md")))
	noErr(t, s.SetState(ctx, dep, "patrol", StateWorking, Waiting{}))
	noErr(t, s.SetState(ctx, dep, "patrol", StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, dep, "patrol", StateDone, Waiting{}))

	g = groom("S", "app/x.go")
	g.Deps = []int64{dep}
	noErr(t, s.PutGroom(ctx, id, "lead", g))

	i, err = s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateGroomed || i.Shape.Design != DesignNone || i.Shape.Plan || i.Shape.Review != ReviewSonnet {
		t.Fatalf("regroom %+v", i)
	}

	d, err := s.LatestDoc(ctx, id, DocGroom)
	noErr(t, err)

	if d.Version != 2 {
		t.Fatalf("latest groom v%d", d.Version)
	}
}

func TestReleaseDeps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	open, done := file(t, s, "open"), file(t, s, "done")
	single, pair := waiterOn(t, s, done), waiterOn(t, s, done, open)

	noErr(t, s.PutGroom(ctx, done, RoleLead, groom(SizeS, "a.go")))

	for _, to := range []State{StateWorking, StateLanded, StateDone} {
		noErr(t, s.SetState(ctx, done, RolePatrol, to, Waiting{}))
	}

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(blocked) != 0 {
		t.Fatalf("blocked %v", blocked)
	}

	i, err := s.Get(ctx, single)
	noErr(t, err)

	if i.State != StateGroomed || i.Waiting != (Waiting{}) {
		t.Fatalf("released issue %+v", i)
	}

	i, err = s.Get(ctx, pair)
	noErr(t, err)

	if i.State != StateWaiting || i.Waiting != (Waiting{Reason: WaitDep, Ref: fmt.Sprintf("#%d", open)}) {
		t.Fatalf("issue with an open dep %+v", i)
	}
}

func TestWaitBackNoOpenDeps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	done, open, id := file(t, s, "done"), file(t, s, "open"), file(t, s, "back")
	finish(t, s, done)

	waiting, err := s.WaitBack(ctx, id, RoleLead, []int64{done})
	noErr(t, err)

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if waiting || i.State != StateNew || i.Waiting != (Waiting{}) {
		t.Fatalf("done dep: waiting %v, issue %+v", waiting, i)
	}

	waiting, err = s.WaitBack(ctx, id, RoleLead, []int64{done, open})
	noErr(t, err)

	i, err = s.Get(ctx, id)
	noErr(t, err)

	if !waiting || i.State != StateWaiting || i.Waiting != (Waiting{Reason: WaitDep, Ref: fmt.Sprintf("#%d", open)}) {
		t.Fatalf("open dep: waiting %v, issue %+v", waiting, i)
	}

	_, err = s.WaitBack(ctx, id, RoleLead, []int64{open})
	if !errors.Is(err, ErrState) || !strings.Contains(err.Error(), "is waiting, a back makes only a new issue wait") {
		t.Fatalf("a waiting issue: %v", err)
	}

	if _, err = s.WaitBack(ctx, open, RoleLead, []int64{open}); err == nil {
		t.Fatal("a self dep")
	}
}

// backOverCard grooms an issue with the card dep, retries its triage and makes it wait back on the back dep.
func backOverCard(t *testing.T, s *Store, card, back int64) int64 {
	t.Helper()

	ctx := t.Context()
	id := waiterOn(t, s, card)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepTriage, "", 0))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateNew {
		t.Fatalf("after the retriage: %+v", i)
	}

	waiting, err := s.WaitBack(ctx, id, RoleLead, []int64{back})
	noErr(t, err)

	if !waiting {
		t.Fatal("not waiting")
	}

	return id
}

func TestWaitBackOverOldCard(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	card, back := file(t, s, "card dep"), file(t, s, "back dep")
	id := backOverCard(t, s, card, back)

	finish(t, s, card)

	_, err := s.ReleaseDeps(ctx)
	noErr(t, err)
	requireWaiting(t, s, id, fmt.Sprintf("#%d", back))

	finish(t, s, back)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateNew || i.Waiting != (Waiting{}) {
		t.Fatalf("released: %+v", i)
	}

	if step, _, _, rerr := s.Retried(ctx, id); rerr != nil || step != StepGroom {
		t.Fatalf("retried %q, %v", step, rerr)
	}

	next := file(t, s, "next dep")
	g := groom(SizeS, "a.go")
	g.Deps = []int64{next}
	noErr(t, s.PutGroom(ctx, id, RoleLead, g))
	finish(t, s, next)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	i, err = s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateGroomed {
		t.Fatalf("released over the new card: %+v", i)
	}
}

func TestAmendRefusesStaleCard(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	card, back, added := file(t, s, "card dep"), file(t, s, "back dep"), file(t, s, "added dep")
	id := backOverCard(t, s, card, back)

	refused := func() {
		t.Helper()

		if _, err := s.Amend(ctx, id, RoleSteward, cardWith(t, s, id, "amended"), []int64{added}); !errors.Is(err, ErrState) {
			t.Fatalf("amend over a stale card: %v", err)
		}
	}

	refused()
	requireWaiting(t, s, id, fmt.Sprintf("#%d", back))
	finish(t, s, back)

	_, err := s.ReleaseDeps(ctx)
	noErr(t, err)
	refused()

	if _, version := groomOf(t, s, id); version != 1 {
		t.Fatalf("groom v%d", version)
	}
}

func TestDropDepOverOldCard(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	gone, card, back := file(t, s, "gone dep"), file(t, s, "card dep"), file(t, s, "back dep")

	id, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "waiter", Deps: []int64{gone}})
	noErr(t, err)

	g := groom(SizeS, "a.go")
	g.Deps = []int64{gone, card}
	noErr(t, s.PutGroom(ctx, id, RoleLead, g))
	noErr(t, s.SetState(ctx, gone, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.DropDep(ctx, id, gone, AuthorUser, "not needed"))
	noErr(t, s.Retry(ctx, id, RoleSteward, StepTriage, "", 0))

	waiting, err := s.WaitBack(ctx, id, RoleLead, []int64{back})
	noErr(t, err)

	if !waiting {
		t.Fatal("not waiting")
	}

	noErr(t, s.SetState(ctx, back, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.DropDep(ctx, id, back, AuthorUser, "not needed"))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateNew || i.Waiting != (Waiting{}) {
		t.Fatalf("after the drop: %+v", i)
	}
}

func TestReleaseDepsWithoutGroomGoesNew(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	first, second, id := file(t, s, "first"), file(t, s, "second"), file(t, s, "back")

	waiting, err := s.WaitBack(ctx, id, RoleLead, []int64{first, second})
	noErr(t, err)

	if !waiting {
		t.Fatal("not waiting")
	}

	check := func(state State, ref string) {
		t.Helper()

		i, gerr := s.Get(ctx, id)
		noErr(t, gerr)

		if i.State != state || i.Waiting.Ref != ref {
			t.Fatalf("issue %+v, want %s %q", i, state, ref)
		}
	}

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)
	check(StateWaiting, fmt.Sprintf("#%d #%d", first, second))

	finish(t, s, first)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)
	check(StateWaiting, fmt.Sprintf("#%d", second))

	if step, _, _, rerr := s.Retried(ctx, id); rerr == nil && step != "" {
		t.Fatalf("retried %q while a dep is open", step)
	}

	finish(t, s, second)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)
	check(StateNew, "")

	if step, _, _, rerr := s.Retried(ctx, id); rerr != nil || step != StepGroom {
		t.Fatalf("retried %q, %v", step, rerr)
	}
}

// waiterOn is an issue groomed with deps.
func waiterOn(t *testing.T, s *Store, deps ...int64) int64 {
	t.Helper()

	id := file(t, s, "waiter")
	g := groom(SizeS, "a.go")
	g.Deps = deps
	noErr(t, s.PutGroom(t.Context(), id, RoleLead, g))

	return id
}

func TestReleaseDepsReturnsStuckDeps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dead, merged, into := file(t, s, "dead"), file(t, s, "merged"), file(t, s, "into")
	onDead, onMerged := waiterOn(t, s, dead), waiterOn(t, s, merged)

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.Merge(ctx, merged, into, RolePatrol))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	want := []Blocked{{ID: onDead, Dep: dead, State: StateWontfix}}
	if !slices.Equal(blocked, want) {
		t.Fatalf("blocked %v, want %v", blocked, want)
	}

	for id, ref := range map[int64]string{onDead: fmt.Sprintf("#%d", dead), onMerged: fmt.Sprintf("#%d", into)} {
		i, getErr := s.Get(ctx, id)
		if getErr != nil || i.State != StateWaiting || i.Waiting.Ref != ref {
			t.Fatalf("waiting issue %+v, %v, want ref %s", i, getErr, ref)
		}
	}

	// The refs are unchanged, so a second call writes no feed row.
	last := feedLast(t, s)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	if got := feedLast(t, s); got != last {
		t.Fatalf("second call wrote feed rows up to %d, was %d", got, last)
	}
}

func TestDepCycleRefused(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	head := file(t, s, "head")
	mid := waiterOn(t, s, head)
	tail := waiterOn(t, s, mid)
	direct := fmt.Sprintf("#%d → #%d → #%d", head, mid, head)
	long := fmt.Sprintf("#%d → #%d → #%d → #%d", head, tail, mid, head)

	refused := func(what string, err error, path string) {
		t.Helper()

		if !errors.Is(err, ErrDepCycle) || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: %v, want a cycle %s", what, err, path)
		}
	}

	for dep, path := range map[int64]string{mid: direct, tail: long} {
		g := groom(SizeS, "a.go")
		g.Deps = []int64{dep}
		refused("groom", s.PutGroom(ctx, head, RoleLead, g), path)

		_, err := s.WaitBack(ctx, head, RoleLead, []int64{dep})
		refused("back", err, path)
		refused("dep", s.RefuseCycle(ctx, head, []int64{dep}), path)
	}

	other := file(t, s, "other")
	_, err := s.WaitBack(ctx, head, RoleLead, []int64{other})
	noErr(t, err)

	_, err = s.WaitAlso(ctx, head, tail)
	refused("wait also", err, long)

	for _, to := range []State{StateGroomed, StateWorking, StateLanded} {
		noErr(t, s.SetState(ctx, mid, RolePatrol, to, Waiting{}))
	}

	noErr(t, s.RefuseCycle(ctx, head, []int64{tail}))
}

func TestReleaseDepsReportsCycle(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	head := file(t, s, "head")
	mid := waiterOn(t, s, head)
	tail := waiterOn(t, s, mid)

	// SetState stores the wait without the cycle check.
	noErr(t, s.PutGroom(ctx, head, RoleLead, groom(SizeS, "a.go")))

	_, err := s.db.ExecContext(ctx, `UPDATE item_doc SET body = json_set(body, '$.deps', json_array(?))
		WHERE item = ? AND kind = ?`, tail, head, DocGroom)
	noErr(t, err)
	noErr(t, s.SetState(ctx, head, RolePatrol, StateWaiting, Waiting{Reason: WaitDep, Ref: fmt.Sprintf("#%d", tail)}))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	want := []Blocked{{ID: head, Dep: tail, State: StateWaiting,
		Cycle: fmt.Sprintf("#%d → #%d → #%d → #%d", head, tail, mid, head)}}
	if !slices.Equal(blocked, want) {
		t.Fatalf("blocked %v, want %v", blocked, want)
	}

	noErr(t, s.DropDep(ctx, head, tail, RoleSteward, "wrong edge"))

	blocked, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(blocked) != 0 {
		t.Fatalf("after the drop: %v", blocked)
	}

	requireState(t, s, head, StateGroomed)
}

func TestReleaseDepsIdleWritesNothing(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	db, err := storetest.Open(t, p)
	noErr(t, err)
	ro, err := storetest.OpenRead(t, p)
	noErr(t, err)

	s := New(db)
	s.OnReadDB(ro)

	dead := file(t, s, "dead")
	onDead := waiterOn(t, s, dead)
	noErr(t, s.SetState(t.Context(), dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.SetNotice(t.Context(), NoticeTold, onDead, "stuck"))

	// The writer's one connection is held: a write transaction would time out.
	writer, err := db.Conn(t.Context())
	noErr(t, err)

	defer func() { _ = writer.Close() }()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if want := []Blocked{{ID: onDead, Dep: dead, State: StateWontfix}}; !slices.Equal(blocked, want) {
		t.Fatalf("blocked %v, want %v", blocked, want)
	}

	noErr(t, s.SetNotice(ctx, NoticeTold, onDead, "stuck"))
}

// finish takes a new issue to done.
func finish(t *testing.T, s *Store, id int64) {
	t.Helper()

	noErr(t, s.PutGroom(t.Context(), id, RoleLead, groom(SizeS, "a.go")))

	for _, to := range []State{StateWorking, StateLanded, StateDone} {
		noErr(t, s.SetState(t.Context(), id, RolePatrol, to, Waiting{}))
	}
}

// splitInto files two steward parts of parent and merges it into the first, as the lead's split does.
func splitInto(t *testing.T, s *Store, parent int64) (a, b int64) {
	t.Helper()

	part := func(title string) int64 {
		id, err := s.File(t.Context(), &NewItem{Category: CategoryBug, Origin: OriginSteward, Parent: parent, Title: title})
		noErr(t, err)

		return id
	}

	a, b = part("part a"), part("part b")
	noErr(t, s.Merge(t.Context(), parent, a, RoleLead))

	return a, b
}

// requireWaiting checks the issue waits on the ref.
func requireWaiting(t *testing.T, s *Store, id int64, ref string) {
	t.Helper()

	i, err := s.Get(t.Context(), id)
	noErr(t, err)

	if i.State != StateWaiting || i.Waiting != (Waiting{Reason: WaitDep, Ref: ref}) {
		t.Fatalf("issue %d is %s %+v, want waiting on %s", id, i.State, i.Waiting, ref)
	}
}

// groomOf is the latest groom of the issue and its version.
func groomOf(t *testing.T, s *Store, id int64) (g Groom, version int) {
	t.Helper()

	d, err := s.LatestDoc(t.Context(), id, DocGroom)
	noErr(t, err)
	noErr(t, json.Unmarshal(d.Body, &g))

	return g, d.Version
}

func TestDropDepLastGoesGroomed(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dead := file(t, s, "dead")
	w := waiterOn(t, s, dead)

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.DropDep(ctx, w, dead, AuthorUser, "not needed"))

	i, err := s.Get(ctx, w)
	noErr(t, err)

	if i.State != StateGroomed || i.Waiting != (Waiting{}) {
		t.Fatalf("issue is %s %+v, want groomed", i.State, i.Waiting)
	}

	g, version := groomOf(t, s, w)
	if version != 2 || len(g.Deps) != 0 || !slices.Equal(g.DroppedDeps, []int64{dead}) {
		t.Fatalf("groom v%d deps %v dropped %v", version, g.Deps, g.DroppedDeps)
	}

	cs, err := s.Comments(ctx, w)
	noErr(t, err)

	want := fmt.Sprintf("#%d dropped from the deps by user: not needed", dead)
	if len(cs) != 1 || cs[0].Author != RolePatrol || cs[0].Body != want {
		t.Fatalf("comments %+v, want one by patrol: %s", cs, want)
	}
}

func TestDropDepKeepsWaitingOnOthers(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dead, open := file(t, s, "dead"), file(t, s, "open")
	w := waiterOn(t, s, dead, open)

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.DropDep(ctx, w, dead, RoleSteward, "not needed"))
	requireWaiting(t, s, w, fmt.Sprintf("#%d", open))

	g, _ := groomOf(t, s, w)
	if !slices.Equal(g.Deps, []int64{open}) {
		t.Fatalf("deps %v, want [%d]", g.Deps, open)
	}
}

func TestDropDepThroughMergedDep(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	merged, dead := file(t, s, "merged"), file(t, s, "dead")
	w := waiterOn(t, s, merged)

	noErr(t, s.Merge(ctx, merged, dead, RoleSteward))
	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.DropDep(ctx, w, dead, AuthorUser, "not needed"))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(blocked) != 0 {
		t.Fatalf("blocked %v", blocked)
	}

	i, err := s.Get(ctx, w)
	noErr(t, err)

	if i.State != StateGroomed {
		t.Fatalf("issue is %s, want groomed", i.State)
	}
}

func TestDropDepMerged(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	merged, into := file(t, s, "merged"), file(t, s, "into")
	w := waiterOn(t, s, merged)

	noErr(t, s.Merge(ctx, merged, into, RoleSteward))
	noErr(t, s.DropDep(ctx, w, merged, AuthorUser, "not needed"))

	i, err := s.Get(ctx, w)
	noErr(t, err)

	g, version := groomOf(t, s, w)
	if i.State != StateGroomed || version != 2 || len(g.Deps) != 0 || !slices.Equal(g.DroppedDeps, []int64{merged}) {
		t.Fatalf("issue %s, groom v%d deps %v dropped %v", i.State, version, g.Deps, g.DroppedDeps)
	}
}

func TestDropDepMergedKeepsDirectDep(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	first, merged, into := file(t, s, "first"), file(t, s, "merged"), file(t, s, "into")
	w := waiterOn(t, s, first, merged, into)

	noErr(t, s.Merge(ctx, merged, into, RoleSteward))
	noErr(t, s.DropDep(ctx, w, merged, AuthorUser, "not needed"))

	requireWaiting(t, s, w, fmt.Sprintf("#%d #%d", first, into))

	g, _ := groomOf(t, s, w)
	if !slices.Equal(g.Deps, []int64{first, into}) || !slices.Equal(g.DroppedDeps, []int64{merged}) {
		t.Fatalf("deps %v dropped %v, want [%d %d] and [%d]", g.Deps, g.DroppedDeps, first, into, merged)
	}
}

func TestDropDepMissing(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	gone := file(t, s, "gone")
	w := waiterOn(t, s, gone)

	_, err := s.db.ExecContext(ctx, `DELETE FROM item WHERE id = ?`, gone)
	noErr(t, err)
	noErr(t, s.DropDep(ctx, w, gone, AuthorUser, "deleted"))

	i, err := s.Get(ctx, w)
	noErr(t, err)

	if g, _ := groomOf(t, s, w); i.State != StateGroomed || !slices.Equal(g.DroppedDeps, []int64{gone}) {
		t.Fatalf("issue %s, dropped %v", i.State, g.DroppedDeps)
	}
}

func TestDroppedDepStaysOutAfterLand(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dead, other := file(t, s, "dead"), working(t, s)
	w := waiterOn(t, s, dead, other)

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.DropDep(ctx, w, dead, AuthorUser, "not needed"))
	noErr(t, s.SetState(ctx, other, RolePatrol, StateLanded, Waiting{}))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	i, err := s.Get(ctx, w)
	noErr(t, err)

	if g, _ := groomOf(t, s, w); len(blocked) != 0 || i.State != StateGroomed || !slices.Equal(g.Deps, []int64{other}) {
		t.Fatalf("issue %s, deps %v, blocked %v", i.State, g.Deps, blocked)
	}
}

func TestPassedDepNamedAgainWaits(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	passedOn := func(dep int64) int64 {
		t.Helper()

		w := waiterOn(t, s, dep)
		_, err := s.ReleaseDeps(ctx)
		noErr(t, err)
		noErr(t, s.PassWaited(ctx, w))
		noErr(t, s.SetState(ctx, w, RolePatrol, StateWorking, Waiting{}))

		return w
	}
	amend := func(w, dep int64) {
		t.Helper()

		_, err := s.Amend(ctx, w, RoleLead, cardWith(t, s, w, "again"), []int64{dep})
		noErr(t, err)
	}

	open := file(t, s, "open")
	w := passedOn(open)
	amend(w, open)
	requireWaiting(t, s, w, fmt.Sprintf("#%d", open))

	merged, into := file(t, s, "merged"), file(t, s, "into")
	noErr(t, s.Merge(ctx, merged, into, RoleSteward))

	w = passedOn(merged)
	amend(w, merged)
	requireWaiting(t, s, w, fmt.Sprintf("#%d", into))

	deps, ungroomed := chainWaiter(t, s, 2)
	noErr(t, s.PassWaited(ctx, ungroomed))

	also, err := s.WaitAlso(ctx, ungroomed, deps[0])
	noErr(t, err)

	if !also {
		t.Fatal("WaitAlso did not apply")
	}

	requireWaiting(t, s, ungroomed, fmt.Sprintf("#%d", deps[0]))

	noErr(t, s.PassWaited(ctx, ungroomed))
	noErr(t, s.SetState(ctx, ungroomed, RolePatrol, StateNew, Waiting{}))

	waiting, err := s.WaitBack(ctx, ungroomed, RoleLead, []int64{deps[1]})
	noErr(t, err)

	if !waiting {
		t.Fatal("WaitBack did not wait on a passed dep named again")
	}

	requireWaiting(t, s, ungroomed, fmt.Sprintf("#%d", deps[1]))
}

func TestPassedAllDepsReleases(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	groomedWaiter := waiterOn(t, s, file(t, s, "open"))
	_, ungroomed := chainWaiter(t, s, 1)

	noErr(t, s.PassWaited(ctx, groomedWaiter))
	noErr(t, s.PassWaited(ctx, ungroomed))

	_, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	for id, want := range map[int64]State{groomedWaiter: StateGroomed, ungroomed: StateNew} {
		i, gerr := s.Get(ctx, id)
		noErr(t, gerr)

		if i.State != want {
			t.Errorf("issue %d is %s %+v, want %s", id, i.State, i.Waiting, want)
		}
	}
}

// chainWaiter files an issue after n others, none with a groom, and makes it wait on them; it returns the deps and the waiter.
func chainWaiter(t *testing.T, s *Store, n int) (deps []int64, w int64) {
	t.Helper()

	items, after := make([]ChainItem, 0, n+1), make([]string, 0, n)

	for k := range n {
		ref := fmt.Sprintf("x %d", k)
		items = append(items, chainItem(ref))
		after = append(after, ref)
	}

	ids, err := s.FileChain(t.Context(), append(items, chainItem("x waiter", after...)))
	noErr(t, err)

	deps, w = ids[:n], ids[n]

	waiting, err := s.WaitBack(t.Context(), w, RoleLead, deps)
	noErr(t, err)

	if !waiting {
		t.Fatal("waiter did not wait")
	}

	return deps, w
}

// requireDropComment checks the issue has one comment, by patrol, with the body.
func requireDropComment(t *testing.T, s *Store, id int64, body string) {
	t.Helper()

	cs, err := s.Comments(t.Context(), id)
	noErr(t, err)

	if len(cs) != 1 || cs[0].Author != RolePatrol || cs[0].Body != body {
		t.Fatalf("comments %+v, want one by patrol: %s", cs, body)
	}
}

func TestDropDepWithoutGroomGoesNew(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	deps, w := chainWaiter(t, s, 1)
	dead := deps[0]

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.DropDep(ctx, w, dead, RoleSteward, "work landed elsewhere"))

	i, err := s.Get(ctx, w)
	noErr(t, err)

	if i.State != StateNew || i.Waiting != (Waiting{}) {
		t.Fatalf("issue is %s %+v, want new", i.State, i.Waiting)
	}

	if step, _, _, rerr := s.Retried(ctx, w); rerr != nil || step != StepGroom {
		t.Fatalf("retried %q, %v", step, rerr)
	}

	f, err := s.Filed(ctx, w)
	noErr(t, err)

	if len(f.Deps) != 0 || !slices.Equal(f.DroppedDeps, []int64{dead}) {
		t.Fatalf("filed deps %v dropped %v, want none and [%d]", f.Deps, f.DroppedDeps, dead)
	}

	requireDropComment(t, s, w, fmt.Sprintf("#%d dropped from the deps by steward: work landed elsewhere", dead))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if i, err = s.Get(ctx, w); err != nil || len(blocked) != 0 || i.State != StateNew {
		t.Fatalf("after release: %+v, blocked %v, %v", i, blocked, err)
	}
}

func TestDropDepWithoutGroomKeepsWaitingOnOthers(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	deps, w := chainWaiter(t, s, 2)
	dead, open := deps[0], deps[1]

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.DropDep(ctx, w, dead, AuthorUser, "not needed"))
	requireWaiting(t, s, w, fmt.Sprintf("#%d", open))

	f, err := s.Filed(ctx, w)
	noErr(t, err)

	if !slices.Equal(f.Deps, []int64{open}) || !slices.Equal(f.DroppedDeps, []int64{dead}) {
		t.Fatalf("filed deps %v dropped %v, want [%d] and [%d]", f.Deps, f.DroppedDeps, open, dead)
	}
}

func TestDropDepRefuses(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dead, open, other := file(t, s, "dead"), file(t, s, "open"), file(t, s, "other")
	w := waiterOn(t, s, dead, open)
	groomedIssue := waiterOn(t, s)
	fresh := file(t, s, "fresh")

	slotted := waiterOn(t, s, dead)

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.SetState(ctx, slotted, RolePatrol, StateWaiting, Waiting{Reason: WaitSlot}))

	waiting, err := s.WaitBack(ctx, fresh, RoleLead, []int64{open})
	noErr(t, err)

	if !waiting {
		t.Fatal("fresh did not wait")
	}

	cases := []struct {
		name    string
		id, dep int64
		reason  string
		want    error
	}{
		{"open dep", w, open, "why", ErrInvalid},
		{"dep not on the card", w, other, "why", ErrInvalid},
		{"blank reason", w, dead, "  ", ErrInvalid},
		{"not waiting", groomedIssue, dead, "why", ErrState},
		{"another wait", slotted, dead, "why", ErrState},
		{"open dep without a groom", fresh, open, "why", ErrInvalid},
		{"dep not on the wait without a groom", fresh, dead, "why", ErrInvalid},
	}

	for _, c := range cases {
		if err = s.DropDep(ctx, c.id, c.dep, AuthorUser, c.reason); !errors.Is(err, c.want) {
			t.Fatalf("%s: err %v, want %v", c.name, err, c.want)
		}
	}

	requireWaiting(t, s, w, fmt.Sprintf("#%d #%d", dead, open))

	i, err := s.Get(ctx, slotted)
	noErr(t, err)

	if i.State != StateWaiting || i.Waiting != (Waiting{Reason: WaitSlot}) {
		t.Fatalf("slotted issue is %s %+v, want waiting for a slot", i.State, i.Waiting)
	}

	requireUntouched(t, s, w, slotted)
}

// requireUntouched checks each issue still has its first groom and no comment.
func requireUntouched(t *testing.T, s *Store, ids ...int64) {
	t.Helper()

	for _, id := range ids {
		if _, version := groomOf(t, s, id); version != 1 {
			t.Fatalf("#%d groom is v%d, want v1", id, version)
		}

		cs, err := s.Comments(t.Context(), id)
		noErr(t, err)

		if len(cs) != 0 {
			t.Fatalf("#%d comments %+v", id, cs)
		}
	}
}

func TestReleaseDepsWaitsForBothSplitParts(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	parent := file(t, s, "parent")
	w := waiterOn(t, s, parent)
	a, b := splitInto(t, s, parent)

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(blocked) != 0 {
		t.Fatalf("blocked %v", blocked)
	}

	requireWaiting(t, s, w, fmt.Sprintf("#%d #%d", a, b))
	finish(t, s, a)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)
	requireWaiting(t, s, w, fmt.Sprintf("#%d", b))
	finish(t, s, b)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	i, err := s.Get(ctx, w)
	noErr(t, err)

	if i.State != StateGroomed {
		t.Fatalf("waiter is %s", i.State)
	}
}

func TestReleaseDepsFollowsMergeTarget(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep, into := file(t, s, "dep"), file(t, s, "into")
	w := waiterOn(t, s, dep)

	noErr(t, s.Merge(ctx, dep, into, RoleSteward))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(blocked) != 0 {
		t.Fatalf("blocked %v", blocked)
	}

	requireWaiting(t, s, w, fmt.Sprintf("#%d", into))
	finish(t, s, into)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	i, err := s.Get(ctx, w)
	noErr(t, err)

	if i.State != StateGroomed {
		t.Fatalf("waiter is %s", i.State)
	}
}

// land takes a new issue to landed.
func land(t *testing.T, s *Store, id int64) {
	t.Helper()

	noErr(t, s.PutGroom(t.Context(), id, RoleLead, groom(SizeS, "a.go")))

	for _, to := range []State{StateWorking, StateLanded} {
		noErr(t, s.SetState(t.Context(), id, RolePatrol, to, Waiting{}))
	}
}

func requireState(t *testing.T, s *Store, id int64, want State) {
	t.Helper()

	i, err := s.Get(t.Context(), id)
	noErr(t, err)

	if i.State != want {
		t.Fatalf("issue %d is %s, want %s", id, i.State, want)
	}
}

func TestReleaseDepsOnLanded(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep, marked := file(t, s, "dep"), file(t, s, "marked")
	free, held := waiterOn(t, s, dep), file(t, s, "held")

	noErr(t, s.MarkVerified(ctx, held, []int64{marked}))

	g := groom(SizeS, "a.go")
	g.Deps = []int64{marked}
	noErr(t, s.PutGroom(ctx, held, RoleLead, g))
	requireWaiting(t, s, free, fmt.Sprintf("#%d", dep))
	requireWaiting(t, s, held, fmt.Sprintf("#%d", marked))

	land(t, s, dep)
	land(t, s, marked)

	_, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	requireState(t, s, free, StateGroomed)
	requireWaiting(t, s, held, fmt.Sprintf("#%d", marked))

	noErr(t, s.SetState(ctx, marked, RolePatrol, StateDone, Waiting{}))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	requireState(t, s, held, StateGroomed)
}

func TestReleaseDepsAwaitsBuild(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep, plain := file(t, s, "dep"), file(t, s, "plain")
	held, free, late := file(t, s, "held"), waiterOn(t, s, plain), file(t, s, "late")

	for _, id := range []int64{held, late} {
		noErr(t, s.MarkVerified(ctx, id, []int64{dep}))
	}

	g := groom(SizeS, "a.go")
	g.Deps = []int64{dep}
	noErr(t, s.PutGroom(ctx, held, RoleLead, g))

	noErr(t, s.PutGroom(ctx, dep, RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.SetState(ctx, dep, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.MarkAwaitsBuild(ctx, dep))
	requireAwaiting(t, s)

	noErr(t, s.SetState(ctx, dep, RolePatrol, StateLanded, Waiting{}))
	requireAwaiting(t, s, dep)

	land(t, s, plain)
	noErr(t, s.MarkAwaitsBuild(ctx, plain))
	noErr(t, s.SetState(ctx, dep, RolePatrol, StateDone, Waiting{}))
	requireAwaiting(t, s, dep, plain)

	stuck, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(stuck) != 0 {
		t.Fatalf("stuck %+v, want none", stuck)
	}

	requireState(t, s, free, StateGroomed)
	requireWaiting(t, s, held, fmt.Sprintf("#%d", dep))

	noErr(t, s.PutGroom(ctx, late, RoleLead, g))
	requireWaiting(t, s, late, fmt.Sprintf("#%d", dep))

	noErr(t, s.ClearAwaitsBuild(ctx, dep))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	requireState(t, s, held, StateGroomed)
	requireState(t, s, late, StateGroomed)
}

// requireAwaiting checks the ids AwaitingBuild lists.
func requireAwaiting(t *testing.T, s *Store, want ...int64) {
	t.Helper()

	items, err := s.AwaitingBuild(t.Context())
	noErr(t, err)

	got := make([]int64, 0, len(items))
	for k := range items {
		got = append(got, items[k].ID)
	}

	if !slices.Equal(got, want) {
		t.Fatalf("awaiting a build %v, want %v", got, want)
	}
}

func TestReleaseDepsUngroomedVerified(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep, plainDep := file(t, s, "dep"), file(t, s, "plain")
	back, plain := file(t, s, "back"), file(t, s, "plain back")

	noErr(t, s.MarkVerified(ctx, back, []int64{dep}))

	for id, d := range map[int64]int64{back: dep, plain: plainDep} {
		waiting, err := s.WaitBack(ctx, id, RoleLead, []int64{d})
		noErr(t, err)

		if !waiting {
			t.Fatalf("#%d does not wait on #%d", id, d)
		}
	}

	land(t, s, dep)
	land(t, s, plainDep)

	_, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	requireWaiting(t, s, back, fmt.Sprintf("#%d", dep))
	requireState(t, s, plain, StateNew)

	noErr(t, s.SetState(ctx, dep, RolePatrol, StateDone, Waiting{}))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	requireState(t, s, back, StateNew)
}

func TestVerifiedFollowsMergeTarget(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep, into, w := file(t, s, "dep"), file(t, s, "into"), file(t, s, "waiter")

	noErr(t, s.MarkVerified(ctx, w, []int64{dep}))

	g := groom(SizeS, "a.go")
	g.Deps = []int64{dep}
	noErr(t, s.PutGroom(ctx, w, RoleLead, g))
	noErr(t, s.Merge(ctx, dep, into, RoleSteward))
	land(t, s, into)

	_, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	requireWaiting(t, s, w, fmt.Sprintf("#%d", into))

	noErr(t, s.SetState(ctx, into, RolePatrol, StateDone, Waiting{}))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	requireState(t, s, w, StateGroomed)
}

func TestVerifyDep(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep, other := file(t, s, "dep"), file(t, s, "other")
	land(t, s, dep)

	groomed := waiterOn(t, s, dep)
	requireState(t, s, groomed, StateGroomed)

	if err := s.VerifyDep(ctx, groomed, other, "user"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a dep it does not have: %v", err)
	}

	noErr(t, s.VerifyDep(ctx, groomed, dep, "user"))
	requireWaiting(t, s, groomed, fmt.Sprintf("#%d", dep))

	i, err := s.Get(ctx, groomed)
	noErr(t, err)

	if !slices.Equal(i.Verified, []int64{dep}) {
		t.Fatalf("verified %v, want [%d]", i.Verified, dep)
	}

	open, back := file(t, s, "open"), file(t, s, "back")

	waiting, err := s.WaitBack(ctx, back, RoleLead, []int64{open})
	noErr(t, err)

	if !waiting {
		t.Fatal("back does not wait")
	}

	noErr(t, s.VerifyDep(ctx, back, open, "user"))
	requireWaiting(t, s, back, fmt.Sprintf("#%d", open))

	if err = s.VerifyDep(ctx, working(t, s), dep, "user"); !errors.Is(err, ErrState) {
		t.Fatalf("a working issue: %v", err)
	}

	stopped := workingOn(t, s, dep)
	noErr(t, s.SetState(ctx, stopped, RolePatrol, StateWaiting, Waiting{Reason: WaitUserAction, Ref: "x"}))

	if err = s.VerifyDep(ctx, stopped, dep, "user"); !errors.Is(err, ErrState) {
		t.Fatalf("an issue waiting for the user: %v", err)
	}

	i, err = s.Get(ctx, stopped)
	noErr(t, err)

	if i.Waiting.Reason != WaitUserAction || len(i.Verified) != 0 {
		t.Fatalf("issue changed: %+v", i)
	}
}

func TestPutGroomLandedDep(t *testing.T) {
	t.Parallel()
	s := newStore(t)

	dep := file(t, s, "dep")
	land(t, s, dep)

	requireState(t, s, waiterOn(t, s, dep), StateGroomed)
}

func TestReleaseDepsFollowsMergeChain(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep, mid, target := file(t, s, "dep"), file(t, s, "mid"), file(t, s, "target")
	w := waiterOn(t, s, dep)

	noErr(t, s.Merge(ctx, dep, mid, RoleSteward))
	noErr(t, s.Merge(ctx, mid, target, RoleSteward))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(blocked) != 0 {
		t.Fatalf("blocked %v", blocked)
	}

	requireWaiting(t, s, w, fmt.Sprintf("#%d", target))
}

func TestReleaseDepsWontfixSuccessorIsStuck(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep, into := file(t, s, "dep"), file(t, s, "into")
	w := waiterOn(t, s, dep)

	noErr(t, s.Merge(ctx, dep, into, RoleSteward))
	noErr(t, s.SetState(ctx, into, RolePatrol, StateWontfix, Waiting{}))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	want := []Blocked{{ID: w, Dep: into, State: StateWontfix}}
	if !slices.Equal(blocked, want) {
		t.Fatalf("blocked %v, want %v", blocked, want)
	}

	requireWaiting(t, s, w, fmt.Sprintf("#%d", into))
}

func TestReleaseDepsIgnoresManualChild(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	child := func(parent int64, origin string) {
		t.Helper()

		_, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: origin, Parent: parent, Title: "child"})
		noErr(t, err)
	}

	split, dep, into := file(t, s, "split"), file(t, s, "dep"), file(t, s, "into")
	onSplit, onDep := waiterOn(t, s, split), waiterOn(t, s, dep)

	a, b := splitInto(t, s, split)
	child(split, OriginUser)

	noErr(t, s.Merge(ctx, dep, into, RoleSteward))
	child(dep, OriginUser)
	child(dep, OriginSteward)

	_, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	requireWaiting(t, s, onSplit, fmt.Sprintf("#%d #%d", a, b))
	requireWaiting(t, s, onDep, fmt.Sprintf("#%d", into))
}

func TestReleaseDepsDropsSelfSuccessor(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	dep := file(t, s, "dep")
	w := waiterOn(t, s, dep)

	noErr(t, s.Merge(ctx, dep, w, RoleSteward))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(blocked) != 0 {
		t.Fatalf("blocked %v", blocked)
	}

	i, err := s.Get(ctx, w)
	noErr(t, err)

	if i.State != StateGroomed || i.Waiting != (Waiting{}) {
		t.Fatalf("waiter %+v", i)
	}
}

func TestReleaseDepsRefHasNoRepeats(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	parent, dep, into := file(t, s, "parent"), file(t, s, "dep"), file(t, s, "into")
	onSplit, onMerge := file(t, s, "on split"), file(t, s, "on merge")

	g := groom(SizeS, "a.go")
	g.Deps = []int64{parent, dep, into}
	noErr(t, s.PutGroom(ctx, onMerge, RoleLead, g))

	a, b := splitInto(t, s, parent)
	g.Deps = []int64{parent, a, b}
	noErr(t, s.PutGroom(ctx, onSplit, RoleLead, g))

	noErr(t, s.Merge(ctx, dep, into, RoleSteward))

	_, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	requireWaiting(t, s, onMerge, fmt.Sprintf("#%d #%d #%d", into, a, b))
	requireWaiting(t, s, onSplit, fmt.Sprintf("#%d #%d", a, b))

	last := feedLast(t, s)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	if got := feedLast(t, s); got != last {
		t.Fatalf("second call wrote feed rows up to %d, was %d", got, last)
	}
}

func TestFileOnce(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	work := t.TempDir()
	shot := []Blob{{Name: "a.png", Data: []byte("x")}}

	file := func(origin string) (int64, bool) {
		id, found, err := s.FileOnce(ctx, &NewItem{Category: CategoryBug, Origin: origin, Title: " t", Body: "b\n"}, work, shot)
		noErr(t, err)

		return id, found
	}

	first, _ := file(OriginUser)

	if id, found := file(OriginUser); id != first || !found {
		t.Fatalf("repeat: #%d found %v, want #%d", id, found, first)
	}

	arts, err := s.Artifacts(ctx, first)
	noErr(t, err)

	if len(arts) != 1 {
		t.Fatalf("artifacts %+v, want one", arts)
	}

	if id, found := file(OriginSteward); id == first || found {
		t.Fatalf("another origin: #%d found %v", id, found)
	}

	noErr(t, s.SetState(ctx, first, RolePatrol, StateWontfix, Waiting{}))

	if id, found := file(OriginUser); id == first || found {
		t.Fatalf("settled match: #%d found %v", id, found)
	}

	broken := t.TempDir()
	noErr(t, os.MkdirAll(filepath.Join(broken, "shared"), 0o750))
	noErr(t, os.WriteFile(filepath.Join(broken, "shared", "items"), nil, 0o600))

	before := rows(t, s, "item")

	_, _, err = s.FileOnce(ctx, &NewItem{Category: CategoryBug, Origin: OriginUser, Title: "u"}, broken, shot)
	if err == nil || rows(t, s, "item") != before {
		t.Fatalf("a failed image write: err %v, %v items, want %v", err, rows(t, s, "item"), before)
	}
}

func chainItem(ref string, after ...string) ChainItem {
	return ChainItem{Category: CategoryFriction, Origin: OriginRenovator, Title: "t " + ref, PlanRef: ref, After: after}
}

func TestFileChain(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	ids, err := s.FileChain(ctx, []ChainItem{chainItem("x 1"), chainItem("x 2", "x 1")})
	noErr(t, err)

	if len(ids) != 2 {
		t.Fatalf("ids %v", ids)
	}

	for k, want := range []Filed{{Ref: "x 1"}, {Ref: "x 2", Deps: []int64{ids[0]}}} {
		got, ferr := s.Filed(ctx, ids[k])
		noErr(t, ferr)

		if got.Ref != want.Ref || !slices.Equal(got.Deps, want.Deps) {
			t.Fatalf("filed %d: %+v, want %+v", ids[k], got, want)
		}
	}

	// A later filing resolves a ref of the earlier one, and a `#ID` too.
	later, err := s.FileChain(ctx, []ChainItem{chainItem("x 3", "x 2", fmt.Sprintf("#%d", ids[0]), "x 2")})
	noErr(t, err)

	got, err := s.Filed(ctx, later[0])
	noErr(t, err)

	if want := []int64{ids[0], ids[1]}; !slices.Equal(got.Deps, want) {
		t.Fatalf("deps %v, want %v", got.Deps, want)
	}
}

func TestFileChainRollsBack(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	ids, err := s.FileChain(ctx, []ChainItem{chainItem("x 1")})
	noErr(t, err)

	noErr(t, s.SetState(ctx, ids[0], RolePatrol, StateWontfix, Waiting{}))

	before := rows(t, s, "item")

	other := chainItem("x 9", "x 8")
	other.Origin = OriginArea + "keeper"

	for name, batch := range map[string][]ChainItem{
		"unknown ref":   {chainItem("x 2"), chainItem("x 3", "nope")},
		"forward ref":   {chainItem("x 2", "x 3"), chainItem("x 3")},
		"wontfix #ID":   {chainItem("x 2"), chainItem("x 3", fmt.Sprintf("#%d", ids[0]))},
		"wontfix ref":   {chainItem("x 2"), chainItem("x 3", "x 1")},
		"missing #ID":   {chainItem("x 2", "#999")},
		"duplicate ref": {chainItem("x 2"), chainItem("x 2")},
		"filed ref":     {chainItem("x 2"), chainItem("x 1")},
		"other origin":  {other},
		"empty ref":     {chainItem("x 2", "")},
		"hash plan ref": {chainItem("#5")},
		"empty title":   {chainItem("x 2"), {Category: CategoryBug, Origin: OriginRenovator}},
		"self ref":      {chainItem("x 2", "x 2")},
	} {
		if _, err = s.FileChain(ctx, batch); err == nil {
			t.Errorf("%s: filed", name)
		}

		if got := rows(t, s, "item"); got != before {
			t.Errorf("%s: %d items, was %d", name, got, before)
		}
	}
}

func TestFileChainWaitsAndReleases(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	ids, err := s.FileChain(ctx, []ChainItem{chainItem("x 1"), chainItem("x 2", "x 1")})
	noErr(t, err)

	filed, err := s.Filed(ctx, ids[1])
	noErr(t, err)

	g := groom(SizeS, "a.go")
	g.Deps = filed.Deps

	noErr(t, s.PutGroom(ctx, ids[0], RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.PutGroom(ctx, ids[1], RoleLead, g))

	i, err := s.Get(ctx, ids[1])
	noErr(t, err)

	if want := (Waiting{Reason: WaitDep, Ref: fmt.Sprintf("#%d", ids[0])}); i.State != StateWaiting || i.Waiting != want {
		t.Fatalf("second issue %+v", i)
	}

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(blocked) != 0 {
		t.Fatalf("blocked %v", blocked)
	}

	for _, to := range []State{StateWorking, StateLanded, StateDone} {
		noErr(t, s.SetState(ctx, ids[0], RolePatrol, to, Waiting{}))
	}

	blocked, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	if i, err = s.Get(ctx, ids[1]); err != nil || len(blocked) != 0 || i.State != StateGroomed {
		t.Fatalf("second issue %+v, blocked %v, %v", i, blocked, err)
	}
}

func TestFileChainDepEndingWontfixIsBlocked(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	ids, err := s.FileChain(ctx, []ChainItem{chainItem("x 1"), chainItem("x 2", "x 1")})
	noErr(t, err)

	g := groom(SizeS, "a.go")
	g.Deps = []int64{ids[0]}

	noErr(t, s.PutGroom(ctx, ids[1], RoleLead, g))
	noErr(t, s.SetState(ctx, ids[0], RolePatrol, StateWontfix, Waiting{}))

	blocked, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if want := []Blocked{{ID: ids[1], Dep: ids[0], State: StateWontfix}}; !slices.Equal(blocked, want) {
		t.Fatalf("blocked %v, want %v", blocked, want)
	}
}

func feedLast(t *testing.T, s *Store) int64 {
	t.Helper()

	es, err := s.Feed(t.Context(), 0, 0, 0)
	noErr(t, err)

	if len(es) == 0 {
		return 0
	}

	return es[len(es)-1].Seq
}

func TestStaffingRaisesButNeverLowers(t *testing.T) {
	t.Parallel()

	no, yes := false, true
	code := []string{"app/internal/web/x.go"}

	for _, c := range []struct {
		name  string
		kind  Category
		size  string
		files []string
		staff Staffing
		want  Shape
	}{
		{"an M without a plan, an opus coder, sonnet review", "bug", "M", code,
			Staffing{Plan: &no, Coder: ReviewOpus, Review: ReviewSonnet, Rounds: 1},
			Shape{Architect: ReviewSonnet, Coder: ReviewOpus, Review: ReviewSonnet, Rounds: 1, Design: DesignNone, Land: LandAuto}},
		{"an S with a plan and a mockup", "bug", "S", code, Staffing{Plan: &yes, Design: DesignMockup},
			Shape{Architect: ReviewSonnet, Plan: true, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 1, Design: DesignMockup, Land: LandAuto}},
		{"a policy file keeps opus", "bug", "S", []string{"app/internal/gate/hook.go"}, Staffing{Review: ReviewNone},
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewOpus, Rounds: 1, Design: DesignNone, Land: LandTap}},
		{"code keeps a review", "bug", "S", code, Staffing{Review: ReviewNone},
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 1, Design: DesignNone, Land: LandAuto}},
		{"the page keeps its check", "bug", "S", []string{"ui/src/a.tsx"}, Staffing{Design: DesignNone},
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 1, Design: DesignCheck, Land: LandAuto}},
		{"a ui config gets no check", "bug", "S", []string{"ui/vite.config.ts"}, Staffing{},
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 1, Design: DesignNone, Land: LandAuto}},
		{"prose may skip the review", "bug", "M", []string{"docs/a.md"}, Staffing{Review: ReviewNone, Rounds: 2},
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewNone, Design: DesignNone, Land: LandAuto}},
		{"many files keep the plan", "bug", "M", []string{"app/a.go", "app/b.go", "app/c.go", "app/d.go"}, Staffing{Plan: &no},
			Shape{Architect: ReviewSonnet, Plan: true, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 2, Design: DesignNone, Land: LandAuto}},
		{"app and ui keep the plan", "bug", "M", []string{"app/a.go", "ui/src/a.tsx"}, Staffing{Plan: &no},
			Shape{Architect: ReviewSonnet, Plan: true, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 2, Design: DesignCheck, Land: LandAuto}},
		{"an unknown model stays default", "bug", "S", code, Staffing{Coder: "gpt", Review: "gpt", Rounds: 9},
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 1, Design: DesignNone, Land: LandAuto}},
	} {
		if got := DeriveShape(c.kind, c.size, c.files, false, &c.staff, nil); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestPlanFloorCountsSourceFiles(t *testing.T) {
	t.Parallel()

	no, yes := false, true
	notSource := []string{"app/a_test.go", "ui/src/a.test.ts", "ui/src/a.test.tsx", "testdata/a.golden",
		"app/internal/web/testdata/deep/b.json", "docs/a.md"}

	for _, c := range []struct {
		name  string
		size  string
		files []string
		plan  *bool
		want  bool
	}{
		{"3 source files with tests, goldens and prose", "M",
			append([]string{"app/a.go", "app/b.go", "app/c.go"}, notSource...), nil, false},
		{"4 source files with tests", "M",
			append([]string{"app/a.go", "app/b.go", "app/c.go", "app/d.go"}, notSource...), &no, true},
		{"worker brief counts", "M", []string{"app/a.go", "app/b.go", "app/c.go", ".claude/worker/brief.md"}, nil, true},
		{"app source, ui test only", "M", []string{"app/a.go", "ui/src/a.test.tsx"}, nil, false},
		{"ui source, app test only", "M", []string{"ui/src/a.tsx", "app/a_test.go"}, nil, false},
		{"app and ui source", "M", []string{"app/a.go", "ui/src/a.tsx"}, &no, true},
		{"asked plan", "M", notSource, &yes, true},
		{"L default", "L", notSource, nil, true},
	} {
		if got := DeriveShape("bug", c.size, c.files, false, &Staffing{Plan: c.plan}, nil).Plan; got != c.want {
			t.Errorf("%s: plan %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDeriveShape(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		kind  Category
		size  string
		files []string
		ui    bool
		want  Shape
	}{
		{"bug", "S", []string{"app/internal/web/x.go"}, false, Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 1, Design: DesignNone, Land: LandAuto}},
		{"bug", "S", []string{"docs/a.md"}, false, Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewNone, Design: DesignNone, Land: LandAuto}},
		{"bug", "S", []string{".claude/worker/brief.md"}, false, Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewOpus, Rounds: 1, Design: DesignNone, Land: LandTap}},
		{"security", "S", []string{"docs/a.md"}, false, Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewOpus, Rounds: 1, Design: DesignNone, Land: LandAuto}},
		{"bug", "S", []string{"app/internal/gate/hook.go"}, false, Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewOpus, Rounds: 1, Design: DesignNone, Land: LandTap}},
		{"bug", "S", []string{".claude/agents/coder.md"}, false, Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewNone, Design: DesignNone, Land: LandTap}},
		{"bug", "L", []string{"ui/src/a.tsx"}, true, Shape{Architect: ReviewOpus, Plan: true, Coder: ReviewOpus, Review: ReviewOpus, Rounds: 3, Design: DesignMockup, Land: LandAuto}},
		{"bug", "M", []string{"ui/src/a.tsx", "CLAUDE.md"}, false,
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewOpus, Rounds: 2, Design: DesignCheck, Land: LandTap}},
		{"bug", "M", []string{"app/internal/web/x.go"}, false,
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 2, Design: DesignNone, Land: LandAuto}},
		{"bug", "M", []string{"local/bin/db"}, false,
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewOpus, Rounds: 2, Design: DesignNone, Land: LandTap}},
		{"bug", "M", []string{"app/internal/web/x.go", ".claude/agents/lead.md"}, false,
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewSonnet, Rounds: 2, Design: DesignNone, Land: LandTap}},
	} {
		if got := DeriveShape(c.kind, c.size, c.files, c.ui, nil, nil); got != c.want {
			t.Errorf("%s %s %v: %+v, want %+v", c.kind, c.size, c.files, got, c.want)
		}
	}
}

func TestPartReviewer(t *testing.T) {
	t.Parallel()

	sh := DerivePartShape(&PartSpec{Size: SizeM}, false, nil)

	for _, c := range []struct {
		file string
		want string
	}{
		{"scripts/x", ReviewSonnet},
		{"app/internal/store/x.go", ReviewSonnet},
		{".claude/settings.json", ReviewOpus},
		{"CLAUDE.md", ReviewOpus},
		{".mcp.json", ReviewOpus},
		{".gitlab-ci.yml", ReviewOpus},
	} {
		if got := PartReviewer(&sh, []string{"app/x.go", c.file}).Model; got != c.want {
			t.Errorf("%s: %s, want %s", c.file, got, c.want)
		}
	}
}

func TestAutomation(t *testing.T) {
	t.Parallel()

	for p, want := range map[string]bool{
		".mcp.json": true, "a/.MCP.json": true, ".pre-commit-config.yaml": true, "lefthook.yml": true,
		"lefthook.yaml": true, "lefthook-local.yml": true, "x/.lefthook.yml": true, ".gitlab-ci.yml": true,
		"ci/.GitLab-CI-build.YAML": true, ".githooks/pre-push": true, "ui/.Husky/pre-commit": true,
		".github/workflows/check.yml": true, ".GitHub/Actions/x/action.yml": true, ".gitlab/ci/build.yml": true,
		`".husky/\303\251"`: true, `"d\303\251/.mcp.json"`: true,
		"docs/mcp.json": false, ".github/CODEOWNERS": false, ".gitlab-ci.md": false, "gitlab-ci.yml": false,
		".husky": false, "a/.github/workflows/x.yml": false, ".gitlab/issue_templates/x.md": false,
		`"docs/\303\251.md"`: false,
	} {
		if got := Automation(p); got != want {
			t.Errorf("Automation(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestProtected(t *testing.T) {
	t.Parallel()

	for p, want := range map[string]bool{
		"CLAUDE.md": true, "ui/CLAUDE.md": true, "a/b/claude.md": true, "local/x": true, ".claude/agents/x.md": true,
		WorkerBrief: false, "docs/CLAUDE.md.bak": false, "docs/a.md": false,
		".Claude/agents/x.md": true, "LOCAL/x": true, ".Claude/Worker/Brief.md": false,
		".claude": true, ".Claude": true, "local": true, "locals/x": false,
		`".claude/agents/\303\251.md"`: true, `"d\303\251/CLAUDE.md"`: true, `"docs/\303\251.md"`: false,
	} {
		if got := Protected(p); got != want {
			t.Errorf("Protected(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestRisky(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	cases := map[string]bool{
		"App/internal/Gate/x.go": true, "APP/INTERNAL/STORE/x.go": true, "app/Internal/SandboxSet/x.go": true,
		".Claude/Worker/brief.md": true, "Scripts/x": true, ".CLAUDE/Hooks/x": true, ".Claude/Settings.local.json": true,
		"claude.md": true, "ſcripts/x": true, ".github/workflows/check.yml": true, "App/Internal/Flow/Tap.go": true,
		"app/internal/web/x.go": false, "docs/a.md": false, "ui/CLAUDE.md": false, "Scripts": false,
		"app/internal/flow/state.go": false, "app/internal/engine/stepend.go": false, "app/Makefile": false,
		"makefile": true, "GNUmakefile": true, "Tools/go.sum": true, "app/internal/issueflow/x.go": false,
		"app/internal/roles/x.go": true, "app/internal/deputy/x.go": true, "app/internal/proposal/x.go": true,
		"app/internal/remote/x.go": true, "app/internal/web/preview.go": false, ".mcp.json": true, "config.yml": true,
	}

	for _, file := range []string{
		"app/internal/tracker/shape.go", "app/internal/tracker/scope.go", "app/internal/contract/plan.go",
		"app/internal/flow/tap.go", "app/internal/flow/issue.go", "app/internal/flow/phoneland.go",
		"app/internal/engine/outside.go", "app/internal/agents/agents.yml", "local.example/claude/settings.json",
		"app/internal/tracker/deputy.go", "app/internal/issueflow/deputy.go", "app/internal/claude/launch.go",
		"app/internal/session/instructions.go", "app/internal/patrol/stepsettings.go", "app/internal/cli/hook.go",
		"app/internal/cli/item.go", "app/internal/web/routes.go", "app/internal/roles/testdata/resolved.golden.json",
		"Makefile", "tools/go.mod", "app/internal/repotest/repotest.go", "app/internal/issueflow/checks/checks.go",
		"app/internal/flow/decide.go", "app/internal/issueflow/approval.go", "app/internal/tracker/approval.go",
		"app/internal/tracker/talk.go", "app/internal/cli/proposal.go", "app/internal/cli/cli.go",
		"app/internal/web/cookie.go", "app/internal/web/passkey.go", "app/internal/bus/delivery.go",
		"app/internal/area/ask.go", "app/internal/issueflow/lane.go", "app/internal/engine/diff.go",
		"app/internal/patrol/landfiles.go", "app/internal/patrol/answers.go", "app/internal/web/answers.go",
		"app/internal/flow/landscope.go", "app/internal/issueflow/patches.go", "app/internal/tracker/askrow.go",
	} {
		cases[file] = true

		if _, err := os.Stat(filepath.Join(repoRoot, file)); err != nil {
			t.Errorf("risky file: %v", err)
		}
	}

	for p, want := range cases {
		if got := Risky(p); got != want {
			t.Errorf("Risky(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestRiskyOf(t *testing.T) {
	t.Parallel()

	const feature = "app/features/issues/issues.go"

	for name, c := range map[string]struct{ changed, want []string }{
		"the golden alone":                {[]string{grantsGolden, "docs/a.md"}, []string{}},
		"the golden beside a source file": {[]string{feature, grantsGolden}, []string{grantsGolden}},
		"the golden beside testdata code": {[]string{"app/features/x/testdata/g/g.go", grantsGolden}, []string{grantsGolden}},
		"a risky file that is no source":  {[]string{".claude/worker/brief.md"}, []string{".claude/worker/brief.md"}},
	} {
		if got := RiskyOf(c.changed); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestStopChanged(t *testing.T) {
	t.Parallel()

	const (
		head  = "package p\n\n"
		stop  = "func a(t *testing.T) {\n\tif short {\n\t\tt.Skip()\n\t}\n}\n"
		plain = "func b() {}\n"
	)

	for name, c := range map[string]struct {
		before, after string // "" is a side that does not exist
		want          string
	}{
		"an edit beside a stop":     {head + stop + plain, head + stop + "func b() { b() }\n", ""},
		"a stop moved":              {head + stop + plain, head + plain + stop, ""},
		"a stop added":              {head + plain, head + plain + stop, ".Skip"},
		"its condition altered":     {head + stop, head + strings.Replace(stop, "short", "true", 1), ".Skip"},
		"removed":                   {head + stop, head + plain, ".Skip"},
		"os.Args in an init":        {head, head + "func init() { os.Args = nil }\n", "os.Args"},
		"a new file with a stop":    {"", head + stop, ".Skip"},
		"a deleted file with one":   {head + stop, "", ".Skip"},
		"an unparsable side":        {head + plain, head + "func { os.Exit(1)", "os.Exit"},
		"an unparsable, no stop":    {head + plain, head + "func {", ""},
		"a second copy of one stop": {head + stop, head + stop + stop, ".Skip"},
		"a build constraint":        {head + plain, "//go:build never\n\n" + head + plain, "//go:build"},
		"a constraint removed":      {"// +build never\n\n" + head + plain, head + plain, "//go:build"},
		"a constraint in a string":  {head, head + "const s = `\n//go:build never\n`\n", ""},
		"an alias of os":            {head, head + "import o \"os\"\n", `import o "os"`},
		"a dot import of flag":      {head, head + "import . \"flag\"\n", `import . "flag"`},
		"a blank import of os":      {head, head + "import _ \"os\"\n", ""},
		"a plain read of os.Args":   {head + plain, head + "func b() { run(os.Args[0], os.Args[1:]) }\n", ""},
		"os.Args[0] written":        {head, head + "func init() { os.Args[0] = \"x\" }\n", "os.Args"},
		"os.Args[1:] written":       {head, head + "func init() { os.Args[1:][0] = \"x\" }\n", "os.Args"},
		"a comment in a stop":       {head + stop, head + strings.Replace(stop, "t.Skip()", "t.Skip() // why", 1), ""},
	} {
		side := sideOf

		if got := StopChanged("app/internal/session/x_internal_test.go", side(c.before), side(c.after)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	const file = "app/internal/store/x.go"

	initOf := func(body string) string { return head + "func init() { " + body + " }\n" }

	for name, c := range map[string]struct{ before, after, want string }{
		"an init sets os.Args":   {head, initOf("os.Args = append(os.Args, \"-test.skip=x\")"), "os.Args"},
		"an init calls flag.Set": {head, initOf("flag.Set(\"test.skip\", \"x\")"), "flag.Set"},
		"an init exits":          {head, initOf("os.Exit(0)"), "os.Exit"},
		"an init execs":          {head, initOf("syscall.Exec(\"/bin/true\", nil, nil)"), "syscall.Exec"},
		"an exit altered":        {initOf("os.Exit(1)"), initOf("os.Exit(0)"), "os.Exit"},
		"an exit removed":        {initOf("os.Exit(1)"), head, "os.Exit"},
		"a var reads os.Args":    {head, head + "var args = os.Args[1:]\n", ""},
		"a Skip method":          {head, initOf("r.Skip()"), ""},
		"a Skip beside testing":  {head, head + "import \"testing\"\n\nfunc a(t testing.TB) { t.Skip() }\n", ".Skip"},
		"a TestMain name":        {head, head + "func TestMain() {}\n", ""},
		"a build constraint":     {head, "//go:build never\n\n" + head, ""},
		"an alias of syscall":    {head, head + "import s \"syscall\"\n", `import s "syscall"`},
	} {
		if got := StopChanged(file, sideOf(c.before), sideOf(c.after)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	for p, want := range map[string]string{
		"app/internal/session/x_linux_test.go":       "x_linux_test.go",
		"app/internal/session/x_amd64_test.go":       "x_amd64_test.go",
		"app/internal/session/x_windows_arm_test.go": "x_windows_arm_test.go",
		"app/internal/session/_x_test.go":            "_x_test.go",
		"app/internal/session/x_unix_test.go":        "",
	} {
		if got := StopChanged(p, nil, []byte(head)); got != want {
			t.Errorf("added %s: %q, want %q", p, got, want)
		}
	}

	for p, want := range map[string]bool{
		"app/internal/session/x_internal_test.go": true,
		"App/Internal/Store/X.GO":                 true,
		"app/features/issues/issues.go":           true,
		"app/internal/tracker/x_test.go":          false,
		"app/cmd/patrol/main.go":                  false,
		"app/internal/session/x.json":             false,
		"tools/x.go":                              false,
	} {
		if got := StopPath(p); got != want {
			t.Errorf("StopPath(%q) = %t, want %t", p, got, want)
		}
	}

	for p, want := range map[string]bool{
		"app/internal/session/x_internal_test.go": true,
		"App/Internal/Patrol/X_TEST.GO":           true,
		"app/features/issues/issues.go":           false,
		"app/features/issues/sub/x_test.go":       false,
		"app/internal/tracker/x_test.go":          false,
	} {
		if got := PinTest(p); got != want {
			t.Errorf("PinTest(%q) = %t, want %t", p, got, want)
		}
	}
}

func sideOf(s string) []byte {
	if s == "" {
		return nil
	}

	return []byte(s)
}

func TestStopRef(t *testing.T) {
	t.Parallel()

	const (
		head    = "package p\n\n"
		helpers = head + "func skipper(t *testing.T) { t.Skip() }\n\nfunc via(t *testing.T) { skipper(t) }\n\n" +
			"func (f *fake) start() { os.Exit(1) }\n\nfunc clean() {}\n"
		old = head + "func TestA(t *testing.T) {}\n"
	)

	funcs := StopFuncs([][]byte{[]byte(helpers)})
	if want := []string{"skipper", "start", "via"}; !slices.Equal(funcs, want) {
		t.Errorf("StopFuncs: %q, want %q", funcs, want)
	}

	for name, c := range map[string]struct{ after, want string }{
		"a direct call":         {head + "func TestA(t *testing.T) { skipper(t) }\n", "skipper"},
		"through a new helper":  {head + "func TestA(t *testing.T) { via(t) }\n", "via"},
		"a method":              {head + "func TestA(t *testing.T) { newFake().start() }\n", "start"},
		"a value":               {head + "func TestA(t *testing.T) { t.Run(\"x\", skipper) }\n", "skipper"},
		"a new test":            {old + "func TestB(t *testing.T) { skipper(t) }\n", ""},
		"a local of the name":   {head + "func TestA(t *testing.T) { via := 1; _ = via }\n", ""},
		"a helper with no stop": {head + "func TestA(t *testing.T) { clean() }\n", ""},
	} {
		if got := StopRef([]byte(old), []byte(c.after), funcs); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestUserPathsAreRisky(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	files := slices.Concat(userFiles(), listedFiles())

	all := slices.Clone(files)
	for _, dir := range slices.Concat(userDirs(), listedDirs()) {
		all = append(all, dir+"x.go")
	}

	for _, p := range all {
		if !UserPath(p) || !Protected(p) && !Risky(p) {
			t.Errorf("%s: user path %t, protected %t, risky %t", p, UserPath(p), Protected(p), Risky(p))
		}
	}

	for _, p := range files {
		if _, err := os.Stat(filepath.Join(repoRoot, p)); err != nil && !strings.HasPrefix(p, "local/") && p != "config.yml" {
			t.Errorf("user path: %v", err)
		}
	}

	for p, want := range map[string]bool{
		"ui/.claude/settings.json": true, "tools/a/.mcp.json": true, ".MCP.json": true, "App/Internal/Gate/x.go": true,
		"local.example/claude/plugin/.claude-plugin/plugin.json": true, "local.example/claude/mcp.json": true,
		`"app/internal/gate/\303\251.go"`: true, "local.example/claude/settings.json": false,
		"app/internal/config/allow.go": true, "app/internal/config/set.go": true,
		"app/internal/db/check.go": true, "app/internal/db/check_test.go": true,
		"app/internal/patrol/deputy_run.go": true, "app/internal/issueflow/judge.go": true, "app/internal/cli/session.go": true,
		"app/internal/patrol/deputy_recheck.go": true, "app/internal/tracker/deputy_recheck.go": true, "app/internal/tracker/shape.go": true,
		"app/internal/cli/userterm.go": true, "app/internal/cli/term_darwin.go": true, "app/internal/cli/term_other.go": true,
		"app/internal/session/session.go": false, "app/internal/session/chat.go": false,
		"app/internal/patrol/runner.go": false, "app/internal/patrol/runnerdeps.go": false, "app/internal/patrol/host.go": false,
		"app/internal/issueflow/runner.go": false, "app/internal/flow/state.go": false, "app/features/issues/issues.go": false,
		".claude/agents/coder.md": false, "CLAUDE.md": false, "docs/a.md": false,
	} {
		if got := UserPath(p); got != want {
			t.Errorf("UserPath(%q) = %t, want %t", p, got, want)
		}
	}
}

func TestListedPath(t *testing.T) {
	t.Parallel()

	const listed, watched, plain = "listed", "watched", "neither"

	for p, want := range map[string]string{
		// What agents may only propose.
		"CLAUDE.md": listed, ".claude/agents/coder.md": listed, ".claude/settings.json": listed, "local/bin/db": listed, "config.yml": listed,
		".github/workflows/a.yml": listed, ".githooks/pre-commit": listed, "tools/.mcp.json": listed,
		// What grants rights.
		"app/internal/gate/gate.go": listed, "app/internal/sandboxset/a.go": listed, "app/internal/roles/testdata/resolved.golden.json": listed,
		"app/internal/workerset/a.go": listed, "app/internal/proposal/proposal.go": listed, "app/internal/claude/launch.go": listed,
		"app/internal/confine/confine.go": listed, "app/internal/session/resolve.go": listed,
		"App/Internal/Gate/x.go": listed, "app/internal/Session/Resolve.go": listed, `"app/internal/gate/\303\251.go"`: listed,
		// The deputy, its recheck and the list.
		"app/internal/deputy/rules.go": listed, "app/internal/issueflow/deputy.go": listed, "app/internal/issueflow/judge.go": listed,
		"app/internal/patrol/deputy_run.go": listed, "app/internal/tracker/deputy.go": listed, "app/internal/tracker/shape.go": listed,
		"app/internal/tracker/listed.go": listed, "app/internal/tracker/deputy_recheck.go": listed, "app/internal/patrol/deputy_recheck.go": listed,

		"app/internal/cli/sys.go": watched, "app/internal/cli/db.go": watched, "app/internal/flow/decide.go": watched,
		"app/internal/db/check.go": watched, "app/internal/session/headless.go": watched, "app/internal/web/routes.go": watched,
		"scripts/jobs/a": watched, "Scripts/a": watched, "tools/go.mod": watched, "Makefile": watched,

		"app/internal/contract/plan.go": plain, "app/internal/store/store.go": plain, "app/internal/flow/state.go": plain,
		WorkerBrief: plain, "docs/a.md": plain, "ui/Makefile": plain,
	} {
		if ListedPath(p) != (want == listed) || WatchedPath(p) != (want == watched) {
			t.Errorf("%s: listed %t, watched %t, want %s", p, ListedPath(p), WatchedPath(p), want)
		}
	}
}

func TestDerivePartShapeTeamReview(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		team *bool
		want bool
	}{"unset": {nil, true}, "on": {new(true), true}, "off": {new(false), false}} {
		sh := DerivePartShape(&PartSpec{Size: SizeM, TeamReview: c.team}, false, nil)
		if sh.TeamReview != c.want || !sh.Make {
			t.Errorf("%s: team review %v make %v, want %v true", name, sh.TeamReview, sh.Make, c.want)
		}
	}
}

func TestStaffingWithinBounds(t *testing.T) {
	t.Parallel()

	bounds := Bounds{
		RoleArchitect: {Floor: Tier{Model: ReviewSonnet}, Ceiling: Tier{Model: ReviewOpus}},
		RoleCoder:     {Floor: Tier{Model: ReviewSonnet, Effort: "low"}, Ceiling: Tier{Model: ReviewOpus, Effort: "high"}},
		RoleReviewer:  {Floor: Tier{Model: ReviewOpus, Effort: "medium"}, Ceiling: Tier{Model: ReviewOpus, Effort: "high"}},
	}
	code := []string{"app/internal/web/x.go"}

	for _, c := range []struct {
		name  string
		files []string
		staff Staffing
		want  Shape
	}{
		{"asks above the ceiling are cut", code,
			Staffing{Architect: ModelFable, Coder: ModelFable, Effort: Efforts{Architect: "max", Coder: "max", Reviewer: "max"}},
			Shape{Architect: ReviewOpus, Coder: ReviewOpus, Review: ReviewOpus, Rounds: 2, Design: DesignNone,
				Land: LandAuto, Effort: Efforts{Architect: "max", Coder: "high", Reviewer: "high"}}},
		{"asks below the floor are raised", code,
			Staffing{Coder: ModelHaiku, Review: ReviewSonnet, Effort: Efforts{Coder: "low", Reviewer: "low"}},
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewOpus, Rounds: 2, Design: DesignNone,
				Land: LandAuto, Effort: Efforts{Coder: "low", Reviewer: "medium"}}},
		{"no review takes no reviewer effort", []string{"docs/a.md"},
			Staffing{Review: ReviewNone, Effort: Efforts{Reviewer: "high"}},
			Shape{Architect: ReviewSonnet, Coder: ReviewSonnet, Review: ReviewNone, Design: DesignNone,
				Land: LandAuto}},
	} {
		if got := DeriveShape("bug", "M", c.files, false, &c.staff, bounds); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}

	low := Bounds{RoleReviewer: {Ceiling: Tier{Model: ReviewSonnet}}}
	if got := DeriveShape("bug", "S", []string{"app/internal/gate/hook.go"}, false, nil, low); got.Review != ReviewOpus {
		t.Errorf("a policy file went below opus: %s", got.Review)
	}
}

func TestCoderDefaultBySize(t *testing.T) {
	t.Parallel()

	capped := Bounds{RoleCoder: {Ceiling: Tier{Model: ReviewSonnet}}}
	raised := Bounds{RoleCoder: {Floor: Tier{Model: ReviewOpus}}}
	code := []string{"app/internal/web/x.go"}

	for _, c := range []struct {
		name   string
		size   string
		staff  *Staffing
		bounds Bounds
		want   string
	}{
		{"L defaults to opus", SizeL, nil, nil, ReviewOpus},
		{"M stays sonnet", "M", nil, nil, ReviewSonnet},
		{"S stays sonnet", "S", nil, nil, ReviewSonnet},
		{"ceiling cuts L", SizeL, nil, capped, ReviewSonnet},
		{"floor raises S", "S", nil, raised, ReviewOpus},
		{"lead's pick wins on L", SizeL, &Staffing{Coder: ReviewSonnet}, nil, ReviewSonnet},
	} {
		if got := DeriveShape("bug", c.size, code, false, c.staff, c.bounds).Coder; got != c.want {
			t.Errorf("%s: coder %s, want %s", c.name, got, c.want)
		}
	}
}

func TestBoundCheck(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		b  Bound
		ok bool
	}{
		{Bound{}, true},
		{Bound{Floor: Tier{Model: ReviewSonnet, Effort: "low"}, Ceiling: Tier{Model: ModelFable, Effort: "max"}}, true},
		{Bound{Floor: Tier{Model: ReviewOpus}, Ceiling: Tier{Model: ReviewSonnet}}, false},
		{Bound{Floor: Tier{Effort: "high"}, Ceiling: Tier{Effort: "low"}}, false},
		{Bound{Ceiling: Tier{Model: "gpt"}}, false},
	} {
		if err := c.b.Check(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.b, err)
		}
	}

	b := Bound{Floor: Tier{Model: ReviewSonnet}, Ceiling: Tier{Model: ReviewOpus, Effort: "high"}}
	if !b.Holds(Tier{Model: ReviewOpus, Effort: "high"}) || b.Holds(Tier{Model: ModelHaiku}) || b.Holds(Tier{Effort: "max"}) {
		t.Error("Holds")
	}
}

func TestStateTransitions(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	if err := s.SetState(ctx, id, "patrol", StateWorking, Waiting{}); !errors.Is(err, ErrState) {
		t.Fatal("a new issue went to work", err)
	}

	noErr(t, s.PutGroom(ctx, id, "lead", groom("S", "a.go")))

	if err := s.SetState(ctx, id, "patrol", StateWaiting, Waiting{}); !errors.Is(err, ErrInvalid) {
		t.Fatal("waiting without a reason", err)
	}

	noErr(t, s.SetState(ctx, id, "patrol", StateWorking, Waiting{}))
	_, err := s.AskUser(ctx, &Ask{Item: id, Question: "land?", Options: []Option{{Key: "A", Label: "land", Action: ActLand}}})
	noErr(t, err)
	noErr(t, s.SetState(ctx, id, "patrol", StateWorking, Waiting{}))
	noErr(t, s.SetState(ctx, id, "patrol", StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, id, "patrol", StateWorking, Waiting{}))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.Attempt != 2 {
		t.Fatalf("attempt %d: back from asking is the same attempt, a retake after groomed a new one", i.Attempt)
	}

	noErr(t, s.SetState(ctx, id, "patrol", StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, id, "patrol", StateDone, Waiting{}))

	i, err = s.Get(ctx, id)
	noErr(t, err)

	if i.Closed == 0 || i.Open() {
		t.Fatalf("done issue %+v", i)
	}

	if err = s.SetState(ctx, id, "patrol", StateWorking, Waiting{}); !errors.Is(err, ErrState) {
		t.Fatal("a done issue reopened", err)
	}
}

func TestSettledIssuesRegroomButDoNotReopen(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	done := working(t, s)
	noErr(t, s.SetState(ctx, done, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, done, RolePatrol, StateDone, Waiting{}))
	noErr(t, s.SetState(ctx, done, RolePatrol, StateGroomed, Waiting{}))

	i, err := s.Get(ctx, done)
	noErr(t, err)

	if i.State != StateGroomed || i.Closed != 0 {
		t.Fatalf("regroomed issue %+v", i)
	}

	wontfix := file(t, s, "w")
	noErr(t, s.SetState(ctx, wontfix, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.SetState(ctx, wontfix, RolePatrol, StateGroomed, Waiting{}))

	merged := file(t, s, "m")
	noErr(t, s.Merge(ctx, merged, wontfix, "lead"))

	if err = s.SetState(ctx, merged, RolePatrol, StateGroomed, Waiting{}); !errors.Is(err, ErrState) {
		t.Fatal("a merged issue regroomed", err)
	}
}

func TestListSince(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	a := file(t, s, "a")
	b := file(t, s, "b")
	c := file(t, s, "c")

	noErr(t, s.SetState(ctx, c, RolePatrol, StateWontfix, Waiting{}))

	ids := func(f Filter) []int64 {
		list, err := s.List(ctx, f)
		noErr(t, err)

		got := make([]int64, 0, len(list))
		for k := range list {
			got = append(got, list[k].ID)
		}

		return got
	}

	if got := ids(Filter{Since: b}); !slices.Equal(got, []int64{b, c}) {
		t.Fatalf("since %d: %v", b, got)
	}

	if got := ids(Filter{Since: b, States: OpenStates()}); !slices.Equal(got, []int64{b}) {
		t.Fatalf("since %d open: %v", b, got)
	}

	if got := ids(Filter{}); !slices.Equal(got, []int64{a, b, c}) {
		t.Fatalf("no since: %v", got)
	}
}

func TestSettledUnansweredSkipsAnsweredAndOpen(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	settle := func(title string) int64 {
		id := file(t, s, title)
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))

		return id
	}
	comment := func(id int64, author string, replyTo int64) int64 {
		c, err := s.AddComment(ctx, id, author, "text", replyTo)
		noErr(t, err)

		return c
	}

	wontfix, answered, byUs, open := settle("w"), settle("a"), settle("s"), file(t, s, "o")
	merged := file(t, s, "m")
	noErr(t, s.Merge(ctx, merged, open, "lead"))
	done := working(t, s)
	noErr(t, s.SetState(ctx, done, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, done, RolePatrol, StateDone, Waiting{}))

	for _, id := range []int64{wontfix, merged, done, open} {
		comment(id, AuthorUser, 0)
	}

	comment(answered, "steward", comment(answered, AuthorUser, 0))
	comment(byUs, "steward", 0)

	got, err := s.SettledUnanswered(ctx)
	noErr(t, err)

	if want := []int64{merged}; !slices.Equal(got, want) {
		t.Fatalf("settled unanswered %v, want %v", got, want)
	}
}

func TestOpenUnansweredSkipsAnsweredAndSettled(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	comment := func(id int64, author string, replyTo int64) int64 {
		c, err := s.AddComment(ctx, id, author, "text", replyTo)
		noErr(t, err)

		return c
	}

	fresh, busy, answered, wontfix := file(t, s, "n"), working(t, s), working(t, s), file(t, s, "w")
	noErr(t, s.SetState(ctx, wontfix, RolePatrol, StateWontfix, Waiting{}))

	for _, id := range []int64{fresh, busy, wontfix} {
		comment(id, AuthorUser, 0)
	}

	comment(answered, "steward", comment(answered, AuthorUser, 0))

	got, err := s.OpenUnanswered(ctx)
	noErr(t, err)

	if want := []int64{fresh, busy}; !slices.Equal(got, want) {
		t.Fatalf("open unanswered %v, want %v", got, want)
	}
}

func TestUnansweredReadsSkipHeldWriter(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	db, err := storetest.Open(t, p)
	noErr(t, err)
	ro, err := storetest.OpenRead(t, p)
	noErr(t, err)

	s := New(db)
	s.OnReadDB(ro)

	open, merged := file(t, s, "o"), file(t, s, "m")
	noErr(t, s.Merge(t.Context(), merged, open, "lead"))

	for _, id := range []int64{open, merged} {
		_, err = s.AddComment(t.Context(), id, AuthorUser, "text", 0)
		noErr(t, err)
	}

	writer, err := db.Conn(t.Context())
	noErr(t, err)

	defer func() { _ = writer.Close() }()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	got, err := s.OpenUnanswered(ctx)
	noErr(t, err)

	if want := []int64{open}; !slices.Equal(got, want) {
		t.Fatalf("open unanswered %v, want %v", got, want)
	}

	got, err = s.SettledUnanswered(ctx)
	noErr(t, err)

	if want := []int64{merged}; !slices.Equal(got, want) {
		t.Fatalf("settled unanswered %v, want %v", got, want)
	}
}

func TestFileFollowUps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	var clock int64 = 1000

	s.now = func() time.Time { return time.Unix(clock, 0) }

	comment := func(id int64, author, body string, replyTo int64) int64 {
		c, err := s.AddComment(ctx, id, author, body, replyTo)
		noErr(t, err)

		return c
	}

	done := working(t, s)
	noErr(t, s.SetState(ctx, done, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, done, RolePatrol, StateDone, Waiting{}))

	wontfix, answered, byUs, open := file(t, s, "w"), file(t, s, "a"), file(t, s, "s"), file(t, s, "o")

	second, err := s.AddPhoneComment(ctx, wontfix, "reopen")
	noErr(t, err)

	for _, id := range []int64{wontfix, answered, byUs} {
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))
	}

	first := comment(done, AuthorUser, "why?\nand how", 0)

	comment(answered, "steward", "ok", comment(answered, AuthorUser, "hm", 0))
	comment(byUs, "steward", "note", 0)
	comment(open, AuthorUser, "open one", 0)

	landed := working(t, s)
	noErr(t, s.SetState(ctx, landed, RolePatrol, StateLanded, Waiting{}))
	third := comment(landed, AuthorUser, "fix this", 0)

	wantFollowUps(t, s, 0)

	clock += 11

	got := wantFollowUps(t, s, 3)
	if got[0].Parent != wontfix || got[0].Comment != second || got[1].Parent != done || got[1].Comment != first ||
		got[2].Parent != landed || got[2].Comment != third {
		t.Fatalf("filed %+v", got)
	}

	checkFollowUp(t, s, &got[0], "reopen", true)
	checkFollowUp(t, s, &got[1], "why?\nand how", false)
	checkFollowUp(t, s, &got[2], "fix this", false)
	wantFollowUps(t, s, 0)

	for id, want := range map[int64]State{done: StateDone, landed: StateLanded} {
		if st, err := s.Get(ctx, id); err != nil || st.State != want {
			t.Fatalf("the old issue %+v, %v", st, err)
		}
	}
}

// wantFollowUps files the follow-ups now due and checks how many there are.
func wantFollowUps(t *testing.T, s *Store, n int) []FollowUp {
	t.Helper()

	got, err := s.FileFollowUps(t.Context())
	noErr(t, err)

	if len(got) != n {
		t.Fatalf("filed %+v, want %d", got, n)
	}

	return got
}

func checkFollowUp(t *testing.T, s *Store, f *FollowUp, text string, phone bool) {
	t.Helper()

	ctx := t.Context()

	child, err := s.Get(ctx, f.Child)
	noErr(t, err)

	title, _, _ := strings.Cut(text, "\n")
	wantBody := fmt.Sprintf("%s\n\nFiled from comment %d on #%d", text, f.Comment, f.Parent)

	if child.Parent != f.Parent || child.Origin != OriginUser || child.Category != "bug" || child.State != StateNew || child.Title != title ||
		child.Body != wantBody || child.FromPhone != phone {
		t.Fatalf("child %+v", child)
	}

	talk, err := s.Comments(ctx, f.Parent)
	noErr(t, err)

	last := talk[len(talk)-1]
	if last.Author != RolePatrol || last.ReplyTo != f.Comment || !strings.Contains(last.Body, fmt.Sprintf("#%d", child.ID)) {
		t.Fatalf("conversation %+v", talk)
	}
}

func TestAnswerTriageAsk(t *testing.T) {
	t.Parallel()

	s := newStore(t)

	for name, c := range map[string]struct {
		step, result string
		taken        bool
		key          string
		want         State
		retry        string
	}{
		"a triage reply":         {StepTriage, ResWontfix, false, "Answer", StateNew, StepTriage},
		"a drop":                 {StepTriage, ResWontfix, false, "Drop", StateWorking, ""},
		"an intake wontfix":      {StepGroom, ResWontfix, false, "Answer", StateNew, StepGroom},
		"a taken issue's amend":  {StepGroom, ResWontfix, true, "Answer", StateWaiting, ""},
		"an intake groomed card": {StepGroom, ResGroomed, false, "Answer", StateWaiting, ""},
	} {
		id := file(t, s, name)
		if c.taken {
			noErr(t, s.SetState(t.Context(), id, RolePatrol, StateGroomed, Waiting{}))
			noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWorking, Waiting{}))
		}

		i, retry := answeredStepAsk(t, s, id, c.step, c.result, c.key)

		if i.State != c.want || retry != c.retry || c.want == StateWaiting && i.Waiting.Reason != WaitSlot {
			t.Errorf("%s: %s %+v, retry %q, want %s %q", name, i.State, i.Waiting, retry, c.want, c.retry)
		}
	}
}

// answeredStepAsk ends a step of the item with result, asks about it and answers key; it returns the item and its retry.
func answeredStepAsk(t *testing.T, s *Store, id int64, step, result, key string) (item Item, retried string) {
	t.Helper()

	ctx := t.Context()
	opts := []Option{{Key: "Answer", Label: "reply", Action: ActReply}, {Key: "Drop", Label: "drop", Action: ActDrop}}

	st, err := s.StartStep(ctx, id, step, RoleSteward, Tier{Model: "opus"})
	noErr(t, err)
	_, err = s.EndStep(ctx, st.ID, &End{Result: result, Output: Output{Report: "r"}})
	noErr(t, err)

	ask, err := s.AskUser(ctx, &Ask{Item: id, Step: st.ID, Question: "r", Options: opts})
	noErr(t, err)

	if i, gerr := s.Get(ctx, id); gerr != nil || i.State != StateAsking {
		t.Fatalf("asked %+v, %v", i, gerr)
	}

	_, err = s.Answer(ctx, ask, key, "it crashes")
	noErr(t, err)

	i, err := s.Get(ctx, id)
	noErr(t, err)

	retry, _, _, err := s.Retried(ctx, id)
	noErr(t, err)

	return i, retry
}

func TestRestartStepClearsSlept(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	issue := file(t, s, "issue")
	noErr(t, s.SetState(ctx, issue, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, issue, RolePatrol, StateWorking, Waiting{}))

	st, err := s.StartStep(ctx, issue, StepCode, RoleCoder, Tier{Model: "opus"})
	noErr(t, err)

	slept := func() int64 {
		steps, serr := s.OpenSteps(ctx)
		noErr(t, serr)

		return steps[0].Slept
	}

	total := func() int64 {
		secs, serr := s.SleptSeconds(ctx, st.ID)
		noErr(t, serr)

		return secs
	}

	owe := func(secs int64) { noErr(t, s.OweSleep(ctx, map[int64]int64{st.ID: secs})) }

	owe(30)
	owe(12)

	if got, all := slept(), total(); got != 0 || all != 42 {
		t.Errorf("slept %d of %d before the credit, want 0 of 42", got, all)
	}

	noErr(t, s.CreditOwedSleep(ctx))

	if got, all := slept(), total(); got != 42 || all != 42 {
		t.Errorf("slept %d of %d after the credit, want 42 of 42", got, all)
	}

	owe(5)

	_, err = s.RestartStep(ctx, st.ID)
	noErr(t, err)

	if got, all := slept(), total(); got != 0 || all != 0 {
		t.Errorf("slept %d of %d after a restart, want 0", got, all)
	}

	_, err = s.EndStep(ctx, st.ID, &End{Result: ResStopped})
	noErr(t, err)
	owe(1)
	noErr(t, s.CreditOwedSleep(ctx))

	steps, err := s.AllSteps(ctx, issue)
	noErr(t, err)

	if _, err = s.SleptSeconds(ctx, st.ID); !errors.Is(err, ErrNoStep) || steps[0].Slept != 0 {
		t.Errorf("ended step: slept %d, %v, want 0 and ErrNoStep", steps[0].Slept, err)
	}
}

// askedInWork has the item in work end a code step with a question and ask it; it returns the ask.
func askedInWork(t *testing.T, s *Store, id int64) int64 {
	t.Helper()

	ctx := t.Context()

	st, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "opus"})
	noErr(t, err)
	_, err = s.EndStep(ctx, st.ID, &End{Result: ResQuestion, Output: Output{Report: "?"}})
	noErr(t, err)

	ask, err := s.AskUser(ctx, &Ask{Item: id, Step: st.ID, Question: "?", Land: []byte(askedLand),
		Options: []Option{{Key: "Answer", Label: "reply", Action: ActReply}}})
	noErr(t, err)

	return ask
}

const askedLand = `{"reasons":[{"kind":"reload"}]}`

func TestAnswerIssueWaitsForSlot(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	issue := file(t, s, "issue")
	noErr(t, s.SetState(ctx, issue, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, issue, RolePatrol, StateWorking, Waiting{}))

	part, err := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "p"})
	noErr(t, err)
	noErr(t, s.SetState(ctx, part, RolePatrol, StateWorking, Waiting{}))

	before, err := s.Get(ctx, issue)
	noErr(t, err)

	_, err = s.Answer(ctx, askedInWork(t, s, issue), "Answer", "go on")
	noErr(t, err)

	i, err := s.Get(ctx, issue)
	noErr(t, err)

	if i.State != StateWaiting || i.Waiting.Reason != WaitSlot || i.Attempt != before.Attempt {
		t.Fatalf("an answered issue: %s %+v, attempt %d, want waiting slot in attempt %d", i.State, i.Waiting, i.Attempt, before.Attempt)
	}

	_, err = s.Answer(ctx, askedInWork(t, s, part), "Answer", "go on")
	noErr(t, err)

	if p, perr := s.Get(ctx, part); perr != nil || p.State != StateWorking {
		t.Fatalf("an answered part: %+v, %v", p, perr)
	}
}

func TestHandBackLandWorks(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	issue := file(t, s, "issue")
	noErr(t, s.SetState(ctx, issue, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, issue, RolePatrol, StateWorking, Waiting{}))

	before, err := s.Get(ctx, issue)
	noErr(t, err)

	st, err := s.StartStep(ctx, issue, StepCode, RoleCoder, Tier{Model: "opus"})
	noErr(t, err)
	_, err = s.EndStep(ctx, st.ID, &End{Result: ResDone, Output: Output{Subject: "Fix it"}})
	noErr(t, err)

	ask, err := s.AskUser(ctx, &Ask{Item: issue, Step: st.ID, Question: "land?", Options: []Option{
		{Key: "Land", Label: "land", Action: ActLand}, {Key: "Answer", Label: "reply", Action: ActReply},
	}})
	noErr(t, err)

	_, err = s.Answer(ctx, ask, "Land", "")
	noErr(t, err)

	i, err := s.Get(ctx, issue)
	noErr(t, err)

	if i.State != StateWorking || i.Waiting != (Waiting{}) || i.Attempt != before.Attempt {
		t.Fatalf("a landed answer: %s %+v, attempt %d, want working in attempt %d", i.State, i.Waiting, i.Attempt, before.Attempt)
	}

	_, err = s.Answer(ctx, askedInWork(t, s, issue), "Answer", "go on")
	noErr(t, err)

	if i, err = s.Get(ctx, issue); err != nil || i.State != StateWaiting || i.Waiting.Reason != WaitSlot {
		t.Fatalf("a reply: %+v, %v", i, err)
	}
}

func TestHandBackSlotlessAnswers(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	for name, c := range map[string]struct {
		step, action string
		mockupOnly   bool
		want         State
	}{
		"a drop":                          {StepCode, ActDrop, false, StateWorking},
		"a mockup-only issue's approval":  {StepMockup, ActApprove, true, StateWorking},
		"another issue's mockup approval": {StepMockup, ActApprove, false, StateWaiting},
	} {
		id := working(t, s)
		noErr(t, s.SetShape(ctx, id, &Shape{MockupOnly: c.mockupOnly}))

		taken, gerr := s.Get(ctx, id)
		noErr(t, gerr)

		step, serr := s.StartStep(ctx, id, c.step, RoleDesigner, Tier{Model: "opus"})
		noErr(t, serr)
		_, serr = s.EndStep(ctx, step.ID, &End{Result: ResDone})
		noErr(t, serr)

		asked, aerr := s.AskUser(ctx, &Ask{Item: id, Step: step.ID, Question: "?", Options: []Option{
			{Key: "Pick", Label: "pick", Action: c.action},
		}})
		noErr(t, aerr)

		_, aerr = s.Answer(ctx, asked, "Pick", "")
		noErr(t, aerr)

		got, gerr := s.Get(ctx, id)
		noErr(t, gerr)

		if got.State != c.want || got.Attempt != taken.Attempt || (got.Waiting.Reason == WaitSlot) != (c.want == StateWaiting) {
			t.Errorf("%s: %s %+v, attempt %d, want %s in attempt %d", name, got.State, got.Waiting, got.Attempt, c.want, taken.Attempt)
		}
	}
}

func TestItemAskAnswerIsReply(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	issue := file(t, s, "issue")
	noErr(t, s.SetState(ctx, issue, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, issue, RolePatrol, StateWorking, Waiting{}))

	part, err := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "p"})
	noErr(t, err)
	noErr(t, s.SetState(ctx, part, RolePatrol, StateWorking, Waiting{}))

	for _, c := range []struct {
		item   int64
		leader string
	}{{issue, RoleSteward}, {part, RoleForeman}} {
		ask := askedInWork(t, s, c.item)
		_, err = s.Answer(ctx, ask, "Answer", "go on")
		noErr(t, err)

		var (
			kind, state, channel, to, from, body, options, ref, text string
			item, replyTo                                            int64
		)

		err = s.db.QueryRowContext(ctx, `SELECT kind, transport, channel, recipient, sender, body, json_array(blocks ->> '$.answer.option'),
			ref, item, reply_to, payload ->> 'text'
			FROM delivery WHERE kind = 'reply' AND item = ?`, c.item).
			Scan(&kind, &state, &channel, &to, &from, &body, &options, &ref, &item, &replyTo, &text)
		noErr(t, err)

		got := []string{state, channel, to, from, body, options, ref, text}
		want := []string{"read", "run", c.leader, AuthorUser, "reply: go on", `["Answer"]`, "", "go on"}

		if !slices.Equal(got, want) || replyTo != ask {
			t.Errorf("item %d: %s %q reply_to %d, want %q reply_to %d", c.item, kind, got, replyTo, want, ask)
		}
	}
}

func TestAnswerWritesReplyTo(t *testing.T) {
	t.Parallel()

	ctx, s := t.Context(), newStore(t)
	id := working(t, s)
	ask := askedInWork(t, s, id)

	var state string

	noErr(t, s.db.QueryRowContext(ctx, `SELECT transport || ' ' || conversation FROM delivery WHERE id = ? AND kind = 'question' AND item = ?`,
		ask, id).Scan(&state))
	eq(t, "open question", state, "delivered open")

	_, err := s.Answer(ctx, ask, "Answer", "go on")
	noErr(t, err)

	var answeredAt int64

	noErr(t, s.db.QueryRowContext(ctx, `SELECT conversation, answered_at FROM delivery WHERE id = ?`, ask).Scan(&state, &answeredAt))
	eq(t, "answered question", state, "answered")
	eq(t, "answered_at set", answeredAt > 0, true)

	var options, text string

	noErr(t, s.db.QueryRowContext(ctx, `SELECT json_array(blocks ->> '$.answer.option'), payload ->> 'text' FROM delivery
		WHERE kind = 'reply' AND reply_to = ?`, ask).
		Scan(&options, &text))
	eq(t, "reply options", options, `["Answer"]`)
	eq(t, "reply text", text, "go on")

	asks, err := s.Asks(ctx, id)
	noErr(t, err)
	eq(t, "asks", len(asks), 1)
	eq(t, "answer key", asks[0].AnswerKey, "Answer")
	eq(t, "answer text", asks[0].AnswerText, "go on")
	eq(t, "answered", asks[0].Answered > 0, true)

	if _, err = s.Answer(ctx, ask, "Answer", "again"); !errors.Is(err, ErrState) {
		t.Fatalf("a second answer: %v, want ErrState", err)
	}
}

func TestAcceptClosesQuestions(t *testing.T) {
	t.Parallel()

	ctx, s := t.Context(), newStore(t)
	id := working(t, s)

	old, err := s.AskUser(ctx, &Ask{Item: id, Question: "old?", Options: []Option{{Key: "A", Label: "ok", Action: ActLand}}})
	noErr(t, err)

	_, err = s.Accept(ctx, id, &Acceptance{Actor: AuthorUser})
	noErr(t, err)

	asks, err := s.Asks(ctx, id)
	noErr(t, err)

	if len(asks) != 1 || asks[0].Answered == 0 || asks[0].AnswerKey != AnswerClosed {
		t.Fatalf("asks after accept: %+v, want the old one closed", asks)
	}

	acc, err := s.Accepted(ctx, id)
	noErr(t, err)
	eq(t, "accepted ask", acc.Ask, old)

	fresh, err := s.AskUser(ctx, &Ask{Item: id, Question: "new?", Options: []Option{{Key: "A", Label: "ok", Action: ActLand}}})
	noErr(t, err)
	eq(t, "the new ask follows the accept", fresh > acc.Ask, true)
	eq(t, "an old ask is not newer than the accept", old > acc.Ask, false)

	mr := &MRReview{MR: "https://h/g/svc/-/merge_requests/1", Repo: "g/svc", Branch: "feat", Title: "Feat", Author: "ann", Head: "a1",
		Pipeline: "success"}

	rev, _, err := s.UpsertReview(ctx, mr)
	noErr(t, err)
	noErr(t, s.SetState(ctx, rev, RolePatrol, StateWorking, Waiting{}))

	_, err = s.AskUser(ctx, &Ask{Item: rev, Question: "pick?", Options: []Option{{Key: "Post", Label: "post", Action: ActPost}}})
	noErr(t, err)

	mr.Head = "b2"
	_, _, err = s.UpsertReview(ctx, mr)
	noErr(t, err)

	asks, err = s.Asks(ctx, rev)
	noErr(t, err)

	if len(asks) != 1 || asks[0].AnswerKey != AnswerClosed {
		t.Fatalf("review asks after a restart: %+v, want closed", asks)
	}
}

func TestCardKept(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)
	at := int64(100)

	s.SetClock(func() time.Time { return time.Unix(at, 0) })

	id := file(t, s, "card")
	card := func() *Groom {
		return &Groom{Cause: "c", Size: SizeS, DoneWhen: []DoneLine{{Text: "works"}}, Fix: []Fix{{Path: "docs/a.md", Change: "edit"}}}
	}
	kept := func(since int64, want bool, what string) {
		t.Helper()

		got, err := s.CardKept(ctx, id, since)
		noErr(t, err)

		if got != want {
			t.Errorf("%s: kept %v, want %v", what, got, want)
		}
	}

	noErr(t, s.PutGroom(ctx, id, RoleLead, card()))
	kept(99, false, "no version by then")

	at = 200
	g := card()
	g.Deps, g.DroppedDeps, g.Redraw = []int64{file(t, s, "dep")}, []int64{77}, true
	g.CausedBy, g.MissedBy = "7", "tests"
	_, err := s.Amend(ctx, id, RoleSteward, g, nil)
	noErr(t, err)
	kept(150, true, "deps, redraw and the cause only")

	at = 300
	g = card()
	g.DoneWhen = []DoneLine{{Text: "works twice"}}
	_, err = s.Amend(ctx, id, RoleSteward, g, nil)
	noErr(t, err)
	kept(250, false, "a changed done_when")
	kept(300, true, "the latest version")

	at = 400
	g.Fix[0].Change = "rewrite"
	_, err = s.Amend(ctx, id, RoleSteward, g, nil)
	noErr(t, err)
	kept(300, false, "a changed fix")
}

func TestResumeStopped(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	id := file(t, s, "stopped")
	noErr(t, s.SetState(ctx, id, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	if err := s.ResumeStopped(ctx, id); !errors.Is(err, ErrState) {
		t.Fatalf("a working issue resumed: %v", err)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWaiting, Waiting{Reason: WaitDep, Ref: "x"}))

	if err := s.ResumeStopped(ctx, id); !errors.Is(err, ErrState) {
		t.Fatalf("a waiting issue resumed: %v", err)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateGroomed, Waiting{}))

	groomed, err := s.Get(ctx, id)
	noErr(t, err)

	noErr(t, s.ResumeStopped(ctx, id))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateWorking || i.Attempt != groomed.Attempt {
		t.Fatalf("resumed: %s attempt %d, want working in attempt %d", i.State, i.Attempt, groomed.Attempt)
	}

	if err = s.ResumeStopped(ctx, 9999); !errors.Is(err, ErrNoItem) {
		t.Fatalf("a missing issue: %v", err)
	}
}

func TestResumeSlot(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	id := file(t, s, "waits")
	noErr(t, s.SetState(ctx, id, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	if err := s.ResumeSlot(ctx, id); !errors.Is(err, ErrState) {
		t.Fatalf("a working issue resumed from a slot: %v", err)
	}

	_, err := s.Answer(ctx, askedInWork(t, s, id), "Answer", "go on")
	noErr(t, err)

	waiting, err := s.Get(ctx, id)
	noErr(t, err)

	noErr(t, s.ResumeSlot(ctx, id))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateWorking || i.Waiting.Reason != "" || i.Attempt != waiting.Attempt {
		t.Fatalf("resumed: %s %+v attempt %d, want working in attempt %d", i.State, i.Waiting, i.Attempt, waiting.Attempt)
	}

	other := file(t, s, "waits for the user")
	noErr(t, s.SetState(ctx, other, RolePatrol, StateWaiting, Waiting{Reason: WaitUserAction, Ref: "x"}))

	if err = s.ResumeSlot(ctx, other); !errors.Is(err, ErrState) {
		t.Fatalf("an issue waiting for the user resumed: %v", err)
	}

	if err = s.ResumeSlot(ctx, 9999); !errors.Is(err, ErrNoItem) {
		t.Fatalf("a missing issue: %v", err)
	}
}

func TestListOrderAndMerge(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	a, b, c := file(t, s, "a"), file(t, s, "b"), file(t, s, "c")

	list, err := s.List(ctx, Filter{Kinds: []Kind{KindIssue}, States: OpenStates()})
	noErr(t, err)

	order := make([]int64, 0, len(list))
	for _, i := range list {
		order = append(order, i.ID)
	}

	if !slices.Equal(order, []int64{a, b, c}) {
		t.Fatalf("queue %v", order)
	}

	noErr(t, s.Merge(ctx, c, a, "lead"))

	if err = s.Merge(ctx, b, c, "lead"); !errors.Is(err, ErrState) {
		t.Fatal("merged into a merged issue", err)
	}

	list, err = s.List(ctx, Filter{Kinds: []Kind{KindIssue}, States: OpenStates()})
	noErr(t, err)

	if len(list) != 2 {
		t.Fatalf("open after merge: %d", len(list))
	}

	got, err := s.Get(ctx, c)
	noErr(t, err)

	if got.State != StateMerged || got.MergedInto != a {
		t.Fatalf("merged %+v", got)
	}
}

func TestStepRefusals(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	if _, err := s.StartStep(ctx, file(t, s, "x"), StepCode, RoleCoder, Tier{Model: "sonnet"}); !errors.Is(err, ErrState) {
		t.Fatal("a step on an issue not in work", err)
	}

	id := working(t, s)

	if _, err := s.StartStep(ctx, id, "deploy", RoleCoder, Tier{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "sonnet"})
	noErr(t, err)
	noErr(t, s.SetSession(ctx, code.ID, "item:1:coder:1", 42))

	if _, err = s.EndStep(ctx, code.ID, &End{Result: ResClean}); !errors.Is(err, ErrInvalid) {
		t.Fatal("code ended clean", err)
	}
}

func TestEndStepSkipped(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)

	if _, err = s.EndStep(ctx, code.ID, &End{Result: ResSkipped}); !errors.Is(err, ErrInvalid) {
		t.Fatal("code ended skipped", err)
	}

	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone})
	noErr(t, err)

	review, err := s.StartStep(ctx, id, StepReview, RoleReviewer, Tier{})
	noErr(t, err)

	ended, err := s.EndStep(ctx, review.ID, &End{Result: ResSkipped, Output: Output{Report: "why"}})
	if err != nil || !ended {
		t.Fatalf("a skipped review: %v %v", ended, err)
	}

	ship, err := s.StartStep(ctx, id, StepShip, RolePatrol, Tier{})
	noErr(t, err)

	if _, err = s.EndStep(ctx, ship.ID, &End{Result: ResSkipped}); !errors.Is(err, ErrInvalid) {
		t.Fatal("ship ended skipped", err)
	}

	issue := file(t, s, "x")
	triage, err := s.StartStep(ctx, issue, StepTriage, RoleSteward, Tier{})
	noErr(t, err)

	if _, err = s.EndStep(ctx, triage.ID, &End{Result: ResSkipped}); !errors.Is(err, ErrInvalid) {
		t.Fatal("triage ended skipped", err)
	}
}

func TestExtraSkipsRoundTrip(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	got, err := s.Get(ctx, id)
	noErr(t, err)

	if len(got.Extra.Skips) != 0 {
		t.Fatalf("a new item has skips %v", got.Extra.Skips)
	}

	noErr(t, s.SetExtra(ctx, id, AuthorUser, func(x *Extra) { x.Skips = map[string]string{StepRollout: "no prod"} }))

	got, err = s.Get(ctx, id)
	noErr(t, err)

	if got.Extra.Skips[StepRollout] != "no prod" {
		t.Errorf("skips %v, want the rollout's reason", got.Extra.Skips)
	}
}

// skipPart stores the user's skip of each step as the runner does: the flag off, the reason kept.
func skipPart(t *testing.T, s *Store, id int64, steps ...string) {
	t.Helper()

	got, err := s.Get(t.Context(), id)
	noErr(t, err)

	sh := got.Shape
	for _, step := range steps {
		SkipShape(&sh, step)
	}

	noErr(t, s.SetShape(t.Context(), id, &sh))
	noErr(t, s.SetExtra(t.Context(), id, AuthorUser, func(x *Extra) {
		x.Skips = map[string]string{}
		for _, step := range steps {
			x.Skips[step] = "not needed"
		}
	}))
}

// A redesign derives the shape anew and keeps every step the user skipped off.
func TestAmendPartKeepsSkips(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api"), partSpec("ui")})
	noErr(t, err)

	all := []string{StepReview, StepMake, StepTeamReview, StepRollout}
	skipPart(t, s, ids[0], all...)

	spec := partSpec("api")
	spec.Title = "Do api again"
	noErr(t, s.AmendPart(ctx, ids[0], "planner", &spec))

	got, err := s.Get(ctx, ids[0])
	noErr(t, err)

	if got.Shape.Review != ReviewNone || got.Shape.Make || got.Shape.TeamReview || got.Shape.Rollout {
		t.Errorf("shape after redesign %+v, want review, make, team review and rollout off", got.Shape)
	}

	if len(got.Extra.Skips) != len(all) {
		t.Errorf("skips %v, want all four kept", got.Extra.Skips)
	}
}

// A redesign sets a part waiting for the user over a wontfix dep going again: new without the dep, waiting on a new one.
func TestAmendPartStuckOnDep(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("dead"), partSpec("fresh"), partSpec("bare", "dead"),
		partSpec("swap", "dead")})
	noErr(t, err)

	dead, fresh, bare, swap := ids[0], ids[1], ids[2], ids[3]

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	wantPartWait(t, s, bare, WaitUserAction, "wontfix")
	wantPartWait(t, s, swap, WaitUserAction, "wontfix")

	spec := partSpec("bare")
	noErr(t, s.AmendPart(ctx, bare, "planner", &spec))
	wantPartWait(t, s, bare, "")

	spec = partSpec("swap", "fresh")
	noErr(t, s.AmendPart(ctx, swap, "planner", &spec))
	wantPartWait(t, s, swap, WaitDep, fmt.Sprintf("#%d", fresh))
}

func TestAmendPartAsking(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api")})
	noErr(t, err)

	id := ids[0]
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Options: []Option{{Key: "Ship", Label: "ship", Action: ActShip}}})
	noErr(t, err)

	got, err := s.Get(ctx, id)
	noErr(t, err)

	if got.State != StateAsking {
		t.Fatalf("state %s, want asking", got.State)
	}

	spec := partSpec("api")
	spec.Title = "Do api again"
	noErr(t, s.AmendPart(ctx, id, "planner", &spec))

	got, err = s.Get(ctx, id)
	noErr(t, err)

	if got.State != StateWorking || got.Title != "Do api again" {
		t.Errorf("part %s %q, want working with the new title", got.State, got.Title)
	}

	asks, err := s.Asks(ctx, id)
	noErr(t, err)

	if len(asks) != 1 || asks[0].ID != ask || asks[0].Answered == 0 || asks[0].AnswerKey != AnswerClosed {
		t.Errorf("asks %+v, want the ship ask closed", asks)
	}

	if kinds := feedKinds(t, s); kinds[len(kinds)-1] != EventRetried {
		t.Errorf("last event %v, want retried", kinds)
	}
}

func TestAmendWorkingPartWaitsOnUnmergedAfter(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("old"), partSpec("sibling")})
	noErr(t, err)

	id, sibling := ids[0], ids[1]
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.SetState(ctx, sibling, RolePatrol, StateWorking, Waiting{}))

	spec := partSpec("old", "sibling")
	noErr(t, s.AmendPart(ctx, id, "planner", &spec))

	wantPartWait(t, s, id, WaitDep, fmt.Sprintf("#%d", sibling))

	if !slices.Contains(feedKinds(t, s), EventRetried) {
		t.Errorf("events %v, want the retry recorded", feedKinds(t, s))
	}
}

func TestAmendAskingPartWaitsOnUnmergedAfter(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("old"), partSpec("sibling")})
	noErr(t, err)

	id, sibling := ids[0], ids[1]
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.SetState(ctx, sibling, RolePatrol, StateWorking, Waiting{}))

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Options: []Option{{Key: "Ship", Label: "ship", Action: ActShip}}})
	noErr(t, err)

	spec := partSpec("old", "sibling")
	noErr(t, s.AmendPart(ctx, id, "planner", &spec))

	wantPartWait(t, s, id, WaitDep, fmt.Sprintf("#%d", sibling))

	asks, err := s.Asks(ctx, id)
	noErr(t, err)

	if len(asks) != 1 || asks[0].ID != ask || asks[0].AnswerKey != AnswerClosed {
		t.Errorf("asks %+v, want the ship ask closed", asks)
	}
}

func TestAmendWorkingPartMergedAfterRetries(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("old"), partSpec("sibling")})
	noErr(t, err)

	id, sibling := ids[0], ids[1]
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.SetMerged(ctx, sibling, RolePatrol, "abc"))

	spec := partSpec("old", "sibling")
	noErr(t, s.AmendPart(ctx, id, "planner", &spec))

	got, err := s.Get(ctx, id)
	noErr(t, err)

	if got.State != StateWorking {
		t.Errorf("part %s %+v, want working", got.State, got.Waiting)
	}

	if kinds := feedKinds(t, s); kinds[len(kinds)-1] != EventRetried {
		t.Errorf("last event %v, want retried", kinds)
	}
}

func TestAmendPartDerivesUnskippedFlags(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("ui")})
	noErr(t, err)

	skipPart(t, s, ids[0], StepRollout)

	spec := partSpec("ui")
	spec.TeamReview = new(true)
	noErr(t, s.AmendPart(ctx, ids[0], "planner", &spec))

	got, err := s.Get(ctx, ids[0])
	noErr(t, err)

	if got.Shape.Rollout || !got.Shape.TeamReview || !got.Shape.Make || got.Shape.Review == ReviewNone {
		t.Errorf("shape after redesign %+v, want only rollout off", got.Shape)
	}
}

// The enums are open in the schema, so the writers reject a typo and write no row.
func rows(t *testing.T, s *Store, table string) int {
	t.Helper()

	var n int

	noErr(t, s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM `+table).Scan(&n))

	return n
}

func commentRows(t *testing.T, s *Store) int {
	t.Helper()

	var n int

	noErr(t, s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery WHERE channel = 'item'`).Scan(&n))

	return n
}

func TestCommentRecipient(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	issue := file(t, s, "x")

	part, err := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "t"})
	noErr(t, err)

	review, err := s.File(ctx, &NewItem{Kind: KindReview, Repo: "app", Branch: "feature", Origin: OriginUser, Title: "t"})
	noErr(t, err)

	for _, tc := range []struct {
		item           int64
		author, to, at string
	}{
		{issue, AuthorUser, RoleSteward, ""},
		{part, AuthorUser, RoleForeman, "K-1"},
		{review, AuthorUser, RoleInspector, ""},
		{issue, RoleSteward, AuthorUser, ""},
		{part, RolePatrol, AuthorUser, "K-1"},
		{part, AuthorPlanner, AuthorUser, "K-1"},
		{part, AuthorChat, AuthorUser, "K-1"},
	} {
		id, aerr := s.AddComment(ctx, tc.item, tc.author, "text", 0)
		noErr(t, aerr)

		var to, sender, task, state string

		noErr(t, s.db.QueryRowContext(ctx, `SELECT recipient, sender, task, transport FROM delivery WHERE id = ? AND channel = 'item' AND item = ?`,
			id, tc.item).Scan(&to, &sender, &task, &state))

		if to != tc.to || sender != tc.author || task != tc.at || state != "read" {
			t.Errorf("%s comment on #%d: to %q sender %q task %q state %q, want to %q task %q", tc.author, tc.item, to, sender, task, state, tc.to, tc.at)
		}
	}

	first, err := s.AddComment(ctx, issue, AuthorUser, "again", 0)
	noErr(t, err)

	if _, err = s.AddComment(ctx, part, RoleForeman, "reply", first); !errors.Is(err, ErrInvalid) {
		t.Errorf("reply to a comment of another item: %v, want invalid", err)
	}

	reply, err := s.AddComment(ctx, issue, RoleSteward, "reply", first)
	noErr(t, err)

	var replyTo int64

	noErr(t, s.db.QueryRowContext(ctx, `SELECT reply_to FROM delivery WHERE id = ?`, reply).Scan(&replyTo))

	if replyTo != first {
		t.Errorf("reply_to %d, want %d", replyTo, first)
	}
}

func TestUnknownStepAndResult(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)
	steps := rows(t, s, "item_step")

	if _, err := s.StartStep(ctx, id, "deploy", RoleCoder, Tier{}); !errors.Is(err, ErrInvalid) || rows(t, s, "item_step") != steps {
		t.Fatal("unknown step", err)
	}

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "sonnet"})
	noErr(t, err)

	if _, err = s.EndStep(ctx, code.ID, &End{Result: "zzz"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("unknown result", err)
	}

	var result string

	noErr(t, s.db.QueryRowContext(ctx, `SELECT result FROM item_step WHERE id = ?`, code.ID).Scan(&result))

	if result != "" {
		t.Fatalf("result stored: %q", result)
	}
}

func TestUnknownAuthorAndArtifactKind(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	if _, err := s.AddComment(ctx, id, "zzz", "text", 0); !errors.Is(err, ErrInvalid) || commentRows(t, s) != 0 {
		t.Fatal("unknown author", err)
	}

	if _, err := s.AddArtifact(ctx, &Artifact{Item: id, Kind: "zzz", Path: "a"}); !errors.Is(err, ErrInvalid) || rows(t, s, "item_artifact") != 0 {
		t.Fatal("unknown artifact kind", err)
	}
}

func TestUnknownWaitingReason(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")
	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))

	if err := s.SetState(ctx, id, RolePatrol, StateWaiting, Waiting{Reason: "zzz"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("unknown waiting reason", err)
	}

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateGroomed || i.Waiting.Reason != "" {
		t.Fatalf("issue %+v", i)
	}
}

func TestUnknownState(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")
	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))

	if err := s.SetState(ctx, id, RolePatrol, "zzz", Waiting{}); !errors.Is(err, ErrState) {
		t.Fatal("unknown state", err)
	}

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateGroomed {
		t.Fatalf("issue %+v", i)
	}
}

func TestLandMoveClearsWhenTheIssueReopens(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	noErr(t, s.SetLandMove(ctx, id, "fast-forwarding main"))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.Move != "" {
		t.Fatalf("land move %q after the issue reopened", i.Move)
	}
}

func TestSetLandedClearsMove(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	noErr(t, s.SetLandMove(ctx, id, "fast-forwarding main"))
	noErr(t, s.SetLanded(ctx, id, "abc123"))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	eq(t, "move", i.Move, "")
}

// itemIn is an issue put straight into state.
func itemIn(t *testing.T, s *Store, state State) int64 {
	t.Helper()

	id := working(t, s)
	w := Waiting{}

	if state == StateWaiting {
		w = Waiting{Reason: WaitDep, Ref: "#99"}
	}

	var into any
	if state == StateMerged {
		into = file(t, s, "the merge target")
	}

	_, err := s.db.ExecContext(t.Context(), `UPDATE item SET state = ?, waiting_reason = ?, waiting_ref = ?,
		merged_into = ? WHERE id = ?`, state, w.Reason, w.Ref, into, id)
	noErr(t, err)

	return id
}

func TestSetLandedAllFromOpenStates(t *testing.T) {
	t.Parallel()

	for state, lands := range map[State]bool{
		StateNew: true, StateGroomed: true, StateWaiting: true, StateWorking: true, StateAsking: true,
		StateLanded: false, StateMerged: false, StateDone: false, StateWontfix: false,
	} {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			ctx := t.Context()
			id := itemIn(t, s, state)
			err := s.SetLandedAll(ctx, []Landing{{ID: id, SHA: "abc123"}})

			i, gerr := s.Get(ctx, id)
			noErr(t, gerr)

			if !lands {
				if !errors.Is(err, ErrState) || i.State != state || i.SHA != "" {
					t.Fatalf("land: %v; %s %q, want it refused", err, i.State, i.SHA)
				}

				return
			}

			noErr(t, err)

			if i.State != StateLanded || i.SHA != "abc123" || i.Waiting != (Waiting{}) {
				t.Fatalf("%s %q waiting %+v, want landed with its sha", i.State, i.SHA, i.Waiting)
			}
		})
	}
}

func TestLandMoveStaysUntilTheNextStepStarts(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	noErr(t, s.SetLandMove(ctx, id, "rebasing onto main"))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.Move != "rebasing onto main" {
		t.Fatalf("land move %q", i.Move)
	}

	_, err = s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "sonnet"})
	noErr(t, err)

	i, err = s.Get(ctx, id)
	noErr(t, err)

	if i.Move != "" {
		t.Fatalf("land move %q after a step started", i.Move)
	}

	if err = s.SetLandMove(ctx, 9999, "committing"); !errors.Is(err, ErrNoItem) {
		t.Fatal("a move on a missing issue", err)
	}
}

func TestLandIntentEndsWithTheLanding(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	landed, deleted := working(t, s), working(t, s)

	noErr(t, s.SetLandIntent(ctx, LandIntent{Item: landed, Phase: LandPhaseMain, SHA: "abc"}))
	noErr(t, s.SetLandIntent(ctx, LandIntent{Item: landed, Phase: LandPhaseLocal, SHA: "abc", Local: "def"}))
	noErr(t, s.SetLandIntent(ctx, LandIntent{Item: deleted, Phase: LandPhaseMain, SHA: "123"}))

	want := LandIntent{Item: landed, Phase: LandPhaseLocal, SHA: "abc", Local: "def"}
	if li, ok, err := s.LandIntent(ctx, landed); err != nil || !ok || li != want {
		t.Fatalf("land intent %+v %t %v, want %+v", li, ok, err, want)
	}

	wantLandIntents(t, s, landed, deleted)
	noErr(t, s.SetLanded(ctx, landed, "abc"))
	wantLandIntents(t, s, deleted)

	for _, to := range []State{StateLanded, StateDone} {
		noErr(t, s.SetState(ctx, deleted, RolePatrol, to, Waiting{}))
	}

	noErr(t, s.Delete(ctx, t.TempDir(), deleted))
	wantLandIntents(t, s)
}

// wantLandIntents fails unless the stored land intents are of the items ids, in order.
func wantLandIntents(t *testing.T, s *Store, ids ...int64) {
	t.Helper()

	lis, err := s.LandIntents(t.Context())
	noErr(t, err)

	got := make([]int64, 0, len(lis))
	for _, li := range lis {
		got = append(got, li.Item)
	}

	if !slices.Equal(got, ids) {
		t.Fatalf("land intents of %v, want %v", got, ids)
	}
}

func TestEndStepStoresBase(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	chk, err := s.StartStep(ctx, id, StepChecks, RolePatrol, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, chk.ID, &End{Result: ResPassed, Tree: "t1", Base: "b1"})
	noErr(t, err)

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone, Tree: "t1"})
	noErr(t, err)

	for name, load := range map[string]func() ([]Step, error){
		"attempt": func() ([]Step, error) { return s.Steps(ctx, id, 0) },
		"all":     func() ([]Step, error) { return s.AllSteps(ctx, id) },
	} {
		steps, lerr := load()
		noErr(t, lerr)

		if len(steps) != 2 || steps[0].Base != "b1" || steps[1].Base != "" {
			t.Fatalf("%s: steps %+v", name, steps)
		}
	}
}

func TestSteps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "sonnet"})
	noErr(t, err)

	ok, err := s.EndStep(ctx, code.ID, &End{Result: "done", Output: Output{Subject: "Fix x", Unmet: []string{"browser"}}, Tokens: 9})
	noErr(t, err)

	again, err := s.EndStep(ctx, code.ID, &End{Result: "done"})
	noErr(t, err)

	if !ok || again {
		t.Fatalf("end %t, second end %t", ok, again)
	}

	rev, err := s.StartStep(ctx, id, StepReview, "reviewer", Tier{Model: "opus"})
	noErr(t, err)
	_, err = s.EndStep(ctx, rev.ID, &End{Result: "findings", Output: Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Path: "a.go", Line: 3, Text: "nil"}}}})
	noErr(t, err)

	code2, err := s.StartStep(ctx, id, StepCode, "coder", Tier{Model: "sonnet"})
	noErr(t, err)

	if code2.Round != 2 {
		t.Fatalf("second code round %d", code2.Round)
	}

	steps, err := s.Steps(ctx, id, 0)
	noErr(t, err)

	if len(steps) != 3 || steps[0].Output.Unmet[0] != "browser" || steps[1].Output.Findings[0].Line != 3 || steps[2].Ended != 0 {
		t.Fatalf("steps %+v", steps)
	}

	brief, err := s.Brief(ctx, id, "coder")
	noErr(t, err)

	if !strings.Contains(brief, "review round 1 blockers to fix:\n- a.go:3 — nil") {
		t.Fatalf("coder brief lacks the blockers:\n%s", brief)
	}

	_, err = s.EndStep(ctx, code2.ID, &End{Result: "done"})
	noErr(t, err)

	chk, err := s.StartStep(ctx, id, StepChecks, RolePatrol, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, chk.ID, &End{Result: "failed", Output: Output{Report: "lint failed", Log: "x_test.go:9: missing t.Parallel"}})
	noErr(t, err)

	brief, err = s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	if !strings.Contains(brief, "checks: failed\nlint failed\nx_test.go:9: missing t.Parallel") {
		t.Fatalf("coder brief lacks the failed checks log:\n%s", brief)
	}
}

func TestCoderBriefDropsChecksOlderThanAReview(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	end := func(step, role, result string, out *Output) {
		st, err := s.StartStep(ctx, id, step, role, Tier{})
		noErr(t, err)
		_, err = s.EndStep(ctx, st.ID, &End{Result: result, Output: *out})
		noErr(t, err)
	}
	logged := func(when string, want bool) {
		t.Helper()

		brief, err := s.Brief(ctx, id, RoleCoder)
		noErr(t, err)

		if strings.Contains(brief, "fail.log") != want {
			t.Errorf("%s: want the log %t, coder brief:\n%s", when, want, brief)
		}
	}

	end(StepCode, RoleCoder, ResDone, &Output{})
	end(StepChecks, RolePatrol, ResFailed, &Output{Log: "fail.log"})
	logged("right after the failure", true)

	end(StepCode, RoleCoder, ResLost, &Output{})
	end(StepReview, RoleReviewer, ResLost, &Output{})
	logged("after a lost code round and a review without a verdict", true)

	end(StepReview, RoleReviewer, ResFindings, &Output{})
	logged("after a review verdict", false)

	end(StepChecks, RolePatrol, ResFailed, &Output{Log: "fail.log"})
	end(StepCode, RoleCoder, ResDone, &Output{})
	logged("after a done code round", false)
}

func TestCoderBriefListsReviewShoulds(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	issue := working(t, s)

	part, err := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "p"})
	noErr(t, err)
	noErr(t, s.SetState(ctx, part, RolePatrol, StateWorking, Waiting{}))

	findings := []contract.Finding{
		{Severity: contract.SeverityBlocker, Path: "a.go", Line: 1, Text: "nil deref"},
		{Severity: contract.SeverityShould, Path: "b.go", Line: 2, Text: "missing test"},
		{Severity: contract.SeverityNit, Path: "c.go", Text: "wrap"},
		{Severity: contract.SeverityShould, Path: "d.go", Text: "taken at ship"},
		{Severity: contract.SeverityNit, Path: "e.go", Text: "sent away", Routed: "#9"},
	}

	for _, id := range []int64{issue, part} {
		ask, askErr := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Findings: findings[3:4],
			Options: []Option{{Key: "Ship", Label: "ship", Action: ActShip}}})
		noErr(t, askErr)
		_, askErr = s.AnswerPicked(ctx, ask, "Ship", "", nil, findings[3:4])
		noErr(t, askErr)

		// Ship leaves an issue waiting and a part working.
		if id == issue {
			noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
		}

		for _, step := range []struct{ name, role, result string }{{StepCode, RoleCoder, ResDone}, {StepReview, RoleReviewer, ResFindings}} {
			st, startErr := s.StartStep(ctx, id, step.name, step.role, Tier{})
			noErr(t, startErr)

			out := Output{}
			if step.name == StepReview {
				out.Findings = findings
			}

			_, endErr := s.EndStep(ctx, st.ID, &End{Result: step.result, Output: out})
			noErr(t, endErr)
		}

		// The runner starts the next code step before it builds the brief.
		_, runErr := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
		noErr(t, runErr)
	}

	for _, id := range []int64{issue, part} {
		brief, briefErr := s.Brief(ctx, id, RoleCoder)
		noErr(t, briefErr)

		for _, want := range []string{"review round 1 shoulds to fix:\n- b.go:2 — missing test", "review round 1 nits to fix:\n- c.go — wrap"} {
			if !strings.Contains(brief, want) {
				t.Errorf("brief of #%d lacks %q:\n%s", id, want, brief)
			}
		}

		if strings.Contains(brief, "taken at ship") || strings.Contains(brief, "sent away") {
			t.Errorf("brief of #%d lists an accepted or routed finding:\n%s", id, brief)
		}
	}
}

func TestCoderBriefKeepsShouldsOnCodeRerun(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	run := func(step, role, result string, findings ...contract.Finding) {
		st, err := s.StartStep(ctx, id, step, role, Tier{})
		noErr(t, err)

		if result != "" {
			_, err = s.EndStep(ctx, st.ID, &End{Result: result, Output: Output{Findings: findings}})
			noErr(t, err)
		}
	}

	run(StepCode, RoleCoder, ResDone)
	run(StepReview, RoleReviewer, ResFindings,
		contract.Finding{Severity: contract.SeverityBlocker, Path: "a.go", Line: 1, Text: "nil deref"},
		contract.Finding{Severity: contract.SeverityShould, Path: "b.go", Line: 2, Text: "missing test"})
	run(StepCode, RoleCoder, ResLost)
	run(StepCode, RoleCoder, "")

	brief, err := s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	for _, want := range []string{"review round 1 blockers to fix:\n- a.go:1 — nil deref", "review round 1 shoulds to fix:\n- b.go:2 — missing test"} {
		if !strings.Contains(brief, want) {
			t.Errorf("coder brief lacks %q:\n%s", want, brief)
		}
	}

	run(StepCode, RoleCoder, ResDone)

	brief, err = s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	if strings.Contains(brief, "to fix") {
		t.Errorf("coder brief lists answered findings:\n%s", brief)
	}

	designer, err := s.Brief(ctx, id, RoleDesigner)
	noErr(t, err)

	if !strings.Contains(designer, "a.go:1") || strings.Contains(designer, "shoulds to fix") {
		t.Errorf("designer brief:\n%s", designer)
	}

	run(StepDesign, RoleDesigner, ResFindings, contract.Finding{Severity: contract.SeverityShould, Path: "c.tsx", Text: "clipped"})
	run(StepChecks, RolePatrol, ResFailed)

	for range 2 {
		run(StepCode, RoleCoder, "")

		brief, err = s.Brief(ctx, id, RoleCoder)
		noErr(t, err)

		if !strings.Contains(brief, "c.tsx — clipped") {
			t.Errorf("coder brief lacks the design should:\n%s", brief)
		}
	}
}

func TestCoderBriefNamesFilesOutsideThePlan(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)

	texts := map[string]string{"x.go": "outside", "y.go": "outside", "CLAUDE.md": "extra_files cannot"}
	findings := make([]contract.Finding, 0, len(texts))

	for p, text := range texts {
		findings = append(findings, contract.Finding{Check: contract.CheckPlan, Severity: contract.SeverityBlocker, Path: p, Text: text})
	}

	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone, Output: Output{Findings: findings}})
	noErr(t, err)

	brief, err := s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	if !strings.Contains(brief, "files outside the plan from your last code round") || !strings.Contains(brief, "- x.go") ||
		!strings.Contains(brief, "extra_files cannot") {
		t.Fatalf("coder brief lacks an unplanned file or its reason:\n%s", brief)
	}

	retry, err := s.StartStep(ctx, id, StepPlan, RoleArchitect, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, retry.ID, &End{Result: ResPlan, Output: Output{
		Plan: &Plan{Files: []contract.File{{Path: "y.go"}, {Path: "CLAUDE.md"}}},
	}})
	noErr(t, err)

	brief, err = s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	_, listed, _ := strings.Cut(brief, "files outside the plan")
	if !strings.Contains(listed, "- x.go") || strings.Contains(listed, "- y.go") || !strings.Contains(listed, "y.go") {
		t.Fatalf("coder brief after a plan naming y.go:\n%s", brief)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go", "x.go")))
	later, err := s.StartStep(ctx, id, StepGroom, RoleLead, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, later.ID, &End{Result: ResGroomed})
	noErr(t, err)

	brief, err = s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	_, listed, _ = strings.Cut(brief, "this round follows files outside the plan")
	if strings.Contains(listed, "- x.go") || !strings.Contains(listed, "x.go") {
		t.Fatalf("coder brief after a plan and a groom naming all:\n%s", brief)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	chk, err := s.StartStep(ctx, id, StepChecks, RolePatrol, Tier{})
	noErr(t, err)
	_, err = s.EndStep(ctx, chk.ID, &End{Result: ResPassed})
	noErr(t, err)

	brief, err = s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	if strings.Contains(brief, "files outside the plan") {
		t.Fatalf("coder brief keeps the unplanned file after checks:\n%s", brief)
	}
}

func TestBriefDesignChecks(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	brief, err := s.Brief(ctx, id, RoleDesigner)
	noErr(t, err)

	if strings.Contains(brief, "checks of the page") {
		t.Fatalf("designer brief without a plan:\n%s", brief)
	}

	_, err = s.db.ExecContext(ctx, `INSERT INTO item_doc (item, kind, version, at, actor, body) VALUES (?, ?, 1, 1, 'x', ?)`,
		id, DocPlan, `{"cause":"a.go:1","design_checks":["the pose reads on the robot"]}`)
	noErr(t, err)

	brief, err = s.Brief(ctx, id, RoleDesigner)
	noErr(t, err)

	if !strings.Contains(brief, "checks of the page:\n- the pose reads on the robot") {
		t.Fatalf("designer brief lacks the check:\n%s", brief)
	}

	brief, err = s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	if strings.Contains(brief, "checks of the page") {
		t.Fatalf("coder brief carries the design check:\n%s", brief)
	}

	_, err = s.db.ExecContext(ctx, `INSERT INTO item_doc (item, kind, version, at, actor, body) VALUES (?, ?, 100, 1, 'x', ?)`,
		id, DocGroom, `{"cause":"a.go:1","staffing":{"experts":["sage"]}}`)
	noErr(t, err)

	for role, want := range map[string]bool{RoleDesigner: false, RoleCoder: true} {
		brief, err = s.Brief(ctx, id, role)
		noErr(t, err)

		if !strings.Contains(brief, "cause: a.go:1") || strings.Contains(brief, "sage") != want {
			t.Fatalf("%s brief, experts wanted %t:\n%s", role, want, brief)
		}
	}
}

func TestPlannedPaths(t *testing.T) {
	t.Parallel()

	plan := Step{Step: StepPlan, Result: ResPlan, Output: Output{Plan: &Plan{Files: []contract.File{{Path: "a.go"}, {Path: "b.go"}}}}}
	open := Step{Step: StepPlan, Result: ResWontfix}

	groomed := []string{"CLAUDE.md", "scripts/g.sh", "g.go"}
	if got := PlannedPaths([]Step{open, plan}, groomed); !slices.Equal(got, []string{"a.go", "b.go", "CLAUDE.md", "scripts/g.sh"}) {
		t.Fatalf("plan steps %v", got)
	}

	if got := PlannedPaths([]Step{open}, []string{"g.go"}); !slices.Equal(got, []string{"g.go"}) {
		t.Fatalf("groom files %v", got)
	}

	if got := PlannedPaths(nil, nil); len(got) != 0 {
		t.Fatalf("nothing %v", got)
	}

	code := Step{Step: StepCode, Result: ResDone, Output: Output{Changed: []string{"c.go"}}}
	blocked := Step{Step: StepCode, Result: ResBlocked}

	if got := TouchedPaths([]Step{plan, code, blocked}, nil); !slices.Equal(got, []string{"c.go"}) {
		t.Fatalf("after code %v", got)
	}

	if got := TouchedPaths([]Step{plan, blocked}, nil); !slices.Equal(got, []string{"a.go", "b.go"}) {
		t.Fatalf("before code %v", got)
	}
}

func TestAskChecks(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	for _, a := range []Ask{
		{Item: id, Question: "", Options: []Option{{Key: "A", Label: "x", Action: ActLand}}},
		{Item: id, Question: "q"},
		{Item: id, Question: "q", Options: []Option{{Key: "A", Label: "x", Action: "explode"}}},
		{Item: id, Question: "q", Options: []Option{{Key: "A", Label: "x", Action: ActLand}, {Key: "A", Label: "y", Action: ActDrop}}},
	} {
		if _, err := s.AskUser(ctx, &a); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", a, err)
		}
	}
}

func TestAnswer(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "land as is?", Options: []Option{
		{Key: "A", Label: "land", Action: ActLand}, {Key: "B", Label: "other", Action: ActReply},
	}})
	noErr(t, err)

	if _, err = s.Answer(ctx, ask, "C", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}

	if _, err = s.Answer(ctx, ask, "B", " "); !errors.Is(err, ErrInvalid) {
		t.Fatal("a reply option without text", err)
	}

	opt, err := s.Answer(ctx, ask, "A", "")
	noErr(t, err)

	if opt.Action != ActLand {
		t.Fatalf("picked %+v", opt)
	}

	if _, err = s.Answer(ctx, ask, "A", ""); !errors.Is(err, ErrState) {
		t.Fatal("answered twice", err)
	}

	brief, err := s.Brief(ctx, id, RoleArchitect)
	noErr(t, err)

	if !strings.Contains(brief, "land as is? → A") {
		t.Fatalf("architect brief lacks the answer:\n%s", brief)
	}
}

func TestAnswerPick(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, text string
		pick       []string
		want       string // "" refuses the answer
	}{
		{"name in the list", "bob", []string{"ann", "bob"}, "bob"},
		{"unknown name", "eve", []string{"ann", "bob"}, ""},
		{"missing name", " ", []string{"ann", "bob"}, ""},
		{"name without a list", "bob", nil, ""},
		{"no reviewer", NoReviewer, []string{"ann", "bob"}, NoReviewer},
		{"no reviewer without a list", NoReviewer, nil, ""},
		{"two names in the list", "ann,bob", []string{"ann", "bob"}, "ann,bob"},
		{"a name off the list", "ann,eve", []string{"ann", "bob"}, ""},
		{"no reviewer with a name", NoReviewer + ",ann", []string{"ann", "bob"}, ""},
		{"a repeated name", "ann,ann", []string{"ann", "bob"}, ""},
	} {
		reviewer, open, err := answerShip(t, tc.pick, tc.text)
		refused := tc.want == ""

		if errors.Is(err, ErrInvalid) != refused || reviewer != tc.want || open != refused {
			t.Errorf("%s: %v, reviewer %q, ask open %v; want reviewer %q, refused %v", tc.name, err, reviewer, open, tc.want, refused)
		}
	}

	if reviewer, _, err := answerShip(t, nil, ""); err != nil || reviewer != "" {
		t.Errorf("a ship option without a list: %v, reviewer %q", err, reviewer)
	}
}

// answerShip answers a ship option holding pick with text; it returns the item's reviewer and whether the ask is open.
func answerShip(t *testing.T, pick []string, text string) (reviewer string, open bool, err error) {
	t.Helper()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	ask, aerr := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Options: []Option{
		{Key: "Ship", Label: "ship", Action: ActShip, Pick: pick},
	}})
	noErr(t, aerr)

	_, err = s.Answer(ctx, ask, "Ship", text)

	i, gerr := s.Get(ctx, id)
	noErr(t, gerr)

	asks, gerr := s.Asks(ctx, id)
	noErr(t, gerr)

	return i.Extra.Reviewer, len(asks) == 1 && asks[0].Answered == 0 && i.State == StateAsking, err
}

func TestLandLeavesFindingsAsIs(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	var clock int64 = 1000

	s.now = func() time.Time { return time.Unix(clock, 0) }

	round := func(step, role string, out Output) *Step {
		clock++
		st, err := s.StartStep(ctx, id, step, role, Tier{Model: "opus"})
		noErr(t, err)

		clock++
		_, err = s.EndStep(ctx, st.ID, &End{Result: ResFindings, Output: out})
		noErr(t, err)

		return &st
	}
	wantAccepted := func(role string, want bool) {
		t.Helper()

		brief, err := s.Brief(ctx, id, role)
		noErr(t, err)

		got := strings.Contains(brief, "left as is by the user's Land; not blockers:\n- a.go:4 — wrap\n- b.go — pad")
		// The coder's brief lists a later round's nit to fix.
		if got != want || role != RoleCoder && strings.Contains(brief, "late nit") {
			t.Fatalf("%s brief, want listed %t:\n%s", role, want, brief)
		}
	}

	rev := round(StepReview, RoleReviewer, Output{Findings: []contract.Finding{
		{Severity: contract.SeverityShould, Path: "a.go", Line: 4, Text: "wrap"}, {Severity: contract.SeverityNit, Path: "b.go", Text: "pad"},
	}})

	for _, role := range []string{RoleReviewer, RoleDesigner, RoleCoder} {
		wantAccepted(role, false)
	}

	ask, err := s.AskUser(ctx, &Ask{Item: id, Step: rev.ID, Question: "land?", Options: []Option{{Key: "Land", Label: "land", Action: ActLand}}})
	noErr(t, err)

	clock++
	_, err = s.Answer(ctx, ask, "Land", "")
	noErr(t, err)

	round(StepReview, RoleReviewer, Output{Findings: []contract.Finding{{Severity: contract.SeverityNit, Text: "late nit"}}})

	for _, role := range []string{RoleReviewer, RoleDesigner} {
		wantAccepted(role, true)
	}

	wantAccepted(RoleCoder, false)
}

func TestAnswerTree(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	for _, tree := range []string{"abc123", ""} {
		id := working(t, s)

		ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "land?", Options: []Option{{Key: "A", Label: "land", Action: ActLand}}})
		noErr(t, err)

		if tree == "" {
			if _, err = s.AnswerTree(ctx, ask, "A", tree); !errors.Is(err, ErrInvalid) {
				t.Fatalf("a phone's land without a tree: %v", err)
			}

			_, err = s.Answer(ctx, ask, "A", "go")
		} else {
			_, err = s.AnswerTree(ctx, ask, "A", tree)
		}

		noErr(t, err)

		asks, err := s.Asks(ctx, id)
		noErr(t, err)

		if len(asks) != 1 || asks[0].Answered == 0 || asks[0].AnswerKey != "A" || asks[0].Tree != tree {
			t.Errorf("asks %+v, want tree %q", asks, tree)
		}
	}
}

func TestNewTakeClosesAsks(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "land?", Options: []Option{{Key: "A", Label: "land", Action: ActLand}}})
	noErr(t, err)
	noErr(t, s.SetState(ctx, id, "steward", StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, id, "steward", StateWorking, Waiting{}))

	asks, err := s.Asks(ctx, id)
	noErr(t, err)

	if len(asks) != 1 || asks[0].Answered == 0 || asks[0].AnswerKey != AnswerClosed {
		t.Fatalf("asks %+v", asks)
	}

	if _, err = s.Answer(ctx, ask, "A", ""); !errors.Is(err, ErrState) {
		t.Fatal("answered a closed ask", err)
	}
}

func TestDesignerBrief(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	_, err := s.AddComment(ctx, id, AuthorUser, "and that?", 0)
	noErr(t, err)
	_, err = s.AddArtifact(ctx, &Artifact{Item: id, Kind: ArtShot, Path: "files/now.png"})
	noErr(t, err)

	var last int64

	for _, p := range []string{"mock-1.png", "mock-2.png"} {
		st, serr := s.StartStep(ctx, id, StepMockup, RoleDesigner, Tier{Model: "opus"})
		noErr(t, serr)

		_, err = s.AddArtifact(ctx, &Artifact{Item: id, Step: st.ID, Kind: ArtMockup, Path: p})
		noErr(t, err)
		_, err = s.EndStep(ctx, st.ID, &End{Result: ResDone})
		noErr(t, err)

		last = st.ID
	}

	brief, err := s.Brief(ctx, id, RoleDesigner)
	noErr(t, err)

	if !strings.Contains(brief, "user files:\n- files/now.png") || !strings.Contains(brief, "last mockup, not approved:\n- mock-2.png\n") ||
		strings.Contains(brief, "mock-1.png") || !strings.Contains(brief, "user: and that?") {
		t.Fatalf("designer brief:\n%s", brief)
	}

	ask, err := s.AskUser(ctx, &Ask{Item: id, Step: last, Question: "mockup?", Options: []Option{
		{Key: "A", Label: "approve", Action: ActApprove}, {Key: "B", Label: "change", Action: ActReply},
	}})
	noErr(t, err)
	_, err = s.Answer(ctx, ask, "A", "")
	noErr(t, err)
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	st, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "opus"})
	noErr(t, err)
	_, err = s.EndStep(ctx, st.ID, &End{Result: ResDone, Output: Output{PageChecks: []contract.PageCheck{{N: 1, Line: "shows", Saw: "it", Passed: true}}}})
	noErr(t, err)

	brief, err = s.Brief(ctx, id, RoleDesigner)
	noErr(t, err)

	if !strings.Contains(brief, "\n- passed: shows") || !strings.Contains(brief, "approved mockup:\n- mock-2.png") || !strings.Contains(brief, "mockup? → A") {
		t.Fatalf("designer brief after approval:\n%s", brief)
	}
}

func TestGroomMockupOnlyCheck(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	withFix := groom("S", "a.go")
	withFix.MockupOnly = true

	if err := s.PutGroom(ctx, id, "lead", withFix); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a mockup-only groom with a fix: %v", err)
	}

	if err := s.PutGroom(ctx, id, "lead", groom("S")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a plain groom with no fix: %v", err)
	}

	only := groom("S")
	only.MockupOnly = true
	noErr(t, s.PutGroom(ctx, id, "lead", only))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateGroomed || !i.Shape.MockupOnly || len(i.Files) != 0 {
		t.Fatalf("mockup-only groom %+v", i)
	}
}

func TestMockupOnlyShapeAndRoute(t *testing.T) {
	t.Parallel()

	sh := mockupOnlyShape(DeriveShape("bug", SizeL, []string{"app/x.go"}, false, nil, nil))
	want := Shape{MockupOnly: true, Architect: ReviewOpus, Coder: ReviewOpus, Review: ReviewNone, Design: DesignMockup, Land: LandAuto,
		Effort: Efforts{Architect: sh.Effort.Architect, Coder: sh.Effort.Coder}}

	if sh != want {
		t.Fatalf("shape %+v, want %+v", sh, want)
	}

	if got := Route(KindIssue, &sh); !slices.Equal(got, []string{StepTriage, StepGroom, StepMockup}) {
		t.Fatalf("route %v", got)
	}
}

func TestDeriveShapeReloadTaps(t *testing.T) {
	t.Parallel()

	files := []string{"app/x.go"}

	if got := DeriveShape("bug", "S", files, false, nil, nil); got.Land != LandAuto || got.Reload {
		t.Fatalf("no staffing: %+v", got)
	}

	sh := DeriveShape("bug", "S", files, false, &Staffing{Reload: true}, nil)
	if sh.Land != LandTap || !sh.Reload {
		t.Fatalf("staffing reload: %+v, want a tap with Reload", sh)
	}

	if cut := mockupOnlyShape(sh); cut.Reload || cut.Land != LandAuto {
		t.Fatalf("mockup-only keeps %+v", cut)
	}
}

func TestNeedsReload(t *testing.T) {
	t.Parallel()

	for p, want := range map[string]bool{
		"app/x.go": true, "ui/a.tsx": true, "cmux/patrol.js": true, "app": true,
		"docs/x.md": false, "application/x": false, "scripts/areas/a/job": false,
	} {
		if got := NeedsReload(p); got != want {
			t.Errorf("NeedsReload(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestCheckAskSwitch(t *testing.T) {
	t.Parallel()

	land := Option{Key: "Land", Label: "land", Action: ActLand}
	reload := Option{Key: "Reload", Label: "reload", Action: ActLand, Switch: true, On: true}
	rework := Option{Key: "Rework", Label: "rework", Action: ActReply}

	for name, c := range map[string]struct {
		opts []Option
		ok   bool
	}{
		"after a land option":  {[]Option{land, reload, rework}, true},
		"first":                {[]Option{reload, land}, false},
		"after a reply option": {[]Option{rework, reload}, false},
		"on without switch":    {[]Option{land, {Key: "x", Label: "x", Action: ActLand, On: true}}, false},
		"required switch":      {[]Option{land, {Key: "x", Label: "x", Action: ActLand, Switch: true, On: true, Required: true}}, true},
		"required without on":  {[]Option{land, {Key: "x", Label: "x", Action: ActLand, Switch: true, Required: true}}, false},
		"required no switch":   {[]Option{land, {Key: "x", Label: "x", Action: ActLand, On: true, Required: true}}, false},
	} {
		err := checkAsk(&Ask{Question: "q", Options: c.opts})
		if (err == nil) != c.ok {
			t.Errorf("%s: %v, want ok %v", name, err, c.ok)
		}
	}
}

func TestIssueWorkingToDone(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	id := working(t, s)

	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateDone, Waiting{}))

	i, err := s.Get(t.Context(), id)
	noErr(t, err)

	if i.State != StateDone || i.Closed == 0 {
		t.Fatalf("issue %+v", i)
	}
}

// depOf is an issue whose groom names dep.
func depOf(t *testing.T, s *Store, dep int64) int64 {
	t.Helper()

	id := file(t, s, "dependent")
	g := groom("S", "a.go")
	g.Deps = []int64{dep}
	noErr(t, s.PutGroom(t.Context(), id, RoleLead, g))

	return id
}

func TestBriefListsApprovedDepMockup(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	dep := working(t, s)
	id := depOf(t, s, dep)

	st, err := s.StartStep(ctx, dep, StepMockup, RoleDesigner, Tier{Model: "opus"})
	noErr(t, err)
	_, err = s.AddArtifact(ctx, &Artifact{Item: dep, Step: st.ID, Kind: ArtMockup, Path: "dep-mock.png"})
	noErr(t, err)
	_, err = s.EndStep(ctx, st.ID, &End{Result: ResDone})
	noErr(t, err)

	title := fmt.Sprintf("approved mockup of #%d:\n- dep-mock.png", dep)

	check := func(wantListed bool) {
		t.Helper()

		for _, role := range []string{RoleArchitect, RoleCoder, RoleDesigner} {
			brief, berr := s.Brief(ctx, id, role)
			noErr(t, berr)

			if strings.Contains(brief, title) != wantListed || !wantListed && strings.Contains(brief, "dep-mock.png") {
				t.Fatalf("%s brief, listed want %v:\n%s", role, wantListed, brief)
			}
		}
	}

	check(false)

	ask, err := s.AskUser(ctx, &Ask{Item: dep, Step: st.ID, Question: "mockup?", Options: []Option{
		{Key: "A", Label: "approve", Action: ActApprove}, {Key: "B", Label: "change", Action: ActReply},
	}})
	noErr(t, err)

	check(false)

	_, err = s.Answer(ctx, ask, "A", "")
	noErr(t, err)

	check(true)

	brief, err := s.Brief(ctx, dep, RoleArchitect)
	noErr(t, err)

	own := "approved mockup:\n- dep-mock.png"
	if !strings.Contains(brief, own) {
		t.Fatalf("the architect misses the item's own mockup:\n%s", brief)
	}
}

func TestDesignMockup(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	has := func(id int64, want string, wantHas bool) {
		t.Helper()

		got, err := s.DesignMockup(ctx, id)
		noErr(t, err)

		if got != wantHas {
			t.Fatalf("%s: DesignMockup %v, want %v", want, got, wantHas)
		}
	}

	mockup := func(item int64, path string) int64 {
		t.Helper()

		st, err := s.StartStep(ctx, item, StepMockup, RoleDesigner, Tier{Model: "opus"})
		noErr(t, err)
		_, err = s.AddArtifact(ctx, &Artifact{Item: item, Step: st.ID, Kind: ArtMockup, Path: path})
		noErr(t, err)
		_, err = s.EndStep(ctx, st.ID, &End{Result: ResDone})
		noErr(t, err)

		return st.ID
	}

	dep := working(t, s)
	id := depOf(t, s, dep)

	has(id, "no mockup", false)

	step := mockup(dep, "dep-mock.png")

	has(id, "unapproved dep mockup", false)

	ask, err := s.AskUser(ctx, &Ask{Item: dep, Step: step, Question: "mockup?", Options: []Option{
		{Key: "A", Label: "approve", Action: ActApprove}, {Key: "B", Label: "change", Action: ActReply},
	}})
	noErr(t, err)
	_, err = s.Answer(ctx, ask, "A", "")
	noErr(t, err)

	has(id, "approved dep mockup", true)

	own := working(t, s)

	has(own, "item without a groom", false)

	mockup(own, "own-mock.png")

	has(own, "own mockup round", true)
}

func TestPruneKeepsDepOfOpenIssue(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	dep := working(t, s)

	noErr(t, s.SetState(ctx, dep, RolePatrol, StateDone, Waiting{}))

	id := depOf(t, s, dep)
	after := s.now().Unix() + 10

	if gone, err := s.Prune(ctx, t.TempDir(), KindIssue, after, false); err != nil || slices.Contains(gone, dep) {
		t.Fatalf("pruned %v %v, want the dep kept while #%d is open", gone, err, id)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))

	if gone, err := s.Prune(ctx, t.TempDir(), KindIssue, after, false); err != nil || !slices.Contains(gone, dep) {
		t.Fatalf("pruned %v %v, want the dep gone once #%d settled", gone, err, id)
	}
}

func TestSettledMatchesPrune(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	dep := working(t, s)
	closed := working(t, s)

	noErr(t, s.SetState(ctx, dep, RolePatrol, StateDone, Waiting{}))
	noErr(t, s.SetState(ctx, closed, RolePatrol, StateWontfix, Waiting{}))

	open := depOf(t, s, dep)
	unseen := markUnseen(t, s, "done", true, false)

	target, dup, parent, half := heldItems(t, s)

	if before, berr := s.Settled(ctx, KindIssue, s.now().Unix()-100, false); berr != nil || len(before) != 0 {
		t.Fatalf("settled %v %v before the cutoff, want none", before, berr)
	}

	after := s.now().Unix() + 10

	ids, err := s.Settled(ctx, KindIssue, after, false)
	noErr(t, err)

	// A dep of an open issue, the target of a merge and a parent are held.
	for id, want := range map[int64]bool{closed: true, dep: false, open: false, dup: true, target: false, half: true, parent: false} {
		if slices.Contains(ids, id) != want {
			t.Errorf("settled %v: #%d listed %t, want %t", ids, id, !want, want)
		}
	}

	wantUnseenReviews(t, s, after, unseen)

	gone, err := s.Prune(ctx, t.TempDir(), KindIssue, after, false)
	if err != nil || !slices.Equal(gone, ids) {
		t.Fatalf("pruned %v %v, want what Settled listed: %v", gone, err, ids)
	}
}

// wantUnseenReviews checks that Settled lists the unseen review only when unseen items go too.
func wantUnseenReviews(t *testing.T, s *Store, after, unseen int64) {
	t.Helper()

	if revs, err := s.Settled(t.Context(), KindReview, after, false); err != nil || slices.Contains(revs, unseen) {
		t.Fatalf("settled reviews %v %v, want the unseen #%d left out", revs, err, unseen)
	}

	if revs, err := s.Settled(t.Context(), KindReview, after, true); err != nil || !slices.Contains(revs, unseen) {
		t.Fatalf("settled reviews %v %v, want the unseen #%d listed when unseen items go too", revs, err, unseen)
	}
}

// heldItems settles a merge target with the issue merged into it, and a parent with its half.
func heldItems(t *testing.T, s *Store) (target, dup, parent, half int64) {
	t.Helper()

	ctx := t.Context()
	target, dup = working(t, s), file(t, s, "dup")
	noErr(t, s.Merge(ctx, dup, target, "lead"))
	noErr(t, s.SetState(ctx, target, RolePatrol, StateDone, Waiting{}))

	parent = working(t, s)

	half, err := s.File(ctx, &NewItem{Category: CategoryBug, Origin: OriginSteward, Parent: parent, Title: "half"})
	noErr(t, err)

	for _, id := range []int64{parent, half} {
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))
	}

	return target, dup, parent, half
}

func recordFor(t *testing.T, s *Store, item int64) int64 {
	t.Helper()

	seq, err := journal.Record(t.Context(), s.db, &journal.Event{Kind: "item.state", Actor: "patrol", Item: item})
	noErr(t, err)

	return seq
}

func eventCount(t *testing.T, s *Store, where string, args ...any) int {
	t.Helper()

	var n int

	noErr(t, s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM event WHERE `+where, args...).Scan(&n))

	return n
}

func clearSubscriptions(t *testing.T, s *Store) {
	t.Helper()

	_, err := s.db.ExecContext(t.Context(), `DELETE FROM subscription`)
	noErr(t, err)
}

func TestPruneDeletesItemEvents(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	clearSubscriptions(t, s)

	gone, kept := working(t, s), working(t, s)

	noErr(t, s.SetState(ctx, gone, RolePatrol, StateDone, Waiting{}))
	recordFor(t, s, gone)
	recordFor(t, s, kept)
	recordFor(t, s, 0)

	if ids, err := s.Prune(ctx, t.TempDir(), KindIssue, s.now().Unix()+10, false); err != nil || !slices.Contains(ids, gone) {
		t.Fatalf("pruned %v %v, want #%d gone", ids, err, gone)
	}

	if n := eventCount(t, s, `item = ?`, gone); n != 0 {
		t.Fatalf("%d events of the pruned item left", n)
	}

	if n := eventCount(t, s, `item = ?`, kept); n == 0 {
		t.Fatal("events of the kept item gone")
	}

	if n := eventCount(t, s, `item = 0`); n == 0 {
		t.Fatal("events without an item gone")
	}
}

func TestOrphanEventsMatchesPrune(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	clearSubscriptions(t, s)

	live := working(t, s)
	recordFor(t, s, 987654)
	recordFor(t, s, live)
	recordFor(t, s, 0)

	held := recordFor(t, s, 987655)

	// A cursor at the last event has not passed it: the gone item's event stays.
	_, err := s.db.ExecContext(ctx, `INSERT INTO subscription (subscriber, kind, text, seq, due, at, state, created)
		VALUES ('renovator', 'item.state', 'x', ?, 0, 0, 'open', 0)`, held)
	noErr(t, err)

	if n, cerr := s.OrphanEvents(ctx); cerr != nil || n != 1 {
		t.Fatalf("counted %d %v, want the one event of the gone item that no cursor waits on", n, cerr)
	}

	if _, err = s.Prune(ctx, t.TempDir(), KindIssue, s.now().Unix()+10, false); err != nil {
		t.Fatal(err)
	}

	if n, cerr := s.OrphanEvents(ctx); cerr != nil || n != 0 {
		t.Fatalf("counted %d %v after the prune", n, cerr)
	}

	if eventCount(t, s, `item = 987654`) != 0 || eventCount(t, s, `item = 987655`) != 1 || eventCount(t, s, `item = ?`, live) == 0 {
		t.Fatal("the prune did not delete exactly what was counted")
	}
}

func TestPruneSweepsOrphanEvents(t *testing.T) {
	t.Parallel()
	s := newStore(t)

	clearSubscriptions(t, s)
	recordFor(t, s, 987654)

	if ids, err := s.Prune(t.Context(), t.TempDir(), KindIssue, s.now().Unix()+10, false); err != nil || len(ids) != 0 {
		t.Fatalf("pruned %v %v, want nothing", ids, err)
	}

	if n := eventCount(t, s, `item = 987654`); n != 0 {
		t.Fatalf("%d orphan events left", n)
	}
}

func TestPruneKeepsEventsAnOpenSubscriptionWaitsOn(t *testing.T) {
	t.Parallel()
	s := newStore(t)

	clearSubscriptions(t, s)

	passed := recordFor(t, s, 987654)
	waited := recordFor(t, s, 987654)

	_, err := s.db.ExecContext(t.Context(), `INSERT INTO subscription (subscriber, kind, text, seq, state, created)
		VALUES ('renovator', 'item.state', 'x', ?, 'open', 0)`, waited)
	noErr(t, err)

	_, err = s.Prune(t.Context(), t.TempDir(), KindIssue, s.now().Unix()+10, false)
	noErr(t, err)

	if n := eventCount(t, s, `seq = ?`, passed); n != 0 {
		t.Fatalf("event below the open subscription's seq: %d left, want 0", n)
	}

	if n := eventCount(t, s, `seq = ?`, waited); n != 1 {
		t.Fatalf("event the open subscription waits on: %d left, want 1", n)
	}
}

func TestReviewerBriefHoldsTheLastDoneCode(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	const subjectLabel, linesLabel = "last done code step's subject", "last done code step's lines"

	briefWithout := func(role string, gone ...string) string {
		t.Helper()

		brief, berr := s.Brief(ctx, id, role)
		noErr(t, berr)

		for _, g := range gone {
			if strings.Contains(brief, g) {
				t.Fatalf("%s brief holds %q:\n%s", role, g, brief)
			}
		}

		return brief
	}

	briefWithout(RoleReviewer, subjectLabel, linesLabel, "last done code step's report", "the coder's own answer")

	code := func(res string, out Output) {
		t.Helper()

		st, serr := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "sonnet"})
		noErr(t, serr)
		_, serr = s.EndStep(ctx, st.ID, &End{Result: res, Output: out})
		noErr(t, serr)
	}

	out := func(prefix string, lines ...string) Output {
		return Output{
			Subject: prefix + " subject", Lines: lines, Report: prefix + " report",
			Unmet: []string{prefix + " unmet"}, DesignLines: []string{prefix + " design"},
			PageChecks: []contract.PageCheck{{N: 1, Line: prefix + " page", Saw: "a row"}},
		}
	}

	code(ResDone, out("Old", "old line"))
	code(ResDone, out("New", "first line", "second line"))
	code(ResBlocked, out("Blocked", "blocked line"))
	code(ResQuestion, out("Asked", "asked line"))

	brief := briefWithout(RoleReviewer, "Old ", "old line", "Blocked ", "blocked line", "Asked ", "asked line")
	want := subjectLabel + ": New subject\n" + linesLabel + ":\n- first line\n- second line\n" +
		"last done code step's report (the coder's own answer):\nNew report\n" +
		"done-when lines the coder says are unmet (the coder's own answer):\n- New unmet\n" +
		"done-when lines the coder leaves to the design step (the coder's own answer):\n- New design\n" +
		"page lines the coder walked (the coder's own answer):\n- not passed: New page — a row"

	if !strings.Contains(brief, want) {
		t.Fatalf("reviewer brief lacks the last done code step:\n%s", brief)
	}

	answer := []string{"New report", "New unmet", "New design"}
	briefWithout(RoleTester, answer...)
	briefWithout(RoleCoder, slices.Concat(answer, []string{subjectLabel, linesLabel, "New subject"})...)

	code(ResDone, Output{Granted: []string{"a.go"}, GrantedBy: map[string]FileGrant{"a.go": {By: GrantShould, Why: "tidy it"}}})
	code(ResDone, Output{Granted: []string{"b.go"}, GrantedBy: map[string]FileGrant{"b.go": {By: GrantCoder, Why: "it calls a"}}})

	code(ResDone, Output{Granted: []string{"c.go", "CLAUDE.md"}, GrantedBy: map[string]FileGrant{
		"c.go": {By: GrantOpen}, "CLAUDE.md": {By: GrantBlocker, Why: "stale"},
	}})

	granted := briefWithout(RoleReviewer, "c.go (")
	for _, line := range []string{"- a.go (should): tidy it", "- b.go (coder): it calls a", "- c.go", "- CLAUDE.md (blocker): stale"} {
		if !strings.Contains(granted, line) {
			t.Fatalf("reviewer brief lacks %q:\n%s", line, granted)
		}
	}
}

func TestUploadsKeepTheirComment(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)
	work := t.TempDir()
	doc := []Blob{{Name: "a.txt", Data: []byte("a")}}

	c, err := s.AddComment(ctx, id, AuthorUser, "see the file", 0)
	noErr(t, err)
	noErr(t, s.Attach(ctx, work, id, Owner{}, nil, doc))
	noErr(t, s.Attach(ctx, work, id, Owner{Comment: c}, nil, doc))

	arts, err := s.Artifacts(ctx, id)
	noErr(t, err)

	if len(arts) != 2 || arts[0].Comment != 0 || arts[1].Comment != c {
		t.Fatalf("artifacts %+v", arts)
	}

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	if got := cards[0].Artifacts; len(got) != 2 || got[1].Comment != c {
		t.Fatalf("board artifacts %+v", got)
	}
}

func TestDeleteSettledOnly(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)
	work := t.TempDir()

	if err := s.Delete(ctx, work, id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("open issue deleted: %v", err)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.Delete(ctx, work, id))

	if _, err := s.Get(ctx, id); err == nil {
		t.Fatal("issue still there")
	}
}

// openRows puts an open question, action and check about the item, and a proposal that stays open.
func openRows(t *testing.T, s *Store, id int64) {
	t.Helper()

	for _, row := range [][2]string{
		{bus.ChannelNote, bus.KindQuestion}, {bus.ChannelNote, bus.KindAction}, {bus.ChannelRun, bus.KindAction},
		{bus.ChannelNote, bus.KindProposal},
	} {
		_, err := bus.Insert(t.Context(), s.db, &bus.Row{At: 5, Channel: row[0], Kind: row[1], Item: id, Sender: "s", Recipient: "r",
			Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAnswer})
		noErr(t, err)
	}
}

func openCount(t *testing.T, s *Store, query string, id int64) int {
	t.Helper()

	var n int

	noErr(t, s.db.QueryRowContext(t.Context(), query, id).Scan(&n))

	return n
}

const (
	openConversations = `SELECT count(*) FROM delivery WHERE item = ? AND conversation = 'open' AND kind <> 'proposal'`
	closedSettled     = `SELECT count(*) FROM delivery WHERE item = ? AND conversation = 'closed' AND reason = 'item settled'
		AND closed_by = 'patrol' AND closed_at > 0`
	openSubscriptions = `SELECT count(*) FROM subscription WHERE item = ? AND state = 'open'`
)

func TestSettleClosesItemRows(t *testing.T) {
	t.Parallel()

	for _, to := range []State{StateDone, StateWontfix} {
		s := newStore(t)
		id := working(t, s)
		openRows(t, s, id)

		noErr(t, s.SetState(t.Context(), id, RolePatrol, to, Waiting{}))

		if n := openCount(t, s, openConversations, id); n != 0 {
			t.Errorf("%s: %d open rows left", to, n)
		}

		if n := openCount(t, s, closedSettled, id); n != 3 {
			t.Errorf("%s: %d rows closed as settled; want 3", to, n)
		}
	}
}

func TestNextIssueLandedWontfix(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)
	noErr(t, s.SetState(ctx, id, RolePatrol, StateLanded, Waiting{}))
	openRows(t, s, id)

	if err := s.SetState(ctx, id, RolePatrol, StateGroomed, Waiting{}); !errors.Is(err, ErrState) {
		t.Fatalf("landed -> groomed: %v, want ErrState", err)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWontfix, Waiting{}))

	if n := openCount(t, s, openConversations, id); n != 0 {
		t.Errorf("%d open rows left", n)
	}
}

func TestMergeClosesItemRows(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	dup, into := file(t, s, "dup"), file(t, s, "into")
	openRows(t, s, dup)

	noErr(t, s.Merge(t.Context(), dup, into, RolePatrol))

	if n := openCount(t, s, openConversations, dup); n != 0 {
		t.Errorf("%d open rows left", n)
	}

	if n := openCount(t, s, closedSettled, dup); n != 3 {
		t.Errorf("%d rows closed as settled; want 3", n)
	}
}

func TestDeleteItemClosesRowsAndSubscriptions(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)
	openRows(t, s, id)

	_, err := bus.SubscribeOn(ctx, s.db, &bus.Subscription{Subscriber: RoleSteward, Kind: "item.state", Item: id, Text: "x"}, 5)
	noErr(t, err)

	noErr(t, s.change(ctx, func(t *txn) error { return t.deleteItem(ctx, id) }))

	if n := openCount(t, s, openConversations, id); n != 0 {
		t.Errorf("%d open rows left", n)
	}

	if n := openCount(t, s, openSubscriptions, id); n != 0 {
		t.Errorf("%d open subscriptions left", n)
	}

	var reason string

	noErr(t, s.db.QueryRowContext(ctx, `SELECT reason FROM subscription WHERE item = ?`, id).Scan(&reason))

	if reason != bus.ReasonItemDeleted {
		t.Errorf("subscription reason %q", reason)
	}
}

func TestCommentsAndBriefs(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	q, err := s.AddComment(ctx, id, AuthorUser, "why this?", 0)
	noErr(t, err)
	_, err = s.AddComment(ctx, id, AuthorUser, "and that?", 0)
	noErr(t, err)
	_, err = s.AddComment(ctx, id, "steward", "because", q)
	noErr(t, err)

	if _, err = s.AddComment(ctx, id, "boss", "x", 0); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	if open := Unanswered(cs); len(open) != 1 || open[0].Body != "and that?" {
		t.Fatalf("unanswered %+v", open)
	}

	brief, err := s.Brief(ctx, id, RoleArchitect)
	noErr(t, err)

	if !strings.Contains(brief, "user: and that?") {
		t.Fatalf("architect brief:\n%s", brief)
	}

	if _, err = s.Brief(ctx, id, "boss"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestAddCommentKind(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	_, err := s.AddCommentKind(ctx, id, RoleSteward, CmtMerged, []int64{7}, "same cause")
	noErr(t, err)

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	want := func(c Comment) bool {
		return c.Kind == CmtMerged && slices.Equal(c.Refs, []int64{7}) && c.Body == "same cause"
	}

	if len(cs) != 1 || !want(cs[0]) {
		t.Fatalf("comments %+v", cs)
	}

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	found := false

	for _, card := range cards {
		if card.ID == id {
			found = len(card.Comments) == 1 && want(card.Comments[0])
		}
	}

	if !found {
		t.Fatalf("board card of #%d lacks the kinded comment", id)
	}

	brief, err := s.Brief(ctx, id, RoleArchitect)
	noErr(t, err)

	if !strings.Contains(brief, "steward [merged #7]: same cause") {
		t.Fatalf("brief:\n%s", brief)
	}
}

func TestAskUserSenderIsLeader(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)

	issue := working(t, s)

	part, err := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "p"})
	noErr(t, err)
	noErr(t, s.SetState(ctx, part, RolePatrol, StateWorking, Waiting{}))

	review, err := s.File(ctx, &NewItem{Kind: KindReview, Repo: "app", Branch: "feature", Origin: OriginUser, Title: "r"})
	noErr(t, err)
	noErr(t, s.SetState(ctx, review, RolePatrol, StateWorking, Waiting{}))

	for id, want := range map[int64]string{issue: RoleSteward, part: RoleForeman, review: RoleInspector} {
		ask := askedInWork(t, s, id)

		var sender string

		noErr(t, s.db.QueryRowContext(ctx, `SELECT sender FROM delivery WHERE id = ? AND kind = 'question'`, ask).Scan(&sender))

		if sender != want {
			t.Errorf("question on #%d: sender %q, want %q", id, sender, want)
		}

		asks, aerr := s.Asks(ctx, id)
		if aerr != nil || len(asks) != 1 || string(asks[0].Land) != askedLand {
			t.Errorf("asks of #%d: %+v, %v, want the stored land record", id, asks, aerr)
		}
	}
}

func TestCommentJournalsNoSay(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newStore(t)
	id := working(t, s)

	_, err := s.AddComment(ctx, id, AuthorUser, "text", 0)
	noErr(t, err)

	var commented, says int

	noErr(t, s.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE kind = 'item.comment' AND item = ?`, id).Scan(&commented))
	noErr(t, s.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE kind GLOB 'say*' AND payload ->> 'channel' = 'item'`).Scan(&says))

	if commented != 1 || says != 0 {
		t.Fatalf("a comment journaled %d item.comment and %d say events, want 1 and 0", commented, says)
	}
}

func TestAddCommentKindUnknown(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	if _, err := s.AddCommentKind(ctx, id, RoleSteward, "mystery", nil, "x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err %v, want invalid", err)
	}

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	if len(cs) != 0 {
		t.Fatalf("comments %+v written for an unknown kind", cs)
	}
}

func TestFeedIsOneTransaction(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	// A refused groom leaves neither a document nor a feed row.
	if err := s.PutGroom(ctx, id, "lead", &Groom{Cause: "c", Size: "S", DoneWhen: []DoneLine{{Text: "x"}}, Deps: []int64{99},
		Fix: []Fix{{Path: "a.go", Change: "y"}}}); !errors.Is(err, ErrNoItem) {
		t.Fatal(err)
	}

	if _, err := s.LatestDoc(ctx, id, DocGroom); !errors.Is(err, ErrNoDoc) {
		t.Fatal("a refused groom kept its document", err)
	}

	if got := feedKinds(t, s); !slices.Equal(got, []string{EventFiled}) {
		t.Fatalf("feed %v", got)
	}

	noErr(t, s.PutGroom(ctx, id, "lead", groom("S", "a.go")))

	es, err := s.Feed(ctx, 0, 1, 0)
	noErr(t, err)

	if len(es) != 2 || es[0].Kind != EventGroomed || es[1].Kind != EventState {
		t.Fatalf("feed after 1: %+v", es)
	}

	var st struct {
		From State `json:"from"`
		To   State `json:"to"`
	}
	noErr(t, json.Unmarshal(es[1].Payload, &st))

	if st.From != StateNew || st.To != StateGroomed {
		t.Fatalf("state payload %+v", st)
	}
}

func TestBoardEvents(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	if err := s.Problem(ctx, id, RolePatrol, " \n "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty problem: %v", err)
	}

	noErr(t, s.Problem(ctx, id, RolePatrol, "land:\n  main moved "))

	_, err := s.AddComment(ctx, id, AuthorUser, "hello", 0)
	noErr(t, err)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	got := make([]string, 0, len(cards[0].Events))
	for _, e := range cards[0].Events {
		got = append(got, e.Kind)
	}

	if !slices.Equal(got, []string{EventGroomed, EventState, EventState, EventProblem}) ||
		cards[0].Events[3].Text != "land: main moved" {
		t.Fatalf("events %v %q", got, cards[0].Events[3].Text)
	}

	for range eventsPerItem {
		noErr(t, s.Problem(ctx, id, RolePatrol, "again"))
	}

	if cards, err = s.Board(ctx, 0); err != nil || len(cards[0].Events) != eventsPerItem || cards[0].Events[0].Kind != EventProblem {
		t.Fatalf("bounded events: %d, %v", len(cards[0].Events), err)
	}
}

func TestBoardEventsMRReview(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	part, err := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api",
		Origin: OriginUser, Title: "t"})
	noErr(t, err)
	noErr(t, s.SetMR(ctx, part, RolePatrol, "https://h/g/svc/-/merge_requests/3"))

	review, _, err := s.UpsertReview(ctx, &MRReview{MR: "https://h/g/svc/-/merge_requests/2", Repo: "g/svc", Branch: "x",
		Title: "R", Author: "ann", Head: "a1", Pipeline: "success"})
	noErr(t, err)
	noErr(t, s.SetExtra(ctx, review, RolePatrol, func(x *Extra) { x.Verdict = "approve" }))

	for kind, want := range map[Kind]string{KindPart: EventMR, KindReview: EventReview} {
		cards, cerr := s.Cards(ctx, kind, 0)
		noErr(t, cerr)

		if len(cards) != 1 || !slices.ContainsFunc(cards[0].Events, func(e journal.Event) bool { return e.Kind == want }) {
			t.Errorf("%s cards %+v, want a %s event", kind, cards, want)
		}
	}
}

func TestFeedOfOneIssue(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	a, b := file(t, s, "a"), file(t, s, "b")

	noErr(t, s.Problem(ctx, a, RolePatrol, "x"))

	es, err := s.Feed(ctx, b, 0, 0)
	noErr(t, err)

	if len(es) != 1 || es[0].Item != b || es[0].Kind != EventFiled {
		t.Fatalf("feed of #%d: %+v", b, es)
	}

	if es, err = s.Feed(ctx, a, 1, 0); err != nil || len(es) != 1 || es[0].Kind != EventProblem {
		t.Fatalf("feed of #%d after 1: %+v, %v", a, es, err)
	}
}

func TestRestarted(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	noErr(t, s.Restarted(ctx, "v2", "v1"))

	es, err := s.Feed(ctx, 0, 0, 0)
	noErr(t, err)

	if len(es) != 1 || es[0].Kind != EventRestarted || es[0].Item != 0 || es[0].Actor != RolePatrol {
		t.Fatalf("entries %+v", es)
	}
}

func TestRestarts(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	var now int64

	s.SetClock(func() time.Time { return time.Unix(now, 0) })

	for _, at := range []int64{100, 200, 300} {
		now = at

		noErr(t, s.Restarted(ctx, "v", "w"))
	}

	now = 250

	working(t, s)

	got, err := s.Restarts(ctx, 2)
	noErr(t, err)

	if !slices.Equal(got, []int64{300, 200}) {
		t.Fatalf("restarts %v", got)
	}
}

// unblocksOn runs Unblocks for e inside a transaction of the test's single-connection DB.
func unblocksOn(t *testing.T, s *Store, e *journal.Event, tokens ...string) string {
	t.Helper()

	var line string

	err := store.Tx(t.Context(), s.db, func(ctx context.Context, tx *sql.Tx) error {
		var err error

		line, err = s.Unblocks(ctx, tx, e, func(context.Context, string) []string { return tokens })

		return err
	})
	noErr(t, err)

	return line
}

// itemEvent is the newest event of kind on the item.
func itemEvent(t *testing.T, s *Store, id int64, kind string) *journal.Event {
	t.Helper()

	es, err := s.Feed(t.Context(), id, 0, 0)
	noErr(t, err)

	for i := len(es) - 1; i >= 0; i-- {
		if es[i].Kind == kind {
			return &es[i]
		}
	}

	t.Fatalf("no %s event on #%d", kind, id)

	return nil
}

func TestUnblocksOnTx(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	landed, stuck, noSHA := working(t, s), working(t, s), working(t, s)
	noErr(t, s.Problem(ctx, stuck, RolePatrol, "needs you: coder blocked, TestFoo fails"))
	noErr(t, s.SetLanded(ctx, landed, "abc123"))

	e := itemEvent(t, s, landed, EventState)

	eq(t, "a match", unblocksOn(t, s, e, "x/y.go", "TestFoo"), fmt.Sprintf("#%d landed abc123 may unblock #%d", landed, stuck))
	eq(t, "no match", unblocksOn(t, s, e, "other.go"), "")
	eq(t, "no tokens", unblocksOn(t, s, e), "")

	bare := journal.Event{Kind: EventState, Item: noSHA, Actor: RolePatrol,
		Payload: journal.JSON(map[string]string{"to": string(StateLanded)})}

	eq(t, "no sha", unblocksOn(t, s, &bare, "TestFoo"), "")

	steward := *e
	steward.Actor = RoleSteward

	eq(t, "a steward's land", unblocksOn(t, s, &steward, "TestFoo"), "")

	eq(t, "another kind", unblocksOn(t, s, itemEvent(t, s, stuck, EventProblem), "TestFoo"), "")

	closed := working(t, s)
	noErr(t, s.SetState(ctx, closed, RolePatrol, StateWontfix, Waiting{}))
	eq(t, "another state", unblocksOn(t, s, itemEvent(t, s, closed, EventState), "TestFoo"), "")
}

// settledIssue runs an issue through three code rounds, a review, a plan and three asks on a clock the test sets.
func settledIssue(t *testing.T, s *Store, clock *int64) int64 {
	t.Helper()

	ctx := t.Context()
	s.now = func() time.Time { return time.Unix(*clock, 0) }

	*clock = 1000
	id := file(t, s, "x")

	at := func(sec int64, fn func() error) {
		*clock = sec

		noErr(t, fn())
	}
	step := func(name, role, model string, start, end int64, e End) {
		*clock = start
		st, err := s.StartStep(ctx, id, name, role, Tier{Model: model})
		noErr(t, err)

		*clock, e.Model = end, model
		_, err = s.EndStep(ctx, st.ID, &e)
		noErr(t, err)
	}
	ask := func(sec, answered int64, key string) {
		*clock = sec
		ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "q", Options: []Option{
			{Key: "A", Label: "Rework", Action: ActRework}, {Key: "B", Label: "Reply", Action: ActReply},
			{Key: "C", Label: "Approve", Action: ActApprove},
		}})
		noErr(t, err)

		*clock = answered
		_, err = s.Answer(ctx, ask, key, "because")
		noErr(t, err)
		noErr(t, s.ResumeSlot(ctx, id))
	}

	at(1100, func() error { return s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")) })
	at(1200, func() error { return s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}) })
	step(StepCode, RoleCoder, "sonnet", 1200, 1260, End{Result: ResDone, Tokens: 100_000, Minutes: 10})
	ask(1300, 1900, "A")
	step(StepCode, RoleCoder, "sonnet", 1900, 1960, End{Result: ResDone, Tokens: 120_000, Minutes: 12})
	ask(2000, 2200, "B")
	step(StepCode, RoleCoder, "sonnet", 2200, 2260, End{Result: ResDone, Tokens: 150_000, Minutes: 15})
	step(StepReview, RoleReviewer, "opus", 2260, 2300, End{Result: ResFindings, Tokens: 40_000, Minutes: 4,
		Output: Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "a"}, {Severity: contract.SeverityShould, Text: "b"},
			{Severity: contract.SeverityNit, Text: "c"}}}})
	step(StepPlan, RoleArchitect, "opus", 2300, 2310, End{Result: ResPlan, Tokens: 60_000, Minutes: 6})
	ask(2400, 2460, "C")
	at(2500, func() error { return s.SetState(ctx, id, RolePatrol, StateLanded, Waiting{}) })
	at(2600, func() error { return s.SetState(ctx, id, RolePatrol, StateDone, Waiting{}) })

	return id
}

func statsOf(t *testing.T, s *Store, id int64) Stats {
	t.Helper()

	all, err := s.Stats(t.Context(), id)
	noErr(t, err)

	return all[0]
}

func TestStatsRoundsAndCost(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	clock := int64(0)
	st := statsOf(t, s, settledIssue(t, s, &clock))

	eq(t, "attempts", st.Attempts, 1)
	eq(t, "rounds", st.Rounds, 5)
	eq(t, "code", st.Stages[StepCode], Usage{Steps: 3, Tokens: 370_000, Minutes: 37})
	eq(t, "review", st.Stages[StepReview].Steps, 1)
	eq(t, "plan", st.Stages[StepPlan].Steps, 1)
	eq(t, "tokens", st.Tokens, 470_000)
	eq(t, "minutes", st.Minutes, 47)
	eq(t, "coder", st.Roles[RoleCoder], Usage{Steps: 3, Tokens: 370_000, Minutes: 37})
	eq(t, "opus", st.Models["opus"], Usage{Steps: 2, Tokens: 100_000, Minutes: 10})
	eq(t, "review findings", st.Findings[StepReview], 3)
	eq(t, "design findings", st.Findings[StepDesign], 0)
	eq(t, "changes", st.Changes, 2)
}

func startedStep(t *testing.T, s *Store, id int64, name, role string) Step {
	t.Helper()

	st, err := s.StartStep(t.Context(), id, name, role, Tier{Model: "sonnet"})
	noErr(t, err)
	noErr(t, s.SetSession(t.Context(), st.ID, StepSession(id, role, st.ID), 1))

	return st
}

func launchRow(t *testing.T, s *Store, session, claude string, tokens, minutes int) {
	t.Helper()

	_, err := s.db.ExecContext(t.Context(), `INSERT INTO launch (session, kind, claude_id, transcript, started, tokens, minutes)
		VALUES (?, 'item', ?, '', 1, ?, ?)`, session, claude, tokens, minutes)
	noErr(t, err)
}

func TestStepUsageFallsBackToLaunch(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	stopped := startedStep(t, s, id, StepCode, RoleCoder)
	launchRow(t, s, "item:0:coder:0", "z", 999, 99)
	launchRow(t, s, StepSession(id, RoleCoder, stopped.ID), "a", 3000, 4)
	launchRow(t, s, StepSession(id, RoleCoder, stopped.ID), "b", 2000, 6)
	_, err := s.EndStep(ctx, stopped.ID, &End{Result: ResStopped})
	noErr(t, err)

	open := startedStep(t, s, id, StepCode, RoleCoder)
	launchRow(t, s, StepSession(id, RoleCoder, open.ID), "c", 700, 20)

	bare := startedStep(t, s, id, StepReview, RoleReviewer)
	_, err = s.EndStep(ctx, bare.ID, &End{Result: ResStopped})
	noErr(t, err)

	steps, err := s.Steps(ctx, id, 0)
	noErr(t, err)

	if len(steps) != 3 {
		t.Fatalf("steps %+v", steps)
	}

	eq(t, "stopped tokens", steps[0].Tokens, 5000)
	eq(t, "stopped minutes", steps[0].Minutes, 10)
	eq(t, "open tokens", steps[1].Tokens, 700)
	eq(t, "open minutes", steps[1].Minutes, 20)
	eq(t, "no launch tokens", steps[2].Tokens, 0)
	eq(t, "no launch minutes", steps[2].Minutes, 0)

	st := statsOf(t, s, id)
	eq(t, "tokens", st.Tokens, 5700)
	eq(t, "minutes", st.Minutes, 30)
	eq(t, "code", st.Stages[StepCode], Usage{Steps: 2, Tokens: 5700, Minutes: 30})
	eq(t, "coder", st.Roles[RoleCoder], Usage{Steps: 2, Tokens: 5700, Minutes: 30})
}

func TestStepOwnUsageBeatsLaunch(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	st := startedStep(t, s, id, StepCode, RoleCoder)
	launchRow(t, s, StepSession(id, RoleCoder, st.ID), "a", 9000, 40)
	_, err := s.EndStep(ctx, st.ID, &End{Result: ResDone, Tokens: 100, Minutes: 2})
	noErr(t, err)

	steps, err := s.Steps(ctx, id, 0)
	noErr(t, err)

	eq(t, "tokens", steps[0].Tokens, 100)
	eq(t, "minutes", steps[0].Minutes, 2)

	all := statsOf(t, s, id)
	eq(t, "stats tokens", all.Tokens, 100)
	eq(t, "stats minutes", all.Minutes, 2)
}

func TestExpertCalls(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	for _, tokens := range []int{80_000, 40_000} {
		_, err := journal.Record(ctx, s.db, &journal.Event{Kind: EventExpert, Actor: RoleArchitect, Session: "ask:sage:1", Item: id,
			Payload: journal.JSON(map[string]any{"agent": RoleSage, "tokens": tokens, "minutes": 3})})
		noErr(t, err)
	}

	st := statsOf(t, s, id)
	eq(t, "sage", st.Experts[RoleSage], Usage{Steps: 2, Tokens: 120_000, Minutes: 6})
	eq(t, "tokens outside", st.Tokens, 0)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	if len(cards) != 1 || len(cards[0].Calls) != 2 || cards[0].Calls[0].Actor != RoleArchitect ||
		cards[0].Stats.Experts[RoleSage].Steps != 2 {
		t.Fatalf("board calls %+v", cards)
	}
}

func TestTaskExperts(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	call := func(task string, item int64, tokens int) {
		_, err := journal.Record(ctx, s.db, &journal.Event{Kind: EventExpert, Actor: "planner", Session: "ask:sage:1", Task: task, Item: item,
			Payload: journal.JSON(map[string]any{"agent": RoleSage, "tokens": tokens, "minutes": 3})})
		noErr(t, err)
	}

	call("K-1", 0, 80_000)
	call("K-1", 0, 40_000)
	call("K-1", id, 10_000)
	call("K-2", 0, 5_000)

	got, err := s.TaskExperts(ctx, "K-1")
	noErr(t, err)

	if len(got) != 1 {
		t.Fatalf("experts %v", got)
	}

	eq(t, "sage", got[RoleSage], Usage{Steps: 2, Tokens: 120_000, Minutes: 6})
}

// callOn records an expert call on item with a question row of the call channel; reply "" leaves it closed by timeout.
func callOn(t *testing.T, s *Store, item int64, question, reply string) {
	t.Helper()

	ctx := t.Context()

	qid, err := bus.Insert(ctx, s.db, &bus.Row{At: 5, Channel: bus.ChannelCall, Kind: bus.KindQuestion,
		Transport: bus.TransportDelivered, Sender: RoleArchitect, Recipient: RoleSage, Item: item,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: question, Free: true}}, Expects: bus.ExpectsAnswer})
	noErr(t, err)

	payload := map[string]any{"agent": RoleSage, "tokens": 1000, "minutes": 1, "delivery": qid}

	if reply == "" {
		payload["end"] = "timeout"
		_, err = bus.Close(ctx, s.db, qid, "timeout", bus.SubscriberPatrol, 9)
		noErr(t, err)
	} else {
		_, err = bus.Reply(ctx, s.db, &bus.ReplyRow{At: 8, Channel: bus.ChannelCall, From: RoleSage, To: RoleArchitect, ReplyTo: qid,
			Body: "A", Payload: reply, Transport: bus.TransportRead, Item: item})
		noErr(t, err)

		_, err = bus.AnswerQuestion(ctx, s.db, qid, 8)
		noErr(t, err)
	}

	_, err = journal.Record(ctx, s.db, &journal.Event{Kind: EventExpert, Actor: RoleArchitect, Session: "ask:sage:1", Item: item,
		Payload: journal.JSON(payload)})
	noErr(t, err)
}

func TestFillCallsFromDelivery(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	callOn(t, s, id, "which way?", `{"result":"answer","answer":"A"}`)
	callOn(t, s, id, "and now?", "")

	_, err := journal.Record(ctx, s.db, &journal.Event{Kind: EventExpert, Actor: RoleArchitect, Session: "ask:sage:1", Item: id,
		Payload: journal.JSON(map[string]any{"agent": RoleSage, "question": "old", "answer": map[string]any{"answer": "O"}})})
	noErr(t, err)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	calls := cardOf(t, cards, id).Calls
	if len(calls) != 3 {
		t.Fatalf("calls %+v", calls)
	}

	type call struct {
		Question string `json:"question"`
		Answer   *struct {
			Answer string `json:"answer"`
		} `json:"answer"`
		End string `json:"end"`
	}

	var got [3]call
	for i := range calls {
		noErr(t, json.Unmarshal(calls[i].Payload, &got[i]))
	}

	eq(t, "answered question", got[0].Question, "which way?")

	if got[0].Answer == nil || got[0].Answer.Answer != "A" || got[0].End != "" {
		t.Errorf("answered call %+v", got[0])
	}

	eq(t, "ended question", got[1].Question, "and now?")
	eq(t, "ended call end", got[1].End, "timeout")

	if got[1].Answer != nil {
		t.Errorf("ended call has an answer %+v", got[1].Answer)
	}

	if got[2].Question != "old" || got[2].Answer == nil || got[2].Answer.Answer != "O" {
		t.Errorf("event without a delivery %+v", got[2])
	}
}

func TestExpertAnswered(t *testing.T) {
	t.Parallel()
	s := newStore(t)

	answered, ended, old, none := working(t, s), working(t, s), working(t, s), working(t, s)

	callOn(t, s, answered, "q", `{"result":"answer","answer":"A"}`)
	callOn(t, s, ended, "q", "")

	_, err := journal.Record(t.Context(), s.db, &journal.Event{Kind: EventExpert, Actor: RoleArchitect, Session: "ask:sage:1", Item: old,
		Payload: journal.JSON(map[string]any{"agent": RoleSage, "answer": map[string]any{"answer": "O"}})})
	noErr(t, err)

	for id, want := range map[int64]bool{answered: true, ended: false, old: true, none: false} {
		got, aerr := s.ExpertAnswered(t.Context(), id, RoleSage)
		noErr(t, aerr)
		eq(t, fmt.Sprintf("item #%d answered", id), got, want)
	}
}

func eq[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()

	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestStatsWaitsAndStates(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	clock := int64(0)
	id := settledIssue(t, s, &clock)
	st := statsOf(t, s, id)

	waits := []AskWait{{ID: 1, At: 1300, Wait: 600}, {ID: 3, At: 2000, Wait: 200}, {ID: 5, At: 2400, Wait: 60}}
	if !slices.Equal(st.Asks, waits) || st.Asked != 3 || st.Wait != 860 {
		t.Fatalf("asks %+v wait %d", st.Asks, st.Wait)
	}

	want := map[string]int64{"new": 100, "groomed": 100, "working": 440, "asking": 860, "landed": 100}
	if !maps.Equal(st.States, want) {
		t.Fatalf("states %v", st.States)
	}

	cards, err := s.Board(t.Context(), 0)
	noErr(t, err)

	if len(cards) != 1 || !reflect.DeepEqual(*cards[0].Stats, st) {
		t.Fatalf("card stats %+v differ from %+v", cards[0].Stats, st)
	}

	if _, err = s.Stats(t.Context(), 99); !errors.Is(err, ErrNoItem) {
		t.Fatal(err)
	}
}

func TestStatsOpenAskWaitsUpToNow(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	clock := int64(1000)
	s.now = func() time.Time { return time.Unix(clock, 0) }
	id := working(t, s)

	_, err := s.AskUser(t.Context(), &Ask{Item: id, Question: "q", Options: []Option{{Key: "A", Label: "Go", Action: ActApprove}}})
	noErr(t, err)

	clock = 1090

	if st := statsOf(t, s, id); st.Wait != 90 || !st.Asks[0].Open || st.States["asking"] != 90 {
		t.Fatalf("open ask %+v states %v", st.Asks, st.States)
	}
}

func TestStatsOfCardDoNotAgeWithTheClock(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	clock := int64(1000)
	s.now = func() time.Time { return time.Unix(clock, 0) }
	id := working(t, s)

	_, err := s.AskUser(t.Context(), &Ask{Item: id, Question: "q", Options: []Option{{Key: "A", Label: "Go", Action: ActApprove}}})
	noErr(t, err)

	board := func() Stats {
		cards, berr := s.Board(t.Context(), 0)
		noErr(t, berr)

		return *cards[0].Stats
	}
	before := board()

	clock = 5000

	if after := board(); !reflect.DeepEqual(before, after) {
		t.Fatalf("card stats changed with the clock: %+v then %+v", before, after)
	}

	eq(t, "open state", before.Current, StateAsking)
	eq(t, "open since", before.Since, int64(1000))
	eq(t, "open ask wait", before.Wait, int64(0))
	eq(t, "open ask", before.Asks[0].Open, true)
	eq(t, "open ask at", before.Asks[0].At, int64(1000))
	eq(t, "asking seconds", before.States["asking"], int64(0))
}

// An amend of a taken issue stores a new groom version only when it differs, and leaves the state.
func TestAmend(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	var was Groom

	noErr(t, s.LatestInto(ctx, id, DocGroom, &was))

	stored, err := s.Amend(ctx, id, "lead", &was, nil)
	noErr(t, err)

	if stored {
		t.Fatal("an unchanged card stored a new version")
	}

	g := groom("M", "a.go", "b.go")
	g.DoneWhen = []DoneLine{{Text: "keeps the old flag"}}

	changed, err := s.Amend(ctx, id, "lead", g, nil)
	noErr(t, err)

	d, err := s.LatestDoc(ctx, id, DocGroom)
	noErr(t, err)

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if !changed || d.Version != 2 || i.State != StateWorking || i.Size != "M" || len(i.Files) != 2 {
		t.Fatalf("changed %v, version %d, issue %+v", changed, d.Version, i)
	}
}

func TestAmendIgnoresRedraw(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	var g Groom

	noErr(t, s.LatestInto(ctx, id, DocGroom, &g))

	g.Redraw = true

	stored, err := s.Amend(ctx, id, "lead", &g, nil)
	noErr(t, err)

	if stored {
		t.Fatal("redraw alone stored a new version")
	}

	g.Redraw = false

	stored, err = s.Amend(ctx, id, "lead", &g, nil)
	noErr(t, err)

	if stored {
		t.Fatal("dropping redraw stored a new version")
	}
}

// doneIssue is an issue taken through to done.
func doneIssue(t *testing.T, s *Store) int64 {
	t.Helper()

	id := working(t, s)

	for _, to := range []State{StateLanded, StateDone} {
		noErr(t, s.SetState(t.Context(), id, RolePatrol, to, Waiting{}))
	}

	return id
}

func TestUncheckedLanded(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	row := func(id int64, state State, sha string, closed int) int64 {
		t.Helper()

		_, err := s.db.ExecContext(ctx, `UPDATE item SET state = ?, sha = ?, closed = ? WHERE id = ?`, state, sha, closed, id)
		noErr(t, err)

		return id
	}

	regroomed := file(t, s, "regroomed")
	noErr(t, s.PutGroom(ctx, regroomed, RoleLead, groom(SizeS, "a.go")))

	second := groom(SizeS, "a.go")
	second.DoneWhen = []DoneLine{{Text: "one", By: ByCode}, {Text: "two"}}
	noErr(t, s.PutGroom(ctx, regroomed, RoleLead, second))

	row(regroomed, StateDone, "aaa", 20)
	bare := row(file(t, s, "bare"), StateDone, "bbb", 10)
	tied := row(file(t, s, "tied"), StateDone, "ccc", 20)

	wontfix := row(file(t, s, "wontfix"), StateWontfix, "ddd", 1)
	noSHA := row(file(t, s, "no sha"), StateDone, "", 1)
	other := row(file(t, s, "review"), StateDone, "eee", 1)
	_, err := s.db.ExecContext(ctx, `UPDATE item SET kind = ?, category = '', repo = 'g/x' WHERE id = ?`, KindReview, other)
	noErr(t, err)

	list, total, err := s.UncheckedLanded(ctx, 2)
	noErr(t, err)

	want := []Landed{{ID: bare, Title: "bare", SHA: "bbb"}, {ID: regroomed, Title: "regroomed", SHA: "aaa", DoneWhen: []string{"one", "two"}}}
	if total != 3 || !reflect.DeepEqual(list, want) {
		t.Fatalf("batch %+v of %d, want %+v of 3", list, total, want)
	}

	noErr(t, s.MarkLandedChecked(ctx, bare))

	for _, id := range []int64{bare, wontfix, noSHA, other, 999} {
		if err = s.MarkLandedChecked(ctx, id); !errors.Is(err, ErrState) {
			t.Errorf("mark #%d: %v, want refused", id, err)
		}
	}

	list, total, err = s.UncheckedLanded(ctx, 10)
	noErr(t, err)

	if total != 2 || len(list) != 2 || list[0].ID != regroomed || list[1].ID != tied {
		t.Fatalf("after the mark %+v of %d", list, total)
	}
}

// workingOn is a working issue whose groom holds the deps.
func workingOn(t *testing.T, s *Store, deps ...int64) int64 {
	t.Helper()

	id := file(t, s, "x")
	g := groom(SizeS, "a.go")
	g.Deps = deps

	noErr(t, s.PutGroom(t.Context(), id, RoleLead, g))
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWorking, Waiting{}))

	return id
}

// cardWith is the issue's newest groom, rewritten to the done-when line.
func cardWith(t *testing.T, s *Store, id int64, line string) *Groom {
	t.Helper()

	var g Groom

	noErr(t, s.LatestInto(t.Context(), id, DocGroom, &g))

	g.DoneWhen = []DoneLine{{Text: line}}

	return &g
}

func TestAmendAddsDepAndWaits(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	old, open := doneIssue(t, s), file(t, s, "open")
	id := workingOn(t, s, old)

	changed, err := s.Amend(ctx, id, "lead", cardWith(t, s, id, "waits"), []int64{open})
	noErr(t, err)

	var now Groom

	noErr(t, s.LatestInto(ctx, id, DocGroom, &now))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	want := Waiting{Reason: WaitDep, Ref: fmt.Sprintf("#%d", open)}
	if !changed || !slices.Equal(now.Deps, []int64{old, open}) || i.State != StateWaiting || i.Waiting != want {
		t.Fatalf("changed %v, deps %v, issue %+v", changed, now.Deps, i)
	}
}

func TestAmendKeepsDepsWithoutNew(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	old := doneIssue(t, s)
	id := workingOn(t, s, old)

	changed, err := s.Amend(ctx, id, "lead", cardWith(t, s, id, "rewritten"), nil)
	noErr(t, err)

	var now Groom

	noErr(t, s.LatestInto(ctx, id, DocGroom, &now))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if !changed || !slices.Equal(now.Deps, []int64{old}) || i.State != StateWorking {
		t.Fatalf("changed %v, deps %v, state %s", changed, now.Deps, i.State)
	}
}

func TestAmendDoneDepStaysWorking(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	id, dep := workingOn(t, s), doneIssue(t, s)

	_, err := s.Amend(ctx, id, "lead", cardWith(t, s, id, "rewritten"), []int64{dep})
	noErr(t, err)

	var now Groom

	noErr(t, s.LatestInto(ctx, id, DocGroom, &now))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if !slices.Equal(now.Deps, []int64{dep}) || i.State != StateWorking {
		t.Fatalf("deps %v, state %s", now.Deps, i.State)
	}
}

func TestAmendSkipsDroppedDep(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	id, dropped := workingOn(t, s), file(t, s, "dropped")
	g := cardWith(t, s, id, "rewritten")
	g.DroppedDeps = []int64{dropped}

	_, err := s.Amend(ctx, id, "lead", g, []int64{dropped})
	noErr(t, err)

	var now Groom

	noErr(t, s.LatestInto(ctx, id, DocGroom, &now))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if len(now.Deps) != 0 || i.State != StateWorking {
		t.Fatalf("deps %v, state %s", now.Deps, i.State)
	}
}

func TestAmendWaitReleasesToGroomed(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	id, dep := workingOn(t, s), working(t, s)

	_, err := s.Amend(ctx, id, "lead", cardWith(t, s, id, "waits"), []int64{dep})
	noErr(t, err)

	for _, to := range []State{StateLanded, StateDone} {
		noErr(t, s.SetState(ctx, dep, RolePatrol, to, Waiting{}))
	}

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateGroomed || i.Waiting != (Waiting{}) {
		t.Fatalf("released issue %+v", i)
	}
}

func TestStaffingSumsDoneIssuesByTier(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()

	run := func(id int64, step, role string, tier Tier) {
		st, err := s.StartStep(ctx, id, step, role, tier)
		noErr(t, err)

		_, err = s.EndStep(ctx, st.ID, &End{Result: resultsOf(step)[0], Tokens: 1000})
		noErr(t, err)
	}

	done, open := file(t, s, "done"), file(t, s, "open")
	for _, id := range []int64{done, open} {
		noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeM, "a.go")))
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
		run(id, StepCode, RoleCoder, Tier{Model: ReviewSonnet, Effort: "high"})
	}

	run(done, StepCode, RoleCoder, Tier{Model: ReviewSonnet, Effort: "high"})
	run(done, StepReview, RoleReviewer, Tier{Model: ReviewOpus})

	for _, to := range []State{StateLanded, StateDone} {
		noErr(t, s.SetState(ctx, done, RolePatrol, to, Waiting{}))
	}

	got, err := s.Staffing(ctx, 0)
	noErr(t, err)

	want := []Staffed{
		{Role: RoleCoder, Tier: "sonnet/high", Size: SizeM, Issues: 1, CodeRounds: 2, ReviewRounds: 1, Tokens: 3000},
		{Role: RoleReviewer, Tier: "opus", Size: SizeM, Issues: 1, CodeRounds: 2, ReviewRounds: 1, Tokens: 3000},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("staffing %+v, want %+v", got, want)
	}
}

func TestLeadBriefNamesTheBounds(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	s.SetBounds(Bounds{RoleCoder: {Floor: Tier{Model: ReviewSonnet, Effort: "low"}, Ceiling: Tier{Model: ReviewOpus}}})

	b, err := s.Brief(t.Context(), file(t, s, "x"), RoleLead)
	noErr(t, err)

	if !strings.Contains(b, "staffing bounds: coder sonnet–opus at low–any") {
		t.Fatalf("brief:\n%s", b)
	}
}

func partSpec(name string, after ...string) PartSpec {
	return PartSpec{Name: name, Repo: "g/" + name, Branch: "K-1-" + name, Title: "Do " + name, Items: []string{"x"},
		DoneWhen: []string{"y"}, Size: SizeS, After: after}
}

func nextItem(t *testing.T, s *Store) int64 {
	t.Helper()

	res, err := s.db.ExecContext(t.Context(), `INSERT INTO task_item (task_key, text, created_at) VALUES ('K-1', 'x', 1)`)
	noErr(t, err)

	id, err := res.LastInsertId()
	noErr(t, err)

	return id
}

// A part naming an open Next item waits on it and is released once the item is done or dropped.
func TestPartWaitsOnNextItem(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	done, dropped := nextItem(t, s), nextItem(t, s)
	a, b, c := partSpec("a"), partSpec("b", "a"), partSpec("c")
	a.AfterItems, b.AfterItems, c.AfterItems = []int64{done}, []int64{dropped}, []int64{done, dropped}

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{a, b, c})
	noErr(t, err)

	wantPartWait(t, s, ids[0], WaitDep, fmt.Sprintf("next:%d", done))
	wantPartWait(t, s, ids[1], WaitDep, fmt.Sprintf("#%d next:%d", ids[0], dropped))
	wantPartWait(t, s, ids[2], WaitDep, fmt.Sprint("next:", done, " next:", dropped))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)
	wantPartWait(t, s, ids[0], WaitDep, fmt.Sprintf("next:%d", done))

	_, err = s.db.ExecContext(ctx, `UPDATE task_item SET state = 'done' WHERE id = ?`, done)
	noErr(t, err)
	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	i, err := s.Get(ctx, ids[0])
	noErr(t, err)

	if i.State != StateNew || i.Waiting != (Waiting{}) {
		t.Fatalf("after the item is done: %+v", i)
	}

	wantPartWait(t, s, ids[1], WaitDep, fmt.Sprintf("#%d next:%d", ids[0], dropped))
	wantPartWait(t, s, ids[2], WaitDep, fmt.Sprintf("next:%d", dropped))

	_, err = s.db.ExecContext(ctx, `UPDATE task_item SET state = 'dropped' WHERE id = ?`, dropped)
	noErr(t, err)
	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	i, err = s.Get(ctx, ids[2])
	noErr(t, err)

	if i.State != StateNew {
		t.Fatalf("after the item is dropped: %+v", i)
	}

	wantPartWait(t, s, ids[1], WaitDep, fmt.Sprintf("#%d", ids[0]))
}

// A redesign that adds an open Next item sends a part in work to wait on it.
func TestAmendPartAfterItems(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api")})
	noErr(t, err)
	noErr(t, s.SetState(ctx, ids[0], RolePatrol, StateWorking, Waiting{}))

	n := nextItem(t, s)
	spec := partSpec("api")
	spec.AfterItems = []int64{n}

	noErr(t, s.AmendPart(ctx, ids[0], "planner", &spec))
	wantPartWait(t, s, ids[0], WaitDep, fmt.Sprintf("next:%d", n))

	bad := partSpec("api")
	bad.AfterItems = []int64{0}

	if err = s.AmendPart(ctx, ids[0], "planner", &bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("a Next item with no id: %v", err)
	}
}

func TestShapePartNoReview(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	s.SetNoReview(func(repo string) bool { return repo == "g/api" })

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api"), partSpec("ui")})
	noErr(t, err)

	for k, want := range []bool{false, true} {
		i, gerr := s.Get(ctx, ids[k])
		noErr(t, gerr)

		if i.Shape.TeamReview != want {
			t.Errorf("part %d: team review %v, want %v", k, i.Shape.TeamReview, want)
		}
	}
}

// A part filed after others waits on those not done; names, cycles and unknown deps are refused before any filing.
func TestFilePartsDeps(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	for name, bad := range map[string][]PartSpec{
		"cycle":   {partSpec("a", "b"), partSpec("b", "a")},
		"self":    {partSpec("a", "a")},
		"unknown": {partSpec("a", "zzz")},
		"twice":   {partSpec("a"), partSpec("a")},
		"name":    {partSpec("A b")},
	} {
		if _, err := s.FileParts(ctx, "K-1", "planner", bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if parts, _ := s.Parts(ctx, "K-1"); len(parts) != 0 {
		t.Fatalf("a refused batch filed %+v", parts)
	}

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api"), partSpec("ui", "api"), partSpec("docs")})
	noErr(t, err)
	checkFiledParts(t, s, ids)

	noErr(t, s.SetMerged(ctx, ids[2], RolePatrol, "abc"))

	more, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("e2e", "api", "docs")})
	noErr(t, err)

	if e2e, _ := s.Get(ctx, more[0]); e2e.Waiting.Ref != fmt.Sprintf("#%d", ids[0]) {
		t.Errorf("e2e waits on %q, want only the open api", e2e.Waiting.Ref)
	}

	if list, _ := s.List(ctx, Filter{Kinds: []Kind{KindIssue}}); len(list) != 0 {
		t.Errorf("issue list holds parts %+v", list)
	}
}

func checkFiledParts(t *testing.T, s *Store, ids []int64) {
	t.Helper()

	parts, err := s.Parts(t.Context(), "K-1")
	if err != nil || len(parts) != 3 {
		t.Fatalf("parts %+v, %v", parts, err)
	}

	if ui := parts[1]; ui.State != StateWaiting || ui.Waiting.Reason != WaitDep || ui.Waiting.Ref != fmt.Sprintf("#%d", ids[0]) {
		t.Errorf("ui part %+v", ui)
	}

	if parts[0].State != StateNew || parts[2].State != StateNew || parts[0].Size != SizeS {
		t.Errorf("free parts %+v", parts)
	}

	var got PartSpec

	noErr(t, s.LatestInto(t.Context(), ids[1], DocSpec, &got))

	if !slices.Equal(got.After, []string{"api"}) {
		t.Errorf("spec %+v", got)
	}
}

// A new part with no spec settles done on its merge and keeps the commit; one with a spec stays open for its rollout.
func TestSetMergedSettlesBarePart(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	bare, err := s.EnsurePart(ctx, "K-1", "x/repo", "K-1-api")
	noErr(t, err)

	noErr(t, s.SetMerged(ctx, bare.ID, RolePatrol, "abc"))

	if got, _ := s.Get(ctx, bare.ID); got.State != StateDone || got.SHA != "abc" {
		t.Errorf("bare part %s %q, want done abc", got.State, got.SHA)
	}

	ids, err := s.FileParts(ctx, "K-2", "planner", []PartSpec{partSpec("api")})
	noErr(t, err)
	noErr(t, s.SetMerged(ctx, ids[0], RolePatrol, "abc"))

	if got, _ := s.Get(ctx, ids[0]); got.State != StateNew || got.SHA != "abc" {
		t.Errorf("part with a spec %s %q, want new abc", got.State, got.SHA)
	}
}

func TestMRParts(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()
	w := waitRig{t: t, s: s}

	team := Shape{TeamReview: true}
	part := func(name, mr string, shape *Shape, steps ...string) int64 {
		id := w.part(name)
		noErr(t, s.SetShape(ctx, id, shape))
		noErr(t, s.SetMR(ctx, id, RolePatrol, mr))
		w.open(id, steps...)

		return id
	}

	works := part("works", "works", &team, StepCI, StepCode)
	part("bare", "bare", &team)
	part("solo", "solo", &Shape{}, StepCode)
	part("merged", "merged", &team, StepMerged)

	_, err := s.db.ExecContext(ctx, `INSERT INTO task (key, run) VALUES ('K-2', ?)`, RunStop)
	noErr(t, err)

	stop := func(id int64) {
		_, xerr := s.db.ExecContext(ctx, `UPDATE item SET task = 'K-2' WHERE id = ?`, id)
		noErr(t, xerr)
	}
	stop(part("stopped", "stopped", &team, StepCode))

	answering := part("answering", "answering", &team)
	_, err = s.StartStep(ctx, answering, StepCode, RoleCoder, Tier{})
	noErr(t, err)
	stop(answering)

	settledID := part("settled", "settled", &team, StepCode)
	noErr(t, s.SetState(ctx, settledID, RolePatrol, StateWontfix, Waiting{}))

	asks := part("asks", "asks", &Shape{})
	noErr(t, s.SetState(ctx, asks, RolePatrol, StateWaiting, Waiting{Reason: WaitUserAction}))
	part("old", "twice", &team, StepCode)
	newest := part("new", "twice", &team, StepTeamReview)

	rebasing := func(id int64) {
		_, xerr := s.db.ExecContext(ctx, `UPDATE item SET repo = 'r', branch = name WHERE id = ?`, id)
		noErr(t, xerr)
		_, xerr = s.db.ExecContext(ctx, `INSERT INTO worktree_rebase (repo, branch) SELECT repo, branch FROM item WHERE id = ?`, id)
		noErr(t, xerr)
	}
	stale := part("stale", "stale", &team, StepTeamReview)
	rebasing(stale)

	soloRebase := part("solorebase", "solorebase", &Shape{}, StepMerged)
	rebasing(soloRebase)

	halted := part("halted", "halted", &team, StepCode)
	rebasing(halted)
	stop(halted)

	got, err := s.MRParts(ctx)
	noErr(t, err)

	want := map[string]MRPart{
		"stale":      {ID: stale, Step: StepCode, Rebase: true},
		"solorebase": {ID: soloRebase, Step: StepCode, Rebase: true},
		"works":      {ID: works, Step: StepCode},
		"answering":  {ID: answering, Step: StepCode},
		"asks":       {ID: asks, Asks: true},
		"twice":      {ID: newest, Step: StepTeamReview},
	}
	if !maps.Equal(got, want) {
		t.Errorf("parts %+v, want %+v", got, want)
	}
}

// A part waits on its deps until each merged: a merged part stays open for its rollout and releases its waiters to new;
// a merge with no commit known settles done.
func TestPartDepWaits(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api"), partSpec("ui", "api"), partSpec("docs"),
		partSpec("e2e", "docs")})
	noErr(t, err)

	noErr(t, s.SetMerged(ctx, ids[0], RolePatrol, "abc"))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	api, _ := s.Get(ctx, ids[0])
	ui, _ := s.Get(ctx, ids[1])

	if api.State != StateNew || api.SHA != "abc" || ui.State != StateNew {
		t.Errorf("after the merge: api %s %q, ui %s", api.State, api.SHA, ui.State)
	}

	noErr(t, s.SetState(ctx, ids[2], RolePatrol, StateWontfix, Waiting{}))

	stuck, err := s.ReleaseDeps(ctx)
	noErr(t, err)

	if len(stuck) != 1 || stuck[0].ID != ids[3] || stuck[0].Dep != ids[2] {
		t.Errorf("stuck %+v", stuck)
	}

	wantPartWait(t, s, ids[3], WaitUserAction, fmt.Sprintf("#%d", ids[2]), "wontfix")
}

// wantPartWait checks the part waits for reason with all of refParts in its ref; an empty reason wants it new.
func wantPartWait(t *testing.T, s *Store, id int64, reason string, refParts ...string) {
	t.Helper()

	i, err := s.Get(t.Context(), id)
	noErr(t, err)

	if reason == "" {
		if i.State != StateNew {
			t.Errorf("part #%d is %s %+v, want new", id, i.State, i.Waiting)
		}

		return
	}

	if i.State != StateWaiting || i.Waiting.Reason != reason {
		t.Errorf("part #%d is %s %+v, want waiting for %s", id, i.State, i.Waiting, reason)
	}

	for _, p := range refParts {
		if !strings.Contains(i.Waiting.Ref, p) {
			t.Errorf("part #%d ref %q lacks %q", id, i.Waiting.Ref, p)
		}
	}
}

func TestPartDepStuck(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("dead"), partSpec("live"), partSpec("both", "dead", "live"),
		partSpec("done"), partSpec("sha"), partSpec("after-done", "done"), partSpec("after-sha", "sha"), partSpec("gone"),
		partSpec("after-gone", "gone")})
	noErr(t, err)

	dead, live, both, done, sha, afterDone, afterSha, gone, afterGone :=
		ids[0], ids[1], ids[2], ids[3], ids[4], ids[5], ids[6], ids[7], ids[8]

	noErr(t, s.SetState(ctx, dead, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.SetMerged(ctx, done, RolePatrol, ""))
	noErr(t, s.SetMerged(ctx, sha, RolePatrol, "abc"))

	noErr(t, s.SetState(ctx, gone, RolePatrol, StateWontfix, Waiting{}))
	noErr(t, s.Delete(ctx, t.TempDir(), gone))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	wantPartWait(t, s, both, WaitDep, fmt.Sprintf("#%d #%d", dead, live))
	wantPartWait(t, s, afterDone, "")
	wantPartWait(t, s, afterSha, "")
	wantPartWait(t, s, afterGone, WaitUserAction, "waiting on gone, which is missing")

	if i, _ := s.Get(ctx, afterGone); strings.Contains(i.Waiting.Ref, "#0") {
		t.Errorf("ref %q names no dep", i.Waiting.Ref)
	}

	noErr(t, s.SetMerged(ctx, live, RolePatrol, "def"))

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	wantPartWait(t, s, both, WaitUserAction, fmt.Sprintf("#%d", dead), "wontfix")

	last := feedLast(t, s)

	_, err = s.ReleaseDeps(ctx)
	noErr(t, err)

	if got := feedLast(t, s); got != last {
		t.Errorf("second call wrote feed rows up to %d, was %d", got, last)
	}
}

func openComments(t *testing.T, s *Store, id int64) []Comment {
	t.Helper()

	cs, err := s.Comments(t.Context(), id)
	noErr(t, err)

	return Unanswered(cs)
}

func TestRetryAnswersOpenComments(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	first, err := s.AddComment(ctx, id, AuthorUser, "one", 0)
	noErr(t, err)

	second, err := s.AddComment(ctx, id, AuthorUser, "two", 0)
	noErr(t, err)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "Fixed the cause.", 0))

	if open := openComments(t, s, id); len(open) != 0 {
		t.Fatalf("open after the retry: %+v", open)
	}

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	if len(cs) != 4 || cs[2].ReplyTo != first || cs[2].Author != RoleSteward || cs[2].Body != "Fixed the cause." ||
		cs[3].ReplyTo != second || cs[3].Body != "Rerunning code." {
		t.Errorf("comments %+v", cs)
	}

	if step, _, _, rerr := s.Retried(ctx, id); rerr != nil || step != StepCode {
		t.Errorf("retried %q, %v", step, rerr)
	}
}

func TestRetryTextIsRerunComment(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "Fixed the cause.", 0))

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	if len(cs) != 1 || cs[0].Author != RoleSteward || cs[0].Kind != CmtRerun || cs[0].ReplyTo != 0 ||
		cs[0].Body != "Fixed the cause." {
		t.Errorf("comments %+v", cs)
	}

	id = working(t, s)
	first, err := s.AddComment(ctx, id, AuthorUser, "one", 0)
	noErr(t, err)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "Fixed the cause.", 0))

	cs, err = s.Comments(ctx, id)
	noErr(t, err)

	if len(cs) != 2 || cs[1].ReplyTo != first || cs[1].Kind != "" {
		t.Errorf("comments %+v", cs)
	}
}

func TestRetryLeavesNewerCommentsOpen(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	var clock int64

	s.now = func() time.Time { return time.Unix(clock, 0) }

	clock = 100
	_, err := s.AddComment(ctx, id, AuthorUser, "old", 0)
	noErr(t, err)

	clock = 200
	late, err := s.AddComment(ctx, id, AuthorUser, "late", 0)
	noErr(t, err)

	clock = 300

	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "", 200))

	if open := openComments(t, s, id); len(open) != 1 || open[0].ID != late {
		t.Errorf("open %+v, want the late comment", open)
	}

	if step, _, _, rerr := s.Retried(ctx, id); rerr != nil || step != StepCode {
		t.Errorf("retried %q, %v", step, rerr)
	}
}

func TestAnswerOpenRepliesEveryOpenComment(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	var clock int64

	s.now = func() time.Time { return time.Unix(clock, 0) }

	n, err := s.AnswerOpen(ctx, id, RoleSteward, "Nothing to answer.", 0)
	if err != nil || n != 0 {
		t.Fatalf("none open: %d, %v", n, err)
	}

	clock = 100
	first, err := s.AddComment(ctx, id, AuthorUser, "one", 0)
	noErr(t, err)

	second, err := s.AddComment(ctx, id, AuthorUser, "two", 0)
	noErr(t, err)

	clock = 200
	late, err := s.AddComment(ctx, id, AuthorUser, "late", 0)
	noErr(t, err)

	clock = 300

	n, err = s.AnswerOpen(ctx, id, RoleSteward, "The answer.", 200)
	if err != nil || n != 2 {
		t.Fatalf("answered %d, %v", n, err)
	}

	if open := openComments(t, s, id); len(open) != 1 || open[0].ID != late {
		t.Errorf("open %+v, want the late comment", open)
	}

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	type reply struct {
		author  string
		to      int64
		isFirst bool
	}

	got := make([]reply, 0, len(cs))

	for _, c := range cs[3:] {
		got = append(got, reply{c.Author, c.ReplyTo, c.Body == "The answer."})
	}

	if want := []reply{{RoleSteward, first, true}, {RoleSteward, second, false}}; len(cs) != 5 || !slices.Equal(got, want) {
		t.Errorf("replies %+v, want %+v", got, want)
	}
}

func TestAnswerOpenRefusesEmptyText(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := working(t, s)

	if _, err := s.AnswerOpen(t.Context(), id, RoleSteward, "  ", 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty text: %v", err)
	}
}

func TestReplyOpenAnswersEarlierOpen(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	first, err := s.AddComment(ctx, id, AuthorUser, "one", 0)
	noErr(t, err)

	second, err := s.AddComment(ctx, id, AuthorUser, "two", 0)
	noErr(t, err)

	_, err = s.ReplyOpen(ctx, id, RoleSteward, "The answer.", second, 0)
	noErr(t, err)

	if open := openComments(t, s, id); len(open) != 0 {
		t.Fatalf("open after the reply: %+v", open)
	}

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	bodies := map[int64]string{}

	for _, c := range cs {
		bodies[c.ReplyTo] = c.Body
	}

	if bodies[second] != "The answer." || bodies[first] != "Answered above." {
		t.Errorf("replies %v", bodies)
	}
}

func TestReplyOpenSkipsAfterBefore(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	var clock int64

	s.now = func() time.Time { return time.Unix(clock, 0) }

	clock = 100
	early, err := s.AddComment(ctx, id, AuthorUser, "early", 0)
	noErr(t, err)

	clock = 200
	late, err := s.AddComment(ctx, id, AuthorUser, "late", 0)
	noErr(t, err)

	clock = 300

	_, err = s.ReplyOpen(ctx, id, RoleSteward, "The answer.", early, 200)
	noErr(t, err)

	if open := openComments(t, s, id); len(open) != 1 || open[0].ID != late {
		t.Errorf("open %+v, want the late comment", open)
	}
}

func TestReplyOpenNonUserTarget(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	note, err := s.AddComment(ctx, id, RoleSteward, "note", 0)
	noErr(t, err)

	user, err := s.AddComment(ctx, id, AuthorUser, "question", 0)
	noErr(t, err)

	_, err = s.ReplyOpen(ctx, id, RoleSteward, "The answer.", note, 0)
	noErr(t, err)

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	if len(cs) != 4 || cs[2].ReplyTo != note || cs[2].Body != "The answer." || cs[3].ReplyTo != user {
		t.Errorf("comments %+v", cs)
	}

	if open := openComments(t, s, id); len(open) != 0 {
		t.Errorf("open %+v", open)
	}
}

func TestRetryRefusedLeavesNoComment(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "x")

	_, err := s.AddComment(ctx, id, AuthorUser, "one", 0)
	noErr(t, err)

	if err = s.Retry(ctx, id, RoleSteward, StepCode, "text", 0); !errors.Is(err, ErrState) {
		t.Fatalf("retry of a new issue: %v, want not allowed", err)
	}

	if n := commentRows(t, s); n != 1 {
		t.Errorf("%d comments, want the user's only", n)
	}

	if slices.Contains(feedKinds(t, s), EventRetried) {
		t.Error("a refused retry was recorded")
	}

	if err = s.Retry(ctx, id, "boss", StepGroom, "", 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown actor: %v", err)
	}
}

func TestRetryReplacesShipAsk(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		action      string
		actor, step string
		replaced    bool
	}{
		"foreman code": {ActShip, RoleForeman, StepCode, true},
		"post ask":     {ActPost, RoleForeman, StepCode, false},
		"land ask":     {ActLand, RoleForeman, StepPlan, false},
		"review step":  {ActShip, RoleForeman, StepReview, false},
		"user":         {ActShip, AuthorUser, StepCode, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, ctx := newStore(t), t.Context()

			ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api")})
			noErr(t, err)

			id := ids[0]
			noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

			ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "go?", Options: []Option{{Key: "go", Label: "go", Action: c.action}}})
			noErr(t, err)

			err = s.Retry(ctx, id, c.actor, c.step, "", 0)
			if c.replaced {
				noErr(t, err)
			} else if !errors.Is(err, ErrState) {
				t.Fatalf("retry: %v, want not allowed", err)
			}

			it, err := s.Get(ctx, id)
			noErr(t, err)

			asks, err := s.Asks(ctx, id)
			noErr(t, err)

			all, err := s.Comments(ctx, id)
			noErr(t, err)

			if !c.replaced {
				if it.State != StateAsking || len(all) != 0 || slices.ContainsFunc(asks, func(a Ask) bool { return a.Answered != 0 }) {
					t.Errorf("part %s, asks %+v, comments %+v; want all untouched", it.State, asks, all)
				}

				return
			}

			if it.State != StateWorking || asks[0].AnswerKey != AnswerClosed {
				t.Errorf("part %s, asks %+v; want working with the ship ask closed", it.State, asks)
			}

			if len(all) != 1 || all[0].Author != RolePatrol || !strings.Contains(all[0].Body, strconv.FormatInt(ask, 10)) {
				t.Errorf("comments %+v, want patrol's about ask %d", all, ask)
			}

			if _, err = s.Answer(ctx, ask, "go", ""); err == nil {
				t.Error("the replaced ship ask took an answer")
			}
		})
	}
}

func TestRetryRefusedWhileChecksRun(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	st, err := s.StartStep(ctx, id, StepChecks, RolePatrol, Tier{})
	noErr(t, err)

	err = s.Retry(ctx, id, RoleSteward, StepChecks, "", 0)
	if !errors.Is(err, ErrState) || !strings.Contains(err.Error(), fmt.Sprintf("still run as step %d", st.ID)) {
		t.Fatalf("retry of running checks: %v", err)
	}

	if slices.Contains(feedKinds(t, s), EventRetried) {
		t.Error("a refused retry was recorded")
	}

	_, err = s.EndStep(ctx, st.ID, &End{Result: ResBlocked, Output: Output{Report: "no output"}})
	noErr(t, err)
	noErr(t, s.Retry(ctx, id, RoleSteward, StepChecks, "", 0))
}

func TestRetryOnStoppedItem(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWaiting, Waiting{Reason: WaitUserAction, Ref: "code stopped"}))

	if err := s.Retry(ctx, id, AuthorUser, StepCode, "", 0); !errors.Is(err, ErrState) {
		t.Errorf("code retry on a stopped issue: %v, want not allowed until its resume", err)
	}

	noErr(t, s.Retry(ctx, id, AuthorUser, StepTriage, "", 0))

	other := working(t, s)

	noErr(t, s.SetState(ctx, other, RolePatrol, StateWaiting, Waiting{Reason: WaitDep, Ref: "x"}))

	if err := s.Retry(ctx, other, AuthorUser, StepCode, "", 0); !errors.Is(err, ErrState) {
		t.Errorf("code retry on a dependency wait: %v, want not allowed", err)
	}

	noErr(t, s.Retry(ctx, other, AuthorUser, StepGroom, "", 0))

	noErr(t, s.SetState(ctx, id, RolePatrol, StateNew, Waiting{}))
}

// waitRig is a store whose parts hold open ci, team review, merged and rollout steps.
type waitRig struct {
	t *testing.T
	s *Store
}

func (w waitRig) part(name string) int64 {
	w.t.Helper()

	id, err := w.s.File(w.t.Context(), &NewItem{Kind: KindPart, Task: "K-1", Name: name, Repo: "app", Branch: "K-1-" + name,
		Origin: OriginUser, Title: "p"})
	noErr(w.t, err)
	noErr(w.t, w.s.SetState(w.t.Context(), id, RolePatrol, StateWorking, Waiting{}))

	return id
}

func (w waitRig) open(id int64, steps ...string) {
	w.t.Helper()

	for _, step := range steps {
		_, err := w.s.StartStep(w.t.Context(), id, step, RolePatrol, Tier{})
		noErr(w.t, err)
	}
}

func (w waitRig) steps(id int64) map[string]*Step {
	w.t.Helper()

	steps, err := w.s.Steps(w.t.Context(), id, 0)
	noErr(w.t, err)

	out := map[string]*Step{}
	for k := range steps {
		out[steps[k].Step] = &steps[k]
	}

	return out
}

func (w waitRig) retry(id int64, step string) error {
	return w.s.Retry(w.t.Context(), id, RoleForeman, step, "", 0)
}

// stopped: a retry of code or plan ends ci and team review with the retry's report, then journals the retry.
func (w waitRig) stopped(retry string) {
	w.t.Helper()

	id := w.part("p" + retry)
	w.open(id, StepCI, StepTeamReview)
	noErr(w.t, w.retry(id, retry))

	for _, step := range []string{StepCI, StepTeamReview} {
		got := w.steps(id)[step]
		if got.Ended == 0 || got.Result != ResStopped || !strings.Contains(got.Output.Report, "retry of "+retry) {
			w.t.Errorf("%s after a %s retry: %+v, want stopped with the retry report", step, retry, got)
		}
	}

	if kinds := feedKinds(w.t, w.s); kinds[len(kinds)-1] != EventRetried {
		w.t.Errorf("%s retry journaled %v, want item.retried last", retry, kinds)
	}
}

// merged: a code or plan retry on a part whose MR merged is refused, records nothing and leaves rollout open.
func (w waitRig) merged() {
	w.t.Helper()

	for _, retry := range []string{StepCode, StepPlan} {
		id := w.part("merged" + retry)
		w.open(id, StepMerged, StepRollout)

		sid := w.steps(id)[StepMerged].ID
		_, err := w.s.EndStep(w.t.Context(), sid, &End{Result: ResMerged})
		noErr(w.t, err)

		before := len(feedKinds(w.t, w.s))

		err = w.retry(id, retry)
		if !errors.Is(err, ErrState) || !strings.Contains(err.Error(), "its MR merged") {
			w.t.Fatalf("%s retry after a merge: %v, want ErrState naming the merge", retry, err)
		}

		if got := len(feedKinds(w.t, w.s)); got != before {
			w.t.Errorf("%s retry after a merge journaled %d events", retry, got-before)
		}

		if st := w.steps(id)[StepRollout]; st.Ended != 0 {
			w.t.Errorf("a refused %s retry ended rollout: %+v", retry, st)
		}
	}
}

// kept: a retry of review ends nothing, one of code ends ci and merged but not rollout.
func (w waitRig) kept() {
	w.t.Helper()

	id := w.part("keep")
	w.open(id, StepCI, StepMerged, StepRollout)
	noErr(w.t, w.retry(id, StepReview))

	for step, st := range w.steps(id) {
		if st.Ended != 0 {
			w.t.Errorf("%s ended by a review retry", step)
		}
	}

	noErr(w.t, w.retry(id, StepCode))

	got := w.steps(id)
	if got[StepCI].Result != ResStopped || got[StepMerged].Result != ResStopped || got[StepRollout].Ended != 0 {
		w.t.Errorf("steps after a code retry: ci %q, merged %q, rollout %d, want ci and merged stopped", got[StepCI].Result,
			got[StepMerged].Result, got[StepRollout].Ended)
	}
}

// refused: a retry the state refuses and an issue's retry leave the step open.
func (w waitRig) refused() {
	w.t.Helper()

	id := w.part("refused")
	w.open(id, StepTeamReview)
	noErr(w.t, w.s.SetState(w.t.Context(), id, RolePatrol, StateWaiting, Waiting{Reason: WaitDep, Ref: "x"}))

	if err := w.retry(id, StepCode); !errors.Is(err, ErrState) {
		w.t.Fatalf("retry on a dependency wait: %v, want not allowed", err)
	}

	if st := w.steps(id)[StepTeamReview]; st.Ended != 0 {
		w.t.Errorf("a refused retry ended team review: %+v", st)
	}

	issue := working(w.t, w.s)
	w.open(issue, StepCI)
	noErr(w.t, w.retry(issue, StepCode))

	if st := w.steps(issue)[StepCI]; st.Ended != 0 {
		w.t.Errorf("an issue's retry ended ci: %+v", st)
	}
}

// A retry of code or plan ends the open ci and team review steps of a part; nothing else it holds.
func TestRetryStopsOpenWait(t *testing.T) {
	t.Parallel()

	w := waitRig{t: t, s: newStore(t)}

	w.stopped(StepCode)
	w.stopped(StepPlan)
	w.kept()
	w.merged()
	w.refused()
}

func TestRetryTeamReviewMergedRefused(t *testing.T) {
	t.Parallel()

	w := waitRig{t: t, s: newStore(t)}
	ctx := t.Context()
	id := w.part("merged")

	w.open(id, StepMerged)
	_, err := w.s.EndStep(ctx, w.steps(id)[StepMerged].ID, &End{Result: ResMerged})
	noErr(t, err)

	before := len(feedKinds(t, w.s))

	err = w.s.RetryTeamReview(ctx, id, RoleForeman, "", "- discussion d1 by a: x", 0)
	if !errors.Is(err, ErrState) {
		t.Fatalf("retry after a merge: %v, want ErrState", err)
	}

	if got := len(feedKinds(t, w.s)); got != before {
		t.Errorf("a refused retry journaled %d events", got-before)
	}

	i, err := w.s.Get(ctx, id)
	noErr(t, err)

	kept, err := w.s.KeptEvents(ctx)
	noErr(t, err)

	if i.Shape.TeamReview || len(kept) != 0 {
		t.Errorf("a refused retry left shape %+v and kept %+v", i.Shape, kept)
	}
}

func TestRetryTeamReviewEndsMergedWait(t *testing.T) {
	t.Parallel()

	w := waitRig{t: t, s: newStore(t)}
	ctx := t.Context()
	id := w.part("wait")

	w.open(id, StepCI, StepMerged)
	noErr(t, w.s.RetryTeamReview(ctx, id, RoleForeman, "", "", 0))

	got := w.steps(id)
	for _, step := range []string{StepCI, StepMerged} {
		if got[step].Result != ResStopped {
			t.Errorf("%s after the retry: %+v, want stopped", step, got[step])
		}
	}

	i, err := w.s.Get(ctx, id)
	noErr(t, err)

	if !i.Shape.TeamReview {
		t.Errorf("shape %+v, want the team review on", i.Shape)
	}

	if kinds := feedKinds(t, w.s); kinds[len(kinds)-1] != EventRetried {
		t.Errorf("journal %v, want item.retried last", kinds)
	}
}

func TestRetryTeamReviewKeepsThreads(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	w := waitRig{t: t, s: s}

	empty, withThreads := w.part("none"), w.part("some")

	noErr(t, s.RetryTeamReview(ctx, empty, RoleForeman, "", "", 0))
	noErr(t, s.RetryTeamReview(ctx, withThreads, RoleForeman, "", "- discussion d1 by a at f.go:3: x", 0))

	kept, err := s.KeptEvents(ctx)
	noErr(t, err)

	if len(kept) != 1 || kept[0].Item != withThreads || kept[0].Step != StepTeamReview || kept[0].End.Result != ResThreads ||
		kept[0].End.Output.Report != "- discussion d1 by a at f.go:3: x" {
		t.Errorf("kept %+v, want the threads of the second part only", kept)
	}
}

func TestReopenTeamReviewKeepsUserComments(t *testing.T) {
	t.Parallel()

	w := waitRig{t: t, s: newStore(t)}
	ctx := t.Context()
	id := w.part("wait")

	w.open(id, StepMerged)

	_, err := w.s.AddComment(ctx, id, AuthorUser, "why so slow?", 0)
	noErr(t, err)

	const line = "- discussion d1 by a: x"
	noErr(t, w.s.ReopenTeamReview(ctx, id, line))

	if s := w.steps(id)[StepMerged]; s.Result != ResStopped {
		t.Errorf("merged step %+v, want stopped", s)
	}

	kept, err := w.s.KeptEvents(ctx)
	noErr(t, err)

	if len(kept) != 1 || kept[0].Step != StepTeamReview || kept[0].End.Output.Report != line {
		t.Errorf("kept %+v, want the threads", kept)
	}

	if open := openComments(t, w.s, id); len(open) != 1 {
		t.Errorf("open comments %+v, want the user's one", open)
	}
}

func TestRetryByUserRepliesAsPatrol(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	noErr(t, s.Retry(ctx, id, AuthorUser, StepCode, "try again", 0))

	if open := openComments(t, s, id); len(open) != 0 {
		t.Fatalf("open %+v", open)
	}

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	if len(cs) != 2 || cs[0].Author != AuthorUser || cs[0].Body != "try again" || cs[1].Author != RolePatrol || cs[1].ReplyTo != cs[0].ID {
		t.Errorf("comments %+v", cs)
	}
}

func TestRetryWithoutOpenCommentKeepsTheText(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "Fixed.", 0))
	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "", 0))

	cs, err := s.Comments(ctx, id)
	noErr(t, err)

	if len(cs) != 1 || cs[0].Author != RoleSteward || cs[0].Body != "Fixed." || cs[0].ReplyTo != 0 {
		t.Errorf("comments %+v", cs)
	}
}

func TestProblemStands(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	const text = "needs you: coder blocked"

	stands := func(text string, comment bool) bool {
		t.Helper()

		got, err := s.ProblemStands(ctx, id, text, comment)
		noErr(t, err)

		return got
	}

	if stands(text, false) {
		t.Fatal("stands with no problem")
	}

	noErr(t, s.Problem(ctx, id, RolePatrol, text))

	if !stands(text, false) || !stands("needs you:  coder blocked ", false) || stands("needs you: other", false) {
		t.Error("a recorded problem does not stand, or another one does")
	}

	_, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "sonnet"})
	noErr(t, err)

	if stands(text, false) {
		t.Error("stands after a step start")
	}

	noErr(t, s.Problem(ctx, id, RolePatrol, text))
	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "", 0))

	if stands(text, false) {
		t.Error("stands after a retry")
	}

	noErr(t, s.Problem(ctx, id, RolePatrol, text))

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "q", Options: []Option{{Key: "A", Label: "Rework", Action: ActRework}}})
	noErr(t, err)

	_, err = s.Answer(ctx, ask, "A", "")
	noErr(t, err)

	if stands(text, false) {
		t.Error("stands after an answer")
	}

	long := "needs you: " + strings.Repeat("ж", 400)

	noErr(t, s.Problem(ctx, id, RolePatrol, long))

	if !stands(long, false) {
		t.Error("a long problem does not stand")
	}
}

func TestProblemStandsClearedByAccept(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := codedIssue(t, s)

	const text = "needs you: code asks"

	stands := func() bool {
		t.Helper()

		got, err := s.ProblemStands(ctx, id, text, false)
		noErr(t, err)

		return got
	}

	noErr(t, s.Problem(ctx, id, RolePatrol, text))

	if !stands() {
		t.Fatal("a recorded problem does not stand")
	}

	_, err := s.Accept(ctx, id, &Acceptance{Actor: AuthorUser})
	noErr(t, err)

	if stands() {
		t.Error("stands after an accept")
	}

	noErr(t, s.Problem(ctx, id, RolePatrol, text))

	if !stands() {
		t.Error("a problem after the accept does not stand")
	}
}

func TestProblemStandsForACommentReason(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	const text = "needs you: user comment"

	stands := func() bool {
		t.Helper()

		got, err := s.ProblemStands(ctx, id, text, true)
		noErr(t, err)

		return got
	}

	_, err := s.AddComment(ctx, id, AuthorUser, "one", 0)
	noErr(t, err)
	noErr(t, s.Problem(ctx, id, RolePatrol, text))

	if !stands() {
		t.Error("does not stand after the problem")
	}

	_, err = s.AddComment(ctx, id, RoleSteward, "reply", 0)
	noErr(t, err)

	if !stands() {
		t.Error("a steward's comment ended it")
	}

	_, err = s.AddComment(ctx, id, AuthorUser, "two", 0)
	noErr(t, err)

	if stands() {
		t.Error("stands after a newer user comment")
	}

	got, err := s.ProblemStands(ctx, id, text, false)
	noErr(t, err)

	if !got {
		t.Error("a non-comment reason ignores the comment")
	}
}

func putThreads(t *testing.T, s *Store, id int64) {
	t.Helper()

	noErr(t, s.PutDoc(t.Context(), id, RoleForeman, &Threads{Threads: []Thread{{ID: "d1", Fix: true, Note: "keep it"}}}))
}

func putPlan(t *testing.T, s *Store, id int64) {
	t.Helper()

	p := &Plan{Cause: "a.go:1", NoTests: "data", Files: []contract.File{{Path: "a.go", Op: contract.OpNew, Change: "add it"}}}
	noErr(t, s.PutDoc(t.Context(), id, RoleArchitect, p))
}

func wantSuperseded(t *testing.T, s *Store, id int64, retry string, plan bool) {
	t.Helper()

	gotRetry, gotPlan, err := s.ThreadsSuperseded(t.Context(), id)
	noErr(t, err)

	if gotRetry != retry || gotPlan != plan {
		t.Errorf("superseded %q, %v; want %q, %v", gotRetry, gotPlan, retry, plan)
	}
}

func TestThreadsSupersededByRetryText(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := working(t, s)

	putThreads(t, s, id)
	noErr(t, s.Retry(t.Context(), id, RoleForeman, StepCode, "  Drop the grants.  ", 0))
	noErr(t, s.Retry(t.Context(), id, AuthorUser, StepCode, "Drop the foreign grants.", 0))

	wantSuperseded(t, s, id, "Drop the foreign grants.", false)
}

func TestThreadsSupersededIgnoresTextlessAndOtherStepRetry(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := working(t, s)

	putThreads(t, s, id)
	noErr(t, s.Retry(t.Context(), id, RoleForeman, StepCode, "", 0))
	noErr(t, s.Retry(t.Context(), id, RoleForeman, StepReview, "Look again.", 0))

	wantSuperseded(t, s, id, "", false)
}

func TestThreadsSupersededByPlan(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := working(t, s)

	putThreads(t, s, id)
	putPlan(t, s, id)

	wantSuperseded(t, s, id, "", true)
}

func TestThreadsSupersededNewerThreadsWinInOneSecond(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	s.now = func() time.Time { return time.Unix(1000, 0) }
	id := working(t, s)

	putThreads(t, s, id)
	noErr(t, s.Retry(t.Context(), id, RoleForeman, StepCode, "Drop the grants.", 0))
	putPlan(t, s, id)
	wantSuperseded(t, s, id, "Drop the grants.", true)

	putThreads(t, s, id)
	wantSuperseded(t, s, id, "", false)
}

func TestThreadsSupersededWithoutThreads(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := working(t, s)

	noErr(t, s.Retry(t.Context(), id, RoleForeman, StepCode, "Drop the grants.", 0))
	putPlan(t, s, id)

	wantSuperseded(t, s, id, "", false)
}

// codedIssue is an issue in work with a finished code round.
func codedIssue(t *testing.T, s *Store) int64 {
	t.Helper()

	id := working(t, s)
	st := startedStep(t, s, id, StepCode, RoleCoder)
	_, err := s.EndStep(t.Context(), st.ID, &End{Result: ResDone})
	noErr(t, err)

	return id
}

func TestStoreAccept(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := codedIssue(t, s)

	late, review, askID := acceptSetup(t, s, id)

	child, err := s.Accept(ctx, id, &Acceptance{Actor: RoleSteward, Text: "good enough", Before: 200,
		Child: &NewItem{Category: "bug", Origin: OriginSteward, Parent: id, Title: "Findings left", Body: "- nil deref"}})
	noErr(t, err)

	kid, err := s.Get(ctx, child)
	noErr(t, err)

	if kid.Parent != id || kid.Body != "- nil deref" || kid.Origin != OriginSteward {
		t.Errorf("child %+v", kid)
	}

	checkAccepted(t, s, id, late, review.ID, askID)

	none, err := s.Accepted(ctx, file(t, s, "other"))
	if err != nil || none != nil {
		t.Errorf("no accept: %+v %v", none, err)
	}
}

// acceptSetup gives the issue an old and a late comment, a review round and an open ask; the store's clock stands at 300.
func acceptSetup(t *testing.T, s *Store, id int64) (late int64, review Step, askID int64) {
	t.Helper()

	ctx := t.Context()

	var clock int64

	s.now = func() time.Time { return time.Unix(clock, 0) }

	clock = 100
	_, err := s.AddComment(ctx, id, AuthorUser, "old", 0)
	noErr(t, err)

	clock = 200
	late, err = s.AddComment(ctx, id, AuthorUser, "late", 0)
	noErr(t, err)

	review = startedStep(t, s, id, StepReview, RoleReviewer)
	_, err = s.EndStep(ctx, review.ID, &End{Result: ResFindings})
	noErr(t, err)

	askID, err = s.AskUser(ctx, &Ask{Item: id, Step: review.ID, Question: "continue?",
		Options: []Option{{Key: "Accept", Label: "x", Action: ActAccept}}})
	noErr(t, err)

	clock = 300

	return late, review, askID
}

// checkAccepted says the accept closed the asks, left the late comment open and recorded the newest step and ask.
func checkAccepted(t *testing.T, s *Store, id, late, review, askID int64) {
	t.Helper()

	ctx := t.Context()

	it, err := s.Get(ctx, id)
	noErr(t, err)

	asks, err := s.Asks(ctx, id)
	noErr(t, err)

	if it.State != StateWorking || it.Attempt != 1 || len(asks) != 1 || asks[0].AnswerKey != AnswerClosed {
		t.Errorf("issue %s attempt %d, asks %+v", it.State, it.Attempt, asks)
	}

	if open := openComments(t, s, id); len(open) != 1 || open[0].ID != late {
		t.Errorf("open comments %+v, want the late one", open)
	}

	checkAcceptedEvent(t, s, id, review, askID)
}

// checkAcceptedEvent says the accept recorded the newest step and ask.
func checkAcceptedEvent(t *testing.T, s *Store, id, review, askID int64) {
	t.Helper()

	got, err := s.Accepted(t.Context(), id)
	noErr(t, err)

	if got == nil || got.Attempt != 1 || got.After != review || got.Ask != askID || got.Seq == 0 {
		t.Errorf("accepted %+v", got)
	}
}

func TestAcceptedRecordsActorAndText(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct{ actor, text, want string }{
		"first line": {RoleSteward, "  good enough \nsecond line", "good enough"},
		"no text":    {AuthorUser, "", ""},
	} {
		s := newStore(t)
		id := codedIssue(t, s)

		_, err := s.Accept(t.Context(), id, &Acceptance{Actor: c.actor, Text: c.text})
		noErr(t, err)

		got, err := s.Accepted(t.Context(), id)
		noErr(t, err)

		if got == nil || got.Actor != c.actor || got.Text != c.want {
			t.Errorf("%s: accepted %+v, want %s %q", name, got, c.actor, c.want)
		}
	}
}

func TestStoreAcceptFilesNoChildWithoutFindings(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := codedIssue(t, s)

	before, err := s.List(ctx, Filter{})
	noErr(t, err)

	child, err := s.Accept(ctx, id, &Acceptance{Actor: AuthorUser})
	noErr(t, err)

	after, err := s.List(ctx, Filter{})
	noErr(t, err)

	if child != 0 || len(after) != len(before) {
		t.Errorf("child %d, %d items before, %d after", child, len(before), len(after))
	}

	if _, err = s.Accept(ctx, 9999, &Acceptance{Actor: AuthorUser}); !errors.Is(err, ErrNoItem) {
		t.Errorf("an unknown issue: %v", err)
	}

	if _, err = s.Accept(ctx, id, &Acceptance{Actor: "nobody"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown author: %v", err)
	}

	if _, err = s.Accept(ctx, file(t, s, "new"), &Acceptance{Actor: AuthorUser}); !errors.Is(err, ErrState) {
		t.Errorf("a new issue: %v", err)
	}
}

func TestStoreAcceptKeepsTheAttemptOfAStoppedIssue(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := codedIssue(t, s)

	noErr(t, s.SetState(ctx, id, AuthorUser, StateWaiting, Waiting{Reason: WaitUserAction, Ref: "stopped"}))

	_, err := s.Accept(ctx, id, &Acceptance{Actor: AuthorUser})
	noErr(t, err)

	it, err := s.Get(ctx, id)
	noErr(t, err)

	steps, err := s.Steps(ctx, id, 0)
	noErr(t, err)

	if it.State != StateWorking || it.Attempt != 1 || len(steps) != 1 {
		t.Errorf("state %s attempt %d, %d steps", it.State, it.Attempt, len(steps))
	}

	noErr(t, s.SetState(ctx, id, AuthorUser, StateWaiting, Waiting{Reason: WaitDep, Ref: "#2"}))

	if _, err = s.Accept(ctx, id, &Acceptance{Actor: AuthorUser}); !errors.Is(err, ErrState) {
		t.Errorf("an issue waiting on a dependency: %v", err)
	}
}

func TestStoreAhead(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := codedIssue(t, s)

	ahead := func() []int64 {
		t.Helper()

		resumed, err := s.Ahead(ctx)
		noErr(t, err)

		return resumed
	}

	if r := ahead(); len(r) != 0 {
		t.Fatalf("nothing is ahead: %v", r)
	}

	noErr(t, s.SetState(ctx, id, AuthorUser, StateWaiting, Waiting{Reason: WaitUserAction, Ref: "stopped"}))
	noErr(t, s.SetState(ctx, id, AuthorUser, StateGroomed, Waiting{}))

	if r := ahead(); !slices.Equal(r, []int64{id}) {
		t.Fatalf("resumed %v, want #%d", r, id)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	if r := ahead(); !slices.Equal(r, []int64{id}) {
		t.Fatalf("resumed and taken %v, want #%d", r, id)
	}

	startedStep(t, s, id, StepCode, RoleCoder)

	if r := ahead(); len(r) != 0 {
		t.Fatalf("resumed once a step started: %v", r)
	}
}

func TestFirstTakes(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	older, newer, fresh := file(t, s, "taken second"), file(t, s, "taken first"), file(t, s, "never taken")

	for _, id := range []int64{older, newer, fresh} {
		noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))
	}

	noErr(t, s.SetState(ctx, newer, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.SetState(ctx, older, RolePatrol, StateWorking, Waiting{}))

	first, err := s.FirstTakes(ctx, []int64{older, newer, fresh})
	noErr(t, err)

	if _, ok := first[fresh]; ok || first[newer] == 0 || first[newer] >= first[older] {
		t.Fatalf("first takes %v: want #%d taken before #%d, #%d absent", first, newer, older, fresh)
	}

	noErr(t, s.SetState(ctx, newer, RolePatrol, StateGroomed, Waiting{}))
	noErr(t, s.SetState(ctx, newer, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.SetState(ctx, older, RolePatrol, StateWaiting, Waiting{Reason: WaitSlot}))
	noErr(t, s.ResumeSlot(ctx, older))

	again, err := s.FirstTakes(ctx, []int64{older, newer})
	noErr(t, err)

	if again[newer] != first[newer] || again[older] != first[older] {
		t.Errorf("after a regroom and a slot resume %v, want the first takes %v", again, first)
	}
}

func TestLeveled(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id, other, fresh := file(t, s, "reload fails"), file(t, s, "lowered again"), file(t, s, "not groomed")

	leveled := func() []int64 {
		t.Helper()

		ids, err := s.Leveled(ctx, []string{"breakage"})
		noErr(t, err)

		return ids
	}

	for _, x := range []int64{id, other, fresh} {
		noErr(t, s.SetLevel(ctx, x, RoleSteward, "breakage", "triage"))
	}

	noErr(t, s.SetLevel(ctx, other, RoleSteward, "high", "lowered"))
	noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.PutGroom(ctx, other, RoleLead, groom(SizeS, "b.go")))

	if got := leveled(); !slices.Equal(got, []int64{id}) {
		t.Fatalf("leveled %v, want #%d alone: #%d was lowered, #%d is not groomed", got, id, other, fresh)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateLanded, Waiting{}))

	if got := leveled(); len(got) != 0 {
		t.Errorf("leveled %v once it landed, want none", got)
	}
}

func TestSetLevelKeepsTheUsers(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := file(t, s, "urgent")

	noErr(t, s.SetLevel(ctx, id, AuthorUser, "next", ""))

	if err := s.SetLevel(ctx, id, RoleSteward, "normal", "triage"); !errors.Is(err, ErrUserLevel) {
		t.Fatalf("steward over the user's level: %v, want %v", err, ErrUserLevel)
	}

	noErr(t, s.SetLevel(ctx, id, AuthorUser, "high", ""))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.Level != "high" || i.LevelBy != AuthorUser {
		t.Errorf("level %q by %q, want high by the user", i.Level, i.LevelBy)
	}
}

func TestWaitFeatureColumn(t *testing.T) {
	t.Parallel()

	var c ItemView

	c.Kind, c.State, c.Waiting = KindPart, StateWaiting, Waiting{Reason: WaitFeature, Ref: "docker"}

	if got := partColumn(&c); got != ColWork {
		t.Errorf("waiting for a feature with no step: %s, want %s", got, ColWork)
	}

	c.Steps = []Step{{Step: StepCI}}

	if got := partColumn(&c); got != ColMR {
		t.Errorf("waiting for a feature after ci: %s, want %s", got, ColMR)
	}

	c.Waiting = Waiting{Reason: WaitDeferred}

	if got := partColumn(&c); got != ColMR {
		t.Errorf("deferred after ci: %s, want %s", got, ColMR)
	}

	c.Waiting = Waiting{Reason: WaitUserAction}

	if got := partColumn(&c); got != ColYours {
		t.Errorf("waiting for the user: %s, want %s", got, ColYours)
	}
}

func TestAnswerDeferWaitsOnRef(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	_, err := s.db.ExecContext(ctx, `INSERT INTO task (key, stage) VALUES ('AB-1', 'parts'), ('AB-2', 'parts'), ('AB-3', 'done')`)
	noErr(t, err)

	part := func(name string) int64 {
		id, ferr := s.File(ctx, &NewItem{Kind: KindPart, Task: "AB-1", Name: name, Repo: "app", Branch: "AB-1-" + name, Origin: OriginUser, Title: name})
		noErr(t, ferr)
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

		return id
	}
	ask := func(id int64) int64 {
		a, aerr := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Options: []Option{{Key: "Later", Label: "later", Action: ActDefer}}})
		noErr(t, aerr)

		return a
	}

	other := part("other")
	closed := part("closed")
	noErr(t, s.SetState(ctx, closed, RolePatrol, StateWontfix, Waiting{}))

	id := part("api")
	open := ask(id)

	for _, text := range []string{
		"after the other one", "AB-2 AB-1", "#999", "AB-9", "AB-3", fmt.Sprintf("#%d", closed), fmt.Sprintf("#%d", id), "AB-1",
	} {
		if _, err = s.Answer(ctx, open, "Later", text); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v, want refused", text, err)
		}
	}

	got, err := s.Get(ctx, id)
	noErr(t, err)

	if got.State != StateAsking {
		t.Fatalf("after refusals %s, want asking", got.State)
	}

	for k, ref := range []string{"", fmt.Sprintf("#%d", other), "AB-2"} {
		p, a := id, open
		if k > 0 {
			p = part(fmt.Sprintf("p%d", k))
			a = ask(p)
		}

		_, err = s.Answer(ctx, a, "Later", " "+ref+" ")
		noErr(t, err)

		got, err = s.Get(ctx, p)
		noErr(t, err)

		if got.State != StateWaiting || got.Waiting != (Waiting{Reason: WaitDeferred, Ref: ref}) {
			t.Errorf("ref %q: %s %+v", ref, got.State, got.Waiting)
		}
	}
}

func TestPartRouteTest(t *testing.T) {
	t.Parallel()

	on := DerivePartShape(&PartSpec{Size: SizeM, Test: []string{"POST /apps answers 201"}}, false, nil)
	off := DerivePartShape(&PartSpec{Size: SizeM}, false, nil)

	if !on.Test || off.Test || DerivePartShape(&PartSpec{Size: SizeM, Test: []string{}}, false, nil).Test {
		t.Fatalf("shape flag: with checks %v, without %v", on.Test, off.Test)
	}

	review := slices.Index(Route(KindPart, &on), StepReview)

	got := Route(KindPart, &on)
	if test := slices.Index(got, StepTest); got[review+1] != StepMake || got[test-1] != StepDraft || got[test+1] != StepShip {
		t.Errorf("route with test checks %v, want make after review and test between draft and ship", got)
	}

	if slices.Contains(Route(KindPart, &off), StepTest) {
		t.Errorf("route without test checks runs the step: %v", Route(KindPart, &off))
	}

	if !PartSkippable(StepTest) {
		t.Error("the test step is not skippable")
	}

	skipped := on
	SkipShape(&skipped, StepTest)

	if skipped.Test || slices.Contains(Route(KindPart, &skipped), StepTest) {
		t.Errorf("SkipShape left the step on: %+v", skipped)
	}
}

func TestWaitDevkubeColumnAndSpec(t *testing.T) {
	t.Parallel()

	var c ItemView

	c.Kind, c.State, c.Waiting = KindPart, StateWaiting, Waiting{Reason: WaitDevkube, Ref: "K-2 holds core"}
	c.Steps = []Step{{Step: StepReview, Ended: 1}}

	if got := partColumn(&c); got != ColWork {
		t.Errorf("waiting for the devkube: %s, want %s", got, ColWork)
	}

	if err := (&PartSpec{Name: "a", Repo: "r", Branch: "b", Title: "T", Items: []string{"x"}, DoneWhen: []string{"y"}, Size: SizeS,
		Test: []string{"ok", " "}}).check(""); !errors.Is(err, ErrInvalid) {
		t.Errorf("a blank test check: %v", err)
	}
}

func TestRouteOfRaisedReview(t *testing.T) {
	t.Parallel()

	review := func(steps ...Step) string {
		for _, rs := range RouteOf(KindIssue, &Shape{Review: ReviewNone}, StateWorking, steps, nil) {
			if rs.Step == StepReview {
				return rs.Status
			}
		}

		return ""
	}

	if got := review(Step{ID: 1, Step: StepCode}); got != RouteSkipped {
		t.Errorf("no review step: %q, want skipped", got)
	}

	if got := review(Step{ID: 1, Step: StepReview}); got != RouteCurrent {
		t.Errorf("running review: %q, want current", got)
	}
}

func TestRouteForeignShip(t *testing.T) {
	t.Parallel()

	sh := &Shape{TeamReview: true, Rollout: true}
	ordinary := []Step{{ID: 1, Step: StepShip, Result: ResPushed, Ended: 2}}
	foreign := []Step{{ID: 1, Step: StepShip, Result: ResPushed, Ended: 2, Output: Output{Foreign: true}}}

	status := func(state State, steps []Step) map[string]string {
		out := map[string]string{}
		for _, rs := range RouteOf(KindPart, sh, state, steps, nil) {
			out[rs.Step] = rs.Status
		}

		return out
	}

	for _, state := range []State{StateAsking, StateDone} {
		got := status(state, foreign)

		for _, step := range []string{StepCI, StepTeamReview, StepMerged, StepRollout} {
			if got[step] != RouteSkipped {
				t.Errorf("%s: %s is %q, want skipped", state, step, got[step])
			}
		}

		if got[StepShip] == RouteSkipped {
			t.Errorf("%s: ship is skipped", state)
		}
	}

	got := status(StateWorking, ordinary)
	for _, step := range []string{StepCI, StepTeamReview, StepMerged, StepRollout} {
		if got[step] != RouteTodo {
			t.Errorf("an ordinary push: %s is %q, want todo", step, got[step])
		}
	}
}

func testAsk(answered int64, actions ...string) Ask {
	a := Ask{Question: "q", Answered: answered}
	for _, act := range actions {
		a.Options = append(a.Options, Option{Key: act, Label: act, Action: act})
	}

	return a
}

func currentOf(route []RouteStep) string {
	for _, rs := range route {
		if rs.Status == RouteCurrent {
			return rs.Step
		}
	}

	return ""
}

func statusOf(route []RouteStep, step string) string {
	for _, rs := range route {
		if rs.Step == step {
			return rs.Status
		}
	}

	return ""
}

func ended(step string) Step { return Step{Step: step, Result: ResDone, Started: 1, Ended: 2} }

func TestRouteOfShipAskAfterMake(t *testing.T) {
	t.Parallel()

	sh := &Shape{Plan: true, Make: true, Review: ReviewSonnet}
	steps := []Step{ended(StepDraft), ended(StepMake)}
	route := RouteOf(KindPart, sh, StateAsking, steps, []Ask{testAsk(0, ActShip, ActRework)})

	eq(t, "current", currentOf(route), StepShip)
	eq(t, "make", statusOf(route, StepMake), RouteDone)
	eq(t, "draft", statusOf(route, StepDraft), RouteDone)
	eq(t, "ci", statusOf(route, StepCI), RouteTodo)
}

func TestRouteOfShipAskAfterTest(t *testing.T) {
	t.Parallel()

	sh := &Shape{Plan: true, Test: true, Review: ReviewSonnet}
	steps := []Step{ended(StepMake), ended(StepCode), ended(StepTest)}
	route := RouteOf(KindPart, sh, StateAsking, steps, []Ask{testAsk(0, ActShip)})

	eq(t, "current", currentOf(route), StepShip)
	eq(t, "test", statusOf(route, StepTest), RouteDone)
	eq(t, "make", statusOf(route, StepMake), RouteSkipped)

	ahead := RouteOf(KindPart, sh, StateAsking, []Step{ended(StepTest), ended(StepCode), ended(StepDraft)},
		[]Ask{testAsk(0, ActShip)})
	eq(t, "test not yet run", statusOf(ahead, StepTest), RouteTodo)
}

func TestRouteOfPostAsk(t *testing.T) {
	t.Parallel()

	sh := &Shape{Plan: true, TeamReview: true, Rollout: true}
	steps := []Step{ended(StepShip), ended(StepCI), ended(StepTeamReview), ended(StepDraft)}
	route := RouteOf(KindPart, sh, StateAsking, steps, []Ask{testAsk(0, ActPost, ActDone)})

	eq(t, "current", currentOf(route), StepTeamReview)
	eq(t, "ship", statusOf(route, StepShip), RouteDone)
	eq(t, "ci", statusOf(route, StepCI), RouteDone)
	eq(t, "merged", statusOf(route, StepMerged), RouteTodo)
}

func TestRouteOfAnsweredAsk(t *testing.T) {
	t.Parallel()

	sh := &Shape{Plan: true, Make: true, Review: ReviewSonnet}
	steps := []Step{ended(StepMake)}

	cases := []struct {
		name  string
		state State
		asks  []Ask
	}{
		{"answered", StateAsking, []Ask{testAsk(5, ActShip)}},
		{"no ask", StateAsking, nil},
		{"working", StateWorking, []Ask{testAsk(0, ActShip)}},
		{"other action", StateAsking, []Ask{testAsk(0, ActDone, ActContinue)}},
	}

	for _, c := range cases {
		eq(t, c.name, currentOf(RouteOf(KindPart, sh, c.state, steps, c.asks)), StepMake)
	}

	skipped := &Shape{Plan: true, Review: ReviewSonnet}
	route := RouteOf(KindPart, skipped, StateAsking, []Step{ended(StepDraft)}, []Ask{testAsk(0, ActShip)})

	eq(t, "skipped make", statusOf(route, StepMake), RouteSkipped)
	eq(t, "ship after a skip", currentOf(route), StepShip)

	review := RouteOf(KindReview, &Shape{Level: LevelComment}, StateAsking, []Step{ended(StepReview)}, []Ask{testAsk(0, ActPost)})
	eq(t, "review ask", currentOf(review), StepReview)
}

func TestRouteAndColumnSkipAnAnswer(t *testing.T) {
	t.Parallel()

	review := Step{ID: 1, Step: StepReview, Result: ResFindings, Started: 1, Ended: 2}
	post := Step{ID: 2, Step: StepPost, Result: ResPosted, Started: 3, Ended: 4}
	running := Step{ID: 9, Step: StepAnswer, Started: 8}
	replied := Step{ID: 9, Step: StepAnswer, Result: ResDone, Started: 8, Ended: 9}
	sh := &Shape{Level: LevelComment}

	cases := []struct {
		name    string
		state   State
		waiting Waiting
		steps   []Step
		column  string
	}{
		{"an open pick", StateAsking, Waiting{}, []Step{review}, ColPick},
		{"waiting for the author", StateWaiting, Waiting{Reason: WaitAuthor}, []Step{review, post}, ColAuthor},
		{"after a post", StateWorking, Waiting{}, []Step{review, post}, ColCommented},
		{"reviewing", StateWorking, Waiting{}, []Step{review}, ColReviewing},
	}

	for _, c := range cases {
		for _, answer := range []Step{running, replied} {
			steps := append(slices.Clone(c.steps), answer)
			view := &ItemView{Steps: steps}
			view.Kind, view.State, view.Waiting = KindReview, c.state, c.waiting

			if got := reviewColumn(view); got != c.column {
				t.Fatalf("%s with an answer: column %s, want %s", c.name, got, c.column)
			}

			got, want := RouteOf(KindReview, sh, c.state, steps, nil), RouteOf(KindReview, sh, c.state, c.steps, nil)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s with an answer: route %v, want %v", c.name, got, want)
			}
		}
	}

	for _, state := range []State{StateNew, StateWorking, StateAsking, StateWaiting} {
		if !stepAllowed(StepAnswer, state) {
			t.Fatalf("an answer may not start in %s", state)
		}
	}

	for _, state := range []State{StateDone, StateWontfix, StateLanded} {
		if stepAllowed(StepAnswer, state) {
			t.Fatalf("an answer starts in %s", state)
		}
	}

	if got := resultsOf(StepAnswer); !slices.Equal(got, []string{ResDone, ResBlocked}) {
		t.Fatalf("an answer ends with %v", got)
	}
}

func wantChecksRetry(t *testing.T, s *Store, id int64, want string) {
	t.Helper()

	got, err := s.ChecksRetryText(t.Context(), id)
	noErr(t, err)

	if got != want {
		t.Errorf("checks retry text %q, want %q", got, want)
	}
}

func TestChecksRetryText(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	wantChecksRetry(t, s, id, "")

	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "Skip the early one.", 0))
	wantChecksRetry(t, s, id, "Skip the early one.")

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)
	wantChecksRetry(t, s, id, "")

	noErr(t, s.Retry(ctx, id, RoleForeman, StepCode, "Recode.", 0))
	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "", 0))
	wantChecksRetry(t, s, id, "")

	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "Skip the first.", 0))
	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "Skip the second.", 0))
	noErr(t, s.Retry(ctx, id, RoleForeman, StepCode, "Recode again.", 0))
	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "", 0))
	wantChecksRetry(t, s, id, "Skip the second.")

	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone})
	noErr(t, err)

	_, err = s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)
	wantChecksRetry(t, s, id, "")
}

func wantChecksSkip(t *testing.T, s *Store, id int64, want string) {
	t.Helper()

	got, err := s.ChecksSkipText(t.Context(), id)
	noErr(t, err)

	if got != want {
		t.Errorf("checks skip text %q, want %q", got, want)
	}
}

func TestChecksSkipText(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	wantChecksSkip(t, s, id, "")

	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "Skip the first.", 0))

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)
	wantChecksSkip(t, s, id, "Skip the first.")

	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone})
	noErr(t, err)
	wantChecksSkip(t, s, id, "Skip the first.")

	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "", 0))
	wantChecksSkip(t, s, id, "Skip the first.")

	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "Skip the second.", 0))
	wantChecksSkip(t, s, id, "Skip the second.")
}

func TestRetriedByOthers(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	want := func(want int64) {
		t.Helper()

		got, err := s.RetriedByOthers(ctx, id)
		noErr(t, err)

		if got != want {
			t.Errorf("retried by others %d, want %d", got, want)
		}
	}

	want(0)

	noErr(t, s.Retry(ctx, id, RolePatrol, StepCode, "", 0))
	want(0)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "", 0))

	_, _, others, err := s.Retried(ctx, id)
	noErr(t, err)
	want(others)

	noErr(t, s.Retry(ctx, id, RolePatrol, StepCode, "", 0))

	_, _, newest, err := s.Retried(ctx, id)
	noErr(t, err)

	if newest <= others {
		t.Fatalf("newest retry %d not after %d", newest, others)
	}

	want(others)
}

func TestGroomRetries(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepGroom, "before the step", 0))

	st, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)

	noErr(t, s.Retry(ctx, id, RoleSteward, StepGroom, "first", 0))
	noErr(t, s.Retry(ctx, id, RoleSteward, StepCode, "code retry", 0))
	noErr(t, s.Retry(ctx, id, AuthorUser, StepGroom, "", 0))

	got, err := s.Reruns(ctx, id, StepGroom, st.ID)
	noErr(t, err)

	if want := []Rerun{{Actor: RoleSteward, Text: "first"}, {Actor: AuthorUser}}; !slices.Equal(got, want) {
		t.Errorf("groom retries %+v, want %+v", got, want)
	}

	got, err = s.Reruns(ctx, id, StepCode, st.ID)
	noErr(t, err)

	if want := []Rerun{{Actor: RoleSteward, Text: "code retry"}}; !slices.Equal(got, want) {
		t.Errorf("code retries %+v, want %+v", got, want)
	}

	got, err = s.Reruns(ctx, id, StepGroom, st.ID+1)
	noErr(t, err)

	if len(got) != 0 {
		t.Errorf("groom retries past the newest step %+v", got)
	}
}

func TestChecksRetriedAfter(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)

	want := func(want int64) {
		t.Helper()

		got, err := s.ChecksRetriedAfter(ctx, id)
		noErr(t, err)

		if got != want {
			t.Errorf("checks retried after %d, want %d", got, want)
		}
	}

	want(0)

	code, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)

	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "", 0))
	want(0)

	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "Skip the early one.", 0))
	want(code.ID)

	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone})
	noErr(t, err)

	again, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{})
	noErr(t, err)

	noErr(t, s.Retry(ctx, id, RoleForeman, StepCode, "Recode.", 0))
	want(code.ID)

	_, err = s.EndStep(ctx, again.ID, &End{Result: ResDone})
	noErr(t, err)

	noErr(t, s.Retry(ctx, id, RoleForeman, StepChecks, "Skip the late one.", 0))
	want(again.ID)
}

func TestEditReplies(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api")})
	noErr(t, err)

	id := ids[0]

	if err = s.EditReplies(ctx, id, []Reply{{Thread: "d1", Body: "x"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("edits without a draft: %v", err)
	}

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	draft, err := s.StartStep(ctx, id, StepDraft, RoleEditor, Tier{})
	noErr(t, err)

	_, err = s.EndStep(ctx, draft.ID, &End{Result: ResDone, Output: Output{Subject: "Fix X",
		Replies: []Reply{{Thread: "d1", Body: "X."}, {Thread: "d2", Body: "Y."}, {Thread: "d3", Body: "Z."}}}})
	noErr(t, err)

	noErr(t, s.EditReplies(ctx, id, []Reply{{Thread: "d1", Body: "X, edited."}, {Thread: "d2", Body: "Y.", Open: true},
		{Thread: "d3", Skip: true}}))

	for _, bad := range [][]Reply{{{Thread: "d9", Body: "x"}}, {{Thread: "d1", Body: " "}}} {
		if err = s.EditReplies(ctx, id, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("edits %+v: %v, want refused", bad, err)
		}
	}

	steps, err := s.Steps(ctx, id, 0)
	noErr(t, err)

	got := steps[len(steps)-1].Output
	want := []Reply{{Thread: "d1", Body: "X, edited."}, {Thread: "d2", Body: "Y.", Open: true}, {Thread: "d3", Body: "Z.", Skip: true}}

	if got.Subject != "Fix X" || !slices.Equal(got.Replies, want) {
		t.Errorf("draft output %+v, want subject kept and replies %+v", got, want)
	}
}

// crowd gives the item one step, comment, file, document and open ask.
func crowd(t *testing.T, s *Store, id int64) {
	t.Helper()

	ctx := t.Context()

	if i, err := s.Get(ctx, id); err == nil && i.State == StateNew {
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
	}

	startedStep(t, s, id, StepCode, RoleCoder)

	_, err := s.AddComment(ctx, id, AuthorUser, "hello", 0)
	noErr(t, err)

	_, err = s.AddArtifact(ctx, &Artifact{Item: id, Kind: ArtLog, Path: "a.log"})
	noErr(t, err)
	noErr(t, s.PutDoc(ctx, id, RoleCoder, &Result{Subject: "s", Lines: []string{"l"}}))

	_, err = s.AskUser(ctx, &Ask{Item: id, Question: "q", Options: []Option{{Key: "A", Label: "ok", Action: ActLand}}})
	noErr(t, err)
}

func wantOwnStats(t *testing.T, c *ItemView) {
	t.Helper()

	if c.Stats == nil || c.Stats.Item != c.ID || c.Stats.Rounds != 1 || c.Stats.Asked != 1 {
		t.Fatalf("#%d stats %+v", c.ID, c.Stats)
	}
}

// wantOwnRows fails unless the card holds one step, comment, file and ask of its own and the events and stats of its own.
func wantOwnRows(t *testing.T, c *ItemView) {
	t.Helper()

	if len(c.Steps) != 1 || len(c.Comments) != 1 || len(c.Artifacts) != 1 || len(c.Asks) != 1 || c.Docs[DocResult] == nil {
		t.Fatalf("#%d holds %d steps, %d comments, %d files, %d asks, docs %v", c.ID, len(c.Steps), len(c.Comments),
			len(c.Artifacts), len(c.Asks), slices.Collect(maps.Keys(c.Docs)))
	}

	wantOwnStats(t, c)

	owners := make([]int64, 0, 4+len(c.Events))
	owners = append(owners, c.Steps[0].Item, c.Comments[0].Item, c.Artifacts[0].Item, c.Asks[0].Item)

	for k := range c.Events {
		owners = append(owners, c.Events[k].Item)
	}

	if slices.ContainsFunc(owners, func(o int64) bool { return o != c.ID }) || len(c.Events) == 0 {
		t.Fatalf("#%d holds rows of other items: %v", c.ID, owners)
	}
}

func TestBoardSkipsOtherKinds(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	clock := int64(0)
	old := settledIssue(t, s, &clock)
	clock = 5000

	issue := working(t, s)

	parts, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api")})
	noErr(t, err)

	review, _, err := s.UpsertReview(ctx, &MRReview{MR: "https://h/g/svc/-/merge_requests/2", Repo: "g/svc", Branch: "x",
		Title: "R", Author: "ann", Head: "a1", Pipeline: "success"})
	noErr(t, err)

	for _, id := range []int64{issue, parts[0], review} {
		crowd(t, s, id)
	}

	for _, c := range []struct {
		name string
		read func() ([]ItemView, error)
		want int
	}{
		{"Board", func() ([]ItemView, error) { return s.Board(ctx, 4000) }, 1},
		{"issues", func() ([]ItemView, error) { return s.Cards(ctx, KindIssue, 4000) }, 1},
		{"settled issues", func() ([]ItemView, error) { return s.Cards(ctx, KindIssue, 0) }, 2},
		{"parts", func() ([]ItemView, error) { return s.Cards(ctx, KindPart, 4000) }, 1},
		{"TaskParts", func() ([]ItemView, error) { return s.TaskParts(ctx, "K-1") }, 1},
		{"reviews", func() ([]ItemView, error) { return s.Cards(ctx, KindReview, 4000) }, 1},
	} {
		cards, rerr := c.read()
		noErr(t, rerr)

		if len(cards) != c.want {
			t.Fatalf("%s: %d cards, want %d (settled #%d)", c.name, len(cards), c.want, old)
		}

		wantOwnRows(t, &cards[len(cards)-1])
	}
}

// checkedIssue is a settled issue whose review and design steps found findings, and an open one with a report.
func checkedIssue(t *testing.T, s *Store) (settled, open int64) {
	t.Helper()

	ctx := t.Context()
	settled, open = working(t, s), working(t, s)
	findings := []contract.Finding{{Severity: contract.SeverityBlocker, Text: "a"}, {Severity: contract.SeverityNit, Text: "b"}}

	for _, c := range []struct {
		id   int64
		step string
		out  *Output
	}{
		{settled, StepReview, &Output{Report: "review report", Findings: findings}},
		{settled, StepDesign, &Output{Report: "design report", Findings: findings[:1]}},
		{settled, StepReview, &Output{Report: "clean"}},
		{open, StepReview, &Output{Report: "open report", Findings: findings}},
	} {
		st, err := s.StartStep(ctx, c.id, c.step, RoleReviewer, Tier{Model: "opus"})
		noErr(t, err)

		res := ResFindings
		if len(c.out.Findings) == 0 {
			res = ResClean
		}

		_, err = s.EndStep(ctx, st.ID, &End{Result: res, Output: *c.out})
		noErr(t, err)
	}

	talked(t, s, settled)
	talked(t, s, open)

	noErr(t, s.SetState(ctx, settled, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, settled, RolePatrol, StateDone, Waiting{}))

	return settled, open
}

// talked gives the item a comment, a file, a result, an expert call and an answered ask.
func talked(t *testing.T, s *Store, id int64) {
	t.Helper()

	ctx := t.Context()

	_, err := s.AddComment(ctx, id, AuthorUser, "note", 0)
	noErr(t, err)

	_, err = s.AddArtifact(ctx, &Artifact{Item: id, Kind: ArtLog, Path: "a.log"})
	noErr(t, err)
	noErr(t, s.PutDoc(ctx, id, RoleCoder, &Result{Subject: "s", Lines: []string{"l"}}))

	_, err = journal.Record(ctx, s.db, &journal.Event{Kind: EventExpert, Actor: RoleArchitect, Session: "ask:sage:1", Item: id,
		Payload: journal.JSON(map[string]any{"agent": RoleSage, "tokens": 1000, "minutes": 1})})
	noErr(t, err)

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "q", Options: []Option{{Key: "A", Label: "ok", Action: ActLand}}})
	noErr(t, err)

	_, err = s.Answer(ctx, ask, "A", "")
	noErr(t, err)
}

func cardOf(t *testing.T, cards []ItemView, id int64) *ItemView {
	t.Helper()

	for k := range cards {
		if cards[k].ID == id {
			return &cards[k]
		}
	}

	t.Fatalf("no card #%d", id)

	return nil
}

func TestBoardDropsSettledOutput(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	settled, open := checkedIssue(t, s)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	done, live := cardOf(t, cards, settled), cardOf(t, cards, open)

	eq(t, "settled steps", len(done.Steps), 0)
	eq(t, "settled lean", done.Lean, true)

	s.cardMu.Lock()
	kept := s.cardCache[settled].view.Steps
	s.cardMu.Unlock()

	eq(t, "cached steps", len(kept), 3)

	for k := range kept {
		if !reflect.DeepEqual(kept[k].Output, Output{}) {
			t.Errorf("settled step %d keeps its output: %+v", kept[k].ID, kept[k].Output)
		}
	}

	eq(t, "open lean", live.Lean, false)
	eq(t, "open report", live.Steps[0].Output.Report, "open report")
	eq(t, "open findings", len(live.Steps[0].Output.Findings), 2)
}

func TestBoardLeanSettled(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	settled, open := checkedIssue(t, s)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	done, live := cardOf(t, cards, settled), cardOf(t, cards, open)

	eq(t, "lean", done.Lean, true)
	eq(t, "talk", done.Talk, 7)
	eq(t, "docs", len(done.Docs), 1)
	eq(t, "result", done.Docs[DocResult] != nil, true)
	eq(t, "comments", len(done.Comments), 0)
	eq(t, "asks", len(done.Asks), 0)
	eq(t, "artifacts", len(done.Artifacts), 0)
	eq(t, "events", len(done.Events), 0)
	eq(t, "calls", len(done.Calls), 0)

	full, err := s.Issue(ctx, settled)
	noErr(t, err)

	if !reflect.DeepEqual(done.Stats, full.Stats) {
		t.Errorf("lean stats %+v, full %+v", done.Stats, full.Stats)
	}

	eq(t, "full lean", full.Lean, false)
	eq(t, "lean banter", done.Banter, full.Banter)
	eq(t, "open banter", live.Banter, 1+len(live.Comments)+askTalk(live.Asks)+shownSteps(live.Steps)+len(live.Calls))
	eq(t, "open lean", live.Lean, false)
	eq(t, "open talk", live.Talk, 0)
	eq(t, "open comments", len(live.Comments), 1)
	eq(t, "open asks", len(live.Asks), 1)
	eq(t, "open artifacts", len(live.Artifacts), 1)
	eq(t, "open calls", len(live.Calls), 1)
	eq(t, "open result", live.Docs[DocResult] != nil, true)
	eq(t, "open events", len(live.Events) > 0, true)
}

func TestBoardLeanCached(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	settled, _ := checkedIssue(t, s)

	for range 2 {
		cards, err := s.Board(ctx, 0)
		noErr(t, err)

		c := cardOf(t, cards, settled)
		eq(t, "lean", c.Lean, true)
		eq(t, "talk", c.Talk, 7)
		eq(t, "comments", len(c.Comments), 0)
	}

	_, err := s.AddComment(ctx, settled, AuthorUser, "later", 0)
	noErr(t, err)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	c := cardOf(t, cards, settled)
	eq(t, "lean after comment", c.Lean, true)
	eq(t, "talk after comment", c.Talk, 8)
	eq(t, "comments after comment", len(c.Comments), 0)
}

func TestLeanCardsTalkCountsAskQuestions(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	id := working(t, s)

	answered, err := s.AskUser(ctx, &Ask{Item: id, Question: "q", Options: []Option{{Key: "A", Label: "ok", Action: ActLand}}})
	noErr(t, err)

	_, err = s.Answer(ctx, answered, "A", "")
	noErr(t, err)

	_, err = s.AskUser(ctx, &Ask{Item: id, Question: "r", Options: []Option{{Key: "A", Label: "ok", Action: ActLand}}})
	noErr(t, err)
	noErr(t, s.CloseAsks(ctx, id))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateLanded, Waiting{}))
	noErr(t, s.SetState(ctx, id, RolePatrol, StateDone, Waiting{}))

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	c := cardOf(t, cards, id)
	eq(t, "lean", c.Lean, true)
	eq(t, "talk", c.Talk, 3)
}

func TestStoreIssueFull(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	settled, _ := checkedIssue(t, s)

	c, err := s.Issue(ctx, settled)
	noErr(t, err)

	eq(t, "lean", c.Lean, false)
	eq(t, "talk", c.Talk, 0)
	eq(t, "steps", len(c.Steps), 3)
	eq(t, "step output", c.Steps[0].Output.Report, "review report")
	eq(t, "result", c.Docs[DocResult] != nil, true)
	eq(t, "groom", c.Docs[DocGroom] != nil, true)
	eq(t, "asks", len(c.Asks), 1)
	eq(t, "comments", len(c.Comments), 1)
	eq(t, "artifacts", len(c.Artifacts), 1)
	eq(t, "calls", len(c.Calls), 1)
	eq(t, "events", len(c.Events) > 0, true)

	if _, err = s.Issue(ctx, 99999); !errors.Is(err, ErrNoItem) {
		t.Errorf("unknown id: %v, want ErrNoItem", err)
	}

	parts, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api")})
	noErr(t, err)

	review, _, err := s.UpsertReview(ctx, &MRReview{MR: "https://h/g/svc/-/merge_requests/2", Repo: "g/svc", Branch: "x",
		Title: "R", Author: "ann", Head: "a1", Pipeline: "success"})
	noErr(t, err)

	for _, id := range []int64{parts[0], review} {
		crowd(t, s, id)

		_, err = s.db.ExecContext(ctx, `UPDATE item_step SET output = '{"report":"kept"}' WHERE item = ?`, id)
		noErr(t, err)

		_, err = s.db.ExecContext(ctx, `UPDATE item SET state = 'done', closed = 1 WHERE id = ?`, id)
		noErr(t, err)

		item, ierr := s.Issue(ctx, id)
		noErr(t, ierr)

		eq(t, "item lean", item.Lean, false)
		eq(t, "item steps", len(item.Steps), 1)
		eq(t, "item output", item.Steps[0].Output.Report, "kept")
		eq(t, "item comments", len(item.Comments), 1)
		eq(t, "item asks", len(item.Asks), 1)
		eq(t, "item artifacts", len(item.Artifacts), 1)
		eq(t, "item result", item.Docs[DocResult] != nil, true)
		eq(t, "item events", len(item.Events) > 0, true)
	}
}

func TestBoardSettledFindingsCount(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	settled, _ := checkedIssue(t, s)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	want := statsOf(t, s, settled)
	got := cardOf(t, cards, settled).Stats

	eq(t, "review findings", got.Findings[StepReview], want.Findings[StepReview])
	eq(t, "design findings", got.Findings[StepDesign], want.Findings[StepDesign])
	eq(t, "review findings value", got.Findings[StepReview], 2)
	eq(t, "design findings value", got.Findings[StepDesign], 1)
}

func TestBoardSettledRouteUnchanged(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	settled, _ := checkedIssue(t, s)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	c := cardOf(t, cards, settled)

	all, err := s.AllSteps(ctx, settled)
	noErr(t, err)

	if want := RouteOf(c.Kind, &c.Shape, c.State, all, nil); !reflect.DeepEqual(c.Route, want) {
		t.Fatalf("route %+v, want %+v", c.Route, want)
	}
}

func TestCardsKeepOutput(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	parts, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api")})
	noErr(t, err)

	review, _, err := s.UpsertReview(ctx, &MRReview{MR: "https://h/g/svc/-/merge_requests/2", Repo: "g/svc", Branch: "x",
		Title: "R", Author: "ann", Head: "a1", Pipeline: "success"})
	noErr(t, err)

	open, _, err := s.UpsertReview(ctx, &MRReview{MR: "https://h/g/svc/-/merge_requests/3", Repo: "g/svc", Branch: "y",
		Title: "O", Author: "bob", Head: "b1", Pipeline: "success"})
	noErr(t, err)

	for _, id := range []int64{parts[0], review, open} {
		crowd(t, s, id)

		_, err = s.db.ExecContext(ctx, `UPDATE item_step SET output = '{"report":"kept"}' WHERE item = ?`, id)
		noErr(t, err)
	}

	for _, id := range []int64{parts[0], review} {
		_, err = s.db.ExecContext(ctx, `UPDATE item SET state = 'done', closed = 1 WHERE id = ?`, id)
		noErr(t, err)
	}

	tp, err := s.TaskParts(ctx, "K-1")
	noErr(t, err)

	if len(tp) != 1 || len(tp[0].Steps) != 1 || tp[0].Steps[0].Output.Report != "kept" || tp[0].Lean {
		t.Errorf("TaskParts: %+v", tp)
	}

	cards, err := s.Cards(ctx, KindReview, 0)
	noErr(t, err)

	done, live := cardOf(t, cards, review), cardOf(t, cards, open)

	eq(t, "settled lean", done.Lean, true)
	eq(t, "settled steps", len(done.Steps), 1)
	eq(t, "settled output", done.Steps[0].Output.Report, "")
	eq(t, "settled talk", done.Talk, 3)
	eq(t, "settled docs", len(done.Docs), 1)
	eq(t, "settled result", done.Docs[DocResult] != nil, true)
	eq(t, "settled comments", len(done.Comments), 0)
	eq(t, "settled asks", len(done.Asks), 0)
	eq(t, "settled artifacts", len(done.Artifacts), 0)
	eq(t, "settled events", len(done.Events), 0)
	eq(t, "settled calls", len(done.Calls), 0)
	eq(t, "settled stats", done.Stats != nil, true)

	eq(t, "open lean", live.Lean, false)
	eq(t, "open output", live.Steps[0].Output.Report, "kept")
	wantOwnRows(t, live)
}

func TestFillTalkBatchAsks(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	a, b, none := working(t, s), working(t, s), working(t, s)

	ask := func(id int64) int64 {
		n, err := s.AskUser(ctx, &Ask{Item: id, Question: fmt.Sprintf("q%d", id), Options: []Option{{Key: "A", Label: "ok", Action: ActLand}}})
		noErr(t, err)

		return n
	}

	first := ask(a)
	ask(b)

	_, err := s.Answer(ctx, first, "A", "")
	noErr(t, err)
	ask(a)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	if len(cards) != 3 {
		t.Fatalf("%d cards, want 3", len(cards))
	}

	for k := range cards {
		c := &cards[k]

		want, aerr := s.Asks(ctx, c.ID)
		noErr(t, aerr)

		if !reflect.DeepEqual(c.Asks, want) || len(c.Asks) != map[int64]int{a: 2, b: 1, none: 0}[c.ID] {
			t.Errorf("#%d asks %+v, want %+v", c.ID, c.Asks, want)
		}
	}
}

func TestBoardAskCarriesFindings(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	id := working(t, s)
	fs := shipFindings()

	_, err := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Findings: fs,
		Options: []Option{{Key: "Ship", Label: "ship", Action: ActShip}}})
	noErr(t, err)

	cards, err := s.Board(ctx, 0)
	noErr(t, err)

	if len(cards) != 1 || len(cards[0].Asks) != 1 || !slices.Equal(cards[0].Asks[0].Findings, fs) {
		t.Fatalf("board asks %+v, want the findings %+v", cards, fs)
	}

	want, err := s.Asks(ctx, id)
	noErr(t, err)

	if !reflect.DeepEqual(cards[0].Asks, want) {
		t.Errorf("board asks %+v, want %+v", cards[0].Asks, want)
	}
}

func TestPartChipsSettled(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api"), partSpec("ui")})
	noErr(t, err)

	for k, id := range ids {
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

		code := startedStep(t, s, id, StepCode, RoleCoder)
		_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone, Output: Output{Report: "kept"}})
		noErr(t, err)

		if k == 0 {
			ship := startedStep(t, s, id, StepShip, RoleCoder)
			_, err = s.EndStep(ctx, ship.ID, &End{Result: ResPushed, Output: Output{Report: "shipped", Foreign: true}})
			noErr(t, err)
		}
	}

	_, err = s.db.ExecContext(ctx, `UPDATE item SET state = 'done', closed = 1 WHERE id = ?`, ids[0])
	noErr(t, err)

	got, err := s.PartChips(ctx, "K-1")
	noErr(t, err)

	if len(got) != 2 {
		t.Fatalf("%d chips, want 2", len(got))
	}

	settled, live := &got[0], &got[1]

	eq(t, "settled steps", len(settled.Steps), 2)
	eq(t, "settled code output", settled.Steps[0].Output.Report, "")
	eq(t, "settled ship output", settled.Steps[1].Output.Report, "")
	eq(t, "settled foreign", settled.Steps[1].Output.Foreign, false)

	all, err := s.AllSteps(ctx, ids[0])
	noErr(t, err)

	if want := RouteOf(settled.Kind, &settled.Shape, settled.State, all, nil); !reflect.DeepEqual(settled.Route, want) {
		t.Errorf("settled route %+v, want %+v", settled.Route, want)
	}

	eq(t, "open steps", len(live.Steps), 1)
	eq(t, "open output", live.Steps[0].Output.Report, "")
}

// checkAfter wants the `ui` chip to wait for the `api` one and the `api` chip for none.
func checkAfter(t *testing.T, chips []ItemView) {
	t.Helper()

	api, ui := chips[0], chips[1]
	if len(api.After) != 0 || !slices.Equal(ui.After, []int64{api.ID}) {
		t.Errorf("after: api %v, ui %v, want none and [%d]", api.After, ui.After, api.ID)
	}
}

func TestPartChipsOf(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	for _, task := range []string{"K-1", "K-2"} {
		specs := []PartSpec{partSpec("api"), partSpec("ui", "api")}
		for k := range specs {
			specs[k].Branch = task + "-" + specs[k].Name
		}

		ids, err := s.FileParts(ctx, task, "planner", specs)
		noErr(t, err)
		noErr(t, s.SetState(ctx, ids[0], RolePatrol, StateWorking, Waiting{}))
		startedStep(t, s, ids[0], StepCode, RoleCoder)
	}

	got, err := s.PartChipsOf(ctx, []string{"K-1", "K-2", "K-3"})
	noErr(t, err)

	for _, task := range []string{"K-1", "K-2"} {
		want, perr := s.PartChips(ctx, task)
		noErr(t, perr)

		if len(want) != 2 || len(want[0].Steps) != 1 || !reflect.DeepEqual(got[task], want) {
			t.Errorf("%s chips %+v, want %+v", task, got[task], want)
		}

		checkAfter(t, got[task])
	}

	if _, ok := got["K-3"]; ok {
		t.Errorf("chips by task %v, want none for K-3", slices.Sorted(maps.Keys(got)))
	}

	none, err := s.PartChipsOf(ctx, nil)
	noErr(t, err)

	if len(none) != 0 {
		t.Errorf("no tasks: %v", none)
	}
}

func TestPartChipsRouteShipAsk(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	ids, err := s.FileParts(ctx, "K-1", "planner", []PartSpec{partSpec("api")})
	noErr(t, err)
	noErr(t, s.SetState(ctx, ids[0], RolePatrol, StateWorking, Waiting{}))

	code := startedStep(t, s, ids[0], StepCode, RoleCoder)
	_, err = s.EndStep(ctx, code.ID, &End{Result: ResDone})
	noErr(t, err)

	current := func() string {
		chips, cerr := s.PartChipsOf(ctx, []string{"K-1"})
		noErr(t, cerr)
		eq(t, "chips", len(chips["K-1"]), 1)

		return currentOf(chips["K-1"][0].Route)
	}

	eq(t, "working", current(), StepCode)

	ask, err := s.AskUser(ctx, &Ask{Item: ids[0], Question: "ship?", Options: []Option{{Key: "Ship", Label: "ship", Action: ActShip}}})
	noErr(t, err)
	eq(t, "asking", current(), StepShip)

	_, err = s.Answer(ctx, ask, "Ship", "")
	noErr(t, err)
	eq(t, "answered", current(), StepCode)
}

func TestSplitRefusedMergeFilesNothing(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	closed := file(t, s, "closed")
	noErr(t, s.SetState(ctx, closed, RolePatrol, StateWontfix, Waiting{}))

	before, err := s.List(ctx, Filter{})
	noErr(t, err)

	cBefore, err := s.Comments(ctx, closed)
	noErr(t, err)

	parts := []NewItem{
		{Category: CategoryBug, Origin: OriginSteward, Parent: closed, Title: "part a"},
		{Category: CategoryBug, Origin: OriginSteward, Parent: closed, Title: "part b"},
	}

	if _, err = s.Split(ctx, closed, RoleLead, CmtSplit, "two", parts); !errors.Is(err, ErrState) {
		t.Fatalf("split of a wontfix issue: %v, want ErrState", err)
	}

	after, err := s.List(ctx, Filter{})
	noErr(t, err)

	cAfter, err := s.Comments(ctx, closed)
	noErr(t, err)

	if len(after) != len(before) || len(cAfter) != len(cBefore) {
		t.Fatalf("items %d -> %d, comments %d -> %d, want both unchanged", len(before), len(after), len(cBefore), len(cAfter))
	}
}

func TestSplitBlocksMakeOpenIssuesWait(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	from, other, past := file(t, s, "from"), working(t, s), working(t, s)

	code := startedStep(t, s, past, StepCode, RoleCoder)
	_, err := s.EndStep(ctx, code.ID, &End{Result: ResDone})
	noErr(t, err)

	part := func(title string, deps, blocks []int64) NewItem {
		return NewItem{Category: CategoryBug, Origin: OriginSteward, Parent: from, Title: title, Deps: deps, Blocks: blocks}
	}

	_, err = s.Split(ctx, from, RoleLead, CmtSplit, "two", []NewItem{part("a", nil, []int64{past}), part("b", nil, nil)})
	if !errors.Is(err, ErrState) {
		t.Fatalf("block of an issue past code: %v, want ErrState", err)
	}

	_, err = s.Split(ctx, from, RoleLead, CmtSplit, "two", []NewItem{part("a", []int64{other}, []int64{other}), part("b", nil, nil)})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("block of its own dep: %v, want ErrInvalid", err)
	}

	got, err := s.Get(ctx, from)
	noErr(t, err)
	eq(t, "refused splits leave the issue", got.State, StateNew)

	ids, err := s.Split(ctx, from, RoleLead, CmtSplit, "two", []NewItem{part("a", nil, []int64{other}), part("b", nil, nil)})
	noErr(t, err)

	got, err = s.Get(ctx, other)
	noErr(t, err)

	if got.State != StateWaiting || got.Waiting != (Waiting{Reason: WaitDep, Ref: fmt.Sprintf("#%d", ids[0])}) {
		t.Fatalf("blocked issue %s waiting %+v, want waiting on #%d", got.State, got.Waiting, ids[0])
	}
}

func TestIssueWorkingMayMerge(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	id, into := working(t, s), file(t, s, "into")

	noErr(t, s.Merge(ctx, id, into, RoleLead))

	got, err := s.Get(ctx, id)
	noErr(t, err)

	if got.State != StateMerged || got.MergedInto != into {
		t.Fatalf("merged issue %s into %d, want merged into %d", got.State, got.MergedInto, into)
	}

	part, err := s.File(ctx, &NewItem{Kind: KindPart, Task: "K-1", Name: "api", Repo: "app", Branch: "K-1-api", Origin: OriginUser, Title: "p"})
	noErr(t, err)
	noErr(t, s.SetState(ctx, part, RolePatrol, StateWorking, Waiting{}))

	if err = s.Merge(ctx, part, into, RoleLead); !errors.Is(err, ErrState) {
		t.Fatalf("merge of a working part: %v, want ErrState", err)
	}
}

func shipFindings() []contract.Finding {
	return []contract.Finding{
		{Severity: contract.SeverityShould, Path: "a.go", Line: 4, Text: "read once"},
		{Severity: contract.SeverityNit, Path: "b.go", Line: 9, Text: "rename"},
	}
}

func TestAnswerPickedRecordsAccepted(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()
	id := working(t, s)
	fs := shipFindings()

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Findings: fs,
		Options: []Option{{Key: "Ship", Label: "ship", Action: ActShip}}})
	noErr(t, err)

	asks, err := s.Asks(ctx, id)
	noErr(t, err)

	if len(asks) != 1 || !slices.Equal(asks[0].Findings, fs) {
		t.Fatalf("asks %+v, want the findings round-tripped", asks)
	}

	_, err = s.AnswerPicked(ctx, ask, "Ship", "", nil, fs[:1])
	noErr(t, err)

	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	second, err := s.AskUser(ctx, &Ask{Item: id, Question: "ship again?",
		Options: []Option{{Key: "Ship", Label: "ship", Action: ActShip}}})
	noErr(t, err)
	_, err = s.AnswerPicked(ctx, second, "Ship", "", nil, fs[1:])
	noErr(t, err)

	got, err := s.AcceptedFindings(ctx, id)
	noErr(t, err)

	if !slices.Equal(got, fs) {
		t.Errorf("accepted %+v, want both findings, oldest first", got)
	}
}

func TestBriefRequiredFindings(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()
	id := working(t, s)
	fs := shipFindings()

	code := func() {
		st, err := s.StartStep(ctx, id, StepCode, RoleCoder, Tier{Model: "opus"})
		noErr(t, err)
		_, err = s.EndStep(ctx, st.ID, &End{Result: ResDone, Output: Output{Subject: "Fix it"}})
		noErr(t, err)
	}
	rework := func(text string, fixed []contract.Finding) {
		ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Findings: fs,
			Options: []Option{{Key: "Rework", Label: "rework", Action: ActReply}}})
		noErr(t, err)
		_, err = s.AnswerPicked(ctx, ask, "Rework", text, fixed, nil)
		noErr(t, err)
		noErr(t, s.ResumeSlot(ctx, id))
	}
	check := func(required, marked bool) {
		t.Helper()

		brief, err := s.Brief(ctx, id, RoleCoder)
		noErr(t, err)

		if strings.Contains(brief, "b.go:9") != required || strings.Contains(brief, "(this round's answer)") != marked {
			t.Errorf("coder brief, want required %t marked %t:\n%s", required, marked, brief)
		}
	}

	code()

	st, err := s.StartStep(ctx, id, StepReview, RoleReviewer, Tier{})
	noErr(t, err)

	same := fs[1]
	same.Severity = contract.SeverityBlocker
	_, err = s.EndStep(ctx, st.ID, &End{Result: ResFindings, Output: Output{Findings: []contract.Finding{same}}})
	noErr(t, err)

	rework("again", fs[1:])
	check(true, true)

	brief, err := s.Brief(ctx, id, RoleCoder)
	noErr(t, err)

	if strings.Contains(brief, "blockers to fix") {
		t.Errorf("coder brief repeats a picked finding among the blockers:\n%s", brief)
	}

	code()
	check(false, false)
	rework("text only", nil)
	check(false, true)
}

func TestBriefAcceptedListsShipAccepts(t *testing.T) {
	t.Parallel()
	s, ctx := newStore(t), t.Context()
	id := working(t, s)
	fs := shipFindings()

	ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "ship?", Findings: fs,
		Options: []Option{{Key: "Ship", Label: "ship", Action: ActShip}}})
	noErr(t, err)
	_, err = s.AnswerPicked(ctx, ask, "Ship", "", nil, fs[:1])
	noErr(t, err)

	brief, err := s.Brief(ctx, id, RoleReviewer)
	noErr(t, err)

	if !strings.Contains(brief, "accepted by the user; not blockers") || !strings.Contains(brief, "a.go:4 — read once") ||
		strings.Contains(brief, "rename") {
		t.Errorf("reviewer brief:\n%s", brief)
	}
}

// A triage again makes a groomed or dep-waiting issue new; one that was in work is refused.
func TestRetryTriageOfGroomed(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	groomedIssue := func() int64 {
		id := file(t, s, "groomed")
		noErr(t, s.PutGroom(ctx, id, RoleLead, groom(SizeS, "a.go")))

		return id
	}

	groomedID, waitingID, workedID := groomedIssue(), groomedIssue(), groomedIssue()
	noErr(t, s.SetState(ctx, waitingID, RolePatrol, StateWaiting, Waiting{Reason: WaitDep, Ref: "#1"}))
	noErr(t, s.SetState(ctx, workedID, RolePatrol, StateWorking, Waiting{}))
	noErr(t, s.SetState(ctx, workedID, RolePatrol, StateGroomed, Waiting{}))

	for _, id := range []int64{groomedID, waitingID} {
		noErr(t, s.Retry(ctx, id, AuthorUser, StepTriage, "", 0))

		if i, err := s.Get(ctx, id); err != nil || i.State != StateNew || i.Waiting.Reason != "" {
			t.Errorf("#%d after a triage again: %+v %v, want new", id, i.State, err)
		}
	}

	if err := s.Retry(ctx, workedID, AuthorUser, StepTriage, "", 0); !errors.Is(err, ErrState) {
		t.Errorf("triage again of an issue that was in work: %v, want refused", err)
	}
}

func TestMergeWaitingIssue(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()

	open, id, into := file(t, s, "open"), file(t, s, "waiting"), file(t, s, "into")
	if waiting, err := s.WaitBack(ctx, id, RoleLead, []int64{open}); err != nil || !waiting {
		t.Fatalf("wait: %v %v", waiting, err)
	}

	noErr(t, s.Merge(ctx, id, into, RolePatrol))

	i, err := s.Get(ctx, id)
	noErr(t, err)

	if i.State != StateMerged || i.Waiting != (Waiting{}) {
		t.Fatalf("merged issue %+v", i)
	}
}

func TestStepReadsSkipHeldWriter(t *testing.T) {
	t.Parallel()

	p := &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")}
	db, err := storetest.Open(t, p)
	noErr(t, err)
	ro, err := storetest.OpenRead(t, p)
	noErr(t, err)

	s := New(db)
	s.OnReadDB(ro)

	id := working(t, s)
	_, err = s.StartStep(t.Context(), id, StepCode, RoleCoder, Tier{Model: "opus"})
	noErr(t, err)

	writer, err := db.Conn(t.Context())
	noErr(t, err)

	defer func() { _ = writer.Close() }()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if got, serr := s.Steps(ctx, id, 0); serr != nil || len(got) == 0 {
		t.Errorf("Steps %v, %v", got, serr)
	}

	if got, serr := s.AllSteps(ctx, id); serr != nil || len(got) == 0 {
		t.Errorf("AllSteps %v, %v", got, serr)
	}

	if got, serr := s.OpenSteps(ctx); serr != nil || len(got) == 0 {
		t.Errorf("OpenSteps %v, %v", got, serr)
	}

	if _, serr := s.PastChecks(ctx, id, 0); serr != nil {
		t.Errorf("PastChecks: %v", serr)
	}
}

func TestFindAndDeferredReadTriageReports(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	clock := int64(1000)
	s.now = func() time.Time { return time.Unix(clock, 0) }

	closed := func(step, result, report string, state State, at int64) int64 {
		id := file(t, s, "x")
		st, err := s.StartStep(ctx, id, step, RoleSteward, Tier{Model: "opus"})
		noErr(t, err)
		_, err = s.EndStep(ctx, st.ID, &End{Result: result, Output: Output{Report: report}})
		noErr(t, err)

		clock = at

		noErr(t, s.SetState(ctx, id, RolePatrol, state, Waiting{}))

		return id
	}

	closed(StepTriage, ResWontfix, "deferred: flaky. Old gizmo.", StateWontfix, 1500)
	late := closed(StepTriage, ResWontfix, "deferred: flaky. New gizmo.", StateWontfix, 2500)
	closed(StepTriage, ResWontfix, "already done", StateWontfix, 2600)
	closed(StepGroom, ResWontfix, "deferred: flaky. Gadget.", StateWontfix, 2700)

	found, err := s.Find(ctx, []string{"GIZMO"})
	noErr(t, err)
	eq(t, "found by a triage report", len(found), 2)

	found, err = s.Find(ctx, []string{"gadget"})
	noErr(t, err)
	eq(t, "found by a groom step report", len(found), 0)

	got, err := s.Deferred(ctx, 2000)
	noErr(t, err)

	want := []Deferral{{ID: late, Title: "x", Report: "deferred: flaky. New gizmo."}}
	if !slices.Equal(got, want) {
		t.Errorf("deferred %+v, want %+v", got, want)
	}
}

func TestMergeIntoAddsApprovalsOnlyWithTheMerge(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	from, into := file(t, s, "from"), file(t, s, "into")
	add := Approval{Bind: "after:groom", By: "user"}

	if err := s.MergeInto(ctx, from, from, RoleLead, "x", add); err == nil {
		t.Fatal("a merge into itself went through")
	}

	if got, err := s.Get(ctx, into); err != nil || len(got.Approvals) != 0 {
		t.Fatalf("approvals after a failed merge: %v, %v", got.Approvals, err)
	}

	noErr(t, s.MergeInto(ctx, from, into, RoleLead, "x", add))

	if got, err := s.Get(ctx, into); err != nil || len(got.Approvals) != 1 || got.Approvals[0].Bind != add.Bind {
		t.Errorf("approvals after the merge: %v, %v", got.Approvals, err)
	}
}

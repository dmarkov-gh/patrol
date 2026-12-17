package issueflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/queue"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// heldRunner is a runner that takes no groomed issue, its lead grooming every card.
func heldRunner(t *testing.T) (*Runner, *fakeSessions) {
	t.Helper()

	r, f, _ := newRunner(t)
	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }
	f.answers[tracker.RoleLead] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	return r, f
}

// openDep is a groomed issue, which stays open while the runner takes nothing.
func openDep(t *testing.T, r *Runner) int64 {
	t.Helper()

	id := fileBug(t, r, "dep")
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	return id
}

func wantGroomDeps(t *testing.T, r *Runner, id int64, deps ...int64) {
	t.Helper()

	var g tracker.Groom
	noErr(t, r.t.LatestInto(t.Context(), id, tracker.DocGroom, &g))

	slices.Sort(deps)

	if !slices.Equal(g.Deps, deps) {
		t.Errorf("#%d groom deps %v, want %v", id, g.Deps, deps)
	}
}

func TestTriageCardAfterHoldsGroom(t *testing.T) {
	t.Parallel()

	r, f := heldRunner(t)
	ctx := t.Context()
	dep, other := openDep(t, r), openDep(t, r)
	id := fileBug(t, r, "waiter")

	f.answers[tracker.RoleSteward] = ans(tracker.ResAccept,
		&tracker.Output{Report: "take it", Deps: []int64{other}, CardAfter: []int64{dep}})

	ticks(t, r, 4)

	wantIssue(t, r, id, tracker.StateWaiting, "triage:accept")

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if i.Waiting != (tracker.Waiting{Reason: tracker.WaitDep, Ref: fmt.Sprintf("#%d", dep)}) {
		t.Errorf("waiting %+v, want on #%d alone", i.Waiting, dep)
	}

	if slices.Contains(f.ran, tracker.RoleLead) {
		t.Fatalf("ran %v, want no lead", f.ran)
	}

	noErr(t, r.t.SetState(ctx, dep, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, dep, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))
	ticks(t, r, 4)

	if got := stepSeq(t, r, id); got != "triage:accept groom:groomed" {
		t.Fatalf("after the land #%d ran %q", id, got)
	}

	wantGroomDeps(t, r, id, dep, other)
}

func TestTriageCardAfterVerifiedWaitsForDone(t *testing.T) {
	t.Parallel()

	r, f := heldRunner(t)
	ctx := t.Context()
	dep := openDep(t, r)
	id := fileBug(t, r, "waiter")

	f.answers[tracker.RoleSteward] = ans(tracker.ResAccept,
		&tracker.Output{Report: "take it", CardAfter: []int64{dep}, Verified: []int64{dep}})

	ticks(t, r, 3)

	noErr(t, r.t.SetState(ctx, dep, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, dep, tracker.RolePatrol, tracker.StateLanded, tracker.Waiting{}))

	_, err := r.t.ReleaseDeps(ctx)
	noErr(t, err)

	wantIssue(t, r, id, tracker.StateWaiting, "triage:accept")

	noErr(t, r.t.SetState(ctx, dep, tracker.RolePatrol, tracker.StateDone, tracker.Waiting{}))
	ticks(t, r, 3)

	if got := stepSeq(t, r, id); got != "triage:accept groom:groomed" {
		t.Fatalf("after done #%d ran %q", id, got)
	}
}

func TestTriageWithoutOpenCardAfterGrooms(t *testing.T) {
	t.Parallel()

	r, f := heldRunner(t)
	dep, done := openDep(t, r), openDep(t, r)
	settleIssue(t, r, done)

	plain, late := fileBug(t, r, "plain"), fileBug(t, r, "late")
	f.answers[tracker.RoleSteward] = func(name string) (answer, func()) {
		if strings.HasPrefix(name, fmt.Sprintf("item:%d:", plain)) {
			return ans(tracker.ResAccept, &tracker.Output{Report: "take it", Deps: []int64{dep}})(name)
		}

		return ans(tracker.ResAccept, &tracker.Output{Report: "take it", CardAfter: []int64{done}})(name)
	}

	ticks(t, r, 6)

	for _, id := range []int64{plain, late} {
		if got := stepSeq(t, r, id); got != "triage:accept groom:groomed" {
			t.Errorf("#%d ran %q", id, got)
		}
	}
}

func TestRetriageOfGroomedIsNotHeld(t *testing.T) {
	t.Parallel()

	r, _ := heldRunner(t)
	dep := openDep(t, r)
	id := queuedIssue(t, r, "old")

	end := &tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Report: "ok", CardAfter: []int64{dep}}}
	noErr(t, r.applyTriage(t.Context(), &tracker.Step{Item: id, Step: tracker.StepTriage}, end))

	if got := stateOf(t, r, id); got != tracker.StateGroomed {
		t.Errorf("#%d %s, want still groomed", id, got)
	}
}

func TestRetriageOverStaleCardIsHeld(t *testing.T) {
	t.Parallel()

	r, f := heldRunner(t)
	ctx := t.Context()
	dep := openDep(t, r)
	id := queuedIssue(t, r, "stale")
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateNew, tracker.Waiting{}))

	f.answers[tracker.RoleSteward] = ans(tracker.ResAccept,
		&tracker.Output{Report: "take it", CardAfter: []int64{dep}})

	ticks(t, r, 4)

	wantIssue(t, r, id, tracker.StateWaiting, "triage:accept")

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if i.Waiting != (tracker.Waiting{Reason: tracker.WaitDep, Ref: fmt.Sprintf("#%d", dep)}) {
		t.Errorf("waiting %+v, want on #%d", i.Waiting, dep)
	}

	settleIssue(t, r, dep)
	ticks(t, r, 4)

	wantIssue(t, r, id, tracker.StateGroomed, "triage:accept groom:groomed")
}

func TestTriageCycleDep(t *testing.T) {
	t.Parallel()

	r, _ := heldRunner(t)
	ctx := t.Context()
	id := fileBug(t, r, "head")
	mid := fileWaiter(t, r, id)
	tail := fileWaiter(t, r, mid)

	end := &tracker.End{Result: tracker.ResAccept,
		Output: tracker.Output{Report: "ok", Title: "новое имя", CardAfter: []int64{tail}}}
	err := r.applyTriage(ctx, &tracker.Step{Item: id, Step: tracker.StepTriage}, end)

	if !errors.Is(err, errNoResult) || !errors.Is(err, tracker.ErrDepCycle) {
		t.Fatalf("a cyclic card_after: %v, want refused", err)
	}

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if i.State != tracker.StateNew || i.Title == "новое имя" {
		t.Fatalf("the refused triage left %s %q", i.State, i.Title)
	}

	other := openDep(t, r)
	g := &tracker.Groom{}
	noErr(t, r.triageLinks(ctx, id, g))

	if len(g.Deps) != 0 {
		t.Fatalf("deps %v before any is inherited", g.Deps)
	}

	step, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	noErr(t, err)
	_, err = r.t.EndStep(ctx, step.ID, &tracker.End{Result: tracker.ResAccept,
		Output: tracker.Output{Report: "ok", Deps: []int64{tail, other}}})
	noErr(t, err)
	noErr(t, r.triageLinks(ctx, id, g))

	if !slices.Equal(g.Deps, []int64{other}) {
		t.Errorf("deps %v, want #%d alone", g.Deps, other)
	}

	talk, err := r.t.Comments(ctx, id)
	noErr(t, err)

	cycle := fmt.Sprintf("#%d → #%d → #%d → #%d", id, tail, mid, id)
	if !slices.ContainsFunc(talk, func(c tracker.Comment) bool { return strings.Contains(c.Body, cycle) }) {
		t.Errorf("comments %+v, want one naming %s", talk, cycle)
	}
}

func TestTriageCardAfterInBatchAndSplit(t *testing.T) {
	t.Parallel()

	r, f := heldRunner(t)
	dep := openDep(t, r)
	no := false
	r.Queue.Steps[tracker.StepTriage] = queue.Step{Slot: &no, Parallel: 1, Batch: 3}

	big, held, free := fileBug(t, r, "big"), fileBug(t, r, "held"), fileBug(t, r, "free")
	f.answers[tracker.RoleSteward] = ans(tracker.ResSplit, &tracker.Output{Report: "two changes",
		Parts: []tracker.Split{{Title: "part a", Body: "a", CardAfter: []int64{dep}}, {Title: "part b", Body: "b"}},
		Others: []tracker.Triaged{
			{Issue: held, Result: tracker.ResAccept, Report: "after dep", CardAfter: []int64{dep}},
			{Issue: free, Result: tracker.ResAccept, Report: "now", Deps: []int64{dep}},
		}})

	ticks(t, r, 8)

	wantIssue(t, r, held, tracker.StateWaiting, "triage:accept")

	if got := stepSeq(t, r, free); got != "triage:accept groom:groomed" {
		t.Errorf("free ran %q", got)
	}

	parts := childrenOf(t, r, big)
	if len(parts) != 2 {
		t.Fatalf("parts %v, want two", parts)
	}

	slices.SortFunc(parts, func(a, b tracker.Item) int { return strings.Compare(a.Title, b.Title) })

	wantIssue(t, r, parts[0].ID, tracker.StateWaiting, "triage:accept")

	filed, err := r.t.Filed(t.Context(), parts[0].ID)
	noErr(t, err)

	if !slices.Equal(filed.Deps, []int64{dep}) {
		t.Errorf("part a filed deps %v, want [%d]", filed.Deps, dep)
	}

	if got := stepSeq(t, r, parts[1].ID); got != "triage:accept groom:groomed" {
		t.Errorf("part b ran %q", got)
	}
}

func TestGroomSplitIgnoresCardAfter(t *testing.T) {
	t.Parallel()

	r, _ := heldRunner(t)
	dep := openDep(t, r)
	id := fileBug(t, r, "two")

	out := &tracker.Output{Report: "two", Parts: []tracker.Split{
		{Title: "part a", Body: "a", CardAfter: []int64{dep}}, {Title: "part b", Body: "b"}}}
	noErr(t, r.split(t.Context(), &tracker.Step{Item: id, Step: tracker.StepGroom}, out))

	for _, p := range childrenOf(t, r, id) {
		filed, err := r.t.Filed(t.Context(), p.ID)
		noErr(t, err)

		if len(filed.Deps) != 0 || p.State != tracker.StateNew {
			t.Errorf("part %q %s with deps %v, want new with none", p.Title, p.State, filed.Deps)
		}
	}
}

// groomSplit is a groom split answer whose first part's card holds asks and step_asks, its second part having none.
func groomSplit(bind string) *answer {
	g := groomed("docs/a.md").Groom
	g.Asks = []string{"fix b.md too?"}
	g.StepAsks = []tracker.StepAsk{{Text: "look", Bind: bind}}

	return &answer{Result: tracker.ResSplit, Report: "two", Parts: []tracker.Split{
		{Title: "part a", Body: "a", Groom: g}, {Title: "part b", Body: "b"}}}
}

func TestGroomSplitAsksOfParts(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	filed := map[int64][]string{}
	stub(r).fileStepAsk = func(_ context.Context, item, _ int64, a *tracker.StepAsk) (int64, error) {
		filed[item] = append(filed[item], a.Bind+" "+a.Text)

		return int64(len(filed)), nil
	}
	stub(r).checkStepAsk = func(context.Context, int64, string, *tracker.StepAsk) error { return nil }

	settleGroom(t, r, f, &st, groomSplit("before:code"))

	p := partsByTitle(t, r, st.Item)
	if len(p) != 2 {
		t.Fatalf("parts %v, want two", p)
	}

	a, b := p[0].ID, p[1].ID
	if want := map[int64][]string{a: {"before:code look"}}; !maps.EqualFunc(filed, want, slices.Equal) {
		t.Errorf("step asks filed %v, want %v", filed, want)
	}

	if got := stepSeq(t, r, b); got != "" {
		t.Errorf("part without a card ran %q", got)
	}

	f.rows = nil
	f.answers[tracker.RoleCoder] = ans(tracker.ResQuestion, &tracker.Output{Report: "?"})

	ticks(t, r, 4)

	asks, err := r.t.Asks(t.Context(), a)
	noErr(t, err)

	if len(asks) != 1 || !strings.Contains(asks[0].Question, "fix b.md") {
		t.Errorf("asks of part a %+v, want its card's", asks)
	}

	steps, err := r.t.AllSteps(t.Context(), a)
	noErr(t, err)

	if len(steps) != 1 || steps[0].Step != tracker.StepGroom {
		t.Errorf("part a ran %+v, want no work step before the answer", steps)
	}
}

func TestGroomSplitRefusesPartStepAsk(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	stub(r).checkStepAsk = func(context.Context, int64, string, *tracker.StepAsk) error { return errKongKey }

	settleGroom(t, r, f, &st, groomSplit(tracker.BindAfterLand))

	got := onlyStep(t, r, st.Item)
	if got.Result != tracker.ResLost || !strings.Contains(got.Output.Report, errKongKey.Error()) {
		t.Errorf("step %q %q, want lost with the refusal", got.Result, got.Output.Report)
	}

	if p := childrenOf(t, r, st.Item); len(p) != 0 {
		t.Errorf("filed %v, want no part", p)
	}
}

func TestGroomSplitKeepsPartTexts(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	tells := told(r)

	store := &stepAskStore{}
	stub(r).fileStepAsk = store.file
	stub(r).checkStepAsk = func(context.Context, int64, string, *tracker.StepAsk) error {
		return fmt.Errorf("areas: %w: cmux get", contract.ErrCommandText)
	}

	a := groomSplit(tracker.BindAfterLand)
	a.Parts[0].Groom.Asks = []string{"Запусти scripts/patrol cmux get tree и пришли вывод."}
	settleGroom(t, r, f, &st, a)

	if p := childrenOf(t, r, st.Item); len(p) != 2 {
		t.Fatalf("parts %v, want two", p)
	}

	if len(store.open) != 1 || !store.open[0].AsIs {
		t.Errorf("step asks filed %+v, want the part's one as is", store.open)
	}

	if toldCount(tells, `"part a"`) != 1 {
		t.Errorf("tells %q, want the refusal naming the part", *tells)
	}
}

// partsByTitle are the issues split from id, in title order.
func partsByTitle(t *testing.T, r *Runner, id int64) []tracker.Item {
	t.Helper()

	out := childrenOf(t, r, id)
	slices.SortFunc(out, func(a, b tracker.Item) int { return strings.Compare(a.Title, b.Title) })

	return out
}

func wantFiledDeps(t *testing.T, r *Runner, id int64, deps ...int64) {
	t.Helper()

	filed, err := r.t.Filed(t.Context(), id)
	noErr(t, err)

	if !slices.Equal(filed.Deps, deps) {
		t.Errorf("#%d filed deps %v, want %v", id, filed.Deps, deps)
	}
}

func fileWaiter(t *testing.T, r *Runner, deps ...int64) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser,
		Title: "split me", Deps: deps})
	noErr(t, err)

	return id
}

func TestSplitPartsWaitOnEarlierParts(t *testing.T) {
	t.Parallel()

	t.Run("groom", func(t *testing.T) {
		t.Parallel()

		r, _ := heldRunner(t)
		dep, stranger := openDep(t, r), openDep(t, r)
		id := fileWaiter(t, r, dep)

		out := &tracker.Output{Report: "three", Parts: []tracker.Split{
			{Title: "part a", Body: "a", Groom: groomed("docs/a.md").Groom},
			{Title: "part b", Body: "b", After: []int{1}, Groom: groomed("docs/b.md").Groom},
			{Title: "part c", Body: "c", Groom: groomed("docs/c.md").Groom},
			{Title: "part d", Body: "d", After: []int{1, 1}, Deps: []int64{dep, stranger}},
		}}
		noErr(t, r.split(t.Context(), &tracker.Step{Item: id, Step: tracker.StepGroom}, out))

		p := partsByTitle(t, r, id)
		if len(p) != 4 {
			t.Fatalf("parts %v, want four", p)
		}

		a := p[0].ID
		wantFiledDeps(t, r, a)
		wantFiledDeps(t, r, p[1].ID, a)
		wantFiledDeps(t, r, p[2].ID)
		wantFiledDeps(t, r, p[3].ID, dep, a)
		wantGroomDeps(t, r, p[1].ID, a)
		wantGroomDeps(t, r, p[2].ID)

		for k, want := range []tracker.State{tracker.StateGroomed, tracker.StateWaiting, tracker.StateGroomed, tracker.StateNew} {
			if p[k].State != want {
				t.Errorf("%s %s, want %s", p[k].Title, p[k].State, want)
			}
		}

		if want := (tracker.Waiting{Reason: tracker.WaitDep, Ref: fmt.Sprintf("#%d", a)}); p[1].Waiting != want {
			t.Errorf("part b waits %+v, want %+v", p[1].Waiting, want)
		}
	})

	t.Run("triage", func(t *testing.T) {
		t.Parallel()

		r, f := heldRunner(t)
		id := fileBug(t, r, "big")
		f.answers[tracker.RoleSteward] = ans(tracker.ResSplit, &tracker.Output{Report: "three", Parts: []tracker.Split{
			{Title: "part a", Body: "a"}, {Title: "part b", Body: "b", After: []int{1}}, {Title: "part c", Body: "c"}}})

		ticks(t, r, 8)

		p := partsByTitle(t, r, id)
		if len(p) != 3 {
			t.Fatalf("parts %v, want three", p)
		}

		a := p[0].ID
		wantFiledDeps(t, r, a)
		wantFiledDeps(t, r, p[1].ID, a)
		wantFiledDeps(t, r, p[2].ID)
		wantIssue(t, r, a, tracker.StateGroomed, "triage:accept groom:groomed")
		wantIssue(t, r, p[1].ID, tracker.StateWaiting, "triage:accept groom:groomed")
		wantIssue(t, r, p[2].ID, tracker.StateGroomed, "triage:accept groom:groomed")
		wantGroomDeps(t, r, p[1].ID, a)
		wantGroomDeps(t, r, p[2].ID)
	})
}

func TestSplitRefusesBadAfter(t *testing.T) {
	t.Parallel()

	r, _ := heldRunner(t)

	for name, after := range map[string]int{"zero": 0, "itself": 2, "later": 3, "past the list": 9} {
		id := fileBug(t, r, name)
		out := &tracker.Output{Report: "three", Parts: []tracker.Split{
			{Title: "part a", Body: "a"}, {Title: "part b", Body: "b", After: []int{after}}, {Title: "part c", Body: "c"}}}

		err := r.split(t.Context(), &tracker.Step{Item: id, Step: tracker.StepGroom}, out)
		if !errors.Is(err, tracker.ErrInvalid) {
			t.Errorf("%s: split %v, want invalid", name, err)
		}

		if p := childrenOf(t, r, id); len(p) != 0 {
			t.Errorf("%s: filed %v, want none", name, p)
		}

		if got := stateOf(t, r, id); got != tracker.StateNew {
			t.Errorf("%s: split issue %s, want new", name, got)
		}
	}
}

func TestTriageCardAfterSchema(t *testing.T) {
	t.Parallel()

	type node struct {
		Enum       []string        `json:"enum"`
		Items      *node           `json:"items"`
		Properties map[string]node `json:"properties"`
	}

	raw, err := json.Marshal(engine.TriagedSchema(nil, testTargets))
	noErr(t, err)

	var s node
	noErr(t, json.Unmarshal(raw, &s))

	if s.Items == nil {
		t.Fatal("no decisions")
	}

	for where, props := range map[string]map[string]node{"decisions": s.Items.Properties} {
		parts := props["parts"].Items
		if _, ok := props["card_after"]; !ok || parts == nil {
			t.Fatalf("%s: no card_after or parts", where)
		}

		if _, ok := parts.Properties["card_after"]; !ok {
			t.Errorf("%s parts: no card_after", where)
		}

		if _, ok := parts.Properties["after"]; !ok {
			t.Errorf("%s parts: no after", where)
		}

		if !slices.Contains(props["result"].Enum, tracker.ResSplit) {
			t.Errorf("%s results %v: no split", where, props["result"].Enum)
		}
	}

	g := engine.Schema(tracker.KindIssue, tracker.StepGroom, testTargets)
	if strings.Contains(g, "card_after") {
		t.Errorf("groom schema offers card_after: %s", g)
	}

	var groom node
	noErr(t, json.Unmarshal([]byte(g), &groom))

	if p := groom.Properties["parts"].Items; p == nil || p.Properties["after"].Items == nil {
		t.Errorf("groom parts offer no after: %s", g)
	}
}

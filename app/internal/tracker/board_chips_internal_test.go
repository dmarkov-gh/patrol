package tracker

import (
	"reflect"
	"testing"

	"patrol/internal/contract"
)

// chipParts files the api and ui parts of a task, ui after api, and returns their ids.
func chipParts(t *testing.T, s *Store, task string) []int64 {
	t.Helper()

	specs := []PartSpec{partSpec("api"), partSpec("ui", "api")}
	for k := range specs {
		specs[k].Branch = task + "-" + specs[k].Name
	}

	ids, err := s.FileParts(t.Context(), task, "planner", specs)
	noErr(t, err)

	return ids
}

func TestAskedSteps(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()

	for _, c := range []struct {
		task, action, want string
		answered, resumed  bool
	}{
		{task: "K-1", action: ActShip, want: StepShip},
		{task: "K-2", action: ActPost, want: StepTeamReview},
		{task: "K-3", action: ActReply},
		{task: "K-4", action: ActShip, answered: true},
		{task: "K-5", action: ActShip, resumed: true},
	} {
		id := chipParts(t, s, c.task)[0]
		noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

		ask, err := s.AskUser(ctx, &Ask{Item: id, Question: "go?",
			Options: []Option{{Key: "A", Label: "go", Action: c.action}}})
		noErr(t, err)

		if c.answered {
			_, err = s.Answer(ctx, ask, "A", "")
			noErr(t, err)
			noErr(t, s.SetState(ctx, id, RoleSteward, StateAsking, Waiting{}))
		}

		if c.resumed {
			noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))
		}

		part, err := s.Get(ctx, id)
		noErr(t, err)

		got, err := s.AskedSteps(ctx, []Item{part})
		noErr(t, err)

		step, ok := got[id]
		eq(t, c.task+" step", step, c.want)
		eq(t, c.task+" listed", ok, c.want != "")
	}
}

func chipsOf(t *testing.T, s *Store, task string) []ItemView {
	t.Helper()

	got, err := s.PartChipsOf(t.Context(), []string{task})
	noErr(t, err)

	if len(got[task]) != 2 {
		t.Fatalf("%d chips, want 2", len(got[task]))
	}

	return got[task]
}

func TestPartChipsOfCached(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ids := chipParts(t, s, "K-1")
	chipsOf(t, s, "K-1")

	c := s.chipCache[ids[0]]
	c.view.Title = "from the cache"
	s.chipCache[ids[0]] = c

	eq(t, "title", chipsOf(t, s, "K-1")[0].Title, "from the cache")
}

func TestPartChipsOfStaleOnStep(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	ids := chipParts(t, s, "K-1")
	noErr(t, s.SetState(ctx, ids[0], RolePatrol, StateWorking, Waiting{}))
	eq(t, "steps before", len(chipsOf(t, s, "K-1")[0].Steps), 0)

	st := startedStep(t, s, ids[0], StepCode, RoleCoder)
	eq(t, "steps started", len(chipsOf(t, s, "K-1")[0].Steps), 1)

	_, err := s.EndStep(ctx, st.ID, &End{Result: ResStopped})
	noErr(t, err)

	steps := chipsOf(t, s, "K-1")[0].Steps
	eq(t, "steps ended", len(steps), 1)
	eq(t, "result", steps[0].Result, ResStopped)

	startedStep(t, s, ids[0], StepReview, RoleReviewer)
	eq(t, "steps second", len(chipsOf(t, s, "K-1")[0].Steps), 2)
}

func TestPartChipsOfStaleOnRow(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	ids := chipParts(t, s, "K-1")
	eq(t, "state before", chipsOf(t, s, "K-1")[0].State, StateNew)

	noErr(t, s.SetState(ctx, ids[0], RolePatrol, StateWorking, Waiting{}))
	eq(t, "state after", chipsOf(t, s, "K-1")[0].State, StateWorking)
}

func TestPartChipsOfStaleOnSpec(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	ids := chipParts(t, s, "K-1")
	checkAfter(t, chipsOf(t, s, "K-1"))

	_, err := s.db.ExecContext(ctx, `INSERT INTO item_doc (item, kind, version, at, actor, body)
		VALUES (?, ?, 2, 1, 'test', '{"after":[]}')`, ids[1], DocSpec)
	noErr(t, err)

	eq(t, "after", len(chipsOf(t, s, "K-1")[1].After), 0)
}

// waitingChip files a part with an ended code step and an unended team review, and returns its id and the open step.
func waitingChip(t *testing.T, s *Store) (int64, Step) {
	t.Helper()

	ids := chipParts(t, s, "K-1")
	noErr(t, s.SetState(t.Context(), ids[0], RolePatrol, StateWorking, Waiting{}))

	done := startedStep(t, s, ids[0], StepCode, RoleCoder)
	_, err := s.EndStep(t.Context(), done.ID, &End{Result: ResStopped})
	noErr(t, err)

	return ids[0], startedStep(t, s, ids[0], StepTeamReview, RoleReviewer)
}

func TestPartChipsOfUnendedCached(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id, open := waitingChip(t, s)
	chipsOf(t, s, "K-1")

	c, ok := s.chipCache[id]
	if !ok {
		t.Fatal("part with an unended step is not cached")
	}

	c.view.Steps[0].Result = "marked"
	s.chipCache[id] = c

	steps := chipsOf(t, s, "K-1")[0].Steps
	eq(t, "steps", len(steps), 2)
	eq(t, "ended step kept", steps[0].Result, "marked")
	eq(t, "unended step", steps[1].ID, open.ID)
}

func TestPartChipsOfUnendedRefreshed(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id, open := waitingChip(t, s)
	chipsOf(t, s, "K-1")

	c := s.chipCache[id]
	c.view.Steps[0].Result = "marked"
	s.chipCache[id] = c

	chipsOf(t, s, "K-1")

	_, err := s.db.ExecContext(t.Context(), `UPDATE item_step SET pid = 4242 WHERE id = ?`, open.ID)
	noErr(t, err)
	launchRow(t, s, StepSession(id, RoleReviewer, open.ID), "a", 500, 3)

	chip := chipsOf(t, s, "K-1")[0]
	eq(t, "ended step kept", chip.Steps[0].Result, "marked")
	eq(t, "pid", chip.Steps[1].PID, 4242)
	eq(t, "tokens", chip.Steps[1].Tokens, 500)
	eq(t, "column", chip.Column, ColMR)

	cached := s.chipCache[id].view.Steps[1]
	eq(t, "cached pid", cached.PID, 1)
	eq(t, "cached tokens", cached.Tokens, 0)
}

func TestPartChipsOfDropsOutput(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	id := chipParts(t, s, "K-1")[0]
	noErr(t, s.SetState(ctx, id, RolePatrol, StateWorking, Waiting{}))

	review := startedStep(t, s, id, StepReview, RoleReviewer)
	_, err := s.EndStep(ctx, review.ID, &End{Result: ResFindings, Output: Output{
		Report:   "kept",
		Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "wrong row"}},
	}})
	noErr(t, err)
	startedStep(t, s, id, StepShip, RoleCoder)

	_, err = s.AskUser(ctx, &Ask{Item: id, Question: "go?", Options: []Option{{Key: "A", Label: "go", Action: ActShip}}})
	noErr(t, err)

	for _, read := range []string{"first", "cached"} {
		chip := chipsOf(t, s, "K-1")[0]
		eq(t, read+" asks", len(chip.Asks), 0)
		eq(t, read+" steps", len(chip.Steps), 2)

		for k := range chip.Steps {
			if !reflect.DeepEqual(chip.Steps[k].Output, Output{}) {
				t.Errorf("%s step %d output %+v, want none", read, k, chip.Steps[k].Output)
			}
		}

		eq(t, read+" said", chip.Trail[0].Said, "kept")
		eq(t, read+" blockers", chip.Trail[0].Blockers, 1)
	}
}

func TestPartChipsOfUnendedSettled(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id, _ := waitingChip(t, s)
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWontfix, Waiting{}))
	chipsOf(t, s, "K-1")

	c := s.chipCache[id]
	c.view.Title = "from the cache"
	s.chipCache[id] = c

	got := chipsOf(t, s, "K-1")[0]
	eq(t, "title", got.Title, "from the cache")
	eq(t, "state", got.State, StateWontfix)
}

func TestPartChipsOfStaleOnLaunch(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	ids := chipParts(t, s, "K-1")
	noErr(t, s.SetState(ctx, ids[0], RolePatrol, StateWorking, Waiting{}))

	st := startedStep(t, s, ids[0], StepCode, RoleCoder)
	launchRow(t, s, StepSession(ids[0], RoleCoder, st.ID), "a", 500, 3)

	_, err := s.EndStep(ctx, st.ID, &End{Result: ResStopped})
	noErr(t, err)
	eq(t, "tokens ended", chipsOf(t, s, "K-1")[0].Steps[0].Tokens, 500)

	launchRow(t, s, StepSession(ids[0], RoleCoder, st.ID), "b", 200, 1)
	eq(t, "tokens grown", chipsOf(t, s, "K-1")[0].Steps[0].Tokens, 700)
}

func TestPartChipsOfCopies(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	chipParts(t, s, "K-1")

	chips := chipsOf(t, s, "K-1")
	chips[0].Frozen = "ship"
	chips[1].After[0] = 0

	again := chipsOf(t, s, "K-1")
	eq(t, "frozen", again[0].Frozen, "")

	if len(again[1].After) != 1 || again[1].After[0] == 0 {
		t.Errorf("after %v, want the api id", again[1].After)
	}
}

func TestPartChipsOfEvicts(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	one, two := chipParts(t, s, "K-1"), chipParts(t, s, "K-2")

	_, err := s.PartChipsOf(ctx, []string{"K-1", "K-2"})
	noErr(t, err)
	eq(t, "cached", len(s.chipCache), 4)

	chipsOf(t, s, "K-2")

	for _, id := range one {
		if _, ok := s.chipCache[id]; ok {
			t.Errorf("part #%d of K-1 stays cached", id)
		}
	}

	if got := len(s.chipCache); got != len(two) {
		t.Errorf("%d cached, want %d", got, len(two))
	}
}

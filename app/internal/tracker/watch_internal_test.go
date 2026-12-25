package tracker

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
)

// watchClock is a store whose clock the test sets.
func watchClock(t *testing.T) (s *Store, at func(ago time.Duration), now time.Time) {
	t.Helper()

	s = newStore(t)
	now = time.Unix(1_800_000_000, 0)
	at = func(ago time.Duration) { s.SetClock(func() time.Time { return now.Add(-ago) }) }
	at(0)

	return s, at, now
}

func watchWorking(t *testing.T, s *Store, title string) int64 {
	t.Helper()

	id := file(t, s, title)
	noErr(t, s.PutGroom(t.Context(), id, RoleLead, groom(SizeS, "a.go")))
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWorking, Waiting{}))

	return id
}

func startWatched(t *testing.T, s *Store, id int64, step string) int64 {
	t.Helper()

	st, err := s.StartStep(t.Context(), id, step, RoleSteward, Tier{})
	noErr(t, err)

	return st.ID
}

func endWatched(t *testing.T, s *Store, step int64, result string) {
	t.Helper()

	_, err := s.EndStep(t.Context(), step, &End{Result: result})
	noErr(t, err)
}

func watchOf(t *testing.T, s *Store, now time.Time) Watch {
	t.Helper()

	w, err := s.Watch(t.Context(), now)
	noErr(t, err)

	return w
}

func wantRows(t *testing.T, what string, got, want any) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %+v, want %+v", what, got, want)
	}
}

func watchAsk(t *testing.T, s *Store, id int64, question string) int64 {
	t.Helper()

	ask, err := s.AskUser(t.Context(), &Ask{Item: id, Question: question, Options: []Option{
		{Key: "a", Label: "Land", Action: ActLand},
		{Key: "b", Label: "Also", Action: ActDone, Switch: true, On: true, Required: true},
	}})
	noErr(t, err)

	return ask
}

func TestWatchSections(t *testing.T) {
	t.Parallel()

	s, at, now := watchClock(t)

	wantRows(t, "empty", watchOf(t, s, now), Watch{Asks: []WatchAsk{}, Counts: map[State]int{}, Working: []WatchGroup{},
		Attention: []WatchAttention{}, NeedsYou: []WatchProblem{}, Stale: []WatchNew{}, Comments: []WatchComment{}})

	asking := watchWorking(t, s, "asking")
	long := strings.Repeat("ж", 250)
	ask := watchAsk(t, s, asking, long)

	answered := watchWorking(t, s, "answered")
	_, err := s.Answer(t.Context(), watchAsk(t, s, answered, "old"), "b", "")
	noErr(t, err)

	settledAsk := watchWorking(t, s, "settled")
	watchAsk(t, s, settledAsk, "gone")
	noErr(t, s.SetState(t.Context(), settledAsk, RolePatrol, StateWontfix, Waiting{}))

	at(30 * time.Minute)

	first := watchWorking(t, s, "first")
	startWatched(t, s, first, StepCode)

	at(10 * time.Minute)

	second := watchWorking(t, s, "second")
	startWatched(t, s, second, StepCode)

	ended := watchWorking(t, s, "ended")
	step := startWatched(t, s, ended, StepCode)

	at(5 * time.Minute)
	endWatched(t, s, step, ResDone)
	watchWorking(t, s, "idle")
	file(t, s, "fresh")

	w := watchOf(t, s, now)

	wantRows(t, "asks", w.Asks, []WatchAsk{{ID: ask, Item: asking, State: StateAsking, Title: "asking",
		Text: strings.Repeat("ж", 200), Options: []WatchOption{
			{Key: "a", Action: ActLand}, {Key: "b", Action: ActDone, Switch: true, On: true, Required: true},
		}}})
	wantRows(t, "counts", w.Counts, map[State]int{StateAsking: 1, StateWaiting: 1, StateWorking: 4, StateNew: 1})
	wantRows(t, "groups", w.Working, []WatchGroup{
		{Count: 1},
		{Step: StepCode, Result: ResDone, Count: 1, Minutes: 5},
		{Step: StepCode, Result: "running", Count: 2, Minutes: 30},
	})
}

func TestWatchAttention(t *testing.T) {
	t.Parallel()

	s, at, now := watchClock(t)
	ctx := t.Context()

	at(2 * time.Hour)

	stale := file(t, s, "stale")

	at(time.Hour)
	file(t, s, "an hour")

	at(41 * time.Minute)

	slow := watchWorking(t, s, "slow")
	startWatched(t, s, slow, StepCode)

	at(40 * time.Minute)
	startWatched(t, s, watchWorking(t, s, "in time"), StepCode)

	at(20 * time.Minute)

	results := []string{ResBlocked, ResQuestion, ResDone}
	ids := make([]int64, 0, len(results))

	for _, result := range results {
		id := watchWorking(t, s, result)
		endWatched(t, s, startWatched(t, s, id, StepCode), result)

		ids = append(ids, id)
	}

	blocked, question, done := ids[0], ids[1], ids[2]

	stopped := watchWorking(t, s, "stopped")
	noErr(t, s.SetRun(ctx, stopped, AuthorUser, RunStop))

	at(15 * time.Minute)
	noErr(t, s.Problem(ctx, done, RolePatrol, "needs you: stands"))
	noErr(t, s.Problem(ctx, slow, RolePatrol, "another problem"))

	noErr(t, s.Problem(ctx, blocked, RolePatrol, "needs you: before the start"))
	checks := startWatched(t, s, blocked, StepChecks)

	at(12 * time.Minute)

	open, err := s.AddComment(ctx, stale, AuthorUser, "open one", 0)
	noErr(t, err)

	replied, err := s.AddComment(ctx, stale, AuthorUser, "replied one", 0)
	noErr(t, err)

	_, err = s.AddComment(ctx, stale, RoleSteward, "reply", replied)
	noErr(t, err)

	gone := watchWorking(t, s, "gone")
	_, err = s.AddComment(ctx, gone, AuthorUser, "settled", 0)
	noErr(t, err)
	noErr(t, s.SetState(ctx, gone, RolePatrol, StateWontfix, Waiting{}))

	w := watchOf(t, s, now)

	wantRows(t, "attention", w.Attention, []WatchAttention{
		{Item: slow, Step: StepCode, Result: "running", Minutes: 41},
		{Item: question, Step: StepCode, Result: ResQuestion, Minutes: 20},
		{Item: stopped, Run: RunStop},
	})
	wantRows(t, "needs you", w.NeedsYou,
		[]WatchProblem{{Item: done, Minutes: 15, Text: "needs you: stands", At: now.Add(-15 * time.Minute).Unix()}})
	wantRows(t, "stale", w.Stale, []WatchNew{{Item: stale, Minutes: 120, At: now.Add(-2 * time.Hour).Unix()}})
	wantRows(t, "comments", w.Comments,
		[]WatchComment{{ID: open, Item: stale, State: StateNew, Minutes: 12, Text: "open one"}})

	endWatched(t, s, checks, ResBlocked)

	if got := watchOf(t, s, now).Attention; len(got) != 4 || got[1].Item != blocked || got[1].Result != ResBlocked {
		t.Errorf("blocked: %+v", got)
	}
}

func TestWatchNewAgeFromReturn(t *testing.T) {
	t.Parallel()

	s, at, now := watchClock(t)

	at(3 * time.Hour)

	id := file(t, s, "waited")
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateWaiting, Waiting{Reason: WaitDep, Ref: "x"}))

	at(0)
	noErr(t, s.SetState(t.Context(), id, RolePatrol, StateNew, Waiting{}))

	wantRows(t, "just returned", watchOf(t, s, now).Stale, []WatchNew{})
	wantRows(t, "an hour later", watchOf(t, s, now.Add(61*time.Minute)).Stale,
		[]WatchNew{{Item: id, Minutes: 61, At: now.Unix()}})
}

func TestAskByID(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := watchWorking(t, s, "asking")
	long := strings.Repeat("q", 300)
	ask := watchAsk(t, s, id, long)

	got, err := s.AskByID(t.Context(), ask)
	noErr(t, err)

	if got.ID != ask || got.Item != id || got.Question != long || len(got.Options) != 2 {
		t.Errorf("ask %+v", got)
	}

	task, err := bus.Insert(t.Context(), s.db, &bus.Row{At: 1, Channel: bus.ChannelNote, Recipient: AuthorUser,
		Sender: RolePatrol, Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "task?", Free: true}},
		Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered, Kind: bus.KindQuestion, Task: "DEMO-1"})
	noErr(t, err)

	for _, bad := range []int64{task, 999} {
		if _, err = s.AskByID(t.Context(), bad); !errors.Is(err, ErrNoAsk) {
			t.Errorf("ask %d: %v, want ErrNoAsk", bad, err)
		}
	}
}

func TestWatchLongRunIsConfigured(t *testing.T) {
	t.Parallel()

	s, at, now := watchClock(t)

	at(30 * time.Minute)

	id := watchWorking(t, s, "running")
	startWatched(t, s, id, StepCode)

	at(0)

	if got := watchOf(t, s, now).Attention; len(got) != 0 {
		t.Fatalf("a step of 30m is long under the 40m default: %+v", got)
	}

	s.SetWatchLongRun(20 * time.Minute)

	if got := watchOf(t, s, now).Attention; len(got) != 1 || got[0].Item != id {
		t.Errorf("attention %+v, want the step of 30m named long under a 20m limit", got)
	}
}

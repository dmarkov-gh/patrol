package issueflow

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/checkout"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

func TestAcceptWithBusySlots(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	busy := takeLane(t, r)
	_, err := r.t.StartStep(ctx, busy, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.Running().Slots[tracker.KindIssue] = 1

	id := reviewedLane(t, r, 1)
	noErr(t, r.Accept(ctx, id, tracker.AuthorUser, "", 0))
	ticks(t, r, 1)

	if got := launchedFor(f, id); len(got) != 0 || len(asksOf(t, r, id)) != 1 {
		t.Fatalf("with every slot busy: launched %v, asks %d; want the Land question", got, len(asksOf(t, r, id)))
	}
}

func TestAheadOfQueue(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	declineChildren(f)

	runs := countChecks(r)
	r.Running().Slots[tracker.KindIssue] = 1

	f.live = true
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	stub(r).aliveFn = func(*session.Session) bool { return true }

	earlier := takenIssue(t, r)
	accepted := reviewedLane(t, r, 1)
	noErr(t, r.Accept(ctx, accepted, tracker.AuthorUser, "", 0))
	put(t, filepath.Join(r.Worktree(accepted), "docs", "a.md"), "c\n")

	ticks(t, r, 1)

	if got := launchedFor(f, earlier); !slices.Contains(got, tracker.RoleCoder) || runs[r.Worktree(accepted)] != 0 {
		t.Fatalf("launched %v for the earlier take #%d, %d checks of the accepted #%d; want the slot to the earlier take",
			got, earlier, runs[r.Worktree(accepted)], accepted)
	}
}

// A tick whose context expired keeps the id order and makes no Ahead query, so it records no runner-tick error.
func TestAheadFirstSkipsExpiredCtx(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var errs int

	stub(r).errSink = func(context.Context, string, int64, string, string, ...any) { errs++ }

	older, resumed := takeLane(t, r), takeLane(t, r)

	noErr(t, r.t.SetState(t.Context(), resumed, tracker.AuthorUser, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(t.Context(), resumed, tracker.AuthorUser, tracker.StateGroomed, tracker.Waiting{}))

	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	list := []tracker.Item{{ID: older, Kind: tracker.KindIssue}, {ID: resumed, Kind: tracker.KindIssue}}

	got, resumedIDs := r.aheadFirst(ctx, list)

	if got[0].ID != older || got[1].ID != resumed || resumedIDs != nil || errs != 0 {
		t.Errorf("aheadFirst: order %v, resumed %v, errors %d; want id order, no resumed, no error", got, resumedIDs, errs)
	}
}

func TestResumedIssueIsTakenFirst(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	r.Running().Slots[tracker.KindIssue] = 1

	older := groomedIssue(t, r)
	resumed := groomedIssue(t, r)

	noErr(t, r.t.SetState(ctx, older, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, older, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, resumed, tracker.AuthorUser, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, resumed, tracker.AuthorUser, tracker.StateGroomed, tracker.Waiting{}))

	ticks(t, r, 1)

	wantState(t, r, resumed, tracker.StateWorking)
	wantState(t, r, older, tracker.StateGroomed)
}

func TestResumedHoldsTheQueue(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	r.Running().Slots[tracker.KindIssue] = 2 // a slot for the queued one beside the resumed one

	resumed := takeLane(t, r)
	noErr(t, r.t.SetState(ctx, resumed, tracker.AuthorUser, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, resumed, tracker.AuthorUser, tracker.StateGroomed, tracker.Waiting{}))

	i, err := r.t.Get(ctx, resumed)
	noErr(t, err)
	noErr(t, r.Take(ctx, &i))
	comment(t, r, resumed, tracker.AuthorUser, "wait for me", 0)

	queued := takeLane(t, r)
	noErr(t, r.t.SetState(ctx, queued, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, queued, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetState(ctx, queued, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, queued, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))

	stub(r).leaderBusy = func(context.Context, string) bool { return true }
	ticks(t, r, 1)

	wantState(t, r, queued, tracker.StateGroomed)

	stub(r).leaderBusy = func(context.Context, string) bool { return false }
	ticks(t, r, 1)

	wantState(t, r, queued, tracker.StateWorking)
}

// slowLane blocks each worktree add of r until release is closed; started gets its branch.
func slowLane(r *Runner) (started chan string, release chan struct{}) {
	started, release = make(chan string, 4), make(chan struct{})
	add := r.addLane
	r.addLane = func(ctx context.Context, repoDir, dir string, k checkout.Kind, branch, start string) error {
		started <- branch

		<-release

		return add(ctx, repoDir, dir, k, branch, start)
	}

	return started, release
}

func TestIssueTakeOffLock(t *testing.T) {
	t.Parallel()

	r, _, ids := groomedRunner(t, 2)
	r.Running().Slots[tracker.KindIssue] = 1
	started, release := slowLane(r)

	r.Tick(hostCtx(t, r))
	<-started
	r.Tick(hostCtx(t, r))

	if len(started) != 0 {
		t.Errorf("%d more worktree adds while the one slot is being taken", len(started))
	}

	close(release)
	r.flights.Wait()

	if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
		t.Errorf("working %v, want #%d alone", got, ids[0])
	}

	list, err := r.t.List(t.Context(), openItems())
	noErr(t, err)

	r.mu.Lock()
	defer r.mu.Unlock()

	if p := r.slotHolders(t.Context(), list); !p.holds(ids[0]) {
		t.Errorf("slot holders %v, want #%d", p.ids, ids[0])
	}
}

func TestIssueTakeDroppedMidway(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		from, to tracker.State
		was, now tracker.Waiting
		kept     bool
	}{
		"closed": {from: tracker.StateGroomed, to: tracker.StateWontfix},
		"waits for another reason": {
			from: tracker.StateWaiting, to: tracker.StateWaiting, kept: true,
			was: tracker.Waiting{Reason: tracker.WaitSlot}, now: tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, ids := groomedRunner(t, 1)
			ctx, id := t.Context(), ids[0]

			if tc.from != tracker.StateGroomed {
				noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tc.from, tc.was))
			}

			started, release := slowLane(r)

			r.Tick(hostCtx(t, r))
			<-started
			noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tc.to, tc.now))
			close(release)
			r.flights.Wait()

			wantState(t, r, id, tc.to)

			if _, err := os.Stat(r.Worktree(id)); (err == nil) != tc.kept {
				t.Errorf("worktree kept %t, want %t", err == nil, tc.kept)
			}
		})
	}
}

func TestResumeTakesOffLock(t *testing.T) {
	t.Parallel()

	r, _, ids := groomedRunner(t, 1)
	ctx, id := t.Context(), ids[0]
	started, release := slowLane(r)

	noErr(t, r.t.SetState(ctx, id, tracker.AuthorUser, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"}))
	noErr(t, r.Resume(ctx, id))
	<-started
	r.Tick(hostCtx(t, r))
	close(release)
	r.flights.Wait()

	wantState(t, r, id, tracker.StateWorking)

	if !r.unseated[id] {
		t.Error("the resumed issue holds a slot before a step")
	}
}

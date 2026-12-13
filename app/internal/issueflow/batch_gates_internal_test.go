package issueflow

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/tracker"
)

// duringBatch runs act once, inside the batch's checks run, with no tick in between.
func duringBatch(r *Runner, act func()) {
	var once atomic.Bool

	r.checks.Exec = func(ctx context.Context, _ string, argv []string, out io.Writer) (int, error) {
		if once.CompareAndSwap(false, true) {
			act()
		}

		return passMake(ctx, "", argv, out)
	}
}

// wantNoBatchLand fails unless main stays at base, no member is landed and none is marked to land alone.
func wantNoBatchLand(t *testing.T, r *Runner, base string, ids []int64) {
	t.Helper()

	if head := git(t, r.paths.Root, "rev-parse", mainBranch); head != base {
		t.Fatalf("main moved to %s", head)
	}

	for _, id := range ids {
		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		r.toldMu.Lock()
		solo := r.land.Seam().Solo[id]
		r.toldMu.Unlock()

		if i.State == tracker.StateLanded || i.State == tracker.StateDone || i.SHA != "" || solo {
			t.Fatalf("#%d %s %q solo %t, want it not landed nor marked", id, i.State, i.SHA, solo)
		}
	}
}

func TestBatchRechecksGatesBeforeLand(t *testing.T) {
	t.Parallel()

	for name, arm := range map[string]func(t *testing.T, r *Runner, ids []int64) func(){
		"breakage filed": func(t *testing.T, r *Runner, _ []int64) func() {
			t.Helper()

			return func() {
				id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug,
					Origin: tracker.OriginUser, Title: "main broke"})
				if err == nil {
					err = r.t.SetLevel(t.Context(), id, tracker.RoleSteward, "breakage", "broke")
				}

				// Waiting on a dep, it holds lands as an open breakage and no take starts it.
				if err == nil {
					err = r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWaiting,
						tracker.Waiting{Reason: tracker.WaitDep, Ref: "#1"})
				}

				if err != nil {
					t.Error(err)
				}
			}
		},
		"red main": func(t *testing.T, r *Runner, _ []int64) func() {
			t.Helper()

			other := takeLane(t, r)
			still := stub(r).sketching
			stub(r).sketching = func(ctx context.Context, id int64) bool { return id == other || still(ctx, id) }

			return func() {
				r.toldMu.Lock()
				r.mainHeld[other] = true
				r.toldMu.Unlock()
			}
		},
		"user comment": func(t *testing.T, r *Runner, ids []int64) func() {
			t.Helper()

			return func() {
				_, _ = r.t.AddComment(t.Context(), ids[1], tracker.AuthorUser, "wait", 0)
			}
		},
		"open ask": func(_ *testing.T, r *Runner, ids []int64) func() {
			var open atomic.Bool

			stub(r).stepAsks = func(_ context.Context, item int64) ([]tracker.StepAsk, error) {
				if open.Load() && item == ids[0] {
					return []tracker.StepAsk{{ID: 1, Text: "look first", Bind: tracker.BindBefore + tracker.StepChecks}}, nil
				}

				return nil, nil
			}

			return func() { open.Store(true) }
		},
		"intake off": func(_ *testing.T, r *Runner, _ []int64) func() {
			var off atomic.Bool

			stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return off.Load() }

			return func() { off.Store(true) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")
			base := git(t, root, "rev-parse", mainBranch)
			duringBatch(r, arm(t, r, ids))

			release()
			r.Tick(hostCtx(t, r))
			r.flights.Wait()

			if runs := batchRuns(t, r, ids[0]); len(runs) != 1 {
				t.Fatalf("batch runs %+v, want one", runs)
			}

			wantNoBatchLand(t, r, base, ids)
		})
	}
}

func TestBatchOfStartedMembersLandsWithIntakeOff(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")
	base := git(t, root, "rev-parse", mainBranch)

	for _, id := range ids {
		noErr(t, r.t.SetRun(t.Context(), id, tracker.AuthorUser, tracker.RunStart))
	}

	var off atomic.Bool

	stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return off.Load() }
	duringBatch(r, func() { off.Store(true) })

	release()
	ticks(t, r, 3)

	wantOneBatch(t, r, ids, base)
}

func TestBatchKeepsOutIssuesThatDoNotFixRedMain(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	in, d := batchInput(t, r, "docs/one.md")
	other := takeLane(t, r)

	r.toldMu.Lock()
	r.mainHeld[other] = true
	r.toldMu.Unlock()

	if r.batchable(t.Context(), in, &d) {
		t.Fatal("an issue that does not fix red main rides a batch")
	}

	in.Item.MainRed = []string{"TestBroken"}

	if !r.batchable(t.Context(), in, &d) {
		t.Fatal("the fix of red main is kept out of a batch")
	}
}

func TestDueClaimSparesBatchRiders(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	base := git(t, root, "rev-parse", mainBranch)
	outsider := takeLane(t, r)
	still := stub(r).sketching
	stub(r).sketching = func(ctx context.Context, id int64) bool { return id == outsider || still(ctx, id) }

	duringBatch(r, func() {
		r.toldMu.Lock()
		r.land.SetClaimLocked(outsider, []string{"docs/other.md"}, true)
		r.toldMu.Unlock()
	})

	release()
	ticks(t, r, 3)

	wantOneBatch(t, r, ids, base)
}

var errFault = errors.New("injected")

// faultAt fails the batch land at the point n times.
func faultAt(r *Runner, point string, n int32) {
	var left atomic.Int32

	left.Store(n)

	r.land.SetFault(func(at string) error {
		if at == point && left.Add(-1) >= 0 {
			return errFault
		}

		return nil
	})
}

// wantHeldForwarded fails unless the stored batch is forwarded with its ticket and every member waits unrecorded.
func wantHeldForwarded(t *testing.T, r *Runner, ids []int64) {
	t.Helper()

	m, err := r.t.LandMarks(t.Context())
	noErr(t, err)

	if m.Batch == nil || !m.Batch.Forwarded || m.Ticket != ids[0] {
		t.Fatalf("stored marks %+v, want the forwarded batch with its ticket", m)
	}

	for _, id := range ids {
		if got := stateOf(t, r, id); got != tracker.StateWorking || !r.land.HoldsTicket(id) || !r.inflight[id] {
			t.Fatalf("#%d %s, ticket %t, inflight %t; want it held unrecorded", id, got, r.land.HoldsTicket(id), r.inflight[id])
		}
	}
}

// wantRecordedOnce fails unless every member is done with its own commit after one checks run and one main change.
func wantRecordedOnce(t *testing.T, r *Runner, heard *changes, root, base string, ids []int64) {
	t.Helper()

	wantOneBatch(t, r, ids, base)
	wantOwnCommits(t, r, root, base, ids)

	if calls := heard.all(); len(calls) != 1 {
		t.Fatalf("mainChanged heard %q, want once", calls)
	}

	if r.land.HoldsTicket(ids[0]) {
		t.Fatal("the recorded batch keeps the ticket")
	}
}

// retryState is the held batch's retry delay.
func retryState(t *testing.T, r *Runner) landDelay {
	t.Helper()

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	held := *r.land.Seam().Held
	if held == nil {
		t.Fatal("no batch is held")
	}

	return *held.Retry()
}

// expireRetry makes the held batch's retry due, if one is held.
func expireRetry(r *Runner) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if held := *r.land.Seam().Held; held != nil {
		held.Retry().At = time.Time{}
	}
}

// retryTicks runs n ticks, each with the held batch's retry due.
func retryTicks(t *testing.T, r *Runner, n int) {
	t.Helper()

	for range n {
		expireRetry(r)
		ticks(t, r, 1)
	}
}

// wantRetryBackoff fails each retry of the held batch's records in turn: none runs before it is due, and the delay
// doubles from landRetryFirst up to landRetryMax.
func wantRetryBackoff(t *testing.T, r *Runner, ids []int64) {
	t.Helper()

	waits := []time.Duration{landRetryFirst, 2 * landRetryFirst, 4 * landRetryFirst, 8 * landRetryFirst, landRetryMax,
		landRetryMax}

	for k, want := range waits {
		if k > 0 {
			retryTicks(t, r, 1)
			wantHeldForwarded(t, r, ids)
		}

		set := retryState(t, r)
		ticks(t, r, 2)

		if got := retryState(t, r); set.Wait != want || got != set {
			t.Fatalf("failure %d: retry %+v then %+v, want %s and no try before it", k+1, set, got, want)
		}
	}
}

// forwardedFault lands a batch of two whose land keeps failing at point after main moved, until a try records it.
func forwardedFault(t *testing.T, point string) {
	t.Helper()

	r, _, root := newRunner(t)
	heard := heardChanges(r)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")
	base := git(t, root, "rev-parse", mainBranch)

	faultAt(r, point, 6)

	release()
	ticks(t, r, 1)

	runs := batchRuns(t, r, ids[0])
	if len(runs) != 1 || git(t, root, "rev-parse", mainBranch) != runs[0].Tip {
		t.Fatalf("batch runs %+v, main %s; want main at the tip", runs, git(t, root, "rev-parse", mainBranch))
	}

	wantHeldForwarded(t, r, ids)

	if point != "forwarded" {
		wantRetryBackoff(t, r, ids)
	}

	retryTicks(t, r, 3)
	wantRecordedOnce(t, r, heard, root, base, ids)
}

func TestForwardedBatchRetriesFailedRecords(t *testing.T) {
	t.Parallel()

	for _, point := range []string{"outside", "landed", "forwarded"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			forwardedFault(t, point)
		})
	}
}

func TestRestoredForwardedBatchKeepsUnrecordedMembers(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	heard := heardChanges(r)
	b := pickedBatch(t, r, "docs/one.md", "docs/two.md")
	ids := b.IDs()
	storeHeldBatch(t, r, b, true)
	git(t, root, "merge", "--quiet", "--ff-only", b.Tip())
	faultAt(r, "landed", 1)

	reloadLand(t, r)
	wantHeldForwarded(t, r, ids)

	retryTicks(t, r, 3)

	for k, id := range ids {
		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		if got := git(t, root, "rev-parse", i.SHA); got != b.Picks()[k] || i.State != tracker.StateDone {
			t.Fatalf("#%d %s as %s, want done as its own %s", id, i.State, got, b.Picks()[k])
		}
	}

	if calls := heard.all(); len(calls) != 1 || !slices.Equal(calls[0], []string{"docs/one.md", "docs/two.md"}) {
		t.Fatalf("mainChanged heard %q, want once with the batch's files", calls)
	}
}

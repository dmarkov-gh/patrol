package issueflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

func TestGateReplayLandAsk(t *testing.T) {
	t.Parallel()

	allowed := []tracker.GateDrift{{Command: "scripts/patrol issue drop 4", Was: "deny", Now: "allow"}}
	refused := []tracker.GateDrift{{Command: "git -C /w status", Was: "allow", Now: "deny", Reason: "patrol policy: no"}}

	for name, c := range map[string]struct {
		file    string
		replay  tracker.GateReplay
		replays int32
		want    []string // "" alone: no replay reason in the Land question
	}{
		"gate diff, no drift": {"app/internal/gate/x.go", tracker.GateReplay{Judged: 7, Commit: "abc"}, 1,
			[]string{"newly allowed: 0", "newly refused: 0", "7 recent calls judged", "abc"}},
		"roles diff, drift": {"app/internal/roles/x.go", tracker.GateReplay{Judged: 3, NewlyAllowed: allowed, NewlyRefused: refused}, 1,
			[]string{"newly allowed: 1", "`scripts/patrol issue drop 4` (was deny)", "newly refused: 1", "patrol policy: no"}},
		"roles diff, no drift":   {"app/internal/roles/x.go", tracker.GateReplay{Judged: 3}, 1, []string{""}},
		"sandboxset diff, error": {"app/internal/sandboxset/x.go", tracker.GateReplay{Error: "build failed: boom"}, 1, []string{"the replay failed", "build failed: boom"}},
		"docs only":              {"docs/x.md", tracker.GateReplay{}, 0, []string{""}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			declineChildren(f)

			var calls atomic.Int32

			stub(r).gateReplay = func(context.Context, int64, string, []string) (tracker.GateReplay, error) {
				calls.Add(1)

				return c.replay, nil
			}

			id := replayLane(t, r, c.file)
			ticks(t, r, 4)

			if got := calls.Load(); got != c.replays {
				t.Fatalf("%d gate replays, want %d", got, c.replays)
			}

			asks := asksOf(t, r, id)
			if len(asks) != 1 {
				t.Fatalf("asks %+v, want the Land question", asks)
			}

			q, head := asks[0].Question, engine.ReasonTexts()[flow.ReasonGateReplay]
			if c.want[0] == "" {
				if strings.Contains(q, head) {
					t.Fatalf("the Land question carries the replay:\n%s", q)
				}

				return
			}

			mustContain(t, "the Land question", q, append([]string{head}, c.want...)...)
		})
	}
}

// replayLane is a taken issue changing file whose code and checks passed on its tree and which the steward accepted,
// so it waits only for its gate replay before the Land question.
func replayLane(t *testing.T, r *Runner, file string) int64 {
	t.Helper()

	id := takeLane(t, r)
	put(t, filepath.Join(r.Worktree(id), file), "package x\n")

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)

	endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{Subject: "Change it"})
	endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
	noErr(t, r.Accept(t.Context(), id, tracker.RoleSteward, "go on", 0))

	return id
}

func storedReplay(ctx context.Context, t *testing.T, r *Runner, id int64) *tracker.GateReplay {
	t.Helper()

	i, err := r.t.Get(ctx, id)
	if err != nil {
		t.Error(err)

		return nil
	}

	return i.Extra.GateReplay
}

// replayRunner is a runner whose replay that met a busy lane runs again on the next tick.
func replayRunner(t *testing.T) (r *Runner, root string) {
	t.Helper()

	r, f, root := newRunner(t)
	declineChildren(f)

	r.tun.LandRetryFirst, r.tun.LandRetryMax = time.Millisecond, time.Millisecond

	return r, root
}

func TestGateReplayWaitsForMain(t *testing.T) {
	t.Parallel()

	r, root := replayRunner(t)

	var calls, behind atomic.Int32

	stub(r).gateReplay = func(ctx context.Context, _ int64, wt string, _ []string) (tracker.GateReplay, error) {
		calls.Add(1)

		if _, err := proc.Git(ctx, wt, "merge-base", "--is-ancestor", mainBranch, "HEAD"); err != nil {
			behind.Add(1)
		}

		return tracker.GateReplay{Judged: 1}, nil
	}

	id := takeLane(t, r)
	put(t, filepath.Join(r.Worktree(id), "app", "internal", "roles", "x.go"), "package x\n")
	endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{Subject: "Change it"})
	moveMain(t, root, filepath.Join("docs", "m.md"), "main\n")
	noErr(t, r.Accept(t.Context(), id, tracker.RoleSteward, "go on", 0))

	testkit.Eventually(t, "the Land question", func() bool {
		ticks(t, r, 1)

		return len(asksOf(t, r, id)) > 0
	})

	if calls.Load() == 0 || behind.Load() != 0 {
		t.Fatalf("%d gate replays, %d of them behind main", calls.Load(), behind.Load())
	}
}

func TestGateReplayRetries(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	declineChildren(f)

	r.tun.LandRetryFirst = time.Hour

	var calls atomic.Int32

	var (
		res    tracker.GateReplay
		resErr = fmt.Errorf("go build: %w", proc.ErrStopped)
	)

	stub(r).gateReplay = func(context.Context, int64, string, []string) (tracker.GateReplay, error) {
		calls.Add(1)

		return res, resErr
	}

	ctx := t.Context()
	id := replayLane(t, r, filepath.Join("app", "internal", "roles", "x.go"))
	ticks(t, r, 4)

	if n := calls.Load(); n != 1 || storedReplay(ctx, t, r, id) != nil {
		t.Fatalf("an interrupted replay: %d runs, stored %+v", n, storedReplay(ctx, t, r, id))
	}

	_, tree, err := r.state(ctx, id)
	noErr(t, err)

	for _, g := range []tracker.GateReplay{{Tree: tree, Judged: 1}, {Tree: tree, Error: "build failed"}} {
		noErr(t, r.t.SetExtra(ctx, id, tracker.RolePatrol, func(x *tracker.Extra) { x.GateReplay = &g }))
		noErr(t, r.t.MarkRetried(ctx, id, tracker.RoleSteward, tracker.StepChecks))

		if kept := storedReplay(ctx, t, r, id) != nil; kept != (g.Error == "") {
			t.Fatalf("retried checks: %+v kept %t", g, kept)
		}
	}

	noErr(t, r.Accept(ctx, id, tracker.RoleSteward, "go on", 0))

	r.toldMu.Lock()
	r.replays.delays[id] = landDelay{At: time.Now().Add(-time.Second), Wait: time.Hour}
	r.toldMu.Unlock()

	res, resErr = tracker.GateReplay{Error: "build failed"}, nil

	var asks []tracker.Ask

	testkit.Eventually(t, "the failed replay reaches the Land question", func() bool {
		ticks(t, r, 1)
		asks = asksOf(t, r, id)

		return len(asks) > 0
	})

	if g := storedReplay(ctx, t, r, id); calls.Load() < 2 || g == nil || g.Error == "" {
		t.Fatalf("a failed replay after the delay: %d runs, stored %+v", calls.Load(), g)
	}

	_, err = r.t.Answer(ctx, asks[0].ID, "Rework", "build it again")
	noErr(t, err)

	if g := storedReplay(ctx, t, r, id); g != nil {
		t.Fatalf("Rework keeps the failed replay %+v", g)
	}

	movedLaneReplays(t)
}

// movedLaneReplays wants a replay whose lane HEAD or tree changed during the build dropped and run again.
func movedLaneReplays(t *testing.T) {
	t.Helper()

	for name, move := range map[string][]string{
		"head": {"commit", "-q", "--allow-empty", "-m", "moved"},
		"tree": {"add", "-A"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _ := replayRunner(t)

			var calls atomic.Int32

			stub(r).gateReplay = func(ctx context.Context, id int64, wt string, _ []string) (tracker.GateReplay, error) {
				if calls.Add(1) > 1 {
					if g := storedReplay(ctx, t, r, id); g != nil {
						t.Errorf("the replay of a lane that moved during it was stored: %+v", g)
					}

					return tracker.GateReplay{Judged: 1}, nil
				}

				if name == "tree" {
					if err := os.WriteFile(filepath.Join(wt, "app", "y.go"), []byte("package y\n"), 0o600); err != nil {
						t.Error(err)
					}
				}

				if _, err := proc.Git(ctx, wt, move...); err != nil {
					t.Error(err)
				}

				return tracker.GateReplay{Judged: 1, Commit: "moved"}, nil
			}

			id := replayLane(t, r, filepath.Join("app", "internal", "roles", "x.go"))

			testkit.Eventually(t, "a replay after the lane moved is stored", func() bool {
				ticks(t, r, 1)

				return storedReplay(t.Context(), t, r, id) != nil
			})

			if g := storedReplay(t.Context(), t, r, id); calls.Load() < 2 || g.Commit == "moved" {
				t.Fatalf("%d replays, stored %+v", calls.Load(), g)
			}
		})
	}
}

func TestGateReplayOneAtATime(t *testing.T) {
	t.Parallel()

	r, _ := replayRunner(t)

	var calls, running, most atomic.Int32

	release := make(chan struct{})

	stub(r).gateReplay = func(context.Context, int64, string, []string) (tracker.GateReplay, error) {
		calls.Add(1)

		n := running.Add(1)
		defer running.Add(-1)

		if n > most.Load() {
			most.Store(n)
		}

		<-release

		return tracker.GateReplay{Judged: 1}, nil
	}

	ids := []int64{
		replayLane(t, r, filepath.Join("app", "internal", "roles", "x.go")),
		replayLane(t, r, filepath.Join("app", "internal", "roles", "y.go")),
	}
	ctx := hostCtx(t, r)

	testkit.Eventually(t, "a gate replay runs", func() bool {
		r.Tick(ctx)

		return calls.Load() > 0
	})

	for range 5 {
		r.Tick(ctx)
	}

	if n := calls.Load(); n != 1 {
		t.Errorf("%d gate replays run at once", n)
	}

	close(release)
	r.flights.Wait()
	ticks(t, r, 6)

	for _, id := range ids {
		if g := storedReplay(t.Context(), t, r, id); g == nil {
			t.Errorf("#%d has no gate replay", id)
		}
	}

	if most.Load() != 1 || calls.Load() != 2 {
		t.Errorf("%d replays, %d at most at once", calls.Load(), most.Load())
	}
}

package issueflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// idleLines captures r's per-item lines and returns them with a switch that moves r's idle clock past the threshold.
func idleLines(r *Runner) (lines *[]string, later func()) {
	lines = &[]string{}
	stub(r).sayItem = func(item int64, format string, args ...any) {
		*lines = append(*lines, fmt.Sprintf("item=%d ", item)+fmt.Sprintf(format, args...))
	}

	return lines, func() {
		r.Clock = func() time.Time { return time.Now().Add(idleAfter + time.Minute) }
	}
}

func linesFor(lines []string, id int64) []string {
	return slices.DeleteFunc(slices.Clone(lines), func(l string) bool {
		return !strings.HasPrefix(l, fmt.Sprintf("item=%d ", id))
	})
}

func wantIdleLine(t *testing.T, lines []string, id int64, parts ...string) {
	t.Helper()

	got := linesFor(lines, id)
	if len(got) != 1 {
		t.Fatalf("idle lines of #%d %q, want one", id, got)
	}

	for _, p := range parts {
		if !strings.Contains(got[0], p) {
			t.Errorf("idle line %q lacks %q", got[0], p)
		}
	}
}

// findingsLane is a groomed issue in work whose newest step is a review with a should.
func findingsLane(t *testing.T, r *Runner) int64 {
	t.Helper()

	id := takeLane(t, r)
	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n")

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)

	endRound(t, r, id, tracker.StepGroom, tracker.RoleLead, tracker.ResGroomed, "", groomed("docs/a.md"))
	endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{Subject: "Fix docs typo"})
	endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
	endRound(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResFindings, tree, &tracker.Output{
		Findings: []contract.Finding{{Severity: contract.SeverityShould, Path: "docs/a.md", Line: 1, Text: "stale line"}}})

	return id
}

func TestReviewFindingsGetsCodeStep(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{})
	id := findingsLane(t, r)

	ticks(t, r, 1)

	if got := launchedFor(f, id); !slices.Equal(got, []string{tracker.RoleCoder}) {
		t.Fatalf("launched %v, want the coder on the first tick", got)
	}
}

func TestIdleLogNamesSlotWait(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	lines, later := idleLines(r)
	r.Running().Slots[tracker.KindIssue] = 1

	busy := takeLane(t, r)
	st, err := r.t.StartStep(t.Context(), busy, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)
	r.seated(busy)

	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	f.live = true
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{})
	id := findingsLane(t, r)

	ticks(t, r, 1)

	if len(*lines) != 0 {
		t.Fatalf("lines %q before the threshold", *lines)
	}

	later()
	ticks(t, r, 2)
	wantIdleLine(t, *lines, id, fmt.Sprintf("#%d idle", id), "after review findings",
		"the code step waits for a slot: 1 of 1 busy", fmt.Sprintf("held by #%d", busy))

	_, err = r.t.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResStopped})
	noErr(t, err)
	noErr(t, r.t.SetState(t.Context(), busy, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.t.SetRun(t.Context(), busy, tracker.AuthorUser, tracker.RunStop))

	ticks(t, r, 1)

	if got := launchedFor(f, id); !slices.Equal(got, []string{tracker.RoleCoder}) {
		t.Fatalf("launched %v, want the coder once the slot frees", got)
	}
}

// The busy slots and the free ones kept for a waiting taker add up to the limit.
func TestIdleLogNamesKeptSlot(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	lines, later := idleLines(r)
	r.Running().Slots[tracker.KindIssue] = 3

	busy := takeLane(t, r)
	st, err := r.t.StartStep(t.Context(), busy, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)
	r.seated(busy)

	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	f.live = true
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{})
	id := findingsLane(t, r)
	unseat(r, id)

	taker := startedIssue(t, r)

	// a kept lane read lets the first tick decide the step, before its take
	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)
	_, err = r.Input(t.Context(), &i)
	noErr(t, err)

	later()
	ticks(t, r, 1)
	wantIdleLine(t, *lines, id, fmt.Sprintf("the code step waits for a slot: 1 of 3 busy, held by #%d; 2 free kept for #%d",
		busy, taker))
}

func TestIdleLogNamesLandQueue(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	lines, later := idleLines(r)
	busy, id := landBehindBusy(t, r, f)

	later()
	ticks(t, r, 2)
	wantIdleLine(t, *lines, id, "after review clean", fmt.Sprintf("the land waits for the land ticket of #%d", busy))
}

func TestIdleLineNamesFlaggedProblem(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	lines, later := idleLines(r)
	_, id := landBehindBusy(t, r, f)

	r.problem(t.Context(), id, "land failed: push refused")
	later()
	ticks(t, r, 2)

	stored, _, err := r.t.Decision(t.Context(), id)
	noErr(t, err)

	view, err := r.t.Issue(t.Context(), id)
	noErr(t, err)

	want := "problem: land failed: push refused"
	if stored.Reason != want || view.Decided == nil || view.Decided.Reason != want {
		t.Fatalf("stored %q, page %+v; want %q on both", stored.Reason, view.Decided, want)
	}

	wantIdleLine(t, *lines, id, "after review clean", want)
}

func TestStallTold(t *testing.T) {
	t.Parallel()

	// stalls captures r's stall messages and moves its clock past the stall threshold.
	stalls := func(r *Runner) *[]string {
		got := &[]string{}
		stub(r).tell = func(_ context.Context, leader, text string, _ bus.Topic) {
			if strings.Contains(text, " stalled ") {
				*got = append(*got, leader+": "+text)
			}
		}
		r.Clock = func() time.Time { return time.Now().Add(20 * time.Minute) }

		return got
	}

	for name, c := range map[string]struct {
		hold func(t *testing.T, r *Runner, id int64)
		want bool
	}{
		"a repeating failure": {func(*testing.T, *Runner, int64) {}, true},
		"a dependency wait": {func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWaiting,
				tracker.Waiting{Reason: tracker.WaitDep, Ref: "#1"}))
		}, false},
		"an answer wait": {func(t *testing.T, r *Runner, id int64) {
			t.Helper()

			_, err := dbOf(t, r).ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, blocks,
				expects, conversation, transport, kind, item, payload) VALUES (1, 'note', 'user', 'steward', '', '{}', 'answer',
				'open', 'delivered', 'action', 0, json_object('waits', json_array(?)))`, id)
			noErr(t, err)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := newRunner(t)
			id := findingsLane(t, r)
			noErr(t, r.t.SetDecision(t.Context(), id, tracker.StepCode, tracker.ReasonProblem+"preview exited", time.Now().Unix()))
			c.hold(t, r, id)

			// pass is a tick's idle log alone, which keeps the stored failure.
			pass := func(r *Runner) {
				items, err := r.t.List(t.Context(), tracker.Filter{})
				noErr(t, err)
				r.logIdle(t.Context(), items)
			}

			got := stalls(r)
			pass(r)
			pass(r)

			r2 := rebuilt(r, f)
			again := stalls(r2)
			pass(r2)

			want := []string{}
			if c.want {
				want = []string{fmt.Sprintf("%s: #%d stalled 20 min with no step: preview exited",
					tracker.LeaderOf(tracker.KindIssue), id)}
			}

			if !slices.Equal(*got, want) || len(*again) != 0 {
				t.Errorf("told %q, then %q; want %q once", *got, *again, want)
			}
		})
	}

	t.Run("a land wait", func(t *testing.T) {
		t.Parallel()

		r, f, _ := newRunner(t)
		_, id := landBehindBusy(t, r, f)
		r.problem(t.Context(), id, "land failed: push refused")

		got := stalls(r)
		ticks(t, r, 2)

		if len(*got) != 0 {
			t.Errorf("told %q of a land wait", *got)
		}
	})

	t.Run("a slot wait", func(t *testing.T) {
		t.Parallel()

		r, f, _ := newRunner(t)
		r.Running().Slots[tracker.KindIssue] = 1

		busy := takeLane(t, r)
		st, err := r.t.StartStep(t.Context(), busy, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
		noErr(t, err)
		r.seated(busy)

		f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
		f.live = true

		findingsLane(t, r)

		got := stalls(r)
		ticks(t, r, 2)

		if len(*got) != 0 {
			t.Errorf("told %q of a slot wait", *got)
		}
	})
}

// landBehindBusy is a clean-reviewed issue whose land waits for the ticket another issue, busy with its code step, holds.
func landBehindBusy(t *testing.T, r *Runner, f *fakeSessions) (busy, id int64) {
	t.Helper()

	busy = takeLane(t, r)
	st, err := r.t.StartStep(t.Context(), busy, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	f.live = true
	id = findingsLane(t, r)

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)
	endRound(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResClean, tree, &tracker.Output{})
	r.land.Hold(busy)

	return busy, id
}

func TestIdleLogNamesLandClaim(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	lines, later := idleLines(r)

	holder := takeLane(t, r)
	put(t, filepath.Join(r.Worktree(holder), "docs", "a.md"), "holder\n")
	st, err := r.t.StartStep(t.Context(), holder, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	f.live = true
	id := findingsLane(t, r)

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)
	endRound(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResClean, tree, &tracker.Output{})

	r.land.Yield(holder, 1)
	r.land.Yield(holder, 2)
	later()
	ticks(t, r, 2)
	wantIdleLine(t, *lines, id, "after review clean",
		fmt.Sprintf("the land waits for the claim of #%d over shared or build files", holder))
}

func TestIdleLogNamesHold(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, after, want string
		hold              func(t *testing.T, r *Runner, id int64)
	}{
		{"stop", "review findings", "the user's Stop holds the code step", func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			noErr(t, r.t.SetRun(t.Context(), id, tracker.AuthorUser, tracker.RunStop))
		}},
		{"intake", "review findings", "an off intake or a waiting reload land holds the code step", func(_ *testing.T, r *Runner, _ int64) {
			stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return true }
		}},
		{"steward", "code blocked", "handed to the steward: ", func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResBlocked, "", &tracker.Output{Report: "no access"})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			lines, later := idleLines(r)
			id := findingsLane(t, r)
			c.hold(t, r, id)
			later()
			ticks(t, r, 2)
			wantIdleLine(t, *lines, id, "after "+c.after, c.want)
		})
	}
}

func TestIdleLineIsStoredReason(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	lines, later := idleLines(r)
	id := findingsLane(t, r)
	noErr(t, r.t.SetRun(t.Context(), id, tracker.AuthorUser, tracker.RunStop))

	later()
	ticks(t, r, 2)

	stored, ok, err := r.t.Decision(t.Context(), id)
	noErr(t, err)

	view, err := r.t.Issue(t.Context(), id)
	noErr(t, err)

	if !ok || stored.Reason == "" || view.Decided == nil || view.Decided.Reason != stored.Reason {
		t.Fatalf("stored %+v %t, page %+v; want one reason on both", stored, ok, view.Decided)
	}

	wantIdleLine(t, *lines, id, "after review findings: "+stored.Reason)
}

func TestIdleNamesTheAfterGroomApproval(t *testing.T) {
	t.Parallel()

	r, _, id, store := approvedIssue(t, "after:groom:guard")
	lines, later := idleLines(r)
	ticks(t, r, 1)

	later()
	ticks(t, r, 2)
	wantIdleLine(t, *lines, id, "after groom groomed", "waits for guard's approval after groom")

	*lines = nil

	r.HandApproval(t.Context(), id, tracker.BindAfterGroom, store.open[0].ID, store.open[0].ID+1)
	ticks(t, r, 2)
	wantIdleLine(t, *lines, id, "the user's approval after groom", "guard")
}

func TestIdleLogWhileIssuesNotReady(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	lines, later := idleLines(r)
	id := findingsLane(t, r)

	stub(r).readyFn = func(tracker.Kind) bool { return false }
	stub(r).notReady = func(tracker.Kind) string { return "usage: 5h window full" }

	later()
	ticks(t, r, 2)
	wantIdleLine(t, *lines, id, "after review findings", "issues are not ready: usage: 5h window full")

	if got := launchedFor(f, id); len(got) != 0 {
		t.Fatalf("launched %v while not ready", got)
	}
}

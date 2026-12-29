package issueflow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// readChange sets the lane's change and its files' patches as they stand.
func readChange(t *testing.T, r *Runner, in *flow.Input) {
	t.Helper()

	files, diff, err := r.laneChange(t.Context(), r.Worktree(in.Item.ID))
	noErr(t, err)

	edits, err := r.localEdits(t.Context(), in.Item.ID)
	noErr(t, err)

	in.Changed, _ = changeOf(files, diff, edits)
	in.Patches = filePatches(files, diff, edits)
}

// scopedLand is landOn's ask with the change of in as its scope.
func scopedLand(t *testing.T, in *flow.Input, id, step, at int64) tracker.Ask {
	t.Helper()

	scope, err := json.Marshal(flow.ScopeOf(in, flow.TapReasons(in)))
	noErr(t, err)

	a := landOn(id, step, at)
	a.Land = scope

	return a
}

const (
	riskyFile = "scripts/probe"
	pageFile  = "ui/src/probe.tsx"
)

// landLane is an issue whose change to riskyFile, pageFile and docs/a.md got its Land question answered.
type landLane struct {
	t       *testing.T
	r       *Runner
	root    string
	id      int64
	replay  tracker.GateReplay
	changes int
}

func answeredLane(t *testing.T, phone bool, replay *tracker.GateReplay, files ...string) *landLane {
	t.Helper()

	r, _, root := newRunner(t)
	l := &landLane{t: t, r: r, root: root, id: takeLane(t, r), replay: *replay}

	for _, f := range append(files, riskyFile, pageFile, "docs/a.md") {
		l.write(f)
	}

	l.end(tracker.StepCode, tracker.ResDone, &tracker.Output{Subject: "Change it"})

	d, _ := l.drive()
	if !asksFinal(&d) {
		t.Fatalf("no Land question: %+v", d)
	}

	ctx := hostCtx(t, r)
	in := laneInput(t, r, l.id)
	noErr(t, r.Ask(ctx, in, &d, ""))

	asks, err := r.t.Asks(ctx, l.id)
	noErr(t, err)

	if phone {
		_, err = r.t.AnswerTree(ctx, asks[0].ID, "Land", in.Tree)
	} else {
		_, err = r.t.Answer(ctx, asks[0].ID, "Land", "")
	}

	noErr(t, err)

	return l
}

// write gives the lane's file a text it did not have.
func (l *landLane) write(file string) {
	l.t.Helper()
	l.changes++
	put(l.t, filepath.Join(l.r.Worktree(l.id), file), fmt.Sprintf("lane %d\n", l.changes))
}

// end records a step that ended on the lane as it stands.
func (l *landLane) end(step, result string, out *tracker.Output) {
	l.t.Helper()

	_, tree, err := l.r.state(hostCtx(l.t, l.r), l.id)
	noErr(l.t, err)
	endRound(l.t, l.r, l.id, step, tracker.RolePatrol, result, tree, out)
}

// drive passes every step the flow launches until its next decision is another one or a code round.
func (l *landLane) drive() (d flow.Decision, ran []string) {
	l.t.Helper()

	for range 12 {
		_, tree, err := l.r.state(hostCtx(l.t, l.r), l.id)
		noErr(l.t, err)

		replay := l.replay
		replay.Tree = tree

		noErr(l.t, l.r.t.SetExtra(l.t.Context(), l.id, tracker.RolePatrol, func(x *tracker.Extra) { x.GateReplay = &replay }))

		d = flow.Next(laneInput(l.t, l.r, l.id))
		if d.Kind != flow.Launch || d.Step == tracker.StepCode {
			return d, ran
		}

		result := tracker.ResClean
		if d.Step == tracker.StepChecks {
			result = tracker.ResPassed
		}

		ran = append(ran, d.Step)
		l.end(d.Step, result, &tracker.Output{Quick: d.Quick})
	}

	l.t.Fatalf("no decision after %q", ran)

	return d, ran
}

// conflict lands an edit of docs/a.md on main and has a code round, rerun by actor when set, resolve the conflict and
// edit files.
func (l *landLane) conflict(actor string, files ...string) {
	l.t.Helper()
	l.changes++
	moveMain(l.t, l.root, "docs/a.md", fmt.Sprintf("main %d\n", l.changes))

	ctx := hostCtx(l.t, l.r)
	if err := l.r.refresh(ctx, l.id); err == nil {
		l.t.Fatal("main's edit did not conflict")
	}

	if actor != "" {
		noErr(l.t, l.r.t.Retry(ctx, l.id, actor, tracker.StepCode, "resolve it once more", 0))
	}

	for _, f := range append(files, "docs/a.md") {
		l.write(f)
	}

	left, err := l.r.resolveConflict(ctx, l.id)
	noErr(l.t, err)

	if len(left) != 0 {
		l.t.Fatalf("left %q", left)
	}

	l.end(tracker.StepCode, tracker.ResDone, &tracker.Output{Subject: "Change it", Conflict: []string{"docs/a.md"}})
}

// lands fails unless the issue lands on the one answer it has, with rounds among the steps before it.
func (l *landLane) lands(rounds ...string) {
	l.t.Helper()

	d, ran := l.drive()
	if d.Kind != flow.Land || slices.ContainsFunc(rounds, func(step string) bool { return !slices.Contains(ran, step) }) {
		l.t.Errorf("after %q: %+v, want %q and a land with no question", ran, d, rounds)
	}
}

// asksAgain fails unless the issue's next question gives the reasons of kinds.
func (l *landLane) asksAgain(kinds ...string) {
	l.t.Helper()

	d, ran := l.drive()
	if !asksFinal(&d) {
		l.t.Errorf("after %q: %+v, want the Land question", ran, d)

		return
	}

	for _, kind := range kinds {
		if !slices.ContainsFunc(d.Ask.Reasons, func(r flow.Reason) bool { return r.Kind == kind }) {
			l.t.Errorf("reasons %+v, want %s among them", d.Ask.Reasons, kind)
		}
	}
}

func TestLandSurvivesAConflictRetry(t *testing.T) {
	t.Parallel()

	resolved := func(phone bool) *landLane {
		l := answeredLane(t, phone, &tracker.GateReplay{Judged: 1})
		l.conflict("")
		l.conflict(tracker.RoleSteward)

		return l
	}

	resolved(false).lands(tracker.StepReview, tracker.StepDesign)
	resolved(true).asksAgain(flow.ReasonRisky)
}

func TestLandSurvivesAChecksFix(t *testing.T) {
	t.Parallel()

	done := func(l *landLane, findings ...contract.Finding) {
		l.write(pageFile)
		l.end(tracker.StepCode, tracker.ResDone, &tracker.Output{Subject: "Change it", Findings: findings})
	}

	for name, c := range map[string]struct {
		round func(l *landLane)
		asks  bool
	}{
		"full checks": {round: func(l *landLane) {
			l.end(tracker.StepChecks, tracker.ResFailed, &tracker.Output{})
			done(l)
		}},
		"quick checks, sent back once for a file outside the plan": {round: func(l *landLane) {
			l.end(tracker.StepChecks, tracker.ResFailed, &tracker.Output{Quick: true})
			done(l, contract.Finding{Severity: contract.SeverityBlocker, Check: contract.CheckPlan, Path: "docs/b.md", Text: "outside"})
			done(l)
		}},
		"a review's should": {asks: true, round: func(l *landLane) {
			l.end(tracker.StepReview, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{
				{Severity: contract.SeverityShould, Path: pageFile, Text: "rename it"}}})
			done(l)
		}},
		"checks red as main is": {asks: true, round: func(l *landLane) {
			l.end(tracker.StepChecks, tracker.ResFailed, &tracker.Output{MainRed: "abc"})
			done(l)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			l := answeredLane(t, false, &tracker.GateReplay{Judged: 1})
			c.round(l)

			if c.asks {
				l.asksAgain(flow.ReasonRisky)
			} else {
				l.lands(tracker.StepReview, tracker.StepDesign)
			}
		})
	}
}

func TestLandSurvivesARestamp(t *testing.T) {
	t.Parallel()

	drift := tracker.GateDrift{Command: "scripts/patrol issue drop 4", Was: "deny", Now: "allow"}
	worse := tracker.GateDrift{Command: "scripts/patrol reset", Was: "deny", Now: "allow"}

	for name, c := range map[string]struct {
		replay tracker.GateReplay
		asks   bool
	}{
		"the same drift by another build": {replay: tracker.GateReplay{Commit: "b2", Judged: 9, Skipped: 2, NewlyAllowed: []tracker.GateDrift{drift}}},
		"a new drift":                     {asks: true, replay: tracker.GateReplay{Judged: 9, NewlyAllowed: []tracker.GateDrift{drift, worse}}},
		"a failed replay":                 {asks: true, replay: tracker.GateReplay{Error: "build failed"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			l := answeredLane(t, false, &tracker.GateReplay{Commit: "b1", Judged: 7, NewlyAllowed: []tracker.GateDrift{drift}}, migrationsDir+oldStamp)
			l.replay = c.replay

			moveMain(t, l.root, migrationsDir+mainStamp, "-- main\n")
			l.conflict("")

			if got := laneMigrations(t, l.r.Worktree(l.id)); len(got) != 2 || slices.Contains(got, oldStamp) {
				t.Fatalf("migrations %q, want the lane's restamped", got)
			}

			if c.asks {
				l.asksAgain(flow.ReasonGateReplay)
			} else {
				l.lands()
			}
		})
	}
}

func TestLandAsksAgainOnAGuardedChange(t *testing.T) {
	t.Parallel()

	fix := func(l *landLane, out *tracker.Output) {
		out.Subject = "Change it"

		l.end(tracker.StepChecks, tracker.ResFailed, &tracker.Output{})
		l.end(tracker.StepCode, tracker.ResDone, out)
	}

	for name, c := range map[string]struct {
		round func(l *landLane)
		want  string
	}{
		"a risky file changed in a conflict": {want: flow.ReasonRisky, round: func(l *landLane) { l.conflict("", riskyFile) }},
		"a risky file changed before a second conflict": {want: flow.ReasonRisky, round: func(l *landLane) {
			l.conflict("", riskyFile)
			l.conflict("")
		}},
		"an approved file reverted by a checks fix": {want: flow.ReasonDropped, round: func(l *landLane) {
			noErr(l.t, os.Remove(filepath.Join(l.r.Worktree(l.id), riskyFile)))
			fix(l, &tracker.Output{})
		}},
		"a new risky file": {want: flow.ReasonRisky, round: func(l *landLane) {
			l.write("scripts/other")
			fix(l, &tracker.Output{})
		}},
		"a new reason": {want: flow.ReasonRemoved, round: func(l *landLane) {
			l.write(pageFile)
			fix(l, &tracker.Output{Removed: []string{"the old page"}})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			l := answeredLane(t, false, &tracker.GateReplay{Judged: 1})
			c.round(l)
			l.asksAgain(c.want)
		})
	}

	l := answeredLane(t, false, &tracker.GateReplay{Judged: 1})
	l.conflict("")

	in := laneInput(t, l.r, l.id)
	if !in.LandStands || !in.Carried {
		t.Fatalf("a resolved conflict: %+v", in.LandCover)
	}

	for name, change := range map[string]func(in *flow.Input){
		"a card rewritten after the answer": func(in *flow.Input) { in.CardAt = in.Asks[0].Answered + 1 },
		"an ask with no record":             func(in *flow.Input) { in.Asks[0].Land = nil },
		"an unreadable record":              func(in *flow.Input) { in.Asks[0].Land = []byte(`{"reasons":1}`) },
	} {
		changed := *in
		changed.Asks = slices.Clone(in.Asks)
		change(&changed)

		if got := l.r.approvedOf(t.Context(), &changed); got.LandStands || len(got.Approved) != 0 {
			t.Errorf("%s: %+v, want no Land that stands", name, got)
		}
	}

	l.conflict(tracker.AuthorUser)

	if in = laneInput(t, l.r, l.id); in.LandStands {
		t.Errorf("the user's own return to code: %+v, want no Land that stands", in.LandCover)
	}
}

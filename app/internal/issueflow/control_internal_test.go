package issueflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/flow"
	"patrol/internal/issueflow/checks"
	"patrol/internal/paths"
	"patrol/internal/queue"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func bodiesOf(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	cs, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	out := make([]string, 0, len(cs))
	for k := range cs {
		out = append(out, cs[k].Author+": "+cs[k].Body)
	}

	return out
}

func retriedOf(t *testing.T, r *Runner, id int64) []string {
	t.Helper()

	es, err := r.t.Feed(t.Context(), id, 0, 0)
	noErr(t, err)

	var out []string

	for k := range es {
		if es[k].Kind == tracker.EventRetried {
			out = append(out, string(es[k].Payload))
		}
	}

	return out
}

func wantBody(t *testing.T, r *Runner, id int64, want string) {
	t.Helper()

	if bodies := bodiesOf(t, r, id); !slices.Contains(bodies, want) {
		t.Errorf("conversation %q, want %q", bodies, want)
	}
}

func TestResetPartBackToPlan(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	before := takePart(t, r)
	st := openStepOf(t, r, before.ID, tracker.StepCode, tracker.RoleCoder)

	noErr(t, r.ResetItem(ctx, before.ID, tracker.KindPart, "the scope changed"))

	steps, err := r.t.Steps(ctx, before.ID, 0)
	noErr(t, err)

	if last := steps[len(steps)-1]; last.ID != st.ID || last.Result != tracker.ResStopped {
		t.Errorf("last step %+v, want the code step stopped", last)
	}

	if !slices.Contains(f.stops, SessionName(&st)) {
		t.Errorf("stopped sessions %v, want %s", f.stops, SessionName(&st))
	}

	got := retriedOf(t, r, before.ID)
	if len(got) == 0 || !strings.Contains(got[len(got)-1], `"step":"plan"`) || !strings.Contains(got[len(got)-1], "the scope changed") {
		t.Errorf("retried events %q, want plan with the note", got)
	}

	wantBody(t, r, before.ID, "user: the scope changed")
	wantBody(t, r, before.ID, "patrol: The user reset it to the plan step.")

	after, err := r.t.Get(ctx, before.ID)
	noErr(t, err)

	if after.State != tracker.StateWorking || after.Branch != before.Branch || after.MR != before.MR {
		t.Errorf("part %s on %q (MR %q), want working on %q (MR %q)", after.State, after.Branch, after.MR, before.Branch, before.MR)
	}
}

func TestResetIssueAskingBackToGroom(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id := queuedIssue(t, r, "asks")
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	st := openStepOf(t, r, id, tracker.StepCode, tracker.RoleCoder)
	_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone})
	noErr(t, err)
	_, err = r.t.AskUser(ctx, &tracker.Ask{Item: id, Step: st.ID, Question: "land?", Options: []tracker.Option{{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErr(t, err)

	if rerr := r.ResetItem(ctx, id, tracker.KindIssue, " "); !errors.Is(rerr, tracker.ErrState) {
		t.Fatalf("reset with no comment: %v, want refused", rerr)
	}

	noErr(t, r.ResetItem(ctx, id, tracker.KindIssue, "the scope changed"))
	wantState(t, r, id, tracker.StateWorking)

	asks, err := r.t.Asks(ctx, id)
	noErr(t, err)

	if len(asks) != 1 || asks[0].Answered == 0 {
		t.Errorf("asks %+v, want the open one closed", asks)
	}

	if got := retriedOf(t, r, id); len(got) == 0 || !strings.Contains(got[len(got)-1], `"step":"groom"`) {
		t.Errorf("retried events %q, want groom", got)
	}
}

func TestResetReviewBackToReview(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, _, err := r.t.UpsertReview(ctx, &tracker.MRReview{MR: testMR, Repo: partRepo, Branch: "feat", Title: "feat", Author: "ann", Head: "abc"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	noErr(t, r.ResetItem(ctx, id, tracker.KindReview, "look at the tests"))

	if got := retriedOf(t, r, id); len(got) == 0 || !strings.Contains(got[len(got)-1], `"step":"review"`) {
		t.Errorf("retried events %q, want review", got)
	}

	wantBody(t, r, id, "user: look at the tests")
}

func TestResetRefusesSettledOrPatrolStep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	settled := queuedIssue(t, r, "settled")
	noErr(t, r.t.SetState(ctx, settled, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	if err := r.ResetItem(ctx, settled, tracker.KindIssue, "why"); !errors.Is(err, tracker.ErrState) {
		t.Errorf("reset of a settled issue: %v, want refused", err)
	}

	if err := r.ResetItem(ctx, settled, tracker.KindPart, ""); !errors.Is(err, tracker.ErrState) {
		t.Errorf("reset of an issue as a part: %v, want refused", err)
	}

	part := takePart(t, r)
	openStepOf(t, r, part.ID, tracker.StepShip, tracker.RolePatrol)

	if err := r.ResetItem(ctx, part.ID, tracker.KindPart, ""); !errors.Is(err, ErrFlight) {
		t.Errorf("reset during ship: %v, want ErrFlight", err)
	}
}

func TestResetRefusesMergedPart(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	part := takePart(t, r)
	noErr(t, r.t.SetMerged(ctx, part.ID, tracker.RolePatrol, "abc123"))

	if err := r.ResetItem(ctx, part.ID, tracker.KindPart, ""); !errors.Is(err, tracker.ErrState) {
		t.Errorf("reset of a part whose MR merged: %v, want refused", err)
	}
}

func TestStopItemNote(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	part := takePart(t, r)
	openStepOf(t, r, part.ID, tracker.StepCode, tracker.RoleCoder)

	noErr(t, r.StopItem(ctx, part.ID, " the step hangs "))
	wantBody(t, r, part.ID, "patrol: The user stopped the code step: the step hangs")

	issue := queuedIssue(t, r, "queued")
	noErr(t, r.StopIssue(ctx, issue, "wait for the fix"))
	wantBody(t, r, issue, "patrol: The user stopped it: wait for the fix")

	quiet := queuedIssue(t, r, "quiet")
	noErr(t, r.StopIssue(ctx, quiet, ""))

	if bodies := bodiesOf(t, r, quiet); slices.ContainsFunc(bodies, func(b string) bool { return strings.Contains(b, "The user stopped") }) {
		t.Errorf("conversation %q, want no stop note without a text", bodies)
	}
}

func TestRetryItemNote(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	part := takePart(t, r)

	noErr(t, r.RetryItem(ctx, part.ID, tracker.KindPart, tracker.StepCode, "use the new API"))
	wantBody(t, r, part.ID, "user: use the new API")

	if got := retriedOf(t, r, part.ID); len(got) == 0 || !strings.Contains(got[len(got)-1], "use the new API") {
		t.Errorf("retried events %q, want the note", got)
	}

	review, _, err := r.t.UpsertReview(ctx, &tracker.MRReview{MR: testMR, Repo: partRepo, Branch: "feat", Title: "feat", Author: "ann", Head: "abc"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, review, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.RetryItem(ctx, review, tracker.KindReview, tracker.StepPost, "post again"))
	wantBody(t, r, review, "user: post again")
}

func queuedIssue(t *testing.T, r *Runner, title string, mainRed ...string) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title,
		MainRed: mainRed})
	noErr(t, err)
	noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, groomed("docs/a.md").Groom))

	return id
}

func TestStaleLeaderMoveAfterRetry(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	tells := told(r)

	lost := func(title string) (int64, *flow.Input, flow.Decision) {
		t.Helper()

		id := queuedIssue(t, r, title)
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

		for range 2 {
			st := openStepOf(t, r, id, tracker.StepCode, tracker.RoleCoder)
			_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResLost})
			noErr(t, err)
		}

		i, err := r.t.Get(ctx, id)
		noErr(t, err)
		in, err := r.inputWith(ctx, &i, nil)
		noErr(t, err)

		d := flow.Next(in)
		if d.Kind != flow.Leader {
			t.Fatalf("decision %+v, want the leader's", d)
		}

		return id, in, d
	}

	id, in, d := lost("retried")
	noErr(t, r.t.Retry(ctx, id, tracker.AuthorUser, tracker.StepCode, "", 0))
	r.LeaderMove(ctx, in, &d)

	if _, held := r.Held()[id]; held || len(*tells) != 0 || len(problems(t, r, id)) != 0 {
		t.Errorf("stale move: held %v, told %q, problems %q", r.Held(), *tells, problems(t, r, id))
	}

	id, in, d = lost("not retried")
	r.LeaderMove(ctx, in, &d)

	if _, held := r.Held()[id]; !held || len(*tells) != 1 {
		t.Errorf("current move: held %v, told %q", r.Held(), *tells)
	}
}

func TestStopItemSetsRunStop(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	asking := queuedIssue(t, r, "asks")
	noErr(t, r.t.SetState(ctx, asking, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	st := openStepOf(t, r, asking, tracker.StepCode, tracker.RoleCoder)
	_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone})
	noErr(t, err)
	_, err = r.t.AskUser(ctx, &tracker.Ask{Item: asking, Step: st.ID, Question: "land?", Options: []tracker.Option{{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErr(t, err)

	noErr(t, r.StopIssue(ctx, asking, ""))
	wantState(t, r, asking, tracker.StateWorking)
	wantRun(t, r, asking, tracker.RunStop)

	asks, err := r.t.Asks(ctx, asking)
	noErr(t, err)

	if len(asks) != 1 || asks[0].Answered == 0 {
		t.Errorf("asks %+v, want the open one closed", asks)
	}

	queued := queuedIssue(t, r, "queued")
	noErr(t, r.StopIssue(ctx, queued, ""))
	wantState(t, r, queued, tracker.StateGroomed)
	wantRun(t, r, queued, tracker.RunStop)

	t.Run("a stopped groomed issue stays out of the intake", groomedStopStaysOut)
	t.Run("a stopped issue with no step running frees its slot", stoppedIssueFreesSlot)
}

func wantRun(t *testing.T, r *Runner, id int64, want tracker.Run) {
	t.Helper()

	if i, err := r.t.Get(t.Context(), id); err != nil || i.Run != want {
		t.Errorf("#%d run %q (%v), want %q", id, i.Run, err, want)
	}
}

func TestQueueSkipsStoppedAndHonoursLevel(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	a, b, c := queuedIssue(t, r, "a"), queuedIssue(t, r, "b"), queuedIssue(t, r, "c")
	noErr(t, r.LevelIssue(ctx, c, tracker.AuthorUser, "high", ""))
	noErr(t, r.t.SetRun(ctx, a, tracker.AuthorUser, tracker.RunStop))

	list, err := r.t.List(ctx, openItems())
	noErr(t, err)

	if got := r.QueueOrder(ctx, r.t, list); !slices.Equal(got, []int64{c, b}) {
		t.Errorf("queue %v, want %v", got, []int64{c, b})
	}

	// The level needs no Ahead read: a store whose read fails keeps the level order.
	closed, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "closed.db")})
	noErr(t, err)
	noErr(t, closed.Close())

	if got := r.QueueOrder(ctx, tracker.New(closed), list); !slices.Equal(got, []int64{c, b}) {
		t.Errorf("queue by a failing store %v, want %v", got, []int64{c, b})
	}

	ticks(t, r, 1)
	wantState(t, r, c, tracker.StateWorking)
	wantState(t, r, a, tracker.StateGroomed)
}

func TestSkipIssueReview(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id := queuedIssue(t, r, "skip")

	if err := r.SkipIssueStep(ctx, id, tracker.StepChecks, "no"); !errors.Is(err, tracker.ErrState) {
		t.Errorf("skip of checks: %v, want refused", err)
	}

	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	st := openStepOf(t, r, id, tracker.StepReview, tracker.RoleReviewer)
	noErr(t, r.SkipIssueStep(ctx, id, tracker.StepReview, "reviewed by hand"))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if i.Shape.Review != tracker.ReviewNone || i.Extra.Skips[tracker.StepReview] == "" {
		t.Errorf("shape %+v skips %v, want review off and the reason kept", i.Shape, i.Extra.Skips)
	}

	steps, err := r.t.Steps(ctx, id, 0)
	noErr(t, err)

	if k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == st.ID }); k < 0 || steps[k].Result != tracker.ResSkipped {
		t.Errorf("steps %+v, want the review ended skipped", steps)
	}
}

func TestRetryItemReshipsWithStoredReviewer(t *testing.T) {
	t.Parallel()

	r, _, ff, id, _ := shipAsk(t, false, false)
	ctx := t.Context()

	before, err := r.t.Get(ctx, id)
	noErr(t, err)

	if before.Extra.Reviewer == "" {
		t.Fatal("the part has no stored reviewer")
	}

	answerShip(t, r, id)

	failed := openStepOf(t, r, id, tracker.StepShip, tracker.RolePatrol)
	_, err = r.t.EndStep(ctx, failed.ID, &tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Report: "push refused"}})
	noErr(t, err)

	asks, err := r.t.Asks(ctx, id)
	noErr(t, err)

	noErr(t, r.RetryItem(ctx, id, tracker.KindPart, tracker.StepShip, ""))
	ticks(t, r, 2)
	r.flights.Wait()

	if s := shipSteps(t, r, id); len(s) != 2 || s[1].Result != tracker.ResPushed {
		t.Fatalf("ship steps %+v, want the failed one and a pushed rerun", s)
	}

	if !slices.Contains(ff.calls, "push") {
		t.Errorf("forge calls %v, want the rerun to push", ff.calls)
	}

	after, err := r.t.Get(ctx, id)
	noErr(t, err)

	if after.Extra.Reviewer != before.Extra.Reviewer {
		t.Errorf("reviewer %q after the retry, want %q kept", after.Extra.Reviewer, before.Extra.Reviewer)
	}

	if now, aerr := r.t.Asks(ctx, id); aerr != nil || len(now) != len(asks) {
		t.Errorf("asks %d after the retry (%v), want the %d it had", len(now), aerr, len(asks))
	}
}

func TestRetryItemRefusesWrongKindOrStep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	issue := queuedIssue(t, r, "retry")
	noErr(t, r.t.SetState(ctx, issue, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	review, _, err := r.t.UpsertReview(ctx, &tracker.MRReview{MR: testMR, Repo: partRepo, Branch: "feat", Title: "feat", Author: "ann", Head: "abc"})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, review, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	for _, c := range []struct {
		name string
		id   int64
		kind tracker.Kind
		step string
		want error
	}{
		{"a part command on an issue", issue, tracker.KindPart, tracker.StepCode, tracker.ErrState},
		{"an issue command on a review", review, tracker.KindIssue, tracker.StepReview, tracker.ErrState},
		{"ship on a review", review, tracker.KindReview, tracker.StepShip, tracker.ErrInvalid},
		{"post on an issue", issue, tracker.KindIssue, tracker.StepPost, tracker.ErrInvalid},
		{"an unknown step", review, tracker.KindReview, "deploy", tracker.ErrInvalid},
		{"no item", 999, tracker.KindPart, tracker.StepShip, tracker.ErrNoItem},
	} {
		if err = r.RetryItem(ctx, c.id, c.kind, c.step, ""); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}

	noErr(t, r.RetryItem(ctx, review, tracker.KindReview, tracker.StepPost, ""))
	noErr(t, r.RetryItem(ctx, issue, tracker.KindIssue, tracker.StepCode, ""))
}

func TestCloseEndsRunningChecks(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.checks.Exec = r.checks.RunArgv
	r.Running().Levels = queue.Default()
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Commands: 1}
	ctx := t.Context()
	dir := t.TempDir()

	fly := func(title string, argv []string) int64 {
		id := queuedIssue(t, r, title)
		item, err := r.t.Get(ctx, id)
		noErr(t, err)
		noErr(t, r.Take(ctx, &item))
		item, err = r.t.Get(ctx, id)
		noErr(t, err)

		r.mu.Lock()
		defer r.mu.Unlock()

		noErr(t, r.FlyFor(ctx, &item, tracker.StepChecks, 0, func(wctx context.Context, _ int64) tracker.End {
			return r.checks.Lane(wctx, &item, dir, []checks.Cmd{{Argv: argv}}, time.Minute)
		}, nil, nil))

		return id
	}

	first := filepath.Join(dir, "first")
	running := fly("running", sleeper(first))
	pids := sleeperPids(t, first)

	second := filepath.Join(dir, "second")
	waiting := fly("waiting", sleeper(second))

	noErr(t, r.Close(ctx, waiting, ""))
	noErr(t, r.Close(ctx, running, ""))

	r.flights.Wait()
	requireGone(t, pids)

	if _, err := os.Stat(second); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the waiting command ran: %v", err)
	}

	item, err := r.t.Get(ctx, running)
	noErr(t, err)

	end := r.checks.Lane(ctx, &item, dir, []checks.Cmd{{Argv: []string{"true"}}}, time.Minute)
	if end.Result != tracker.ResPassed {
		t.Errorf("a command after the closed ones ended %s %q, want the place free", end.Result, end.Output.Report)
	}
}

func TestRetryIssueRefusesWaiting(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id := queuedIssue(t, r, "retry")
	noErr(t, r.StopIssue(ctx, id, ""))

	if err := r.RetryIssue(ctx, id, tracker.StepCode, ""); !errors.Is(err, tracker.ErrState) {
		t.Errorf("retry of a stopped issue's code: %v, want refused", err)
	}

	if err := r.RetryIssue(ctx, id, "deploy", ""); !errors.Is(err, tracker.ErrInvalid) {
		t.Errorf("retry of an unknown step: %v, want invalid", err)
	}
}

package area

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func areaRuns(t *testing.T) *Runs {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	return &Runs{DB: db, Now: time.Now}
}

func TestRunClaimsWhatItTakesAndIsOnePerArea(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	m1, err := r.Say(ctx, "guard", "user", "is the gate fine?")
	if err != nil {
		t.Fatal(err)
	}

	if _, err = r.Start(ctx, "guard", KindMessage, "abc", []int64{m1}); err != nil {
		t.Fatal(err)
	}

	if _, err = r.Start(ctx, "guard", KindDeep, "abc", nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second open run: %v", err)
	}

	if q, qerr := r.Messages(ctx, "guard", 10, true); qerr != nil || len(q) != 0 {
		t.Fatalf("a taken message is still queued: %+v %v", q, qerr)
	}

	if _, ok, lerr := r.LastDeep(ctx, "guard"); lerr != nil || ok {
		t.Fatalf("an open message run counted as a deep pass: %v", lerr)
	}
}

func TestActionSchemaForemanTeamReview(t *testing.T) {
	t.Parallel()

	steps := func(agent string) []string {
		props, _ := actionSchema(agent, nil)[jProps].(map[string]any)
		step, _ := props["step"].(map[string]any)
		got, _ := step[jEnum].([]string)

		return got
	}

	if !slices.Contains(steps(leader.Foreman), tracker.StepTeamReview) {
		t.Errorf("the foreman's steps %v lack team-review", steps(leader.Foreman))
	}

	if slices.Contains(steps(leader.Inspector), tracker.StepTeamReview) {
		t.Errorf("the inspector's steps %v hold team-review", steps(leader.Inspector))
	}
}

func TestActionSchemaFilesStewardOnly(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{leader.Steward, leader.Foreman, leader.Inspector} {
		props, _ := actionSchema(agent, nil)[jProps].(map[string]any)
		if _, ok := props["files"]; ok != (agent == leader.Steward) {
			t.Errorf("%s offers files: %v", agent, ok)
		}
	}
}

func TestRunItem(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	run, err := r.Start(ctx, "designer", KindChat, "abc", nil)
	if err != nil {
		t.Fatal(err)
	}

	wantItem := func(want int64) {
		t.Helper()

		open, oerr := r.Open(ctx)
		of, ferr := r.Of(ctx, "designer", 1)

		if oerr != nil || ferr != nil || len(open) != 1 || len(of) != 1 || open[0].Item != want || of[0].Item != want {
			t.Fatalf("open runs %+v (%v), runs of designer %+v (%v), want item %d", open, oerr, of, ferr, want)
		}
	}

	wantItem(0)

	if err = r.SetItem(ctx, run.ID, 592); err != nil {
		t.Fatal(err)
	}

	wantItem(592)
}

func TestChatRunIsOnePerAreaInEitherOrder(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	if _, err := r.Start(ctx, "guard", KindChat, "abc", nil); err != nil {
		t.Fatal(err)
	}

	for _, kind := range []string{KindMessage, KindDeep, KindCall, KindChat} {
		if _, err := r.Start(ctx, "guard", kind, "abc", nil); !errors.Is(err, ErrBusy) {
			t.Errorf("%s beside an open chat run: %v", kind, err)
		}
	}

	if _, err := r.Start(ctx, "keeper", KindDeep, "abc", nil); err != nil {
		t.Errorf("another area's run beside the chat: %v", err)
	}

	if _, err := r.Start(ctx, "scout", KindMessage, "abc", nil); err != nil {
		t.Fatal(err)
	}

	if _, err := r.Start(ctx, "scout", KindChat, "abc", nil); !errors.Is(err, ErrBusy) {
		t.Errorf("a chat beside an open message run: %v", err)
	}
}

func TestSetReportKeepsTheTextInTheOpenRun(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	run, err := r.Start(ctx, "guard", KindChat, "abc", nil)
	if err != nil {
		t.Fatal(err)
	}

	if err = r.SetReport(ctx, run.ID, "agreed to drop the old plan"); err != nil {
		t.Fatal(err)
	}

	open, err := r.Open(ctx)
	if err != nil || len(open) != 1 {
		t.Fatalf("open runs %+v, %v", open, err)
	}

	if got := open[0].Output; got.Result != ResAnswer || got.Report != "agreed to drop the old plan" {
		t.Errorf("stored output %+v", got)
	}

	run.Output, run.Result = open[0].Output, open[0].Output.Result
	if err = r.End(ctx, &run); err != nil {
		t.Fatal(err)
	}

	if err = r.SetReport(ctx, run.ID, "late"); !errors.Is(err, ErrNoOpenRun) {
		t.Errorf("a report on an ended run: %v", err)
	}

	if err = r.SetReport(ctx, run.ID+1, "none"); !errors.Is(err, ErrNoOpenRun) {
		t.Errorf("a report on a missing run: %v", err)
	}

	list, err := r.Of(ctx, "guard", 1)
	if err != nil || len(list) != 1 || list[0].Kind != KindChat || list[0].Output.Report != "agreed to drop the old plan" {
		t.Errorf("ended run %+v, %v", list, err)
	}
}

func TestReleaseGivesAFailedRunsMessagesBackOnce(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	id := say(t, r, "guard", "is the gate fine?")

	_, again := failMessageRun(t, r, id)
	if len(again) != 0 || !slices.Equal(queuedIDs(t, r), []int64{id}) {
		t.Fatalf("first failure: released %+v, queued %v", again, queuedIDs(t, r))
	}

	run, gone := failMessageRun(t, r, id)
	if len(gone) != 1 || gone[0].ID != id || gone[0].Body != "is the gate fine?" || len(queuedIDs(t, r)) != 0 {
		t.Fatalf("second failure: released %+v, queued %v", gone, queuedIDs(t, r))
	}

	if all, err := r.Messages(ctx, "guard", 10, false); err != nil || len(all) != 1 || all[0].Run != run.ID {
		t.Fatalf("message after the second failure: %+v %v", all, err)
	}
}

// deliveryState is the row's transport, followed by " answered" once a run answered it, its attempts and the run holding it.
func deliveryState(t *testing.T, r *Runs, id int64) (state string, attempts int, run int64) {
	t.Helper()

	err := r.DB.QueryRowContext(t.Context(), `SELECT transport || CASE WHEN answered_at > 0 THEN ' answered' ELSE '' END, attempts,
		coalesce(taken_by_run, 0) FROM delivery WHERE id = ?`, id).
		Scan(&state, &attempts, &run)
	if err != nil {
		t.Fatal(err)
	}

	return state, attempts, run
}

func TestClaimAndReleaseStates(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	id := say(t, r, "guard", "is the gate fine?")

	if state, attempts, _ := deliveryState(t, r, id); state != "queued" || attempts != 0 {
		t.Fatalf("sent: %s, %d attempts", state, attempts)
	}

	failMessageRun(t, r, id)

	if state, attempts, taken := deliveryState(t, r, id); state != "queued" || attempts != 1 || taken != 0 {
		t.Fatalf("first failure: %s, %d attempts, run %d; want queued, 1, none", state, attempts, taken)
	}

	run, left := failMessageRun(t, r, id)
	if len(left) != 1 {
		t.Fatalf("second failure returned %+v", left)
	}

	if state, attempts, taken := deliveryState(t, r, id); state != "failed" || attempts != 1 || taken != run.ID {
		t.Fatalf("second failure: %s, %d attempts, run %d; want failed, 1, %d", state, attempts, taken, run.ID)
	}

	var why string
	if err := r.DB.QueryRowContext(t.Context(), `SELECT last_error FROM delivery WHERE id = ?`, id).Scan(&why); err != nil ||
		why != fmt.Sprintf("run %d ended %s", run.ID, EndLost) {
		t.Errorf("last_error %q, %v", why, err)
	}
}

func TestSettleKeepsUnnamedMessage(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	named, other := say(t, r, "guard", "a"), say(t, r, "guard", "b")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{named, other})
	if err != nil {
		t.Fatal(err)
	}

	run.Result, run.Output.Replies = ResAnswer, answers(named)
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 0 {
		t.Fatal(errs)
	}

	failed, err := r.Settle(ctx, &run)
	if err != nil || len(failed) != 0 {
		t.Fatalf("first settle failed %+v, %v", failed, err)
	}

	if state, attempts, taken := deliveryState(t, r, other); state != "queued" || attempts != 1 || taken != 0 {
		t.Errorf("unnamed message is %s, %d attempts, run %d; want queued, 1, none", state, attempts, taken)
	}

	if state, _, _ := deliveryState(t, r, named); state != "read answered" {
		t.Errorf("named message is %s, want read answered", state)
	}

	if err = r.End(ctx, &run); err != nil {
		t.Fatal(err)
	}

	second, err := r.Start(ctx, "guard", KindMessage, "", []int64{other})
	if err != nil {
		t.Fatal(err)
	}

	second.Result = ResAnswer

	failed, err = r.Settle(ctx, &second)
	if err != nil || len(failed) != 1 || failed[0].ID != other {
		t.Fatalf("second settle failed %+v, %v; want message %d", failed, err, other)
	}

	if state, _, _ := deliveryState(t, r, other); state != "failed" {
		t.Errorf("twice unnamed message is %s, want failed", state)
	}
}

func TestSettleRequeuesPatrolMessageOfCleanRun(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	id := seedDelivery(t, r, message(bus.SubscriberPatrol, bus.TransportQueued, 1), 0)

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{id})
	if err != nil {
		t.Fatal(err)
	}

	run.Result = ResClean

	if failed, serr := r.Settle(ctx, &run); serr != nil || len(failed) != 0 {
		t.Fatalf("settle failed %+v, %v", failed, serr)
	}

	if state, attempts, _ := deliveryState(t, r, id); state != "queued" || attempts != 1 {
		t.Errorf("patrol message is %s, %d attempts; want queued, 1", state, attempts)
	}
}

func TestSettleMarkOneLeaveOne(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	marked, err := r.Say(ctx, "guard", bus.SubscriberPatrol, "a")
	if err != nil {
		t.Fatal(err)
	}

	left := say(t, r, "guard", "b")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{marked, left})
	if err != nil {
		t.Fatal(err)
	}

	run.Result, run.Output.Replies = ResClean, map[string]Reply{key(marked): {Verdict: bus.VerdictRead}}
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 0 {
		t.Fatal(errs)
	}

	if _, err = r.Settle(ctx, &run); err != nil {
		t.Fatal(err)
	}

	if state, attempts, _ := deliveryState(t, r, marked); state != "read" || attempts != 0 {
		t.Errorf("marked message is %s, %d attempts; want read, 0", state, attempts)
	}

	if state, attempts, _ := deliveryState(t, r, left); state != "queued" || attempts != 1 {
		t.Errorf("left message is %s, %d attempts; want queued, 1", state, attempts)
	}

	if replies := sentReplies(t, r); len(replies) != 0 {
		t.Errorf("read sent replies %+v; want none", replies)
	}
}

func TestAnsweredMarksOnlyTheRunsNamedMessages(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	named, other, elsewhere := say(t, r, "guard", "a"), say(t, r, "guard", "b"), say(t, r, "keeper", "c")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{named, other})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = r.Start(ctx, "keeper", KindMessage, "", []int64{elsewhere}); err != nil {
		t.Fatal(err)
	}

	run.Output.Replies = answers(named, elsewhere)
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 0 {
		t.Fatal(errs)
	}

	for id, want := range map[int64]string{named: "read answered", other: "delivered", elsewhere: "delivered"} {
		if state, _, _ := deliveryState(t, r, id); state != want {
			t.Errorf("message %d is %s, want %s", id, state, want)
		}
	}
}

type sentReply struct {
	transport, sender, recipient, body string
	replyTo, aboutRun                  int64
}

func sentReplies(t *testing.T, r *Runs) []sentReply {
	t.Helper()

	rows, err := r.DB.QueryContext(t.Context(), `SELECT transport, sender, recipient, body, reply_to, about_run
		FROM delivery WHERE kind = 'reply' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	var out []sentReply

	for rows.Next() {
		var x sentReply
		if err = rows.Scan(&x.transport, &x.sender, &x.recipient, &x.body, &x.replyTo, &x.aboutRun); err != nil {
			t.Fatal(err)
		}

		out = append(out, x)
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	return out
}

func TestAnsweredSendsReplies(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	first, err := r.Say(ctx, "guard", "keeper", "is the gate fine?")
	if err != nil {
		t.Fatal(err)
	}

	second := say(t, r, "guard", "and the lock?")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{first, second})
	if err != nil {
		t.Fatal(err)
	}

	run.Output.Replies = map[string]Reply{key(first): {Verdict: bus.VerdictAnswered, Text: "the gate is fine"}}
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 0 {
		t.Fatal(errs)
	}

	want := []sentReply{{"read", "guard", "keeper", "the gate is fine", first, run.ID}}
	if got := sentReplies(t, r); !slices.Equal(got, want) {
		t.Errorf("replies %+v, want %+v", got, want)
	}

	if state, _, _ := deliveryState(t, r, second); state != "delivered" {
		t.Errorf("message without a reply is %s, want delivered", state)
	}
}

func TestAnsweredStoresBlocks(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	id := say(t, r, "guard", "is the gate fine?")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{id})
	if err != nil {
		t.Fatal(err)
	}

	run.Output.Replies = map[string]Reply{key(id): {Verdict: bus.VerdictAnswered, Answer: &bus.Answer{Text: "fine"},
		Refs: []bus.Ref{{Kind: bus.RefItem, ID: "12"}}, Facts: bus.Facts{"a": "b"}}}
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 0 {
		t.Fatal(errs)
	}

	if got := run.Output.ReplyText(id); got != "fine" {
		t.Errorf("reply text of an answer.text reply %q, want fine", got)
	}

	var refs, facts string
	if err = r.DB.QueryRowContext(ctx, `SELECT blocks -> '$.refs[0].id', blocks -> '$.facts.a' FROM delivery WHERE kind = 'reply'`).
		Scan(&refs, &facts); err != nil {
		t.Fatal(err)
	}

	if refs != `"12"` || facts != `"b"` {
		t.Errorf("reply blocks: ref %s, fact %s; want 12 and b", refs, facts)
	}
}

func TestAnsweredSkipsUnfitReply(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	id := say(t, r, "guard", "is the gate fine?")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{id})
	if err != nil {
		t.Fatal(err)
	}

	run.Output.Replies = map[string]Reply{key(id): {Verdict: bus.VerdictRead}}
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 1 || !errors.Is(errs[0], bus.ErrVerdict) {
		t.Fatalf("answered errors %v; want the refused read", errs)
	}

	if state, _, _ := deliveryState(t, r, id); state != "delivered" {
		t.Errorf("message with an unfit reply is %s, want delivered", state)
	}
}

func TestAnsweredSkipsUntaken(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	taken, elsewhere := say(t, r, "guard", "a"), say(t, r, "keeper", "c")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{taken})
	if err != nil {
		t.Fatal(err)
	}

	run.Output.Replies = answers(elsewhere)
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 0 {
		t.Fatal(errs)
	}

	if got := sentReplies(t, r); len(got) != 0 {
		t.Errorf("replies %+v, want none", got)
	}

	if state, _, _ := deliveryState(t, r, elsewhere); state != "queued" {
		t.Errorf("untaken message is %s, want queued", state)
	}
}

func TestReplyShowsInSenderMessages(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	id, err := r.Say(ctx, "guard", "keeper", "is the gate fine?")
	if err != nil {
		t.Fatal(err)
	}

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{id})
	if err != nil {
		t.Fatal(err)
	}

	run.Output.Replies = map[string]Reply{key(id): {Verdict: bus.VerdictAnswered, Text: "fine"}}
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 0 {
		t.Fatal(errs)
	}

	all, err := r.Messages(ctx, "keeper", 10, false)
	if err != nil || len(all) != 1 || all[0].Body != "fine" || all[0].Author != "guard" {
		t.Fatalf("keeper's messages %+v, %v", all, err)
	}

	if queued, qerr := r.Messages(ctx, "keeper", 10, true); qerr != nil || len(queued) != 0 {
		t.Errorf("keeper's queued messages %+v, %v", queued, qerr)
	}
}

func TestAnsweredSkipsReadOnly(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	origin := say(t, r, "keeper", "is the gate fine?")

	asked, err := r.Say(ctx, "guard", "keeper", "and the lock?")
	if err != nil {
		t.Fatal(err)
	}

	ack, err := bus.Reply(ctx, r.DB, &bus.ReplyRow{At: 1, Channel: bus.ChannelRun, From: "keeper", To: "guard", Body: "the gate is fine",
		ReplyTo: origin, Transport: bus.TransportDelivered})
	if err != nil {
		t.Fatal(err)
	}

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{asked})
	if err != nil {
		t.Fatal(err)
	}

	taken, err := r.Taken(ctx, run.ID)
	if err != nil || len(taken) != 2 || taken[0].ID != asked || taken[0].ReadsOnly() || taken[1].ID != ack || !taken[1].ReadsOnly() {
		t.Fatalf("taken %+v, %v; want the message to answer and the ack reply to read", taken, err)
	}

	route := func(to string) (string, error) {
		if to != "keeper" {
			return noRoute(to)
		}

		return bus.ChannelRun, nil
	}

	run.Result, run.Output.Replies = ResAnswer, answers(asked, ack)
	if errs := r.Answered(ctx, &run, route); len(errs) != 0 {
		t.Fatal(errs)
	}

	want := []sentReply{{"delivered", "keeper", "guard", "the gate is fine", origin, 0}, {"delivered", "guard", "keeper", "fine", asked, run.ID}}
	if got := sentReplies(t, r); !slices.Equal(got, want) {
		t.Errorf("replies %+v, want %+v; none to the ack", got, want)
	}

	if failed, serr := r.Settle(ctx, &run); serr != nil || len(failed) != 0 {
		t.Fatalf("settle failed %+v, %v", failed, serr)
	}

	if state, attempts, _ := deliveryState(t, r, ack); state != "read" || attempts != 0 {
		t.Errorf("ack reply is %s with %d attempts, want read with none", state, attempts)
	}
}

func key(id int64) string { return strconv.FormatInt(id, 10) }

// answers is an answered reply to each of ids.
func answers(ids ...int64) map[string]Reply {
	out := map[string]Reply{}
	for _, id := range ids {
		out[key(id)] = Reply{Verdict: bus.VerdictAnswered, Text: "fine"}
	}

	return out
}

var errNoRoute = errors.New("no route")

func noRoute(to string) (string, error) { return "", fmt.Errorf("%w to %s", errNoRoute, to) }

func TestAnsweredMissingReplyRequeues(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	named, other := say(t, r, "guard", "a"), say(t, r, "guard", "b")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{named, other})
	if err != nil {
		t.Fatal(err)
	}

	run.Result, run.Output.Replies = ResAnswer, answers(named)
	if errs := r.Answered(ctx, &run, noRoute); len(errs) != 0 {
		t.Fatal(errs)
	}

	if state, _, _ := deliveryState(t, r, named); state != "read answered" {
		t.Errorf("replied message is %s, want read answered", state)
	}

	if failed, serr := r.Settle(ctx, &run); serr != nil || len(failed) != 0 {
		t.Fatalf("first settle failed %+v, %v", failed, serr)
	}

	if state, attempts, taken := deliveryState(t, r, other); state != "queued" || attempts != 1 || taken != 0 {
		t.Errorf("unreplied message is %s, %d attempts, run %d; want queued, 1, none", state, attempts, taken)
	}

	if err = r.End(ctx, &run); err != nil {
		t.Fatal(err)
	}

	second, err := r.Start(ctx, "guard", KindMessage, "", []int64{other})
	if err != nil {
		t.Fatal(err)
	}

	second.Result = ResAnswer

	failed, err := r.Settle(ctx, &second)
	if err != nil || len(failed) != 1 || failed[0].ID != other {
		t.Fatalf("second settle failed %+v, %v; want message %d", failed, err, other)
	}

	var reason string
	if err = r.DB.QueryRowContext(ctx, `SELECT transport || ' ' || reason FROM delivery WHERE id = ?`, other).Scan(&reason); err != nil ||
		reason != "failed unanswered" {
		t.Errorf("twice unreplied message is %q, %v; want failed unanswered", reason, err)
	}
}

func TestAnsweredForwards(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	forwarded, skipped := say(t, r, "guard", "gate"), say(t, r, "guard", "lock")

	run, err := r.Start(ctx, "guard", KindMessage, "", []int64{forwarded, skipped})
	if err != nil {
		t.Fatal(err)
	}

	run.Output.Replies = map[string]Reply{
		key(forwarded): {Verdict: bus.VerdictForwarded, Text: "yours", To: "keeper"},
		key(skipped):   {Verdict: bus.VerdictForwarded, Text: "yours", To: "nobody"},
	}

	route := func(to string) (string, error) {
		if to != "keeper" {
			return noRoute(to)
		}

		return bus.ChannelRun, nil
	}

	if errs := r.Answered(ctx, &run, route); len(errs) != 1 {
		t.Fatalf("answered errors %v; want the skipped forward", errs)
	}

	var origin, forward string

	err = r.DB.QueryRowContext(ctx, `SELECT transport || ' [' || reason || '] ' || closed_by FROM delivery WHERE id = ?`, forwarded).Scan(&origin)
	if err != nil || origin != "read [forwarded: keeper] guard" {
		t.Errorf("original is %q, %v; want read, forwarded: keeper, guard", origin, err)
	}

	err = r.DB.QueryRowContext(ctx, `SELECT channel || ' ' || recipient || ' ' || transport || ' ' || cause_delivery FROM delivery
		WHERE cause_delivery = ?`, forwarded).Scan(&forward)
	if err != nil || forward != fmt.Sprintf("run keeper queued %d", forwarded) {
		t.Errorf("forward is %q, %v; want a queued run row for keeper caused by %d", forward, err, forwarded)
	}

	if state, _, _ := deliveryState(t, r, skipped); state != "delivered" {
		t.Errorf("unroutable forward is %s, want delivered", state)
	}
}

// failMessageRun runs the message, ends the run lost and releases its messages.
func failMessageRun(t *testing.T, r *Runs, id int64) (Run, []Message) {
	t.Helper()

	run := endRun(t, r, "guard", KindMessage, EndLost, id)

	left, err := r.Release(t.Context(), run.ID, EndLost, 0)
	if err != nil {
		t.Fatal(err)
	}

	return run, left
}

func queuedIDs(t *testing.T, r *Runs) []int64 {
	t.Helper()

	q, err := r.Messages(t.Context(), "guard", 10, true)
	if err != nil {
		t.Fatal(err)
	}

	ids := make([]int64, 0, len(q))
	for i := range q {
		ids = append(ids, q[i].ID)
	}

	return ids
}

func TestEndedRunReads(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	run, err := r.Start(ctx, "guard", KindMessage, "abc", nil)
	if err != nil {
		t.Fatal(err)
	}

	run.Result, run.Output = ResAnswer, Output{Result: ResAnswer, Report: "r", Answer: "yes"}
	if err = r.End(ctx, &run); err != nil {
		t.Fatal(err)
	}

	list, err := r.Of(ctx, "guard", 5)
	if err != nil || len(list) != 1 || list[0].Output.Answer != "yes" || list[0].Ended == 0 {
		t.Fatalf("runs %+v %v", list, err)
	}

	open, err := r.Open(ctx)
	if err != nil || len(open) != 0 {
		t.Fatalf("open %+v %v", open, err)
	}
}

func TestRecentRuns(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	for _, x := range []struct {
		area, kind     string
		started, ended int64
		result         string
	}{{"old", KindDeep, 10, 20, ResClean}, {"recent", KindCall, 30, 60, ResFindings}, {"open", KindDeep, 70, 0, ""}, {"chat", KindChat, 80, 0, ""}} {
		_, err := r.DB.ExecContext(ctx, `INSERT INTO area_run (area, kind, started, ended, result) VALUES (?, ?, ?, ?, ?)`,
			x.area, x.kind, x.started, x.ended, x.result)
		if err != nil {
			t.Fatal(err)
		}
	}

	areas := func(since int64) []string {
		list, err := RecentRuns(ctx, r.DB, since)
		if err != nil {
			t.Fatal(err)
		}

		out := make([]string, 0, len(list))
		for i := range list {
			out = append(out, list[i].Area)
		}

		return out
	}

	if got := areas(0); !reflect.DeepEqual(got, []string{"open"}) {
		t.Errorf("since 0: %v, want the open run, the chat left out", got)
	}

	if got := areas(60); !reflect.DeepEqual(got, []string{"recent", "open"}) {
		t.Errorf("since 60: %v, want the run ended then and the open one", got)
	}

	if got := areas(20); !reflect.DeepEqual(got, []string{"old", "recent", "open"}) {
		t.Errorf("since 20: %v, want all but the chat", got)
	}
}

func TestClear(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	deep := endRun(t, r, "guard", KindDeep, ResClean)
	m1 := say(t, r, "guard", "one")
	first := endRun(t, r, "guard", KindMessage, ResAnswer, m1)

	open, err := r.Start(ctx, "guard", KindMessage, "abc", []int64{say(t, r, "guard", "two")})
	if err != nil {
		t.Fatal(err)
	}

	say(t, r, "guard", "three")
	say(t, r, "other", "elsewhere")

	started, _ := r.LastStart(ctx, "guard", KindMessage)
	runs, messages := rowCounts(t, r)

	clearAndWant(t, r, "guard", first.ID)

	if hidden := hiddenBy(t, r, "guard", first.ID); !slices.Equal(hidden, []int64{m1}) || open.ID <= first.ID {
		t.Fatalf("hidden messages %v, open run %d, cutoff %d", hidden, open.ID, first.ID)
	}

	clearAndWant(t, r, "guard", first.ID)
	wantKept(t, r, deep.ID, started)

	if gotRuns, gotMessages := rowCounts(t, r); gotRuns != runs || gotMessages != messages {
		t.Fatal("a clear removed rows")
	}

	open.Result = ResAnswer
	if err = r.End(ctx, &open); err != nil {
		t.Fatal(err)
	}

	clearAndWant(t, r, "guard", open.ID)
}

func TestDeepAsked(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	asked := func(want string) {
		t.Helper()

		var got []string

		for _, agent := range []string{"guard", "other"} {
			ok, err := r.DeepAsked(ctx, agent)
			if err != nil {
				t.Fatal(err)
			}

			if ok {
				got = append(got, agent)
			}
		}

		if list := strings.Join(got, " "); list != want {
			t.Fatalf("asked %q, want %q", list, want)
		}
	}

	asked("")

	for _, agent := range []string{"guard", "guard", "other"} {
		queueDeep(t, r, agent, bus.SubscriberUser)
	}

	asked("guard other")
	wantDeepRow(t, r, "guard", bus.TransportQueued)
	wantDeepRow(t, r, "other", bus.TransportQueued)

	endRun(t, r, "guard", KindMessage, ResAnswer)
	asked("guard other")
	wantDeepRow(t, r, "guard", bus.TransportQueued)

	run := endRun(t, r, "other", KindDeep, ResClean)

	asked("guard")

	var taken int64
	if err := r.DB.QueryRowContext(t.Context(), `SELECT taken_by_run FROM delivery WHERE kind = 'deep' AND recipient = 'other'`).
		Scan(&taken); err != nil || taken != run.ID {
		t.Fatalf("deep delivery taken by run %d, want %d: %v", taken, run.ID, err)
	}

	wantDeepRow(t, r, "other", bus.TransportDelivered)
}

// queueDeep queues a deep pass of agent from sender.
func queueDeep(t *testing.T, r *Runs, agent, sender string) {
	t.Helper()

	if _, _, err := r.QueueDeep(t.Context(), agent, sender, "deep pass asked", "", 0, ""); err != nil {
		t.Fatal(err)
	}
}

func TestPutDeepErrorPrefixOnce(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)

	_, err := r.DB.ExecContext(t.Context(), `CREATE TRIGGER no_delivery BEFORE INSERT ON delivery BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = r.QueueDeep(t.Context(), "guard", bus.SubscriberUser, "deep pass asked", "", 0, "")
	if err == nil || strings.Count(err.Error(), "queue deep guard:") != 1 {
		t.Fatalf("QueueDeep = %v, want its prefix once", err)
	}
}

func TestClaimDeepAskedOnlyForUser(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	queueDeep(t, r, "guard", bus.SubscriberUser)
	queueDeep(t, r, "other", bus.SubscriberPatrol)

	if user, planned := endRun(t, r, "guard", KindDeep, ResClean), endRun(t, r, "other", KindDeep, ResClean); !user.Asked || planned.Asked {
		t.Errorf("asked: user's %v, patrol's %v", user.Asked, planned.Asked)
	}
}

func TestDeepPrecedence(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)

	for _, c := range []struct{ first, second, want string }{
		{bus.SubscriberPatrol, "renovator", "renovator"},
		{bus.SubscriberPatrol, bus.SubscriberUser, bus.SubscriberUser},
		{"renovator", bus.SubscriberUser, bus.SubscriberUser},
		{"renovator", bus.SubscriberPatrol, "renovator"},
		{"renovator", "keeper", "renovator"},
		{bus.SubscriberUser, "renovator", bus.SubscriberUser},
	} {
		agent := c.first + "-" + c.second
		queueDeep(t, r, agent, c.first)
		queueDeep(t, r, agent, c.second)

		if got, err := r.QueuedDeep(t.Context(), agent); err != nil || len(got) != 1 || got[0].Sender != c.want {
			t.Errorf("%s then %s: %+v %v, want one from %s", c.first, c.second, got, err, c.want)
		}
	}
}

func TestQueueDeepRewriteResetsAttempts(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	queueDeep(t, r, "guard", bus.SubscriberPatrol)

	run, err := r.Start(ctx, "guard", KindDeep, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = r.Release(ctx, run.ID, EndNoAnswer, r.Now().Unix()+3600); err != nil {
		t.Fatal(err)
	}

	queueDeep(t, r, "guard", bus.SubscriberUser)

	var attempts, notBefore int64

	err = r.DB.QueryRowContext(ctx, `SELECT attempts, not_before FROM delivery WHERE kind = 'deep'`).Scan(&attempts, &notBefore)
	if err != nil || attempts != 0 || notBefore != 0 {
		t.Errorf("attempts %d, not_before %d, %v, want 0 and 0", attempts, notBefore, err)
	}
}

func TestEndRecordsRunDone(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	queueDeep(t, r, "guard", "renovator")
	deep := endRun(t, r, "guard", KindDeep, ResClean)

	if err := r.End(ctx, &deep); err != nil {
		t.Fatal(err)
	}

	queueDeep(t, r, "other", "renovator")

	limited, err := r.Start(ctx, "other", KindDeep, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	if err = r.Requeue(ctx, limited.ID); err != nil {
		t.Fatal(err)
	}

	limited.Result = EndLimited
	if err = r.End(ctx, &limited); err != nil {
		t.Fatal(err)
	}

	want := make([]string, 0, 6)
	want = append(want,
		fmt.Sprintf(`{"agent":"guard","kind":"deep","result":"clean","run":%d,"sender":"renovator"}`, deep.ID),
		fmt.Sprintf(`{"agent":"other","kind":"deep","result":"limited","run":%d,"sender":""}`, limited.ID))

	for _, first := range []string{bus.SubscriberPatrol, bus.SubscriberUser} {
		queueDeep(t, r, first, first)

		taken, serr := r.Start(ctx, first, KindDeep, "", nil)
		if serr != nil {
			t.Fatal(serr)
		}

		queueDeep(t, r, first, "renovator")

		if serr = r.Requeue(ctx, taken.ID); serr != nil {
			t.Fatal(serr)
		}

		taken.Result = EndLimited
		if serr = r.End(ctx, &taken); serr != nil {
			t.Fatal(serr)
		}

		both := endRun(t, r, first, KindDeep, ResClean)
		want = append(want,
			fmt.Sprintf(`{"agent":%q,"kind":"deep","result":"limited","run":%d,"sender":""}`, first, taken.ID),
			fmt.Sprintf(`{"agent":%q,"kind":"deep","result":"clean","run":%d,"sender":"renovator"}`, first, both.ID))
	}

	events, err := journal.List(ctx, r.DB, &journal.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}

	var got []string

	for i := range events {
		if events[i].Kind == bus.EventRunDone {
			got = append(got, string(events[i].Payload))
		}
	}

	if !slices.Equal(got, want) {
		t.Errorf("run done events %q, want %q", got, want)
	}
}

// wantDeepRow expects agent to have exactly one deep delivery, in transport.
func wantDeepRow(t *testing.T, r *Runs, agent, transport string) {
	t.Helper()

	var got int

	err := r.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM delivery WHERE channel = 'run' AND kind = 'deep' AND recipient = ?
		AND transport = ?`, agent, transport).Scan(&got)
	if err != nil || got != 1 {
		t.Fatalf("%d deep deliveries of %s in %s, want 1: %v", got, agent, transport, err)
	}
}

// wantNoMessages expects no message of agent, queued or not.
func wantNoMessages(t *testing.T, r *Runs, agent string) {
	t.Helper()

	for _, queued := range []bool{true, false} {
		if got, err := r.Messages(t.Context(), agent, 10, queued); err != nil || len(got) != 0 {
			t.Fatalf("messages (queued %t) %+v %v", queued, got, err)
		}
	}
}

func TestDeepRequestNotAMessage(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	queueDeep(t, r, "guard", bus.SubscriberUser)
	wantNoMessages(t, r, "guard")

	run := endRun(t, r, "guard", KindDeep, ResClean)

	if got, err := r.Taken(ctx, run.ID); err != nil || len(got) != 0 {
		t.Fatalf("taken %+v %v", got, err)
	}

	wantNoMessages(t, r, "guard")

	if _, err := r.SayOnce(ctx, "guard", "user", "deep pass asked", bus.Topic{}); err != nil {
		t.Fatal(err)
	}

	if got, err := r.Messages(ctx, "guard", 10, true); err != nil || len(got) != 1 {
		t.Fatalf("a same-bodied message %+v %v", got, err)
	}
}

func TestAnswerDeep(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	for _, agent := range []string{"guard", "other"} {
		queueDeep(t, r, agent, bus.SubscriberUser)
	}

	failed := endRun(t, r, "guard", KindDeep, EndNoAnswer)
	wantDeepRow(t, r, "guard", bus.TransportDelivered)

	if err := r.AnswerDeep(ctx, failed.ID+100); err != nil {
		t.Fatal(err)
	}

	wantDeepRow(t, r, "guard", bus.TransportDelivered)

	var deepID int64
	if err := r.DB.QueryRowContext(ctx, `SELECT id FROM delivery WHERE kind = 'deep' AND recipient = 'guard'`).Scan(&deepID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()

	q, err := r.Quality(ctx, now-3600, now+3600)
	if err != nil {
		t.Fatal(err)
	}

	if q.Refs()[refMessage(deepID)] {
		t.Errorf("the deep request %d of a failed run is cited as unanswered:\n%s", deepID, q.Render())
	}

	clean := endRun(t, r, "other", KindDeep, ResClean)
	if err := r.AnswerDeep(ctx, clean.ID); err != nil {
		t.Fatal(err)
	}

	wantDeepRow(t, r, "other", bus.TransportRead)

	var n int
	if err := r.DB.QueryRowContext(ctx, `SELECT count(*) FROM delivery WHERE kind = 'deep' AND transport = 'read' AND answered_at > 0`).
		Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d answered with a time: %v", n, err)
	}
}

// wantKept expects the guard's last deep run and last message start unchanged and the other area uncleared.
func wantKept(t *testing.T, r *Runs, deep, started int64) {
	t.Helper()

	if c, _ := r.ClearedOf(t.Context(), "other"); c.Run != 0 {
		t.Fatalf("another area cleared: %+v", c)
	}

	if got, _ := r.LastStart(t.Context(), "guard", KindMessage); got != started {
		t.Fatalf("last start %d, was %d", got, started)
	}

	if last, ok, err := r.LastDeep(t.Context(), "guard"); err != nil || !ok || last.ID != deep {
		t.Fatalf("last deep %+v %t, want run %d: %v", last, ok, deep, err)
	}
}

// endRun starts a run that takes the messages and ends it with the result.
func endRun(t *testing.T, r *Runs, agent, kind, result string, messages ...int64) Run {
	t.Helper()

	run, err := r.Start(t.Context(), agent, kind, "abc", messages)
	if err != nil {
		t.Fatal(err)
	}

	run.Result = result
	if err = r.End(t.Context(), &run); err != nil {
		t.Fatal(err)
	}

	return run
}

func say(t *testing.T, r *Runs, agent, body string) int64 {
	t.Helper()

	id, err := r.Say(t.Context(), agent, "user", body)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// hiddenBy are the ids of the agent's messages a clear up to cutoff hides.
func hiddenBy(t *testing.T, r *Runs, agent string, cutoff int64) (ids []int64) {
	t.Helper()

	msgs, err := r.Messages(t.Context(), agent, 10, false)
	if err != nil {
		t.Fatal(err)
	}

	for i := range msgs {
		if (Cleared{Run: cutoff}).Hides(&msgs[i]) {
			ids = append(ids, msgs[i].ID)
		}
	}

	return ids
}

func rowCounts(t *testing.T, r *Runs) (runs, messages int) {
	t.Helper()

	err := r.DB.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM area_run), (SELECT count(*) FROM delivery WHERE channel = 'run')`).
		Scan(&runs, &messages)
	if err != nil {
		t.Fatal(err)
	}

	return runs, messages
}

// clearAndWant clears the area and expects the cutoff to be want.
func clearAndWant(t *testing.T, r *Runs, agent string, want int64) {
	t.Helper()

	if err := r.Clear(t.Context(), agent, "user"); err != nil {
		t.Fatal(err)
	}

	if c, err := r.ClearedOf(t.Context(), agent); err != nil || c.Run != want {
		t.Fatalf("%s cutoff %+v, want %d: %v", agent, c, want, err)
	}
}

func TestOutputParsesAsks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	log := filepath.Join(dir, "run.jsonl")
	write(t, log, `{"type":"system","subtype":"init"}`+"\n"+
		`{"type":"result","structured_output":{"result":"findings","report":"r",`+
		`"asks":[{"text":"t","command":"make x","dir":"/repo"}],"notes":[{"level":"idea","text":"n"}]},`+
		`"usage":{"input_tokens":1,"output_tokens":2,"cache_creation_input_tokens":3}}`+"\n", 0o600)

	out, tokens, ok := Result(log)
	//nolint:govet // deepequalerrors: Ask's TextRefused is never decoded, so it is nil on both sides
	if !ok || tokens != 6 || out.Result != ResFindings || !reflect.DeepEqual(out.Asks, []Ask{{Text: "t", Command: "make x", Dir: "/repo"}}) {
		t.Fatalf("%+v %d %t", out, tokens, ok)
	}

	if _, has := reflect.TypeFor[Output]().FieldByName("Notes"); has {
		t.Error("Output still has Notes")
	}

	fence := filepath.Join(dir, "fence.jsonl")
	write(t, fence, `{"type":"result","result":"done:\n`+"```json\\n"+`{\"result\":\"clean\",\"report\":\"ok\"}\n`+"```"+`"}`+"\n", 0o600)

	if out, _, ok = Result(fence); !ok || out.Result != ResClean {
		t.Fatalf("fenced %+v %t", out, ok)
	}

	if _, _, ok = Result(filepath.Join(dir, "none")); ok {
		t.Fatal("a missing log answered")
	}
}

func TestSchemaOffersRefusals(t *testing.T) {
	t.Parallel()

	var schema struct {
		Properties struct {
			Issues struct {
				Items struct {
					Required   []string                  `json:"required"`
					Properties map[string]map[string]any `json:"properties"`
				} `json:"items"`
			} `json:"issues"`
		} `json:"properties"`
	}

	if err := json.Unmarshal([]byte(Schema("keeper", outputsOf("keeper"), testTargets)), &schema); err != nil {
		t.Fatal(err)
	}

	items := schema.Properties.Issues.Items
	if items.Properties["refusals"]["type"] != "array" || slices.Contains(items.Required, "refusals") {
		t.Errorf("refusals in the issue schema: %v, required %v", items.Properties["refusals"], items.Required)
	}
}

func TestSchemaAddsActionsForTheSteward(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{"keeper", Steward} {
		var schema struct {
			Properties map[string]any `json:"properties"`
		}
		if err := json.Unmarshal([]byte(Schema(agent, outputsOf(agent), testTargets)), &schema); err != nil {
			t.Fatal(err)
		}

		if _, ok := schema.Properties["actions"]; ok != (agent == Steward) {
			t.Errorf("%s: actions in the schema %t", agent, ok)
		}
	}
}

func TestForemanSchemaRetriesTest(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{leader.Foreman, Steward} {
		var schema struct {
			Properties struct {
				Actions struct {
					Items struct {
						Properties struct {
							Step struct {
								Enum []string `json:"enum"`
							} `json:"step"`
						} `json:"properties"`
					} `json:"items"`
				} `json:"actions"`
			} `json:"properties"`
		}
		if err := json.Unmarshal([]byte(Schema(agent, outputsOf(agent), testTargets)), &schema); err != nil {
			t.Fatal(err)
		}

		if got := slices.Contains(schema.Properties.Actions.Items.Properties.Step.Enum, tracker.StepTest); got != (agent == leader.Foreman) {
			t.Errorf("%s: test among steps %t", agent, got)
		}
	}
}

func TestSchemaOffersSubscriptionsUnlessOff(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{"keeper", Steward, "foreman", "inspector"} {
		for _, on := range []bool{true, false} {
			var schema struct {
				Properties map[string]struct {
					Items struct {
						Required   []string       `json:"required"`
						Properties map[string]any `json:"properties"`
					} `json:"items"`
				} `json:"properties"`
			}
			if err := json.Unmarshal([]byte(Schema(agent, outputsIf(agent, features.OutputSubscribe, on), testTargets)), &schema); err != nil {
				t.Fatal(err)
			}

			_, hasSubscribe := schema.Properties["subscribe"]
			_, hasUnsubscribe := schema.Properties["unsubscribe"]

			if hasSubscribe != on || hasUnsubscribe != on {
				t.Errorf("%s with subscriptions %t: subscribe %t, unsubscribe %t", agent, on, hasSubscribe, hasUnsubscribe)
			}

			item := schema.Properties["subscribe"].Items
			if on && !slices.Equal(item.Required, []string{"text"}) {
				t.Errorf("%s: subscribe requires %v, want text only", agent, item.Required)
			}

			if _, ok := item.Properties["standing"]; ok != on {
				t.Errorf("%s with subscriptions %t: standing %t", agent, on, ok)
			}
		}
	}
}

// outputsOf are the base outputs and more, a leader's with actions.
// testTargets are the targets the schemas of these tests offer.
var testTargets = []string{"tasks.request", "tasks.texts"}

func outputsOf(agent string, more ...string) []string {
	out := append(features.BaseOutputs(), more...)
	if leader.IsLeader(agent) {
		out = append(out, features.OutputActions)
	}

	return out
}

func without(outputs []string, name string) []string {
	return slices.DeleteFunc(outputs, func(o string) bool { return o == name })
}

// outputsIf are outputsOf agent, without name unless on.
func outputsIf(agent, name string, on bool) []string {
	if on {
		return outputsOf(agent)
	}

	return without(outputsOf(agent), name)
}

type blockShape struct {
	Type  string `json:"type"`
	Items struct {
		Type string `json:"type"`
	} `json:"items"`
}

// checkBlock: the block name is in a keeper run's schema exactly when its outputs hold the name; returns it.
func checkBlock(t *testing.T, name string) blockShape {
	t.Helper()

	var got blockShape

	for _, on := range []bool{true, false} {
		outputs := without(outputsOf("keeper", name), name)
		if on {
			outputs = append(outputs, name)
		}

		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal([]byte(Schema("keeper", outputs, testTargets)), &schema); err != nil {
			t.Fatal(err)
		}

		raw, ok := schema.Properties[name]
		if ok != on {
			t.Errorf("outputs with %s %t: in the schema %t", name, on, ok)
		}

		if _, notes := schema.Properties["notes"]; notes {
			t.Error("notes in the schema")
		}

		if ok {
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
		}
	}

	return got
}

func TestSchemaOffersAsks(t *testing.T) {
	t.Parallel()

	checkBlock(t, features.OutputAsks)
}

func TestSchemaOffersLandedCheckedToTheStewardOnly(t *testing.T) {
	t.Parallel()

	if got := checkBlock(t, features.OutputLandedChecked); got.Type != "array" || got.Items.Type != "integer" {
		t.Errorf("landed_checked %q of %q, want an array of integers", got.Type, got.Items.Type)
	}
}

func TestSchemaOffersBrokenToTheMechanicOnly(t *testing.T) {
	t.Parallel()

	if got := checkBlock(t, features.OutputBroken); got.Items.Type != "integer" {
		t.Errorf("broken items %q, want integer", got.Items.Type)
	}
}

func TestSchemaOffersTasksToTheForemanOnly(t *testing.T) {
	t.Parallel()

	if got := checkBlock(t, features.OutputTasks); got.Type != "array" || got.Items.Type != "object" {
		t.Errorf("tasks %q of %q, want an array of objects", got.Type, got.Items.Type)
	}
}

func TestSchemaOffersAnswersByOutput(t *testing.T) {
	t.Parallel()

	for _, output := range []string{features.OutputDeputyRechecked, features.OutputFindingClasses} {
		if got := checkBlock(t, output); got.Type != "array" || got.Items.Type != "object" {
			t.Errorf("%s %q of %q, want an array of objects", output, got.Type, got.Items.Type)
		}
	}
}

func TestSchemaOffersMessages(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{Renovator, "keeper", Steward} {
		var schema struct {
			Properties map[string]struct {
				Items struct {
					Required []string `json:"required"`
				} `json:"items"`
			} `json:"properties"`
		}
		if err := json.Unmarshal([]byte(Schema(agent, outputsOf(agent), testTargets)), &schema); err != nil {
			t.Fatal(err)
		}

		msgs, ok := schema.Properties["messages"]
		if !ok || !slices.Equal(msgs.Items.Required, []string{"text", "to"}) {
			t.Errorf("%s: messages in the schema %t, required %v", agent, ok, msgs.Items.Required)
		}
	}
}

func TestTakenReturnsOnlyTheRunsMessages(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	mine, other := say(t, r, "guard", "mine"), say(t, r, "guard", "queued")

	run, err := r.Start(ctx, "guard", KindMessage, "h", []int64{mine})
	if err != nil {
		t.Fatal(err)
	}

	taken, err := r.Taken(ctx, run.ID)
	if err != nil || len(taken) != 1 || taken[0].ID != mine || taken[0].Run != run.ID || taken[0].Author != "user" {
		t.Fatalf("taken %+v %v, other %d", taken, err, other)
	}

	if none, nerr := r.Taken(ctx, run.ID+1); nerr != nil || len(none) != 0 {
		t.Fatalf("another run took %+v %v", none, nerr)
	}
}

func TestMessagesSkipItemAnswers(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	ins := func(row *bus.Row) int64 {
		t.Helper()

		row.At, row.Channel, row.Expects = 1, bus.ChannelRun, bus.ExpectsAnswer
		if row.Recipient == "" {
			row.Recipient = "steward"
		}

		if row.Blocks.Text == nil {
			row.Blocks = bus.TextBlocks("b")
		}

		id, err := bus.Insert(ctx, r.DB, row)
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	q := ins(&bus.Row{Sender: "steward", Kind: bus.KindQuestion, Item: 5, Transport: bus.TransportDelivered, Recipient: "user"})
	action := ins(&bus.Row{Sender: "steward", Kind: bus.KindAction, Transport: bus.TransportDelivered, Recipient: "user"})
	msg := say(t, r, "steward", "a message")
	untaken := ins(&bus.Row{Sender: "user", Kind: bus.KindReply, ReplyTo: q, Transport: bus.TransportRead, Blocks: bus.TextBlocks("Land it")})
	taken := ins(&bus.Row{Sender: "user", Kind: bus.KindReply, ReplyTo: q, Blocks: bus.TextBlocks("Go")})
	agent := ins(&bus.Row{Sender: "foreman", Kind: bus.KindReply, ReplyTo: msg, Transport: bus.TransportRead})
	queued := ins(&bus.Row{Sender: "user", Kind: bus.KindReply, ReplyTo: action})
	deep := ins(&bus.Row{Sender: "user", Kind: bus.KindDeep})

	run, err := r.Start(ctx, "steward", KindMessage, "", []int64{taken})
	if err != nil {
		t.Fatal(err)
	}

	ids := func(ms []Message, err error) []int64 {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}

		out := make([]int64, 0, len(ms))
		for _, m := range ms {
			out = append(out, m.ID)
		}

		return out
	}

	if got, want := ids(r.Messages(ctx, "steward", 20, false)), []int64{msg, taken, agent, queued}; !slices.Equal(got, want) {
		t.Errorf("messages %v, want %v (item answer %d, deep %d out)", got, want, untaken, deep)
	}

	if got := ids(r.Taken(ctx, run.ID)); !slices.Equal(got, []int64{taken}) {
		t.Errorf("taken %v, want %v", got, []int64{taken})
	}

	if got, want := ids(r.Messages(ctx, "steward", 20, true)), []int64{msg, queued}; !slices.Equal(got, want) {
		t.Errorf("queued %v, want %v", got, want)
	}
}

func TestSchemaOffersInstructionsAndAskOff(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{"keeper", Steward} {
		for _, may := range []bool{true, false} {
			checkInstructionFields(t, agent, may)
		}
	}
}

// checkInstructionFields: the instructions field only for an agent that may file them, ask_off only for a non-leader, both optional.
func checkInstructionFields(t *testing.T, agent string, may bool) {
	t.Helper()

	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Items struct {
				Required   []string       `json:"required"`
				Properties map[string]any `json:"properties"`
			} `json:"items"`
		} `json:"properties"`
	}

	if err := json.Unmarshal([]byte(Schema(agent, outputsIf(agent, features.OutputInstructions, may), testTargets)), &schema); err != nil {
		t.Fatal(err)
	}

	_, hasInstructions := schema.Properties["instructions"]
	ask, hasAskOff := schema.Properties["ask_off"]

	if hasInstructions != may || hasAskOff != (agent != Steward) {
		t.Errorf("%s, may file %t: instructions %t, ask_off %t", agent, may, hasInstructions, hasAskOff)
	}

	if hasAskOff && (!slices.Equal(ask.Items.Required, []string{"instruction", "reason"}) || ask.Items.Properties["repo"] == nil) {
		t.Errorf("%s: ask_off requires %v, repo %v", agent, ask.Items.Required, ask.Items.Properties["repo"])
	}

	if may {
		checkInstructionText(t, agent, schema.Properties["instructions"].Items.Properties["text"])

		target, _ := schema.Properties["instructions"].Items.Properties["target"].(map[string]any)
		if enum, _ := target["enum"].([]any); len(enum) != len(testTargets) {
			t.Errorf("%s: instructions target %v, want the enum %v", agent, target, testTargets)
		}
	}

	if slices.Contains(schema.Required, "ask_off") || slices.Contains(schema.Required, "instructions") {
		t.Errorf("%s: required %v", agent, schema.Required)
	}
}

func checkInstructionText(t *testing.T, agent string, prop any) {
	t.Helper()

	text, _ := prop.(map[string]any)

	if limit, _ := text["maxLength"].(float64); int(limit) != contract.MaxInstructionText {
		t.Errorf("%s: instructions text %v", agent, text)
	}
}

func TestLeaderSchemaOffersAskOff(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{Steward, "foreman", "inspector", "keeper"} {
		var schema struct {
			Properties struct {
				Actions struct {
					Items struct {
						Properties map[string]struct {
							Enum []string `json:"enum"`
						} `json:"properties"`
					} `json:"items"`
				} `json:"actions"`
			} `json:"properties"`
		}
		if err := json.Unmarshal([]byte(Schema(agent, outputsOf(agent), testTargets)), &schema); err != nil {
			t.Fatal(err)
		}

		props := schema.Properties.Actions.Items.Properties
		_, hasInstruction := props["instruction"]

		_, hasRepo := props["repo"]

		got := slices.Contains(props["do"].Enum, DoAskOff)
		if want := agent != "keeper"; got != want || hasInstruction != want || hasRepo != want {
			t.Errorf("%s: ask-off %t, instruction %t, repo %t", agent, got, hasInstruction, hasRepo)
		}
	}
}

func TestSchemaOffersRejectToTheStewardOnly(t *testing.T) {
	t.Parallel()

	for _, agent := range []string{Steward, "foreman", "inspector"} {
		var schema struct {
			Properties struct {
				Actions struct {
					Items struct {
						Properties map[string]struct {
							Enum []string `json:"enum"`
						} `json:"properties"`
					} `json:"items"`
				} `json:"actions"`
			} `json:"properties"`
		}
		if err := json.Unmarshal([]byte(Schema(agent, outputsOf(agent), testTargets)), &schema); err != nil {
			t.Fatal(err)
		}

		props := schema.Properties.Actions.Items.Properties
		_, hasProposal := props["proposal"]

		if got := slices.Contains(props["do"].Enum, DoReject); got != (agent == Steward) || hasProposal != got {
			t.Errorf("%s: reject %t, proposal %t", agent, got, hasProposal)
		}

		if got := slices.Contains(props["do"].Enum, DoAccept); got != (agent == Steward) {
			t.Errorf("%s: accept %t", agent, got)
		}

		_, hasDep := props["dep"]

		if got := slices.Contains(props["do"].Enum, DoDropDep); got != (agent == Steward) || hasDep != got {
			t.Errorf("%s: drop-dep %t, dep %t", agent, got, hasDep)
		}

		_, hasInto := props["into"]

		if got := slices.Contains(props["do"].Enum, DoMerge); got != (agent == Steward) || hasInto != got {
			t.Errorf("%s: merge %t, into %t", agent, got, hasInto)
		}
	}
}

func TestLastDaily(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	want := func(id int64) {
		t.Helper()

		last, ok, err := r.LastDaily(ctx, "guard")
		if err != nil || ok != (id != 0) || last.ID != id || ok && !last.Daily {
			t.Fatalf("last daily %+v %t, want run %d: %v", last, ok, id, err)
		}
	}

	mark := func(run Run) {
		t.Helper()

		if err := r.SetDaily(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
	}

	endRun(t, r, "guard", KindDeep, ResClean)
	want(0)

	mark(endRun(t, r, "guard", KindDeep, EndLost))
	want(0)

	mark(endRun(t, r, "guard", KindMessage, ResAnswer))
	want(0)

	mark(endRun(t, r, "other", KindDeep, ResClean))
	want(0)

	daily := endRun(t, r, "guard", KindDeep, ResFindings)
	mark(daily)
	want(daily.ID)

	endRun(t, r, "guard", KindDeep, ResClean)
	want(daily.ID)
}

func TestMessageFilesFromBlocks(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()
	files := []MessageFile{{Kind: bus.UploadImage, Name: "a shot.png", File: "17-a_shot.png"}, {Kind: bus.UploadDoc, Name: "n.md", File: "18-n.md"}}

	id, err := r.Say(ctx, "keeper", "user", "look", files...)
	if err != nil {
		t.Fatal(err)
	}

	if agent, got, ferr := r.MessageFiles(ctx, id); ferr != nil || agent != "keeper" || !slices.Equal(got, files) {
		t.Errorf("MessageFiles %s %+v, %v; want keeper %+v", agent, got, ferr, files)
	}

	ms, err := r.Messages(ctx, "keeper", 5, true)
	if err != nil || len(ms) != 1 || ms[0].Body != "look" || !slices.Equal(ms[0].Files, files) {
		t.Errorf("Messages %+v, %v; want the text and its files", ms, err)
	}

	check, err := r.AddItemCheck(ctx, 5, 0, tracker.RoleSteward, &tracker.StepAsk{Text: "look at the log", Command: "grep x log", Dir: "/w",
		Bind: tracker.BindAfterLand})
	if err != nil {
		t.Fatal(err)
	}

	checks, err := r.OpenChecksOfItem(ctx, 5)
	if err != nil || len(checks) != 1 || checks[0].ID != check || checks[0].Text != "look at the log" || checks[0].Command != "grep x log" ||
		checks[0].Dir != "/w" || checks[0].Bind != tracker.BindAfterLand {
		t.Errorf("open checks %+v, %v; want the text, command, dir and bind", checks, err)
	}
}

// Every steward action of an issue control is one the steward's action schema offers, or a triage result.
func TestActionSchemaHoldsStewardControls(t *testing.T) {
	t.Parallel()

	props, _ := actionSchema(leader.Steward, nil)[jProps].(map[string]any)
	do, _ := props["do"].(map[string]any)
	offered, _ := do[jEnum].([]string)

	for _, c := range testRoles.ControlList() {
		result, triage := strings.CutPrefix(c.Steward, "triage ")

		switch {
		case c.Steward == "":
		case triage && !slices.Contains([]string{tracker.ResAccept, tracker.ResMerge, tracker.ResWontfix}, result):
			t.Errorf("control %s: no triage result %q", c.Name, result)
		case !triage && !slices.Contains(offered, c.Steward):
			t.Errorf("control %s: the steward's actions %v lack %q", c.Name, offered, c.Steward)
		}
	}
}

func TestSayOnceKeepsTheStepThatSent(t *testing.T) {
	t.Parallel()

	r, ctx := areaRuns(t), t.Context()

	id, err := r.SayOnce(ctx, "guard", "patrol", "a note", bus.Topic{Item: 5, Step: 41})
	if err != nil || id == 0 {
		t.Fatalf("%d, %v", id, err)
	}

	var step, item int64
	if err = r.DB.QueryRowContext(ctx, `SELECT cause_step, item FROM delivery WHERE id = ?`, id).Scan(&step, &item); err != nil || step != 41 || item != 5 {
		t.Errorf("cause_step %d item %d, %v; want 41 and 5", step, item, err)
	}
}

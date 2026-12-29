package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/contract"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/expert"
	"patrol/internal/flow"
	"patrol/internal/gitlab"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/mrwatch"
	"patrol/internal/partflow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/scheduler"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

func stewardPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := areaPatrol(t)
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: area.Steward, Title: "Steward", Scope: area.ScopeAny, Deep: 6 * time.Hour})
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	if _, err := proc.Git(t.Context(), p.paths.Root, "init", "-q"); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestTellQueuesOnceForTheSteward(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()

	for _, text := range []string{"#1 needs you: coder blocked", "#2 needs you: user comment", "#1 needs you: coder blocked"} {
		p.tell(ctx, area.Steward, text, bus.Topic{})
	}

	msgs, err := p.areaRuns().Messages(ctx, area.Steward, 1, true)
	if err != nil || len(msgs) != 1 || msgs[0].Body != "#1 needs you: coder blocked" || msgs[0].Author != patrolName {
		t.Fatalf("the oldest queued first: %+v %v", msgs, err)
	}

	if msgs, err = p.areaRuns().Messages(ctx, area.Steward, 10, true); err != nil || len(msgs) != 2 {
		t.Fatalf("a waiting duplicate is not queued again: %+v %v", msgs, err)
	}

	p.tell(ctx, area.Steward, "#1 needs you: coder blocked", bus.Topic{Item: 1})
	p.tell(ctx, area.Steward, "#1 needs you: coder blocked", bus.Topic{Item: 1})
	p.tell(ctx, area.Steward, "#1 needs you: coder blocked", bus.Topic{Item: 2})

	if msgs, err = p.areaRuns().Messages(ctx, area.Steward, 10, true); err != nil || len(msgs) != 4 {
		t.Fatalf("the same text about another item queues again, about the same one once: %+v %v", msgs, err)
	}
}

func TestTellResentAfterFailedSend(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()

	want := []string{"#1 needs you: coder blocked", "#2 needs you: checks failed"}
	topics := map[string]bus.Topic{want[0]: {Item: 1}, want[1]: {Item: 2, Task: "K-1"}}

	failTells(t, p, want, topics)

	rows, err := p.tracker.Unsent(ctx, tracker.UnsentTell)
	if err != nil || len(rows) != len(want) {
		t.Fatalf("queued rows %+v %v, want one per text", rows, err)
	}

	p.resendTells(ctx)
	p.resendTells(ctx)

	msgs, err := p.areaRuns().Messages(ctx, area.Steward, 10, true)
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, 0, len(msgs))
	for i := range msgs {
		got = append(got, msgs[i].Body)
	}

	left, err := p.tracker.Unsent(ctx, tracker.UnsentTell)
	if err != nil || !slices.Equal(got, want) || len(left) != 0 {
		t.Fatalf("queued %q, want %q; unsent %+v %v", got, want, left, err)
	}

	for text, about := range topics {
		var item int64

		var task string

		noErr(t, p.db.QueryRowContext(ctx, `SELECT item, task FROM delivery WHERE sender = ? AND body = ?`, patrolName, text).Scan(&item, &task))

		if item != about.Item || task != about.Task {
			t.Errorf("%q queued about %d %q, want %+v", text, item, task, about)
		}
	}
}

// failTells tells the texts, the first again at the end, under a cancelled context so each send fails and queues.
func failTells(t *testing.T, p *Patrol, texts []string, topics map[string]bus.Topic) {
	t.Helper()

	cctx, cancel := context.WithCancel(t.Context())
	cancel()

	for _, text := range slices.Concat(texts, texts[:1]) {
		p.tell(cctx, area.Steward, text, topics[text])
	}
}

func TestUnsentSurvivesRebuild(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	texts := []string{"#2 needs you: checks failed", "#1 needs you: coder blocked"}
	topics := map[string]bus.Topic{texts[0]: {Item: 2, Task: "K-1"}, texts[1]: {Item: 1}}

	failTells(t, p, texts, topics)

	p.tracker = tracker.New(p.db)
	p.resendTells(ctx)

	msgs, err := p.areaRuns().Messages(ctx, area.Steward, 10, true)
	if err != nil || len(msgs) != len(texts) {
		t.Fatalf("resent %+v %v, want %q", msgs, err, texts)
	}

	for i, text := range texts {
		var item int64

		var task string

		noErr(t, p.db.QueryRowContext(ctx, `SELECT item, task FROM delivery WHERE sender = ? AND body = ?`, patrolName, text).
			Scan(&item, &task))

		if msgs[i].Body != text || item != topics[text].Item || task != topics[text].Task {
			t.Errorf("message %d is %q about %d %q, want %q about %+v", i, msgs[i].Body, item, task, text, topics[text])
		}
	}
}

func TestStewardActionsAreCarriedOut(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	keep, drop := fileBug(t, p, "Keep"), fileBug(t, p, "Drop")

	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: keep, Do: area.DoRetry, Step: tracker.StepTriage, Text: "look at the gate first"},
		{Item: keep, Do: area.DoComment, Text: "which one?"},
		{Item: drop, Do: area.DoClose, Text: "already done"},
		{Item: keep, Do: "dance"},
	}}}

	o := p.carryOut(ctx, &run)
	if len(o.Actions) != 3 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "unknown action") {
		t.Fatalf("outcome %+v", o)
	}

	checkStewardMerge(t, p)

	comments, err := p.tracker.Comments(ctx, keep)
	if err != nil || len(comments) != 2 || comments[0].Author != tracker.RoleSteward || comments[1].Body != "which one?" {
		t.Fatalf("comments %+v %v", comments, err)
	}

	if x, gerr := p.tracker.Get(ctx, drop); gerr != nil || x.State != tracker.StateWontfix {
		t.Fatalf("closed %+v %v", x, gerr)
	}
}

// checkStewardMerge: the steward's merge of two linked groomed issues is carried out, the foreman's is refused.
func checkStewardMerge(t *testing.T, p *Patrol) {
	t.Helper()

	ctx := t.Context()
	small := func() int64 {
		id := fileBug(t, p, "Small")
		if err := p.tracker.PutGroom(ctx, id, tracker.RoleLead, &tracker.Groom{Cause: "c", Size: tracker.SizeS,
			DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}); err != nil {
			t.Fatal(err)
		}

		return id
	}
	into, source := small(), small()
	actions := []area.Action{{Item: source, Do: area.DoMerge, Into: into, Text: "one theme"}}

	foreman := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: actions}}
	if o := p.carryOut(ctx, &foreman); len(o.Actions) != 0 || len(o.Errors) != 1 {
		t.Fatalf("the foreman's merge: %+v", o)
	}

	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Output: area.Output{Actions: actions}}
	if o := p.carryOut(ctx, &run); len(o.Actions) != 1 || len(o.Errors) != 0 {
		t.Fatalf("the steward's merge: %+v", o)
	}

	if x, err := p.tracker.Get(ctx, source); err != nil || x.State != tracker.StateMerged || x.MergedInto != into {
		t.Fatalf("merged %+v %v", x, err)
	}
}

func TestLeaderRefusalMessage(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	id := fileBug(t, p, "Closed twice")
	closeIssue := func() area.Outcome {
		run := area.Run{Area: area.Steward, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
			{Item: id, Do: area.DoClose, Text: "superseded"}}}}

		return p.carryOut(ctx, &run)
	}

	if o := closeIssue(); len(o.Actions) != 1 || len(o.Errors) != 0 {
		t.Fatalf("the first close: %+v", o)
	}

	if msgs, err := p.areaRuns().Messages(ctx, area.Steward, 10, true); err != nil || len(msgs) != 0 {
		t.Fatalf("an applied action tells nothing: %+v %v", msgs, err)
	}

	if o := closeIssue(); len(o.Actions) != 0 || len(o.Errors) != 1 {
		t.Fatalf("the second close: %+v", o)
	}

	if msgs, err := p.areaRuns().Messages(ctx, area.Steward, 10, true); err != nil || len(msgs) != 0 {
		t.Fatalf("a stale action tells nothing: %+v %v", msgs, err)
	}

	events, err := journal.List(ctx, p.db, &journal.Query{Item: id, Kinds: []string{"act." + area.DoClose}, Newest: true, Limit: 1})
	if err != nil || len(events) != 1 {
		t.Fatalf("the stale close is journaled: %+v %v", events, err)
	}

	var payload struct {
		Stale bool `json:"stale"`
	}

	if err := json.Unmarshal(events[0].Payload, &payload); err != nil || !payload.Stale || events[0].Text == "" {
		t.Fatalf("the stale close event: %+v %v", events[0], err)
	}

	other := fileBug(t, p, "Unknown action")
	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: other, Do: "bogus"}}}}

	if o := p.carryOut(ctx, &run); len(o.Actions) != 0 || len(o.Errors) != 1 {
		t.Fatalf("the unknown action: %+v", o)
	}

	wantRefusalMessage(t, p, "bogus", fmt.Sprintf("#%d", other), "unknown action")
}

// wantRefusalMessage wants the one message the steward's refused action left, from patrol, holding each of wants.
func wantRefusalMessage(t *testing.T, p *Patrol, wants ...string) {
	t.Helper()

	msgs, err := p.areaRuns().Messages(t.Context(), area.Steward, 10, true)
	if err != nil || len(msgs) != 1 || msgs[0].Author != patrolName {
		t.Fatalf("a refusal tells the steward once: %+v %v", msgs, err)
	}

	for _, want := range append(wants, "not carried out") {
		if !strings.Contains(msgs[0].Body, want) {
			t.Errorf("the message lacks %q: %s", want, msgs[0].Body)
		}
	}
}

// waitingLane is a patrol whose issue holds a waiting lane proposal.
func waitingLane(t *testing.T) (p *Patrol, store *proposal.Store, issue, prop int64) {
	t.Helper()

	p = designPatrol(t)
	store = proposal.New(p.db)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{Proposals: store})
	issue = fileBug(t, p, "Stray")

	d, err := store.Add(t.Context(), &proposal.Draft{Issue: issue, Author: "item:1:coder:1", Target: proposal.Lane,
		Root: p.paths.Root, Path: ".claude/agents/steward.md", Why: "why", Data: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}

	return p, store, issue, d.ID
}

func TestStewardRejectCancelsAWaitingLaneProposal(t *testing.T) {
	t.Parallel()

	p, store, issue, prop := waitingLane(t)
	ctx := t.Context()

	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: issue, Do: area.DoReject, Proposal: prop, Text: "wrong path"},
	}}}
	if o := p.carryOut(ctx, &run); len(o.Actions) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	got, _ := store.Get(ctx, prop)
	if got.State != proposal.Rejected || got.Note != "wrong path" {
		t.Fatalf("proposal %+v", got)
	}

	events, err := journal.List(ctx, p.db, &journal.Query{Item: issue, Kinds: []string{proposal.KindRejected}})
	if err != nil || len(events) != 1 || events[0].Actor != leader.Steward {
		t.Fatalf("journal %+v %v", events, err)
	}
}

func TestLeaderAskOffAction(t *testing.T) {
	t.Parallel()

	p := instructionPatrol(t)

	for _, c := range []struct{ who, kind, target, next string }{
		{leader.Steward, area.KindMessage, targetIssueTriage, targetRequest},
		{leader.Foreman, area.KindDeep, targetRequest, targetReview},
		{leader.Inspector, area.KindDeep, targetReview, targetRequest},
	} {
		checkLeaderAskOff(t, p, c.who, c.kind, c.target, c.next)
	}
}

// checkLeaderAskOff: who, in a run of kind, asks off its flagged instruction of target, is refused one without the flag and one
// of next, and reads the ask.
func checkLeaderAskOff(t *testing.T, p *Patrol, who, kind, target, next string) {
	t.Helper()

	repos := func(target string) []string {
		if target == targetIssueTriage {
			return nil
		}

		return []string{"a"}
	}

	ctx := t.Context()
	flagged := addFlagged(t, p, who+" does it", target, repos(target)...)
	plain, err := p.instructions.Add(ctx, who+" always", "", target, repos(target), "user", false)
	noErr(t, err)

	other := addFlagged(t, p, "not "+who, next, repos(next)...)

	run := area.Run{Area: who, Kind: kind, Output: area.Output{Actions: []area.Action{
		{Do: area.DoAskOff, Instruction: flagged, Text: "did it"},
		{Do: area.DoAskOff, Instruction: plain, Text: "no flag"},
		{Do: area.DoAskOff, Instruction: other, Text: "not mine"},
	}}}

	o := p.carryOut(ctx, &run)
	if len(o.Actions) != 1 || len(o.Errors) != 2 || !strings.Contains(o.Errors[0], "does not allow asking") ||
		!strings.Contains(o.Errors[1], "not for this reader") {
		t.Fatalf("%s: outcome %+v", who, o)
	}

	if x := wantState(t, p, flagged, instruction.StateOffAsked); x.Reason != "did it" || x.Asker != who {
		t.Errorf("%s: instruction %+v", who, x)
	}

	var b strings.Builder

	noErr(t, p.areaBrief().Instructions(ctx, &b, p.areaBrief().ReaderOfAgent(who, kind), instruction.WayRules))

	if who == leader.Foreman {
		noErr(t, p.briefRequests(ctx, &b))
	}

	if !strings.Contains(b.String(), "[off-asked] "+who+" does it") || strings.Contains(b.String(), "not "+who) {
		t.Errorf("%s: brief\n%s", who, b.String())
	}
}

func TestForemanRejectIsAnUnknownAction(t *testing.T) {
	t.Parallel()

	p, store, _, prop := waitingLane(t)
	ctx := t.Context()

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API")})
	if err != nil {
		t.Fatal(err)
	}

	run := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: ids[0], Do: area.DoReject, Proposal: prop},
	}}}
	if o := p.carryOut(ctx, &run); len(o.Actions) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "unknown action") {
		t.Fatalf("outcome %+v", o)
	}

	if got, _ := store.Get(ctx, prop); got.State != proposal.Waiting {
		t.Fatalf("the foreman's reject left %s", got.State)
	}
}

func TestForemanRetryOfTestReachesTheTester(t *testing.T) {
	t.Parallel()

	p := designPatrol(t)
	ctx := t.Context()

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API")})
	if err != nil {
		t.Fatal(err)
	}

	if err = p.tracker.SetState(ctx, ids[0], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	run := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: ids[0], Do: area.DoRetry, Step: tracker.StepTest, Text: "run devkube up --tools"},
	}}}
	if o := p.carryOut(ctx, &run); len(o.Actions) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	if step, _, _, rerr := p.tracker.Retried(ctx, ids[0]); rerr != nil || step != tracker.StepTest {
		t.Errorf("retried %q %v", step, rerr)
	}

	brief, err := p.tracker.Brief(ctx, ids[0], tracker.RoleTester)
	if err != nil || !strings.Contains(brief, "run devkube up --tools") {
		t.Errorf("tester brief %v\n%s", err, brief)
	}
}

// retryAfterComment has the user comment on a new issue, the steward's run started at `started` retry it, and returns
// the conversation.
func retryAfterComment(t *testing.T, p *Patrol, started int64) []tracker.Comment {
	t.Helper()

	ctx := t.Context()
	id := fileBug(t, p, "Retried")

	if _, err := p.tracker.AddComment(ctx, id, tracker.AuthorUser, "why?", 0); err != nil {
		t.Fatal(err)
	}

	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Started: started, Output: area.Output{Actions: []area.Action{
		{Item: id, Do: area.DoRetry, Step: tracker.StepTriage, Text: "gate fixed"},
	}}}

	if o := p.carryOut(ctx, &run); len(o.Actions) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	if step, _, _, err := p.tracker.Retried(ctx, id); err != nil || step != tracker.StepTriage {
		t.Errorf("retried %q %v", step, err)
	}

	cs, err := p.tracker.Comments(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	return cs
}

func TestLeaderRetryAnswersComments(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)

	cs := retryAfterComment(t, p, time.Now().Unix()+60)
	if len(cs) != 2 || cs[1].ReplyTo != cs[0].ID || cs[1].Body != "gate fixed" || len(tracker.Unanswered(cs)) != 0 {
		t.Errorf("a comment before the run: %+v", cs)
	}

	if cs = retryAfterComment(t, p, 1); len(tracker.Unanswered(cs)) != 1 {
		t.Errorf("a comment after the run started: %+v", cs)
	}
}

func TestLeaderCommentReplyAnswersAllOpen(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	id := fileBug(t, p, "Two comments")

	first, err := p.tracker.AddComment(ctx, id, tracker.AuthorUser, "one", 0)
	if err != nil {
		t.Fatal(err)
	}

	second, err := p.tracker.AddComment(ctx, id, tracker.AuthorUser, "two", 0)
	if err != nil {
		t.Fatal(err)
	}

	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Started: time.Now().Unix() + 60, Output: area.Output{
		Actions: []area.Action{{Item: id, Do: area.DoComment, Reply: second, Text: "both done"}},
	}}

	if o := p.carryOut(ctx, &run); len(o.Actions) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	cs, err := p.tracker.Comments(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if open := tracker.Unanswered(cs); len(open) != 0 {
		t.Errorf("open after the reply: %+v", open)
	}

	var line string

	for _, c := range cs {
		if c.ReplyTo == first {
			line = c.Body
		}
	}

	if line != "Answered above." {
		t.Errorf("reply to the first comment %q", line)
	}
}

func TestStewardAskGoesToTheSageAndBack(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	id := fileBug(t, p, "Blocked")

	var asked []string

	p.ask = func(_ context.Context, c *expert.Caller, agent, _, question string) (*expert.Call, error) {
		asked = append(asked, fmt.Sprintf("%s %d %s: %s", agent, c.Item, c.Agent, question))

		return &expert.Call{Agent: agent, Answer: &expert.Answer{Result: expert.ResAnswer, Answer: "keep it"}}, nil
	}

	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Session: "area:steward:7",
		Output: area.Output{Actions: []area.Action{{Item: id, Do: area.DoAsk, Text: "keep the flag?"}}}}

	if o := p.carryOut(ctx, &run); len(o.Actions) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	p.inflight.Wait()

	msgs, err := p.areaRuns().Messages(ctx, area.Steward, 10, true)
	if err != nil || len(msgs) != 1 || !strings.HasPrefix(msgs[0].Body, fmt.Sprintf("#%d sage: answer: keep it", id)) {
		t.Fatalf("messages %+v %v", msgs, err)
	}

	if len(asked) != 1 || !strings.HasPrefix(asked[0], fmt.Sprintf("sage %d steward: ", id)) || !strings.Contains(asked[0], "keep the flag?") {
		t.Fatalf("asked %q", asked)
	}
}

func TestCommentOnAKeptCardAsksTheSageFirst(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	id := fileBug(t, p, "Blocked")
	x := &area.Action{Item: id, Do: area.DoComment, Text: "which way?"}
	kept := "review still blocked after 2 rounds; " + flow.KeptCard

	for _, c := range []struct {
		held, want string
	}{{"", area.DoComment}, {"coder blocked: x", area.DoComment}, {kept, area.DoAsk}} {
		if do, err := p.leaderDo(ctx, x, c.held); err != nil || do != c.want {
			t.Errorf("held %q: %s %v, want %s", c.held, do, err, c.want)
		}
	}

	call := &expert.Call{Agent: expert.Sage, Caller: expert.Caller{Item: id}, Question: "which way?"}

	var err error
	if call.Delivery, err = p.openCall(ctx, call, "ask:sage:1"); err != nil {
		t.Fatal(err)
	}

	call.Answer = &expert.Answer{Result: expert.ResAnswer, Answer: "split it"}

	if err = p.settleCall(ctx, call); err != nil {
		t.Fatal(err)
	}

	if _, err = journal.Record(ctx, p.db, call.Event("ask:sage:1")); err != nil {
		t.Fatal(err)
	}

	if do, err := p.leaderDo(ctx, x, kept); err != nil || do != area.DoComment {
		t.Fatalf("after the sage answered: %s %v", do, err)
	}
}

// questionedIssue is an issue in work whose code step ended with a question the runner holds for the steward, and that step.
func questionedIssue(t *testing.T, p *Patrol) (id, step int64) {
	t.Helper()

	ctx := t.Context()
	id = fileBug(t, p, "Asks")
	g := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}

	noErr(t, p.tracker.PutGroom(ctx, id, tracker.RoleLead, g))
	noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st, err := p.tracker.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResQuestion, Output: tracker.Output{Question: "a or b?"}})
	noErr(t, err)

	p.runner.Tick(ctx)

	if held := p.runner.Held()[id]; !flow.Questioned(held) {
		t.Fatalf("held %q, want the code question", held)
	}

	return id, st.ID
}

// stewardActs carries out the steward's one action on item id.
func stewardActs(t *testing.T, p *Patrol, id int64, x *area.Action) area.Outcome {
	t.Helper()

	x.Item = id
	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{*x}}}

	return p.carryOut(t.Context(), &run)
}

func TestCommentOnAStepQuestionIsRefused(t *testing.T) { //nolint:paralleltest // its writes slow the timing tests of the package
	p, ctx := stewardPatrol(t), t.Context()
	id, _ := questionedIssue(t, p)
	refusal := errAskUser.Error()

	if o := stewardActs(t, p, id, &area.Action{Do: area.DoComment, Text: "a or b?"}); len(o.Errors) != 1 ||
		!strings.Contains(o.Errors[0], refusal) {
		t.Fatalf("a bare comment on the question: %+v", o)
	}

	msgs, err := p.areaRuns().Messages(ctx, area.Steward, 10, true)
	if err != nil || !slices.ContainsFunc(msgs, func(m area.Message) bool { return strings.Contains(m.Body, refusal) }) {
		t.Fatalf("the refusal is not told back: %+v %v", msgs, err)
	}

	user, err := p.tracker.AddComment(ctx, id, tracker.AuthorUser, "which one?", 0)
	noErr(t, err)

	if o := stewardActs(t, p, id, &area.Action{Do: area.DoComment, Text: "a", Reply: user}); len(o.Errors) != 0 {
		t.Fatalf("a reply on the question: %+v", o)
	}
}

func TestLeaderCommentWithCommandIsRefused(t *testing.T) { //nolint:paralleltest // its writes slow the timing tests of the package
	p, ctx := stewardPatrol(t), t.Context()
	id := fileBug(t, p, "Needs a run")
	text := "run this:\n```bash\nmake vendor\n```"

	if o := stewardActs(t, p, id, &area.Action{Do: area.DoComment, Text: text}); len(o.Errors) != 1 ||
		!strings.Contains(o.Errors[0], errCommentCommand.Error()) {
		t.Fatalf("a bare comment with a command: %+v", o)
	}

	if comments, err := p.tracker.Comments(ctx, id); err != nil || len(comments) != 0 {
		t.Fatalf("the refused comment is posted: %+v %v", comments, err)
	}

	msgs, err := p.areaRuns().Messages(ctx, area.Steward, 10, true)
	if err != nil || !slices.ContainsFunc(msgs, func(m area.Message) bool { return strings.Contains(m.Body, "`asks`") }) {
		t.Fatalf("the leader is not told to use asks: %+v %v", msgs, err)
	}

	user, err := p.tracker.AddComment(ctx, id, tracker.AuthorUser, "which command?", 0)
	noErr(t, err)

	if o := stewardActs(t, p, id, &area.Action{Do: area.DoComment, Text: text, Reply: user}); len(o.Errors) != 0 {
		t.Fatalf("a reply with a code block: %+v", o)
	}
}

func TestStewardAskUserFilesTheAsk(t *testing.T) { //nolint:paralleltest // its writes slow the timing tests of the package
	p := stewardPatrol(t)
	id, step := questionedIssue(t, p)
	opts := []area.AskOption{{Key: "A", Label: "a (my pick)"}, {Key: "B", Label: "b"}}

	if o := stewardActs(t, p, id, &area.Action{Do: area.DoAskUser, Text: "a or b?", Options: opts}); len(o.Errors) != 0 ||
		len(o.Actions) != 1 {
		t.Fatalf("ask-user: %+v", o)
	}

	asks, err := p.tracker.Asks(t.Context(), id)
	if err != nil || len(asks) != 1 || asks[0].Step != step || len(asks[0].Options) != 3 {
		t.Fatalf("asks %+v %v", asks, err)
	}
}

func TestStewardAskUserAsIsAfterTwoRefusals(t *testing.T) { //nolint:paralleltest // its writes slow the timing tests of the package
	p := stewardPatrol(t)
	id, _ := questionedIssue(t, p)
	inline := "Запусти scripts/patrol cmux get tree и пришли вывод."
	act := &area.Action{Do: area.DoAskUser, Text: inline, Options: []area.AskOption{{Key: "A", Label: "done"}}}

	for k, refused := range []bool{true, true, false, true} {
		o := stewardActs(t, p, id, act)
		if got := len(o.Errors) != 0; got != refused {
			t.Fatalf("ask-user %d: %+v, want refused %v", k+1, o, refused)
		}
	}

	asks, err := p.tracker.Asks(t.Context(), id)
	if err != nil || len(asks) != 1 || asks[0].Question != inline {
		t.Fatalf("asks %+v %v, want the third ask-user's text unchanged", asks, err)
	}
}

// reviewedIssue is an issue in work with a finished code round and rounds review rounds that found a blocker.
func reviewedIssue(t *testing.T, p *Patrol, rounds int) int64 {
	t.Helper()

	ctx := t.Context()
	id := fileBug(t, p, "Reviewed")
	g := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}

	for _, err := range []error{p.tracker.PutGroom(ctx, id, tracker.RoleLead, g),
		p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{})} {
		if err != nil {
			t.Fatal(err)
		}
	}

	round := func(step, role, result string, out tracker.Output) {
		st, err := p.tracker.StartStep(ctx, id, step, role, tracker.Tier{})
		if err != nil {
			t.Fatal(err)
		}

		if _, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: result, Output: out}); err != nil {
			t.Fatal(err)
		}
	}

	round(tracker.StepCode, tracker.RoleCoder, tracker.ResDone, tracker.Output{})

	for range rounds {
		round(tracker.StepReview, tracker.RoleReviewer, tracker.ResFindings,
			tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Path: "a.go", Line: 3, Text: "nil deref"}}})
	}

	return id
}

func TestLeaderAccept(t *testing.T) { //nolint:paralleltest // its writes slow the timing tests of the package
	p, ctx := stewardPatrol(t), t.Context()
	id := reviewedIssue(t, p, 2)

	accept := func(who string) area.Outcome {
		run := area.Run{Area: who, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
			{Item: id, Do: area.DoAccept, Text: "good enough"}}}}

		return p.carryOut(ctx, &run)
	}

	if o := accept(leader.Foreman); len(o.Actions) != 0 || len(o.Errors) != 1 || acceptedOf(t, p, id) != nil {
		t.Fatalf("the foreman's accept: %+v", o)
	}

	if o := accept(area.Steward); len(o.Actions) != 1 || len(o.Errors) != 0 || acceptedOf(t, p, id) == nil {
		t.Fatalf("the steward's accept: %+v", o)
	}

	child := childOf(t, p, id)
	if child == nil {
		t.Fatal("no child of the accept")
	}

	for _, want := range []string{"blocker", "nil deref"} {
		if !strings.Contains(child.Body, want) {
			t.Errorf("the child lacks %q: %s", want, child.Body)
		}
	}
}

// waitingOnWontfix is an issue waiting on a dep that ended wontfix, and the dep.
func waitingOnWontfix(t *testing.T, p *Patrol) (id, dep int64) {
	t.Helper()

	ctx := t.Context()
	ids := make([]int64, 2)

	for k, title := range []string{"dep", "waiter"} {
		var err error

		ids[k], err = p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
		if err != nil {
			t.Fatal(err)
		}
	}

	dep, id = ids[0], ids[1]
	g := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Deps: []int64{dep},
		Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}

	if err := p.tracker.PutGroom(ctx, id, tracker.RoleLead, g); err != nil {
		t.Fatal(err)
	}

	if err := p.tracker.SetState(ctx, dep, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	return id, dep
}

func TestStewardDropDepAction(t *testing.T) { //nolint:paralleltest // its writes slow the timing tests of the package
	p, ctx := stewardPatrol(t), t.Context()
	id, dep := waitingOnWontfix(t, p)

	drop := func(who string) area.Outcome {
		run := area.Run{Area: who, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
			{Item: id, Do: area.DoDropDep, Dep: dep, Text: "not needed"}}}}

		return p.carryOut(ctx, &run)
	}

	stateOf := func() tracker.State {
		it, err := p.tracker.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}

		return it.State
	}

	if o := drop(leader.Foreman); len(o.Actions) != 0 || len(o.Errors) != 1 || stateOf() != tracker.StateWaiting {
		t.Fatalf("the foreman's drop-dep: %+v", o)
	}

	if o := drop(area.Steward); len(o.Actions) != 1 || len(o.Errors) != 0 || stateOf() != tracker.StateGroomed {
		t.Fatalf("the steward's drop-dep: %+v", o)
	}
}

func acceptedOf(t *testing.T, p *Patrol, id int64) *tracker.Accepted {
	t.Helper()

	a, err := p.tracker.Accepted(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	return a
}

// childOf is the issue filed with parent id, nil for none.
func childOf(t *testing.T, p *Patrol, id int64) *tracker.Item {
	t.Helper()

	all, err := p.tracker.List(t.Context(), tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	if err != nil {
		t.Fatal(err)
	}

	for k := range all {
		if all[k].Parent == id {
			return &all[k]
		}
	}

	return nil
}

func TestStewardRetryIsRefusedAtTheSecondCap(t *testing.T) { //nolint:paralleltest // its writes slow the timing tests of the package
	p, ctx := stewardPatrol(t), t.Context()
	capped, below := reviewedIssue(t, p, flow.DefaultLimits().RoundsUser), reviewedIssue(t, p, flow.DefaultLimits().RoundsUser-1)

	run := area.Run{Area: area.Steward, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: capped, Do: area.DoRetry, Step: tracker.StepReview, Text: "again"},
		{Item: capped, Do: area.DoRetry, Step: tracker.StepCode, Text: "again"},
		{Item: capped, Do: area.DoRetry, Step: tracker.StepChecks, Text: "again"},
		{Item: below, Do: area.DoRetry, Step: tracker.StepReview, Text: "again"},
	}}}

	o := p.carryOut(ctx, &run)
	if len(o.Actions) != 2 || len(o.Errors) != 2 || !strings.Contains(o.Errors[0], "reached 6 rounds") {
		t.Fatalf("outcome %+v", o)
	}

	if step, _, _, err := p.tracker.Retried(ctx, capped); err != nil || step != tracker.StepChecks {
		t.Errorf("the refused retries recorded %q, %v; the checks retry stands", step, err)
	}

	if step, _, _, err := p.tracker.Retried(ctx, below); err != nil || step != tracker.StepReview {
		t.Errorf("below the cap %q, %v", step, err)
	}
}

func TestStewardRetryStatesFilesOutsideThePlan(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	id, _ := questionedIssue(t, p)
	held := codeAsks + "a or b?"
	retry := func(who, step string, files []string) (string, error) {
		return p.stewardFiles(ctx, who, &area.Action{Item: id, Do: area.DoRetry, Step: step, Text: "take a", Files: files}, step, held)
	}

	if _, err := retry(area.Steward, tracker.StepCode, nil); !errors.Is(err, errRetryRefused) {
		t.Errorf("a code retry on a code question without files: %v, want refused", err)
	}

	for _, c := range []struct {
		who   string
		files []string
	}{{area.Steward, []string{}}, {area.Steward, []string{"a.go", "a_test.go", "go.sum"}}, {leader.Foreman, nil}} {
		if text, err := retry(c.who, tracker.StepCode, c.files); err != nil || text != "take a" {
			t.Errorf("%s files %v: %q %v, want the retry as it is", c.who, c.files, text, err)
		}
	}

	if _, err := retry(area.Steward, tracker.StepCode, []string{"b.go"}); err != nil {
		t.Errorf("a code retry adding an ordinary file: %v", err)
	}

	for _, f := range []string{"CLAUDE.md", "scripts/g.sh"} {
		if _, err := retry(area.Steward, tracker.StepCode, []string{"a.go", f}); !errors.Is(err, errRetryRefused) ||
			!strings.Contains(err.Error(), f+" lie outside the plan: retry groom") {
			t.Errorf("a code retry adding %s: %v, want refused naming it and groom", f, err)
		}
	}

	if text, err := retry(area.Steward, tracker.StepGroom, []string{"CLAUDE.md"}); err != nil ||
		text != "take a\nName these files in the groom's `fix`: CLAUDE.md" {
		t.Errorf("a groom retry with files: %q %v", text, err)
	}
}

func TestStewardPromptsCarryTheMessagesAndTheBoard(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	a := &p.cfg.Areas[1]

	fileBug(t, p, "Fix the gate")

	msg, err := p.areaBrief().Prompt(ctx, a, &area.Run{ID: 3, Area: area.Steward, Kind: area.KindMessage},
		[]area.Message{{ID: 1, Author: patrolName, Body: "#1 needs you: coder blocked"}})
	if err != nil || !strings.Contains(msg, "## On call") || !strings.Contains(msg, "patrol: #1 needs you: coder blocked") ||
		!strings.Contains(msg, "`actions`") || !strings.Contains(msg, "scripts/patrol ask AGENT") {
		t.Fatalf("message prompt:\n%s\n%v", msg, err)
	}

	deep, err := p.areaBrief().Prompt(ctx, a, &area.Run{ID: 4, Area: area.Steward, Kind: area.KindDeep}, nil)
	if err != nil || !strings.Contains(deep, "## Deep pass") || !strings.Contains(deep, "#1 Fix the gate [new]") {
		t.Fatalf("deep prompt:\n%s\n%v", deep, err)
	}
}

func TestLeaderCallPromptCarriesFailures(t *testing.T) {
	t.Parallel()

	p := foremanPatrol(t)
	for _, agent := range []string{area.Steward, leader.Inspector} {
		p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: agent, Title: agent, Scope: area.ScopeAny, Deep: 6 * time.Hour})
	}

	failJob(t, p, "check-app", "FAIL TestX")
	failJob(t, p, "disk", "disk is full")

	msgs := queuedMessages(t, p)
	if len(msgs) != 2 {
		t.Fatalf("queued %+v", msgs)
	}

	landedIssue(t, p, "Landed unchecked", time.Now())

	leaders := 0

	for i := range p.cfg.Areas {
		if a := &p.cfg.Areas[i]; a.Agent == area.Steward || a.Agent == leader.Foreman || a.Agent == leader.Inspector {
			leaders++

			checkLeaderCallPrompt(t, p, a, msgs)
		}
	}

	if leaders != 3 {
		t.Fatalf("checked %d leaders", leaders)
	}
}

// checkLeaderCallPrompt: a's call run after a deep pass reads the failures and nothing of a deep pass.
func checkLeaderCallPrompt(t *testing.T, p *Patrol, a *area.Area, msgs []area.Message) {
	t.Helper()

	endDeep(t, p, a.Agent, "read the gate")

	run := &area.Run{ID: 30, Area: a.Agent, Kind: area.KindCall}

	prompt, err := p.areaBrief().Prompt(t.Context(), a, run, msgs)
	noErr(t, err)

	wantAll(t, prompt, "Follow your On call section", "FAIL TestX", "disk is full")

	for i := range msgs {
		wantAll(t, prompt, fmt.Sprintf("## Q%d ", msgs[i].ID), strings.TrimSpace(msgs[i].Body))
	}

	for _, deep := range []string{"Follow your Deep pass section", "last deep pass", "Landed issues you have not checked",
		"Stuck stages", "Purged tasks to read", "No part is stuck."} {
		if strings.Contains(prompt, deep) {
			t.Errorf("%s call prompt holds %q", a.Agent, deep)
		}
	}

	if run.Daily {
		t.Errorf("%s call run marked daily", a.Agent)
	}
}

func writeNotes(t *testing.T, p *Patrol, agent, text string) string {
	t.Helper()

	dir := filepath.Join(p.paths.Root, "_work", "team", agent)
	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, "notes.md"), []byte(text), 0o600))

	return dir
}

func TestPromptsCarryNotes(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	keeper, steward := &p.cfg.Areas[0], &p.cfg.Areas[1]
	msgs := []area.Message{{ID: 1, Author: "user", Body: "hi"}}

	keeperDir := writeNotes(t, p, "keeper", "keeper remembers the flaky disk job")
	stewardDir := writeNotes(t, p, area.Steward, "steward owes the sage an answer")

	for _, c := range []struct {
		a     *area.Area
		kind  string
		dir   string
		notes string
	}{
		{keeper, area.KindDeep, keeperDir, "keeper remembers the flaky disk job"},
		{keeper, area.KindCall, keeperDir, "keeper remembers the flaky disk job"},
		{keeper, area.KindMessage, keeperDir, "keeper remembers the flaky disk job"},
		{steward, area.KindDeep, stewardDir, "steward owes the sage an answer"},
		{steward, area.KindMessage, stewardDir, "steward owes the sage an answer"},
	} {
		prompt, err := p.areaBrief().Prompt(ctx, c.a, &area.Run{ID: 5, Area: c.a.Agent, Kind: c.kind}, msgs)
		if err != nil || !strings.Contains(prompt, "Your folder: "+c.dir+".") || !strings.Contains(prompt, "Your `notes.md`:\n"+c.notes) ||
			!strings.Contains(prompt, "`Next run:`") {
			t.Errorf("%s %s prompt lacks its notes: %v\n%s", c.a.Agent, c.kind, err, prompt)
		}

		if strings.Contains(prompt, "steward owes") != (c.a == steward) {
			t.Errorf("%s %s prompt holds another agent's notes", c.a.Agent, c.kind)
		}
	}
}

func TestPromptNotesEdges(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	keeper := &p.cfg.Areas[0]
	run := &area.Run{ID: 5, Area: "keeper", Kind: area.KindCall}

	prompt, err := p.areaBrief().Prompt(ctx, keeper, run, nil)
	if err != nil || !strings.Contains(prompt, "Your folder: ") || strings.Contains(prompt, "`notes.md`:") {
		t.Errorf("an absent notes file: %v\n%s", err, prompt)
	}

	wantLongNotes(t, p)

	whole := strings.Repeat("x", areabrief.NotesMax)
	writeNotes(t, p, "keeper", whole+"\n")

	prompt, err = p.areaBrief().Prompt(ctx, keeper, run, nil)
	if err != nil || !strings.Contains(prompt, "Your `notes.md`:\n"+whole+"\n") || strings.Contains(prompt, "over the limit") {
		t.Errorf("a notes file at the limit not shown whole: %v", err)
	}
}

// wantLongNotes checks every run kind of an agent and a leader on a notes file over the limit.
func wantLongNotes(t *testing.T, p *Patrol) {
	t.Helper()

	// The odd first and last bytes put both cuts inside a two-byte letter.
	long := "H" + strings.Repeat("ж", areabrief.NotesMax) + "T"
	side := strings.Repeat("ж", areabrief.NotesSide/2-1)
	shown := fmt.Sprintf("Your `notes.md`:\nH%s\n… %d bytes left out …\n%sT\n", side, len(long)-2*(areabrief.NotesSide-1), side)
	size := fmt.Sprintf("Your `notes.md` is %d bytes, over the limit of %d: only its start and end are shown", len(long), areabrief.NotesMax)

	for _, a := range []*area.Area{&p.cfg.Areas[0], &p.cfg.Areas[1]} {
		file := filepath.Join(writeNotes(t, p, a.Agent, long), "notes.md")

		for _, kind := range []string{area.KindDeep, area.KindCall, area.KindMessage} {
			prompt, err := p.areaBrief().Prompt(t.Context(), a, &area.Run{ID: 5, Area: a.Agent, Kind: kind, Head: "h"}, nil)
			noErr(t, err)
			wantAll(t, prompt, shown, size, "the whole file is "+file+".")

			if deep := kind == area.KindDeep; strings.Contains(prompt, areabrief.NotesCompact) != deep {
				t.Errorf("%s %s prompt: compaction demand %t, want %t", a.Agent, kind, !deep, deep)
			}

			if !utf8.ValidString(prompt) {
				t.Errorf("%s %s prompt is not valid UTF-8", a.Agent, kind)
			}
		}

		if data, err := os.ReadFile(file); err != nil || string(data) != long {
			t.Errorf("%s notes file changed: %v", a.Agent, err)
		}
	}
}

func TestClipKeepsRunes(t *testing.T) {
	t.Parallel()

	for n, want := range map[int]string{2: "a\n…", 3: "aж\n…", 4: "aж\n…", 5: "aжж"} {
		if got := areabrief.Clip("aжж", n); got != want {
			t.Errorf("clip at %d: %q, want %q", n, got, want)
		}
	}

	if got := areabrief.Clip("жж", 1); got != "\n…" {
		t.Errorf("clip inside the first rune: %q", got)
	}
}

func TestPromptNotesSkipSymlinks(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	keeper := &p.cfg.Areas[0]
	run := &area.Run{ID: 5, Area: "keeper", Kind: area.KindCall}
	outside := filepath.Join(t.TempDir(), "outside")
	noErr(t, os.MkdirAll(outside, 0o755))
	noErr(t, os.WriteFile(filepath.Join(outside, "notes.md"), []byte("outside the folder"), 0o600))

	dir := writeNotes(t, p, "keeper", "own")
	noErr(t, os.Remove(filepath.Join(dir, "notes.md")))
	noErr(t, os.Symlink(filepath.Join(outside, "notes.md"), filepath.Join(dir, "notes.md")))

	prompt, err := p.areaBrief().Prompt(ctx, keeper, run, nil)
	if err != nil || strings.Contains(prompt, "outside the folder") {
		t.Errorf("a symlinked notes file read: %v\n%s", err, prompt)
	}

	noErr(t, os.RemoveAll(dir))
	noErr(t, os.Symlink(outside, dir))

	prompt, err = p.areaBrief().Prompt(ctx, keeper, run, nil)
	if err != nil || strings.Contains(prompt, "outside the folder") {
		t.Errorf("a symlinked folder read: %v\n%s", err, prompt)
	}
}

func endDeep(t *testing.T, p *Patrol, agent, report string) {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), agent, area.KindDeep, "h", nil)
	noErr(t, err)

	run.Result, run.Output.Report = area.ResFindings, report
	noErr(t, p.areaRuns().End(t.Context(), &run))
}

func TestDeepPromptsCarryLastReport(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()

	for _, a := range []*area.Area{&p.cfg.Areas[0], &p.cfg.Areas[1]} {
		deep := &area.Run{ID: 20, Area: a.Agent, Kind: area.KindDeep, Head: "h"}

		first, err := p.areaBrief().Prompt(ctx, a, deep, nil)
		if err != nil || strings.Contains(first, "last deep pass") {
			t.Fatalf("%s first deep pass: %v\n%s", a.Agent, err, first)
		}

		endDeep(t, p, a.Agent, "read the gate twice, filed nothing")

		again, err := p.areaBrief().Prompt(ctx, a, deep, nil)
		if err != nil || !strings.Contains(again, "reported:\nread the gate twice, filed nothing") {
			t.Errorf("%s deep prompt lacks the last report: %v\n%s", a.Agent, err, again)
		}

		call, err := p.areaBrief().Prompt(ctx, a, &area.Run{ID: 21, Area: a.Agent, Kind: area.KindMessage}, []area.Message{{ID: 1, Body: "hi"}})
		if err != nil || strings.Contains(call, "last deep pass") {
			t.Errorf("%s message prompt holds the deep report: %v", a.Agent, err)
		}
	}
}

func TestLeaderReadsItsInstructions(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()
	addFlagged(t, p, "Name the area.", targetIssueTriage)
	addFlagged(t, p, "Drop the old client.", targetRequest, "a")

	msg, err := p.areaBrief().Prompt(ctx, &p.cfg.Areas[1], &area.Run{ID: 3, Area: area.Steward, Kind: area.KindMessage},
		[]area.Message{{ID: 1, Author: patrolName, Body: "hi"}})
	if err != nil || !strings.Contains(msg, "- #1 [on] Name the area. (to issues.triage, by user)") || strings.Contains(msg, "old client") {
		t.Fatalf("the steward's instructions:\n%s\n%v", msg, err)
	}

	p = instruct(t, foremanPatrol(t))
	foreman, _ := p.cfg.Areas.Get(leader.Foreman)

	addFlagged(t, p, "Drop the old client.", targetRequest, "a", "b")
	addFlagged(t, p, "Name the area.", targetIssueTriage)

	deep, err := p.areaBrief().Prompt(ctx, &foreman, &area.Run{ID: 4, Area: leader.Foreman, Kind: area.KindDeep}, nil)
	if err != nil || !strings.Contains(deep, "a:\n- #1 [on] Drop the old client.") || strings.Contains(deep, "Name the area.") {
		t.Fatalf("the foreman's deep pass:\n%s\n%v", deep, err)
	}
}

func fileBug(t *testing.T, p *Patrol, title string) int64 {
	t.Helper()

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: title})
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestForemanThreadsAction(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API")})
	if err != nil {
		t.Fatal(err)
	}

	part, bug := ids[0], fileBug(t, p, "A bug")
	sorted := &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Fix: true, Note: "rename it"}, {ID: "d2"}}}

	run := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: part, Do: area.DoThreads, Threads: sorted},
		{Item: bug, Do: area.DoThreads, Threads: sorted},
		{Item: part, Do: area.DoThreads},
		{Do: area.DoHold, Task: "DEMO-1", Text: "the Jira issue went back to To Do"},
		{Item: bug, Do: area.DoComment, Text: "not mine"},
	}}}

	if o := p.carryOut(ctx, &run); len(o.Actions) != 2 || len(o.Errors) != 3 {
		t.Fatalf("outcome %+v", o)
	}

	checkThreadsDoc(t, p, part)
	checkHold(t, p, &run)
}

// teamReviewPart files a working part of DEMO-1 whose MR is number 1 on a fake GitLab serving discussions.
func teamReviewPart(t *testing.T, mr bool, discussions string) (p *Patrol, part int64) {
	t.Helper()

	p, ctx := designPatrol(t), t.Context()
	cfg := &gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}, Parallel: 2}

	p.gitlab = gitlab.NewWithHTTP(cfg, &http.Client{Transport: &fakeGL{discussions: map[string]string{"1": discussions}}})

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API")})
	if err != nil {
		t.Fatal(err)
	}

	if err = p.tracker.SetState(ctx, ids[0], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	i, err := p.tracker.Get(ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}

	i.Shape.TeamReview = false

	if err = p.tracker.SetShape(ctx, ids[0], &i.Shape); err != nil {
		t.Fatal(err)
	}

	if mr {
		if err = p.tracker.SetMR(ctx, ids[0], tracker.RolePatrol, glWeb+"1"); err != nil {
			t.Fatal(err)
		}
	}

	return p, ids[0]
}

func TestForemanRetryTeamReviewReadsMRThreads(t *testing.T) {
	t.Parallel()

	p, part := teamReviewPart(t, true, `[
		{"id":"d1","notes":[{"id":1,"author":{"username":"anna"},"resolvable":true,"resolved":false,"created_at":"2026-01-01T00:00:00Z",
			"body":"why retry?","position":{"new_path":"lesson/retry.go","new_line":42}}]},
		{"id":"d2","notes":[{"id":2,"author":{"username":"otto"},"resolvable":true,"resolved":false,"created_at":"2026-01-01T00:00:00Z",
			"body":"rename","position":{"new_path":"lesson/report.go","new_line":18}}]},
		{"id":"d3","notes":[{"id":3,"author":{"username":"anna"},"resolvable":true,"resolved":true,"created_at":"2026-01-01T00:00:00Z",
			"body":"done","position":{"new_path":"lesson/x.go","new_line":1}}]}]`)
	ctx := t.Context()

	run := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: part, Do: area.DoRetry, Step: tracker.StepTeamReview, Text: "answer the MR threads"},
	}}}
	if o := p.carryOut(ctx, &run); len(o.Actions) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	i, err := p.tracker.Get(ctx, part)
	if err != nil || !i.Shape.TeamReview {
		t.Fatalf("shape %+v %v, want the team review on", i.Shape, err)
	}

	if step, _, _, rerr := p.tracker.Retried(ctx, part); rerr != nil || step != tracker.StepTeamReview {
		t.Errorf("retried %q %v", step, rerr)
	}

	want := partflow.ThreadLine("d1", "anna", "lesson/retry.go", 42, "anna: why retry?") + "\n" +
		partflow.ThreadLine("d2", "otto", "lesson/report.go", 18, "otto: rename")
	wantKept(t, p, want)
}

// wantKept checks that the one event kept is the team review's threads with the report.
func wantKept(t *testing.T, p *Patrol, report string) {
	t.Helper()

	kept, err := p.tracker.KeptEvents(t.Context())
	if err != nil || len(kept) != 1 || kept[0].Step != tracker.StepTeamReview || kept[0].End.Result != tracker.ResThreads {
		t.Fatalf("kept %+v %v, want one team review threads event", kept, err)
	}

	if got := kept[0].End.Output.Report; got != report {
		t.Errorf("report %q, want %q", got, report)
	}
}

func TestPartThreadsCommand(t *testing.T) {
	t.Parallel()

	const open = `[{"id":"d1","notes":[{"id":1,"author":{"username":"anna"},"resolvable":true,"created_at":"2026-01-01T00:00:00Z",
		"body":"why retry?","position":{"new_path":"lesson/retry.go","new_line":42}}]}]`

	for name, tc := range map[string]struct {
		discussions string
		intake      bool
		before      func(ctx context.Context, p *Patrol, part int64) error
		refused     bool
		run         tracker.Run
	}{
		"intake off": {discussions: open, run: tracker.RunStart},
		"intake on":  {discussions: open, intake: true, run: tracker.RunAuto},
		"stopped task": {discussions: open, intake: true, run: tracker.RunStart, before: func(ctx context.Context, p *Patrol, _ int64) error {
			return p.tasks.SetRun(ctx, "DEMO-1", tracker.RunStop, userName)
		}},
		"no open thread": {discussions: `[]`, refused: true, run: tracker.RunAuto},
		"code runs": {discussions: open, refused: true, run: tracker.RunAuto, before: func(ctx context.Context, p *Patrol, part int64) error {
			_, err := p.tracker.StartStep(ctx, part, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})

			return err
		}},
		"part asks": {discussions: open, refused: true, run: tracker.RunAuto, before: func(ctx context.Context, p *Patrol, part int64) error {
			return p.tracker.SetState(ctx, part, tracker.RolePatrol, tracker.StateAsking, tracker.Waiting{})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, part := teamReviewPart(t, true, tc.discussions)
			ctx := t.Context()

			if err := p.intake().Set(ctx, leader.Foreman, tc.intake, userName); err != nil {
				t.Fatal(err)
			}

			if err := p.tasks.SetRun(ctx, "DEMO-1", tracker.RunAuto, userName); err != nil {
				t.Fatal(err)
			}

			if tc.before != nil {
				if err := tc.before(ctx, p, part); err != nil {
					t.Fatal(err)
				}
			}

			if err := p.PartCommand(ctx, cmdPartThreads, fmt.Sprintf("%d -- look at d1", part)); (err != nil) != tc.refused {
				t.Fatalf("part-threads: %v, want refused %v", err, tc.refused)
			}

			if run := p.taskRun(ctx, "DEMO-1"); run != tc.run {
				t.Errorf("task run %q, want %q", run, tc.run)
			}

			wantThreadsStarted(t, p, part, !tc.refused)
		})
	}
}

// wantThreadsStarted checks the part's team review, kept threads and user comment after part-threads: all or none of them.
func wantThreadsStarted(t *testing.T, p *Patrol, part int64, started bool) {
	t.Helper()

	i, err := p.tracker.Get(t.Context(), part)
	if err != nil {
		t.Fatal(err)
	}

	cs, err := p.tracker.Comments(t.Context(), part)
	if err != nil {
		t.Fatal(err)
	}

	noted := slices.ContainsFunc(cs, func(c tracker.Comment) bool { return c.Author == tracker.AuthorUser && c.Body == "look at d1" })
	if i.Shape.TeamReview != started || noted != started {
		t.Errorf("team review %v, comments %+v; want both %v", i.Shape.TeamReview, cs, started)
	}

	if started {
		wantKept(t, p, partflow.ThreadLine("d1", "anna", "lesson/retry.go", 42, "anna: why retry?"))

		return
	}

	if kept, err := p.tracker.KeptEvents(t.Context()); err != nil || len(kept) != 0 {
		t.Errorf("kept %+v %v, want none", kept, err)
	}
}

func TestForemanRetryTeamReviewNoMR(t *testing.T) {
	t.Parallel()

	p, part := teamReviewPart(t, false, `[]`)
	ctx := t.Context()

	run := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: part, Do: area.DoRetry, Step: tracker.StepTeamReview},
	}}}
	if o := p.carryOut(ctx, &run); len(o.Actions) != 0 || len(o.Errors) != 1 {
		t.Fatalf("outcome %+v, want the action refused", o)
	}

	i, err := p.tracker.Get(ctx, part)
	if err != nil || i.Shape.TeamReview {
		t.Errorf("shape %+v %v, want the team review off", i.Shape, err)
	}

	if kept, kerr := p.tracker.KeptEvents(ctx); kerr != nil || len(kept) != 0 {
		t.Errorf("kept %+v %v, want none", kept, kerr)
	}

	if step, _, _, rerr := p.tracker.Retried(ctx, part); rerr != nil || step != "" {
		t.Errorf("retried %q %v, want none", step, rerr)
	}
}

func TestForemanThreadsGetPlaces(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API")})
	if err != nil {
		t.Fatal(err)
	}

	part := ids[0]

	if err = p.tracker.SetState(ctx, part, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	st, err := p.tracker.StartStep(ctx, part, tracker.StepTeamReview, tracker.RolePatrol, tracker.Tier{})
	if err != nil {
		t.Fatal(err)
	}

	report := partflow.ThreadLine("d1", "anna", "lesson/retry.go", 42, "why retry?") + "\n" +
		partflow.ThreadLine("d2", "otto", "lesson/report.go", 18, "rename")

	if _, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResThreads, Output: tracker.Output{Report: report}}); err != nil {
		t.Fatal(err)
	}

	sorted := &tracker.Threads{Threads: []tracker.Thread{{ID: "d1", Author: "forged", Note: "reply"}, {ID: "d2"}, {ID: "d3", Note: "gone"}}}
	run := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: part, Do: area.DoThreads, Threads: sorted},
	}}}

	if o := p.carryOut(ctx, &run); len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	var got tracker.Threads

	d, err := p.tracker.LatestDoc(ctx, part, tracker.DocThreads)
	if err != nil || json.Unmarshal(d.Body, &got) != nil {
		t.Fatalf("threads doc %+v %v", d, err)
	}

	want := []tracker.Thread{
		{ID: "d1", Note: "reply", Path: "lesson/retry.go", Line: 42, Author: "anna", Text: "why retry?"},
		{ID: "d2", Path: "lesson/report.go", Line: 18, Author: "otto", Text: "rename"},
		{ID: "d3", Note: "gone"},
	}
	if !slices.Equal(got.Threads, want) {
		t.Fatalf("threads %+v, want %+v", got.Threads, want)
	}
}

func TestForemanThreadsWithoutRound(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, round, post string
		refused           bool
	}{
		{"posted", tracker.ResThreads, tracker.ResPosted, true},
		{"approved", tracker.ResApproved, "", true},
		{"post failed", tracker.ResThreads, tracker.ResFailed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p, part := teamReviewPart(t, false, `[]`)
			ctx := t.Context()

			for _, s := range [][2]string{{tracker.StepTeamReview, tc.round}, {tracker.StepPost, tc.post}} {
				if s[1] == "" {
					continue
				}

				st, err := p.tracker.StartStep(ctx, part, s[0], tracker.RolePatrol, tracker.Tier{})
				if err != nil {
					t.Fatal(err)
				}

				if _, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: s[1]}); err != nil {
					t.Fatal(err)
				}
			}

			run := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
				{Item: part, Do: area.DoThreads, Threads: &tracker.Threads{Threads: []tracker.Thread{{ID: "d1"}}}},
			}}}

			o := p.carryOut(ctx, &run)
			if refused := len(o.Errors) == 1 && strings.Contains(o.Errors[0], errNoRound.Error()); refused != tc.refused {
				t.Fatalf("outcome %+v, want refused %v", o, tc.refused)
			}

			if _, err := p.tracker.LatestDoc(ctx, part, tracker.DocThreads); (err != nil) != tc.refused {
				t.Errorf("threads doc: %v, want stored %v", err, !tc.refused)
			}
		})
	}
}

func TestForemanThreadsMissingRejected(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API")})
	if err != nil {
		t.Fatal(err)
	}

	part := ids[0]

	if err = p.tracker.SetState(ctx, part, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	st, err := p.tracker.StartStep(ctx, part, tracker.StepTeamReview, tracker.RolePatrol, tracker.Tier{})
	if err != nil {
		t.Fatal(err)
	}

	report := partflow.ThreadLine("d1", "anna", "a.go", 1, "one") + "\n" + partflow.ThreadLine("d2", "otto", "b.go", 2, "two")

	if _, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResThreads, Output: tracker.Output{Report: report}}); err != nil {
		t.Fatal(err)
	}

	run := area.Run{Area: leader.Foreman, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: part, Do: area.DoThreads, Threads: &tracker.Threads{Threads: []tracker.Thread{{ID: "d1"}}}},
	}}}

	o := p.carryOut(ctx, &run)
	want := errThreadsMissing.Error() + ":\n" + partflow.ThreadLine("d2", "otto", "b.go", 2, "two")

	if len(o.Errors) != 1 || !strings.Contains(o.Errors[0], want) {
		t.Fatalf("outcome %+v, want the set refused with d2's line", o)
	}

	if _, err = p.tracker.LatestDoc(ctx, part, tracker.DocThreads); err == nil {
		t.Error("an incomplete sort was stored")
	}
}

func rebaseRequests(t *testing.T, p *Patrol) int {
	t.Helper()

	var n int
	if err := p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM worktree_rebase`).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

func wantRebaseRequest(t *testing.T, p *Patrol, want string) {
	t.Helper()

	var got string
	if err := p.db.QueryRowContext(t.Context(), `SELECT repo || ' ' || branch FROM worktree_rebase`).Scan(&got); err != nil || got != want {
		t.Fatalf("request %q, %v; want %q", got, err, want)
	}
}

func TestForemanRebase(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API")})
	if err != nil {
		t.Fatal(err)
	}

	part, bug := ids[0], fileBug(t, p, "A bug")

	if err = p.tracker.SetState(ctx, part, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	rebaseBy(t, p, leader.Foreman, bug, errKind.Error())
	rebaseBy(t, p, leader.Inspector, part, errKind.Error())
	rebaseBy(t, p, leader.Steward, bug, errAction.Error())
	rebaseBy(t, p, leader.Foreman, part, "")
	wantRebaseRequest(t, p, "svc/api DEMO-1-api")

	if step, _, _, rerr := p.tracker.Retried(ctx, part); rerr != nil || step != tracker.StepCode {
		t.Fatalf("retried %q, %v; want code", step, rerr)
	}

	if brief, berr := p.tracker.Brief(ctx, part, tracker.RoleCoder); berr != nil || !strings.Contains(brief, "conflicts with main") {
		t.Fatalf("coder brief %v\n%s", berr, brief)
	}
}

const rebaseMR = "https://gitlab.test/g/x/-/merge_requests/7"

// rebaseMRPart is a working part of DEMO-1 holding rebaseMR, in a patrol that has the foreman's area.
func rebaseMRPart(t *testing.T) (p *Patrol, part int64) {
	t.Helper()

	p, ctx := designPatrol(t), t.Context()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: leader.Foreman, Title: "Tasks", Scope: area.ScopeRepos, Deep: 6 * time.Hour})

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API")})
	if err != nil {
		t.Fatal(err)
	}

	if err = p.tracker.SetMR(ctx, ids[0], "user", rebaseMR); err != nil {
		t.Fatal(err)
	}

	if err = p.tracker.SetState(ctx, ids[0], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	return p, ids[0]
}

func foremanMessages(t *testing.T, p *Patrol) []area.Message {
	t.Helper()

	q, err := p.areaRuns().Messages(t.Context(), leader.Foreman, 10, true)
	if err != nil {
		t.Fatal(err)
	}

	return q
}

func TestRebaseFailedRetriesCode(t *testing.T) {
	t.Parallel()

	p, part := rebaseMRPart(t)
	ctx := t.Context()

	held, err := p.RebaseFailed(ctx, rebaseMR, "Rebase failed: conflicts\nsecond line")
	if !held || err != nil {
		t.Fatalf("RebaseFailed = %v, %v; want true, nil", held, err)
	}

	wantRebaseRequest(t, p, "svc/api DEMO-1-api")
	wantRebaseBrief(t, p, part)

	if mark, merr := p.mark(ctx, fmt.Sprintf("rebase-retried:%d", part)); merr != nil || mark == "" {
		t.Fatalf("mark %q, %v", mark, merr)
	}

	if q := foremanMessages(t, p); len(q) != 1 || !strings.Contains(q[0].Body, "Nothing to decide") {
		t.Fatalf("foreman got %+v", q)
	}

	p.board.Action(rebaseMR, dispatch.CmdRebase, dashboard.ActionFailed, errSettlePlain)
	p.sched = scheduler.New(ctx)
	p.rebasePushed(ctx, "DEMO-1", "svc/api", "DEMO-1-api", false)
	p.board.View(func(n *dashboard.Board) {
		if a, ok := n.Actions[rebaseMR]; ok {
			t.Errorf("action %+v after the push, want none", a)
		}
	})
}

func TestRebaseFailedAfterPushRetriesCode(t *testing.T) {
	t.Parallel()

	p, part := rebaseMRPart(t)
	ctx := t.Context()
	p.sched = scheduler.New(ctx)

	for range 2 {
		held, err := p.RebaseFailed(ctx, rebaseMR, "Rebase failed: conflicts")
		if !held || err != nil {
			t.Fatalf("RebaseFailed = %v, %v; want true, nil", held, err)
		}

		wantRebaseBrief(t, p, part)
		p.rebasePushed(ctx, "DEMO-1", "svc/api", "DEMO-1-api", false)
	}
}

func TestRebaseFailedApprovedPart(t *testing.T) {
	t.Parallel()

	p, part := rebaseMRPart(t)
	ctx := t.Context()
	p.watcher = mrwatch.New(p.paths, p.cards, nil, mrwatch.NewRepository(p.db), p.db)

	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	approved := []mrwatch.MR{{URL: rebaseMR, State: mrwatch.StateOpened, ApprovedBy: []string{"bob"}}}
	if err = errors.Join(mrwatch.NewRepository(p.db).ReplaceSnapshots(ctx, tx, approved, nil), tx.Commit()); err != nil {
		t.Fatal(err)
	}

	if _, err = p.tracker.StartStep(ctx, part, tracker.StepMerged, tracker.RolePatrol, tracker.Tier{}); err != nil {
		t.Fatal(err)
	}

	held, err := p.RebaseFailed(ctx, rebaseMR, "Rebase failed: conflicts")
	if !held || err != nil {
		t.Fatalf("RebaseFailed = %v, %v; want true, nil", held, err)
	}

	wantRebaseBrief(t, p, part)

	const loss = "approval by bob will be lost"

	news, err := p.watcher.History(ctx, "DEMO-1")
	if err != nil || len(news) != 1 || !strings.Contains(news[0].Text, loss) {
		t.Fatalf("MR news %+v, %v", news, err)
	}

	if q := foremanMessages(t, p); len(q) != 1 || !strings.Contains(q[0].Body, loss) ||
		!strings.HasSuffix(q[0].Body, flow.NoticeNothingToDecide) {
		t.Fatalf("foreman got %+v", q)
	}

	if err = p.tasks.Log(ctx, "DEMO-1", "push", "svc/api DEMO-1-api abc123"); err != nil {
		t.Fatal(err)
	}

	p.sched = scheduler.New(ctx)
	p.rebasePushed(ctx, "DEMO-1", "svc/api", "DEMO-1-api", true)

	if !p.watcher.Resolves(rebaseMR, "abc123") {
		t.Error("the conflict push did not mark the head")
	}
}

func wantRebaseBrief(t *testing.T, p *Patrol, part int64) {
	t.Helper()

	ctx := t.Context()

	if step, _, _, err := p.tracker.Retried(ctx, part); err != nil || step != tracker.StepCode {
		t.Fatalf("retried %q, %v; want code", step, err)
	}

	brief, err := p.tracker.Brief(ctx, part, tracker.RoleCoder)
	if err != nil || !strings.Contains(brief, "resolve every conflict keeping both sides") || strings.Contains(brief, "second line") {
		t.Fatalf("coder brief %v\n%s", err, brief)
	}
}

func TestRebaseFailedTwiceTellsForeman(t *testing.T) {
	t.Parallel()

	p, part := rebaseMRPart(t)
	ctx := t.Context()

	if err := p.setMark(ctx, fmt.Sprintf("rebase-retried:%d", part), "1"); err != nil {
		t.Fatal(err)
	}

	held, err := p.RebaseFailed(ctx, rebaseMR, "Rebase failed: conflicts")
	if !held || !errors.Is(err, ErrRebaseForeman) {
		t.Fatalf("RebaseFailed = %v, %v; want true, ErrRebaseForeman", held, err)
	}

	if n := rebaseRequests(t, p); n != 0 {
		t.Fatalf("%d rebase requests, want none", n)
	}

	if step, _, _, rerr := p.tracker.Retried(ctx, part); rerr != nil || step != "" {
		t.Fatalf("retried %q, %v; want none", step, rerr)
	}

	if q := foremanMessages(t, p); len(q) != 1 || !strings.Contains(q[0].Body, "Decide") {
		t.Fatalf("foreman got %+v", q)
	}
}

func TestRebaseFailedNoPart(t *testing.T) {
	t.Parallel()

	p, _ := rebaseMRPart(t)

	held, err := p.RebaseFailed(t.Context(), "https://gitlab.test/g/x/-/merge_requests/8", "conflicts")
	if held || err != nil {
		t.Fatalf("RebaseFailed = %v, %v; want false, nil", held, err)
	}

	if n := rebaseRequests(t, p); n != 0 || len(foremanMessages(t, p)) != 0 {
		t.Fatalf("started something: %d requests", n)
	}
}

// rebaseBy has the leader rebase the item: wantErr "" means one carried-out action, else one error holding it and no
// new request.
func rebaseBy(t *testing.T, p *Patrol, who string, item int64, wantErr string) {
	t.Helper()

	before := rebaseRequests(t, p)
	run := area.Run{Area: who, Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: item, Do: area.DoRebase, Text: "conflicts with main"},
	}}}

	o := p.carryOut(t.Context(), &run)

	if wantErr == "" {
		if len(o.Actions) != 1 || len(o.Errors) != 0 || rebaseRequests(t, p) != before+1 {
			t.Fatalf("%s rebases #%d: outcome %+v", who, item, o)
		}

		return
	}

	if len(o.Actions) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], wantErr) || rebaseRequests(t, p) != before {
		t.Fatalf("%s rebases #%d: outcome %+v, want error %q", who, item, o, wantErr)
	}
}

func checkThreadsDoc(t *testing.T, p *Patrol, part int64) {
	t.Helper()

	var got tracker.Threads
	if d, derr := p.tracker.LatestDoc(t.Context(), part, tracker.DocThreads); derr != nil || d.Actor != leader.Foreman ||
		json.Unmarshal(d.Body, &got) != nil || len(got.Threads) != 2 || !got.Threads[0].Fix {
		t.Fatalf("threads doc %+v %v", d, derr)
	}
}

func checkHold(t *testing.T, p *Patrol, run *area.Run) {
	t.Helper()

	ctx := t.Context()

	if hold, herr := p.tasks.Hold(ctx, "DEMO-1"); herr != nil || hold != "the Jira issue went back to To Do" {
		t.Fatalf("hold %q %v", hold, herr)
	}

	if !p.taskHeld(ctx, "DEMO-1") {
		t.Fatal("a held task's parts are taken")
	}

	run.Output.Actions = []area.Action{{Do: area.DoUnhold, Task: "DEMO-1", Text: "back in progress"}}
	if o := p.carryOut(ctx, run); len(o.Errors) != 0 || p.taskHeld(ctx, "DEMO-1") {
		t.Fatalf("unhold %+v", o)
	}
}

// dailyPass runs a deep pass of agent through its prompt and ends it with result.
func dailyPass(t *testing.T, p *Patrol, agent, result string) (run area.Run, prompt string) {
	t.Helper()

	ctx := t.Context()

	a, ok := p.cfg.Areas.Get(agent)
	if !ok {
		t.Fatalf("no area %s", agent)
	}

	run, err := p.areaRuns().Start(ctx, agent, area.KindDeep, "abc", nil)
	noErr(t, err)

	prompt, err = p.areaBrief().Prompt(ctx, &a, &run, nil)
	noErr(t, err)

	run.Result = result
	noErr(t, p.areaRuns().End(ctx, &run))

	return run, prompt
}

// ageRun moves the run's start back by d.
func ageRun(t *testing.T, p *Patrol, id int64, d time.Duration) {
	t.Helper()

	_, err := p.db.ExecContext(t.Context(), `UPDATE area_run SET started = started - ? WHERE id = ?`, int64(d/time.Second), id)
	noErr(t, err)
}

// landedIssue files an issue that landed as done at closed, groomed with the done-when lines when given.
func landedIssue(t *testing.T, p *Patrol, title string, closed time.Time, doneWhen ...string) int64 {
	t.Helper()

	id := fileBug(t, p, title)

	if len(doneWhen) > 0 {
		lines := make([]tracker.DoneLine, len(doneWhen))
		for k, text := range doneWhen {
			lines[k].Text = text
		}

		noErr(t, p.tracker.PutGroom(t.Context(), id, tracker.RoleLead, &tracker.Groom{Cause: "c", Size: tracker.SizeS,
			DoneWhen: lines, Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}}}))
	}

	_, err := p.db.ExecContext(t.Context(), `UPDATE item SET state = ?, sha = 'abc1234', closed = ? WHERE id = ?`,
		tracker.StateDone, closed.Unix(), id)
	noErr(t, err)

	return id
}

func TestStewardDeepUncheckedLanded(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)

	_, prompt := dailyPass(t, p, area.Steward, area.ResClean)
	wantLines(t, prompt, []string{"No landed issue waits for a done-when check."}, []string{"Landed issues you have not checked"})

	old := landedIssue(t, p, "Landed long ago", time.Now().Add(-100*time.Hour), "The log names the item")
	for i := range areabrief.LandedAtATime + 1 {
		landedIssue(t, p, fmt.Sprintf("Change %02d", i), time.Now().Add(time.Duration(i-20)*time.Hour))
	}

	have := []string{
		fmt.Sprintf("- #%d Landed long ago, landed abc1234\n  - done when: The log names the item\n", old),
		"Change 00, landed abc1234\n  no done-when lines\n", "Change 08", "2 more wait.",
	}

	for range 2 {
		_, prompt = dailyPass(t, p, area.Steward, area.ResClean)
		wantLines(t, prompt, have, []string{"Change 09", "Change 10"})
	}
}

func TestStewardLandedCheckedMarks(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	checked := landedIssue(t, p, "Checked change", time.Now().Add(-2*time.Hour))
	landedIssue(t, p, "Unread change", time.Now().Add(-time.Hour))

	dailyPass(t, p, area.Steward, area.EndNoAnswer)

	_, prompt := dailyPass(t, p, area.Steward, area.ResClean)
	wantLines(t, prompt, []string{"Checked change", "Unread change"}, nil)

	run := area.Run{Area: area.Steward, Kind: area.KindDeep, Output: area.Output{LandedChecked: []int64{checked, 999}}}

	o := p.carryOut(ctx, &run)
	if len(o.Actions) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "#999") {
		t.Fatalf("outcome %+v, want one refused id and no action", o)
	}

	_, prompt = dailyPass(t, p, area.Steward, area.ResClean)
	wantLines(t, prompt, []string{"Unread change", "0 more wait."}, []string{"Checked change"})
}

func TestStewardDeepBriefListsDeferred(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	deferred := func(title string, ago time.Duration) int64 {
		id := fileBug(t, p, title)
		st, err := p.tracker.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{Model: "opus"})
		noErr(t, err)
		_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResWontfix,
			Output: tracker.Output{Report: "deferred: flaky.\nOnce."}})
		noErr(t, err)
		_, err = p.db.ExecContext(ctx, `UPDATE item SET state = ?, closed = ? WHERE id = ?`,
			tracker.StateWontfix, time.Now().Add(-ago).Unix(), id)
		noErr(t, err)

		return id
	}

	run, _ := dailyPass(t, p, area.Steward, area.ResClean)
	ageRun(t, p, run.ID, 2*time.Hour)

	deferred("Put off before", 3*time.Hour)
	id := deferred("Put off since", time.Hour)

	_, prompt := dailyPass(t, p, area.Steward, area.ResClean)
	wantLines(t, prompt, []string{fmt.Sprintf("- #%d Put off since: deferred: flaky. Once.\n", id)}, []string{"Put off before"})
}

// foremanPatrol is a patrol with the foreman's area and the tasks of a deep pass.
func foremanPatrol(t *testing.T) *Patrol {
	t.Helper()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: leader.Foreman, Title: "Tasks", Scope: area.ScopeRepos, Deep: 6 * time.Hour})
	p.cfg.Leaders = *leader.DefaultConfig()
	p.cards = card.New(&card.Config{}, p.paths, p.db)
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, p.cards)

	if _, err := proc.Git(ctx, p.paths.Root, "init", "-q"); err != nil {
		t.Fatal(err)
	}

	old, recent := time.Now().Add(-48*time.Hour).Unix(), time.Now().Unix()

	for _, x := range []struct {
		key, stage string
		at         int64
	}{
		{"S-1", tasks.StageDesign, old}, {"S-2", tasks.StageDesign, old}, {"S-3", tasks.StageDesign, old},
		{"S-4", tasks.StageParts, old}, {"S-5", tasks.StageRelease, old}, {"S-6", tasks.StageDesign, recent},
	} {
		noErr(t, p.cards.Create(ctx, &card.Card{Key: x.key, Title: "t " + x.key, Status: "In Progress"}, "## Next\n"))

		_, err := p.db.ExecContext(ctx, `UPDATE task SET stage = ?, stage_at = ? WHERE key = ?`, x.stage, x.at, x.key)
		noErr(t, err)
	}

	_, err := p.db.ExecContext(ctx, `UPDATE task SET hold = 'waits' WHERE key = 'S-2'`)
	noErr(t, err)

	_, err = p.tasks.Ask(ctx, "S-3", "which?", nil)
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `INSERT INTO debrief (task_key, at, journal) VALUES ('P-1', 1, 'x')`)
	noErr(t, err)

	return p
}

// wantLines expects every string of have in prompt and none of lack.
func wantLines(t *testing.T, prompt string, have, lack []string) {
	t.Helper()

	for _, s := range have {
		if !strings.Contains(prompt, s) {
			t.Errorf("prompt lacks %q:\n%s", s, prompt)
		}
	}

	for _, s := range lack {
		if strings.Contains(prompt, s) {
			t.Errorf("prompt holds %q:\n%s", s, prompt)
		}
	}
}

func TestForemanDeepDebriefsAndStages(t *testing.T) {
	t.Parallel()

	p := foremanPatrol(t)

	first, prompt := dailyPass(t, p, leader.Foreman, area.ResClean)
	wantLines(t, prompt, []string{"Stuck stages:", "S-1 ", "S-5 ", "Purged tasks to read", "- P-1,", "No part is stuck."},
		[]string{"- S-2 t S-2 [design], unchanged", "- S-3 t S-3 [design], unchanged", "- S-4 t S-4 [parts], unchanged",
			"- S-6 t S-6 [design], unchanged"})

	_, prompt = dailyPass(t, p, leader.Foreman, area.ResClean)
	wantLines(t, prompt, []string{"No part is stuck."}, []string{"Stuck stages", "No stage is stuck", "Purged tasks to read",
		"No purged task"})

	if last, ok, err := p.areaRuns().LastDaily(t.Context(), leader.Foreman); err != nil || !ok || last.ID != first.ID {
		t.Fatalf("daily mark %+v %t %v", last, ok, err)
	}

	ageRun(t, p, first.ID, DefaultTuning().LeaderDaily)

	_, prompt = dailyPass(t, p, leader.Foreman, area.ResClean)
	wantLines(t, prompt, []string{"Stuck stages:", "Purged tasks to read"}, nil)
}

func TestMarkDebriefsOnlyOnDailyPass(t *testing.T) {
	t.Parallel()

	p, ctx := foremanPatrol(t), t.Context()

	unread := func() int {
		t.Helper()

		list, err := p.previews.Debriefs(ctx)
		noErr(t, err)

		return len(list)
	}

	run := area.Run{Area: leader.Foreman, Kind: area.KindDeep, Started: 100}
	p.carryOut(ctx, &run)

	if unread() != 1 {
		t.Fatalf("a pass without the list marked the debriefs: %d unread", unread())
	}

	run.Daily = true
	if o := p.carryOut(ctx, &run); len(o.Errors) != 0 || unread() != 0 {
		t.Fatalf("a daily pass left %d unread: %+v", unread(), o)
	}
}

func TestForemanDeepMREdits(t *testing.T) {
	t.Parallel()

	p, ctx := foremanPatrol(t), t.Context()

	row := func(step int, task, subject string, sent, sentAt int64) {
		t.Helper()

		_, err := p.db.ExecContext(ctx, `INSERT INTO mr_text (step, item, task, repo, agent_subject, agent_description,
			subject, description, sent, sent_at) VALUES (?, ?, ?, 'r', 'agent', 'd', ?, 'd', ?, ?)`,
			step, step, task, subject, sent, sentAt)
		noErr(t, err)
	}
	row(1, "E-1", "mine", 1, 10)
	row(2, "E-2", "agent", 1, 10)
	row(3, "E-3", "mine", 0, 0)
	row(4, "E-4", "mine", 1, 200)

	unread := func() string {
		t.Helper()

		edits, err := p.tracker.UnreadMREdits(ctx, mrEdits)
		noErr(t, err)

		keys := make([]string, 0, len(edits))
		for i := range edits {
			keys = append(keys, edits[i].Task)
		}

		return strings.Join(keys, " ")
	}

	deep := func() string {
		t.Helper()

		var b strings.Builder
		noErr(t, p.foremanBrief(ctx).Deep(&b))

		return b.String()
	}

	wantLines(t, deep(), []string{"E-1 r", "E-4 r", "subject, sent: mine"}, []string{"E-2", "E-3", "description, sent"})

	long := strings.Repeat("я", 2000)
	_, err := p.db.ExecContext(ctx, `UPDATE mr_text SET agent_description = ?, description = ? WHERE step = 4`,
		long+"\n- old", long+"\n- new")
	noErr(t, err)
	wantLines(t, deep(), []string{`я\n- old`, `я\n- new`}, []string{long})

	if o := p.carryOut(ctx, &area.Run{Area: leader.Foreman, Kind: area.KindDeep, Started: 100}); len(o.Errors) != 0 {
		t.Fatalf("carry out: %+v", o)
	}

	if got := unread(); got != "E-4" {
		t.Fatalf("unread after the run %q, want the pair sent after its start", got)
	}

	noErr(t, p.tracker.ReadMREdits(ctx, 200, mrEdits))
	wantLines(t, deep(), nil, []string{"MR texts"})

	exec1(t, p, `INSERT INTO item (id, created, updated, kind, category, origin, task, repo, title)
		VALUES (1, 1, 1, 'part', '', 'user', 'E-1', 'r', 'x')`)

	for _, tc := range []struct{ subject, want string }{{"mine", ""}, {"mine again", "E-1"}} {
		_, err := p.db.ExecContext(ctx, `INSERT INTO item_step (id, item, attempt, step, round, role, started, output)
			VALUES (1, 1, 0, 'draft', 1, 'editor', 1, json_object('subject', ?, 'description', 'd'))
			ON CONFLICT (id) DO UPDATE SET output = excluded.output`, tc.subject)
		noErr(t, err)

		_, err = p.tracker.RecordSentMRText(ctx, 1, 1, 1)
		noErr(t, err)

		if got := unread(); got != tc.want {
			t.Errorf("unread after a re-ship of %q: %q, want %q", tc.subject, got, tc.want)
		}
	}
}

func TestExpertsKeepArchitect(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	if !slices.Contains(p.Experts(), tracker.RoleArchitect) {
		t.Fatalf("experts %v lack the architect", p.Experts())
	}

	if _, ok := p.cfg.Areas.Get(tracker.RoleArchitect); ok {
		t.Fatal("the architect has an area")
	}

	caller := &expert.Caller{}
	if err := caller.Check(tracker.RoleArchitect, p.Experts()); err != nil {
		t.Fatalf("ask check: %v", err)
	}
}

// takeUserCommentMessage queues "#item needs you: user comment" for the steward and starts a message run on it, begun
// after the item's comments.
func takeUserCommentMessage(t *testing.T, p *Patrol, item int64) (run area.Run, msg int64) {
	t.Helper()

	msg, err := p.areaRuns().SayAnswer(t.Context(), area.Steward, patrolName, fmt.Sprintf("#%d needs you: user comment", item))
	noErr(t, err)

	run, err = p.areaRuns().Start(t.Context(), area.Steward, area.KindMessage, "h", []int64{msg})
	noErr(t, err)

	run.Started += 10

	return run, msg
}

func TestTellUserCommentExpectsAnswer(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()

	p.tell(ctx, area.Steward, "#3 needs you: user comment", bus.Topic{Item: 3})
	p.tell(ctx, area.Steward, "#3 needs you: review blocked", bus.Topic{Item: 3})

	rows, err := p.db.QueryContext(ctx, `SELECT body, expects FROM delivery WHERE recipient = ? AND sender = ? ORDER BY id`,
		area.Steward, patrolName)
	noErr(t, err)

	defer func() { _ = rows.Close() }()

	got := map[string]string{}

	for rows.Next() {
		var body, expects string

		noErr(t, rows.Scan(&body, &expects))

		got[body] = expects
	}

	noErr(t, rows.Err())

	if got["#3 needs you: user comment"] != "answer" || got["#3 needs you: review blocked"] != "ack" {
		t.Errorf("expects by message %v; want answer for the user comment and ack for the rest", got)
	}
}

func TestTellNoticeStartsNoRun(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)
	want := map[string]bus.Expects{
		"#3: svc/api does not deploy to prod, " + flow.NoticeNoRollout:                  bus.ExpectsNone,
		"T-1: part #3 sent back to code. " + flow.NoticeNothingToDecide:                 bus.ExpectsNone,
		"#3 patrol note: " + flow.NoticeNoRollout + ". File it with `patrol issue add`": bus.ExpectsAck,
	}

	for text := range want {
		p.tell(t.Context(), leader.Foreman, text, bus.Topic{})
	}

	got := map[string]bus.Expects{}
	for _, m := range foremanMessages(t, p) {
		got[m.Body] = m.Expects
	}

	if !maps.Equal(got, want) {
		t.Errorf("expects by message %v, want %v", got, want)
	}
}

func TestAnswerMessagesPostsUserCommentReply(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	bug, other := fileBug(t, p, "A bug"), fileBug(t, p, "Another bug")

	comment, err := p.tracker.AddComment(ctx, bug, tracker.AuthorUser, "please run it", 0)
	noErr(t, err)

	_, err = p.tracker.AddComment(ctx, other, tracker.AuthorUser, "unrelated", 0)
	noErr(t, err)

	run, id := takeUserCommentMessage(t, p, bug)
	run.Output.Replies = map[string]area.Reply{strconv.FormatInt(id, 10): {Verdict: bus.VerdictAnswered, Text: "run `make check`."}}

	p.areaMessages().AnswerMessages(ctx, &run)

	if len(run.Outcome.Errors) != 0 {
		t.Fatalf("errors %v", run.Outcome.Errors)
	}

	cs, err := p.tracker.Comments(ctx, bug)
	noErr(t, err)

	last := cs[len(cs)-1]
	if last.Author != area.Steward || last.ReplyTo != comment || last.Body != "run `make check`." {
		t.Errorf("reply %+v", last)
	}

	if open := tracker.Unanswered(cs); len(open) != 0 {
		t.Errorf("still open: %+v", open)
	}

	if cs, err = p.tracker.Comments(ctx, other); err != nil || len(cs) != 1 {
		t.Errorf("the other item's comments %+v, %v", cs, err)
	}
}

func TestAnswerMessagesSkipsOtherBodies(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	bug := fileBug(t, p, "A bug")

	_, err := p.tracker.AddComment(ctx, bug, tracker.AuthorUser, "please run it", 0)
	noErr(t, err)

	id, err := p.areaRuns().Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: coder blocked", bug))
	noErr(t, err)

	run, err := p.areaRuns().Start(ctx, area.Steward, area.KindMessage, "h", []int64{id})
	noErr(t, err)

	run.Started += 10
	run.Output.Replies = map[string]area.Reply{strconv.FormatInt(id, 10): {Verdict: bus.VerdictAnswered, Text: "seen."}}

	p.areaMessages().AnswerMessages(ctx, &run)

	if cs, cerr := p.tracker.Comments(ctx, bug); cerr != nil || len(cs) != 1 {
		t.Errorf("comments %+v, %v", cs, cerr)
	}
}

func TestAnswerMessagesSkipsItemTheRunCommented(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	bug := fileBug(t, p, "A bug")

	_, err := p.tracker.AddComment(ctx, bug, tracker.AuthorUser, "please run it", 0)
	noErr(t, err)

	run, id := takeUserCommentMessage(t, p, bug)
	run.Output.Replies = map[string]area.Reply{strconv.FormatInt(id, 10): {Verdict: bus.VerdictAnswered, Text: "done in a comment."}}
	run.Outcome.Actions = []string{fmt.Sprintf("#%d commented", bug)}

	p.areaMessages().AnswerMessages(ctx, &run)

	if cs, cerr := p.tracker.Comments(ctx, bug); cerr != nil || len(cs) != 1 {
		t.Errorf("comments %+v, %v", cs, cerr)
	}
}

func TestLeaderActsJournaled(t *testing.T) { //nolint:paralleltest // its writes slow the timing tests of the package
	p, ctx := stewardPatrol(t), t.Context()
	capped, plain := reviewedIssue(t, p, flow.DefaultLimits().RoundsUser), fileBug(t, p, "Plain")

	run := area.Run{Area: area.Steward, Session: "area:steward:7", Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Item: plain, Do: area.DoComment, Text: "which one?"},
		{Item: capped, Do: area.DoRetry, Step: tracker.StepReview, Text: "again"},
		{Item: plain, Do: "dance"},
	}}}

	if o := p.carryOut(ctx, &run); len(o.Actions) != 1 || len(o.Errors) != 2 {
		t.Fatalf("outcome %+v", o)
	}

	events := actsOf(t, p)
	if len(events) != 3 {
		t.Fatalf("%d acts, want 3: %+v", len(events), events)
	}

	want := []struct {
		kind string
		item int64
		fail string
	}{{"act.comment", plain, ""}, {"act.retry", capped, "reached 6 rounds"}, {"act.unknown", plain, "unknown action"}}

	for k, w := range want {
		e, got := &events[k], actOutcome(t, &events[k])
		if e.Kind != w.kind || e.Actor != area.Steward || e.Session != run.Session || e.Item != w.item || !outcomeIs(got.Outcome, w.fail) {
			t.Errorf("act %d: %+v %+v", k, e, got)
		}
	}
}

// outcomeIs: an empty fail wants ok, else an outcome holding fail.
func outcomeIs(outcome, fail string) bool {
	if fail == "" {
		return outcome == actOK
	}

	return strings.Contains(outcome, fail)
}

func TestLeaderAskOffActJournaled(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()
	flagged := addFlagged(t, p, "steward does it", targetIssueTriage)

	run := area.Run{Area: leader.Steward, Session: "area:steward:8", Kind: area.KindMessage, Output: area.Output{Actions: []area.Action{
		{Do: area.DoAskOff, Instruction: flagged, Text: "did it"},
	}}}
	p.carryOut(ctx, &run)

	events := actsOf(t, p)
	if len(events) != 1 {
		t.Fatalf("%d acts, want 1: %+v", len(events), events)
	}

	var got struct {
		Instruction int64  `json:"instruction"`
		Outcome     string `json:"outcome"`
	}

	noErr(t, json.Unmarshal(events[0].Payload, &got))

	if e := &events[0]; e.Kind != "act.ask-off" || e.Actor != leader.Steward || e.Session != run.Session || e.Item != 0 ||
		got.Instruction != flagged || got.Outcome != actOK {
		t.Errorf("act %+v %+v", e, got)
	}
}

// settleNeedsYou runs a steward message run over the messages with the replies and actions, as settleAreaRun does.
func settleNeedsYou(t *testing.T, p *Patrol, ids []int64, replies map[string]area.Reply, acted ...int64) {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), area.Steward, area.KindMessage, "h", ids)
	noErr(t, err)

	run.Output.Replies = replies
	run.Result = "ok"
	run.Outcome.Acted = acted

	p.areaMessages().HoldNeedsYou(t.Context(), &run)
	p.areaMessages().AnswerMessages(t.Context(), &run)
	p.areaMessages().ReadMessages(t.Context(), &run)
	noErr(t, p.areaRuns().End(t.Context(), &run))
}

func deliveryOf(t *testing.T, p *Patrol, id int64) (transport string, attempts int) {
	t.Helper()

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT transport, attempts FROM delivery WHERE id = ?`, id).Scan(&transport, &attempts))

	return transport, attempts
}

func TestHoldNeedsYouRequeuesBareRead(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	bug := reviewedIssue(t, p, 0)

	id, err := p.areaRuns().Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: code left done-when lines unmet: x", bug))
	noErr(t, err)

	settleNeedsYou(t, p, []int64{id}, map[string]area.Reply{strconv.FormatInt(id, 10): {Verdict: bus.VerdictRead}})

	if transport, attempts := deliveryOf(t, p, id); transport != "queued" || attempts != 1 {
		t.Errorf("delivery %s, %d attempts; want queued, 1", transport, attempts)
	}

	if asks, aerr := p.tracker.Asks(ctx, bug); aerr != nil || len(asks) != 0 {
		t.Errorf("asks %+v %v after one miss", asks, aerr)
	}
}

func TestHoldNeedsYouSkipsOpenAsk(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	bug := reviewedIssue(t, p, 0)

	_, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: bug, Question: "pick?",
		Options: []tracker.Option{{Key: "Post", Label: "post", Action: tracker.ActPost}}})
	noErr(t, err)

	id, err := p.areaRuns().Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: code left done-when lines unmet: x", bug))
	noErr(t, err)

	read := map[string]area.Reply{strconv.FormatInt(id, 10): {Verdict: bus.VerdictRead}}
	settleNeedsYou(t, p, []int64{id}, read)
	settleNeedsYou(t, p, []int64{id}, read)

	if transport, _ := deliveryOf(t, p, id); transport != "read" {
		t.Errorf("delivery %s, want read", transport)
	}

	if asks, aerr := p.tracker.Asks(ctx, bug); aerr != nil || len(asks) != 1 {
		t.Errorf("asks %+v %v, want the one open ask", asks, aerr)
	}
}

func TestNextAreaRunStewardSkipsStaleNeedsYou(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	asked, live := reviewedIssue(t, p, 0), fileBug(t, p, "Other")

	_, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: asked, Question: "pick?",
		Options: []tracker.Option{{Key: "Post", Label: "post", Action: tracker.ActPost}}})
	noErr(t, err)

	old := &area.Runs{DB: p.db, Now: func() time.Time { return time.Now().Add(-DefaultTuning().NeedsQuiet - time.Minute) }}

	stale, err := old.Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: coder blocked", asked))
	noErr(t, err)

	kept, err := old.Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: coder blocked", live))
	noErr(t, err)

	kind, msgs, err := p.areaRunner().NextRun(ctx, &area.Area{Agent: area.Steward})
	noErr(t, err)

	if kind != area.KindMessage || len(msgs) != 1 || msgs[0].ID != kept {
		t.Errorf("next %q %+v, want a run on the live needs you only", kind, msgs)
	}

	if transport, attempts := deliveryOf(t, p, stale); transport != "read" || attempts != 0 {
		t.Errorf("stale delivery %s, %d attempts; want read, 0", transport, attempts)
	}
}

func TestNextAreaRunForemanSkipsStaleNeedsYou(t *testing.T) {
	t.Parallel()

	p, ctx := designPatrol(t), t.Context()
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user", []tracker.PartSpec{partSpec("api", "Add the API"),
		partSpec("db", "Add the table"), partSpec("web", "Add the page"), partSpec("cli", "Add the command")})
	noErr(t, err)

	asked, passed, blocked, failed := ids[0], ids[1], ids[2], ids[3]

	for _, part := range ids {
		noErr(t, p.tracker.SetState(ctx, part, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	_, err = p.tracker.AskUser(ctx, &tracker.Ask{Item: asked, Question: "pick?",
		Options: []tracker.Option{{Key: "Post", Label: "post", Action: tracker.ActPost}}})
	noErr(t, err)

	old := &area.Runs{DB: p.db, Now: func() time.Time { return time.Now().Add(-DefaultTuning().NeedsQuiet - time.Minute) }}

	say := func(body string) int64 {
		id, serr := old.Say(ctx, leader.Foreman, patrolName, body)
		noErr(t, serr)

		return id
	}
	needs := func(part int64) int64 { return say(fmt.Sprintf("#%d needs you: coder blocked", part)) }

	stale := []int64{needs(asked), needs(passed)}
	kept := []int64{needs(blocked), needs(failed), say(fmt.Sprintf("#%d needs you: user comment", asked))}

	for part, result := range map[int64]string{passed: tracker.ResDone, blocked: tracker.ResBlocked, failed: tracker.ResFailed} {
		step, role := tracker.StepCode, tracker.RoleCoder
		if result == tracker.ResFailed {
			step, role = tracker.StepShip, tracker.RolePatrol
		}

		st, serr := p.tracker.StartStep(ctx, part, step, role, tracker.Tier{})
		noErr(t, serr)

		_, serr = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: result})
		noErr(t, serr)
	}

	kind, msgs, err := p.areaRunner().NextRun(ctx, &area.Area{Agent: leader.Foreman})
	noErr(t, err)

	got := make([]int64, 0, len(msgs))
	for i := range msgs {
		got = append(got, msgs[i].ID)
	}

	if kind != area.KindMessage || !slices.Equal(got, kept) {
		t.Errorf("next %q %v, want a run on %v", kind, got, kept)
	}

	for _, id := range stale {
		if transport, attempts := deliveryOf(t, p, id); transport != "read" || attempts != 0 {
			t.Errorf("stale delivery %d: %s, %d attempts; want read, 0", id, transport, attempts)
		}
	}
}

func TestAskNeedsYouSkipsSupersededBlocker(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	bug := reviewedIssue(t, p, 0)

	id, err := p.areaRuns().Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: coder blocked: old", bug))
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE item_step SET ended = ended + 10 WHERE item = ?`, bug)
	noErr(t, err)

	read := map[string]area.Reply{strconv.FormatInt(id, 10): {Verdict: bus.VerdictRead}}
	settleNeedsYou(t, p, []int64{id}, read)

	if transport, _ := deliveryOf(t, p, id); transport != "read" {
		t.Errorf("delivery %s, want read", transport)
	}

	if asks, aerr := p.tracker.Asks(ctx, bug); aerr != nil || len(asks) != 0 {
		t.Errorf("asks %+v %v, want none after a later done", asks, aerr)
	}
}

func TestHoldNeedsYouAsksUserOnSecondMiss(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	bug := reviewedIssue(t, p, 0)

	id, err := p.areaRuns().Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: code left done-when lines unmet: x", bug))
	noErr(t, err)

	read := map[string]area.Reply{strconv.FormatInt(id, 10): {Verdict: bus.VerdictRead}}
	settleNeedsYou(t, p, []int64{id}, read)
	settleNeedsYou(t, p, []int64{id}, read)

	if transport, _ := deliveryOf(t, p, id); transport != "failed" {
		t.Errorf("delivery %s, want failed", transport)
	}

	asks, err := p.tracker.Asks(ctx, bug)
	if err != nil || len(asks) != 1 || len(asks[0].Options) != 2 || !strings.Contains(asks[0].Question, "took no action") {
		t.Fatalf("asks %+v %v, want one with Reply and Drop", asks, err)
	}
}

func TestHoldNeedsYouKeepsReadAfterAction(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	bug, other := reviewedIssue(t, p, 0), fileBug(t, p, "Other")

	acted, err := p.areaRuns().Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: coder blocked", bug))
	noErr(t, err)

	comment, err := p.areaRuns().Say(ctx, area.Steward, patrolName, fmt.Sprintf("#%d needs you: user comment", other))
	noErr(t, err)

	read := bus.VerdictRead
	settleNeedsYou(t, p, []int64{acted, comment}, map[string]area.Reply{
		strconv.FormatInt(acted, 10):   {Verdict: read},
		strconv.FormatInt(comment, 10): {Verdict: read},
	}, bug)

	for _, id := range []int64{acted, comment} {
		if transport, attempts := deliveryOf(t, p, id); transport == "queued" || attempts != 0 {
			t.Errorf("delivery %d: %s, %d attempts; want closed by its read", id, transport, attempts)
		}
	}
}

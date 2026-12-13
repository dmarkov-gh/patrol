package flow

import (
	"reflect"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

const head = "abc123"

func review(level string) *hist {
	i := tracker.Item{ID: 3, Kind: tracker.KindReview, Repo: "g/api", MR: "https://h/g/api/-/merge_requests/7",
		State: tracker.StateWorking, Shape: tracker.Shape{Level: level}, Extra: tracker.Extra{Head: head}}

	return &hist{in: Input{Item: i}}
}

// read ends a review step by model on the head with the findings, every mr check covered.
func (h *hist) read(model string, fs ...contract.Finding) *hist {
	checks := contract.Checks(contract.ModeMR)
	ok := make([]contract.OK, 0, len(checks))

	for _, c := range checks {
		ok = append(ok, contract.OK{Check: c, Read: "read"})
	}

	res := tracker.ResClean
	if len(fs) > 0 {
		res = tracker.ResFindings
	}

	h.step(tracker.StepReview, res, &tracker.Output{Findings: fs, OK: ok})
	last := &h.in.Steps[len(h.in.Steps)-1]
	last.Model, last.Tree = model, head

	return h
}

var (
	should   = contract.Finding{Check: "tests", Severity: contract.SeverityShould, Text: "no test", Confidence: 90}
	blocker  = contract.Finding{Check: "correctness", Severity: contract.SeverityBlocker, Text: "nil deref", Confidence: 90}
	nitOnly  = contract.Finding{Check: "rules", Severity: contract.SeverityNit, Text: "name", Confidence: 90}
	question = contract.Finding{Check: "intent", Severity: contract.SeverityQuestion, Text: "why?", Confidence: 90}
)

func waitingReview() *hist {
	h := review(tracker.LevelComment)
	h.in.Item.State = tracker.StateWaiting

	return h
}

func TestReviewRoute(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		h    *hist
		want move
	}{
		{"level review edits the findings", review(tracker.LevelReview).read("sonnet", should), move{Launch, tracker.StepEdit}},
		{"level review, nits alone, edits them", review(tracker.LevelReview).read("sonnet", nitOnly), move{Launch, tracker.StepEdit}},
		{"level review, no findings, asks the pick", review(tracker.LevelReview).read("sonnet"), move{AskUser, ""}},
		{"level review asks the pick after the edit", review(tracker.LevelReview).read("sonnet", should).
			do(tracker.StepEdit, tracker.ResDone), move{AskUser, ""}},
		{"the pick is open after the edit", review(tracker.LevelReview).read("sonnet", should).asked(pickOptions(), "").
			do(tracker.StepEdit, tracker.ResDone), move{Hold, ""}},
		{"a picked post", review(tracker.LevelReview).read("sonnet", should).asked(pickOptions(), "Post").
			do(tracker.StepEdit, tracker.ResDone), move{Post, tracker.StepPost}},
		{"nothing picked", review(tracker.LevelReview).read("sonnet", should).asked(pickOptions(), "Done").
			do(tracker.StepEdit, tracker.ResDone), move{WaitAuthor, ""}},
		{"a lost edit runs again", review(tracker.LevelReview).read("sonnet", should).do(tracker.StepEdit, tracker.ResLost),
			move{Launch, tracker.StepEdit}},
		{"a lost edit twice goes to the leader", review(tracker.LevelReview).read("sonnet", should).
			do(tracker.StepEdit, tracker.ResLost).do(tracker.StepEdit, tracker.ResLost), move{Leader, ""}},
		{"comment refutes", review(tracker.LevelComment).read("sonnet", question), move{Launch, tracker.StepRefute}},
		{"nits alone end it", review(tracker.LevelComment).read("sonnet", nitOnly), move{Done, ""}},
		{"refute left one: edit", review(tracker.LevelComment).read("sonnet", should).
			step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{should}}), move{Launch, tracker.StepEdit}},
		{"edited: post", review(tracker.LevelComment).read("sonnet", should).
			step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{should}}).
			do(tracker.StepEdit, tracker.ResDone), move{Post, tracker.StepPost}},
		{"refute left none", review(tracker.LevelComment).read("sonnet", should).do(tracker.StepRefute, tracker.ResClean), move{Done, ""}},
		{"posted: the author's move", review(tracker.LevelComment).read("sonnet", should).
			step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{should}}).
			step(tracker.StepPost, tracker.ResPosted, &tracker.Output{Findings: []contract.Finding{should}}), move{WaitAuthor, ""}},
		{"a failed post", review(tracker.LevelComment).read("sonnet", should).
			step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{should}}).
			do(tracker.StepPost, tracker.ResFailed), move{Leader, ""}},
		{"waiting holds", waitingReview(), move{Hold, ""}},
	} {
		want(t, c.name, &c.h.in, c.want)
	}
}

func TestReviewApproveNeedsOpus(t *testing.T) {
	t.Parallel()

	want(t, "opus, clean", &review(tracker.LevelApprove).read("claude-opus-5-5").in, move{Approve, ""})
	want(t, "sonnet, clean", &review(tracker.LevelApprove).read("claude-sonnet-5").in, move{Done, ""})
	want(t, "comment level", &review(tracker.LevelComment).read("claude-opus-5-5").in, move{Done, ""})

	moved := review(tracker.LevelApprove).read("claude-opus-5-5")
	moved.in.Item.Extra.Head = "def456"
	want(t, "head moved", &moved.in, move{Done, ""})

	partial := review(tracker.LevelApprove).read("claude-opus-5-5")
	partial.in.Steps[0].Output.OK = partial.in.Steps[0].Output.OK[1:]
	want(t, "a check uncovered", &partial.in, move{Done, ""})

	blocked := review(tracker.LevelApprove).read("claude-opus-5-5", blocker).
		step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{blocker}}).
		step(tracker.StepPost, tracker.ResPosted, &tracker.Output{Findings: []contract.Finding{blocker}})
	want(t, "a standing blocker", &blocked.in, move{WaitAuthor, ""})

	refuted := review(tracker.LevelApprove).read("claude-opus-5-5", blocker).do(tracker.StepRefute, tracker.ResClean)
	want(t, "the blocker refuted", &refuted.in, move{Approve, ""})

	asked := review(tracker.LevelApprove).read("claude-opus-5-5", question).
		step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{question}}).
		step(tracker.StepPost, tracker.ResPosted, &tracker.Output{Findings: []contract.Finding{question}})
	want(t, "a question is posted, then the author's move", &asked.in, move{WaitAuthor, ""})
}

func TestReviewApprovesOnlyWithNothingPostable(t *testing.T) {
	t.Parallel()

	const opus = "claude-opus-5-5"

	posted := func(f contract.Finding) *hist {
		fs := []contract.Finding{f}

		return review(tracker.LevelApprove).read(opus, f).
			step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: fs}).
			step(tracker.StepPost, tracker.ResPosted, &tracker.Output{Findings: fs})
	}

	for _, c := range []struct {
		name string
		h    *hist
		want move
	}{
		{"a should is posted, no approve", posted(should), move{WaitAuthor, ""}},
		{"a question is posted, no approve", posted(question), move{WaitAuthor, ""}},
		{"a blocker is posted, no approve", posted(blocker), move{WaitAuthor, ""}},
		{"a should goes to the refute pass", review(tracker.LevelApprove).read(opus, should), move{Launch, tracker.StepRefute}},
		{"a nit alone approves", review(tracker.LevelApprove).read(opus, nitOnly), move{Approve, ""}},
		{"no finding approves", review(tracker.LevelApprove).read(opus), move{Approve, ""}},
	} {
		want(t, c.name, &c.h.in, c.want)
	}
}

// held is a comment review whose post ended with my approval standing on the head.
func held() *hist {
	return review(tracker.LevelComment).read("sonnet", should).
		step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: []contract.Finding{should}}).
		do(tracker.StepEdit, tracker.ResDone).do(tracker.StepPost, tracker.ResApproved)
}

func TestReviewAsksBeforePostingBesideApproval(t *testing.T) {
	t.Parallel()

	h := held()

	d := Next(&h.in)
	if d.Kind != AskUser || d.Ask == nil || d.Ask.Kind != AskApproved || d.Ask.Step != h.in.Steps[len(h.in.Steps)-1].ID {
		t.Fatalf("a held post: %+v, want the approved ask on the post step", d)
	}

	retried := func() *hist {
		h := held().asked(approvedOptions(), keyDone)
		h.in.RetryStep, h.in.RetriedAfter = tracker.StepPost, h.next

		return h
	}
	picked := func() *hist {
		return review(tracker.LevelReview).read("sonnet", should).asked(pickOptions(), keyPost).do(tracker.StepEdit, tracker.ResDone)
	}

	for _, c := range []struct {
		name  string
		h     *hist
		kind  string
		again bool // the Post is past the approval
	}{
		{"open ask", held().asked(approvedOptions(), ""), Hold, false},
		{"answered Post", held().asked(approvedOptions(), keyPost), Post, true},
		{"answered Done", held().asked(approvedOptions(), keyDone), Done, false},
		{"a retried post checks the approval again", retried(), Post, false},
		{"a post after the pick checks the approval", picked(), Post, false},
	} {
		if d := Next(&c.h.in); d.Kind != c.kind || d.PastApproval != c.again {
			t.Errorf("%s: %+v, want %s past %t", c.name, d, c.kind, c.again)
		}
	}
}

func TestReapprovable(t *testing.T) {
	t.Parallel()

	item := func(edit func(*tracker.Item)) *tracker.Item {
		i := &tracker.Item{Kind: tracker.KindReview, SHA: head, Shape: tracker.Shape{Level: tracker.LevelApprove},
			Extra: tracker.Extra{Head: head, Auto: true, Pipeline: "success"}}
		edit(i)

		return i
	}

	for _, c := range []struct {
		name string
		edit func(*tracker.Item)
		ok   bool
	}{
		{"auto at the head", func(*tracker.Item) {}, true},
		{"a draft", func(i *tracker.Item) { i.Extra.Draft = true }, false},
		{"a failed pipeline", func(i *tracker.Item) { i.Extra.Pipeline = "failed" }, false},
		{"a canceled pipeline", func(i *tracker.Item) { i.Extra.Pipeline = "canceled" }, false},
		{"no auto", func(i *tracker.Item) { i.Extra.Auto = false }, false},
		{"rejected by the user", func(i *tracker.Item) { i.Extra.Verdict = contract.VerdictNeedWork }, false},
		{"level comment", func(i *tracker.Item) { i.Shape.Level = tracker.LevelComment }, false},
		{"the head is not the reviewed one", func(i *tracker.Item) { i.SHA = "old" }, false},
	} {
		if got := Reapprovable(item(c.edit)); got != c.ok {
			t.Errorf("%s: %t, want %t", c.name, got, c.ok)
		}
	}
}

// comment adds the user's comment at second at to the unanswered ones.
func (h *hist) comment(at int64) *hist {
	id := int64(len(h.in.Unanswered) + 1)
	h.in.Unanswered = append(h.in.Unanswered, tracker.Comment{ID: id, Author: tracker.AuthorUser, Body: "why?", At: at})

	return h
}

func TestReviewCommentMoves(t *testing.T) {
	t.Parallel()

	read := func() *hist { return waitingReview().read("claude-opus-5-5", should) }
	answered := func(result string) *hist {
		return read().step(tracker.StepAnswer, result, &tracker.Output{Answers: []int64{1}})
	}
	answer, leader, edit := move{Launch, tracker.StepAnswer}, move{Leader, ""}, move{Launch, tracker.StepAnswerEdit}

	past := read()
	past.in.Past, past.in.Steps = past.in.Steps, nil

	for _, c := range []struct {
		name string
		h    *hist
		want move
	}{
		{"no review step ran", waitingReview().comment(5), leader},
		{"in work before any step", review(tracker.LevelComment).comment(5), leader},
		{"an ended review", read().comment(5), answer},
		{"an ended review of an earlier attempt", past.comment(5), answer},
		{"an answer drafted, the editor writes it", answered(tracker.ResDone).comment(5), edit},
		{"an answer edit lost once", answered(tracker.ResDone).do(tracker.StepAnswerEdit, tracker.ResLost).comment(5), edit},
		{"an answer edit lost twice", answered(tracker.ResDone).do(tracker.StepAnswerEdit, tracker.ResLost).
			do(tracker.StepAnswerEdit, tracker.ResLost).comment(5), leader},
		{"an answer edit stopped", answered(tracker.ResDone).do(tracker.StepAnswerEdit, tracker.ResStopped).comment(5), leader},
		{"an answer edit lost, a newer comment", answered(tracker.ResDone).do(tracker.StepAnswerEdit, tracker.ResLost).
			comment(35), answer},
		{"an answer replied, a newer comment", answered(tracker.ResDone).comment(35), answer},
		{"an answer drafted, another comment it did not list", answered(tracker.ResDone).comment(5).comment(6), answer},
		{"blocked, the comment it was asked about", answered(tracker.ResBlocked).comment(15), leader},
		{"blocked, a newer comment", answered(tracker.ResBlocked).comment(25), answer},
		{"stopped", answered(tracker.ResStopped).comment(15), leader},
		{"stopped, a newer comment", answered(tracker.ResStopped).comment(25), answer},
		{"lost once", answered(tracker.ResLost).comment(15), answer},
		{"lost twice", answered(tracker.ResLost).do(tracker.StepAnswer, tracker.ResLost).comment(15), leader},
		{"lost twice, a newer comment", answered(tracker.ResLost).do(tracker.StepAnswer, tracker.ResLost).comment(35), answer},
	} {
		want(t, c.name, &c.h.in, c.want)
	}

	tier := waitingReview().read("claude-opus-5-5", should).comment(5)
	tier.in.Steps[0].Effort = "high"

	d := Next(&tier.in)
	if d.Role != tracker.RoleReviewer || d.Tier.Model != "claude-opus-5-5" || d.Tier.Effort != "high" {
		t.Fatalf("answer %+v, want the reviewer on the review step's model and effort", d)
	}

	flight := waitingReview().read("sonnet", should).comment(5)
	flight.in.Steps = append(flight.in.Steps, tracker.Step{ID: 9, Step: tracker.StepAnswer, Started: 50})

	want(t, "an answer in flight", &flight.in, move{Hold, ""})
}

func TestReviewMovesOnAfterAnAnswer(t *testing.T) {
	t.Parallel()

	finding := []contract.Finding{should}
	posted := func(h *hist) *hist {
		return h.step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: finding}).
			step(tracker.StepPost, tracker.ResPosted, &tracker.Output{Findings: finding})
	}

	for _, c := range []struct {
		name  string
		build func() *hist
	}{
		{"after a review at level comment", func() *hist { return review(tracker.LevelComment).read("sonnet", should) }},
		{"after a refute", func() *hist {
			return review(tracker.LevelComment).read("sonnet", should).step(tracker.StepRefute, tracker.ResFindings, &tracker.Output{Findings: finding})
		}},
		{"after a post", func() *hist { return posted(review(tracker.LevelComment).read("sonnet", should)) }},
		{"waiting for the author", func() *hist { return posted(waitingReview().read("sonnet", should)) }},
		{"an open pick", func() *hist {
			return review(tracker.LevelReview).read("sonnet", should).asked(pickOptions(), "")
		}},
		{"a pick the user answered", func() *hist {
			return review(tracker.LevelReview).read("sonnet", should).asked(pickOptions(), "Post")
		}},
		{"a retry due", func() *hist {
			h := review(tracker.LevelComment).read("sonnet", should)
			h.in.RetryStep, h.in.RetriedAfter = tracker.StepReview, h.next

			return h
		}},
		{"a lost refute", func() *hist {
			return review(tracker.LevelComment).read("sonnet", should).do(tracker.StepRefute, tracker.ResLost)
		}},
	} {
		plain, replied := c.build(), c.build().do(tracker.StepAnswer, tracker.ResDone)

		if got, exp := Next(&replied.in), Next(&plain.in); !reflect.DeepEqual(got, exp) {
			t.Errorf("%s: %+v after an answer, want %+v", c.name, got, exp)
		}
	}
}

func TestApproveRuleRespectsGate(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name     string
		draft    bool
		pipeline string
		ok       bool
	}{
		{"draft", true, "success", false},
		{"failed", false, "failed", false},
		{"canceled", false, "canceled", false},
		{"passed", false, "success", true},
		{"skipped", false, "skipped", true},
		{"manual", false, "manual", true},
		{"no pipeline", false, "", true},
	} {
		h := review(tracker.LevelApprove).read("claude-opus-5-5")
		h.in.Item.Extra.Draft, h.in.Item.Extra.Pipeline = c.draft, c.pipeline

		if got := Approvable(&h.in); got != c.ok {
			t.Errorf("%s: approvable %t, want %t", c.name, got, c.ok)
		}
	}

	h := waitingReview()
	h.in.Item.Waiting.Reason = tracker.WaitMR

	if d, _ := reviewHold(&h.in); d.Kind != Hold || !strings.Contains(d.Reason, "MR") {
		t.Errorf("a hold on the MR is %+v, want one that names the MR", d)
	}
}

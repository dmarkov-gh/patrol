package patrol

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"patrol/internal/area"
	"patrol/internal/tracker"
)

// recheckable has the deputy land a new issue on guard's verdict as the commit sha.
func recheckable(t *testing.T, p *Patrol, title, sha string) int64 {
	t.Helper()

	ctx, id := t.Context(), fileBug(t, p, title)

	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "land it?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand}}})
	noErr(t, err)
	_, err = p.tracker.AnswerDeputy(ctx, ask, &tracker.DeputyAnswer{Key: "Land", Tree: "t", Basis: []string{recheckAgent}, Level: 2,
		Recheck: &tracker.RecheckFacts{Files: []string{"app/internal/gate/a.go"}}})
	noErr(t, err)
	_, err = p.db.ExecContext(ctx, `UPDATE item SET state = 'landed', sha = ? WHERE id = ?`, sha, id)
	noErr(t, err)

	return id
}

func recheckMessages(t *testing.T, p *Patrol) []area.Message {
	t.Helper()

	list, err := p.areaRuns().Messages(t.Context(), recheckAgent, 10, false)
	noErr(t, err)

	return list
}

func TestDeputyRecheckSendsOnce(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	logOnFail(t, p)

	ctx := t.Context()
	noErr(t, p.tracker.SetDeputyLevel(ctx, 2))

	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "Change the gate")
	sha := rootGit(t, p, "rev-parse", "HEAD")
	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "Back out", "-m", "This reverts commit "+sha+".")
	revert := rootGit(t, p, "rev-parse", "HEAD")

	recheckable(t, p, "reverted", sha)

	for n := range tracker.RecheckBatch - 2 {
		recheckable(t, p, fmt.Sprintf("change %d", n), "0000000000000000000000000000000000000000")
	}

	// The deputy is off: a recheck goes at any level.
	noErr(t, p.tracker.SetDeputyLevel(ctx, 0))
	noErr(t, p.DeputyPass(ctx))

	if got := recheckMessages(t, p); len(got) != 0 {
		t.Fatalf("nine issues sent %d messages", len(got))
	}

	noErr(t, p.tracker.SetDeputyLevel(ctx, 2))
	recheckable(t, p, "the tenth", "")

	areas := p.cfg.Areas
	p.cfg.Areas = nil

	noErr(t, p.DeputyPass(ctx))

	if got := recheckMessages(t, p); len(got) != 0 {
		t.Fatalf("%d messages with no guard among the areas", len(got))
	}

	p.cfg.Areas = areas

	noErr(t, p.DeputyPass(ctx))
	noErr(t, p.DeputyPass(ctx))

	p.tracker = tracker.New(p.db)
	noErr(t, p.deputyRecheck(ctx))

	got := recheckMessages(t, p)
	// Only the tenth has no commit to read.
	if len(got) != 1 || got[0].Author != patrolName || !strings.Contains(got[0].Body, revert) ||
		strings.Count(got[0].Body, `"undone_by_user":[]`) != 1 {
		t.Fatalf("messages %+v, want one with the revert and the unread commits", got)
	}
}

func TestFileRechecked(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.runner = p.newRunner()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: recheckAgent})
	noErr(t, p.tracker.SetDeputyLevel(ctx, 2))

	ids := make([]int64, 0, tracker.RecheckBatch)
	for n := range tracker.RecheckBatch {
		ids = append(ids, recheckable(t, p, fmt.Sprintf("change %d", n), ""))
	}

	noErr(t, p.deputyRecheck(ctx))

	answers := []tracker.Rechecked{{Item: ids[0], Right: true, Why: "holds"},
		{Item: ids[1], Why: "it broke", Title: "Undo the change", Body: "It broke."}, {Item: 9999, Right: true, Why: "x"}}

	stray := area.Run{Area: "keeper", Kind: area.KindMessage, Output: area.Output{DeputyRechecked: answers}}
	if o := p.carryOut(ctx, &stray); len(o.Issues) != 0 || len(o.Errors) != 1 {
		t.Errorf("keeper's answer: %+v, want it refused", o)
	}

	untaken := area.Run{Area: recheckAgent, Kind: area.KindMessage, Output: area.Output{DeputyRechecked: answers}}
	if o := p.carryOut(ctx, &untaken); len(o.Issues) != 0 || len(o.Errors) != len(answers) {
		t.Errorf("the answer of a run without the message: %+v, want each entry refused", o)
	}

	run, err := p.areaRuns().Start(ctx, recheckAgent, area.KindMessage, "", []int64{recheckMessages(t, p)[0].ID})
	noErr(t, err)

	run.Output = area.Output{DeputyRechecked: answers}

	// The run also holds a message of another agent, then the user's.
	res, err := p.db.ExecContext(ctx, `INSERT INTO delivery (at, channel, recipient, sender, body, expects, transport, taken_by_run)
		VALUES (1, 'run', ?, 'keeper', 'all are right', 'answer', 'delivered', ?)`, recheckAgent, run.ID)
	noErr(t, err)
	other, err := res.LastInsertId()
	noErr(t, err)

	if o := p.carryOut(ctx, &run); len(o.Issues) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "keeper") {
		t.Errorf("the answer of a run with keeper's message: %+v, want it refused", o)
	}

	_, err = p.db.ExecContext(ctx, `UPDATE delivery SET sender = 'user' WHERE id = ?`, other)
	noErr(t, err)

	o := p.carryOut(ctx, &run)
	if len(o.Issues) != 1 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "#9999") {
		t.Fatalf("outcome %+v, want one issue and the unknown one refused", o)
	}

	i, err := p.tracker.Get(ctx, o.Issues[0])
	noErr(t, err)

	if i.Title != "Undo the change" || i.Origin != tracker.OriginArea+recheckAgent || len(i.Approvals) != 0 {
		t.Errorf("filed %+v", i)
	}

	_, last, err := p.tracker.LastRechecks(ctx)
	noErr(t, err)

	k := slices.IndexFunc(last, func(r tracker.Recheck) bool { return r.Item == ids[1] })
	if k < 0 || last[k].Right || last[k].Filed != i.ID || last[k].Answered == 0 {
		t.Errorf("stored %+v, want guard's answer with its issue", last)
	}
}

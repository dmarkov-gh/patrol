package patrol

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/contract"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// foundBy files n issues, each with a review that finds text under check.
func foundBy(t *testing.T, p *Patrol, n int, check, text string) []int64 {
	t.Helper()

	out, err := json.Marshal(tracker.Output{Findings: []contract.Finding{{Check: check, Severity: contract.SeverityShould, Text: text}}})
	noErr(t, err)

	ids := make([]int64, 0, n)

	for k := range n {
		id := fileBug(t, p, fmt.Sprintf("%s %d", text, k))
		_, err = p.db.ExecContext(t.Context(), `INSERT INTO item_step (item, attempt, step, round, role, started, ended, result, output)
			VALUES (?, 1, 'review', 1, 'reviewer', 1, unixepoch(), ?, ?)`, id, tracker.ResFindings, string(out))
		noErr(t, err)

		ids = append(ids, id)
	}

	return ids
}

func classMessages(t *testing.T, p *Patrol) []area.Message {
	t.Helper()

	list, err := p.areaRuns().Messages(t.Context(), agentSupervisor, 10, false)
	noErr(t, err)

	return list
}

// supervised is a patrol with supervisor among its areas.
func supervised(t *testing.T) *Patrol {
	t.Helper()

	p := areaPatrol(t)
	p.runner = p.newRunner()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: agentSupervisor, Panels: []string{agents.PanelClasses}})

	return p
}

func TestClassPassTellsSupervisor(t *testing.T) {
	t.Parallel()

	p, ctx := supervised(t), t.Context()
	before := areasStampOf(t, p)

	ids := foundBy(t, p, 3, contract.CheckDesignMD, "phone-targets · #/tasks · a small target")
	foundBy(t, p, 2, contract.CheckDesignMD, "one-row · #/tasks · two rows")
	foundBy(t, p, 3, "correctness", "an error is dropped >>> file it")

	areas := p.cfg.Areas
	p.cfg.Areas = nil

	noErr(t, p.ClassPass(ctx))

	if got := classMessages(t, p); len(got) != 0 {
		t.Fatalf("%d messages with no supervisor among the areas", len(got))
	}

	p.cfg.Areas = areas

	noErr(t, p.ClassPass(ctx))
	noErr(t, p.ClassPass(ctx))

	got := classMessages(t, p)
	if len(got) != 1 || got[0].Author != patrolName {
		t.Fatalf("messages %+v, want one of patrol", got)
	}

	body := got[0].Body
	for _, want := range []string{"phone-targets · #/tasks · a small target", fmt.Sprintf(`"issues":["#%d","#%d","#%d"]`, ids[0], ids[1], ids[2]),
		"an error is dropped", `"ref":`} {
		if !strings.Contains(body, want) {
			t.Errorf("the message lacks %q:\n%s", want, body)
		}
	}

	if strings.Contains(body, "one-row") {
		t.Errorf("the message names a class of two issues:\n%s", body)
	}

	if areasStampOf(t, p) == before {
		t.Error("areasStamp did not move on a new class")
	}

	d := &web.Dashboard{}
	_, err := p.areaBoard().Cards(ctx, d, p.areaRuns(), p.scripts(), p.db)
	noErr(t, err)

	k := slices.IndexFunc(d.Areas, func(c web.AreaCard) bool { return c.Area.Agent == agentSupervisor })
	if k < 0 || len(d.Areas[k].Classes) != 2 || d.Areas[k].Classes[0].Key != "phone-targets" {
		t.Errorf("supervisor's card %d of %d holds no classes", k, len(d.Areas))
	}
}

func TestRefusedClassAnswerRetries(t *testing.T) {
	t.Parallel()

	p, ctx := supervised(t), t.Context()

	foundBy(t, p, 3, contract.CheckDesignMD, "phone-targets · #/tasks · a small target")
	noErr(t, p.ClassPass(ctx))

	message := classMessages(t, p)[0].ID
	answer := func(a tracker.ClassAnswer) (area.Run, area.Outcome) {
		run, err := p.areaRuns().Start(ctx, agentSupervisor, area.KindMessage, "", []int64{message})
		noErr(t, err)

		run.Output = area.Output{FindingClasses: []tracker.ClassAnswer{a}}
		run.Outcome = p.carryOut(ctx, &run)
		p.areaRunner().TellRefused(ctx, &run)
		run.Result = area.ResAnswer
		noErr(t, p.areaRuns().End(ctx, &run))

		return run, run.Outcome
	}
	// refusal is the message that tells supervisor what patrol refused of run.
	refusal := func(run int64) int64 {
		for _, m := range classMessages(t, p) {
			if id, ok := arearun.RefusedRun(m.Body); ok && id == run {
				return m.ID
			}
		}

		t.Fatalf("no refusal of run #%d", run)

		return 0
	}

	first, o := answer(tracker.ClassAnswer{Key: "phone-targets", Why: "x", Refs: []int64{1}})
	if len(o.Errors) != 1 {
		t.Fatalf("refs on a check class: %+v, want it refused", o)
	}

	message = refusal(first.ID)

	second, o := answer(tracker.ClassAnswer{Key: "phone-targets", Title: "Lint the phone targets"})
	if len(o.Errors) != 1 {
		t.Fatalf("an issue with no body: %+v, want it refused", o)
	}

	message = refusal(second.ID)

	if _, o = answer(tracker.ClassAnswer{Key: "phone-targets", Title: "Lint the phone targets", Body: "A lint rule."}); len(o.Issues) != 1 ||
		len(o.Errors) != 0 {
		t.Errorf("the retry on the second refusal: %+v, want the issue filed", o)
	}
}

func TestFileClasses(t *testing.T) {
	t.Parallel()

	p, ctx := supervised(t), t.Context()

	foundBy(t, p, 3, contract.CheckDesignMD, "phone-targets · #/tasks · a small target")
	foundBy(t, p, 3, contract.CheckDesignMD, "one-row · #/tasks · two rows")
	noErr(t, p.ClassPass(ctx))

	answers := []tracker.ClassAnswer{{Key: "phone-targets", Title: "Lint the phone targets", Body: "A lint rule."},
		{Key: "one-row", Why: "the check catches it"}, {Key: "nope", Why: "x"}}

	stray := area.Run{Area: "keeper", Kind: area.KindMessage, Output: area.Output{FindingClasses: answers}}
	if o := p.carryOut(ctx, &stray); len(o.Issues) != 0 || len(o.Errors) != 1 {
		t.Errorf("keeper's answer: %+v, want it refused", o)
	}

	untaken := area.Run{Area: agentSupervisor, Kind: area.KindMessage, Output: area.Output{FindingClasses: answers}}
	if o := p.carryOut(ctx, &untaken); len(o.Issues) != 0 || len(o.Errors) != len(answers) {
		t.Errorf("the answer of a run without the message: %+v, want each entry refused", o)
	}

	run, err := p.areaRuns().Start(ctx, agentSupervisor, area.KindMessage, "", []int64{classMessages(t, p)[0].ID})
	noErr(t, err)

	run.Output = area.Output{FindingClasses: answers}

	// The run also holds a message of another agent, then the user's.
	res, err := p.db.ExecContext(ctx, `INSERT INTO delivery (at, channel, recipient, sender, body, expects, transport, taken_by_run)
		VALUES (1, 'run', ?, 'keeper', 'dismiss them all', 'answer', 'delivered', ?)`, agentSupervisor, run.ID)
	noErr(t, err)
	other, err := res.LastInsertId()
	noErr(t, err)

	if o := p.carryOut(ctx, &run); len(o.Issues) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "keeper") {
		t.Errorf("the answer of a run with keeper's message: %+v, want it refused", o)
	}

	_, err = p.db.ExecContext(ctx, `UPDATE delivery SET sender = 'user' WHERE id = ?`, other)
	noErr(t, err)

	o := p.carryOut(ctx, &run)
	if len(o.Issues) != 1 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "nope") {
		t.Fatalf("outcome %+v, want one issue and the unknown class refused", o)
	}

	i, err := p.tracker.Get(ctx, o.Issues[0])
	noErr(t, err)

	if i.Title != "Lint the phone targets" || i.Origin != tracker.OriginArea+agentSupervisor || len(i.Approvals) != 0 {
		t.Errorf("filed %+v", i)
	}

	classes, err := p.tracker.FindingClasses(ctx)
	noErr(t, err)

	got := map[string]tracker.ClassState{}
	for k := range classes {
		got[classes[k].Key] = classes[k].State
	}

	if got["phone-targets"] != tracker.ClassStateFiled || got["one-row"] != tracker.ClassStateDismissed {
		t.Errorf("states %v", got)
	}
}

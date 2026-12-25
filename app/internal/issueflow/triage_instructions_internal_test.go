package issueflow

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/instruction"
	"patrol/internal/tracker"
)

// testTargets are the targets the schemas of these tests offer.
var testTargets = []string{targetRequest}

const targetRequest = "tasks.request"

func TestSchemaInstructions(t *testing.T) {
	t.Parallel()

	item := `"instructions":{"items":{"properties":{"detail":{"type":"string"},"repos":{"items":{"type":"string"},"type":"array"},` +
		`"target":{"enum":["tasks.request"]},"text":{"maxLength":500,"type":"string"}},"required":["target","text"],"type":"object"},` +
		`"type":"array"}`

	for _, c := range []struct {
		kind tracker.Kind
		step string
		want int
	}{
		{tracker.KindPart, tracker.StepCode, 1},
		{tracker.KindPart, tracker.StepReview, 1},
		{tracker.KindReview, tracker.StepReview, 1},
		{tracker.KindIssue, tracker.StepGroom, 0},
		{tracker.KindIssue, tracker.StepCode, 0},
		{tracker.KindIssue, tracker.StepReview, 0},
		{tracker.KindIssue, tracker.StepDesign, 0},
	} {
		schema := engine.Schema(c.kind, c.step, testTargets)
		if got := strings.Count(schema, item); got != c.want || strings.Count(schema, `"instructions":`) != c.want {
			t.Errorf("%s %s offers instructions %d times, want %d: %s", c.kind, c.step, got, c.want, schema)
		}

		var s struct {
			Required []string `json:"required"`
		}

		noErr(t, json.Unmarshal([]byte(schema), &s))

		if slices.Contains(s.Required, "instructions") {
			t.Errorf("%s %s requires instructions", c.kind, c.step)
		}
	}

	triage, err := json.Marshal(engine.TriagedSchema(nil, testTargets))
	noErr(t, err)

	if got := strings.Count(string(triage), item); got != 1 {
		t.Errorf("triage decisions offer instructions %d times, want 1: %s", got, triage)
	}
}

// instructCase is a step answered through endOf, and the leader of its item.
type instructCase struct {
	id                 int64
	kind               tracker.Kind
	step, role, result string
	out                tracker.Output
	leader             string
}

func (c *instructCase) end(t *testing.T, r *Runner, list []tracker.RepoInstruction) tracker.End {
	t.Helper()

	st := &tracker.Step{Item: c.id, Step: c.step, Role: c.role, Attempt: 1, Round: 1}
	noErr(t, os.MkdirAll(filepath.Dir(r.stepLog(st)), 0o700))

	out := c.out
	out.Instructions = list
	writeAnswer(t, r, st, c.result, &out)

	return r.endOf(t.Context(), st, c.kind)
}

// check files one instruction from c's step, accepted and then refused.
func (c *instructCase) check(t *testing.T, r *Runner) {
	t.Helper()

	var (
		filed, told []string
		refusal     error
	)

	stub(r).instruct = func(_ context.Context, agent, source, target string, repos []string, text, detail string) error {
		filed = append(filed, strings.Join([]string{agent, source, target, strings.Join(repos, " "), text, detail}, "|"))

		return refusal
	}
	stub(r).tell = func(_ context.Context, to, text string, _ bus.Topic) { told = append(told, to+": "+text) }
	keys, _ := sinkKeys(r)

	list := []tracker.RepoInstruction{{Target: targetRequest, Repos: []string{"a"}, Text: "stub the client", Detail: "x.go:1"}}
	plain := c.end(t, r, nil)
	got := c.end(t, r, list)

	from := fmt.Sprintf("From #%d %s, step %s.", c.id, c.role, c.step)
	if want := []string{c.role + "|" + c.leader + "|" + targetRequest + "|a|stub the client|x.go:1\n" + from}; !slices.Equal(filed, want) || len(told) != 0 {
		t.Errorf("%s %s: filed %q, told %q, want %q", c.kind, c.step, filed, told, want)
	}

	refusal = fmt.Errorf("%w: target %s needs field repos", instruction.ErrTarget, targetRequest)
	refused := c.end(t, r, list)

	for _, e := range []*tracker.End{&got, &refused} {
		if e.Result != plain.Result || e.Output.Report != plain.Output.Report ||
			!slices.Equal(e.Output.Findings, plain.Output.Findings) {
			t.Errorf("%s %s: ended %s %+v, want %s %+v", c.kind, c.step, e.Result, e.Output, plain.Result, plain.Output)
		}
	}

	refusal = instruction.ErrLong

	c.end(t, r, list)
	c.checkRefusals(t, *keys, told)
}

// checkRefusals: of the two refusals only the first, a bad target, is an error; the leader hears of both.
func (c *instructCase) checkRefusals(t *testing.T, keys, told []string) {
	t.Helper()

	if want := []string{"runner-instruction"}; !slices.Equal(keys, want) {
		t.Errorf("%s %s: errors %q, want %q", c.kind, c.step, keys, want)
	}

	if len(told) != 2 {
		t.Fatalf("%s %s: told %q, want two", c.kind, c.step, told)
	}

	for i, reason := range []string{"target " + targetRequest + " needs field repos", instruction.ErrLong.Error()} {
		for _, want := range []string{c.leader + ": ", "for " + targetRequest + " refused", "stub the client", "x.go:1", reason} {
			if !strings.Contains(told[i], want) {
				t.Errorf("%s %s: told %q lacks %q", c.kind, c.step, told[i], want)
			}
		}
	}
}

// cleanReview is a review's answer in mode with every check covered.
func cleanReview(mode contract.Mode) (out tracker.Output) {
	out.Report = "read it"
	for _, c := range contract.Checks(mode) {
		out.OK = append(out.OK, contract.OK{Check: c, Read: "the diff"})
	}

	return out
}

func TestStepInstructions(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	part, review := filePart(t, r, "notes", "S").ID, fileReview(t, r, 1, "abc")

	for _, c := range []instructCase{
		{part, tracker.KindPart, tracker.StepCode, tracker.RoleCoder, tracker.ResQuestion,
			tracker.Output{Report: "?"}, tracker.RoleForeman},
		{part, tracker.KindPart, tracker.StepReview, tracker.RoleReviewer, contract.VerdictApprove,
			cleanReview(contract.ModePart), tracker.RoleForeman},
		{review, tracker.KindReview, tracker.StepReview, tracker.RoleReviewer, contract.VerdictApprove,
			cleanReview(contract.ModeMR), tracker.RoleInspector},
	} {
		c.check(t, r)
	}

	stub(r).instruct = func(context.Context, string, string, string, []string, string, string) error {
		t.Error("instructAll filed a triage's instruction")

		return nil
	}
	r.InstructAll(t.Context(), &tracker.Step{Item: part, Step: tracker.StepTriage}, tracker.KindIssue,
		[]tracker.RepoInstruction{{Target: targetRequest, Repos: []string{"a"}, Text: "stub the client"}})
}

func TestRoutedFindingFiledOnce(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	part := filePart(t, r, "notes", "S").ID
	away := contract.Finding{Path: "a.md", Line: 19, Text: "no log line", Routed: "docs"}
	named := contract.Finding{Path: "b.md", Text: "stale", Routed: "docs", Instruction: 40}
	other := contract.Finding{Path: "c.go", Text: "their side", Routed: "#9"}

	noErr(t, r.t.SetState(t.Context(), part, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	for round := range 2 {
		st, err := r.t.StartStep(t.Context(), part, tracker.StepReview, tracker.RoleReviewer, tracker.Tier{})
		noErr(t, err)

		out := tracker.Output{Findings: []contract.Finding{away, named, other}}
		r.RouteAll(t.Context(), &st, tracker.KindPart, &out)

		got := []int64{out.Findings[0].Instruction, out.Findings[1].Instruction, out.Findings[2].Instruction}
		if want := []int64{1, 40, 0}; !slices.Equal(got, want) {
			t.Errorf("round %d: instructions %v, want %v", round+1, got, want)
		}

		_, err = r.t.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResClean, Output: out})
		noErr(t, err)
	}

	if want := []string{"docs|a.md:19 — no log line"}; !slices.Equal(stub(r).routed, want) {
		t.Errorf("routed %q, want %q", stub(r).routed, want)
	}
}

func TestInstructAllKeepsResult(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	part := filePart(t, r, "notes", "S").ID
	told := []string{}

	stub(r).instruct = func(context.Context, string, string, string, []string, string, string) error {
		return fmt.Errorf("%w: target %s needs field repos", instruction.ErrTarget, targetRequest)
	}
	stub(r).tell = func(_ context.Context, to, text string, _ bus.Topic) { told = append(told, to+": "+text) }

	c := instructCase{part, tracker.KindPart, tracker.StepCode, tracker.RoleCoder, tracker.ResQuestion,
		tracker.Output{Report: "?"}, tracker.RoleForeman}
	plain := c.end(t, r, nil)
	refused := c.end(t, r, []tracker.RepoInstruction{{Target: targetRequest, Text: "stub the client"}})

	if refused.Result != plain.Result || refused.Output.Report != plain.Output.Report {
		t.Errorf("a refused proposal ended %s %q, want %s %q", refused.Result, refused.Output.Report, plain.Result, plain.Output.Report)
	}

	if len(told) != 1 || !strings.Contains(told[0], targetRequest) || !strings.Contains(told[0], "field repos") {
		t.Errorf("the leader was told %q, want the target and the field named", told)
	}
}

func TestTriageFilesInstructions(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var filed []string

	stub(r).instruct = func(_ context.Context, agent, source, _ string, repos []string, text, _ string) error {
		filed = append(filed, agent+"/"+source+" "+strings.Join(repos, " ")+": "+text)

		return nil
	}

	id, other := fileIssue(t, r), fileIssue(t, r)
	end := &tracker.End{Result: tracker.ResWontfix, Output: tracker.Output{Report: "proposed",
		Instructions: []tracker.RepoInstruction{{Target: targetRequest, Repos: []string{"a"}, Text: "stub the client"}}}}
	noErr(t, r.applyTriage(t.Context(), &tracker.Step{Item: id, Step: tracker.StepTriage}, end))

	batched := tracker.Triaged{Issue: other, Result: tracker.ResWontfix, Report: "proposed too",
		Instructions: []tracker.RepoInstruction{{Target: targetRequest, Repos: []string{"b"}, Text: "pin the tool"}}}
	noErr(t, r.triageOther(t.Context(), &batched))

	if want := []string{"steward/steward a: stub the client", "steward/steward b: pin the tool"}; !slices.Equal(filed, want) {
		t.Errorf("filed %q, want %q", filed, want)
	}

	for _, n := range []int64{id, other} {
		if got := stateOf(t, r, n); got != tracker.StateWontfix {
			t.Errorf("#%d %s, want wontfix", n, got)
		}
	}
}

func TestTriageRefusedInstructionAsksUser(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var refusal error

	stub(r).instruct = func(context.Context, string, string, string, []string, string, string) error { return refusal }
	keys, _ := sinkKeys(r)

	for _, c := range []struct {
		refusal error
		reason  string
		errors  []string
	}{
		{instruction.ErrLong, instruction.ErrLong.Error(), nil},
		{fmt.Errorf("%w: no checkout", instruction.ErrTarget), "no checkout", []string{"runner-instruction"}},
	} {
		refusal, *keys = c.refusal, nil

		id := fileIssue(t, r)
		end := &tracker.End{Result: tracker.ResWontfix, Output: tracker.Output{Report: "outside this repo",
			Instructions: []tracker.RepoInstruction{{Target: targetRequest, Repos: []string{"nope"}, Text: "stub the client"}}}}
		noErr(t, r.applyTriage(t.Context(), &tracker.Step{Item: id, Step: tracker.StepTriage}, end))

		if got := stateOf(t, r, id); got == tracker.StateWontfix || end.Result != tracker.ResWontfix || !end.Output.Unsure {
			t.Errorf("#%d %s, end %s unsure %v, want an open unsure wontfix", id, got, end.Result, end.Output.Unsure)
		}

		for _, want := range []string{"outside this repo", targetRequest, "stub the client", c.reason} {
			if !strings.Contains(end.Output.Report, want) {
				t.Errorf("report %q lacks %q", end.Output.Report, want)
			}
		}

		if !slices.Equal(*keys, c.errors) {
			t.Errorf("%v: errors %q, want %q", c.refusal, *keys, c.errors)
		}
	}
}

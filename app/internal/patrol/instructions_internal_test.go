package patrol

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	issuesfeature "patrol/features/issues"
	reviewsfeature "patrol/features/reviews"
	tasksfeature "patrol/features/tasks"
	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/engine"
	"patrol/internal/instruction"
	"patrol/internal/roles/rolestest"
	"patrol/internal/tracker"
)

// The other targets the built-in features declare.
const (
	targetIssueTriage = "issues.triage"
	targetIssueReview = "issues.review"
	targetDeputy      = issuesfeature.TargetDeputy
	targetErrors      = "errors.triage"
	targetGuide       = "tasks.guide"
	targetPartReview  = "tasks.review"
	targetRequest     = tasksfeature.TargetRequest
	targetTexts       = tasksfeature.TargetTexts
	targetReview      = reviewsfeature.TargetReview
)

// instruct gives p its instructions under the declared targets and the checkouts a and b.
func instruct(t *testing.T, p *Patrol) *Patrol {
	t.Helper()

	p.instructions = instruction.New(p.paths, p.db, nil)
	p.setTargets(testRegistry(t))
	p.paths.Repos = filepath.Join(p.paths.Root, "repos")

	for _, repo := range []string{"a", "b"} {
		noErr(t, os.MkdirAll(filepath.Join(p.paths.Repos, repo, ".git"), 0o750))
	}

	return p
}

// instructionPatrol is a steward patrol with its instructions.
func instructionPatrol(t *testing.T) *Patrol {
	t.Helper()

	return instruct(t, stewardPatrol(t))
}

func TestTargetDelivery(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()

	const inB = "work in b"

	texts := []string{targetReview, targetPartReview, targetIssueReview, targetIssueTriage, targetErrors, targetRequest, targetGuide,
		targetTexts, targetDeputy, inB}
	repoed := []string{targetReview, targetPartReview, targetRequest, targetGuide}

	for _, x := range texts[:len(texts)-1] {
		if slices.Contains(repoed, x) {
			addFlagged(t, p, "for "+x, x, "a")
		} else {
			addFlagged(t, p, "for "+x, x)
		}
	}

	addFlagged(t, p, "for "+inB, targetRequest, "b")

	part := func(repo string) *tracker.Item { return &tracker.Item{Kind: tracker.KindPart, Repo: repo} }
	review := func(repo string) *tracker.Item { return &tracker.Item{Kind: tracker.KindReview, Repo: repo} }
	issue := &tracker.Item{Kind: tracker.KindIssue}

	check := func(who, block string, want []string) {
		t.Helper()

		var got []string

		for _, x := range texts {
			if strings.Contains(block, "for "+x+" (") {
				got = append(got, x)
			}
		}

		if !slices.Equal(got, want) {
			t.Errorf("%s reads %q, want %q", who, got, want)
		}
	}

	for _, c := range []struct {
		agent, step string
		item        *tracker.Item
		want        []string
	}{
		{tracker.RoleReviewer, tracker.StepReview, review("a"), []string{targetReview}},
		{tracker.RoleReviewer, tracker.StepAnswer, review("a"), []string{targetReview}},
		{tracker.RoleReviewer, tracker.StepReview, review("b"), nil},
		{tracker.RoleReviewer, tracker.StepReview, part("a"), []string{targetPartReview}},
		{tracker.RoleReviewer, tracker.StepReview, part("b"), nil},
		{tracker.RoleReviewer, tracker.StepReview, issue, []string{targetIssueReview}},
		{tracker.RoleCoder, tracker.StepCode, part("a"), nil},
		{tracker.RoleCoder, tracker.StepCode, issue, nil},
		{tracker.RoleEditor, tracker.StepDraft, part("b"), []string{targetTexts}},
		{tracker.RoleSteward, tracker.StepTriage, issue, []string{targetIssueTriage}},
	} {
		check(fmt.Sprintf("%s at %s of %s %s", c.agent, c.step, c.item.Kind, c.item.Repo), p.stepInstructions(ctx, c.agent, c.step, c.item), c.want)
	}

	for _, c := range []struct {
		agent, run string
		want       []string
	}{
		{tracker.RoleForeman, area.KindDeep, nil},
		{tracker.RoleForeman, area.KindMessage, nil},
		{tracker.RoleInspector, area.KindDeep, []string{targetReview}},
		{tracker.RoleSteward, area.KindMessage, []string{targetIssueTriage}},
		{tracker.RoleSteward, area.KindDeep, nil},
		{"mechanic", area.KindDeep, []string{targetErrors}},
		{"guard", area.KindDeep, nil},
		{"guard", area.KindMessage, nil},
	} {
		var b strings.Builder

		noErr(t, p.areaBrief().Instructions(ctx, &b, areabrief.AreaReader(&area.Area{Agent: c.agent}, c.run), instruction.WayRules))
		check(c.agent+" in a run "+c.run, b.String(), c.want)
	}
}

func TestDeputyInstructions(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()

	want := func(when string, texts ...string) {
		t.Helper()

		if got, over, err := p.deputyInstructions(ctx); err != nil || len(over) != 0 || !slices.Equal(got, texts) {
			t.Errorf("%s: the deputy reads %q, over %v, %v; want %q", when, got, over, err, texts)
		}
	}

	addFlagged(t, p, "on", targetDeputy)
	asked := addFlagged(t, p, "asked off", targetDeputy)
	gone := addFlagged(t, p, "off", targetDeputy)
	addFlagged(t, p, "another's", targetIssueTriage)

	noErr(t, p.instructions.AskOff(ctx, asked, "user", "done", ""))
	noErr(t, p.instructions.AskOff(ctx, gone, "user", "done", ""))
	noErr(t, p.instructions.Approve(ctx, gone))

	proposed, err := p.instructions.Add(ctx, "proposed", "", targetDeputy, nil, "area:steward", false)
	noErr(t, err)

	want("with a proposal", "on", "asked off")

	noErr(t, p.instructions.Approve(ctx, proposed))
	want("after your yes", "on", "asked off", "proposed")

	var last int64
	for k := range instruction.Limit/instruction.MaxText + 1 {
		last = addFlagged(t, p, strings.Repeat(string(rune('a'+k)), instruction.MaxText), targetDeputy)
	}

	if _, over, oerr := p.deputyInstructions(ctx); oerr != nil || !slices.Contains(over, last) {
		t.Errorf("over %v, %v; want instruction %d among them", over, oerr, last)
	}
}

func TestStepInstructWiring(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()

	const leader = tracker.RoleForeman

	repoA := []string{"a"}

	noErr(t, p.stepInstruct(ctx, tracker.RoleCoder, leader, targetRequest, repoA, "stub the client", "x.go:1"))
	noErr(t, p.stepInstruct(ctx, tracker.RoleCoder, leader, targetRequest, repoA, "stub the client", "x.go:1"))

	all, err := p.instructions.ListAll(ctx)
	noErr(t, err)

	if len(all) != 1 || all[0].State != instruction.StateProposed || all[0].Target != targetRequest ||
		!slices.Equal(all[0].Marks, []instruction.Mark{{Repo: "a"}}) ||
		all[0].Source != leader || all[0].Asker != leader || all[0].Detail != "x.go:1" {
		t.Fatalf("instructions %+v, want one request the foreman proposed for a with its detail", all)
	}

	if err = p.stepInstruct(ctx, tracker.RoleCoder, leader, targetRequest, []string{"nope"}, "x", ""); !errors.Is(err, instruction.ErrTarget) {
		t.Errorf("an unknown repo: %v, want refused", err)
	}

	if err = p.stepInstruct(ctx, tracker.RoleCoder, leader, targetRequest, repoA, strings.Repeat("x", instruction.MaxText+1), ""); !errors.Is(err, instruction.ErrLong) {
		t.Errorf("a long text: %v, want refused", err)
	}

	err = p.stepInstruct(ctx, tracker.RoleCoder, leader, targetTexts, nil, "x", "")
	if !errors.Is(err, instruction.ErrTarget) || !strings.Contains(err.Error(), targetTexts) {
		t.Errorf("a target the coder does not propose into: %v, want it named", err)
	}

	err = p.stepInstruct(ctx, tracker.RoleCoder, leader, targetRequest, nil, "x", "")
	if !errors.Is(err, instruction.ErrTarget) || !strings.Contains(err.Error(), "field repos") {
		t.Errorf("a request without repos: %v, want the field named", err)
	}

	id, err := p.stepRoute(ctx, tracker.RoleReviewer, leader, "a", "log the budget", "From #7 reviewer, step review.")
	noErr(t, err)

	if same, serr := p.stepRoute(ctx, tracker.RoleReviewer, leader, "a", "log the budget", ""); id == 0 || same != 0 || serr != nil {
		t.Errorf("routed %d, then %d %v; want an id, then 0", id, same, serr)
	}

	block := p.proposalBlock(ctx, tracker.RoleReviewer, tracker.StepReview, &tracker.Item{ID: 7, Kind: tracker.KindPart, Repo: "b"})
	if !strings.Contains(block, fmt.Sprintf("#%d [", id)) {
		t.Errorf("the block lacks request #%d filed from the part:\n%s", id, block)
	}
}

func TestInstructionSchemaByProposer(t *testing.T) {
	t.Parallel()

	p := instructionPatrol(t)

	enum := func(schema string) []string {
		var s struct {
			Properties map[string]struct {
				Items struct {
					Required   []string `json:"required"`
					Properties map[string]struct {
						Enum []string `json:"enum"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"properties"`
		}

		noErr(t, json.Unmarshal([]byte(schema), &s))

		in, ok := s.Properties["instructions"]
		if !ok {
			return nil
		}

		if !slices.Equal(in.Items.Required, []string{"target", "text"}) || strings.Contains(schema, "oneOf") {
			t.Errorf("instructions %v, want one flat object requiring target and text", in.Items.Required)
		}

		return in.Items.Properties["target"].Enum
	}

	for _, agent := range []string{tracker.RoleCoder, tracker.RoleReviewer, tracker.RoleSteward, tracker.RoleForeman, tracker.RoleInspector,
		"mechanic", "supervisor", "scribe", "keeper"} {
		want := p.proposableIDs(agent)

		var schemas []string

		switch agent {
		case tracker.RoleCoder:
			schemas = []string{engine.Schema(tracker.KindPart, tracker.StepCode, want)}
		case tracker.RoleReviewer:
			schemas = []string{engine.Schema(tracker.KindPart, tracker.StepReview, want), engine.Schema(tracker.KindReview, tracker.StepReview, want)}
		default:
			a, _ := p.cfg.Areas.Get(agent)
			schemas = []string{p.answerSchema(agent), areaSchema(rolestest.Must(), agent, &a, nil, want)}
		}

		for _, s := range schemas {
			if got := enum(s); !slices.Equal(got, want) {
				t.Errorf("%s: target enum %v, want %v", agent, got, want)
			}
		}

		if agent == "scribe" || agent == "keeper" {
			if len(want) != 0 {
				t.Errorf("%s proposes into %v", agent, want)
			}
		} else if len(want) == 0 {
			t.Errorf("%s has no target", agent)
		}
	}
}

func TestAskedIndex(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()

	propose := func(text, repo string) int64 {
		id, err := p.instructions.Propose(ctx, tracker.RoleCoder, text, "", targetRequest, []string{repo}, tracker.RoleForeman)
		noErr(t, err)

		return id
	}

	propose("other repo", "b")

	for i := range 12 {
		propose(fmt.Sprintf("open %d", i), "a")
	}

	_, err := p.instructions.Reject(ctx, propose(strings.Repeat("w", 200), "a"), "not now")
	noErr(t, err)

	part := &tracker.Item{Kind: tracker.KindPart, Repo: "a"}
	block := p.stepInstructions(ctx, tracker.RoleCoder, tracker.StepCode, part)

	_, asked, ok := strings.Cut(block, "not your work")
	if !ok {
		t.Fatalf("no already-asked index in:\n%s", block)
	}

	lines := strings.Split(strings.TrimSpace(asked), "\n")[1:]
	if len(lines) != askedMax || strings.Contains(asked, "other repo") || strings.Contains(asked, strings.Repeat("w", instruction.MaxAskedText+1)) ||
		!strings.Contains(lines[0], "rejected: not now") {
		t.Errorf("the index has %d lines, want %d, the rejection first, none of the other repo, no text over the cap:\n%s", len(lines), askedMax, asked)
	}

	all, err := p.instructions.Asked(ctx, []string{"a"}, 0)
	noErr(t, err)

	if len(all) != 13 {
		t.Errorf("all asked: %d rows, want 13", len(all))
	}
}

// addFlagged files the user's instruction that agents may ask off.
func addFlagged(t *testing.T, p *Patrol, text, target string, repos ...string) int64 {
	t.Helper()

	id, err := p.instructions.Add(t.Context(), text, "", target, repos, "user", true)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// wantState fails unless the instruction is in state, and returns it.
func wantState(t *testing.T, p *Patrol, id int64, state string) instruction.Instruction {
	t.Helper()

	x, err := p.instructions.Get(t.Context(), id)
	noErr(t, err)

	if x.State != state {
		t.Errorf("instruction %+v, want state %s", x, state)
	}

	return x
}

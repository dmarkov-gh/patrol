package patrol

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	errorsfeature "patrol/features/errors"
	issuesfeature "patrol/features/issues"
	reviewsfeature "patrol/features/reviews"
	tasksfeature "patrol/features/tasks"
	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/areaboard"
	"patrol/internal/areabrief"
	"patrol/internal/areachat"
	"patrol/internal/areaout"
	"patrol/internal/areaplan"
	"patrol/internal/arearun"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/flow"
	"patrol/internal/gate"
	"patrol/internal/instruction"
	"patrol/internal/issueflow"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/repotest"
	"patrol/internal/reviewflow"
	"patrol/internal/reviews"
	"patrol/internal/roles"
	"patrol/internal/roles/rolestest"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func areaPatrol(t *testing.T) *Patrol {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.New(pp, db).WithRoles(rolestest.Must())

	p := &Patrol{
		manifest: testManifest(), db: db, paths: pp, sessions: sessions, previews: preview.New(pp, db, sessions), tracker: tracker.New(db),
		board: dashboard.NewKeeper(filepath.Join(dir, "patrol.json"), testManifest(), testSpecs()),
		cfg: &Config{Tuning: tuned(func(t *Tuning) { t.AreaParallel, t.AreaTimeout, t.JobOutput = 1, time.Hour, 1000 }), Areas: area.Areas{
			{Agent: "keeper", Title: "Integrity", Scope: area.ScopePatrol, Deep: time.Hour, DeepFeature: "store", Jobs: []area.AgentJob{
				{Feature: "store", Name: "check-app", Every: time.Hour, Timeout: time.Minute},
				{Feature: "store", Name: "disk", Every: time.Hour, Timeout: time.Minute},
			}},
		}},
	}
	p.Use(errorsfeature.New(p, errorsfeature.Config{}).Module())
	useTeam(p)
	useLoop(p, "")

	return p
}

func TestSentByListsUserMessages(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	res, err := p.db.ExecContext(ctx, `INSERT INTO area_run (area, kind, started) VALUES ('keeper', 'chat', 1)`)
	if err != nil {
		t.Fatal(err)
	}

	run, _ := res.LastInsertId()
	add := func(at int64, kind, transport string) int64 {
		id, ierr := bus.Insert(ctx, p.db, &bus.Row{At: at, Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "keeper",
			Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAnswer, Kind: kind, Transport: transport, AboutRun: run})
		if ierr != nil {
			t.Fatal(ierr)
		}

		return id
	}

	open, action, read := add(1, bus.KindMessage, bus.TransportDelivered), add(2, bus.KindAction, bus.TransportDelivered),
		add(3, bus.KindMessage, bus.TransportRead)

	got, err := areaboard.SentBy(ctx, p.db, "keeper", 0, web.DefaultLimits().Window)
	if err != nil {
		t.Fatal(err)
	}

	seen := make([]string, 0, len(got))

	for i := range got {
		seen = append(seen, fmt.Sprintf("%d %s %s", got[i].ID, got[i].Kind, got[i].State))
	}

	if want := []string{fmt.Sprintf("%d message open", open), fmt.Sprintf("%d action open", action),
		fmt.Sprintf("%d message read", read)}; !slices.Equal(seen, want) {
		t.Errorf("sent %v; want %v", seen, want)
	}
}

// longBanter gives keeper 30 ended runs, 3 queued messages and 2 messages it sent about its newest runs: 35 turns.
func longBanter(t *testing.T, p *Patrol) {
	t.Helper()

	ctx := t.Context()

	var last int64

	for i := range 30 {
		res, err := p.db.ExecContext(ctx, `INSERT INTO area_run (area, kind, started, ended, result) VALUES ('keeper', 'message', ?, ?, 'answer')`,
			1000+10*i, 1005+10*i)
		if err != nil {
			t.Fatal(err)
		}

		last, _ = res.LastInsertId()
	}

	for i := range 3 {
		if _, err := p.areaRuns().Say(ctx, "keeper", "user", fmt.Sprintf("q%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	for _, about := range []int64{last, last - 20} {
		if _, err := bus.Insert(ctx, p.db, &bus.Row{At: 1500, Channel: bus.ChannelNote, Recipient: bus.SubscriberUser, Sender: "keeper",
			Blocks: bus.TextBlocks("b"), Expects: bus.ExpectsAnswer, Kind: bus.KindMessage, Transport: bus.TransportDelivered, AboutRun: about}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAreaBanterPages(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	longBanter(t, p)

	first, err := p.areaBoard().Banter(ctx, "keeper", "")
	if err != nil {
		t.Fatal(err)
	}

	if got, want := [3]any{first.Total, len(first.Entries), first.Before != ""}, [3]any{35, web.DefaultLimits().Window, true}; got != want {
		t.Fatalf("first page total, entries, cursor %v, want %v", got, want)
	}

	entries := first.Entries

	for before, pages := first.Before, 1; before != "" && pages < 5; pages++ {
		page, err := p.areaBoard().Banter(ctx, "keeper", before)
		if err != nil {
			t.Fatal(err)
		}

		entries, before = slices.Concat(entries, page.Entries), page.Before
	}

	seen := map[string]bool{}

	for _, e := range entries {
		if seen[e.Key] {
			t.Errorf("%s is on two pages", e.Key)
		}

		seen[e.Key] = true
	}

	if len(seen) != 35 || first.Entries[0].Kind != web.BanterMessage {
		t.Errorf("%d distinct entries, newest %q; want 35, a message", len(seen), first.Entries[0].Kind)
	}
}

func TestAreaBanterAfterResetAndUnknown(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	longBanter(t, p)

	if err := p.areaRuns().Clear(ctx, "keeper", "user"); err != nil {
		t.Fatal(err)
	}

	after, err := p.areaBoard().Banter(ctx, "keeper", "")
	if err != nil || after.Total != 35 || len(after.Entries) != web.DefaultLimits().Window {
		t.Fatalf("after the reset %+v, %v; want the whole banter still", after, err)
	}

	if _, err = p.areaBoard().Banter(ctx, "nobody", ""); err == nil {
		t.Error("an unknown agent has a banter")
	}
}

func TestStepAskOffWiring(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()
	inPart := addFlagged(t, p, "flag it in a part", targetPartReview, "a")
	inIssue := addFlagged(t, p, "flag it in an issue", targetIssueReview)

	part, issue := &tracker.Item{Kind: tracker.KindPart, Repo: "a"}, &tracker.Item{Kind: tracker.KindIssue}

	for _, c := range []struct {
		what, agent, step string
		item              *tracker.Item
		id                int64
		refusal           error
	}{
		{"another agent", tracker.RoleCoder, tracker.StepCode, part, inPart, instruction.ErrNotReader},
		{"another item", tracker.RoleReviewer, tracker.StepReview, issue, inPart, instruction.ErrNotReader},
		{"another repo", tracker.RoleReviewer, tracker.StepReview, &tracker.Item{Kind: tracker.KindPart, Repo: "b"}, inPart, instruction.ErrNotReader},
		{"an unknown instruction", tracker.RoleReviewer, tracker.StepReview, part, 99999, instruction.ErrNoInstruction},
		{"the part's reviewer", tracker.RoleReviewer, tracker.StepReview, part, inPart, nil},
		{"the issue's reviewer", tracker.RoleReviewer, tracker.StepReview, issue, inIssue, nil},
	} {
		err := p.stepAskOff(ctx, c.agent, c.step, c.item, &tracker.AskOff{Instruction: c.id, Reason: "done"})
		if !errors.Is(err, c.refusal) || errors.Is(err, issueflow.ErrAskOffRefused) != (c.refusal != nil) {
			t.Errorf("%s: %v, want %v", c.what, err, c.refusal)
		}
	}

	if x := wantState(t, p, inPart, instruction.StateOffAsked); x.Reason != "done" || x.Asker != tracker.RoleReviewer {
		t.Errorf("the part's instruction %+v", x)
	}
}

func instructedPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := instruct(t, areaPatrol(t))
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: "scribe", Title: "Docs", Scope: area.ScopeRepos, Deep: time.Hour})

	return p
}

func TestAreaPromptHasItsInstructions(t *testing.T) {
	t.Parallel()

	p, ctx := instructedPatrol(t), t.Context()
	mechanic := area.Area{Agent: "mechanic", Title: "Failures", Scope: area.ScopePatrol, Deep: time.Hour}
	p.cfg.Areas = append(p.cfg.Areas, mechanic)

	addFlagged(t, p, "Mechanic only.", targetErrors)
	addFlagged(t, p, "The steward only.", targetIssueTriage)

	prompt := func(a *area.Area, kind string) string {
		t.Helper()

		out, err := p.areaBrief().Prompt(ctx, a, &area.Run{ID: 1, Area: a.Agent, Kind: kind}, []area.Message{{ID: 1, Author: "user", Body: "hi"}})
		noErr(t, err)

		return out
	}

	for _, kind := range []string{area.KindDeep, area.KindMessage} {
		got := prompt(&mechanic, kind)

		for _, want := range []string{"- #1 [on] Mechanic only. (to errors.triage, by user) [may ask off]", "`ask_off`"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s run lacks %q:\n%s", kind, want, got)
			}
		}

		if strings.Contains(got, "The steward only.") {
			t.Errorf("%s run reads the steward's instruction:\n%s", kind, got)
		}
	}

	if got := prompt(&p.cfg.Areas[0], area.KindDeep); strings.Contains(got, "[may ask off]") {
		t.Errorf("an agent no target names reads an instruction:\n%s", got)
	}
}

func TestInstructionsRuleFollowsProposers(t *testing.T) {
	t.Parallel()

	p := instructedPatrol(t)

	for i := range p.cfg.Areas {
		for _, kind := range []string{area.KindCall, area.KindDeep} {
			checkInstructionsRule(t, p, &p.cfg.Areas[i], kind)
		}
	}

	targets := p.areaBrief().Targets(tracker.RoleForeman)
	if len(targets) == 0 {
		t.Fatal("the foreman has no target")
	}

	for _, head := range []string{areabrief.FindingHead + areabrief.FindingFind, areabrief.FindingHead} {
		got := areabrief.Findings(p.manifest, head, &area.Area{}, targets)

		if strings.Contains(areabrief.Findings(p.manifest, head, &area.Area{}, nil), "`instructions`") || !strings.Contains(got, "`instructions`") {
			t.Errorf("rules after %q", head)
		}

		for i := range targets {
			if !strings.Contains(got, "`"+targets[i].ID+"` (repos "+string(targets[i].Repos)+"): "+targets[i].Does) {
				t.Errorf("rules after %q lack the line of %s", head, targets[i].ID)
			}
		}
	}
}

var retiredPromptWords = regexp.MustCompile(`\bHQ\b|[Rr]obot|\b[Ww]ake|patrol page|dev env|Area run|your area|an area\b`)

// checkInstructionsRule: a run of a on kind reads the instructions rule, with its approval, and a schema field only if a
// proposes into some target.
func checkInstructionsRule(t *testing.T, p *Patrol, a *area.Area, kind string) {
	t.Helper()

	may := len(p.proposableIDs(a.Agent)) > 0

	prompt, err := p.areaBrief().Prompt(t.Context(), a, &area.Run{ID: 1, Area: a.Agent, Kind: kind}, nil)
	noErr(t, err)

	if got := strings.Contains(prompt, "- `instructions`:"); got != may {
		t.Errorf("%s %s: rule in the prompt %t", a.Agent, kind, got)
	}

	if may && !strings.Contains(prompt, "waits for the user's approval") {
		t.Errorf("%s %s: the rule does not say the instruction waits for approval", a.Agent, kind)
	}

	if w := retiredPromptWords.FindString(prompt); w != "" {
		t.Errorf("%s %s: the prompt holds the retired %q", a.Agent, kind, w)
	}

	var schema struct {
		Properties map[string]any `json:"properties"`
	}

	noErr(t, json.Unmarshal([]byte(areaSchema(rolestest.Must(), a.Agent, a, nil, p.proposableIDs(a.Agent))), &schema))

	if _, has := schema.Properties["instructions"]; has != may {
		t.Errorf("%s: instructions in the schema %t", a.Agent, has)
	}
}

func TestRunSchemaSameForDifferentMessages(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	said, err := p.areaRuns().Say(ctx, "keeper", "steward", "is the gate fine?")
	noErr(t, err)

	message, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", []int64{said})
	noErr(t, err)

	first := p.answerSchema(message.Area)

	message.Result = area.ResAnswer
	noErr(t, p.areaRuns().End(ctx, &message))
	failJob(t, p, "check-app", "FAIL x")

	kind, msgs, err := p.areaRunner().NextRun(ctx, &p.cfg.Areas[0])
	if err != nil || kind != area.KindCall || len(msgs) != 1 || msgs[0].ID == said {
		t.Fatalf("next %q %+v %v", kind, msgs, err)
	}

	call, err := p.areaRuns().Start(ctx, "keeper", kind, "h", []int64{msgs[0].ID})
	noErr(t, err)

	second := p.answerSchema(call.Area)
	if first != second {
		t.Errorf("schemas differ:\n%s\n%s", first, second)
	}

	var got struct {
		Required   []string       `json:"required"`
		Properties map[string]any `json:"properties"`
	}

	noErr(t, json.Unmarshal([]byte(second), &got))

	if _, has := got.Properties["replies"]; !has || slices.Contains(got.Required, "replies") {
		t.Errorf("replies in the schema %t, root requires %v; want an optional one", has, got.Required)
	}
}

func TestMessageLineExpects(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	q := &bus.QuestionBlock{Text: "which?", Options: []bus.Option{{Key: "a", Label: "Alpha"}, {Key: "b", Label: "Beta"}}, Free: true}

	got := p.areaBrief().MessageLine(&area.Message{ID: 8291, Author: "user", Body: "which?", Expects: bus.ExpectsAnswer, Question: q})
	if want := "Q8291 user, expects answer: which?\noptions: a Alpha, b Beta; free text allowed"; got != want {
		t.Errorf("question line %q; want %q", got, want)
	}

	if got = p.areaBrief().MessageLine(&area.Message{ID: 4, Author: "patrol", Body: "fyi", Expects: bus.ExpectsAck}); got != "Q4 patrol, expects ack: fyi" {
		t.Errorf("ack line %q", got)
	}
}

func TestAreaProposesOnlyIntoItsTargets(t *testing.T) {
	t.Parallel()

	p, ctx := instructedPatrol(t), t.Context()

	propose := func(agent string, in ...area.Instruction) area.Outcome {
		run := area.Run{Area: agent, Kind: area.KindDeep, Output: area.Output{Instructions: in}}

		return p.carryOut(ctx, &run)
	}

	o := propose("keeper", area.Instruction{Target: tasksfeature.TargetRequest, Repos: []string{"a"}, Text: "x"})
	if len(o.Instructions) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], tasksfeature.TargetRequest) {
		t.Fatalf("an agent outside the proposers proposed: %+v", o)
	}

	o = propose(tracker.RoleForeman, area.Instruction{Target: tasksfeature.TargetRequest, Repos: []string{"a"}, Text: "x", Detail: "y.go:1"},
		area.Instruction{Target: tasksfeature.TargetTexts, Text: "y"}, area.Instruction{Target: tasksfeature.TargetTexts, Repos: []string{"a"}, Text: "z"},
		area.Instruction{Target: tasksfeature.TargetRequest, Text: "no repo"}, area.Instruction{Target: reviewsfeature.TargetReview, Repos: []string{"a"}, Text: "w"})

	if len(o.Instructions) != 3 || len(o.Errors) != 2 {
		t.Fatalf("the foreman's proposals: %+v", o)
	}

	for k, want := range []struct {
		target string
		repos  int
	}{{tasksfeature.TargetRequest, 1}, {tasksfeature.TargetTexts, 0}, {tasksfeature.TargetTexts, 1}} {
		x, _ := p.instructions.Get(ctx, o.Instructions[k])
		if x.State != instruction.StateProposed || x.Asker != tracker.RoleForeman || x.Target != want.target || len(x.Marks) != want.repos {
			t.Errorf("the proposal %+v, want %s with %d repos", x, want.target, want.repos)
		}
	}

	if !strings.Contains(o.Errors[0], "field repos") || !strings.Contains(o.Errors[1], reviewsfeature.TargetReview) {
		t.Errorf("refusals %q, want the field and the target named", o.Errors)
	}

	o = propose(tracker.RoleInspector, area.Instruction{Target: reviewsfeature.TargetReview, Repos: []string{"a"}, Text: "x"})
	if len(o.Instructions) != 1 {
		t.Fatalf("the inspector's: %+v", o)
	}
}

func TestExpertReadsItsInstructions(t *testing.T) {
	t.Parallel()

	p, ctx := instructedPatrol(t), t.Context()
	addFlagged(t, p, "Mechanic only.", targetErrors)
	addFlagged(t, p, "Reviews in repo a.", targetReview, "a")
	addFlagged(t, p, "Deputy only.", targetDeputy)

	for _, tc := range []struct {
		agent, repo string
		want, lack  []string
	}{
		{"steward", "", nil, []string{"Deputy only."}},
		{"guard", "", nil, []string{"Deputy only."}},
		{"mechanic", "", []string{"Mechanic only."}, []string{"Reviews in repo a."}},
		{"inspector", "a", []string{"Reviews in repo a."}, []string{"Mechanic only."}},
		{"inspector", "", nil, []string{"Reviews in repo a.", "Mechanic only."}},
		{"sage", "a", nil, []string{"Reviews in repo a.", "Mechanic only.", "Deputy only."}},
	} {
		got, err := p.expertInstructions(ctx, tc.agent, tc.repo)
		noErr(t, err)

		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s %q lacks %q:\n%s", tc.agent, tc.repo, want, got)
			}
		}

		for _, lack := range tc.lack {
			if strings.Contains(got, lack) {
				t.Errorf("%s %q reads %q:\n%s", tc.agent, tc.repo, lack, got)
			}
		}

		if strings.Contains(got, "may ask off") || strings.Contains(got, "ask_off") {
			t.Errorf("%s: an expert is offered an ask-off:\n%s", tc.agent, got)
		}
	}
}

func TestAreaRunAsksOff(t *testing.T) {
	t.Parallel()

	p, ctx := instructedPatrol(t), t.Context()
	mine := addFlagged(t, p, "Mechanic does it.", targetErrors)
	plain, err := p.instructions.Add(ctx, "Mechanic always.", "", targetErrors, nil, "user", false)
	noErr(t, err)

	other := addFlagged(t, p, "Not the mechanic's.", targetIssueTriage)

	run := area.Run{Area: "mechanic", Kind: area.KindDeep, Output: area.Output{AskOff: []tracker.AskOff{
		{Instruction: mine, Reason: "done"}, {Instruction: plain, Reason: "no flag"}, {Instruction: other, Reason: "not mine"}}}}

	o := p.carryOut(ctx, &run)
	if len(o.Actions) != 1 || len(o.Errors) != 2 || !strings.Contains(o.Errors[0], "does not allow asking") ||
		!strings.Contains(o.Errors[1], "not for this reader") {
		t.Fatalf("outcome %+v", o)
	}

	if x, _ := p.instructions.Get(ctx, mine); x.State != instruction.StateOffAsked || x.Asker != "mechanic" || x.Reason != "done" {
		t.Errorf("instruction %+v", x)
	}
}

// failJob has the keeper's job run a script that prints out and exits 1 on a frozen clock, then delivers the failure it journals.
func failJob(t *testing.T, p *Patrol, job, out string) {
	t.Helper()

	ctx := t.Context()
	at := time.Now()
	p.scriptNow = func() time.Time { return at }
	dir := filepath.Join(p.paths.Root, area.Dir("store"))

	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, job), []byte("#!/bin/sh\necho '"+out+"'\nexit 1\n"), 0o755))
	noErr(t, p.seedJobSubscriptions(ctx))

	i := slices.IndexFunc(p.cfg.Areas[0].Jobs, func(j area.AgentJob) bool { return j.Name == job })
	noErr(t, p.runAgentJob(ctx, "keeper", &p.cfg.Areas[0].Jobs[i]))
	noErr(t, p.areaRuns().Bus().Deliver(ctx))
}

// startRun starts a run of kind on msgs and ends it clean.
func startRun(t *testing.T, p *Patrol, kind string, msgs []area.Message) {
	t.Helper()

	ids := make([]int64, len(msgs))
	for i := range msgs {
		ids[i] = msgs[i].ID
	}

	run, err := p.areaRuns().Start(t.Context(), "keeper", kind, "h", ids)
	noErr(t, err)

	run.Result = area.ResClean
	noErr(t, p.areaRuns().End(t.Context(), &run))
}

// unblockPatrol is a steward patrol over a git repo, using the issues module whose subscription seeds.
func unblockPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := stewardPatrol(t)
	p.Use(issuesfeature.New(p, issuesfeature.Config{Work: p.paths.Work, IssueKeep: time.Hour}).Module())
	noErr(t, p.seedModuleSubscriptions(t.Context()))

	return p
}

// commitFile commits a Go test file named name that holds a test of the same name, and returns the commit.
func commitFile(t *testing.T, p *Patrol, name string) string {
	t.Helper()

	ctx, dir := t.Context(), p.paths.Root
	noErr(t, os.WriteFile(filepath.Join(dir, name+"_test.go"), []byte("package x\n\nfunc Test"+name+"(t *testing.T) {}\n"), 0o600))

	_, err := proc.Git(ctx, dir, "add", name+"_test.go")
	noErr(t, err)

	_, err = proc.Git(ctx, dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "-m", name)
	noErr(t, err)

	sha, err := proc.Git(ctx, dir, "rev-parse", "HEAD")
	noErr(t, err)

	return strings.TrimSpace(sha)
}

// workingIssue files an issue and sets it working.
func workingIssue(t *testing.T, p *Patrol) int64 {
	t.Helper()

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: "bug", Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)

	_, err = p.db.ExecContext(t.Context(), `UPDATE item SET state = ? WHERE id = ?`, tracker.StateWorking, id)
	noErr(t, err)

	return id
}

func stewardMessages(t *testing.T, p *Patrol) []area.Message {
	t.Helper()

	msgs, err := p.areaRuns().Messages(t.Context(), area.Steward, 10, false)
	noErr(t, err)

	return msgs
}

func TestLandUnblocksThroughSubscription(t *testing.T) {
	t.Parallel()

	p, ctx := unblockPatrol(t), t.Context()
	landed, stuck := workingIssue(t, p), workingIssue(t, p)
	noErr(t, p.tracker.Problem(ctx, stuck, tracker.RolePatrol, "needs you: TestOne fails"))

	sha := commitFile(t, p, "One")
	noErr(t, p.tracker.SetLanded(ctx, landed, sha))
	noErr(t, p.areaRuns().Bus().Deliver(ctx))

	msgs := stewardMessages(t, p)
	if want := fmt.Sprintf("#%d landed %s may unblock #%d", landed, sha, stuck); len(msgs) != 1 || msgs[0].Body != want ||
		msgs[0].Author != patrolName {
		t.Fatalf("messages %+v, want one from patrol: %s", msgs, want)
	}

	ids := []int64{msgs[0].ID}
	run, err := p.areaRuns().Start(ctx, area.Steward, area.KindMessage, "h", ids)
	noErr(t, err)

	run.Result = area.ResClean
	noErr(t, p.areaRuns().End(ctx, &run))
	noErr(t, p.areaRunner().Tick(ctx, false))
	noErr(t, p.areaRunner().Tick(ctx, false))

	if got := stewardMessages(t, p); len(got) != 1 {
		t.Errorf("ticks with no new event left %d messages, want the one", len(got))
	}

	other := workingIssue(t, p)
	sha = commitFile(t, p, "Two")
	noErr(t, p.tracker.Problem(ctx, stuck, tracker.RolePatrol, "needs you: TestTwo fails"))
	noErr(t, p.tracker.SetLanded(ctx, other, sha))
	noErr(t, p.seedModuleSubscriptions(ctx))
	noErr(t, p.areaRuns().Bus().Deliver(ctx))

	if got := stewardMessages(t, p); len(got) != 2 || got[1].Body != fmt.Sprintf("#%d landed %s may unblock #%d", other, sha, stuck) {
		t.Errorf("messages %+v, want the land made before the restart to arrive", got)
	}
}

var errUnblocks = errors.New("unblocks broke")

func TestUnblocksHandlerFailsBounded(t *testing.T) {
	t.Parallel()

	p, ctx := unblockPatrol(t), t.Context()
	runs := p.areaRuns()
	runs.FailLimit = 2

	calls, failed := 0, 0
	runs.Handlers["unblocks"] = func(context.Context, store.Querier, *journal.Event) error {
		calls++

		return errUnblocks
	}
	runs.OnFailed = func(context.Context, *bus.Subscription) { failed++ }

	landed := workingIssue(t, p)
	noErr(t, p.tracker.SetLanded(ctx, landed, "abc"))

	for range 4 {
		_ = runs.Bus().Deliver(ctx)
	}

	if calls != 2 || failed != 1 {
		t.Errorf("handler ran %d times and failed %d times, want 2 and 1", calls, failed)
	}

	subs, err := runs.Bus().SubscriptionsOf(ctx, bus.SubscriberPatrol)
	if err != nil || slices.ContainsFunc(subs, func(s bus.Subscription) bool { return s.Text == "unblocks" }) {
		t.Errorf("open patrol subscriptions %+v %v, want the failed one out", subs, err)
	}
}

func TestNextAreaRunTakesMessagesThenFailuresThenDeep(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	a := &p.cfg.Areas[0]
	failJob(t, p, "check-app", "FAIL x")
	failJob(t, p, "disk", "FAIL y")

	if _, err := p.areaRuns().Say(ctx, "keeper", "user", "why?"); err != nil {
		t.Fatal(err)
	}

	_, _, qerr := p.areaRuns().QueueDeep(ctx, "keeper", patrolName, "delta", "", 0, "")
	noErr(t, qerr)

	for _, c := range []struct {
		kind string
		n    int
	}{{area.KindMessage, 1}, {area.KindCall, 2}, {area.KindDeep, 0}, {"", 0}} {
		kind, msgs, err := p.areaRunner().NextRun(ctx, a)
		if err != nil || kind != c.kind || len(msgs) != c.n {
			t.Fatalf("next %q %d messages %v, want %q %d", kind, len(msgs), err, c.kind, c.n)
		}

		if kind == "" {
			break
		}

		startRun(t, p, kind, msgs)
	}

	if last, _ := p.areaRuns().LastStart(ctx, "keeper", area.KindDeep); last == 0 {
		t.Fatal("no deep run started")
	}

	_, qerr = p.db.ExecContext(ctx, `UPDATE area_run SET started = started - 7200`)
	noErr(t, qerr)
	wantNext(t, p, "")
}

// settled ends a call run whose log holds result, as a tick finds it after its session is gone.
func settled(t *testing.T, p *Patrol, result string) area.Run {
	t.Helper()

	return settledRun(t, p, area.KindCall, nil, result)
}

// settledRun is settled for a run of kind that takes the messages msgs.
func settledRun(t *testing.T, p *Patrol, kind string, msgs []int64, result string) area.Run {
	t.Helper()

	ctx := t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", kind, "h", msgs)
	if err == nil {
		err = p.areaRuns().SetSession(ctx, run.ID, arearun.SessionName(&run))
	}

	if err == nil {
		err = os.MkdirAll(filepath.Dir(p.areaLog(&run)), 0o755)
	}

	if err == nil {
		err = os.WriteFile(p.areaLog(&run), []byte(result+"\n"), 0o600)
	}

	if err == nil {
		err = p.areaRunner().Tick(ctx, false)
	}

	if err != nil {
		t.Fatal(err)
	}

	list, err := p.areaRuns().Of(ctx, "keeper", 1)
	if err != nil || len(list) != 1 {
		t.Fatalf("runs %+v %v", list, err)
	}

	return list[0]
}

func TestSettledRunIsCarriedOut(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	got := settled(t, p, `{"type":"result","structured_output":{"result":"findings","report":"check-app fails",`+
		`"issues":[{"kind":"bug","title":"Fix the store test","body":"FAIL x"}],`+
		`"jobs":[{"name":"vacuum","why":"the db grows","script":"exit 0"}],`+
		`"asks":[{"text":"look","command":"make x","dir":"/repo"}]}}`)

	if got.Result != area.ResFindings || len(got.Outcome.Issues) != 2 || len(got.Outcome.Asks) != 1 || len(got.Outcome.Errors) != 0 {
		t.Fatalf("outcome %+v", got)
	}

	refused := settled(t, areaPatrol(t), `{"type":"result","structured_output":{"result":"findings","report":"r",`+
		`"issues":[{"kind":"bug","title":"Fix","body":"b"}],"instructions":[{"repo":"gitlab/a","text":"t"}]}}`)

	if len(refused.Outcome.Issues) != 0 || len(refused.Outcome.Errors) != 1 ||
		!strings.Contains(refused.Outcome.Errors[0], "`instructions`") {
		t.Fatalf("a block outside the outputs: %+v", refused.Outcome)
	}
}

func TestJobOutputFilesAnIssueForReview(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	out := area.Output{Jobs: []area.Job{{Name: "vacuum", Why: "the db grows", Script: "exit 0"}}}

	o := p.carryOut(t.Context(), &area.Run{Area: "keeper", Kind: area.KindDeep, Output: out})
	if len(o.Issues) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	job, err := p.tracker.Get(t.Context(), o.Issues[0])
	if err != nil || job.Origin != "area:keeper" || !strings.Contains(job.Body, "scripts/jobs/store/vacuum") ||
		!strings.Contains(job.Body, "Scripts") || !strings.Contains(job.Title, "vacuum job") {
		t.Fatalf("job issue %+v %v", job, err)
	}
}

func TestCallRunFilesFindings(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	failJob(t, p, "check-app", "FAIL x")

	kind, msgs, err := p.areaRunner().NextRun(ctx, &p.cfg.Areas[0])
	if err != nil || kind != area.KindCall || len(msgs) != 1 {
		t.Fatalf("next %q %+v %v", kind, msgs, err)
	}

	ids := []int64{msgs[0].ID}

	run, err := p.areaRuns().Start(ctx, "keeper", kind, "h", ids)
	noErr(t, err)

	prompt, err := p.areaBrief().Prompt(ctx, &p.cfg.Areas[0], &run, msgs)
	noErr(t, err)

	_, failure, _ := strings.Cut(prompt, fmt.Sprintf("\n## Q%d store/check-app", ids[0]))
	if head, _, _ := strings.Cut(failure, "\n"); !strings.Contains(head, "expects ack") {
		t.Errorf("the failure header %q does not name what it expects:\n%s", head, prompt)
	}

	noErr(t, p.areaRuns().SetSession(ctx, run.ID, arearun.SessionName(&run)))
	noErr(t, os.MkdirAll(filepath.Dir(p.areaLog(&run)), 0o755))
	noErr(t, os.WriteFile(p.areaLog(&run), []byte(fmt.Sprintf(`{"type":"result","structured_output":{"result":"findings","report":"check-app fails",`+
		`"issues":[{"kind":"bug","title":"Fix the store test","body":"FAIL x"}],`+
		`"replies":{"%d":{"verdict":"read","text":""}}}}`, ids[0])+"\n"), 0o600))
	noErr(t, p.areaRunner().Tick(ctx, false))

	got, err := p.areaRuns().Of(ctx, "keeper", 1)
	if err != nil || len(got) != 1 || got[0].Result != area.ResFindings || len(got[0].Outcome.Issues) != 1 {
		t.Fatalf("a call run files nothing: %+v %v", got, err)
	}

	if q := queuedMessages(t, p); len(q) != 0 {
		t.Fatalf("the failure message is still queued: %+v", q)
	}
}

func TestRunWithoutAnAnswerIsLost(t *testing.T) {
	t.Parallel()

	if got := settled(t, areaPatrol(t), `{"type":"system"}`); got.Result != area.EndLost || got.Ended == 0 {
		t.Fatalf("run %+v", got)
	}
}

func queuedMessages(t *testing.T, p *Patrol) []area.Message {
	t.Helper()

	q, err := p.areaRuns().Messages(t.Context(), "keeper", 10, true)
	if err != nil {
		t.Fatal(err)
	}

	return q
}

func TestMessageRunWithoutAnswerQueuesItsMessageAgain(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	id, err := p.areaRuns().Say(ctx, "keeper", "steward", "tell the steward\nabout issue 7")
	if err != nil {
		t.Fatal(err)
	}

	if got := settledRun(t, p, area.KindMessage, []int64{id}, `{"type":"system"}`); got.Result != area.EndLost {
		t.Fatalf("run %+v", got)
	}

	if q := queuedMessages(t, p); len(q) != 1 || q[0].ID != id {
		t.Fatalf("queued %+v", q)
	}

	if asks := openAsks(t, p); len(asks) != 0 || messagesAlert(p) != "" {
		t.Fatalf("asks %+v, alert %q", asks, messagesAlert(p))
	}
}

// openAsks are the open asks of every agent.
func openAsks(t *testing.T, p *Patrol) []area.StoredAsk {
	t.Helper()

	asks, err := p.areaRuns().OpenAsks(t.Context())
	noErr(t, err)

	return asks
}

// messagesAlert is the text of keeper's board alert for a message that failed twice, "" when none stands.
func messagesAlert(p *Patrol) (text string) {
	p.board.View(func(n *dashboard.Board) {
		if pr := n.Problems["area-messages:keeper"]; pr != nil {
			text = pr.Text
		}
	})

	return text
}

func TestSecondMessageRunWithoutAnswerRaisesAnAlert(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	id, err := p.areaRuns().Say(ctx, "keeper", "steward", "tell the steward\nabout issue 7")
	if err != nil {
		t.Fatal(err)
	}

	settledRun(t, p, area.KindMessage, []int64{id}, `{"type":"system"}`)

	got := settledRun(t, p, area.KindMessage, []int64{id}, `{"type":"system"}`)

	if q := queuedMessages(t, p); len(q) != 0 {
		t.Fatalf("queued after the second failure %+v", q)
	}

	if asks := openAsks(t, p); len(asks) != 0 || len(got.Outcome.Asks) != 0 {
		t.Fatalf("asks %+v, outcome %+v: the alert is no ask", asks, got.Outcome)
	}

	alert := messagesAlert(p)
	if !strings.Contains(alert, fmt.Sprintf("run #%d", got.ID)) || !strings.Contains(alert, "tell the steward") ||
		strings.Contains(alert, "about issue 7") {
		t.Fatalf("alert %q", alert)
	}
}

func TestAreaRunStartingIsRunning(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", nil)
	noErr(t, err)
	noErr(t, p.areaRuns().SetSession(ctx, run.ID, arearun.SessionName(&run)))
	noErr(t, p.sessions.Put(ctx, &session.Session{Name: arearun.SessionName(&run), Kind: session.KindStep, State: session.StateRunning,
		Cwd: t.TempDir(), PID: os.Getpid(), StartedAt: time.Now().Unix()}))

	if end, running, err := p.areaRunner().RunEnd(ctx, &run); err != nil || !running || end != "" {
		t.Fatalf("areaRunEnd = %q, %t, %v, want running while the session is starting", end, running, err)
	}
}

// settledDead is settledRun for a message run whose session row is left running with no process.
func settledDead(t *testing.T, p *Patrol, msgs []int64, log string) area.Run {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), "keeper", area.KindMessage, "h", msgs)
	noErr(t, err)
	noErr(t, p.areaRuns().SetSession(t.Context(), run.ID, arearun.SessionName(&run)))
	noErr(t, p.sessions.Put(t.Context(), &session.Session{Name: arearun.SessionName(&run), Kind: session.KindStep,
		State: session.StateRunning, Cwd: t.TempDir(), StartedAt: time.Now().Add(-time.Hour).Unix()}))
	noErr(t, os.MkdirAll(filepath.Dir(p.areaLog(&run)), 0o755))
	noErr(t, os.WriteFile(p.areaLog(&run), []byte(log), 0o600))
	noErr(t, p.areaRunner().Tick(t.Context(), false))

	list, err := p.areaRuns().Of(t.Context(), "keeper", 1)
	if err != nil || len(list) != 1 {
		t.Fatalf("runs %+v %v", list, err)
	}

	return list[0]
}

func notStartedAttempts(t *testing.T, p *Patrol, id int64) (attempts int) {
	t.Helper()

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT attempts FROM delivery WHERE id = ?`, id).Scan(&attempts))

	return attempts
}

func TestNotStartedRunRequeuesMessages(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	id, err := p.areaRuns().Say(t.Context(), "keeper", "user", "why?")
	noErr(t, err)

	got := settledDead(t, p, []int64{id}, "claude: no config\n")
	if got.Result != area.EndNotStarted || !strings.Contains(got.Output.Report, "claude: no config") {
		t.Fatalf("run %+v, want it ended not started with the log tail", got)
	}

	if q := queuedMessages(t, p); len(q) != 1 || q[0].ID != id || notStartedAttempts(t, p, id) != 0 {
		t.Fatalf("queued %+v, attempts %d, want the message queued and none counted", q, notStartedAttempts(t, p, id))
	}

	if messagesAlert(p) != "" {
		t.Fatalf("alert %q after one not-started run", messagesAlert(p))
	}
}

func TestNoAnswerTwiceAlertsWithReason(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	p.board.SetJournal(p.db)

	id, err := p.areaRuns().Say(t.Context(), "keeper", "user", "why?")
	noErr(t, err)

	log := `{"type":"system"}` + "\n"
	settledDead(t, p, []int64{id}, log)
	settledDead(t, p, []int64{id}, log)

	text := messagesAlert(p)
	for _, want := range []string{area.EndNoAnswer, `"type":"system"`, "no structured output", "claude started"} {
		if !strings.Contains(text, want) {
			t.Fatalf("alert %q lacks %q", text, want)
		}
	}

	noMessagesError(t, p)
}

func TestAPIErrorRunDefersRetry(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.board.SetJournal(p.db)
	p.cfg.LimitGrace = time.Hour

	id, err := p.areaRuns().Say(ctx, "keeper", "user", "why?")
	noErr(t, err)

	note, err := p.areaRuns().SayOnce(ctx, "keeper", "patrol", "fyi", bus.Topic{}, bus.ExpectsNone)
	noErr(t, err)

	log := `{"type":"system","subtype":"init"}` + "\n" +
		`{"type":"result","subtype":"success","usage":{"input_tokens":0},"is_error":true,"terminal_reason":"api_error",` +
		`"api_error_status":429,"result":"rate limited"}` + "\n"
	after := time.Now().Add(time.Hour).Unix()

	settledDead(t, p, []int64{id}, log)

	for _, row := range []int64{id, note} {
		var notBefore int64
		noErr(t, p.db.QueryRowContext(ctx, `SELECT not_before FROM delivery WHERE id = ?`, row).Scan(&notBefore))

		if notBefore < after {
			t.Errorf("row %d not_before = %d, want at least %d", row, notBefore, after)
		}
	}

	if n := notStartedAttempts(t, p, id); n != 1 || messagesAlert(p) != "" {
		t.Fatalf("attempts %d, alert %q, want one attempt and no alert", n, messagesAlert(p))
	}

	_, shown, err := p.areaBoard().AgentBoardRuns(ctx, p.areaRuns(), "keeper")
	noErr(t, err)

	if !slices.ContainsFunc(shown, func(m area.Message) bool { return m.ID == id }) {
		t.Errorf("board messages %+v lack the deferred %d", shown, id)
	}

	early, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", []int64{id})
	noErr(t, err)

	if taken, terr := p.areaRuns().Taken(ctx, early.ID); terr != nil || len(taken) != 0 {
		t.Fatalf("taken before the grace %+v, %v", taken, terr)
	}

	early.Result = area.EndLost
	noErr(t, p.areaRuns().End(ctx, &early))

	_, err = p.db.ExecContext(ctx, `UPDATE delivery SET not_before = 0`)
	noErr(t, err)

	settledDead(t, p, []int64{id}, log)

	text := messagesAlert(p)
	for _, want := range []string{"result success", "is_error true", "rate limited"} {
		if !strings.Contains(text, want) {
			t.Fatalf("alert %q lacks %q", text, want)
		}
	}
}

func noMessagesError(t *testing.T, p *Patrol) {
	t.Helper()

	events := refusedErrors(t, p)
	for i := range events {
		if strings.Contains(string(events[i].Payload), "area-messages:keeper") {
			t.Fatalf("journaled error %s, want an alert only", events[i].Payload)
		}
	}
}

func TestNotStartedTwiceReleases(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	p.board.SetJournal(p.db)

	id, err := p.areaRuns().Say(t.Context(), "keeper", "user", "why?")
	noErr(t, err)

	settledDead(t, p, []int64{id}, "")
	got := settledDead(t, p, []int64{id}, "")

	if got.Result != area.EndNotStarted || !strings.Contains(got.Output.Report, "empty log") {
		t.Fatalf("run %+v, want not started with an empty log", got)
	}

	if q := queuedMessages(t, p); len(q) != 1 || notStartedAttempts(t, p, id) != 1 || messagesAlert(p) != "" {
		t.Fatalf("queued %+v, attempts %d, want it released once with an attempt counted", q, notStartedAttempts(t, p, id))
	}

	settledDead(t, p, []int64{id}, "")

	if q := queuedMessages(t, p); len(q) != 0 {
		t.Fatalf("queued %+v after the third run, want none", q)
	}

	if !strings.Contains(messagesAlert(p), "empty log") {
		t.Fatalf("alert %q after two not-started runs, want it with the reason", messagesAlert(p))
	}

	noMessagesError(t, p)

	if again := settledDead(t, p, nil, `{"type":"system"}`+"\n"); again.Result != area.EndNoAnswer {
		t.Errorf("a log with a system line ended %q, want %q", again.Result, area.EndNoAnswer)
	}
}

func TestAreaRunLimitedRequeues(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	reset := time.Now().Add(time.Hour).Unix()

	id, err := p.areaRuns().Say(ctx, "keeper", "user", "why?")
	noErr(t, err)

	log := fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d,"unifiedWindows":`+
		`{"five_hour":{"utilization":1,"resetsAt":%d,"status":"rejected"}}}}`+"\n"+
		`{"type":"result","is_error":true,"api_error":"usage_limit_reached","result":"You've hit your limit","usage":{"input_tokens":0}}`, reset, reset)

	for range 2 {
		got := settledRun(t, p, area.KindMessage, []int64{id}, log)
		if got.Result != area.EndLimited {
			t.Fatalf("run %+v, want it ended limited", got)
		}
	}

	var attempts int
	noErr(t, p.db.QueryRowContext(ctx, `SELECT attempts FROM delivery WHERE id = ?`, id).Scan(&attempts))

	if q := queuedMessages(t, p); len(q) != 1 || q[0].ID != id || attempts != 0 {
		t.Fatalf("queued %+v with %d attempts after two limited runs, want the message queued and none counted", q, attempts)
	}

	if asks := openAsks(t, p); len(asks) != 0 || messagesAlert(p) != "" {
		t.Fatalf("asks %+v, alert %q, want neither for a limit", asks, messagesAlert(p))
	}

	if until, ok := p.limitRejected(ctx, session.RoutePatrol); !ok || until.Unix() != reset {
		t.Errorf("limitRejected = %v, %v, want the run's reset time %d", until, ok, reset)
	}
}

func TestNoAreaRunStartsWhileUsageHeld(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	_, err := p.areaRuns().Say(ctx, "keeper", "user", "why?")
	noErr(t, err)

	useChecks(t, p, "{usage-patrol: {type: usage, profile: patrol, threshold: 90}}")
	p.reg.Feed("usage-patrol", false, "patrol five_hour 95%", time.Now())

	before := areaRunCount(t, p, "keeper")
	noErr(t, p.areaRunner().StartRuns(ctx, map[string]string{}))

	if n := areaRunCount(t, p, "keeper"); n != before {
		t.Errorf("%d runs of keeper, want %d: none starts while its profile's usage is held", n, before)
	}
}

func TestMessageRunWithAnAnswerNamingNoBlockQueuesItsMessages(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	id, err := p.areaRuns().Say(ctx, "keeper", "user", "why?")
	if err != nil {
		t.Fatal(err)
	}

	got := settledRun(t, p, area.KindMessage, []int64{id}, `{"type":"result","structured_output":{"result":"answer","report":"r","answer":"because"}}`)
	if got.Result != area.ResAnswer {
		t.Fatalf("run %+v", got)
	}

	if q := queuedMessages(t, p); len(q) != 1 || q[0].ID != id {
		t.Fatalf("queued %+v; want message %d for the next run", q, id)
	}

	if asks := openAsks(t, p); len(asks) != 0 {
		t.Fatalf("asks %+v", asks)
	}
}

func TestAnswerMarksNamedDeliveries(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	runs := p.areaRuns()

	ids := make([]int64, 3)
	for i := range ids {
		id, err := runs.Say(ctx, "keeper", "user", fmt.Sprintf("question %d", i))
		if err != nil {
			t.Fatal(err)
		}

		ids[i] = id
	}

	answer := fmt.Sprintf(`{"type":"result","structured_output":{"result":"answer","report":"r","replies":`+
		`{"%d":{"verdict":"answered","text":"yes"},"%d":{"verdict":"answered","text":"not this run's"}}}}`, ids[0], ids[2])
	settledRun(t, p, area.KindMessage, ids[:2], answer)

	for i, want := range []string{"read answered", "queued", "queued"} {
		var state string
		if err := p.db.QueryRowContext(ctx, `SELECT transport || CASE WHEN answered_at > 0 THEN ' answered' ELSE '' END
			FROM delivery WHERE id = ?`, ids[i]).Scan(&state); err != nil || state != want {
			t.Errorf("message %d is %q, %v; want %q", ids[i], state, err, want)
		}
	}
}

func TestAnswerMessagesWritesReply(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	runs := p.areaRuns()

	asked, err := runs.Say(ctx, "keeper", "guard", "why?")
	if err != nil {
		t.Fatal(err)
	}

	silent, err := runs.Say(ctx, "keeper", "user", "and?")
	if err != nil {
		t.Fatal(err)
	}

	answer := fmt.Sprintf(`{"type":"result","structured_output":{"result":"answer","report":"r","replies":`+
		`{"%d":{"verdict":"answered","text":"because"}}}}`, asked)
	run := settledRun(t, p, area.KindMessage, []int64{asked, silent}, answer)

	type reply struct {
		sender, recipient, body, transport string
		about                              int64
	}

	var (
		got  []reply
		want = []reply{{"keeper", "guard", "because", "read", run.ID}}
	)

	rows, err := p.db.QueryContext(ctx, `SELECT sender, recipient, body, transport, about_run FROM delivery
		WHERE kind = 'reply' AND reply_to IN (?, ?) ORDER BY id`, asked, silent)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var x reply
		if err = rows.Scan(&x.sender, &x.recipient, &x.body, &x.transport, &x.about); err != nil {
			t.Fatal(err)
		}

		got = append(got, x)
	}

	if err = rows.Err(); err != nil || !slices.Equal(got, want) {
		t.Errorf("replies %+v, %v; want %+v", got, err, want)
	}
}

// writePlan writes the plan slug of agent and returns its file and bytes.
func writePlan(t *testing.T, p *Patrol, agent, slug string) (file string, plan []byte) {
	t.Helper()

	file = filepath.Join(p.paths.Root, sandboxset.PlansDir(agent), slug+".md")
	plan = []byte("# " + slug + "\n\n## 1. one\n\n- State: idea\n")

	noErr(t, os.MkdirAll(filepath.Dir(file), 0o755))
	noErr(t, os.WriteFile(file, plan, 0o600))

	return file, plan
}

func TestMessageRunFilesOnlyItsPlanItems(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	writePlan(t, p, "keeper", "x")
	writePlan(t, p, "guard", "theirs")

	run := area.Run{Area: "keeper", Kind: area.KindMessage, Output: area.Output{Answer: "a", Issues: []area.Issue{
		{Kind: "bug", Title: "loose"},
		{Kind: "bug", Title: "one", Item: "x 1"},
		{Kind: "bug", Title: "no file", Item: "y 1"},
		{Kind: "bug", Title: "outside", Item: "../x 1"},
		{Kind: "bug", Title: "another agent's", Item: "theirs 1"},
		{Kind: "bug", Title: "two", Item: "x 2", After: []string{"x 1"}},
	}}}

	o := p.carryOut(ctx, &run)
	if len(o.Issues) != 2 || len(o.Errors) != 4 {
		t.Fatalf("outcome %+v, want the two plan items filed and four refusals", o)
	}

	wantFiled(t, p, o.Issues[1], "x 2", o.Issues[0])

	for agent, want := range map[string]int{agentRenovator: 0, agentMechanic: 1, area.Steward: 1} {
		loose := area.Run{Area: agent, Kind: area.KindMessage, Output: area.Output{Issues: []area.Issue{{Kind: "bug", Title: agent}}}}
		if o := p.carryOut(ctx, &loose); len(o.Issues) != want || len(o.Errors) != 1-want {
			t.Errorf("%s's loose issue: %+v, want %d filed", agent, o, want)
		}
	}
}

func TestBatching(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_000_000, 0)
	at := func(age time.Duration) int64 { return now.Add(-age).Unix() }
	sub := func(age time.Duration) area.Message { return area.Message{Author: bus.SubAuthor, At: at(age)} }
	note := func(age time.Duration, body string) area.Message {
		return area.Message{Author: patrolName, At: at(age), Body: body}
	}

	for _, tc := range []struct {
		name  string
		agent string
		msgs  []area.Message
		want  bool
	}{
		{"newest 3m59s waits", agentMechanic, []area.Message{sub(3*time.Minute + 59*time.Second)}, true},
		{"newest 4m runs", agentMechanic, []area.Message{sub(4 * time.Minute)}, false},
		{"oldest 30m runs despite fresh newest", agentMechanic, []area.Message{sub(30 * time.Minute), sub(time.Minute)}, false},
		{"oldest 29m59s waits", agentMechanic, []area.Message{sub(29*time.Minute + 59*time.Second), sub(time.Minute)}, true},
		{"non-subscription author runs", agentMechanic, []area.Message{sub(time.Minute), {Author: "user", At: at(time.Minute)}}, false},
		{"another agent runs", "keeper", []area.Message{sub(time.Minute)}, false},
		{"steward patrol note waits", area.Steward, []area.Message{note(time.Minute, "CI failed")}, true},
		{"steward user comment runs", area.Steward, []area.Message{note(time.Second, "#5 needs you: user comment")}, false},
		{"steward failed reload runs", area.Steward,
			[]area.Message{note(time.Second, "#5 needs you: "+flow.ReasonBuildFailed+"x")}, false},
		{"steward non-patrol message runs", area.Steward,
			[]area.Message{note(time.Second, "#5 needs you: x"), {Author: "keeper", At: at(time.Second), Body: "hi"}}, false},
		{"steward needs you 1m59s waits", area.Steward,
			[]area.Message{note(time.Minute+59*time.Second, "#5 needs you: x")}, true},
		{"steward needs you 2m runs", area.Steward, []area.Message{note(2*time.Minute, "#5 needs you: x")}, false},
		{"steward needs you oldest 10m runs", area.Steward,
			[]area.Message{note(10*time.Minute, "#5 needs you: x"), note(time.Minute, "#6 needs you: y")}, false},
		{"steward needs you oldest 9m59s waits", area.Steward,
			[]area.Message{note(9*time.Minute+59*time.Second, "#5 needs you: x"), note(time.Minute, "#6 needs you: y")}, true},
		{"steward note with a needs you waits", area.Steward,
			[]area.Message{note(time.Minute, "CI failed"), note(time.Minute, "#5 needs you: x")}, true},
		{"steward note with a needs you takes the short window", area.Steward,
			[]area.Message{note(11*time.Minute, "CI failed"), note(time.Minute, "#5 needs you: x")}, false},
		{"steward user message runs", area.Steward, []area.Message{{Author: "user", At: at(time.Minute), Body: "hi"}}, false},
		{"steward note 4m runs", area.Steward, []area.Message{note(4*time.Minute, "CI failed")}, false},
		{"steward subscriptions wait as one set", area.Steward, []area.Message{sub(2 * time.Minute), sub(time.Minute)}, true},
		{"steward subscription 4m runs", area.Steward, []area.Message{sub(4 * time.Minute)}, false},
		{"steward subscription with user message runs", area.Steward,
			[]area.Message{sub(time.Minute), {Author: "user", At: at(time.Second), Body: "hi"}}, false},
		{"foreman patrol note and subscription wait", leader.Foreman,
			[]area.Message{note(time.Minute, "CI failed"), sub(time.Minute)}, true},
		{"foreman quiet 4m runs", leader.Foreman, []area.Message{note(4*time.Minute, "CI failed"), sub(5 * time.Minute)}, false},
		{"foreman oldest 30m runs", leader.Foreman, []area.Message{sub(30 * time.Minute), sub(time.Minute)}, false},
		{"foreman needs you 1m59s waits", leader.Foreman,
			[]area.Message{note(time.Minute+59*time.Second, "#5 needs you: x")}, true},
		{"foreman needs you 2m runs", leader.Foreman, []area.Message{note(2*time.Minute, "#5 needs you: x")}, false},
		{"foreman needs you oldest 10m runs", leader.Foreman,
			[]area.Message{sub(10 * time.Minute), note(time.Minute, "#5 needs you: x")}, false},
		{"foreman user comment runs the set", leader.Foreman,
			[]area.Message{sub(time.Minute), note(time.Second, "#5 needs you: user comment")}, false},
		{"foreman threads answer runs the set", leader.Foreman,
			[]area.Message{sub(time.Minute), note(time.Second, "#5: "+flow.ReasonThreadsAnswered+" 1 of x: y")}, false},
		{"foreman reworked thread sort runs the set", leader.Foreman,
			[]area.Message{sub(time.Minute), note(time.Second, "#5 needs you: "+flow.ReasonSortReworked+"y")}, false},
		{"foreman user message runs the set", leader.Foreman,
			[]area.Message{sub(time.Minute), {Author: "user", At: at(time.Second), Body: "hi"}}, false},
		{"foreman another sender runs the set", leader.Foreman,
			[]area.Message{sub(time.Minute), {Author: "keeper", At: at(time.Second), Body: "hi"}}, false},
		{"foreman full set runs", leader.Foreman,
			slices.Repeat([]area.Message{sub(time.Second)}, areabrief.History), false},
	} {
		if got := (&Patrol{cfg: &Config{Tuning: *DefaultTuning()}}).areaRunner().Batching(tc.agent, tc.msgs, now); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAreaIssueGetsRefusedCommands(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	audit := gate.NewAudit(p.db)
	long := "cd /x && grep -rn \"a`b\" . | head;\ngrep -rn y . | head"
	key := "glpat" + "-abcdef"
	bearer := "Bearer " + "abcdefgh12345"
	jwt := "eyJ" + "hbGciOiJIUzI1NiJ9"

	for _, c := range []gate.Call{
		{At: 1, Session: "item:1:lead:1", Command: long, Verdict: gate.Deny, Reason: "no"},
		{At: 2, Session: "s", Command: "echo " + key, Verdict: gate.Deny, Reason: "no"},
		{At: 3, Session: "s", Command: "curl -H " + bearer, Verdict: gate.Deny, Reason: "no"},
		{At: 4, Session: "s", Command: "echo " + jwt, Verdict: gate.Deny, Reason: "no"},
		{At: 5, Session: "s", Command: "scripts/patrol ok"},
	} {
		if err := audit.Record(ctx, c); err != nil {
			t.Fatal(err)
		}
	}

	run := area.Run{Area: "keeper", Kind: area.KindDeep, Output: area.Output{Issues: []area.Issue{
		{Kind: "friction", Title: "x", Body: "refused", Refusals: []int64{1, 1, 2, 3, 4, 5, 99}}}}}

	o := p.carryOut(ctx, &run)
	if len(o.Issues) != 1 || len(o.Errors) != 2 {
		t.Fatalf("outcome %+v", o)
	}

	issue, err := p.tracker.Get(ctx, o.Issues[0])
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(issue.Body, "Refused commands (patrol audit):") || !strings.Contains(issue.Body, "    "+strings.ReplaceAll(long, "\n", "\n    ")) {
		t.Errorf("the long command is not whole in the body:\n%s", issue.Body)
	}

	for _, part := range []string{key, bearer, jwt, "scripts/patrol ok"} {
		if strings.Contains(issue.Body, part) {
			t.Errorf("the body holds %q:\n%s", part, issue.Body)
		}
	}

	if n := strings.Count(issue.Body, "[redacted]"); n != 3 {
		t.Errorf("%d redacted commands:\n%s", n, issue.Body)
	}
}

func TestAreaIssueExpect(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := area.Run{Area: "keeper", Kind: area.KindDeep, Output: area.Output{Issues: []area.Issue{
		{Kind: "friction", Title: "faster", Expect: &tracker.Expect{Figure: "own-time-ui", From: "25.8m", To: "18m", Days: 7}},
		{Kind: "friction", Title: "shorter queue", Expect: &tracker.Expect{Figure: "queue-growth", From: "9", To: "3", Days: 7}},
	}}}

	o := p.carryOut(ctx, &run)
	if len(o.Issues) != 2 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "queue-growth") {
		t.Fatalf("outcome %+v, want both filed and the sum refused", o)
	}

	got, err := p.tracker.ExpectOf(ctx, o.Issues[0])
	if err != nil || got == nil || got.To != "18.0m" || got.Filer != "area:keeper" {
		t.Errorf("stored %+v, %v", got, err)
	}

	if got, err = p.tracker.ExpectOf(ctx, o.Issues[1]); err != nil || got != nil {
		t.Errorf("the refused one is stored: %+v, %v", got, err)
	}
}

func TestMechanicMessageRunFilesIssues(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := area.Run{Area: agentMechanic, Kind: area.KindMessage,
		Output: area.Output{Issues: []area.Issue{{Kind: "bug", Title: "x"}}, Answer: "a"}}

	if o := p.carryOut(ctx, &run); len(o.Issues) != 1 {
		t.Fatalf("the mechanic's issue was not filed: %+v", o)
	}

	run.Area = "keeper"
	if o := p.carryOut(ctx, &run); len(o.Issues) != 0 {
		t.Fatalf("a keeper message run filed %+v", o)
	}

	msgs := []area.Message{{ID: 1, Author: "subscription", Body: "boom"}}

	for agent, want := range map[string]string{agentMechanic: areabrief.MechanicMessage(), "keeper": areabrief.MessageRules()} {
		a, _ := area.Builtin().Get(agent)

		prompt, err := p.areaBrief().Prompt(ctx, &a, &area.Run{ID: 1, Area: agent, Kind: area.KindMessage}, msgs)
		if err != nil || !strings.Contains(prompt, want) {
			t.Errorf("%s message prompt lacks %q:\n%s\n%v", agent, want, prompt, err)
		}
	}
}

func TestAreaPromptHasGrants(t *testing.T) {
	t.Parallel()

	p, ctx := instructedPatrol(t), t.Context()
	st, _ := area.Builtin().Get(leader.Steward)
	quiet := p.cfg.Areas[0]
	quiet.NoSubscriptions = true

	for _, a := range []*area.Area{&p.cfg.Areas[0], &quiet, &st} {
		prompt, err := p.areaBrief().Prompt(ctx, a, &area.Run{ID: 1, Area: a.Agent, Kind: area.KindCall}, nil)
		noErr(t, err)

		may := len(p.proposableIDs(a.Agent)) > 0
		row := rolestest.Must().For(a.Agent, roles.Area)
		row.Outputs = a.BoundOutputs(row.Outputs, may)

		if want := rolestest.Must().Brief(row); !strings.Contains(prompt, want) {
			t.Errorf("%s prompt lacks its grants:\n%s", a.Agent, prompt)
		}

		_, rest, _ := strings.Cut(prompt, "Your run output: ")
		line, _, _ := strings.Cut(rest, "\n")

		for name, want := range map[string]bool{"instructions,": may, "subscribe": !a.NoSubscriptions} {
			if strings.Contains(line, name) != want {
				t.Errorf("%s run output %q: %s %t", a.Agent, line, name, !want)
			}
		}
	}
}

func askOutput() area.Output {
	return area.Output{Issues: []area.Issue{{Kind: "bug", Title: "x"}},
		Asks: []area.Ask{{Text: "run this", Command: "make x", Dir: "/repo"}}}
}

func askRun(t *testing.T, p *Patrol, agent string) area.Run {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), agent, area.KindDeep, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	run.Output = askOutput()

	return run
}

func TestRenovatorFilesAsksAndIssues(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := askRun(t, p, agentRenovator)

	o := p.carryOut(ctx, &run)
	if len(o.Issues) != 1 || len(o.Asks) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	if asks := openAsks(t, p); len(asks) != 1 || asks[0].Agent != agentRenovator {
		t.Fatalf("asks %+v", asks)
	}
}

func TestCarryOutFilesAsks(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := area.Run{Area: "keeper", Kind: area.KindMessage, Output: askOutput()}

	if o := p.carryOut(ctx, &run); len(o.Asks) != 1 || len(o.Issues) != 0 || len(o.Errors) != 1 {
		t.Fatalf("a keeper message run: %+v, want the ask filed and the loose issue refused", o)
	}

	if asks := openAsks(t, p); len(asks) != 1 || asks[0].Command != "make x" || asks[0].Dir != "/repo" || asks[0].Agent != "keeper" {
		t.Fatalf("asks %+v", asks)
	}
}

func TestSecondRunDoesNotRefileAnOpenAsk(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	first := area.Run{Area: "keeper", Kind: area.KindDeep, Output: area.Output{Asks: askOutput().Asks}}
	second := first

	if o := p.carryOut(ctx, &first); len(o.Asks) != 1 || len(o.Errors) != 0 {
		t.Fatalf("first run: %+v", o)
	}

	if o := p.carryOut(ctx, &second); len(o.Asks) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "open") {
		t.Fatalf("the same ask again: %+v", o)
	}

	if asks := openAsks(t, p); len(asks) != 1 {
		t.Fatalf("asks %+v", asks)
	}
}

func TestAskWithoutTheOutputIsRefused(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := area.Run{Area: "coder", Kind: area.KindMessage, Output: area.Output{Asks: askOutput().Asks}}

	if o := p.carryOut(ctx, &run); len(o.Asks) != 0 || len(o.Errors) != 1 {
		t.Fatalf("a run without the asks output: %+v", o)
	}
}

// sendPatrol is areaPatrol with a second area, guard.
func sendPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := areaPatrol(t)
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: "guard", Title: "Gate", Scope: area.ScopePatrol})

	return p
}

// keeperRun is a deep run of keeper that answers with sends.
func keeperRun(t *testing.T, p *Patrol, sends ...area.Send) area.Run {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), "keeper", area.KindDeep, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	run.Output.Messages = sends

	return run
}

func TestSendReachesArea(t *testing.T) {
	t.Parallel()

	p, ctx := sendPatrol(t), t.Context()
	run := keeperRun(t, p, area.Send{To: "guard", Text: "the gate is open"})

	o := p.carryOut(ctx, &run)
	if !slices.Equal(o.Sent, []string{"guard"}) || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	if q := queuedTo(t, p, "guard"); len(q) != 1 || q[0].Author != "keeper" || q[0].Body != "the gate is open" {
		t.Fatalf("queued %+v", q)
	}
}

func TestSendReachesPlanner(t *testing.T) {
	t.Parallel()

	p, ctx := sendPatrol(t), t.Context()
	if err := p.sessions.Put(ctx, &session.Session{Name: "K-1", Kind: session.KindPlanner, Task: "K-1", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	run := keeperRun(t, p, area.Send{To: "K-1", Text: "mind the gate"})

	o := p.carryOut(ctx, &run)
	if !slices.Equal(o.Sent, []string{"K-1"}) || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	pending, err := p.sessions.Pending(ctx, "K-1")
	if err != nil || len(pending) != 1 || pending[0].Sender != "keeper" || pending[0].Text != "mind the gate" {
		t.Fatalf("pending %+v %v", pending, err)
	}

	if s, gerr := p.sessions.Get(ctx, "K-1"); gerr != nil || s.Alive() {
		t.Fatalf("the planner was started: %+v %v", s, gerr)
	}
}

func TestSendCap(t *testing.T) {
	t.Parallel()

	p, ctx := sendPatrol(t), t.Context()

	sends := make([]area.Send, area.MaxSends+2)
	for i := range sends {
		sends[i] = area.Send{To: "guard", Text: fmt.Sprintf("message %d", i+1)}
	}

	run := keeperRun(t, p, sends...)

	o := p.carryOut(ctx, &run)
	if len(o.Sent) != area.MaxSends || len(o.Errors) != 2 {
		t.Fatalf("outcome %+v", o)
	}

	if q := queuedTo(t, p, "guard"); len(q) != area.MaxSends {
		t.Fatalf("queued %d", len(q))
	}
}

func TestSendRefusesSelf(t *testing.T) {
	t.Parallel()

	p, ctx := sendPatrol(t), t.Context()
	run := keeperRun(t, p, area.Send{To: "keeper", Text: "note to self"})

	o := p.carryOut(ctx, &run)
	if len(o.Sent) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], areaout.ErrSelfSend.Error()) {
		t.Fatalf("outcome %+v", o)
	}

	if q := queuedTo(t, p, "keeper"); len(q) != 0 {
		t.Fatalf("queued %+v", q)
	}
}

func TestSendRefusesStepAgent(t *testing.T) {
	t.Parallel()

	p, ctx := sendPatrol(t), t.Context()
	if err := p.sessions.Put(ctx, &session.Session{Name: "item:1:coder:1", Kind: session.KindStep, Task: "K-1", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	run := keeperRun(t, p, area.Send{To: "coder", Text: "hello"}, area.Send{To: "item:1:coder:1", Text: "hello"})

	o := p.carryOut(ctx, &run)
	if len(o.Sent) != 0 || len(o.Errors) != 2 || !strings.Contains(o.Errors[0], areaout.ErrUnknownTarget.Error()) {
		t.Fatalf("outcome %+v", o)
	}

	if pending, err := p.sessions.Pending(ctx, ""); err != nil || len(pending) != 0 {
		t.Fatalf("pending %+v %v", pending, err)
	}
}

// replyRun is guard's message run on a message from author that answers with a message to keeper: its prompt, outcome
// and the messages queued for keeper.
func replyRun(t *testing.T, author string) (prompt string, o area.Outcome, queued []area.Message) {
	t.Helper()

	p, ctx := sendPatrol(t), t.Context()
	guard, _ := p.cfg.Areas.Get("guard")

	id, err := p.areaRuns().Say(ctx, "guard", author, "over to you")
	if err != nil {
		t.Fatal(err)
	}

	run, err := p.areaRuns().Start(ctx, "guard", area.KindMessage, "h", []int64{id})
	if err != nil {
		t.Fatal(err)
	}

	msgs, err := p.areaRuns().Taken(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}

	if prompt, err = p.areaBrief().Prompt(ctx, &guard, &run, msgs); err != nil {
		t.Fatal(err)
	}

	run.Output.Messages = []area.Send{{To: "keeper", Text: "back at you"}}

	return prompt, p.carryOut(ctx, &run), queuedTo(t, p, "keeper")
}

func TestSendStopsChain(t *testing.T) {
	t.Parallel()

	prompt, o, queued := replyRun(t, "keeper")
	if strings.Contains(prompt, "`messages`") || len(o.Sent) != 0 || len(o.Errors) != 1 || len(queued) != 0 {
		t.Fatalf("a run that took an agent's message: prompt\n%s\noutcome %+v, queued %+v", prompt, o, queued)
	}

	prompt, o, queued = replyRun(t, "user")
	if !strings.Contains(prompt, "`messages`") || !slices.Equal(o.Sent, []string{"keeper"}) || len(queued) != 1 {
		t.Fatalf("a run that took the user's message: prompt\n%s\noutcome %+v, queued %+v", prompt, o, queued)
	}
}

func TestOtherAreaAskIsStored(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := askRun(t, p, "keeper")

	o := p.carryOut(ctx, &run)
	if len(o.Asks) != 1 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	if asks := openAsks(t, p); len(asks) != 1 || asks[0].ID != o.Asks[0] || asks[0].Run != 0 && asks[0].Run != run.ID {
		t.Fatalf("asks %+v", asks)
	}
}

func TestPromptsOfferAsks(t *testing.T) {
	t.Parallel()

	man := areaPatrol(t).manifest

	for name, s := range map[string]string{"finding rules": areabrief.Findings(man, areabrief.FindingHead+areabrief.FindingFind, &area.Area{Scope: area.ScopeAny}, nil),
		"message rules": areabrief.MessageRules(), "leader rules": areabrief.LeaderRules,
		"renovator deep": areabrief.RenovatorDeep(man), "renovator message": areabrief.RenovatorMessage()} {
		if !strings.Contains(s, "entry of `asks`") || strings.Contains(s, "`notes`:") {
			t.Errorf("%s: asks rule missing or a notes key left:\n%s", name, s)
		}
	}
}

func TestAreaBriefCheckAccessIssue(t *testing.T) {
	t.Parallel()

	rule := areabrief.CheckRule

	for _, want := range []string{"and answer `later` with an `at`", "`scripts/patrol record`"} {
		if !strings.Contains(rule, want) {
			t.Errorf("check rule lacks %q:\n%s", want, areabrief.CheckRule)
		}
	}
}

func TestBriefListsOpenAsksOfItsAgentOnly(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	runs := p.areaRuns()

	_, err := runs.AddAsk(ctx, "keeper", 0, &area.Ask{Text: "prune the worktrees", Command: "scripts/patrol worktree prune", Dir: "/repo"})
	noErr(t, err)
	_, err = runs.AddAsk(ctx, "guard", 0, &area.Ask{Text: "guard's own ask"})
	noErr(t, err)

	var b strings.Builder

	noErr(t, p.areaBrief().Asks(ctx, &b, "keeper"))

	got := b.String()
	if !strings.Contains(got, "prune the worktrees") || !strings.Contains(got, "`scripts/patrol worktree prune` in /repo") ||
		strings.Contains(got, "guard's own ask") {
		t.Errorf("keeper's asks:\n%s", got)
	}

	b.Reset()
	noErr(t, p.areaBrief().Asks(ctx, &b, "mechanic"))

	if b.Len() != 0 {
		t.Errorf("an agent without asks got %q", b.String())
	}
}

func TestEveryAgentIsToldItsIssueSettled(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := area.Run{Area: "keeper", Kind: area.KindDeep, Output: area.Output{Issues: []area.Issue{{Kind: "friction", Title: "keep"}}}}

	o := p.carryOut(ctx, &run)
	wantIssues(t, &o, 1)

	subs, err := p.areaRuns().Bus().SubscriptionsOf(ctx, "keeper")
	if err != nil || len(subs) != 1 || subs[0].Text != areaout.SettledText(o.Issues[0], "keep") {
		t.Fatalf("subscriptions %+v, %v; want the generic settled text", subs, err)
	}

	noErr(t, p.tracker.SetState(ctx, o.Issues[0], tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}))

	for range 2 {
		noErr(t, p.areaRuns().Bus().Deliver(ctx))
	}

	msgs, err := p.areaRuns().Messages(ctx, "keeper", 50, true)
	if err != nil || len(msgs) != 1 || !strings.Contains(msgs[0].Body, areaout.SettledText(o.Issues[0], "keep")) {
		t.Fatalf("messages %+v, %v; want one with the outcome", msgs, err)
	}
}

func TestSettledNoticeDoesNotStartRun(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := area.Run{Area: "keeper", Kind: area.KindDeep, Output: area.Output{Issues: []area.Issue{{Kind: "friction", Title: "keep"}}}}

	o := p.carryOut(ctx, &run)
	wantIssues(t, &o, 1)

	noErr(t, p.tracker.SetState(ctx, o.Issues[0], tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, p.areaRuns().Bus().Deliver(ctx))

	if q := queuedMessages(t, p); len(q) != 1 {
		t.Fatalf("queued %+v; want the settled message", q)
	}

	noDeep := &area.Area{Agent: "keeper"}

	if kind, msgs, err := p.areaRunner().NextRun(ctx, noDeep); err != nil || kind != "" || len(msgs) != 0 {
		t.Fatalf("a lone settled message starts a %q run on %+v, %v; want none", kind, msgs, err)
	}

	asked, err := p.areaRuns().Say(ctx, "keeper", "user", "why?")
	noErr(t, err)

	kind, msgs, err := p.areaRunner().NextRun(ctx, noDeep)
	if err != nil || kind != area.KindMessage || len(msgs) != 1 || msgs[0].ID != asked {
		t.Fatalf("next %q %+v %v; want a message run on %d", kind, msgs, err, asked)
	}

	started, err := p.areaRuns().Start(ctx, "keeper", kind, "h", []int64{asked})
	noErr(t, err)

	prompt, err := p.areaBrief().Prompt(ctx, &p.cfg.Areas[0], &started, msgs)
	noErr(t, err)

	reads, _, _ := strings.Cut(prompt, "Messages to answer:")
	if !strings.Contains(reads, areaout.SettledText(o.Issues[0], "keep")) {
		t.Errorf("the brief reads lack the settled message:\n%s", prompt)
	}

	if q := queuedMessages(t, p); len(q) != 0 {
		t.Errorf("still queued after the run: %+v", q)
	}
}

func TestRenovatorFilesChain(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	o := renovatorFiles(t, p, area.Issue{Kind: "friction", Title: "one", Item: "x 1"},
		area.Issue{Kind: "friction", Title: "two", Item: "x 2", After: []string{"x 1"}})
	if len(o.Issues) != 2 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	wantFiled(t, p, o.Issues[1], "x 2", o.Issues[0])

	l := renovatorFiles(t, p, area.Issue{Kind: "friction", Title: "three", Item: "x 3", After: []string{"x 2"}})
	if len(l.Issues) != 1 || len(l.Errors) != 0 {
		t.Fatalf("later outcome %+v", l)
	}

	wantFiled(t, p, l.Issues[0], "x 3", o.Issues[1])

	b := renovatorFiles(t, p, area.Issue{Kind: "friction", Title: "four", Item: "x 4"},
		area.Issue{Kind: "friction", Title: "five", Item: "x 5", After: []string{"x 9"}})
	if len(b.Issues) != 0 || len(b.Errors) != 1 || !strings.Contains(b.Errors[0], "x 9") {
		t.Fatalf("bad outcome %+v", b)
	}

	if all, err := p.tracker.List(ctx, tracker.Filter{}); err != nil || len(all) != 3 {
		t.Fatalf("items %d, %v", len(all), err)
	}
}

func TestRenovatorIssueSubscribesToSettleUnlessItHasAPlanItem(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	writePlan(t, p, agentRenovator, "x")
	writePlan(t, p, "keeper", "k")

	o := renovatorFiles(t, p, area.Issue{Kind: "friction", Title: "planned", Item: "x 1"},
		area.Issue{Kind: "friction", Title: "loose"})
	wantIssues(t, &o, 2)

	other := area.Run{Area: "keeper", Kind: area.KindDeep, Output: area.Output{Issues: []area.Issue{
		{Kind: "friction", Title: "other"}, {Kind: "friction", Title: "kept", Item: "k 1"}}}}

	oo := p.carryOut(ctx, &other)
	wantIssues(t, &oo, 2)

	subs, err := p.areaRuns().Bus().SubscriptionsOf(ctx, "keeper")
	if err != nil || len(subs) != 1 || subs[0].Item != oo.Issues[0] {
		t.Fatalf("keeper's subscriptions %+v, %v; want the one of the issue with no plan item", subs, err)
	}

	subs, err = p.areaRuns().Bus().SubscriptionsOf(ctx, agentRenovator)
	if err != nil || len(subs) != 1 || subs[0].Item != o.Issues[1] {
		t.Fatalf("subscriptions %+v, %v; want the one of the issue with no plan item", subs, err)
	}

	loose := o.Issues[1]

	for _, to := range []tracker.State{tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded, tracker.StateDone} {
		noErr(t, p.tracker.SetState(ctx, loose, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	for range 2 {
		noErr(t, p.areaRuns().Bus().Deliver(ctx))
	}

	msgs, err := p.areaRuns().Messages(ctx, agentRenovator, 50, true)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("messages %+v, %v; want one", msgs, err)
	}

	wantSettled(t, msgs, loose, "loose")
}

// filePlanItem files an issue of agent with a plan ref in state, its title the ref.
func filePlanItem(t *testing.T, p *Patrol, agent, ref string, state tracker.State) int64 {
	t.Helper()

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginArea + agent,
		Title: agent + " " + ref, PlanRef: ref})
	noErr(t, err)

	_, err = p.db.ExecContext(t.Context(), `UPDATE item SET state = ? WHERE id = ?`, state, id)
	noErr(t, err)

	return id
}

func TestSettledPlanItemStartsItsOwnersRun(t *testing.T) {
	t.Parallel()

	p, ctx := unblockPatrol(t), t.Context()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: agentRenovator, Title: "Plans", Scope: area.ScopePatrol},
		area.Area{Agent: agentMechanic, Title: "Errors", Scope: area.ScopePatrol})
	file, plan := writePlan(t, p, agentRenovator, "x")
	writePlan(t, p, "keeper", "k")

	landed := filePlanItem(t, p, "keeper", "k 1", tracker.StateWorking)
	dropped := filePlanItem(t, p, "keeper", "k 2", tracker.StateNew)
	merged := filePlanItem(t, p, agentRenovator, "x 1", tracker.StateNew)
	into := filePlanItem(t, p, "keeper", "", tracker.StateNew)

	noErr(t, p.tracker.SetLanded(ctx, landed, "abc"))
	noErr(t, p.tracker.SetState(ctx, landed, tracker.RolePatrol, tracker.StateDone, tracker.Waiting{}))
	noErr(t, p.tracker.SetState(ctx, dropped, tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, p.tracker.Merge(ctx, merged, into, tracker.RoleSteward))

	for _, quiet := range []int64{filePlanItem(t, p, agentMechanic, areaboard.RefRepeat+"k", tracker.StateNew),
		filePlanItem(t, p, "keeper", "nofile 1", tracker.StateNew), into} {
		noErr(t, p.tracker.SetState(ctx, quiet, tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}))
	}

	for range 2 {
		noErr(t, p.areaRuns().Bus().Deliver(ctx))
	}

	for agent, want := range map[string][]string{
		"keeper":       {fmt.Sprintf("#%d keeper k 1: landed", landed), fmt.Sprintf("#%d keeper k 2: dropped", dropped)},
		agentRenovator: {fmt.Sprintf("#%d renovator x 1: merged into #%d", merged, into)},
		agentMechanic:  nil,
	} {
		kind, msgs, err := p.areaRunner().NextRun(ctx, &area.Area{Agent: agent})
		if err != nil || len(msgs) != len(want) || (kind == area.KindMessage) != (len(want) > 0) {
			t.Fatalf("%s: next run %q on %+v, %v; want a message run on %q", agent, kind, msgs, err, want)
		}

		for i := range want {
			if !strings.Contains(msgs[i].Body, want[i]) {
				t.Errorf("%s: message %q lacks %q", agent, msgs[i].Body, want[i])
			}
		}
	}

	if raw, _ := os.ReadFile(file); !bytes.Equal(raw, plan) {
		t.Errorf("the plan file changed:\n%s", raw)
	}
}

func TestFailedCheckOfAPlanItemStartsItsOwnersRun(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	writePlan(t, p, "keeper", "k")

	planned := filePlanItem(t, p, "keeper", "k 1", tracker.StateLanded)
	loose := filePlanItem(t, p, "keeper", "", tracker.StateLanded)

	check := func(item int64, result string) area.Outcome {
		id, err := p.areaRuns().AddItemCheck(ctx, item, 0, area.Steward, &tracker.StepAsk{Text: "read the log " + result, Bind: tracker.BindAfterLand})
		noErr(t, err)

		return p.carryOut(ctx, &area.Run{Area: area.Steward, Kind: area.KindMessage, Output: area.Output{Checks: []area.CheckResult{
			{ID: id, Result: result, Text: "seen", Title: "Fix " + strconv.FormatInt(item, 10), Body: "it leaks"}}}})
	}

	for _, o := range []area.Outcome{check(planned, area.CheckPassed), check(loose, area.CheckFailed)} {
		if len(o.Errors) != 0 {
			t.Fatalf("outcome %+v", o)
		}
	}

	if q := queuedTo(t, p, "keeper"); len(q) != 0 {
		t.Fatalf("a passed check and one outside a plan queued %+v", q)
	}

	o := check(planned, area.CheckFailed)
	wantIssues(t, &o, 1)

	kind, msgs, err := p.areaRunner().NextRun(ctx, &area.Area{Agent: "keeper"})
	if err != nil || kind != area.KindMessage || len(msgs) != 1 ||
		!strings.Contains(msgs[0].Body, fmt.Sprintf("#%d", planned)) || !strings.Contains(msgs[0].Body, fmt.Sprintf("#%d", o.Issues[0])) {
		t.Fatalf("next run %q on %+v, %v; want one message naming #%d and #%d", kind, msgs, err, planned, o.Issues[0])
	}
}

func TestBriefListsPlanItems(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: "guard", Title: "Gate", Scope: area.ScopePatrol})

	user := area.Message{ID: 1, Author: "user", Body: "hi"}

	for _, agent := range []string{"keeper", area.Steward} {
		writePlan(t, p, agent, agent+"-a")
		writePlan(t, p, agent, agent+"-b")
	}

	writePlan(t, p, "guard", "g")

	theirs := filePlanItem(t, p, "guard", "g 1", tracker.StateGroomed)
	settled := filePlanItem(t, p, "guard", "g 2", tracker.StateDone)

	for _, agent := range []string{"keeper", area.Steward} {
		a, _ := p.cfg.Areas.Get(agent)
		open := filePlanItem(t, p, agent, agent+"-a 1", tracker.StateWorking)
		done := filePlanItem(t, p, agent, agent+"-a 2", tracker.StateDone)
		other := filePlanItem(t, p, agent, agent+"-b 1", tracker.StateNew)
		noFile := filePlanItem(t, p, agent, "gone 1", tracker.StateNew)

		it, _, err := p.tracker.PlanItemOf(ctx, p.db, done)
		noErr(t, err)

		event := area.Message{ID: 2, Author: patrolName, Body: areaplan.Settled(&it, tracker.StateDone, 0)}

		for _, tc := range []struct {
			name, kind string
			msgs       []area.Message
			own        []int64
		}{
			{"message", area.KindMessage, []area.Message{user}, []int64{open, other}},
			{"call", area.KindCall, nil, []int64{open, other}},
			{"chat", area.KindChat, nil, []int64{open, other}},
			{"deep", area.KindDeep, nil, []int64{open, done, other}},
			{"plan event", area.KindMessage, []area.Message{event}, []int64{open, done}},
			{"plan event and a user message", area.KindMessage, []area.Message{event, user}, []int64{open, other}},
		} {
			var got string

			if tc.kind == area.KindChat {
				got, _, err = p.chatBrief(ctx, agent, 1)
			} else {
				got, err = p.areaBrief().Prompt(ctx, &a, &area.Run{ID: 1, Area: agent, Kind: tc.kind}, tc.msgs)
			}

			noErr(t, err)

			for _, id := range []int64{open, done, other, noFile} {
				item, _, ierr := p.tracker.PlanItemOf(ctx, p.db, id)
				noErr(t, ierr)

				line := fmt.Sprintf("- %s: #%d %s ", item.Ref, id, item.State)
				if want := slices.Contains(tc.own, id); strings.Contains(got, line) != want {
					t.Errorf("%s %s: brief lists %q: %v, want %v", agent, tc.name, line, !want, want)
				}
			}

			if !strings.Contains(got, fmt.Sprintf("- #%d guard, g 1: guard g 1 [groomed]\n", theirs)) ||
				strings.Contains(got, fmt.Sprintf("- #%d guard", settled)) {
				t.Errorf("%s %s: want guard's open item #%d and not its settled #%d:\n%s", agent, tc.name, theirs, settled, got)
			}
		}
	}
}

func wantIssues(t *testing.T, o *area.Outcome, n int) {
	t.Helper()

	if len(o.Issues) != n || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v, want %d issues and no errors", *o, n)
	}
}

// wantSettled checks that exactly one message names issue id and title and carries its event line.
func wantSettled(t *testing.T, msgs []area.Message, id int64, title string) {
	t.Helper()

	var n int

	for i := range msgs {
		m := &msgs[i]
		if !strings.Contains(m.Body, areaout.RenovatorSettledText(id, title)) {
			continue
		}

		n++

		if line := fmt.Sprintf("item.state item %d", id); !strings.Contains(m.Body, line) {
			t.Errorf("message %q lacks %q", m.Body, line)
		}
	}

	if n != 1 {
		t.Errorf("issue #%d got %d messages, want 1: %+v", id, n, msgs)
	}
}

func renovatorFiles(t *testing.T, p *Patrol, issues ...area.Issue) area.Outcome {
	t.Helper()

	run := area.Run{Area: agentRenovator, Kind: area.KindDeep, Output: area.Output{Issues: issues}}

	return p.carryOut(t.Context(), &run)
}

func wantFiled(t *testing.T, p *Patrol, id int64, ref string, dep int64) {
	t.Helper()

	f, err := p.tracker.Filed(t.Context(), id)
	if err != nil || f.Ref != ref || !slices.Equal(f.Deps, []int64{dep}) {
		t.Fatalf("issue #%d filed %+v, %v, want %q after #%d", id, f, err, ref, dep)
	}
}

func TestCallPromptCarriesFailuresAndOpenIssues(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	if _, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: "area:keeper", Title: "Fix the db"}); err != nil {
		t.Fatal(err)
	}

	failJob(t, p, "check-app", "FAIL TestX")

	msgs := queuedMessages(t, p)
	if len(msgs) != 1 {
		t.Fatalf("queued %+v", msgs)
	}

	call, err := p.areaBrief().Prompt(ctx, &p.cfg.Areas[0], &area.Run{ID: 1, Area: "keeper", Kind: area.KindCall}, msgs)
	if err != nil || strings.Contains(call, "`jobs`") {
		t.Fatalf("call prompt:\n%s\n%v", call, err)
	}

	wantAll(t, call, "store/check-app (findings, exit 1,", "FAIL TestX", "Fix the db", "On call",
		fmt.Sprintf("## Q%d ", msgs[0].ID), strings.TrimSpace(msgs[0].Body))
}

func wantAll(t *testing.T, prompt string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
}

func TestCallPromptOfAPrunedRunShowsTheMessage(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	failJob(t, p, "check-app", "FAIL TestX")

	msgs := queuedMessages(t, p)

	_, err := p.db.ExecContext(ctx, `DELETE FROM job_run`)
	noErr(t, err)

	call, err := p.areaBrief().Prompt(ctx, &p.cfg.Areas[0], &area.Run{ID: 1, Area: "keeper", Kind: area.KindCall}, msgs)
	if err != nil || !strings.Contains(call, fmt.Sprintf("## Q%d message", msgs[0].ID)) || !strings.Contains(call, `"job":"store/check-app"`) ||
		strings.Count(call, strings.TrimSpace(msgs[0].Body)) != 1 {
		t.Fatalf("call prompt of a pruned run:\n%s\n%v", call, err)
	}
}

func TestDeepPromptListsJobsAndAsksForTheRegistryRow(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	failJob(t, p, "disk", "FAIL y")

	deep, err := p.areaBrief().Prompt(ctx, &p.cfg.Areas[0], &area.Run{ID: 1, Area: "keeper", Kind: area.KindDeep}, nil)
	if err != nil || !strings.Contains(deep, "`jobs`: a check worth running unattended every 1h0m0s") ||
		!strings.Contains(deep, "scripts/patrol job runs keeper") || strings.Contains(deep, "area runs") {
		t.Fatalf("deep prompt:\n%s\n%v", deep, err)
	}
}

func TestAreaBriefAutomationRule(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	a := &p.cfg.Areas[0]

	for _, head := range []string{areabrief.FindingHead + areabrief.FindingFind, areabrief.FindingHead} {
		if got := strings.Count(areabrief.Findings(p.manifest, head, a, nil), areabrief.AutomationRule); got != 1 {
			t.Fatalf("findings(%q) holds the rule %d times", head, got)
		}
	}

	for _, kind := range []string{area.KindDeep, area.KindCall} {
		prompt, err := p.areaBrief().Prompt(ctx, a, &area.Run{ID: 1, Area: "keeper", Kind: kind}, nil)
		if err != nil || strings.Count(prompt, areabrief.AutomationRule) != 1 {
			t.Fatalf("%s prompt:\n%s\n%v", kind, prompt, err)
		}
	}

	msg, err := p.areaBrief().Prompt(ctx, a, &area.Run{ID: 2, Area: "keeper", Kind: area.KindMessage},
		[]area.Message{{ID: 1, Author: "user", Body: "why?"}})
	if err != nil || strings.Contains(msg, areabrief.AutomationRule) {
		t.Fatalf("message prompt:\n%s\n%v", msg, err)
	}

	if strings.Contains(areabrief.RenovatorDeep(p.manifest), areabrief.AutomationRule) {
		t.Fatal("renovator deep holds the rule")
	}
}

func TestSettingsOwned(t *testing.T) {
	t.Parallel()

	man := areaPatrol(t).manifest
	rules := map[string]string{}

	areas := BuiltinAreas(man)
	for i := range areas {
		rules[areas[i].Agent] = areabrief.SettingsRule(man, areas[i].Agent)
	}

	listed := func(key, doc, owner string) {
		t.Helper()

		if doc == "" || !strings.Contains(rules[owner], "`"+key+"`") || !strings.Contains(rules[owner], doc) {
			t.Errorf("%s is not listed with its doc for %s", key, owner)
		}

		for agent, rule := range rules {
			if agent != owner && strings.Contains(rule, "`"+key+"`") {
				t.Errorf("%s is listed for %s too, its owner is %s", key, agent, owner)
			}
		}
	}

	keys := map[string]bool{}

	for _, k := range man.Settings() {
		keys[k.Key] = true
		listed(k.Key, k.Doc, cmp.Or(man.ExpertOf(k.Feature), "treasurer"))
	}

	owners := map[string]string{"steward-intake": "steward", "foreman-intake": "foreman", "inspector-intake": "inspector",
		"docker-power": "treasurer", "kind-power": "treasurer"}
	for _, s := range man.AdvisedSwitches() {
		listed(s.Key, s.Doc, owners[s.Key])
	}

	// The gate refuses the designer both commands.
	for _, cmd := range []string{"scripts/patrol machine", "scripts/patrol checks wall"} {
		if strings.Contains(rules["designer"], cmd) {
			t.Errorf("the designer's rule names %s", cmd)
		}
	}

	for _, key := range []string{"machine.machine_cpu_stop", "machine.machine_swap_stop", "machine.machine_pressure_stop",
		"machine.machine_temp_stop", "issues.steps.checks.memory", "tasks.steps.test.parallel", "reviews.slots"} {
		if !keys[key] {
			t.Errorf("%s is not allowed", key)
		}
	}

	for key := range keys {
		if strings.HasPrefix(key, "security.") || strings.HasPrefix(key, "remote.") {
			t.Errorf("%s is allowed", key)
		}
	}

	for _, key := range []string{"app.paths.repos", "app.languages.team", "issues.order", "issues.steps.code.slot", "issues.jobs"} {
		if keys[key] {
			t.Errorf("%s is allowed", key)
		}
	}
}

func TestLoadJobs(t *testing.T) {
	t.Parallel()

	man := areaPatrol(t).manifest

	for feature, agent := range map[string]string{"issues": "steward", "tasks": "foreman", "reviews": "inspector"} {
		var every time.Duration

		for _, s := range man.Builtin()[feature].Scripts {
			if s.Name == "load" {
				every = s.Every
			}
		}

		if every != 24*time.Hour {
			t.Errorf("%s load runs every %s", feature, every)
		}

		src, err := os.ReadFile(repotest.Path("scripts", "jobs", feature, "load"))
		noErr(t, err)

		_, list, ok := strings.Cut(string(src), "--start=")
		if !ok {
			t.Fatalf("%s load names no setting", feature)
		}

		rule := areabrief.SettingsRule(man, agent)

		for kv := range strings.SplitSeq(strings.TrimSpace(list), ",") {
			key, _, _ := strings.Cut(kv, "=")
			if !strings.Contains(rule, "`"+key+"`") {
				t.Errorf("%s load names %s, no setting of %s", feature, key, agent)
			}
		}
	}
}

// otherOriginPatrol is an areaPatrol with one open issue the scribe filed.
func otherOriginPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := areaPatrol(t)

	if _, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: "area:scribe", Title: "Fix the db"}); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestDesignerPromptListsEveryOpenIssueAndNoCommand(t *testing.T) {
	t.Parallel()

	p := otherOriginPatrol(t)
	builtin, _ := area.Builtin().Get(agentDesigner)
	designer := &builtin

	call, err := p.areaBrief().Prompt(t.Context(), designer, &area.Run{ID: 1, Area: agentDesigner, Kind: area.KindCall}, nil)
	if err != nil || !strings.Contains(call, "Fix the db") || strings.Contains(call, "issue find") ||
		strings.Contains(call, "scripts/patrol ask") || !strings.Contains(call, "no open issue below covers it") {
		t.Fatalf("designer call prompt:\n%s\n%v", call, err)
	}

	msg, err := p.areaBrief().Prompt(t.Context(), designer, &area.Run{ID: 2, Area: agentDesigner, Kind: area.KindMessage},
		[]area.Message{{ID: 1, Author: "user", Body: "why?"}})
	if err != nil || strings.Contains(msg, "scripts/patrol ask") || strings.Contains(msg, "read-only commands") {
		t.Fatalf("designer message prompt:\n%s\n%v", msg, err)
	}
}

func TestBriefSelectors(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	for agent, want := range map[string]struct {
		rules string
		deep  []string
		docs  []string
	}{
		"designer": {areabrief.DesignerRules, []string{agents.BriefDesign}, []string{agents.DocVocabulary}},
		"renovator": {areabrief.RenovatorRules, []string{agents.BriefLanded},
			[]string{agents.DocArchitecture, agents.DocSessions, agents.DocVocabulary}},
		agentSupervisor: {areabrief.AreaRules, []string{agents.BriefQuality}, []string{agents.DocSessions}},
		"keeper":        {areabrief.AreaRules, nil, []string{agents.DocArchitecture}},
		"scribe":        {areabrief.AreaRules, nil, []string{agents.DocVocabulary, agents.DocArchitecture}},
		"mechanic":      {areabrief.AreaRules, nil, nil},
	} {
		x, ok := area.Builtin().Get(agent)
		if !ok || !slices.Equal(x.BriefDeep, want.deep) {
			t.Errorf("%s: deep brief %v, want %v", agent, x.BriefDeep, want.deep)
		}

		prompt, err := p.areaBrief().Prompt(t.Context(), &x, &area.Run{ID: 1, Area: agent, Kind: area.KindCall}, nil)
		if err != nil || !strings.Contains(prompt, want.rules) {
			t.Errorf("%s: prompt lacks its rules: %v\n%s", agent, err, prompt)
		}

		for _, d := range agents.Docs() {
			if has := strings.Contains(prompt, filepath.Join(p.paths.Root, agents.DocPath(d))); has != slices.Contains(want.docs, d) {
				t.Errorf("%s: prompt names %s: %v, want %v", agent, agents.DocPath(d), has, !has)
			}
		}
	}
}

func TestAreaPromptNamesExpertFeatures(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	x, ok := area.Builtin().Get("keeper")
	if !ok {
		t.Fatal("no keeper area")
	}

	prompt, err := p.areaBrief().Prompt(t.Context(), &x, &area.Run{ID: 1, Area: "keeper", Kind: area.KindCall}, nil)
	first, _, _ := strings.Cut(prompt, "\n")
	want := "Expert of " + strings.Join(testManifest().ExpertFeatures("keeper"), ", ") + "."

	if err != nil || !strings.HasSuffix(first, want) {
		t.Errorf("keeper first line %q, want it to end %q: %v", first, want, err)
	}

	if got := areabrief.ExpertClause(testManifest(), "nobody"); got != "" {
		t.Errorf("expert clause of an agent without features %q, want none", got)
	}
}

func TestLeaderPromptsNameExpertFeatures(t *testing.T) {
	t.Parallel()

	p := foremanPatrol(t)
	p.cfg.Areas = append(p.cfg.Areas,
		area.Area{Agent: area.Steward, Title: "Steward", Scope: area.ScopeAny, Deep: 6 * time.Hour},
		area.Area{Agent: leader.Inspector, Title: "Reviews", Scope: area.ScopeRepos, Deep: 6 * time.Hour})

	for _, x := range []struct{ agent, feature string }{
		{area.Steward, "issues"}, {leader.Foreman, "tasks"}, {leader.Inspector, "reviews"},
	} {
		a := &area.Area{}

		for i := range p.cfg.Areas {
			if p.cfg.Areas[i].Agent == x.agent {
				a = &p.cfg.Areas[i]
			}
		}

		prompt, err := p.areaBrief().Prompt(t.Context(), a, &area.Run{ID: 1, Area: x.agent, Kind: area.KindCall}, nil)
		first, _, _ := strings.Cut(prompt, "\n")

		if err != nil || !strings.HasSuffix(first, "Expert of "+x.feature+".") {
			t.Errorf("%s first line %q, want it to end %q: %v", x.agent, first, "Expert of "+x.feature+".", err)
		}
	}
}

func TestKeeperPromptKeepsItsOwnListAndIssueFind(t *testing.T) {
	t.Parallel()

	p := otherOriginPatrol(t)

	keeper, err := p.areaBrief().Prompt(t.Context(), &p.cfg.Areas[0], &area.Run{ID: 3, Area: "keeper", Kind: area.KindCall}, nil)
	if err != nil || strings.Contains(keeper, "Fix the db") || !strings.Contains(keeper, "issue find") {
		t.Fatalf("keeper call prompt:\n%s\n%v", keeper, err)
	}
}

func TestMessagePromptCarriesTheConversation(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	earlier, err := p.areaRuns().Say(ctx, "keeper", "user", "earlier")
	if err != nil {
		t.Fatal(err)
	}

	msg, err := p.areaBrief().Prompt(ctx, &p.cfg.Areas[0], &area.Run{ID: 2, Area: "keeper", Kind: area.KindMessage}, []area.Message{
		{ID: 99, Author: "K-1", Body: "is the db fine?"}})
	if err != nil || !strings.Contains(msg, fmt.Sprintf("Q%d user: earlier", earlier)) ||
		!strings.Contains(msg, "Q99 K-1: is the db fine?") || !strings.Contains(msg, "`replies` takes one entry per message") || strings.Contains(msg, "reply block") {
		t.Fatalf("message prompt:\n%s\n%v", msg, err)
	}
}

// sayNotes sends the area a message with one document and returns the queued message and the path its file is stored at.
func sayNotes(t *testing.T, p *Patrol, agent string) (queued area.Message, path string) {
	t.Helper()

	notes := []tracker.Blob{{Name: "my notes.md", Data: []byte("# notes")}}
	if err := (desk{p}).SayArea(t.Context(), agent, "look at this", nil, notes); err != nil {
		t.Fatal(err)
	}

	msgs, err := p.areaRuns().Messages(t.Context(), agent, 5, true)
	if err != nil || len(msgs) != 1 || len(msgs[0].Files) != 1 {
		t.Fatalf("%s queued %+v %v", agent, msgs, err)
	}

	return msgs[0], filepath.Join(area.FilesDir(p.paths.Work, agent), msgs[0].Files[0].File)
}

func TestClearedTurnsLeaveTheBrief(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	runs := p.areaRuns()

	first := askAndAnswer(t, runs, "old question", "old answer")

	if err := runs.Clear(ctx, "keeper", userName); err != nil {
		t.Fatal(err)
	}

	fresh := askAndAnswer(t, runs, "fresh question", "fresh answer")

	msg, err := p.areaBrief().Prompt(ctx, &p.cfg.Areas[0], &area.Run{ID: fresh + 1, Area: "keeper", Kind: area.KindMessage},
		[]area.Message{{ID: 99, Area: "keeper", Author: "user", Body: "queued question"}})
	if err != nil {
		t.Fatal(err)
	}

	if first >= fresh {
		t.Fatalf("runs %d and %d out of order", first, fresh)
	}

	for _, gone := range []string{"old question", "old answer"} {
		if strings.Contains(msg, gone) {
			t.Errorf("the brief holds %q after a clear:\n%s", gone, msg)
		}
	}

	for _, kept := range []string{"user: fresh question", "you: fresh answer", "user: queued question"} {
		if !strings.Contains(msg, kept) {
			t.Errorf("the brief lacks %q:\n%s", kept, msg)
		}
	}
}

func TestResetsOnTheCard(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	runs := p.areaRuns()

	askAndAnswer(t, runs, "old question", "old answer")

	before := time.Now().Unix()

	if err := runs.Clear(ctx, "keeper", userName); err != nil {
		t.Fatal(err)
	}

	c := keeperCard(t, p)
	if len(c.Resets) != 1 {
		t.Fatalf("resets %+v, want one", c.Resets)
	}

	if r := c.Resets[0]; r.By != userName || r.At < before {
		t.Errorf("reset %+v, want by %s from %d on", r, userName, before)
	}

	if len(c.Runs) != 1 || len(c.Messages) != 1 {
		t.Errorf("the reset hid turns: runs %d, messages %d", len(c.Runs), len(c.Messages))
	}

	askAndAnswer(t, runs, "fresh question", "fresh answer")

	if err := runs.Clear(ctx, "keeper", userName); err != nil {
		t.Fatal(err)
	}

	if c = keeperCard(t, p); len(c.Resets) != 2 || len(c.Runs) != 2 {
		t.Errorf("after a second clear: resets %+v, runs %d", c.Resets, len(c.Runs))
	}
}

// keeperCard is keeper's runs, messages and resets as the page card holds them.
func keeperCard(t *testing.T, p *Patrol) web.AreaCard {
	t.Helper()

	var (
		c   web.AreaCard
		err error
	)

	if c.Runs, c.Messages, err = p.areaBoard().AgentBoardRuns(t.Context(), p.areaRuns(), "keeper"); err != nil {
		t.Fatal(err)
	}

	if err = areaboard.ResetsSubscriptions(t.Context(), p.db, p.areaRuns(), "keeper", &c); err != nil {
		t.Fatal(err)
	}

	return c
}

// askAndAnswer is a message of the user to keeper and the ended run that answered it; the run's id.
func askAndAnswer(t *testing.T, runs *area.Runs, body, answer string) int64 {
	t.Helper()

	id, err := runs.Say(t.Context(), "keeper", "user", body)
	if err != nil {
		t.Fatal(err)
	}

	run, err := runs.Start(t.Context(), "keeper", area.KindMessage, "", []int64{id})
	if err != nil {
		t.Fatal(err)
	}

	run.Result, run.Output = area.ResAnswer, area.Output{Answer: answer}
	if err = runs.End(t.Context(), &run); err != nil {
		t.Fatal(err)
	}

	return run.ID
}

func TestMessagePromptListsTheFilesSent(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	p.web = &web.Server{}

	for _, agent := range []string{"keeper", area.Steward} {
		queued, path := sayNotes(t, p, agent)
		a, _ := p.cfg.Areas.Get(agent)

		msg, err := p.areaBrief().Prompt(ctx, &a, &area.Run{ID: 2, Area: agent, Kind: area.KindMessage}, []area.Message{queued})
		if err != nil || !strings.Contains(msg, fmt.Sprintf("Q%d user, expects answer: look at this\nFiles: %s", queued.ID, path)) ||
			!strings.Contains(msg, "`replies` takes one entry per message") {
			t.Fatalf("%s prompt:\n%s\n%v", agent, msg, err)
		}

		if data, rerr := os.ReadFile(path); rerr != nil || string(data) != "# notes" {
			t.Fatalf("%s stored file: %q %v", agent, data, rerr)
		}

		if got, kind := (desk{p}).AreaFile(queued.ID, 1); got != path || kind != "doc" {
			t.Errorf("%s AreaFile = %q %q, want %q", agent, got, kind, path)
		}
	}
}

func TestConversationListsTheFilesSent(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	p.web = &web.Server{}

	for _, agent := range []string{"keeper", area.Steward} {
		queued, path := sayNotes(t, p, agent)
		a, _ := p.cfg.Areas.Get(agent)

		taken, err := p.areaRuns().Start(ctx, agent, area.KindMessage, "", []int64{queued.ID})
		if err != nil {
			t.Fatal(err)
		}

		later, err := p.areaBrief().Prompt(ctx, &a, &area.Run{ID: taken.ID + 1, Area: agent, Kind: area.KindMessage},
			[]area.Message{{ID: 99, Area: agent, Author: "user", Body: "and now?"}})
		if err != nil || !strings.Contains(later, fmt.Sprintf("Q%d user: look at this\nFiles: %s", queued.ID, path)) ||
			!strings.Contains(later, "Q99 user: and now?") {
			t.Fatalf("%s conversation part:\n%s\n%v", agent, later, err)
		}
	}
}

func TestConversationSkipsItemAnswers(t *testing.T) {
	t.Parallel()

	p, ctx := stewardPatrol(t), t.Context()
	ins := func(row *bus.Row) int64 {
		t.Helper()

		row.At, row.Channel, row.Expects = 1, bus.ChannelRun, bus.ExpectsAnswer

		id, err := bus.Insert(ctx, p.db, row)
		noErr(t, err)

		return id
	}

	q := ins(&bus.Row{Recipient: "user", Sender: area.Steward, Kind: bus.KindQuestion, Item: 5, Transport: bus.TransportDelivered,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "q"}}})
	msg := ins(&bus.Row{Recipient: area.Steward, Sender: "user", Blocks: bus.TextBlocks("a message from the user")})
	ins(&bus.Row{Recipient: area.Steward, Sender: "user", Kind: bus.KindReply, ReplyTo: q, Transport: bus.TransportRead,
		Blocks: bus.TextBlocks("Land the change as it is")})
	ins(&bus.Row{Recipient: area.Steward, Sender: "foreman", Kind: bus.KindReply, ReplyTo: msg, Transport: bus.TransportRead,
		Blocks: bus.TextBlocks("reply of another agent")})

	said, err := p.areaBrief().Conversation(ctx, area.Steward, 0, nil)
	noErr(t, err)

	text := strings.Join(said, "\n")
	if !strings.Contains(text, "a message from the user") || !strings.Contains(text, "reply of another agent") ||
		strings.Contains(text, "Land the change") {
		t.Errorf("conversation:\n%s", text)
	}

	banter, err := p.areaRuns().Messages(ctx, area.Steward, web.DefaultLimits().Window, false)
	noErr(t, err)

	if len(banter) != 2 {
		t.Errorf("banter %+v, want the message and the agent's reply", banter)
	}
}

func areaRunCount(t *testing.T, p *Patrol, agent string) (n int) {
	t.Helper()

	if err := p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM area_run WHERE area = ?`, agent).Scan(&n); err != nil {
		t.Fatal(err)
	}

	return n
}

// endedDeep leaves an ended deep run of the area just now, so its interval has not elapsed.
func endedDeep(t *testing.T, p *Patrol, agent string) area.Run {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), agent, area.KindDeep, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	run.Result = area.ResClean
	if err = p.areaRuns().End(t.Context(), &run); err != nil {
		t.Fatal(err)
	}

	return run
}

// agentRoot is areaPatrol with a git root, a _work repo and a file for the agent keeper.
func agentRoot(t *testing.T) *Patrol {
	t.Helper()

	p, ctx := areaPatrol(t), t.Context()
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, nil)

	author := append(proc.Unsigned(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "one"}} {
		if _, err := proc.GitEnv(ctx, p.paths.Root, author, args...); err != nil {
			t.Fatal(err)
		}
	}

	noErr(t, os.MkdirAll(filepath.Join(p.paths.Root, ".claude", "agents"), 0o755))
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "agents", "keeper.md"), []byte("---\nname: keeper\n---\n"), 0o600))

	return p
}

// chatPatrol is agentRoot with keeper's chat run open on a live session.
func chatPatrol(t *testing.T) (*Patrol, area.Run, *session.Session) {
	t.Helper()

	p, ctx := agentRoot(t), t.Context()
	name := session.AgentChatName("keeper")

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindChat, "h", nil)
	noErr(t, err)
	noErr(t, p.areaRuns().SetSession(ctx, run.ID, name))

	s := &session.Session{Name: name, Kind: session.KindChat, State: session.StateRunning, Cwd: p.paths.Root, PID: fakeClaude(t, t.TempDir())}
	noErr(t, p.sessions.Put(ctx, s))

	return p, run, s
}

// closeChat ends the chat's session, as its exit or its hand-in's end does.
func closeChat(t *testing.T, p *Patrol, s *session.Session) {
	t.Helper()

	s.State, s.PID = session.StateEnded, 0
	noErr(t, p.sessions.Put(t.Context(), s))

	if s.HandIn == session.HandInRun {
		noErr(t, p.sessions.SkipHandIn(t.Context(), s.Name))
	}
}

func TestAgentChatHoldsAreaRuns(t *testing.T) {
	t.Parallel()

	p, run, s := chatPatrol(t)
	ctx := t.Context()

	_, err := p.areaRuns().Say(ctx, "keeper", "user", "why?")
	noErr(t, err)

	wantChatHolds(t, p)
	closeChat(t, p, s)

	busy, err := p.areaRunner().SettleRuns(ctx)
	noErr(t, err)

	if len(busy) != 0 {
		t.Fatalf("busy %v after the chat closed", busy)
	}

	if kind, msgs, nerr := p.areaRunner().NextRun(ctx, &p.cfg.Areas[0]); nerr != nil || kind != area.KindMessage || len(msgs) != 1 {
		t.Errorf("next %q %d messages %v after the chat, want the queued message", kind, len(msgs), nerr)
	}

	list, err := p.areaRuns().Of(ctx, "keeper", 2)
	noErr(t, err)

	if len(list) != 1 || list[0].ID != run.ID || list[0].Ended == 0 {
		t.Errorf("runs after the chat closed: %+v, want only the ended chat run", list)
	}
}

// wantChatHolds expects a tick to start nothing for keeper while its chat run is open, its message still queued.
func wantChatHolds(t *testing.T, p *Patrol) {
	t.Helper()

	busy, err := p.areaRunner().SettleRuns(t.Context())
	noErr(t, err)

	if busy["keeper"] != area.KindChat {
		t.Fatalf("busy %v, want keeper in its chat", busy)
	}

	noErr(t, p.areaRunner().StartRuns(t.Context(), busy))

	if n := areaRunCount(t, p, "keeper"); n != 1 {
		t.Fatalf("%d runs of keeper with its chat open", n)
	}

	if queued := queuedMessages(t, p); len(queued) != 1 {
		t.Fatalf("queued %+v while the chat is open", queued)
	}
}

func TestOpenAgentChatBusy(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()

	open, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", nil)
	noErr(t, err)

	err = p.areaChats().OpenAgentChat(ctx, "keeper", "", false, tracker.Tier{}, false)
	if !errors.Is(err, area.ErrBusy) || !strings.Contains(err.Error(), fmt.Sprintf("run #%d", open.ID)) {
		t.Fatalf("chat beside a running run: %v, want ErrBusy naming run #%d", err, open.ID)
	}

	if n := areaRunCount(t, p, "keeper"); n != 1 {
		t.Errorf("%d runs of keeper after the refusal", n)
	}

	if s, gerr := p.sessions.Get(ctx, session.AgentChatName("keeper")); gerr != nil || s != nil {
		t.Errorf("a refused chat left a session row: %+v, %v", s, gerr)
	}
}

func TestAgentChatPickOutOfBound(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()

	err := p.areaChats().OpenAgentChat(ctx, "coder", "", false, tracker.Tier{Model: "fable"}, false)
	if !errors.Is(err, session.ErrModels) {
		t.Fatalf("a pick above the coder's ceiling: %v, want ErrModels", err)
	}

	if n := areaRunCount(t, p, "coder"); n != 0 {
		t.Errorf("%d runs of coder after the refusal", n)
	}

	if err = p.areaChats().OpenIssueSketch(ctx, 1, tracker.Tier{Model: "gpt"}, false); !errors.Is(err, session.ErrModels) {
		t.Errorf("a sketch pick off the ladder: %v, want ErrModels", err)
	}
}

func TestOpenAgentChatRunDir(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		tools string
		dir   bool
	}{"browser agent": {"tools: mcp__browser__*\n", true}, "plain agent": {"", false}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, ctx := agentRoot(t), t.Context()
			noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "agents", "keeper.md"), []byte("---\nname: keeper\n"+tc.tools+"---\n"), 0o600))

			_ = p.areaChats().OpenAgentChat(ctx, "keeper", "", false, tracker.Tier{}, false)

			var id int64
			noErr(t, p.db.QueryRowContext(ctx, `SELECT id FROM area_run WHERE area = ?`, "keeper").Scan(&id))

			_, err := os.Stat(filepath.Join(p.paths.Root, "_work", "team", "keeper", "runs", fmt.Sprintf("chat-%d", id)))
			if got := err == nil; got != tc.dir {
				t.Errorf("run folder exists: %t, want %t (%v)", got, tc.dir, err)
			}

			launch, err := os.ReadFile(filepath.Join(p.paths.Run, "launch", session.AgentChatName("keeper")+".zsh"))
			if err == nil && strings.Contains(string(launch), fmt.Sprintf("runs/chat-%d", id)) != tc.dir {
				t.Errorf("the launch names the run folder: %t, want %t", !tc.dir, tc.dir)
			}
		})
	}
}

func TestOpenAgentChatBrief(t *testing.T) {
	t.Parallel()

	p, ctx := treeChatPatrol(t), t.Context()

	_, err := p.areaRuns().SayAnswer(ctx, "keeper", "user", "why the disk?")
	noErr(t, err)

	_ = p.areaChats().OpenAgentChat(ctx, "keeper", "", false, tracker.Tier{}, false) // the session has no cmux to start in

	var id int64
	noErr(t, p.db.QueryRowContext(ctx, `SELECT id FROM area_run WHERE area = ?`, "keeper").Scan(&id))

	launch, err := os.ReadFile(filepath.Join(p.paths.Run, "launch", session.AgentChatName("keeper")+".zsh"))
	noErr(t, err)

	head := fmt.Sprintf("'/agent-chat keeper\n\nChat run #%d of ", id)
	if !strings.Contains(string(launch), "'--agent' 'keeper'") || !strings.Contains(string(launch), head) ||
		!strings.Contains(string(launch), "why the disk?") {
		t.Errorf("the launch lacks --agent keeper or the brief with the queued message:\n%s", launch)
	}

	if queued := queuedMessages(t, p); len(queued) != 1 {
		t.Errorf("queued %+v after the chat opened, want the message still queued", queued)
	}

	if _, err = os.Stat(filepath.Join(p.paths.Root, sandboxset.ChatBrief("keeper", id))); err != nil {
		t.Errorf("no saved brief: %v", err)
	}

	_ = p.areaChats().OpenWorktreeChat(ctx, "", tracker.Tier{}, false)

	run, tree := coderChatRun(t, p)
	if !strings.Contains(tree, "'--agent' 'coder'") || strings.Contains(tree, "Chat run #") {
		t.Errorf("the worktree chat lacks --agent coder or got a brief:\n%s", tree)
	}

	if _, err = os.Stat(filepath.Join(p.paths.Root, sandboxset.ChatBrief(agentCoder, run.ID))); !os.IsNotExist(err) {
		t.Errorf("the worktree chat saved a brief: %v", err)
	}
}

// failProblem puts a problem on the board, whose cause has the key id.
func failProblem(p *Patrol, id, text string) {
	p.board.Update(func(b *dashboard.Board) {
		b.Problems = map[string]*dashboard.Problem{id: {Text: text, At: 1700000000}}
	})
}

func TestOpenAgentChatCause(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()
	failProblem(p, "disk-full", "the disk is full\nsecond line")

	_ = p.areaChats().OpenAgentChat(ctx, "keeper", "disk-full", false, tracker.Tier{}, false)

	var id int64
	noErr(t, p.db.QueryRowContext(ctx, `SELECT id FROM area_run WHERE area = ?`, "keeper").Scan(&id))

	rel := fmt.Sprintf("_work/team/keeper/files/cause-%d.md", id)

	text, err := os.ReadFile(filepath.Join(p.paths.Root, rel))
	noErr(t, err)

	for _, want := range []string{"id: disk-full", "what: disk-full", "why: the disk is full", "since: 2023-11-14T22:13:20Z", "fix: none"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("cause file lacks %q:\n%s", want, text)
		}
	}

	launch, err := os.ReadFile(filepath.Join(p.paths.Run, "launch", session.AgentChatName("keeper")+".zsh"))
	if err == nil && !strings.Contains(string(launch), "--cause "+rel) {
		t.Errorf("the launch lacks --cause %s:\n%s", rel, launch)
	}
}

func TestOpenAgentChatCauseGone(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()

	err := p.areaChats().OpenAgentChat(ctx, "keeper", "nope", false, tracker.Tier{}, false)
	if err == nil || !strings.Contains(err.Error(), "cause nope is gone") {
		t.Fatalf("an unknown cause: %v, want an error naming it", err)
	}

	if n := areaRunCount(t, p, "keeper"); n != 0 {
		t.Errorf("%d runs of keeper after the refusal", n)
	}
}

func TestOpenAgentChatCauseToOpenChat(t *testing.T) {
	t.Parallel()

	p, _, _ := chatPatrol(t)
	ctx := t.Context()

	failProblem(p, "disk-full", "the disk is full")

	_ = p.areaChats().OpenAgentChat(ctx, "keeper", "disk-full", false, tracker.Tier{}, false) // the focus has no cmux to reach

	if n := areaRunCount(t, p, "keeper"); n != 1 {
		t.Errorf("%d runs of keeper, want the open chat only", n)
	}

	var sender, body string
	noErr(t, p.db.QueryRowContext(ctx, `SELECT sender, body FROM delivery WHERE recipient = ?`, session.AgentChatName("keeper")).Scan(&sender, &body))

	if sender != patrolName || !strings.Contains(body, "why: the disk is full") {
		t.Errorf("delivery from %q: %q, want the cause text from patrol", sender, body)
	}
}

func TestCauseText(t *testing.T) {
	t.Parallel()

	got := areachat.CauseText(&web.Cause{Kind: "check", What: "check work-net", Why: "down", Fix: web.CauseFix{Kind: "check", Name: "work-net", How: "restart"},
		Items: []web.CauseItem{{Kind: "job", Name: "jira", Why: "refused"}, {Kind: "feature", Name: "tasks"}}})
	want := "kind: check\nwhat: check work-net\nwhy: down\nfix: check work-net restart\nitems:\n- job jira · refused\n- feature tasks\n"

	if got != want {
		t.Errorf("cause text:\n%s\nwant:\n%s", got, want)
	}
}

func TestCheckAgentChat(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	noErr(t, os.MkdirAll(filepath.Join(p.paths.Root, ".claude", "agents"), 0o755))

	for agent, want := range map[string]string{
		"nobody": "no agent", "planner": "research chat", "chat": "no agent", "keeper": "no file", "deputy": "no agent",
	} {
		if err := areachat.CheckAgentChat(p.sessions.Models(), p.paths.Root, agent); !errors.Is(err, areachat.ErrAgentChat) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want a refusal with %q", agent, err, want)
		}
	}

	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "agents", "keeper.md"), []byte("---\nname: keeper\n---\n"), 0o600))

	if err := areachat.CheckAgentChat(p.sessions.Models(), p.paths.Root, "keeper"); err != nil {
		t.Errorf("keeper: %v", err)
	}
}

func TestSettleAgentChat(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, report, result, text string
	}{
		{"with a result", "settled the plan", area.ResAnswer, "settled the plan"},
		{"without one", "", area.EndClosed, "closed without a result"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			p, run, s := chatPatrol(t)
			wantOldChatOpen(t, p, run.ID, s.Name)

			notes := filepath.Join(p.paths.Work, "team", "keeper", "notes.md")
			noErr(t, os.MkdirAll(filepath.Dir(notes), 0o755))
			noErr(t, os.WriteFile(notes, []byte("rewritten in the chat"), 0o600))

			if c.report != "" {
				noErr(t, p.areaRuns().SetReport(t.Context(), run.ID, c.report))
			}

			closeChat(t, p, s)
			wantChatSettled(t, p, run.ID, c.result, c.text)
		})
	}
}

const fakeSketchURL = "http://127.0.0.1:7/patrol/"

// sketchPatrol is agentRoot with a file for the designer, a runner and a dev page that serves fakeSketchURL.
func sketchPatrol(t *testing.T) (p *Patrol, lanes *[]string) {
	t.Helper()

	p = agentRoot(t)
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "agents", "designer.md"), []byte("---\nname: designer\n---\n"), 0o600))
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "settings.json"), []byte("{}"), 0o600))

	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	lanes = new([]string)
	p.devPreview = func(_ context.Context, lane string) (string, error) {
		*lanes = append(*lanes, lane)

		if _, err := os.Stat(filepath.Join(p.paths.Work, "issues", "lanes", lane, ".git")); err != nil {
			t.Errorf("the dev page started before the sketch worktree: %v", err)
		}

		return fakeSketchURL, nil
	}

	return p, lanes
}

func designerRun(t *testing.T, p *Patrol) int64 {
	t.Helper()

	var id int64
	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT id FROM area_run WHERE area = 'designer'`).Scan(&id))

	return id
}

func TestOpenAgentSketch(t *testing.T) {
	t.Parallel()

	p, lanes := sketchPatrol(t)
	_ = p.areaChats().OpenAgentChat(t.Context(), "designer", "", true, tracker.Tier{}, false) // the session has no cmux to start in

	lane := fmt.Sprintf("s%d", designerRun(t, p))

	if !slices.Equal(*lanes, []string{lane}) {
		t.Errorf("dev page started for %v, want %s", *lanes, lane)
	}

	launch, rerr := os.ReadFile(filepath.Join(p.paths.Run, "launch", session.AgentChatName("designer")+".zsh"))
	noErr(t, rerr)

	if want := "--sketch _work/issues/lanes/" + lane + " " + fakeSketchURL; !strings.Contains(string(launch), want) {
		t.Errorf("the launch lacks %q:\n%s", want, launch)
	}
}

func TestAgentChatsSkipChatMCP(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, agent string
		sketch      bool
		mcp         []string
		want        string // the server the launch carries besides the browser, "" for none
	}{
		{"plain agent chat", "keeper", false, nil, ""},
		{"designer sketch", "designer", true, nil, ""},
		{"designer chat with mcp", "designer", false, []string{"y"}, "y"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			p, _ := sketchPatrol(t)
			models := session.NewModels().WithRoles(rolestest.Must())
			models.Chat.MCP = []string{"x"}
			a := models.Agents[c.agent]
			a.MCP = c.mcp
			models.Agents[c.agent] = a
			p.sessions = session.NewWith(p.paths, p.db, rolestest.Must(), models, nil)

			noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".mcp.json"),
				[]byte(`{"mcpServers": {"x": {"type": "stdio", "command": "x"}, "y": {"type": "stdio", "command": "y"}}}`), 0o600))

			oerr := p.areaChats().OpenAgentChat(t.Context(), c.agent, "", c.sketch, tracker.Tier{}, false) // the session has no cmux to start in

			launch, err := os.ReadFile(filepath.Join(p.paths.Run, "launch", session.AgentChatName(c.agent)+".zsh"))
			if err != nil {
				t.Fatalf("%v; open: %v", err, oerr)
			}

			line := string(launch)
			if !strings.Contains(line, "'--strict-mcp-config'") {
				t.Errorf("no --strict-mcp-config in the launch:\n%s", line)
			}

			if strings.Contains(line, `"x"`) {
				t.Errorf("the launch carries sessions.chat.mcp server x:\n%s", line)
			}

			if has := strings.Contains(line, `"y"`); has != (c.want == "y") {
				t.Errorf("server y in the launch: %t, want %t\n%s", has, c.want == "y", line)
			}
		})
	}
}

func TestOpenAgentSketchOnlyDesigner(t *testing.T) {
	t.Parallel()

	p, lanes := sketchPatrol(t)

	if err := p.areaChats().OpenAgentChat(t.Context(), "keeper", "", true, tracker.Tier{}, false); !errors.Is(err, areachat.ErrAgentChat) {
		t.Fatalf("a sketch for keeper: %v, want areachat.ErrAgentChat", err)
	}

	p.runner = nil

	if err := p.areaChats().OpenAgentChat(t.Context(), "designer", "", true, tracker.Tier{}, false); !errors.Is(err, areachat.ErrAgentChat) {
		t.Fatalf("a sketch without a runner: %v, want areachat.ErrAgentChat", err)
	}

	if n := areaRunCount(t, p, "keeper") + areaRunCount(t, p, "designer"); n != 0 || len(*lanes) != 0 {
		t.Errorf("%d runs and dev pages %v after the refusals", n, *lanes)
	}
}

func TestOpenAgentSketchStartFails(t *testing.T) {
	t.Parallel()

	p, _ := sketchPatrol(t)
	p.devPreview = func(context.Context, string) (string, error) { return "", errors.New("vite is missing") }

	err := p.areaChats().OpenAgentChat(t.Context(), "designer", "", true, tracker.Tier{}, false)
	if err == nil || !strings.Contains(err.Error(), "vite is missing") {
		t.Fatalf("a dev page that fails to start: %v", err)
	}

	id := designerRun(t, p)
	lane := fmt.Sprintf("s%d", id)

	if _, serr := os.Stat(filepath.Join(p.paths.Work, "issues", "lanes", lane)); serr == nil {
		t.Error("the sketch worktree stayed")
	}

	if out, gerr := proc.Git(t.Context(), p.paths.Root, "branch", "--list", "steward-"+lane); gerr != nil || out != "" {
		t.Errorf("the sketch branch stayed: %q, %v", out, gerr)
	}

	runs, rerr := p.areaRuns().Of(t.Context(), "designer", 1)
	if rerr != nil || len(runs) != 1 || runs[0].Ended == 0 || runs[0].Result != area.EndLost {
		t.Errorf("the run after the failed start: %+v, %v", runs, rerr)
	}
}

func TestOpenAgentSketchBusy(t *testing.T) {
	t.Parallel()

	p, lanes := sketchPatrol(t)

	_, err := p.areaRuns().Start(t.Context(), "designer", area.KindChat, "h", nil)
	noErr(t, err)

	if err = p.areaChats().OpenAgentChat(t.Context(), "designer", "", true, tracker.Tier{}, false); !errors.Is(err, area.ErrBusy) || len(*lanes) != 0 {
		t.Errorf("a sketch beside an open chat: %v, dev pages %v, want ErrBusy and none", err, *lanes)
	}
}

func TestSettleAgentChatRemovesSketch(t *testing.T) {
	t.Parallel()

	p, run, s := chatPatrol(t)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	wt, err := p.runner.AddSketch(t.Context(), run.ID, "")
	noErr(t, err)

	other := filepath.Join(p.paths.Work, "issues", "lanes", "i9")
	noErr(t, os.MkdirAll(other, 0o755))

	notes := filepath.Join(p.paths.Work, "team", "keeper", "notes.md")
	noErr(t, os.MkdirAll(filepath.Dir(notes), 0o755))
	noErr(t, os.WriteFile(notes, []byte("rewritten in the chat"), 0o600))

	closeChat(t, p, s)
	wantChatSettled(t, p, run.ID, area.EndClosed, "closed without a result")

	if _, serr := os.Stat(wt); serr == nil {
		t.Error("the closed chat's sketch worktree stayed")
	}

	if out, gerr := proc.Git(t.Context(), p.paths.Root, "branch", "--list", issueflow.SketchBranch(run.ID)); gerr != nil || out != "" {
		t.Errorf("the sketch branch stayed: %q, %v", out, gerr)
	}

	if _, serr := os.Stat(other); serr != nil {
		t.Errorf("another lane went: %v", serr)
	}
}

// handingIn puts the chat's row as running with its claude gone and a hand-in started at started.
func handingIn(t *testing.T, p *Patrol, s *session.Session, started time.Time) {
	t.Helper()

	s.PID, s.HandIn, s.StartedAt = 0, session.HandInRun, started.Unix()
	noErr(t, p.sessions.Put(t.Context(), s))
}

// wantChatOpen expects keeper's chat run to stay open on its settle.
func wantChatOpen(t *testing.T, p *Patrol) {
	t.Helper()

	if busy, err := p.areaRunner().SettleRuns(t.Context()); err != nil || busy["keeper"] != area.KindChat {
		t.Fatalf("busy %v, %v, want keeper in its chat", busy, err)
	}
}

func TestAgentChatWaitsForHandIn(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, report, result, text string }{
		{"with a report", "settled the plan", area.ResAnswer, "settled the plan"},
		{"without one", "", area.EndClosed, "closed without a result"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			p, run, s := chatPatrol(t)
			handingIn(t, p, s, time.Now())
			wantChatOpen(t, p)

			notes := filepath.Join(p.paths.Work, "team", "keeper", "notes.md")
			noErr(t, os.MkdirAll(filepath.Dir(notes), 0o755))
			noErr(t, os.WriteFile(notes, []byte("rewritten in the chat"), 0o600))

			if c.report != "" {
				noErr(t, p.areaRuns().SetReport(t.Context(), run.ID, c.report))
			}

			closeChat(t, p, s)
			wantChatSettled(t, p, run.ID, c.result, c.text)
		})
	}
}

func TestChatHandingInStates(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	now, old := time.Now().Unix(), time.Now().Add(-time.Hour).Unix()

	for _, c := range []struct {
		name, kind    string
		state         session.State
		handIn        string
		started       int64
		open, expired bool
	}{
		{"running, claude gone", area.KindChat, session.StateRunning, "", now, true, false},
		{"ended while its hand-in runs", area.KindChat, session.StateEnded, session.HandInRun, now, true, false},
		{"ended without a hand-in", area.KindChat, session.StateEnded, "", now, false, false},
		{"hand-in past its wait", area.KindChat, session.StateEnded, session.HandInRun, old, false, true},
		{"not a chat", area.KindCall, session.StateEnded, session.HandInRun, now, false, false},
	} {
		s := &session.Session{Name: keeperChat, State: c.state, HandIn: c.handIn, StartedAt: c.started}

		open, expired := p.areaRunner().ChatHandingIn(&area.Run{Kind: c.kind}, s)
		if open != c.open || expired != c.expired {
			t.Errorf("%s: open %v, expired %v; want %v, %v", c.name, open, expired, c.open, c.expired)
		}
	}
}

func TestSketchKeptUntilHandIn(t *testing.T) {
	t.Parallel()

	p, run, s := chatPatrol(t)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	wt, err := p.runner.AddSketch(t.Context(), run.ID, "")
	noErr(t, err)

	handingIn(t, p, s, time.Now())
	wantChatOpen(t, p)

	if _, serr := os.Stat(wt); serr != nil {
		t.Fatalf("the sketch went while its chat hands in: %v", serr)
	}

	closeChat(t, p, s)

	if busy, berr := p.areaRunner().SettleRuns(t.Context()); berr != nil || len(busy) != 0 {
		t.Fatalf("busy %v, %v after the hand-in", busy, berr)
	}

	if _, serr := os.Stat(wt); serr == nil {
		t.Error("the sketch stayed after a hand-in with no result")
	}
}

func TestAgentChatHandInTimesOut(t *testing.T) {
	t.Parallel()

	p, run, s := chatPatrol(t)
	handingIn(t, p, s, time.Now().Add(-p.sessions.HandInWait()-session.StartGrace-time.Minute))

	notes := filepath.Join(p.paths.Work, "team", "keeper", "notes.md")
	noErr(t, os.MkdirAll(filepath.Dir(notes), 0o755))
	noErr(t, os.WriteFile(notes, []byte("rewritten in the chat"), 0o600))

	wantChatSettled(t, p, run.ID, area.EndTimeout, "closed without a result")

	if got, err := p.sessions.Get(t.Context(), s.Name); err != nil || got.State != session.StateEnded {
		t.Errorf("the hand-in row after the timeout: %+v, %v", got, err)
	}
}

func TestSettleAgentChatAdoptsSketch(t *testing.T) {
	t.Parallel()

	p, run, s := chatPatrol(t)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})
	ctx := t.Context()

	wt := sketchWithShot(t, p, run.ID)

	result := "Hero page\n\nDone when:\n- the hero shows\n\nHero drawn.\nTwo lines."
	noErr(t, p.areaRuns().SetReport(ctx, run.ID, result))

	closeChat(t, p, s)
	wantChatSettled(t, p, run.ID, area.ResAnswer, result)

	list, err := p.areaRuns().Of(ctx, "keeper", 1)
	noErr(t, err)

	if len(list) != 1 || len(list[0].Outcome.Issues) != 1 {
		t.Fatalf("runs %+v, want one filed issue", list)
	}

	id := list[0].Outcome.Issues[0]

	i, err := p.tracker.Get(ctx, id)
	noErr(t, err)

	if i.Title != "Hero page" || i.Origin != tracker.OriginArea+"designer" || i.Body != "Done when:\n- the hero shows\n\nHero drawn.\nTwo lines." {
		t.Errorf("issue %+v, want the result's title and body", i)
	}

	if got, gerr := proc.Git(ctx, issueflow.LaneDir(p.paths.Work, id), "branch", "--show-current"); gerr != nil || got != issueflow.Branch(id) {
		t.Errorf("lane branch %q, %v, want %q", got, gerr, issueflow.Branch(id))
	}

	wantSketchGone(t, p, run.ID, wt)
}

// wantSketchGone expects the sketch of run to have no worktree and no branch.
func wantSketchGone(t *testing.T, p *Patrol, run int64, wt string) {
	t.Helper()

	if _, err := os.Stat(wt); err == nil {
		t.Error("the sketch worktree stayed")
	}

	if out, err := proc.Git(t.Context(), p.paths.Root, "branch", "--list", issueflow.SketchBranch(run)); err != nil || out != "" {
		t.Errorf("the sketch branch stayed: %q, %v", out, err)
	}
}

// sketchWithShot adds the sketch of run with an edit in it, a shot in the chat's run dir and a rewritten keeper note.
func sketchWithShot(t *testing.T, p *Patrol, run int64) (wt string) {
	t.Helper()

	wt, err := p.runner.AddSketch(t.Context(), run, "")
	noErr(t, err)
	noErr(t, os.WriteFile(filepath.Join(wt, "hero.md"), []byte("hero\n"), 0o600))

	shot := filepath.Join(p.paths.Root, sandboxset.RunDir("designer", fmt.Sprintf("chat-%d", run)), "shot.png")
	noErr(t, os.MkdirAll(filepath.Dir(shot), 0o755))
	noErr(t, os.WriteFile(shot, []byte("png"), 0o600))

	notes := filepath.Join(p.paths.Work, "team", "keeper", "notes.md")
	noErr(t, os.MkdirAll(filepath.Dir(notes), 0o755))
	noErr(t, os.WriteFile(notes, []byte("rewritten in the chat"), 0o600))

	return wt
}

// wantChatSettled settles keeper's closed chat run and expects its result and report, and its memory folder committed.
func wantChatSettled(t *testing.T, p *Patrol, id int64, result, report string) {
	t.Helper()

	ctx := t.Context()

	if busy, berr := p.areaRunner().SettleRuns(ctx); berr != nil || len(busy) != 0 {
		t.Fatalf("busy %v, %v after the chat closed", busy, berr)
	}

	list, err := p.areaRuns().Of(ctx, "keeper", 1)
	if err != nil || len(list) != 1 {
		t.Fatalf("runs %+v, %v", list, err)
	}

	if got := list[0]; got.Kind != area.KindChat || got.Result != result || got.Output.Report != report || len(got.Outcome.Errors) != 0 {
		t.Errorf("ended chat run %+v", got)
	}

	wantMemoryCommitted(t, p, id)
}

// wantMemoryCommitted expects keeper's folder in _work to hold one commit, that of the chat run id.
func wantMemoryCommitted(t *testing.T, p *Patrol, id int64) {
	t.Helper()

	log, err := proc.Git(t.Context(), p.paths.Work, "log", "--format=%s", "--", "team/keeper")
	if want := fmt.Sprintf("Update agent folder from chat run #%d", id); err != nil || log != want {
		t.Errorf("memory commits %q, %v, want %q", log, err, want)
	}
}

// wantOldChatOpen expects a chat run ten hours old, past area_timeout, to stay open with its session running.
func wantOldChatOpen(t *testing.T, p *Patrol, id int64, chat string) {
	t.Helper()

	ctx := t.Context()
	p.cfg.AreaTimeout = time.Nanosecond

	_, err := p.db.ExecContext(ctx, `UPDATE area_run SET started = started - 36000 WHERE id = ?`, id)
	noErr(t, err)

	if busy, berr := p.areaRunner().SettleRuns(ctx); berr != nil || busy["keeper"] != area.KindChat {
		t.Fatalf("an old chat run was settled while its session lives: %v, %v", busy, berr)
	}

	if live, gerr := p.sessions.Get(ctx, chat); gerr != nil || live == nil || live.State != session.StateRunning {
		t.Fatalf("the old chat's session was stopped: %+v, %v", live, gerr)
	}
}

func TestAskedDeepStartsAheadOfInterval(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()
	runs := p.areaRuns()

	first := endedDeep(t, p, "keeper")
	wantNext(t, p, "")

	// Backdate so the new start is told apart from the first.
	_, err := p.db.ExecContext(ctx, `UPDATE area_run SET started = started - 100 WHERE id = ?`, first.ID)
	noErr(t, err)

	before, _ := runs.LastStart(ctx, "keeper", area.KindDeep)

	noErr(t, p.areaDeep(ctx, "keeper"))
	wantNext(t, p, area.KindDeep)

	second, err := runs.Start(ctx, "keeper", area.KindDeep, "h", nil)
	noErr(t, err)

	if asked, _ := runs.DeepAsked(ctx, "keeper"); asked {
		t.Error("the request stays after the deep run started")
	}

	if after, _ := runs.LastStart(ctx, "keeper", area.KindDeep); after <= before {
		t.Errorf("last start %d, was %d", after, before)
	}

	second.Result = area.ResClean
	noErr(t, runs.End(ctx, &second))
	wantNext(t, p, "")
}

// wantNext expects the first area's next run to be of kind, "" for none.
func wantNext(t *testing.T, p *Patrol, want string) {
	t.Helper()

	kind, _, err := p.areaRunner().NextRun(t.Context(), &p.cfg.Areas[0])
	if err != nil || kind != want {
		t.Fatalf("next %q %v, want %q", kind, err, want)
	}
}

func TestAskedDeepObeysAreaParallel(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: "guard", Title: "Gate", Scope: area.ScopePatrol, Deep: time.Hour})

	for _, agent := range []string{"keeper", "guard"} {
		endedDeep(t, p, agent)

		if err := p.areaDeep(ctx, agent); err != nil {
			t.Fatal(err)
		}
	}

	busy := map[string]string{"keeper": area.KindDeep}
	if err := p.areaRunner().StartRuns(ctx, busy); err != nil {
		t.Fatal(err)
	}

	if n := areaRunCount(t, p, "guard"); n != 1 {
		t.Errorf("%d runs of guard, want only the earlier one, with the deep slot full", n)
	}

	if asked, _ := p.areaRuns().DeepAsked(ctx, "guard"); !asked {
		t.Error("the request of guard is gone while it waited for a slot")
	}
}

func TestAskedDeepWaitsWhileStopping(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()
	endedDeep(t, p, "keeper")

	if err := p.areaDeep(ctx, "keeper"); err != nil {
		t.Fatal(err)
	}

	if err := p.areaRunner().Tick(ctx, false); err != nil {
		t.Fatal(err)
	}

	if n := areaRunCount(t, p, "keeper"); n != 1 {
		t.Errorf("%d runs started while stopping", n)
	}

	if asked, _ := p.areaRuns().DeepAsked(ctx, "keeper"); !asked {
		t.Error("the request is gone after a tick while stopping")
	}

	if kind, _, err := p.areaRunner().NextRun(ctx, &p.cfg.Areas[0]); err != nil || kind != area.KindDeep {
		t.Errorf("next %q %v once stopping ends", kind, err)
	}
}

func TestAskedDeepRunEndAnswersRequest(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, log, want string
		held            bool
	}{
		{"clean", `{"type":"result","structured_output":{"result":"clean","report":"ok"}}`, "read answered", true},
		{"findings", `{"type":"result","structured_output":{"result":"findings","report":"x"}}`, "read answered", true},
		{"no answer", `{"type":"system"}`, "queued", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p, ctx := agentRoot(t), t.Context()
			endedDeep(t, p, "keeper")
			noErr(t, p.areaDeep(ctx, "keeper"))

			run := settledRun(t, p, area.KindDeep, nil, tc.log)

			var state string

			var taken int64

			noErr(t, p.db.QueryRowContext(ctx, `SELECT transport || CASE WHEN answered_at > 0 THEN ' answered' ELSE '' END,
				coalesce(taken_by_run, 0) FROM delivery WHERE kind = 'deep'`).Scan(&state, &taken))

			var holder int64
			if tc.held {
				holder = run.ID
			}

			if state != tc.want || taken != holder {
				t.Errorf("deep delivery %s by run %d, want %s by run %d", state, taken, tc.want, holder)
			}
		})
	}
}

func TestAPIFailedDeepRunWaits(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()
	p.cfg.LimitGrace = time.Hour
	endedDeep(t, p, "keeper")
	noErr(t, p.areaDeep(ctx, "keeper"))

	settledRun(t, p, area.KindDeep, nil, `{"type":"result","subtype":"success","is_error":true,`+
		`"terminal_reason":"api_error","api_error_status":429,"result":"rate limited"}`)

	next := func() (kind, waits string) {
		kind, _, err := p.areaRunner().NextRun(ctx, &p.cfg.Areas[0])
		noErr(t, err)

		w, err := p.areaRunner().AgentWait(ctx, p.areaRuns(), &p.cfg.Areas[0], nil)
		noErr(t, err)

		if w != nil {
			waits = w.Next + w.Reason
		}

		return kind, waits
	}

	if kind, waits := next(); kind != "" || waits != "" {
		t.Errorf("before not_before: next %q, waits %q, want neither", kind, waits)
	}

	_, err := p.db.ExecContext(ctx, `UPDATE delivery SET not_before = 0`)
	noErr(t, err)

	if kind, waits := next(); kind != area.KindDeep || waits != area.KindDeep {
		t.Errorf("after not_before: next %q, waits %q, want deep", kind, waits)
	}
}

// argvClaude returns a context naming a claude that prints its arguments, and writes the settings a launch reads under p's
// root.
func argvClaude(t *testing.T, p *Patrol) context.Context {
	t.Helper()

	ctx := testkit.FakeBin(t.Context(), t, "claude", "#!/bin/sh\nprintf '%s\\n' \"$@\"\n")

	if err := os.MkdirAll(filepath.Join(p.paths.Root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(p.paths.Root, ".claude", "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	return ctx
}

// areaOutput waits for run's claude to end and returns what it printed.
func areaOutput(t *testing.T, p *Patrol, run *area.Run) []byte {
	t.Helper()

	testkit.Eventually(t, "the area run's session ends", func() bool {
		s, err := p.sessions.Get(t.Context(), arearun.SessionName(run))
		noErr(t, err)

		return s != nil && s.State != session.StateRunning
	})

	out, err := os.ReadFile(p.areaLog(run))
	noErr(t, err)

	return out
}

// An area run starts strict about MCP: no server for an agent without browser tools or `mcp`.
func TestAreaRunStartsStrict(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := argvClaude(t, p)

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindCall, "h", nil)
	if err == nil {
		err = p.areaRunner().Launch(ctx, &run, "check")
	}

	if err != nil {
		t.Fatal(err)
	}

	argv := areaOutput(t, p, &run)

	if !strings.Contains(string(argv), "--strict-mcp-config\n") || strings.Contains(string(argv), "--mcp-config\n") {
		t.Errorf("want strict MCP with no server:\n%s", argv)
	}
}

// A browser agent's area run gets its run folder, and the browser REPL starts in it.
func TestAreaRunBrowserStartsInRunDir(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := argvClaude(t, p)

	defs := filepath.Join(p.paths.Root, ".claude", "agents")
	noErr(t, os.MkdirAll(defs, 0o755))
	noErr(t, os.WriteFile(filepath.Join(defs, "keeper.md"), []byte("---\nname: keeper\ntools: mcp__browser__eval\n---\nbody\n"), 0o600))

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindCall, "h", nil)
	noErr(t, err)
	noErr(t, p.areaRunner().Launch(ctx, &run, "check"))

	dir := filepath.Join(p.paths.Root, "_work", "team", "keeper", "runs", "area-"+strconv.FormatInt(run.ID, 10))

	argv := areaOutput(t, p, &run)

	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Errorf("run dir %s: %v", dir, err)
	}

	if !strings.Contains(string(argv), "cd '"+dir+"'") || strings.Contains(string(argv), "$TMPDIR") {
		t.Errorf("want the browser REPL started in %s:\n%s", dir, argv)
	}
}

// wontfixedBy files an issue of agent's origin, a retired agent's too, and closes it wontfix, backdated to closed.
func wontfixedBy(t *testing.T, p *Patrol, agent string, closed int64) int64 {
	t.Helper()

	ctx := t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginUser,
		Title: "Fix " + agent})
	noErr(t, err)
	noErr(t, p.tracker.SetState(ctx, id, tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}))

	_, err = p.db.ExecContext(ctx, `UPDATE item SET closed = ?, origin = ? WHERE id = ?`, closed, tracker.OriginArea+agent, id)
	noErr(t, err)

	return id
}

// doneBy files an issue of agent's origin and lands it done, backdated to closed.
func doneBy(t *testing.T, p *Patrol, agent string, closed int64) int64 {
	t.Helper()

	ctx := t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginArea + agent,
		Title: "Add " + agent})
	noErr(t, err)

	for _, to := range []tracker.State{tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded, tracker.StateDone} {
		noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	_, err = p.db.ExecContext(ctx, `UPDATE item SET closed = ? WHERE id = ?`, closed, id)
	noErr(t, err)

	return id
}

func supervisorRun(output *area.Output) area.Run {
	return area.Run{ID: 1, Area: agentSupervisor, Kind: area.KindDeep, Started: time.Now().Unix(), Output: *output}
}

func TestSupervisorEmptyPassFilesNothing(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := supervisorRun(&area.Output{
		Issues: []area.Issue{{Kind: "friction", Title: "Renovator wontfix share", Body: "wontfix #1 and run 2"}},
		Jobs:   []area.Job{{Name: "vacuum", Why: "run 3 grows", Script: "exit 0"}},
	})

	o := p.carryOut(ctx, &run)
	if len(o.Issues) != 0 || len(o.Errors) != 2 || !strings.Contains(o.Errors[0], "Renovator wontfix share") ||
		!strings.Contains(o.Errors[1], "vacuum") {
		t.Fatalf("outcome %+v", o)
	}

	if all, err := p.tracker.List(ctx, tracker.Filter{}); err != nil || len(all) != 0 {
		t.Fatalf("items %+v, %v", all, err)
	}
}

// wantSupervisorIssues checks that ids are the supervisor's issues titled titles, in order.
func wantSupervisorIssues(t *testing.T, p *Patrol, ids []int64, titles ...string) {
	t.Helper()

	for i, want := range titles {
		if x, err := p.tracker.Get(t.Context(), ids[i]); err != nil || x.Origin != "area:supervisor" || x.Title != want {
			t.Fatalf("filed %+v, %v; want %q", x, err, want)
		}
	}
}

func TestSupervisorFilesOnlyCited(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	wontfix := wontfixedBy(t, p, agentRenovator, time.Now().Unix()-100)
	done := doneBy(t, p, agentRenovator, time.Now().Unix()-100)

	cited := area.Issue{Kind: "friction", Title: "Renovator wontfix share", Body: fmt.Sprintf("renovator closed #%d wontfix", wontfix)}
	citedDone := area.Issue{Kind: "friction", Title: "Renovator landed work", Body: fmt.Sprintf("renovator landed #%d", done)}
	uncited := area.Issue{Kind: "friction", Title: "Agents are slow", Body: "they feel slow"}

	gone := wontfixedBy(t, p, "verifier", time.Now().Unix()-100)
	goneOnly := area.Issue{Kind: "friction", Title: "Verifier wontfix share", Body: fmt.Sprintf("verifier closed #%d wontfix", gone)}

	askID, err := p.areaRuns().AddAsk(ctx, agentRenovator, 0, &area.Ask{Text: "n"})
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE delivery SET at = ? WHERE id = ?`, time.Now().Unix()-100, askID)
	noErr(t, err)
	noErr(t, p.areaRuns().Answer(ctx, askID, area.VerdictDone, ""))

	dismissedOnly := area.Issue{Kind: "friction", Title: "Renovator asks answered", Body: fmt.Sprintf("renovator ask %d answered", askID)}
	run := supervisorRun(&area.Output{Issues: []area.Issue{cited, uncited, goneOnly, dismissedOnly, citedDone},
		Jobs: []area.Job{{Name: "vacuum", Why: "the db grows", Script: "exit 0"}}})

	o := p.carryOut(ctx, &run)
	if len(o.Issues) != 2 || len(o.Errors) != 4 || !strings.Contains(o.Errors[0], "Agents are slow") ||
		!strings.Contains(o.Errors[1], "Verifier wontfix share") || !strings.Contains(o.Errors[2], "Renovator asks answered") ||
		!strings.Contains(o.Errors[3], "vacuum") {
		t.Fatalf("outcome %+v", o)
	}

	wantSupervisorIssues(t, p, o.Issues, cited.Title, citedDone.Title)

	keeper := area.Run{Area: "keeper", Kind: area.KindDeep, Output: area.Output{Issues: []area.Issue{uncited}}}
	if ko := p.carryOut(ctx, &keeper); len(ko.Issues) != 1 || len(ko.Errors) != 0 {
		t.Fatalf("keeper outcome %+v", ko)
	}
}

func TestSupervisorBrief(t *testing.T) {
	t.Parallel()

	p := agentRoot(t)
	now := time.Now()
	supervisor, _ := area.Builtin().Get(agentSupervisor)

	delta := func(a *area.Area) string {
		t.Helper()

		d, err := p.areaRunner().Delta(t.Context(), a, now)
		noErr(t, err)

		return d.Text()
	}

	if empty := delta(&supervisor); !strings.Contains(empty, "answer `clean`") || strings.Contains(empty, "## ") {
		t.Errorf("empty window delta:\n%s", empty)
	}

	wontfix := wontfixedBy(t, p, agentRenovator, now.Unix()-100)

	if full := delta(&supervisor); !strings.Contains(full, "## renovator") || !strings.Contains(full, fmt.Sprintf("#%d", wontfix)) ||
		strings.Contains(full, "answer `clean`") {
		t.Errorf("digest delta:\n%s", full)
	}

	if got := delta(&p.cfg.Areas[0]); strings.Contains(got, "## renovator") || strings.Contains(got, "Quality digest") {
		t.Errorf("keeper delta holds the digest:\n%s", got)
	}
}

func TestDeepRunTakesHeadAndDeltaFromDelivery(t *testing.T) {
	t.Parallel()

	p, ctx := agentRoot(t), t.Context()
	runs := p.areaRuns()

	_, _, err := runs.QueueDeep(ctx, "keeper", patrolName, "Your paths changed: zone delta body", "", 0, "abc123")
	noErr(t, err)

	run, err := runs.Start(ctx, "keeper", area.KindDeep, "abc123", nil)
	noErr(t, err)

	if got := deepPrompt(t, p, &p.cfg.Areas[0], &run); !strings.Contains(got, "zone delta body") {
		t.Errorf("deep prompt lacks the delivery body:\n%s", got)
	}

	run.Result = area.ResClean
	noErr(t, runs.End(ctx, &run))

	_, _, err = runs.QueueDeep(ctx, "keeper", patrolName, "second delta", "", 0, "def456")
	noErr(t, err)
	noErr(t, p.areaRunner().StartRun(argvClaude(t, p), &p.cfg.Areas[0], area.KindDeep, nil))

	list, err := runs.Of(ctx, "keeper", 1)
	if err != nil || len(list) != 1 || list[0].Head != "def456" {
		t.Errorf("deep run %+v %v, want head def456 from the delivery", list, err)
	}

	bare := area.Run{ID: 99, Area: "keeper", Kind: area.KindDeep, Started: time.Now().Unix()}
	if got := deepPrompt(t, p, &p.cfg.Areas[0], &bare); !strings.Contains(got, areabrief.NoZoneDelta) {
		t.Errorf("a deep run without a delivery:\n%s", got)
	}
}

func deepPrompt(t *testing.T, p *Patrol, a *area.Area, run *area.Run) string {
	t.Helper()

	prompt, err := p.areaBrief().Prompt(t.Context(), a, run, nil)
	if err != nil {
		t.Fatal(err)
	}

	return prompt
}

func TestDeepPassWaitsForAFreeSlot(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	_, _, err := p.areaRuns().QueueDeep(t.Context(), "keeper", patrolName, "delta", "", 0, "")
	noErr(t, err)
	wantNext(t, p, area.KindDeep)

	kind, err := p.areaRunner().StartIdle(t.Context(), &p.cfg.Areas[0], true)
	if err != nil || kind != "" || areaRunCount(t, p, "keeper") != 0 {
		t.Fatalf("started %q %v while the deep slots are full", kind, err)
	}
}

// noTreeReviewer is a reviewer whose checkouts are not on disk.
type noTreeReviewer struct{}

func (noTreeReviewer) Prepare(context.Context, *tracker.Item) (*reviews.Target, error) {
	return &reviews.Target{}, nil
}

func (noTreeReviewer) Dir(*tracker.Item) string { return "/nonexistent/review" }

func (noTreeReviewer) Remove(context.Context, *tracker.Item) error { return nil }

func (noTreeReviewer) Post(context.Context, *tracker.Item, []tracker.Finding, func(int) error) error {
	return nil
}

func (noTreeReviewer) Approve(context.Context, *tracker.Item) error { return nil }

func (noTreeReviewer) Approved(context.Context, *tracker.Item) (bool, error) { return false, nil }

func (noTreeReviewer) RequestChanges(context.Context, *tracker.Item) error { return nil }

func (noTreeReviewer) Replies(_ context.Context, _, _, since string) (notes []string, newest string, err error) {
	return nil, since, nil
}

func TestReviewChatCommand(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{Review: reviewflow.Deps{Reviewer: noTreeReviewer{}}})

	id, _, err := p.tracker.UpsertReview(ctx, &tracker.MRReview{MR: "https://h/g/svc/-/merge_requests/1", Repo: "g/svc", Branch: "feat",
		Title: "MR 1", Author: "ann", Head: "abc"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = p.command(ctx, cmdReviewChat, strconv.FormatInt(id, 10)); err == nil || !strings.Contains(err.Error(), "no worktree") {
		t.Errorf("review-chat on a review without a worktree: %v, want the runner's refusal", err)
	}

	if _, err = p.command(ctx, cmdReviewChat, "x"); err == nil {
		t.Error("review-chat took a word for an id")
	}

	p.askClose = func(context.Context, string, time.Duration) (bool, error) {
		t.Error("a review chat was asked to run /chat-done")

		return false, nil
	}

	putSession(t, p, &session.Session{Name: "chat-review-7", Kind: session.KindChat, ClaudeID: "cid"})

	if err = stopChatNamed(t, p, "chat-review-7"); err != nil {
		t.Fatal(err)
	}

	if s, gerr := p.sessions.Get(ctx, "chat-review-7"); gerr != nil || s.State != session.StateEnded || s.HandIn != session.HandInSkip {
		t.Errorf("review chat after the page's Close: %+v, %v", s, gerr)
	}
}

func errorTexts(t *testing.T, p *Patrol) map[string]string {
	t.Helper()

	takes, err := p.areaBoard().ErrorTakes(t.Context(), p.db)
	if err != nil {
		t.Fatal(err)
	}

	texts := map[string]string{}
	for i := range takes {
		texts[takes[i].Key] = takes[i].Text
	}

	return texts
}

func TestErrorTakesCacheHit(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	// edit changes the text of every error event, which no stamp sees.
	edit := func(text string) {
		t.Helper()

		if _, err := p.db.ExecContext(ctx, `UPDATE event SET text = ? WHERE kind = ?`, text, dashboard.EventError); err != nil {
			t.Fatal(err)
		}
	}

	wantText := func(text, why string) {
		t.Helper()

		if got := errorTexts(t, p)["job:x"]; got != text {
			t.Errorf("%s: text %q, want %q", why, got, text)
		}
	}

	putFineError(t, p, "job:x", 1, false)
	wantText("job:x failed", "first read")

	edit("edited")
	wantText("job:x failed", "unchanged stamp")

	putFineError(t, p, "job:y", 1, false)
	wantText("edited", "new error event")

	res, err := p.db.ExecContext(ctx, `INSERT INTO area_run (area, kind, started, ended, result, output, outcome)
		VALUES ('mechanic', 'message', ?, 0, '', '{}', '{}')`, time.Now().Unix()-10)
	if err != nil {
		t.Fatal(err)
	}

	run, _ := res.LastInsertId()

	edit("again")
	wantText("again", "new run")

	edit("ended")
	wantText("again", "unchanged stamp after the run")

	if _, err = p.db.ExecContext(ctx, `UPDATE area_run SET ended = ?, result = 'clean' WHERE id = ?`, time.Now().Unix(), run); err != nil {
		t.Fatal(err)
	}

	wantText("ended", "run ended")
}

func TestErrorTakesCacheKeepsNoError(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	putFineError(t, p, "job:x", 1, false)

	if _, err := p.db.ExecContext(ctx, `UPDATE area_run SET output = '{"report":5}'`); err != nil {
		t.Fatal(err)
	}

	if _, err := p.areaBoard().ErrorTakes(ctx, p.db); err == nil || !strings.Contains(err.Error(), "output") {
		t.Fatalf("broken run output: error %v", err)
	}

	if _, err := p.db.ExecContext(ctx, `UPDATE area_run SET output = '{}'`); err != nil {
		t.Fatal(err)
	}

	if got := errorTexts(t, p); got["job:x"] != "job:x failed" {
		t.Errorf("after the output was fixed %v, want the takes", got)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()

	if _, err := p.areaBoard().ErrorTakes(cancelled, p.db); err == nil {
		t.Error("a cancelled read returned no error")
	}

	if got := errorTexts(t, p); got["job:x"] != "job:x failed" {
		t.Errorf("after the failed read %v, want the takes", got)
	}
}

func TestPreviewRenewsEpoch(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	p.previewStart = func(context.Context, string, bool) (string, string, error) { return "", "http://m/patrol", nil }
	file := filepath.Join(p.paths.Run, "steward", "preview-epoch")
	seen := map[string]bool{"": true}

	for _, mainOnly := range []bool{false, true, true} {
		_, err := p.preview(t.Context(), "i1", mainOnly)
		noErr(t, err)

		v := preview.ReadPreviewEpoch(file)
		if seen[v] {
			t.Errorf("mainOnly %v: epoch %q is not new", mainOnly, v)
		}

		seen[v] = true
	}
}

func TestBriefDesignNamesDump(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	p.previewStart = func(context.Context, string, bool) (string, string, error) { return "", "http://m/patrol", nil }

	run := &area.Run{ID: 5, Area: "designer"}
	file := filepath.Join(areabrief.DesignDir(p.paths.Root, run), dumpFile)

	var b strings.Builder

	noErr(t, p.areaBrief().Design(t.Context(), &b, run))

	got := b.String()
	if !strings.Contains(got, "No dump: ") || !strings.Contains(got, "No dump page: ") || !strings.Contains(got, "http://m/patrol") {
		t.Errorf("without a page: %q", got)
	}

	srv, err := web.New(&web.Config{Addr: "127.0.0.1:7311"}, nil)
	noErr(t, err)

	srv.OnDashboard(func(web.Want) web.Dashboard { return web.Dashboard{Token: "secret"} }, func(string, string, string) {})
	p.web = srv
	p.dumpMainStart = func(_ context.Context, dump string) (string, error) {
		if dump != file {
			t.Errorf("dump page started on %q, want %q", dump, file)
		}

		return "http://d/patrol", nil
	}

	b.Reset()

	noErr(t, p.areaBrief().Design(t.Context(), &b, run))

	got = b.String()
	for _, want := range []string{
		"Main's page as it is: http://m/patrol",
		"The page on a fresh dump of the live board: http://d/patrol",
		"Dump of the live board: " + file,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("with a page: %q lacks %q", got, want)
		}
	}

	if strings.Contains(got, "No dump") {
		t.Errorf("with a page: %q", got)
	}

	d, err := web.ReadDump(file)
	noErr(t, err)

	if d.Board.Token != "" {
		t.Errorf("the dump holds the token %q", d.Board.Token)
	}
}

var errPortTaken = errors.New("port taken")

func TestBriefDesignDumpPageFails(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	p.previewStart = func(context.Context, string, bool) (string, string, error) { return "", "http://m/patrol", nil }
	p.dumpMainStart = func(context.Context, string) (string, error) { return "", errPortTaken }

	srv, err := web.New(&web.Config{Addr: "127.0.0.1:7312"}, nil)
	noErr(t, err)

	srv.OnDashboard(func(web.Want) web.Dashboard { return web.Dashboard{} }, func(string, string, string) {})
	p.web = srv

	run := &area.Run{ID: 6, Area: "designer"}

	var b strings.Builder

	noErr(t, p.areaBrief().Design(t.Context(), &b, run))

	got := b.String()
	for _, want := range []string{
		"No dump page: port taken; walk the fixture page only.",
		"Main's page as it is: http://m/patrol",
		"Dump of the live board: " + filepath.Join(areabrief.DesignDir(p.paths.Root, run), dumpFile),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("brief %q lacks %q", got, want)
		}
	}
}

func TestAfterAreaRunRemovesDesignerDump(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.dumpMainStop = func(context.Context) {}
	p.previewStop = func(context.Context, string, bool) {}

	for _, tc := range []struct {
		run  *area.Run
		want bool
	}{
		{&area.Run{ID: 7, Area: "designer", Kind: area.KindDeep}, false},
		{&area.Run{ID: 8, Area: "designer", Kind: area.KindCall}, true},
		{&area.Run{ID: 9, Area: "keeper", Kind: area.KindDeep}, true},
	} {
		dir := areabrief.DesignDir(p.paths.Root, tc.run)
		noErr(t, os.MkdirAll(dir, 0o755))

		dump, shot := filepath.Join(dir, dumpFile), filepath.Join(dir, "shot.png")
		noErr(t, os.WriteFile(dump, []byte("x"), 0o600))
		noErr(t, os.WriteFile(shot, []byte("x"), 0o600))

		p.areaRunner().AfterRun(ctx, tc.run)

		if _, err := os.Stat(dump); (err == nil) != tc.want {
			t.Errorf("run %d (%s, %s): dump kept %v, want %v", tc.run.ID, tc.run.Area, tc.run.Kind, err == nil, tc.want)
		}

		if _, err := os.Stat(shot); err != nil {
			t.Errorf("run %d: shot gone: %v", tc.run.ID, err)
		}
	}
}

func TestTickItemsShowsLandedDecision(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "columns"})
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE item SET state = 'done', awaits_build = 1 WHERE id = ?`, id)
	noErr(t, err)

	const page = "http://localhost:5173/#/patrol/issues"

	ask, err := p.areaRuns().AddAsk(ctx, "keeper", 0, &area.Ask{Text: "keep the columns?", URL: page, Landed: id, Pick: "keep",
		Options: []area.AskOption{{Key: "keep", Label: "Keep"}, {Key: "drop", Label: "Drop"}}})
	noErr(t, err)

	p.releaseLanded(ctx)

	got, err := p.userMoves(ctx)
	noErr(t, err)

	if len(got) != 0 {
		t.Fatalf("moves before the build holds the land: %+v", got)
	}

	p.TickItems(ctx)

	got, err = p.userMoves(ctx)
	noErr(t, err)

	if len(got) != 1 || got[0].ID != ask || len(got[0].Options) != 2 || got[0].Blocks.Facts["page"] != page ||
		got[0].Blocks.Question.Pick != "keep" {
		t.Errorf("moves once the build holds the land: %+v, want ask %d with its options, pick and page", got, ask)
	}
}

func TestAreaAskShots(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := &area.Run{ID: 7, Area: "designer", Kind: area.KindDeep}
	dir := areabrief.DesignDir(p.paths.Root, run)

	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, "a.png"), []byte("x"), 0o600))
	noErr(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600))
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, "out.png"), []byte("x"), 0o600))

	for _, shot := range []string{filepath.Join(p.paths.Root, "out.png"), filepath.Join(dir, "notes.txt")} {
		if _, err := p.areaAsk(ctx, run, &area.Ask{Text: "does it read?", Look: true, Shots: []string{shot}}); !errors.Is(err, errShot) {
			t.Errorf("shot %s: err %v, want errShot", shot, err)
		}
	}

	id, err := p.areaAsk(ctx, run, &area.Ask{Text: "does it read?", Look: true, Shots: []string{filepath.Join(dir, "a.png")}})
	noErr(t, err)

	got, err := p.areaRuns().AskByID(ctx, id)
	if err != nil || got.Shots != 1 {
		t.Errorf("ask %+v, err %v; want one shot", got, err)
	}

	chat := &area.Run{ID: 7, Area: "designer", Kind: area.KindChat}
	rel := filepath.Join(sandboxset.RunDir("designer", "chat-7"), "c.png")
	abs := filepath.Join(p.paths.Root, rel)

	noErr(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	noErr(t, os.WriteFile(abs, []byte("x"), 0o600))

	for _, shot := range []string{abs, rel} {
		if _, err := p.readShot(chat, shot); err != nil {
			t.Errorf("chat shot %s: %v", shot, err)
		}

		if _, err := p.readShot(run, shot); !errors.Is(err, errShot) {
			t.Errorf("deep run, chat shot %s: err %v, want errShot", shot, err)
		}
	}

	if _, err := p.readShot(chat, "out.png"); !errors.Is(err, errShot) {
		t.Errorf("chat, out.png: err %v, want errShot", err)
	}
}

func TestChatResendFilesNoCopy(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	run := keeperChatRun(t, p, "")
	dir := sandboxset.RunDir("keeper", fmt.Sprintf("chat-%d", run.ID))
	shot := func(name string) {
		noErr(t, os.MkdirAll(filepath.Join(p.paths.Root, dir), 0o755))
		noErr(t, os.WriteFile(filepath.Join(p.paths.Root, dir, name), []byte("\x89PNG\r\n\x1a\nbody"), 0o600))
	}
	answer := json.RawMessage(fmt.Sprintf(`{"result":"findings","report":"r","issues":[`+
		`{"kind":"bug","title":"Fix","body":"b","shots":[%q,%q]}]}`, dir+"/a.png", dir+"/b.png"))

	shot("a.png")

	first := p.Act(ctx, &ActRequest{Session: keeperChat, Answer: answer})
	if !first.Taken || len(first.Outcome.Issues) != 1 || !strings.Contains(first.Refused, fmt.Sprintf("#%d filed", first.Outcome.Issues[0])) {
		t.Fatalf("a refused shot: %+v", first)
	}

	id := first.Outcome.Issues[0]

	shot("b.png")

	again := p.Act(ctx, &ActRequest{Session: keeperChat, Answer: answer})
	if !again.Taken || again.Refused != "" || !slices.Equal(again.Outcome.Issues, []int64{id}) {
		t.Fatalf("the resend: %+v", again)
	}

	got, err := p.openAreaRun(ctx, run.ID)
	noErr(t, err)

	arts, err := p.tracker.Artifacts(ctx, id)
	noErr(t, err)

	list, err := p.tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	noErr(t, err)

	if !slices.Equal(got.Outcome.Issues, []int64{id}) || len(arts) != 2 || len(list) != 1 {
		t.Errorf("run issues %v, %d shots, %d issues; want [%d], 2, 1", got.Outcome.Issues, len(arts), len(list), id)
	}
}

func TestEndAreaPreviewStopsDumpPage(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	var dumpStops, mainStops int

	p.dumpMainStop = func(context.Context) { dumpStops++ }
	p.previewStop = func(context.Context, string, bool) { mainStops++ }

	p.endAreaPreview(ctx)

	if dumpStops != 1 || mainStops != 1 {
		t.Fatalf("with no open step: dump page stops %d, main stops %d, want 1 and 1", dumpStops, mainStops)
	}

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "ui"})
	noErr(t, err)

	groom := &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, Fix: []tracker.Fix{{Path: "ui/a.tsx", Change: "edit"}}}
	noErr(t, p.tracker.PutGroom(ctx, id, tracker.RoleLead, groom))
	noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	_, err = p.tracker.StartStep(ctx, id, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{})
	noErr(t, err)

	p.endAreaPreview(ctx)

	if dumpStops != 2 || mainStops != 1 {
		t.Errorf("with an open design step: dump page stops %d, main stops %d, want 2 and 1", dumpStops, mainStops)
	}
}

func TestDumpPreviewFailureLine(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	got := p.dumpPreview(t.Context())(t.Context(), "i7", t.TempDir())
	if !strings.HasPrefix(got, "No dump page: ") || !strings.Contains(got, "fixture page only") {
		t.Errorf("failing dump: %q", got)
	}
}

func TestDumpPreviewUnfitLine(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	var logged bytes.Buffer

	p.board.SetLogger(slog.New(slog.NewTextHandler(&logged, nil)))
	p.dumpBoard = func(context.Context) (*web.Dump, error) { return &web.Dump{}, nil }
	p.dumpLaneStart = func(context.Context, string, string) (string, error) {
		return "", fmt.Errorf("%w: unknown object member name %q", preview.ErrDumpUnfit, "feeds")
	}

	got := p.dumpPreview(t.Context())(t.Context(), "i7", t.TempDir())
	for _, want := range []string{"No dump page: ", preview.ErrDumpUnfit.Error(), `"feeds"`, "base onto main", "fixture page only"} {
		if !strings.Contains(got, want) {
			t.Errorf("line %q lacks %q", got, want)
		}
	}

	if strings.Contains(logged.String(), "preview-ended") {
		t.Errorf("logged %q", logged.String())
	}
}

func TestDumpPreviewRetriesSlowDump(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		first error
		calls int
		want  string
	}{
		{"slow", fmt.Errorf("dump: %w", context.DeadlineExceeded), 2, "The page on a fresh dump of the live board: http://d/patrol"},
		{"broken", errPortTaken, 1, "No dump page: port taken"},
	} {
		p := areaPatrol(t)

		var left []time.Duration

		p.dumpBoard = func(ctx context.Context) (*web.Dump, error) {
			end, _ := ctx.Deadline()
			left = append(left, time.Until(end))

			if len(left) == 1 {
				return nil, tc.first
			}

			return &web.Dump{}, nil
		}
		p.dumpLaneStart = func(context.Context, string, string) (string, error) { return "http://d/patrol", nil }

		got := p.dumpPreview(t.Context())(t.Context(), "i7", t.TempDir())
		if !strings.HasPrefix(got, tc.want) || len(left) != tc.calls {
			t.Errorf("%s: %d calls, %q; want %d calls and %q", tc.name, len(left), got, tc.calls, tc.want)
		}

		if len(left) == 2 && (left[1] <= DefaultTuning().DumpTimeout || left[1] > DefaultTuning().DumpRetryTimeout) {
			t.Errorf("%s: the retry's deadline is in %v", tc.name, left[1])
		}
	}
}

func TestConcurrentDumpsShareBuild(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var (
			calls     atomic.Int32
			cancelled atomic.Bool
		)

		release, want := make(chan struct{}), &web.Dump{}
		p := &Patrol{cfg: &Config{Tuning: *DefaultTuning()}}
		p.dumpBoard = func(ctx context.Context) (*web.Dump, error) {
			calls.Add(1)

			<-release

			cancelled.Store(ctx.Err() != nil)

			return want, nil
		}

		type result struct {
			d   *web.Dump
			err error
		}

		call := func(ctx context.Context) chan result {
			out := make(chan result, 1)

			go func() {
				d, err := p.buildDump(ctx)
				out <- result{d, err}
			}()

			synctest.Wait()

			return out
		}

		ctx, cancel := context.WithCancel(t.Context())
		first, second := call(ctx), call(t.Context())

		cancel()

		if r := <-first; !errors.Is(r.err, context.Canceled) {
			t.Errorf("cancelled caller: %v", r.err)
		}

		close(release)

		if r := <-second; r.err != nil || r.d != want || calls.Load() != 1 {
			t.Errorf("second caller: %v, %d builds", r.err, calls.Load())
		}

		if cancelled.Load() {
			t.Error("the cancel ended the shared build")
		}

		if _, err := p.buildDump(t.Context()); err != nil || calls.Load() != 2 {
			t.Errorf("a later call: %v, %d builds", err, calls.Load())
		}
	})
}

func TestPruneDumps(t *testing.T) {
	t.Parallel()

	work, now := t.TempDir(), time.Now()
	old, fresh := now.Add(-7*time.Hour), now.Add(-time.Hour)

	files := map[string]time.Time{
		filepath.Join(work, "team", "designer", "runs", "step-1", dumpFile):        old,
		filepath.Join(work, "team", "designer", "runs", "step-1", "shot.png"):      old,
		filepath.Join(work, "team", "designer", "runs", "step-2", dumpFile):        fresh,
		filepath.Join(work, "team", "designer", "runs", "area-3", dumpFile):        old,
		filepath.Join(work, "issues", dumpFile):                                    old,
		filepath.Join(work, "issues", "dumps", "i1", dumpFile):                     old,
		filepath.Join(filepath.Dir(work), ".run", "steward", "dump-i1.log"):        old,
		filepath.Join(work, "team", "designer", "notes.md"):                        old,
		filepath.Join(work, "team", "designer", "files", dumpFile):                 old,
		filepath.Join(work, "team", "designer", "runs", "step-4", "sub", dumpFile): old,
	}

	for f, at := range files {
		if err := os.MkdirAll(filepath.Dir(f), 0o750); err != nil {
			t.Fatal(err)
		}

		noErr(t, os.WriteFile(f, []byte("x"), 0o600))
		noErr(t, os.Chtimes(f, at, at))
	}

	pruneDumps(work, 6*time.Hour, now)

	for f, at := range files {
		stale := filepath.Base(f) == dumpFile && at.Equal(old) && !strings.Contains(f, "files") && !strings.Contains(f, "sub")
		if _, err := os.Stat(f); (err != nil) != stale {
			t.Errorf("%s: gone %v, want %v", strings.TrimPrefix(f, work), err != nil, stale)
		}
	}
}

// checkIssue is an issue filed by origin, moved through states.
func checkIssue(t *testing.T, p *Patrol, origin string, states ...tracker.State) int64 {
	t.Helper()

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: origin, Title: "needs a check"})
	noErr(t, err)

	for _, to := range states {
		noErr(t, p.tracker.SetState(t.Context(), id, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	return id
}

func TestFileStepAskRoutesChecks(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	byKeeper := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed)
	byUser := checkIssue(t, p, tracker.OriginUser, tracker.StateGroomed)

	for item, a := range map[int64]tracker.StepAsk{
		byKeeper: {Text: "read the log", Bind: tracker.BindAfterLand, Delay: "1h"},
		byUser:   {Text: "read it after a reload", Bind: tracker.BindAfterReload},
	} {
		_, err := p.fileStepAsk(ctx, item, 0, &a)
		noErr(t, err)
	}

	_, err := p.fileStepAsk(ctx, byUser, 0, &tracker.StepAsk{Text: "apply the migration", Bind: "before:code"})
	noErr(t, err)

	for item, want := range map[int64]string{byKeeper: "keeper", byUser: tracker.RoleSteward} {
		checks, err := p.areaRuns().OpenChecksOfItem(ctx, item)
		if err != nil || len(checks) != 1 || checks[0].Agent != want {
			t.Errorf("issue #%d: checks %+v, %v, want one for %s", item, checks, err, want)
		}
	}

	noErr(t, p.areaRuns().ArmBound(ctx, byUser, "before:code"))

	asks := openAsks(t, p)
	if len(asks) != 1 || asks[0].Item != byUser || asks[0].Bind != "before:code" {
		t.Errorf("asks %+v, want the before:code one only", asks)
	}
}

func TestForemanIssueCheckNeedsNoDir(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: leader.Foreman, Title: "Tasks", Scope: area.ScopeRepos})
	item := checkIssue(t, p, tracker.OriginArea+leader.Foreman, tracker.StateGroomed)
	a := &tracker.StepAsk{Text: "run the tests", Command: "scripts/patrol calls check-unit-code-tests",
		Bind: tracker.BindAfterLand}

	noErr(t, p.checkStepAsk(ctx, item, tracker.StepGroom, a))

	_, err := p.fileStepAsk(ctx, item, 0, a)
	noErr(t, err)

	checks, err := p.areaRuns().OpenChecksOfItem(ctx, item)
	if err != nil || len(checks) != 1 || checks[0].Agent != leader.Foreman {
		t.Errorf("checks %+v, %v, want one for the foreman", checks, err)
	}
}

var errKongKey = errors.New(`expected "<key>"`)

func TestCheckStepAskRoutes(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed)
	p.SetCommandCheck(func(command, dir string) (string, error) {
		if command == "scripts/patrol task show" {
			return dir, errKongKey
		}

		return dir, nil
	})

	if err := p.checkStepAsk(ctx, item, tracker.StepPlan, &tracker.StepAsk{Text: "read", Bind: tracker.BindAfterLand, Delay: "1h"}); err != nil {
		t.Errorf("a valid after:land check: %v", err)
	}

	ask := &tracker.StepAsk{Text: "ask", Command: "make migrate", Bind: "before:code"}
	if err := p.checkStepAsk(ctx, item, tracker.StepPlan, ask); err != nil {
		t.Errorf("a valid ask: %v", err)
	}

	bad := &tracker.StepAsk{Text: "show", Command: "scripts/patrol task show", Bind: tracker.BindAfterLand}
	if err := p.checkStepAsk(ctx, item, tracker.StepPlan, bad); !errors.Is(err, errKongKey) {
		t.Errorf("a refused command: %v, want %v", err, errKongKey)
	}

	if checks, err := p.areaRuns().OpenChecksOfItem(ctx, item); err != nil || len(checks) != 0 {
		t.Errorf("checks %+v, %v, want none written", checks, err)
	}

	p.SetCommandAgentRun(func(agent, command string) bool {
		return command == "scripts/patrol any" || command == "scripts/patrol mine" && agent == tracker.RoleSteward
	})

	routed := []*tracker.StepAsk{
		{Text: "checker's", Command: "scripts/patrol any", Bind: "before:code"},
		{Text: "steward's", Command: "scripts/patrol mine", Bind: "before:review"},
		{Text: "hands", Command: "make apply", Bind: "before:checks"},
		{Text: "look", Command: "scripts/patrol any", Bind: "before:design", Look: true, URL: "http://127.0.0.1:1/"},
	}

	for _, a := range append(routed, routed[0]) {
		noErr(t, p.checkStepAsk(ctx, item, tracker.StepGroom, a))

		_, err := p.fileStepAsk(ctx, item, 0, a)
		noErr(t, err)
	}

	checks, err := p.areaRuns().OpenChecksOfItem(ctx, item)
	noErr(t, err)

	if len(checks) != 2 || checks[0].Agent != "keeper" || checks[1].Agent != tracker.RoleSteward {
		t.Errorf("checks %+v, want keeper's and the steward's", checks)
	}

	asks, err := p.areaRuns().OpenAsksOfItem(ctx, item)
	noErr(t, err)

	if len(asks) != 2 {
		t.Errorf("asks %+v, want the two the user's hands or eyes take", asks)
	}
}

func TestNextRunHandsRefusedCheck(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed)
	p.SetCommandRefusal(func(_, command string) string { return command })

	ask := &tracker.StepAsk{Text: "look", Command: "scripts/patrol security", Bind: tracker.BindAfterLand}
	_, err := p.fileStepAsk(ctx, item, 0, ask)
	noErr(t, err)

	checks, err := p.areaRuns().OpenChecksOfItem(ctx, item)
	noErr(t, err)

	if len(checks) != 1 {
		t.Fatalf("checks %+v, want one", checks)
	}

	noErr(t, p.areaRuns().ArmLanded(ctx, item))

	kind, msgs, err := p.areaRunner().NextRun(ctx, &area.Area{Agent: checks[0].Agent})
	if err != nil || kind != "" || len(msgs) != 0 {
		t.Fatalf("a refused check starts a %q run on %+v, %v; want none", kind, msgs, err)
	}

	asks, err := p.areaRuns().OpenAsksOfItem(ctx, item)
	if err != nil || len(asks) != 1 || asks[0].Command != ask.Command {
		t.Errorf("asks %+v, %v, want the check's command", asks, err)
	}
}

// fileLandChecks files n due after-land checks of keeper.
func fileLandChecks(t *testing.T, p *Patrol, n int) {
	t.Helper()

	for range n {
		item := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed)
		_, err := p.fileStepAsk(t.Context(), item, 0, &tracker.StepAsk{Text: "look", Bind: tracker.BindAfterLand})
		noErr(t, err)
		noErr(t, p.areaRuns().ArmLanded(t.Context(), item))
	}
}

// nextLandChecks is the next message run of a and the ids of its after-land checks.
func nextLandChecks(t *testing.T, p *Patrol, a *area.Area) (msgs []area.Message, checks []int64) {
	t.Helper()

	kind, msgs, err := p.areaRunner().NextRun(t.Context(), a)
	if err != nil || kind != area.KindMessage {
		t.Fatalf("next %q %+v %v", kind, msgs, err)
	}

	for i := range msgs {
		if msgs[i].CheckBind == tracker.BindAfterLand {
			checks = append(checks, msgs[i].ID)
		}
	}

	return msgs, checks
}

// timedOutRun starts keeper's message run on msgs with a live claude and settles it past area_timeout.
func timedOutRun(t *testing.T, p *Patrol, msgs []int64) {
	t.Helper()

	ctx := t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", msgs)
	noErr(t, err)
	noErr(t, p.areaRuns().SetSession(ctx, run.ID, arearun.SessionName(&run)))

	pid := fakeClaude(t, t.TempDir())
	child, err := os.FindProcess(pid)
	noErr(t, err)

	// Reaped as it exits, else the stop waits out its grace on a zombie.
	go func() { _, _ = child.Wait() }()

	noErr(t, p.sessions.Put(ctx, &session.Session{Name: arearun.SessionName(&run), Kind: session.KindStep, State: session.StateRunning,
		Cwd: p.paths.Root, PID: pid, StartedAt: time.Now().Add(-time.Hour).Unix()}))

	p.cfg.AreaTimeout = time.Nanosecond
	busy, err := p.areaRunner().SettleRuns(ctx)
	noErr(t, err)

	ended, err := p.areaRuns().Of(ctx, "keeper", 1)
	noErr(t, err)

	if len(busy) != 0 || len(ended) != 1 || ended[0].Result != area.EndTimeout {
		t.Fatalf("busy %v, runs %+v, want the run timed out", busy, ended)
	}
}

func TestRunTakesOneLandCheck(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	keeper := &p.cfg.Areas[0]

	fileLandChecks(t, p, 3)

	next := func() ([]area.Message, []int64) { return nextLandChecks(t, p, keeper) }
	open := func(id int64) bool {
		_, err := p.areaRuns().CheckByID(ctx, id)

		return err == nil
	}

	msgs, first := next()
	if len(msgs) != 1 || len(first) != 1 {
		t.Fatalf("first run takes %+v, want one check", msgs)
	}

	settledRun(t, p, area.KindMessage, first, fmt.Sprintf(`{"type":"result","structured_output":{"result":"findings","report":"r",`+
		`"checks":[{"id":%d,"result":"passed","text":"seen"}]}}`, first[0]))

	msgs, second := next()
	if len(msgs) != 1 || len(second) != 1 || second[0] == first[0] {
		t.Fatalf("second run takes %+v, want the next check", msgs)
	}

	timedOutRun(t, p, second)

	left, err := p.areaRuns().Messages(ctx, "keeper", 10, true)
	noErr(t, err)

	if open(first[0]) || len(left) != 2 || !open(left[0].ID) || !open(left[1].ID) {
		t.Fatalf("first open %v, queued %+v, want it closed and the other two open", open(first[0]), left)
	}

	// Enough older checks to fill a run's History on their own.
	fileLandChecks(t, p, areabrief.History)

	_, err = p.areaRuns().Say(ctx, "keeper", "user", "why?")
	noErr(t, err)

	item := checkIssue(t, p, tracker.OriginUser, tracker.StateGroomed)
	_, err = p.fileStepAsk(ctx, item, 0, &tracker.StepAsk{Text: "approve", Bind: "before:code", Agent: "keeper"})
	noErr(t, err)
	noErr(t, p.areaRuns().ArmBound(ctx, item, "before:code"))

	if msgs, checks := next(); len(msgs) != 3 || len(checks) != 1 {
		t.Fatalf("run takes %+v, want the user's message, the approval check and one land check", msgs)
	}

	_, err = p.areaRuns().Say(ctx, "keeper", "patrol", bus.TriageBody(item, "t"))
	noErr(t, err)

	if msgs, checks := next(); len(msgs) != 3 || len(checks) != 0 {
		t.Fatalf("run beside a triage takes %+v, want no land check", msgs)
	}
}

func TestCheckStepAskDesign(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed)
	look := &tracker.StepAsk{Text: "look at the page", Bind: "before:review"}

	if err := p.checkStepAsk(ctx, item, tracker.StepPlan, look); err != nil {
		t.Errorf("a look without a design step: %v", err)
	}

	noErr(t, p.tracker.SetShape(ctx, item, &tracker.Shape{Design: tracker.DesignCheck}))

	if err := p.checkStepAsk(ctx, item, tracker.StepPlan, look); !errors.Is(err, area.ErrAreas) {
		t.Errorf("a look with a design step: %v, want a refusal", err)
	}

	if err := p.checkStepAsk(ctx, item, tracker.StepGroom, look); err != nil {
		t.Errorf("a regroom's look: %v, want it kept", err)
	}

	if err := p.checkStepAsk(ctx, item, tracker.StepPlan, &tracker.StepAsk{Text: "ask", Bind: "before:code"}); err != nil {
		t.Errorf("before:code with a design step: %v", err)
	}
}

func TestCarryOutChecks(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded)

	var ids [3]int64

	for k, text := range []string{"read the log", "profile it", "look at the page"} {
		id, err := p.areaRuns().AddItemCheck(ctx, item, 0, "keeper", &tracker.StepAsk{Text: text, Command: "cmd " + text, Dir: "/r",
			Bind: tracker.BindAfterLand})
		noErr(t, err)

		ids[k] = id
	}

	run := area.Run{Area: "keeper", Kind: area.KindMessage, Output: area.Output{Checks: []area.CheckResult{
		{ID: ids[0], Result: area.CheckPassed, Text: "the log is clean"},
		{ID: ids[1], Result: area.CheckFailed, Text: "the profile shows a leak", Title: "Fix the leak", Body: "pprof shows it"},
		{ID: ids[2], Result: area.CheckUser, Text: "no access to the page"},
	}}}

	o := p.carryOut(ctx, &run)
	if len(o.Errors) != 0 || len(o.Checks) != 3 || len(o.Issues) != 1 || len(o.Asks) != 1 {
		t.Fatalf("outcome %+v", o)
	}

	comments, err := p.tracker.Comments(ctx, item)
	noErr(t, err)

	followUp, err := p.tracker.Get(ctx, o.Issues[0])
	noErr(t, err)

	open, err := p.areaRuns().OpenChecksOfItem(ctx, item)
	noErr(t, err)

	asks := openAsks(t, p)

	got := []string{strconv.Itoa(len(comments)), comments[0].Body, followUp.Title, followUp.Origin, strconv.Itoa(len(open)),
		strconv.Itoa(len(asks)), asks[0].Tried, asks[0].Command}
	want := []string{"3", fmt.Sprintf("keeper: Check %d passed: the log is clean", ids[0]), "Fix the leak", tracker.OriginArea + "keeper", "0",
		"1", "no access to the page", ""}

	if !slices.Equal(got, want) {
		t.Errorf("comments, follow-up, open checks and asks %q, want %q", got, want)
	}
}

func TestCarryOutChecksLaterStaysOpen(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded)

	id, err := p.areaRuns().AddItemCheck(ctx, item, 0, "keeper", &tracker.StepAsk{Text: "read the log", Bind: tracker.BindAfterLand})
	noErr(t, err)

	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	run := area.Run{Area: "keeper", Kind: area.KindMessage, Output: area.Output{Checks: []area.CheckResult{
		{ID: id, Result: area.CheckLater, Text: "window still open", At: at},
	}}}

	if o := p.carryOut(ctx, &run); len(o.Errors) != 0 || len(o.Checks) != 0 || len(o.Issues) != 0 || len(o.Asks) != 0 {
		t.Fatalf("outcome %+v, want nothing closed, filed or asked", o)
	}

	open, err := p.areaRuns().OpenChecksOfItem(ctx, item)
	noErr(t, err)

	comments, err := p.tracker.Comments(ctx, item)
	noErr(t, err)

	if len(open) != 1 || len(comments) != 1 || !strings.Contains(comments[0].Body, "later until "+at) {
		t.Errorf("open checks %+v, comments %+v, want the check open and the retry time noted", open, comments)
	}
}

func TestCloseApprovalSkipsOtherCheck(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.runner = &issueflow.Runner{}
	item := checkIssue(t, p, tracker.OriginUser, tracker.StateGroomed)

	id, err := p.areaRuns().AddItemCheck(ctx, item, 0, "keeper", &tracker.StepAsk{Text: "read the log", Bind: "before:code"})
	noErr(t, err)
	noErr(t, p.tracker.AddApprovals(ctx, item, []tracker.Approval{{Bind: "before:code", By: "keeper"}}))
	noErr(t, p.tracker.OpenApproval(ctx, item, "before:code", 1, tracker.StepGroom, id+1, ""))

	run := area.Run{Area: "keeper", Kind: area.KindMessage}
	if p.areaFiler().CloseApproval(ctx, &run, &area.CheckResult{ID: id, Result: area.CheckPassed, Text: "fine"}, &area.Outcome{}) {
		t.Fatal("another check closed as the approval's")
	}

	i, err := p.tracker.Get(ctx, item)
	noErr(t, err)

	if a := i.Approving("before:code"); a == nil || !a.Open {
		t.Fatalf("approval %+v, want it open", a)
	}
}

func TestCloseApprovalFailedKeepsBody(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})
	item := checkIssue(t, p, tracker.OriginUser, tracker.StateGroomed)

	id, err := p.areaRuns().AddItemCheck(ctx, item, 0, "keeper", &tracker.StepAsk{Text: "approve the groom", Bind: "before:code"})
	noErr(t, err)
	noErr(t, p.tracker.AddApprovals(ctx, item, []tracker.Approval{{Bind: "before:code", By: "keeper"}}))
	noErr(t, p.tracker.OpenApproval(ctx, item, "before:code", 1, tracker.StepGroom, id, ""))

	run := area.Run{Area: "keeper", Kind: area.KindMessage}
	res := &area.CheckResult{ID: id, Result: area.CheckFailed, Text: "the list is wrong", Body: "1. drop /a\n2. add /b\n"}
	o := &area.Outcome{}

	if !p.areaFiler().CloseApproval(ctx, &run, res, o) || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v, want the approval's check closed", o)
	}

	comments, err := p.tracker.Comments(ctx, item)
	noErr(t, err)

	want := "keeper: the list is wrong\n\n1. drop /a\n2. add /b"
	if !slices.ContainsFunc(comments, func(c tracker.Comment) bool { return c.Body == want }) {
		t.Errorf("comments %+v, want the rerun one %q", comments, want)
	}
}

func TestCloseApprovalHandsToUser(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		open    *tracker.StepAsk
		command string
	}{
		"a new ask":                 {},
		"the question already open": {open: &tracker.StepAsk{Text: "approve the groom", Bind: "before:code"}},
		"the command already open": {open: &tracker.StepAsk{Text: "run the capture", Command: "make capture", Dir: "/r",
			Bind: "before:code"}, command: "make capture"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, ctx := areaPatrol(t), t.Context()
			p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})
			item := checkIssue(t, p, tracker.OriginUser, tracker.StateGroomed)
			question := tracker.StepAsk{Text: "approve the groom", Bind: "before:code"}

			var before int64

			if c.open != nil {
				var err error

				before, err = p.areaRuns().AddItemAsk(ctx, item, 0, c.open)
				noErr(t, err)
				noErr(t, p.areaRuns().ArmBound(ctx, item, "before:code"))
			}

			id, err := p.areaRuns().AddItemCheck(ctx, item, 0, "keeper", &question)
			noErr(t, err)
			noErr(t, p.tracker.AddApprovals(ctx, item, []tracker.Approval{{Bind: "before:code", By: "keeper"}}))
			noErr(t, p.tracker.OpenApproval(ctx, item, "before:code", 1, tracker.StepGroom, id, ""))

			run := area.Run{Area: "keeper", Kind: area.KindMessage}

			res := &area.CheckResult{ID: id, Result: area.CheckUser, Text: "your call", Command: c.command, Dir: "/r"}
			if !p.areaFiler().CloseApproval(ctx, &run, res, &area.Outcome{}) {
				t.Fatal("the check was not the approval's")
			}

			asks := openAsks(t, p)
			if len(asks) != 1 || c.open != nil && asks[0].ID != before {
				t.Fatalf("asks %+v, want the one the approval waits on", asks)
			}

			i, err := p.tracker.Get(ctx, item)
			noErr(t, err)

			if a := i.Approving("before:code"); a == nil || !a.Handed || a.Ask != asks[0].ID {
				t.Fatalf("approval %+v, want it handed to the user's ask", a)
			}

			noErr(t, p.answerAsk(ctx, fmt.Sprintf("%d %s", asks[0].ID, area.VerdictDone)))

			i, err = p.tracker.Get(ctx, item)
			noErr(t, err)

			if a := i.Approving("before:code"); a == nil || a.Open || a.Answer != issueflow.Approve {
				t.Fatalf("approval %+v, want it approved by the user's answer", a)
			}
		})
	}
}

func TestRepliesToAnsweredChecksAreNotRefused(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded)

	var ids [6]int64

	replies := map[string]area.Reply{}

	for k := range ids {
		id, err := p.areaRuns().AddItemCheck(ctx, item, 0, "keeper",
			&tracker.StepAsk{Text: fmt.Sprintf("look %d", k), Command: fmt.Sprintf("cmd %d", k), Dir: "/r", Bind: tracker.BindAfterLand})
		noErr(t, err)

		ids[k] = id
		replies[strconv.FormatInt(id, 10)] = area.Reply{Verdict: bus.VerdictClosed, Text: "see checks"}
	}

	noErr(t, p.areaRuns().ArmLanded(ctx, item))

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", ids[:])
	noErr(t, err)

	passed, failed, user, later, silent, refused := ids[0], ids[1], ids[2], ids[3], ids[4], ids[5]
	run.Output = area.Output{Replies: replies, Checks: []area.CheckResult{
		{ID: passed, Result: area.CheckPassed, Text: "clean"},
		{ID: failed, Result: area.CheckFailed, Text: "a leak", Title: "Fix the leak", Body: "pprof shows it"},
		{ID: user, Result: area.CheckUser, Text: "no access"},
		{ID: later, Result: area.CheckLater, Text: "window open", At: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)},
		{ID: refused, Result: "maybe", Text: "unsure"},
	}}

	run.Outcome = p.carryOut(ctx, &run)
	if len(run.Outcome.Errors) != 1 {
		t.Fatalf("carried out %+v, want the unknown result refused alone", run.Outcome)
	}

	p.areaMessages().AnswerMessages(ctx, &run)

	notHeld := 0

	for _, e := range run.Outcome.Errors[1:] {
		if strings.Contains(e, bus.ErrNotHeld.Error()) {
			notHeld++
		}
	}

	if len(run.Outcome.Errors) != 3 || notHeld != 2 {
		t.Errorf("errors %q, want the replies to checks %d and %d refused too", run.Outcome.Errors, silent, refused)
	}

	for _, id := range []int64{silent, refused} {
		if !slices.ContainsFunc(run.Outcome.Errors[1:], func(e string) bool { return strings.Contains(e, strconv.FormatInt(id, 10)) }) {
			t.Errorf("errors %q name no refusal of %d", run.Outcome.Errors, id)
		}
	}

	open, err := p.areaRuns().OpenChecksOfItem(ctx, item)
	noErr(t, err)

	got := make([]int64, len(open))
	for i := range open {
		got[i] = open[i].ID
	}

	if want := []int64{later, silent, refused}; !slices.Equal(got, want) {
		t.Errorf("open checks %v, want %v", got, want)
	}
}

func TestCarryOutChecksRefusesAnotherAgentsAndAFailedOneWithNoIssue(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginUser, tracker.StateGroomed)

	id, err := p.areaRuns().AddItemCheck(ctx, item, 0, tracker.RoleSteward, &tracker.StepAsk{Text: "x", Bind: tracker.BindAfterLand})
	noErr(t, err)

	run := area.Run{Area: "keeper", Kind: area.KindMessage, Output: area.Output{Checks: []area.CheckResult{
		{ID: id, Result: area.CheckPassed, Text: "ok"},
		{ID: id, Result: area.CheckFailed, Text: "bad"},
	}}}

	if o := p.carryOut(ctx, &run); len(o.Checks) != 0 || len(o.Errors) != 2 {
		t.Fatalf("outcome %+v, want both refused", o)
	}

	if checks, cerr := p.areaRuns().OpenChecksOfItem(ctx, item); cerr != nil || len(checks) != 1 {
		t.Errorf("checks %+v, %v, want the steward's still open", checks, cerr)
	}
}

func TestArmReloadDropsReplacedChecks(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginUser)

	line := func(name, bind string) tracker.StepAsk {
		return tracker.StepAsk{Text: name, Command: "cmd " + name, Dir: "/r", Bind: bind}
	}
	old := []tracker.StepAsk{line("replaced", tracker.BindAfterReload), line("unmatched", tracker.BindAfterLand)}
	next := []tracker.StepAsk{line("current", tracker.BindAfterReload)}

	for _, asks := range [][]tracker.StepAsk{old, next} {
		noErr(t, p.tracker.PutGroom(ctx, item, tracker.RoleLead,
			&tracker.Groom{Cause: "c", Size: tracker.SizeS, Fix: []tracker.Fix{{Path: "a.go", Change: "edit"}},
				DoneWhen: []tracker.DoneLine{{Text: "works", By: tracker.ByCode}}, StepAsks: asks}))
	}

	for _, a := range append(old, next...) {
		_, err := p.areaRuns().AddItemCheck(ctx, item, 0, tracker.RoleSteward, &a)
		noErr(t, err)
	}

	for _, to := range []tracker.State{tracker.StateWorking, tracker.StateLanded} {
		noErr(t, p.tracker.SetState(ctx, item, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	noErr(t, p.armReload(ctx))

	checks, err := p.areaRuns().OpenChecksOfItem(ctx, item)
	noErr(t, err)

	left := make([]string, 0, len(checks))
	for i := range checks {
		left = append(left, checks[i].Text)
	}

	if !slices.Equal(left, []string{"unmatched", "current"}) {
		t.Errorf("open checks %q, want the replaced one closed", left)
	}
}

func TestQueuedNoticesDoNotStarveRun(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	keeper := &p.cfg.Areas[0]
	notice := func(n int) {
		p.tell(ctx, keeper.Agent, fmt.Sprintf("#%d: svc/api does not deploy to prod, %s", n, flow.NoticeNoRollout), bus.Topic{})
	}

	notice(0)

	noDeep := &area.Area{Agent: keeper.Agent}

	if kind, msgs, err := p.areaRunner().NextRun(ctx, noDeep); err != nil || kind != "" || len(msgs) != 0 {
		t.Fatalf("a lone notice starts a %q run on %+v, %v; want none", kind, msgs, err)
	}

	for n := 1; n < areabrief.History; n++ {
		notice(n)
	}

	asked, err := p.areaRuns().Say(ctx, keeper.Agent, "user", "why?")
	noErr(t, err)

	kind, msgs, err := p.areaRunner().NextRun(ctx, noDeep)
	if err != nil || kind != area.KindMessage || len(msgs) != 1 || msgs[0].ID != asked {
		t.Fatalf("next %q %+v %v; want a message run on %d", kind, msgs, err, asked)
	}

	run, err := p.areaRuns().Start(ctx, keeper.Agent, kind, "h", []int64{asked})
	noErr(t, err)

	prompt, err := p.areaBrief().Prompt(ctx, keeper, &run, msgs)
	noErr(t, err)

	reads, _, _ := strings.Cut(prompt, "Messages to answer:")
	if got := strings.Count(reads, flow.NoticeNoRollout); got != areabrief.History {
		t.Errorf("the brief lists %d notices among the reads, want %d:\n%s", got, areabrief.History, prompt)
	}

	if q := queuedMessages(t, p); len(q) != 0 {
		t.Errorf("still queued after the run took them: %+v", q)
	}
}

func TestPassedCloseOfAnsweredCheckIsSilent(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	item := checkIssue(t, p, tracker.OriginArea+"keeper", tracker.StateGroomed)

	id, err := p.areaRuns().AddItemCheck(ctx, item, 0, "keeper", &tracker.StepAsk{Text: "x", Bind: tracker.BindAfterLand})
	noErr(t, err)

	closing := func(agent, result string) area.Outcome {
		run := area.Run{Area: agent, Kind: area.KindMessage, Output: area.Output{Checks: []area.CheckResult{
			{ID: id, Result: result, Text: "seen", Title: "Fix it", Body: "b"},
		}}}

		return p.carryOut(ctx, &run)
	}

	if o := closing("keeper", area.CheckPassed); len(o.Errors) != 0 || len(o.Checks) != 1 {
		t.Fatalf("first close %+v", o)
	}

	notes, err := p.tracker.Comments(ctx, item)
	noErr(t, err)

	if o := closing("keeper", area.CheckPassed); len(o.Errors) != 0 || len(o.Checks) != 0 {
		t.Errorf("a repeated passed close %+v, want nothing", o)
	}

	if after, cerr := p.tracker.Comments(ctx, item); cerr != nil || len(after) != len(notes) {
		t.Errorf("comments %d after the repeat, %v; want %d", len(after), cerr, len(notes))
	}

	for _, c := range [][2]string{{"keeper", area.CheckFailed}, {"guard", area.CheckPassed}} {
		if o := closing(c[0], c[1]); len(o.Errors) != 1 {
			t.Errorf("%s %s on an answered check %+v, want a refusal", c[0], c[1], o)
		}
	}
}

func TestNextAreaRunSkipsReadOnly(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	insert := func(row *bus.Row) {
		t.Helper()

		row.At, row.Channel, row.Blocks = time.Now().Unix()-60, bus.ChannelRun, bus.TextBlocks("b")

		_, err := bus.Insert(ctx, p.db, row)
		noErr(t, err)
	}
	next := func(agent string) (string, int) {
		t.Helper()

		kind, msgs, err := p.areaRunner().NextRun(ctx, &area.Area{Agent: agent})
		noErr(t, err)

		return kind, len(msgs)
	}

	insert(&bus.Row{Recipient: "quiet", Sender: "keeper", Kind: bus.KindReply, ReplyTo: 1, Expects: bus.ExpectsAck})
	insert(&bus.Row{Recipient: "quiet", Sender: "quiet", Kind: bus.KindReply, ReplyTo: 1, Expects: bus.ExpectsNone})
	insert(&bus.Row{Recipient: "quiet", Sender: "keeper", Expects: bus.ExpectsNone})

	if kind, n := next("quiet"); kind != "" || n != 0 {
		t.Errorf("read-only rows start a %q run on %d messages; want none", kind, n)
	}

	for agent, row := range map[string]*bus.Row{
		"told":     {Sender: bus.SubscriberPatrol, Expects: bus.ExpectsAck},
		"woken":    {Sender: bus.SubAuthor, Expects: bus.ExpectsAck, CauseSubscription: 1},
		"called":   {Sender: bus.JobAuthor(7), Expects: bus.ExpectsAck},
		"answered": {Sender: bus.SubscriberUser, Kind: bus.KindReply, ReplyTo: 1, Expects: bus.ExpectsAnswer},
	} {
		row.Recipient = agent
		insert(row)

		want := area.KindMessage
		if agent == "called" {
			want = area.KindCall
		}

		if kind, n := next(agent); kind != want || n != 1 {
			t.Errorf("%s: a %q run on %d messages; want a %s run on one", agent, kind, n, want)
		}
	}
}

func TestAgentReplyReachesNextBrief(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.cfg.Areas = append(p.cfg.Areas, area.Area{Agent: "guard", Title: "Gate", Scope: area.ScopePatrol})
	keeper, guard := &p.cfg.Areas[0], &p.cfg.Areas[1]

	asked, err := p.areaRuns().Say(ctx, "keeper", "guard", "is the gate fine?")
	noErr(t, err)

	run, err := p.areaRuns().Start(ctx, keeper.Agent, area.KindMessage, "h", []int64{asked})
	noErr(t, err)

	run.Result, run.Output = area.ResAnswer, area.Output{Result: area.ResAnswer, Replies: map[string]area.Reply{
		strconv.FormatInt(asked, 10): {Verdict: bus.VerdictAnswered, Text: "the gate is fine"}}}
	p.areaMessages().AnswerMessages(ctx, &run)
	p.areaMessages().ReadMessages(ctx, &run)
	noErr(t, p.areaRuns().End(ctx, &run))

	reply, err := bus.ReplyOf(ctx, p.db, asked)
	noErr(t, err)

	state := func() string {
		t.Helper()

		var s string
		noErr(t, p.db.QueryRowContext(ctx, `SELECT recipient || ' ' || transport || ' ' || expects FROM delivery WHERE id = ?`, reply).Scan(&s))

		return s
	}

	if got := state(); got != "guard delivered ack" {
		t.Fatalf("reply %d is %q; want delivered to guard as ack", reply, got)
	}

	if kind, msgs, nerr := p.areaRunner().NextRun(ctx, guard); nerr != nil || kind != "" || len(msgs) != 0 {
		t.Fatalf("the reply starts a %q run on %+v, %v; want none", kind, msgs, nerr)
	}

	_, err = p.areaRuns().Say(ctx, "guard", "user", "check the lock")
	noErr(t, err)

	kind, msgs, err := p.areaRunner().NextRun(ctx, guard)
	if err != nil || kind != area.KindMessage || len(msgs) != 1 {
		t.Fatalf("next %q %+v %v; want a message run on the user's message", kind, msgs, err)
	}

	next, err := p.areaRuns().Start(ctx, guard.Agent, kind, "h", []int64{msgs[0].ID})
	noErr(t, err)

	prompt, err := p.areaBrief().Prompt(ctx, guard, &next, msgs)
	noErr(t, err)

	reads, _, _ := strings.Cut(prompt, "Messages to answer:")
	if !strings.Contains(reads, "need no reply") || !strings.Contains(reads, fmt.Sprintf("Q%d keeper, expects ack: the gate is fine", reply)) {
		t.Fatalf("the brief lacks the reply among the reads:\n%s", prompt)
	}

	owed, err := p.areaRuns().Unanswered(ctx, &next)
	noErr(t, err)

	if len(owed) != 1 || owed[0].Message.ID != msgs[0].ID {
		t.Errorf("owed replies %+v; want message %d alone, not the read-only %d", owed, msgs[0].ID, reply)
	}

	next.Result = area.ResAnswer
	p.areaMessages().ReadMessages(ctx, &next)

	if got := state(); got != "guard read ack" {
		t.Errorf("reply %d is %q after the run; want read", reply, got)
	}
}

func refusedMessages(t *testing.T, p *Patrol) []area.Message {
	t.Helper()

	var out []area.Message

	msgs, err := p.areaRuns().Messages(t.Context(), "keeper", 20, false)
	noErr(t, err)

	for i := range msgs {
		if msgs[i].Author == patrolName && strings.HasPrefix(msgs[i].Body, arearun.RefusedPrefix) {
			out = append(out, msgs[i])
		}
	}

	return out
}

func refusedErrors(t *testing.T, p *Patrol) []journal.Event {
	t.Helper()

	events, err := journal.List(t.Context(), p.db, &journal.Query{Kinds: []string{dashboard.EventError}})
	noErr(t, err)

	return events
}

func TestRefusedRunTellsAgent(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindDeep, "h", nil)
	noErr(t, err)

	run.Outcome.Errors = []string{"ask: plan-ref clash"}
	p.areaRunner().TellRefused(ctx, &run)

	got := refusedMessages(t, p)
	if len(got) != 1 || !strings.Contains(got[0].Body, "ask: plan-ref clash") || !strings.Contains(got[0].Body, fmt.Sprintf("#%d", run.ID)) {
		t.Fatalf("messages %+v, want one naming the refusal", got)
	}

	var expects string
	noErr(t, p.db.QueryRowContext(ctx, `SELECT expects FROM delivery WHERE id = ?`, got[0].ID).Scan(&expects))

	if expects != string(bus.ExpectsAnswer) {
		t.Errorf("expects %q, want answer", expects)
	}
}

func TestRefusedFollowUpJournalsError(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.board.SetJournal(p.db)

	id, err := p.areaRuns().SayAnswer(ctx, "keeper", patrolName, arearun.RefusedText(5, []string{"first"}))
	noErr(t, err)

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", []int64{id})
	noErr(t, err)

	run.Outcome.Errors = []string{"first"}
	p.areaRunner().TellRefused(ctx, &run)

	if got := refusedMessages(t, p); len(got) != 1 {
		t.Errorf("%d refusal messages, want only the first: %+v", len(got), got)
	}

	events := refusedErrors(t, p)
	if len(events) != 1 || !strings.Contains(string(events[0].Payload), "area-refused:keeper") {
		t.Errorf("events %+v, want one patrol.error under area-refused:keeper", events)
	}
}

func TestRefusedFollowUpSendsNewRefusal(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		errs   []string
		events int
	}{
		"alone":               {errs: []string{"second"}},
		"beside the repeated": {errs: []string{"first", "second"}, events: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, ctx := areaPatrol(t), t.Context()
			p.board.SetJournal(p.db)

			id, err := p.areaRuns().SayAnswer(ctx, "keeper", patrolName, arearun.RefusedText(5, []string{"first"}))
			noErr(t, err)

			run, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", []int64{id})
			noErr(t, err)

			run.Outcome.Errors = tc.errs
			p.areaRunner().TellRefused(ctx, &run)

			var sent []string

			for _, m := range refusedMessages(t, p) {
				if m.ID != id {
					sent = append(sent, m.Body)
				}
			}

			if len(sent) != 1 || sent[0] != arearun.RefusedText(run.ID, []string{"second"}) {
				t.Errorf("sent %q, want one listing only second", sent)
			}

			events := refusedErrors(t, p)
			if len(events) != tc.events {
				t.Fatalf("events %+v, want %d", events, tc.events)
			}

			for _, e := range events {
				if got := e.Text; !strings.Contains(got, "first") || strings.Contains(got, "second") {
					t.Errorf("patrol.error %s, want only the repeated refusal", got)
				}
			}
		})
	}
}

func filedAsIsMessages(t *testing.T, p *Patrol) []area.Message {
	t.Helper()

	var out []area.Message

	msgs, err := p.areaRuns().Messages(t.Context(), "keeper", 20, false)
	noErr(t, err)

	for i := range msgs {
		if msgs[i].Author == patrolName && strings.HasPrefix(msgs[i].Body, areaout.FiledAsIsPrefix) {
			out = append(out, msgs[i])
		}
	}

	return out
}

func TestAreaAskFiledAsIs(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindDeep, "h", nil)
	noErr(t, err)

	const text = "Сними дерево cmux:\n\nscripts/patrol cmux get tree"

	run.Output.Asks = []area.Ask{{Text: text}}

	var o area.Outcome
	p.areaFiler().FileAsks(ctx, &run, &o)

	if len(o.Errors) != 0 || len(o.Asks) != 1 {
		t.Fatalf("outcome asks %v errors %v, want the ask filed with no error", o.Asks, o.Errors)
	}

	var body string
	noErr(t, p.db.QueryRowContext(ctx, `SELECT blocks ->> '$.text.markdown' FROM delivery WHERE id = ?`, o.Asks[0]).Scan(&body))

	if body != text {
		t.Errorf("filed text %q, want it unchanged", body)
	}

	notes := filedAsIsMessages(t, p)
	if len(notes) != 1 || !strings.Contains(notes[0].Body, fmt.Sprintf("ask %d:", o.Asks[0])) {
		t.Fatalf("notes %+v, want one naming ask %d", notes, o.Asks[0])
	}

	if got := refusedMessages(t, p); len(got) != 0 {
		t.Errorf("refusal messages %+v, want none: the ask is filed", got)
	}

	run.Result = area.ResAnswer
	noErr(t, p.areaRuns().End(ctx, &run))

	next, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", []int64{notes[0].ID})
	noErr(t, err)

	next.Output.Asks = []area.Ask{{Text: "Ещё раз:\n\nscripts/patrol cmux get identify"}}

	var again area.Outcome
	p.areaFiler().FileAsks(ctx, &next, &again)

	if len(again.Errors) != 0 || len(again.Asks) != 1 {
		t.Errorf("the run on the note: asks %v errors %v, want the ask filed", again.Asks, again.Errors)
	}

	if got := filedAsIsMessages(t, p); len(got) != 1 {
		t.Errorf("%d notes, want no second one to a run that took the first", len(got))
	}
}

func TestForemanAskNeedsDir(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	run, err := p.areaRuns().Start(ctx, "foreman", area.KindDeep, "h", nil)
	noErr(t, err)

	run.Output.Asks = []area.Ask{{Text: "Задеплой part", Command: "make deploy"}}

	var o area.Outcome
	p.areaFiler().FileAsks(ctx, &run, &o)

	if len(o.Asks) != 0 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "`dir`") {
		t.Errorf("asks %v errors %v, want the ask refused naming dir", o.Asks, o.Errors)
	}
}

func TestCleanRunSendsNoRefusal(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindDeep, "h", nil)
	noErr(t, err)

	p.areaRunner().TellRefused(ctx, &run)

	if got := refusedMessages(t, p); len(got) != 0 {
		t.Errorf("messages %+v, want none", got)
	}
}

func TestPageFormatIsDesignersLine(t *testing.T) {
	t.Parallel()

	if got, want := pageFormat(), "Main's page as it is: http://ADDR/patrol\n"; got != want {
		t.Errorf("page format %q, want %q", got, want)
	}
}

// tuned is the default tuning after set changed it.
func tuned(set func(*Tuning)) Tuning {
	t := *DefaultTuning()
	set(&t)

	return t
}

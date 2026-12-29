package issueflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/flowtest"
	"patrol/internal/lang"
	"patrol/internal/partflow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/roles"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func TestPromptTailLanguages(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := queuedIssue(t, r, "Tail")
	stub(r).texts = func() flow.Texts { return flow.Texts{Team: "German"} }

	for name, tc := range map[string]struct {
		kind tracker.Kind
		want string
		not  string
	}{
		"part":   {tracker.KindPart, "lines, removed, asks, title, done_when and the saw of page_checks in your session's language", "German"},
		"review": {tracker.KindReview, "findings' text and fix in German", "lines, removed"},
	} {
		var b strings.Builder

		got, err := r.promptTail(t.Context(), &b, &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder}, &tracker.Item{Kind: tc.kind}, "")
		noErr(t, err)

		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.not) || !strings.Contains(got, "session's language") {
			t.Errorf("%s: %q", name, got)
		}
	}

	line := lang.ShellLine(lang.ShellNushell)

	for _, tc := range []struct {
		shell          string
		kind           tracker.Kind
		want, commands int
	}{
		{lang.ShellNushell, tracker.KindPart, 1, 1},
		{lang.ShellNushell, tracker.KindReview, 1, 1},
		{lang.ShellNushell, tracker.KindIssue, 0, 0},
		{lang.ShellZsh, tracker.KindPart, 0, 1},
		{lang.ShellZsh, tracker.KindReview, 0, 1},
	} {
		stub(r).texts = func() flow.Texts { return flow.Texts{Shell: tc.shell} }

		var b strings.Builder

		got, err := r.promptTail(t.Context(), &b, &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder}, &tracker.Item{Kind: tc.kind}, "")
		noErr(t, err)

		if strings.Count(got, line) != tc.want || strings.Count(got, lang.CommandLine()) != tc.commands {
			t.Errorf("%s %v: %q", tc.shell, tc.kind, got)
		}
	}
}

func TestPromptTailUserGuide(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	id := queuedIssue(t, r, "Guide")
	guides := map[string]string{"patrol": "PATROL GUIDE\n", "work": "WORK GUIDE\n", "extra": "EXTRA GUIDE\n"}
	stub(r).texts = func() flow.Texts { return flow.Texts{User: guides} }
	f.folders = map[string]string{root: "patrol", "/extra": "extra"}
	stub(r).reviewer = &fakeReviewer{dir: "/extra/wt"}

	for name, tc := range map[string]struct {
		kind    tracker.Kind
		profile string
		want    string
	}{
		"issue":        {tracker.KindIssue, "", "PATROL GUIDE"},
		"issue extra":  {tracker.KindIssue, "extra", "EXTRA GUIDE"},
		"part":         {tracker.KindPart, "", "WORK GUIDE"},
		"review extra": {tracker.KindReview, "", "EXTRA GUIDE"},
	} {
		stub(r).stepProfile = func(context.Context, *tracker.Item) string { return tc.profile }

		var b strings.Builder

		got, err := r.promptTail(t.Context(), &b, &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder}, &tracker.Item{Kind: tc.kind}, "")
		noErr(t, err)

		if !strings.Contains(got, "Guide for texts to the user:\n"+tc.want) || strings.Count(got, "GUIDE") != 1 {
			t.Errorf("%s: %q", name, got)
		}
	}

	stub(r).texts = func() flow.Texts { return flow.Texts{} }

	var b strings.Builder

	got, err := r.promptTail(t.Context(), &b, &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder}, &tracker.Item{Kind: tracker.KindIssue}, "")
	noErr(t, err)

	if strings.Contains(got, "Guide for texts") {
		t.Errorf("empty guide: %q", got)
	}
}

func TestPromptHasGrants(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := queuedIssue(t, r, "Grants")

	got, err := r.prompt(t.Context(), &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder},
		&tracker.Item{ID: id, Kind: tracker.KindIssue}, "")
	noErr(t, err)

	mustContain(t, "code prompt", got, flowtest.Roles().Brief(flowtest.Roles().For(tracker.RoleCoder, roles.Step)))

	var b strings.Builder

	got, err = r.promptTail(t.Context(), &b, &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder},
		&tracker.Item{ID: id, Kind: tracker.KindPart}, "")
	noErr(t, err)

	mustContain(t, "part prompt", got, flowtest.Roles().Brief(flowtest.Roles().For(tracker.RoleCoder, roles.Step)))
}

func TestCodePromptNamesReadyChecks(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id := queuedIssue(t, r, "Ready checks")
	wt := r.Worktree(id)

	got, err := r.prompt(t.Context(), &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder},
		&tracker.Item{ID: id, Kind: tracker.KindIssue}, "")
	noErr(t, err)

	mustContain(t, "code prompt", got,
		"make -C "+wt+" ui-gen\n",
		"go -C "+wt+"/app test -tags=preview -trimpath -run '^(TESTS)$' ./internal/PKG\n",
		"scripts/patrol checks lint PKGS\n",
		"npm --prefix "+wt+"/ui run test -- FILE…\n",
		"npm --prefix "+wt+"/ui run lint:files -- FILE…\n",
		"npm --prefix "+wt+"/ui run typecheck\n",
		"npm --prefix "+wt+"/ui run format:check\n",
		"git -C "+wt+" status --short\n",
		"Never put the worktree path in a shell variable (`W=…`, `$W`)")

	for line := range strings.Lines(got) {
		if !strings.HasPrefix(line, "  ") {
			continue
		}

		for _, bad := range []string{"-C W", "--prefix W", "$W"} {
			if strings.Contains(line, bad) {
				t.Errorf("command holds %q: %s", bad, line)
			}
		}
	}
}

func TestCodePromptNamesFilesNearTheLineBound(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)
	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead,
		groomed("app/p/listed.go", "app/p/near.go", "app/p/room.go", "app/p/absent.go").Groom))

	wt := r.Worktree(id)
	put(t, filepath.Join(wt, "app", "internal", "linecap", "bounds.json"),
		`{"go":{"unlisted":"split it","move":"move it","bounds":{"p/listed.go":1200}}}`)

	for name, lines := range map[string]int{"listed.go": 1150, "near.go": 901, "room.go": 900} {
		put(t, filepath.Join(wt, "app", "p", name), strings.Repeat("\n", lines))
	}

	got, err := r.codePrompt(ctx, &tracker.Step{Item: id, Step: tracker.StepCode}, wt)
	noErr(t, err)
	mustContain(t, "code prompt", got, "- app/p/listed.go: 1150 lines, bound 1200; move it\n",
		"- app/p/near.go: 901 lines, bound 1000; split it\n")

	if strings.Contains(got, "room.go") || strings.Contains(got, "absent.go") {
		t.Errorf("code prompt names a file with room:\n%s", got)
	}

	put(t, filepath.Join(wt, "app", "internal", "linecap", "bounds.json"), "<<<<<<< ours\n{}\n")

	got, err = r.codePrompt(ctx, &tracker.Step{Item: id, Step: tracker.StepCode}, wt)
	noErr(t, err)
	mustContain(t, "code prompt", got, "app/internal/linecap/bounds.json: invalid character '<'")
}

func TestPlanPromptListsFiledAsks(t *testing.T) {
	t.Parallel()

	const header = "Step asks already filed for this issue; do not return them in `step_asks` again:\n"

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	issue, err := r.t.Get(ctx, id)
	noErr(t, err)

	prompt := func(step string) (string, error) {
		return r.prompt(ctx, &tracker.Step{Item: id, Step: step, Role: tracker.RoleSteward, Round: 1}, &issue, "")
	}
	noBlock := func(name, step string) {
		t.Helper()

		got, perr := prompt(step)
		noErr(t, perr)

		if strings.Contains(got, header) {
			t.Errorf("%s: %s", name, got)
		}
	}

	stub(r).filedAsks = nil

	noBlock("nil source", tracker.StepPlan)

	var asks []tracker.FiledAsk

	stub(r).filedAsks = func(context.Context, int64) ([]tracker.FiledAsk, error) { return asks, nil }

	noBlock("no asks", tracker.StepPlan)

	asks = []tracker.FiledAsk{
		{ID: 3, Recipient: "user", Bind: "before:code", Text: "plug it in", State: "open"},
		{ID: 4, Recipient: "keeper", Bind: tracker.BindAfterLand, Text: "look at the log", State: "passed", Answer: "clean"},
	}

	got, err := prompt(tracker.StepPlan)
	noErr(t, err)
	mustContain(t, "plan prompt", got, header+
		"- ask 3, bound before:code, answered by the user, open: plug it in\n"+
		"- ask 4, bound after:land, answered by agent keeper, passed: look at the log\n  Answer: clean\n")
	noBlock("groom", tracker.StepGroom)

	stub(r).filedAsks = func(context.Context, int64) ([]tracker.FiledAsk, error) { return nil, os.ErrPermission }

	if _, err = prompt(tracker.StepPlan); !errors.Is(err, os.ErrPermission) {
		t.Errorf("source error: %v", err)
	}
}

func TestIssueReviewPromptNamesCoderChecks(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	partRepos(t, r)

	withPart(r, func(d *partflow.Deps) { d.MakeTargets = []string{"vendor"} })

	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	issue, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.createWorktree(ctx, &issue))

	st := &tracker.Step{Item: id, Step: tracker.StepReview, Role: tracker.RoleReviewer, Round: 1}

	got, err := r.prompt(ctx, st, &issue, "")
	noErr(t, err)
	mustContain(t, "issue review prompt", got, reviewChecksLine)

	part := takePart(t, r)
	st = &tracker.Step{Item: part.ID, Step: tracker.StepReview, Role: tracker.RoleReviewer, Round: 1}

	got, err = r.prompt(ctx, st, &part, "")
	noErr(t, err)
	mustContain(t, "part review prompt", got, "among vendor as `", " make T`")

	if strings.Contains(got, reviewChecksLine) {
		t.Errorf("part review prompt: %s", got)
	}
}

func TestIssuePlanPromptNamesTheCurrentBase(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	wt := r.Worktree(id)

	commitLane(t, r, id, "docs/issue.md")

	fork, err := r.laneBase(ctx, wt)
	noErr(t, err)

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	_, err = db.ExecContext(ctx, `INSERT INTO item_doc (item, kind, version, at, actor, body) VALUES (?, ?, 1, 1, 'x', ?)`,
		id, tracker.DocPlan, `{"base":"0ldba5e","cause":"a.go:1"}`)
	noErr(t, err)

	put(t, filepath.Join(root, "docs", "main.md"), "main\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "main edit")

	head, err := proc.Git(ctx, root, "rev-parse", "HEAD")
	noErr(t, err)

	issue, err := r.t.Get(ctx, id)
	noErr(t, err)

	st := &tracker.Step{Item: id, Step: tracker.StepPlan, Role: tracker.RoleArchitect, Round: 2}

	prompt := func(base string) {
		t.Helper()

		got, perr := r.prompt(ctx, st, &issue, "")
		noErr(t, perr)
		mustContain(t, "plan prompt", got, "Base: "+base+". `git -C "+wt+" diff "+base+"`", "Cause: a.go:1")

		if strings.Count(got, "Base:") != 1 || strings.Contains(got, "0ldba5e") {
			t.Errorf("plan prompt names an older base:\n%s", got)
		}
	}

	prompt(fork)
	noErr(t, r.refresh(ctx, id))
	prompt(head)

	changed, err := proc.Git(ctx, wt, "diff", "--name-only", head)
	noErr(t, err)

	if changed != "docs/issue.md" {
		t.Errorf("diff from the base lists %q", changed)
	}
}

func TestIssueReviewPromptNamesPageFormat(t *testing.T) {
	t.Parallel()

	const format = "Main's page as it is: http://ADDR/patrol\n"

	r, _, root := newRunner(t)
	r.pageFormat = format

	moveMain(t, root, designerPrompt, "v1\n")

	id := takeLane(t, r)
	wt := r.Worktree(id)
	st := &tracker.Step{Item: id, Step: tracker.StepReview}

	got, err := r.verifyPrompt(t.Context(), st, wt)
	noErr(t, err)

	if strings.Contains(got, format) {
		t.Errorf("a change that leaves designer.md alone names the page: %s", got)
	}

	put(t, filepath.Join(wt, designerPrompt), "v2\n")

	got, err = r.verifyPrompt(t.Context(), st, wt)
	noErr(t, err)
	mustContain(t, "review prompt", got, format, "ADDR standing for host:port")

	r.pageFormat = ""

	if got, err = r.verifyPrompt(t.Context(), st, wt); err != nil || strings.Contains(got, "ADDR") {
		t.Errorf("no format set, prompt %q (%v)", got, err)
	}
}

func TestIssueReviewPromptListsProposals(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	s := storeOf(t, r)
	root := t.TempDir()
	put(t, filepath.Join(root, "gone.md"), "old\n")

	add := func(issue int64, target proposal.Target, rel, text string, del bool) *proposal.Proposal {
		t.Helper()

		p, err := s.Add(ctx, &proposal.Draft{Issue: issue, Author: "item:7:coder:1", Target: target, Root: root,
			Path: rel, Why: "why", Data: []byte(text), Delete: del, Direct: target == proposal.Plain})
		noErr(t, err)

		return p
	}

	open := add(7, proposal.Plain, "config.yml", "open: 1\n", false)
	waiting := add(7, proposal.Lane, ".claude/a.md", "waiting\n", false)
	applied := add(7, proposal.Plain, "b.md", "applied\n", false)
	_, err := s.Apply(ctx, applied.ID, applied.Base, proposal.Hooks{})
	noErr(t, err)

	deletion := add(7, proposal.Lane, "gone.md", "", true)
	rejected := add(7, proposal.Plain, "rejected.md", "no\n", false)
	_, err = s.Reject(ctx, rejected.ID, "no")
	noErr(t, err)

	superseded := add(7, proposal.Lane, "twice.md", "first\n", false)
	second := add(7, proposal.Lane, "twice.md", "second\n", false)
	other := add(8, proposal.Lane, "other.md", "other\n", false)

	got, err := r.proposalsPrompt(ctx, 7, "")
	noErr(t, err)

	for p, want := range map[*proposal.Proposal]string{
		open: "open: 1\n", waiting: "waiting\n", applied: "applied\n", second: "second\n",
	} {
		stored, gerr := s.Get(ctx, p.ID)
		noErr(t, gerr)

		file := filepath.Join(r.ItemDir(7), "proposals", fmt.Sprintf("%d-%s", p.ID, filepath.Base(p.Path)))
		mustContain(t, "proposals", got, fmt.Sprintf("- proposal %d, %s, %s: %s\n", p.ID, stored.State, p.Display(), file))

		data, rerr := os.ReadFile(file)
		noErr(t, rerr)

		if string(data) != want {
			t.Errorf("%s holds %q, want %q", file, data, want)
		}
	}

	mustContain(t, "proposals", got, fmt.Sprintf("- proposal %d, waiting, gone.md: deletes the target\n", deletion.ID))

	for _, p := range []*proposal.Proposal{rejected, superseded, other} {
		if strings.Contains(got, fmt.Sprintf("proposal %d,", p.ID)) {
			t.Errorf("lists proposal %d: %s", p.ID, got)
		}
	}

	files, err := os.ReadDir(filepath.Join(r.ItemDir(7), "proposals"))
	noErr(t, err)

	if len(files) != 4 {
		t.Errorf("copies: %v", files)
	}

	if strings.Contains(got, "worktree") {
		t.Errorf("a list with no worktree compares: %s", got)
	}

	wt := t.TempDir()
	put(t, filepath.Join(wt, ".claude", "a.md"), "waiting\n")
	put(t, filepath.Join(wt, "twice.md"), "other\n")
	put(t, filepath.Join(wt, "kept.md"), "kept\n")
	put(t, filepath.Join(wt, "applied.md"), "x\n")

	put(t, filepath.Join(root, "kept.md"), "old\n")

	missing := add(7, proposal.Lane, "new.md", "new\n", false)
	kept := add(7, proposal.Lane, "kept.md", "", true)

	prompt, err := r.verifyPrompt(ctx, &tracker.Step{Item: 7, Step: tracker.StepReview}, wt)
	noErr(t, err)

	copyOf := func(p *proposal.Proposal) string {
		return filepath.Join(r.ItemDir(7), "proposals", fmt.Sprintf("%d-%s", p.ID, filepath.Base(p.Path)))
	}
	line := func(p *proposal.Proposal, rest string) string {
		return fmt.Sprintf("- proposal %d, ", p.ID) + rest + "\n"
	}

	mustContain(t, "review prompt", prompt,
		line(waiting, "waiting, .claude/a.md: "+copyOf(waiting)+"; the worktree file holds these bytes"),
		line(second, "waiting, twice.md: "+copyOf(second)+"; the worktree file differs: `git diff --no-index -- "+copyOf(second)+" "+
			filepath.Join(wt, "twice.md")+"`"),
		line(missing, "waiting, new.md: "+copyOf(missing)+"; the worktree lacks the file, so the copy is the whole difference"),
		line(deletion, "waiting, gone.md: deletes the target; the worktree lacks the file, as proposed"),
		line(kept, "waiting, kept.md: deletes the target; the worktree still holds the file: "+filepath.Join(wt, "kept.md")))

	for _, p := range []*proposal.Proposal{open, applied} {
		if strings.Contains(prompt, fmt.Sprintf("proposal %d, ", p.ID)) && strings.Contains(prompt, copyOf(p)+";") {
			t.Errorf("proposal %d carries a comparison: %s", p.ID, prompt)
		}
	}
}

func TestGroomAndPlanPromptsListProposals(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	issue, err := r.t.Get(ctx, id)
	noErr(t, err)

	_, err = storeOf(t, r).Add(ctx, &proposal.Draft{Issue: id, Author: "item:7:coder:1", Target: proposal.Lane,
		Root: t.TempDir(), Path: ".claude/a.md", Why: "why", Data: []byte("new\n")})
	noErr(t, err)

	list, err := r.proposalsPrompt(ctx, id, "")
	noErr(t, err)
	mustContain(t, "list", list, ".claude/a.md")

	for name, st := range map[string]tracker.Step{
		"groom": {Step: tracker.StepGroom, Role: tracker.RoleLead},
		"amend": {Step: tracker.StepGroom, Role: tracker.RoleLead, Attempt: 1},
		"plan":  {Step: tracker.StepPlan, Role: tracker.RoleArchitect},
	} {
		st.Item, st.Round = id, 1

		got, perr := r.prompt(ctx, &st, &issue, "")
		noErr(t, perr)
		mustContain(t, name+" prompt", got, list)
	}
}

func TestProseLineOnlyWhereTheReviewChecksProse(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	for kind, want := range map[tracker.Kind]bool{tracker.KindIssue: true, tracker.KindPart: true, tracker.KindReview: false} {
		if got := r.ProseLine(kind, tracker.StepReview); strings.Contains(got, engine.ProseRules) != want {
			t.Errorf("%s review: %q", kind, got)
		}
	}

	if got := r.ProseLine(tracker.KindIssue, tracker.StepCode); got != "" {
		t.Errorf("code: %q", got)
	}
}

func TestDocsLineOnlyOnIssueSteps(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	for _, step := range []string{tracker.StepPlan, tracker.StepCode, tracker.StepReview} {
		got := r.docsLine(tracker.KindIssue, step)
		for _, d := range agents.Docs() {
			if !strings.Contains(got, filepath.Join(r.paths.Root, agents.DocPath(d))) {
				t.Errorf("issue %s lacks %s: %q", step, d, got)
			}
		}
	}

	for kind, step := range map[tracker.Kind]string{
		tracker.KindIssue: tracker.StepChecks, tracker.KindPart: tracker.StepCode, tracker.KindReview: tracker.StepReview,
	} {
		if got := r.docsLine(kind, step); got != "" {
			t.Errorf("%s %s: %q", kind, step, got)
		}
	}
}

func laneWithChange(t *testing.T) (r *Runner, id int64) {
	t.Helper()

	r, _, _ = newRunner(t)
	stub(r).preview = func(context.Context, string, bool) (string, error) { return "Preview: http://x/patrol\n", nil }
	id = 7

	noErr(t, r.createWorktree(t.Context(), &tracker.Item{ID: id}))

	wt := r.Worktree(id)
	put(t, filepath.Join(wt, "committed.txt"), "a\n")
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "change")
	put(t, filepath.Join(wt, "fresh.txt"), "b\n")

	return r, id
}

func TestDesignPromptListsLaneChanges(t *testing.T) {
	t.Parallel()

	r, id := laneWithChange(t)

	got, err := r.extra(t.Context(), id, tracker.StepDesign)
	noErr(t, err)

	for _, want := range []string{
		"Preview: http://x/patrol", r.Worktree(id), "committed.txt |", "?? fresh.txt", "git -C " + r.Worktree(id) + " diff",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("design extra lacks %q: %s", want, got)
		}
	}
}

func TestAmendPromptListsNews(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	step := steppedClock(r)

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	ask := func() int64 {
		t.Helper()

		a, aerr := r.t.AskUser(ctx, &tracker.Ask{Item: id, Question: "which?", Options: []tracker.Option{
			{Key: "go", Label: "Go", Action: tracker.ActRework},
		}})
		noErr(t, aerr)

		return a
	}
	work := func() {
		t.Helper()
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}
	answerAsk := func(askID int64, text string) {
		t.Helper()

		_, aerr := r.t.Answer(ctx, askID, "go", text)
		noErr(t, aerr)
	}
	retryGroom := func(actor, text string) {
		t.Helper()
		noErr(t, r.t.Retry(ctx, id, actor, tracker.StepGroom, text, 0))
	}

	answerAsk(ask(), "old answer")
	comment(t, r, id, tracker.AuthorUser, "old comment", 0)
	retryGroom(tracker.RoleSteward, "served retry")

	card, err := r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
	noErr(t, err)

	out := groomed("docs/a.md")
	out.Groom.StepAsks = []tracker.StepAsk{
		{Text: "still open line", Bind: tracker.BindAfterLand},
		{Text: "closed line", Bind: tracker.BindAfterLand},
	}
	stub(r).stepAsks = func(context.Context, int64) ([]tracker.StepAsk, error) { return out.Groom.StepAsks[:1:1], nil }

	_, err = r.t.EndStep(ctx, card.ID, &tracker.End{Result: tracker.ResGroomed, Output: *out})
	noErr(t, err)

	noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, out.Groom))

	step()
	work()

	amend := &tracker.Step{Item: id, Step: tracker.StepGroom, Role: tracker.RoleLead, Attempt: 1, Round: 1}
	prompt := func() string {
		t.Helper()

		issue, gerr := r.t.Get(ctx, id)
		noErr(t, gerr)

		got, perr := r.prompt(ctx, amend, &issue, "")
		noErr(t, perr)

		head, _, _ := strings.Cut(got, "Write report, findings")

		return head
	}

	const none = "No `retry groom`, answer or comment is newer than the card.\n"

	mustContain(t, "amend prompt without news", prompt(), none)

	answerAsk(ask(), "new answer")
	work()
	answerAsk(ask(), "")
	work()
	ask()
	noErr(t, r.t.CloseAsks(ctx, id))
	work()
	retryGroom(tracker.RoleSteward, "steward retry text")
	retryGroom(tracker.AuthorUser, "user retry text")
	retryGroom(tracker.RoleSteward, "")
	comment(t, r, id, tracker.AuthorUser, "user comment", 0)
	comment(t, r, id, tracker.RoleSteward, "steward comment", 0)
	comment(t, r, id, tracker.RoleSteward, "Rerunning groom.", 0)
	comment(t, r, id, tracker.RolePatrol, "patrol comment", 0)

	got := prompt()
	mustContain(t, "amend prompt", got,
		"- `retry groom` by steward: steward retry text\n- `retry groom` by user: user retry text\n- `retry groom` by steward\n",
		"(go): new answer\n", " by user: user comment\n", " by steward: steward comment\n", "still open line")

	for _, once := range []string{"steward retry text", "user retry text", "- answer to ask "} {
		if n := strings.Count(got, once); n != 1 {
			t.Errorf("%q listed %d times: %s", once, n, got)
		}
	}

	for _, not := range []string{"old answer", "old comment", "served retry", "patrol comment", "Rerunning groom.", "closed line", none} {
		if strings.Contains(got, not) {
			t.Errorf("amend prompt holds %q: %s", not, got)
		}
	}
}

func TestMockupPromptHasNoLaneChanges(t *testing.T) {
	t.Parallel()

	r, id := laneWithChange(t)

	got, err := r.extra(t.Context(), id, tracker.StepMockup)
	noErr(t, err)

	if strings.Contains(got, "committed.txt") || strings.Contains(got, r.Worktree(id)) {
		t.Errorf("mockup extra has the lane block: %s", got)
	}
}

func TestLanePromptEmptyLane(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	noErr(t, r.createWorktree(t.Context(), &tracker.Item{ID: 8}))

	if got := r.lanePrompt(t.Context(), r.Worktree(8)); got != "" {
		t.Errorf("lanePrompt = %q, want empty", got)
	}
}

func TestMovedFilesGuards(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	root := t.TempDir()
	put(t, filepath.Join(root, "live.yml"), "v1\n")

	issue := &tracker.Item{ID: 7, Kind: tracker.KindIssue}

	if moved, err := (&Runner{}).movedFiles(ctx, issue); err != nil || moved != nil {
		t.Errorf("without proposals: %v, %v", moved, err)
	}

	_, err := storeOf(t, r).Add(ctx, &proposal.Draft{Issue: 7, Author: "item:7:coder:1", Target: proposal.Plain,
		Root: root, Path: "live.yml", Why: "why", Data: []byte("v2\n")})
	noErr(t, err)

	if moved, merr := r.movedFiles(ctx, &tracker.Item{ID: 7, Kind: tracker.KindPart}); merr != nil || moved != nil {
		t.Errorf("a part: %v, %v", moved, merr)
	}

	if moved, merr := r.movedFiles(ctx, issue); merr != nil || moved != nil {
		t.Errorf("an unmoved file: %v, %v", moved, merr)
	}

	noErr(t, os.Remove(filepath.Join(root, "live.yml")))
	noErr(t, os.Mkdir(filepath.Join(root, "live.yml"), 0o755))

	if moved, merr := r.movedFiles(ctx, issue); merr != nil || len(moved) != 1 {
		t.Errorf("a live file that is no regular file: %v, %v, want one moved", moved, merr)
	}
}

func TestIssueReviewPromptNamesGoneTestsAndSkips(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	moveMain(t, root, "app/p/a_test.go", "package p\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n\nfunc TestB(t *testing.T) {}\n\n"+
		"func TestMoves(t *testing.T) { t.Skip(\"old\") }\n")

	id := takeLane(t, r)
	wt := r.Worktree(id)
	st := &tracker.Step{Item: id, Step: tracker.StepReview}

	got, err := r.verifyPrompt(t.Context(), st, wt)
	noErr(t, err)

	if strings.Contains(got, "Go test") || strings.Contains(got, "t.Skip") {
		t.Errorf("no test file changed, the prompt speaks of tests: %s", got)
	}

	put(t, filepath.Join(wt, "app", "p", "a_test.go"), "package p\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { t.Skip(\"later\") }\n\n"+
		"func TestMoves(t *testing.T) { t.Skip(\"old\") }\n")
	put(t, filepath.Join(wt, "app", "p", "b_test.go"), "package p\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {}\n")

	got, err = r.verifyPrompt(t.Context(), st, wt)
	noErr(t, err)
	mustContain(t, "review prompt", got, "app/p: TestB", "New t.Skip in the change:", `app/p/a_test.go:5: func TestA(t *testing.T) { t.Skip("later") }`)

	if strings.Contains(got, "TestMoves\n") || strings.Contains(got, "app/p: TestA") || strings.Contains(got, "t.Skip(\"old\")") {
		t.Errorf("a kept test or an old skip is named:\n%s", got)
	}

	put(t, filepath.Join(wt, "app", "p", "a_test.go"), "package p\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n\nfunc TestB(t *testing.T) {}\n\n"+
		"func TestMoves(t *testing.T) { t.Skip(\"old\") }\n")

	got, err = r.verifyPrompt(t.Context(), st, wt)
	noErr(t, err)
	mustContain(t, "review prompt", got, "No Go test name is gone")
}

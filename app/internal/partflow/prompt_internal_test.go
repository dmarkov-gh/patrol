package partflow

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/devkube"
	"patrol/internal/flowtest"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// patrolBin is the patrol binary r's step prompts name.
func patrolBin(r *rig) string { return filepath.Join(r.Root, "bin", "patrol") }

func setMakeTargets(r *rig, targets []string) { r.with(func(d *Deps) { d.MakeTargets = targets }) }

func setAfterReview(r *rig, targets []string) { r.with(func(d *Deps) { d.MakeAfterReview = targets }) }

func checkPartSession(t *testing.T, s *session.Session, wt string) {
	t.Helper()

	if s.Kind != session.KindStep || s.Cwd != wt || s.Repo != partRepo || s.Task != "T-1" || s.Branch != "T-1-api" {
		t.Errorf("coder session %+v, want a step in the part's worktree", s)
	}
}

func TestPartCoderPrompt(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	setMakeTargets(r, []string{"vendor"})
	r.St.OnInstructions = func(_ context.Context, agent string, i *tracker.Item) string {
		return "Instructions for " + agent + " " + i.Repo + ": keep it small."
	}
	f.Answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})

	i := filePart(t, r, "api", tracker.SizeS)
	r.Ticks(t, 3)

	prompts := f.Prompts[tracker.RoleCoder]
	if len(prompts) == 0 {
		t.Fatalf("no coder ran: %v", f.Ran)
	}

	wt := r.f.Dir(&i)
	p := prompts[0]

	for _, want := range []string{"Part #" + strconv.FormatInt(i.ID, 10) + " of task T-1, code step", "worktree `" + wt + "`",
		"branch `T-1-api`", patrolBin(r) + " make T", "refused bare: vendor",
		"add the api file", "api exists", "Instructions for coder " + partRepo, "StructuredOutput"} {
		mustContain(t, "coder prompt", p, want)
	}

	if strings.Contains(p, "{{") || strings.Contains(p, "HQ") {
		t.Errorf("coder prompt keeps a placeholder or a planner: %s", p)
	}

	drafts := filepath.Join(r.Paths.Work, "tasks", "T-1", "proposed-"+strconv.FormatInt(i.ID, 10))
	mustContain(t, "coder prompt", p, drafts+"/<file>")

	if strings.Contains(p, "issues/proposed-") {
		t.Errorf("coder prompt names an issue drafts dir: %s", p)
	}

	checkPartSession(t, &f.Launched[slices.Index(f.Ran, tracker.RoleCoder)], wt)
}

func TestPartPromptsNameRepoTargets(t *testing.T) {
	t.Parallel()

	r, f := newRig(t)
	partRepos(t, r)

	setMakeTargets(r, []string{"vendor"})
	r.with(func(d *Deps) {
		d.MakeOutputs = map[string][]string{"vendor": {"go.mod", "go.sum"}, "gen": {"api.pb.go"}}
		d.MakeFixes = []string{"tidy"}
	})

	r.st.repoTargets = func(repo string) []string {
		if repo == partRepo {
			return []string{"check"}
		}

		return nil
	}
	f.Answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add api", Report: "done"})

	filePart(t, r, "api", tracker.SizeS)
	r.Ticks(t, 3)

	if len(f.Prompts[tracker.RoleCoder]) == 0 {
		t.Fatalf("no coder ran: %v", f.Ran)
	}

	mustContain(t, "coder prompt", f.Prompts[tracker.RoleCoder][0], "refused bare: vendor",
		"`repositories."+partRepo+".make.targets`, refused bare here: check",
		"gen: api.pb.go; vendor: go.mod, go.sum", "`tasks.make.fixes`: tidy")
}

func TestPartPlanPromptNamesTheBase(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.f.Dir(&i)
	plan := &tracker.Step{Step: tracker.StepPlan}
	review := &tracker.Step{Step: tracker.StepReview}

	for _, commit := range []bool{false, true} {
		if commit {
			put(t, filepath.Join(wt, "api.txt"), "api\n")
			flowtest.Git(t, wt, "add", "api.txt")
			flowtest.Git(t, wt, "commit", "-q", "-m", "Add api")
		}

		base, err := OriginBase(ctx, wt)
		noErr(t, err)

		code, err := r.f.StepText(ctx, &tracker.Step{Step: tracker.StepCode}, &i)
		noErr(t, err)
		mustContain(t, "code prompt", code, "Base: "+base+".")

		got, err := r.f.StepText(ctx, plan, &i)
		noErr(t, err)
		mustContain(t, "plan prompt", got, "Worktree: "+wt, "Base: "+base+".", patrolBin(r)+" ask sage 'QUESTION'",
			patrolBin(r)+" repos-sync REPO", patrolBin(r)+" repos show REPO")

		again, err := r.f.StepText(ctx, review, &i)
		noErr(t, err)
		mustContain(t, "review prompt", again, patrolBin(r)+" repos show REPO")

		// The first line names the step.
		_, body, _ := strings.Cut(got, "\n")
		head, _, _ := strings.Cut(body, "\n")

		if _, rest, _ := strings.Cut(again, "\n"); !strings.HasPrefix(rest, head+"\n") {
			t.Errorf("review prompt %q does not start with the plan's %q", rest, head)
		}
	}
}

func TestPartReviewPromptNamesMake(t *testing.T) {
	t.Parallel()

	r := newPart(t)
	partRepos(t, r)
	ctx := t.Context()

	i := takePart(t, r)
	wt := r.f.Dir(&i)
	plan := &tracker.Step{Step: tracker.StepPlan}
	review := &tracker.Step{Step: tracker.StepReview}

	bare, err := r.f.StepText(ctx, review, &i)
	noErr(t, err)

	if strings.Contains(bare, "make T") || strings.Contains(bare, "Skip ") {
		t.Errorf("a repo with no targets: review prompt names make: %s", bare)
	}

	setMakeTargets(r, []string{"vendor"})
	setAfterReview(r, []string{"e2e"})
	r.st.repoTargets = func(repo string) []string {
		if repo == i.Repo {
			return []string{"check"}
		}

		return nil
	}

	got, err := r.f.StepText(ctx, review, &i)
	noErr(t, err)
	mustContain(t, "review prompt", got, "among vendor, check as `"+patrolBin(r)+" make T`", "Skip e2e:")

	got, err = r.f.StepText(ctx, plan, &i)
	noErr(t, err)

	if strings.Contains(got, "make T") || strings.Contains(got, "Skip ") {
		t.Errorf("plan prompt names make: %s", got)
	}

	_, tree, err := r.f.State(ctx, &i)
	noErr(t, err)
	endPartStep(t, r, i.ID, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})

	got, err = r.f.StepText(ctx, review, &i)
	noErr(t, err)
	mustContain(t, "review prompt on passed checks", got, "run no make target")

	if strings.Contains(got, "make T") || strings.Contains(got, "Skip ") {
		t.Errorf("review prompt on passed checks names make: %s", got)
	}

	put(t, filepath.Join(wt, "api.txt"), "api\n")
	flowtest.Git(t, wt, "add", "api.txt")
	flowtest.Git(t, wt, "commit", "-q", "-m", "Add api")

	got, err = r.f.StepText(ctx, review, &i)
	noErr(t, err)
	mustContain(t, "review prompt after a new commit", got, "among vendor, check as `"+patrolBin(r)+" make T`")
}

func TestDevkubePromptLiteralWorktreePlainCalls(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	part := devkubePart(t, r, "api")
	wt := r.f.Dir(&part)

	prompt, err := r.f.DevkubePrompt(t.Context(), &part, wt)
	noErr(t, err)

	bin := patrolBin(r)
	wantPrompt(t, prompt,
		"`"+bin+" devkube up "+wt+"`", "`"+bin+" devkube deploy "+wt+" [--vars]`", "`"+bin+" devkube wait "+wt+" [SVC]`",
		"`"+bin+" devkube logs "+wt+" SVC", "`"+bin+" devkube forward "+wt+" SVC", "`"+bin+" devkube sql "+wt+" DEPLOY 'SELECT",
		"`"+bin+" devkube sql "+wt+" DEPLOY 'INSERT|UPDATE|DELETE …' --write",
		"Run each command plain", "no `cd`, shell variable, `$(…)`, pipe, redirect or `;`/`&&` chain", "`--write --file FILE`")

	for _, bad := range []string{"W being", " W ", "devkube up W"} {
		if strings.Contains(prompt, bad) {
			t.Errorf("prompt holds the placeholder %q:\n%s", bad, prompt)
		}
	}
}

// Configured stage queries are listed with their args; with none the prompt says nothing of them.
func TestDevkubePromptListsQueries(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	part := devkubePart(t, r, "api")
	wt := r.f.Dir(&part)

	plain, err := r.f.DevkubePrompt(t.Context(), &part, wt)
	noErr(t, err)

	if strings.Contains(plain, "devkube query") {
		t.Errorf("no queries configured, yet the prompt lists some:\n%s", plain)
	}

	down := r.f.DevDown
	r.with(func(d *Deps) {
		d.Devkube = &devkube.Config{Queries: map[string]devkube.Query{"fields": {Service: "svc", Args: []string{"system", "action"},
			SQL: "SELECT '{system}', '{action}'"}}}
	})
	r.f.DevDown = down

	listed, err := r.f.DevkubePrompt(t.Context(), &part, wt)
	noErr(t, err)
	wantPrompt(t, listed, "`"+patrolBin(r)+" devkube query fields system action`")
}

// The prompt names the skill and, only when the file exists, its site half, by absolute path.
func TestDevkubePromptNamesSkillPaths(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	part := devkubePart(t, r, "api")
	wt := r.f.Dir(&part)

	skill := filepath.Join(r.Root, ".claude", "skills", "devkube", "SKILL.md")
	site := filepath.Join(r.Root, "local", "claude", "plugin", "skills", "devkube", "SKILL.md")

	prompt, err := r.f.DevkubePrompt(t.Context(), &part, wt)
	noErr(t, err)
	wantPrompt(t, prompt, skill, "no Skill tool")

	if strings.Contains(prompt, site) {
		t.Errorf("the prompt names a site half that is not there:\n%s", prompt)
	}

	put(t, site, "# site\n")

	prompt, err = r.f.DevkubePrompt(t.Context(), &part, wt)
	noErr(t, err)
	wantPrompt(t, prompt, skill, site)
}

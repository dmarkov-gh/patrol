package issueflow

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

var update = flag.Bool("update", false, "rewrite testdata/prompts")

var shaRe = regexp.MustCompile(`\b[0-9a-f]{40}\b`)

// stepRole is the role tracker's registry runs step with.
func stepRole(t *testing.T, step string) string {
	t.Helper()

	for _, s := range tracker.Reg().Steps {
		if s.Key == step {
			return s.Role
		}
	}

	t.Fatalf("step %s: not in the registry", step)

	return ""
}

// wantStepPrompts renders each step's first prompt on item and compares it with its golden.
func wantStepPrompts(t *testing.T, r *Runner, root string, item *tracker.Item, steps ...string) {
	t.Helper()

	ctx := t.Context()

	for _, step := range steps {
		st := &tracker.Step{Item: item.ID, Step: step, Role: stepRole(t, step), Round: 1}

		got, err := r.prompt(ctx, st, item, "")
		noErr(t, err)

		wantGolden(t, goldenPath(st.Role, item.Kind, step), normalized(root, got))
	}
}

func TestStepPromptGolden(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	partRepos(t, r)

	ctx := t.Context()
	id := queuedIssue(t, r, "typo")

	issue, err := r.t.Get(ctx, id)
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
	noErr(t, r.Take(ctx, &issue))

	issue, err = r.t.Get(ctx, id)
	noErr(t, err)

	wantStepPrompts(t, r, root, &issue, tracker.StepGroom, tracker.StepPlan, tracker.StepMockup,
		tracker.StepReview, tracker.StepDesign)

	part := takePart(t, r)
	wantStepPrompts(t, r, root, &part, tracker.StepPlan, tracker.StepReview, tracker.StepTest, tracker.StepDraft)

	nit := contract.Finding{Severity: contract.SeverityNit, Path: "api.txt", Line: 1, Text: "a short name",
		Fix: "rename it, or leave it if the rule exception is accepted"}

	answerRework(t, r, part.ID, "Fix these findings:\n- "+contract.Lines([]contract.Finding{nit})[0], nit)
	wantStepPrompts(t, r, root, &part, tracker.StepCode)

	answerRework(t, r, issue.ID, "say it shorter")
	noErr(t, r.t.ResumeSlot(ctx, issue.ID))
	wantStepPrompts(t, r, root, &issue, tracker.StepCode)
}

// answerRework ends a done code step of the item, then answers an ask with Rework and the picked findings.
func answerRework(t *testing.T, r *Runner, id int64, text string, fixed ...contract.Finding) {
	t.Helper()

	endStep(t, r, id, tracker.StepCode, tracker.RoleCoder, &tracker.End{Result: tracker.ResDone})

	ask, err := r.t.AskUser(t.Context(), &tracker.Ask{Item: id, Question: "ship?",
		Options: []tracker.Option{{Key: "Rework", Label: "rework", Action: tracker.ActReply}}})
	noErr(t, err)
	_, err = r.t.AnswerPicked(t.Context(), ask, "Rework", text, fixed, nil)
	noErr(t, err)
}

// wantReviewPrompts compares the prompts a review run through its comment rule and one answer launched with their goldens.
func wantReviewPrompts(t *testing.T, r *Runner, f *fakeSessions) {
	t.Helper()

	for role, steps := range map[string][]string{
		tracker.RoleReviewer: {tracker.StepReview, tracker.StepRefute, tracker.StepAnswer},
		tracker.RoleEditor:   {tracker.StepEdit, tracker.StepAnswerEdit},
	} {
		ps := f.prompts[role]
		if len(ps) != len(steps) {
			t.Fatalf("%s ran %d steps, want %v", role, len(ps), steps)
		}

		for k, step := range steps {
			wantGolden(t, goldenPath(role, tracker.KindReview, step), normalized(r.paths.Root, ps[k]))
		}
	}
}

func goldenPath(role string, kind tracker.Kind, step string) string {
	return filepath.Join("testdata", "prompts", role+"."+string(kind)+"-"+step+".txt")
}

// normalized is prompt with the test's temp dirs as ROOT and full SHAs as SHA.
func normalized(root, prompt string) string {
	return shaRe.ReplaceAllString(strings.ReplaceAll(prompt, filepath.Dir(root), "ROOT"), "SHA")
}

// wantGolden compares got with the golden file at path, rewriting it under -update.
func wantGolden(t *testing.T, path, got string) {
	t.Helper()

	if *update {
		noErr(t, os.MkdirAll(filepath.Dir(path), 0o750))
		noErr(t, os.WriteFile(path, []byte(got), 0o600))

		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("%s: %v; rerun with -update", path, err)

		return
	}

	if got != string(want) {
		t.Errorf("%s: the prompt changed; review it and rerun with -update:\n%s", path, got)
	}
}

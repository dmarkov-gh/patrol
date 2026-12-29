package engine

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/lang"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

// ProseRules is the root-relative file of the prose rules the coder follows and the review checks.
const ProseRules = ".claude/rules/prose.md"

// ItemPrompt is what a part or review step's agent reads first: its flow's step text, the instructions and the tail.
func (r *Engine) ItemPrompt(ctx context.Context, st *tracker.Step, i *tracker.Item, extra string) (string, error) {
	text, err := r.Handler(i.Kind).StepText(ctx, st, i)
	if err != nil {
		return "", err
	}

	var b strings.Builder

	b.WriteString(text + r.InstructionBlock(ctx, st, i))

	return r.PromptTail(ctx, &b, st, i, r.ReviewLine(i.Kind, st.Step, nil)+r.ProseLine(i.Kind, st.Step)+extra)
}

// ReviewLine names a review step's mode and its checks but the waived ones, "" for any other step.
func (r *Engine) ReviewLine(kind tracker.Kind, step string, waived []string) string {
	mode, ok := ReviewMode(kind, step)
	if !ok {
		return ""
	}

	return contract.Line(mode, waived...) + "\n"
}

// ProseLine names the prose rules file to a review step that checks prose, "" for any other step.
func (r *Engine) ProseLine(kind tracker.Kind, step string) string {
	if mode, ok := ReviewMode(kind, step); ok && (mode == contract.ModeIssue || mode == contract.ModePart) {
		return "Prose rules: " + filepath.Join(r.paths.Root, ProseRules) + "\n"
	}

	return ""
}

// PromptTail adds head (the review mode, prose and docs lines and the step's extra), the result language, a non-issue
// step's shell line, the user guide and the brief.
func (r *Engine) PromptTail(ctx context.Context, b *strings.Builder, st *tracker.Step, i *tracker.Item, head string,
) (string, error) {
	kind := i.Kind

	b.WriteString(head)

	switch {
	case kind == tracker.KindReview && st.Role == tracker.RoleEditor:
		b.WriteString("Write report in your session's language; texts in the language named above; every other field in English.\n")
	case kind == tracker.KindReview:
		fmt.Fprintf(b, "Write report in your session's language; the findings' text and fix in %s, as comments the MR's author "+
			"reads; every other field in English.\n", r.WorkTexts().Team)
	case st.Step == tracker.StepDraft:
		b.WriteString("Write report and gaps in your session's language.\n")
	default:
		b.WriteString("Write report, findings, changed_note, lines, removed, asks, title, done_when and the saw of page_checks in your " +
			"session's language, and the text of step_asks; subject and every other field in English.\n")
	}

	// An issue step gets the lines from its SessionStart hook.
	if kind != tracker.KindIssue {
		b.WriteString(lang.ShellLine(r.WorkTexts().Shell) + lang.CommandLine())
	}

	if guide := r.steps.Texts().User[r.guideProfile(ctx, i)]; guide != "" {
		b.WriteString("\nGuide for texts to the user:\n" + guide)
	}

	tb := r.sessions.Models().Roles()

	b.WriteString("\n" + tb.Brief(tb.For(st.Role, roles.Step)))

	brief, key, err := r.t.KeyedBrief(ctx, st.Item, BriefRole(st))
	if err != nil {
		return "", err
	}

	if serr := r.t.SetBrief(ctx, st.ID, key); serr != nil {
		r.Errorf(ctx, "runner-brief", serr, "%s #%d: %v", tracker.LeaderOf(kind), i.ID, serr)
	}

	b.WriteString("\n" + brief + "\n\nAnswer with the JSON the schema names.")

	return b.String(), nil
}

// guideProfile is the profile the item's step session runs on.
func (r *Engine) guideProfile(ctx context.Context, i *tracker.Item) string {
	if i.Kind != tracker.KindIssue {
		return r.sessions.FolderProfile(r.Checkout(i.Kind).Cwd(i))
	}

	if p := r.steps.StepProfile(ctx, i); p != "" {
		return p
	}

	return r.sessions.FolderProfile(r.paths.Root)
}

// InstructionBlock is the instructions whose target the step reads.
func (r *Engine) InstructionBlock(ctx context.Context, st *tracker.Step, i *tracker.Item) string {
	if block := r.asks.Instructions(ctx, BriefRole(st), st.Step, i); block != "" {
		return "\n" + block
	}

	return ""
}

// WorkTexts are the team texts, English where no language is set.
func (r *Engine) WorkTexts() flow.Texts {
	got := r.steps.Texts()
	got.Team = cmp.Or(got.Team, lang.English)

	return got
}

// BriefRole is the role whose brief the step reads: a groom reads the lead's.
func BriefRole(st *tracker.Step) string {
	if st.Step == tracker.StepGroom {
		return tracker.RoleLead
	}

	return st.Role
}

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

const (
	TextNeedsYou = "This change needs your decision."
	TextUnasked  = "The review found removals nobody asked for:"
	textRemoves  = "The change takes out:"
	TextOther    = "Not landing on my own because:"
	TextDecide   = "Land merges it into main, Rework sends it back with your comment, Drop discards it."
	// TextDecideUnchecked closes a final ask put before the full checks.
	TextDecideUnchecked = "Land runs the full checks and merges it into main once they pass, " +
		"Rework sends it back with your comment, Drop discards it."
	// TextConfigCard says a final ask's land leaves the proposed config.yml to the user.
	TextConfigCard = "A card with the config.yml settings stays after the land; only you apply it."
	TextReport     = "The last step reports:"
	textCap        = "Continue goes on and counts the rounds anew; Skip to Land stops review and design, checks still run, " +
		"and the findings go to a new issue."
	TextStands = "Blockers still standing:"
	TextDemo   = "The page after the change:"

	textCIAccess = "CI failed on a job token refusal the coder cannot fix."

	TextForeignDone = "The branch is pushed to an origin off GitLab; patrol tracks nothing there and the rest is yours. " +
		"Tap Done once it is merged. While a pending design amends this part, Done is hidden until that design is approved or dropped."
)

// ReasonTexts are the reason lines, keyed by the flow's reason kind.
func ReasonTexts() map[string]string {
	return map[string]string{
		flow.ReasonProtected: "Protected files changed:",
		flow.ReasonRisky:     "Policy files changed (gate, store, sandbox, worker, scripts, land and review rules):",
		flow.ReasonLandTap:   "This issue was set to land only on your approval.",
		flow.ReasonMockup:    "The mockup needs your approval.",
		flow.ReasonReload:    "The lead marked this change as needing patrol reloaded: the reload toggle on Land starts on.",
		flow.ReasonUnmet:     "Done-when lines not met:",
		flow.ReasonUnasked:   TextUnasked,
		flow.ReasonRemoved:   textRemoves,
		flow.ReasonPlain:     "Files outside git, written with the land (see Files):",
		flow.ReasonDropped:   "Files you approved are gone from the change or differ now:",
		flow.ReasonAccepted:  "Skipped to Land by an accept: review and design no longer run, any findings went to a new issue. Accepted by:",
		flow.ReasonFeatureOn: "New features that start on, as they are core or needed by a core feature or one patrol already has:",
		flow.ReasonGateReplay: "Gate verdicts on recent Bash calls, the worktree's build against the running one. " +
			"Write and Edit verdicts and the Edit deny rules are not compared, so empty lists are a hint, not proof:",
		flow.ReasonDefaults: "Default values in effect change, or were not compared (key: now → after the land):",
	}
}

// Ask puts the decision's question to the user, tail its last paragraphs, "" for none.
func (r *Engine) Ask(ctx context.Context, in *flow.Input, d *flow.Decision, tail string) error {
	q := Question(in, d)

	var findings []contract.Finding

	switch d.Ask.Kind {
	case flow.AskShip, flow.AskThreads:
		q, findings, _ = r.parts.Question(ctx, in, d)
	case flow.AskCap:
		q = capQuestion(d)
	case flow.AskDone:
		q = flow.Lead(TextForeignDone)
	case flow.AskCI:
		q = ciQuestion(in, d)
	case flow.AskFinal:
		if len(d.Notes) > 0 && slices.ContainsFunc(d.Ask.Options, func(o tracker.Option) bool { return o.Action == tracker.ActReply }) {
			bare := *d
			bare.Notes = nil
			q, findings = Question(in, &bare), d.Notes
		}
	}

	if tail != "" {
		q += "\n\n" + tail
	}

	ask := &tracker.Ask{Item: in.Item.ID, Step: d.Ask.Step, Question: q, Options: d.Ask.Options, Findings: findings}

	if in.Item.Kind == tracker.KindIssue && d.Ask.Kind == flow.AskFinal {
		var err error
		if ask.Land, err = json.Marshal(flow.ScopeOf(in, d.Ask.Reasons)); err != nil {
			return fmt.Errorf("land scope of #%d: %w", in.Item.ID, err)
		}
	}

	_, err := r.t.AskUser(ctx, ask)

	return err
}

// capQuestion names the capped check, its round count and the blockers that still stand.
func capQuestion(d *flow.Decision) string {
	var b strings.Builder

	b.WriteString(d.Reason + ".\n\n" + flow.Lead(textCap))

	if len(d.Dispute) > 0 {
		b.WriteString("\n\n" + flow.Template(TextStands))
	}

	for _, line := range contract.Lines(d.Dispute) {
		b.WriteString("\n- " + line)
	}

	return b.String()
}

// ciQuestion names the job token refusal of the ask's ci step, the project to open and the setting to change there.
func ciQuestion(in *flow.Input, d *flow.Decision) string {
	var access string

	for k := range in.Steps {
		if in.Steps[k].ID == d.Ask.Step {
			access = in.Steps[k].Output.Access
		}
	}

	line, url, _ := strings.Cut(access, "\n")
	_, rest, _ := strings.Cut(line, " not allowed from ")
	from, project, _ := strings.Cut(strings.TrimSuffix(rest, "."), " to project ")

	if url != "" {
		project = strings.TrimSuffix(strings.TrimSuffix(url, "/"), ".git") + " (" + project + ")"
	}

	return flow.Lead(textCIAccess) + "\n\n```\n" + line + "\n```\n\n" +
		flow.Template("Refused project:") + " " + project + "\n\n" +
		flow.Template("In it open Settings, CI/CD, Job token permissions and add to the allowlist:") + " " + from + "\n\n" +
		flow.Template("Retry makes patrol rerun the failed jobs.")
}

// Question is an ask's text: a final ask waiting for a tap leads with the decision, a plain one with the report.
func Question(in *flow.Input, d *flow.Decision) string {
	var b strings.Builder

	if in.Item.Kind == tracker.KindReview && (d.Ask.Kind == flow.AskPick || d.Ask.Kind == flow.AskApproved) {
		b.WriteString(flow.Lead(fmt.Sprintf("Review round %d.", in.Item.Attempt)) + "\n\n")
	}

	unchecked := d.Ask.Kind == flow.AskFinal && flow.PassedChecks(in) == nil

	if d.Ask.Kind == flow.AskFinal && len(d.Ask.Reasons) > 0 {
		decide := TextDecide
		if unchecked {
			decide = TextDecideUnchecked
		}

		b.WriteString(reasonBlock(d.Ask.Reasons, decide) + configLine(in, d) + "\n\n" + flow.Template(TextReport) + "\n\n")
		writeReport(&b, in, d)

		return b.String()
	}

	writeReport(&b, in, d)

	for _, r := range []flow.Reason{
		{Kind: flow.ReasonUnasked, Items: flow.UnaskedOf(in)},
		{Kind: flow.ReasonRemoved, Items: flow.RemovedOf(in)},
	} {
		if len(r.Items) > 0 {
			b.WriteString("\n\n")
			writeItems(&b, flow.Template(ReasonTexts()[r.Kind]), r.Items)
		}
	}

	b.WriteString(configLine(in, d))

	if unchecked {
		b.WriteString("\n\n" + flow.Template(TextDecideUnchecked))
	}

	return b.String()
}

// configLine is the paragraph on the config.yml card a land of the ask leaves, "" for none.
func configLine(in *flow.Input, d *flow.Decision) string {
	if d.Ask.Kind != flow.AskFinal || !in.ConfigCard {
		return ""
	}

	return "\n\n" + flow.Template(TextConfigCard)
}

func writeReport(b *strings.Builder, in *flow.Input, d *flow.Decision) {
	b.WriteString(askHead(in, d))

	for i := range d.Notes {
		b.WriteString("\n- " + listItem(d.Notes[i].Text))
	}
}

// listItem indents the continuation lines of a multi-line list item, so a fenced block in it stays inside the item.
func listItem(s string) string { return strings.ReplaceAll(s, "\n", "\n  ") }

// writeItems is a heading with one line per item beneath it.
func writeItems(b *strings.Builder, heading string, items []string) {
	b.WriteString(heading)

	for _, it := range items {
		b.WriteString("\n- " + it)
	}
}

// reasonBlock is a final ask's lead line, the reviewer's removals, the coder's, the other reasons, then the options.
func reasonBlock(reasons []flow.Reason, decide string) string {
	var b strings.Builder

	b.WriteString(flow.Lead(TextNeedsYou))

	var other []flow.Reason

	for _, kind := range []string{flow.ReasonUnasked, flow.ReasonRemoved} {
		for _, r := range reasons {
			if r.Kind == kind {
				b.WriteString("\n\n")
				writeItems(&b, flow.Template(ReasonTexts()[kind]), r.Items)
			}
		}
	}

	for _, r := range reasons {
		if r.Kind != flow.ReasonUnasked && r.Kind != flow.ReasonRemoved {
			other = append(other, r)
		}
	}

	if len(other) > 0 {
		b.WriteString("\n\n" + flow.Template(TextOther))

		for _, r := range other {
			b.WriteString("\n- " + flow.Template(ReasonTexts()[r.Kind]))

			for _, it := range r.Items {
				b.WriteString("\n  - " + it)
			}
		}
	}

	b.WriteString("\n\n" + flow.Template(decide))

	return b.String()
}

// askHead is the report of the step the ask follows, a groom's with its asks.
func askHead(in *flow.Input, d *flow.Decision) string {
	if g := in.Groom; g != nil && g.ID == d.Ask.Step {
		if head := StepHead(g); head != "" {
			return head
		}
	}

	for k := range in.Steps {
		if s := &in.Steps[k]; s.ID == d.Ask.Step {
			if head := StepHead(s); head != "" {
				return head
			}
		}
	}

	return d.Ask.Kind
}

// StepHead is a step's report with its groom's asks beneath it.
func StepHead(s *tracker.Step) string {
	if s.Output.Groom == nil || len(s.Output.Groom.Asks) == 0 {
		return s.Output.Report
	}

	var b strings.Builder

	b.WriteString(s.Output.Report)

	for _, a := range s.Output.Groom.Asks {
		b.WriteString("\n- " + listItem(a))
	}

	return b.String()
}

// asksUser says a step result puts its report to the user as a question.
func asksUser(result string, unsure bool) bool {
	return result == tracker.ResQuestion || result == tracker.ResWontfix && unsure
}

// CheckQuestions joins the refusals of the texts a step's answer puts to the user: the question rule for a groom's
// asks, its split parts' included, and a question or unsure wontfix report, its batch's other issues' included, the ask
// rule for a user action's text.
func CheckQuestions(end *tracker.End) error {
	var errs []error

	question := func(what, text string) {
		if err := contract.CheckQuestion(text); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
		}
	}

	out := &end.Output

	if out.Groom != nil {
		for _, a := range out.Groom.Asks {
			question("asks", a)
		}
	}

	for k := range out.Parts {
		if p := &out.Parts[k]; p.Groom != nil {
			for _, a := range p.Groom.Asks {
				question(fmt.Sprintf("asks of part %q", p.Title), a)
			}
		}
	}

	if asksUser(end.Result, out.Unsure) {
		question("report", out.Report)
	}

	for k := range out.Others {
		if o := &out.Others[k]; asksUser(o.Result, o.Unsure) {
			question(fmt.Sprintf("report of #%d in others", o.Issue), o.Report)
		}
	}

	if out.UserAction != nil {
		if err := contract.CheckAskText(out.UserAction.Text); err != nil {
			errs = append(errs, fmt.Errorf("user_action.text: %w", err))
		}
	}

	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("questions refused: %w", err)
	}

	return nil
}

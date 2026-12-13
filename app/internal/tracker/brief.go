package tracker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
)

type brief struct {
	strings.Builder

	s     *Store
	role  string
	item  *Item
	steps []Step
}

type briefPart func(context.Context, *brief) error

// briefParts are what a role reads beyond the item itself; nil for an unknown role.
func briefParts(role string) []briefPart {
	switch role {
	case RoleSteward:
		return []briefPart{briefUploads, briefIntake, briefComments, briefAnswers}
	case RoleLead:
		return []briefPart{briefUploads, briefIntake, briefGroom, briefHandoffs, briefPlan, briefOverlap, briefComments, briefAnswers,
			briefBounds, briefPairs, briefNewTable, briefNewFeature}
	case RoleArchitect:
		return []briefPart{briefUploads, briefGroom, briefHandoffs, briefDepMockups, briefSpec, briefPlan, briefOverlap, briefComments,
			briefAnswers, briefPairs, briefNewTable, briefNewFeature}
	case RoleCoder:
		return []briefPart{briefUploads, briefGroom, briefHandoffs, briefDepMockups, briefSpec, briefPlan, briefFindings, briefShoulds,
			briefOutside, briefChecks, briefTest, briefComments, briefAnswers}
	case RoleReviewer:
		return []briefPart{briefGroom, briefHandoffs, briefSpec, briefPlan, briefCode, briefCodeAnswer, briefChecks, briefTest, briefComments,
			briefAnswers, briefAccepted}
	case RoleTester:
		return []briefPart{briefSpec, briefPlan, briefCode, briefComments, briefAnswers}
	case RoleEditor:
		return []briefPart{briefSpec, briefComments, briefAnswers}
	case RoleDesigner:
		return []briefPart{briefUploads, briefGroom, briefHandoffs, briefDesignChecks, briefDepMockups, briefMockups, briefFindings,
			briefComments, briefAnswers, briefAccepted}
	}

	return nil
}

func (b *brief) linef(format string, args ...any) { fmt.Fprintf(b, format+"\n", args...) }

func (b *brief) list(title string, items []string) {
	if len(items) == 0 {
		return
	}

	b.linef("%s:", title)

	for _, it := range items {
		b.linef("- %s", it)
	}
}

// head writes the item's title line, body, filer and, for the roles that plan by it, its shape.
func (b *brief) head(role string) {
	i := b.item

	b.linef("#%d %s (%s, %s, from %s)", i.ID, i.Title, i.Category, i.State, i.From())

	if i.Body != "" {
		b.linef("%s", i.Body)
	}

	if i.FiledBy != 0 && i.Parent == 0 {
		b.linef("Filed by the %s of #%d.", i.FiledStep, i.FiledBy)
	}

	if i.Size != "" && !slices.Contains([]string{RoleCoder, RoleEditor, RoleTester}, role) {
		b.linef("size %s · plan %t · review %s×%d · design %s · land %s", i.Size, i.Shape.Plan, i.Shape.Review, i.Shape.Rounds,
			i.Shape.Design, i.Shape.Land)
	}
}

// Brief is the item as one role needs it, with nothing repeated.
func (s *Store) Brief(ctx context.Context, id int64, role string) (string, error) {
	parts := briefParts(role)
	if parts == nil {
		return "", invalid("role %q", role)
	}

	i, err := s.Get(ctx, id)
	if err != nil {
		return "", err
	}

	steps, err := s.Steps(ctx, id, 0)
	if err != nil {
		return "", err
	}

	b := &brief{s: s, role: role, item: &i, steps: steps}
	b.head(role)

	for _, part := range parts {
		err = part(ctx, b)
		if err != nil {
			return "", err
		}
	}

	return strings.TrimRight(b.String(), "\n"), nil
}

func fixLines(fixes []Fix) []string {
	out := make([]string, 0, len(fixes))
	for _, f := range fixes {
		out = append(out, f.Path+": "+f.Change)
	}

	return out
}

func testLines(tests []contract.Test) []string {
	out := make([]string, 0, len(tests))
	for _, t := range tests {
		out = append(out, t.Name+": "+t.Covers)
	}

	return out
}

func briefGroom(ctx context.Context, b *brief) error {
	var g Groom

	err := b.s.LatestInto(ctx, b.item.ID, DocGroom, &g)
	if errors.Is(err, ErrNoDoc) {
		return nil
	}

	if err != nil {
		return err
	}

	b.linef("cause: %s", g.Cause)
	b.list("fix", fixLines(g.Fix))
	b.list("done when", g.DoneWhen)
	b.list("signatures", g.Signatures)
	b.list("tests", testLines(g.Tests))
	b.list("not doing", g.NotDoing)

	if g.UIMajor {
		b.linef("ui_major: true")
	}

	if g.MockupOnly {
		b.linef("mockup_only: true")
	}

	deps, err := b.s.KeptDeps(ctx, b.item.ID, g.Deps, nil)
	if err != nil {
		return err
	}

	if len(deps) > 0 {
		b.linef("deps: %v", deps)
	}

	if b.role != RoleDesigner && g.Staffing != nil && len(g.Staffing.Experts) > 0 {
		b.linef("experts to ask on their topic: %s", strings.Join(g.Staffing.Experts, ", "))
	}

	return nil
}

// briefHandoffs lists the newest handoff of each role, in the order their steps come, up to and including the brief's own.
func briefHandoffs(_ context.Context, b *brief) error {
	for _, role := range []string{RoleLead, RoleArchitect, RoleCoder, RoleReviewer, RoleDesigner} {
		for k := range slices.Backward(b.steps) {
			st := &b.steps[k]
			if st.Role != role || st.Ended == 0 || st.Output.Handoff == nil {
				continue
			}

			h := st.Output.Handoff
			b.list(role+" handoff, reads", h.Reads)
			b.list(role+" handoff, decisions", h.Decisions)

			if h.State != "" {
				b.linef("%s handoff, state: %s", role, h.State)
			}

			b.list(role+" handoff, left", h.Left)

			break
		}

		if role == b.role {
			break
		}
	}

	return nil
}

// briefBounds are what the staffing is clamped to.
func briefBounds(_ context.Context, b *brief) error {
	var out []string

	for _, role := range []string{RoleArchitect, RoleCoder, RoleReviewer} {
		if bd, ok := b.s.bounds[role]; ok && bd != (Bound{}) {
			out = append(out, role+" "+bd.String())
		}
	}

	if len(out) > 0 {
		b.linef("staffing bounds: %s", strings.Join(out, " · "))
	}

	return nil
}

// briefSpec is a part's spec from the task's design.
func briefSpec(ctx context.Context, b *brief) error {
	var p PartSpec

	err := b.s.LatestInto(ctx, b.item.ID, DocSpec, &p)
	if errors.Is(err, ErrNoDoc) {
		return nil
	}

	if err != nil {
		return err
	}

	b.linef("task %s, repo %s, branch %s", b.item.Task, b.item.Repo, b.item.Branch)
	b.list("items", p.Items)
	b.list("done when", p.DoneWhen)

	return nil
}

func briefPlan(ctx context.Context, b *brief) error {
	var p Plan

	err := b.s.LatestInto(ctx, b.item.ID, DocPlan, &p)
	if errors.Is(err, ErrNoDoc) {
		return nil
	}

	if err != nil {
		return err
	}

	b.linef("plan:\n%s", strings.TrimSpace(p.Markdown()))

	return nil
}

func briefDesignChecks(ctx context.Context, b *brief) error {
	var p Plan

	err := b.s.LatestInto(ctx, b.item.ID, DocPlan, &p)
	if errors.Is(err, ErrNoDoc) {
		return nil
	}

	if err != nil {
		return err
	}

	b.list("checks of the page", p.DesignChecks)

	return nil
}

// findingsSince is the ID of the last code step before the newest review or design step, 0 when none.
func findingsSince(steps []Step) int64 {
	newest := lastOf(steps, StepReview, StepDesign)
	if newest == nil {
		return 0
	}

	var code int64

	for k := range steps {
		if steps[k].Step == StepCode && steps[k].ID < newest.ID {
			code = steps[k].ID
		}
	}

	return code
}

// briefedRounds are the newest review and design rounds with findings since the code step before the newest of them.
func briefedRounds(steps []Step) []*Step {
	code := findingsSince(steps)

	var rounds []*Step

	for _, step := range []string{StepReview, StepDesign} {
		if c := lastOf(steps, step); c != nil && c.ID > code && c.Result == ResFindings {
			rounds = append(rounds, c)
		}
	}

	return rounds
}

// BriefedBlockers are the blockers the coder's brief lists to fix.
func BriefedBlockers(steps []Step) []contract.Finding {
	rounds := briefedRounds(steps)
	out := make([]contract.Finding, 0, len(rounds))

	for _, c := range rounds {
		out = append(out, contract.Only(c.Output.Findings, contract.SeverityBlocker)...)
	}

	return out
}

// briefFindings lists the blockers only of the newest review and design round, since the code step before it.
func briefFindings(_ context.Context, b *brief) error {
	for _, c := range briefedRounds(b.steps) {
		blockers := contract.Only(c.Output.Findings, contract.SeverityBlocker)
		b.list(fmt.Sprintf("%s round %d blockers to fix", c.Step, c.Round), contract.Lines(blockers))
	}

	return nil
}

// briefShoulds lists an issue's shoulds of the newest review and design round, in briefFindings' window.
func briefShoulds(_ context.Context, b *brief) error {
	if b.item.Kind != KindIssue {
		return nil
	}

	for _, c := range briefedRounds(b.steps) {
		shoulds := contract.Only(c.Output.Findings, contract.SeverityShould)
		b.list(fmt.Sprintf("%s round %d shoulds to fix", c.Step, c.Round), contract.Lines(shoulds))
	}

	return nil
}

// briefOutside lists the files outside the plan that the newest ended step, a done code step, left changed.
func briefOutside(_ context.Context, b *brief) error {
	for k := range slices.Backward(b.steps) {
		st := &b.steps[k]
		if st.Ended == 0 {
			continue
		}

		if st.Step == StepCode && st.Result == ResDone {
			b.list("files outside the plan from your last code round; revert each, or ask your leader to have the plan name it",
				contract.PlanOnly(st.Output.Findings))
		}

		break
	}

	return nil
}

// lastDoneCode is the newest done code step, which a later blocked one does not hide; nil when none.
func lastDoneCode(steps []Step) *Step {
	for k := range slices.Backward(steps) {
		if steps[k].Step == StepCode && steps[k].Result == ResDone {
			return &steps[k]
		}
	}

	return nil
}

func briefCode(_ context.Context, b *brief) error {
	st := lastDoneCode(b.steps)
	if st == nil {
		return nil
	}

	if st.Output.Subject != "" {
		b.linef("last done code step's subject: %s", st.Output.Subject)
	}

	b.list("last done code step's lines", st.Output.Lines)

	return nil
}

func briefCodeAnswer(_ context.Context, b *brief) error {
	st := lastDoneCode(b.steps)
	if st == nil {
		return nil
	}

	if st.Output.Report != "" {
		b.linef("last done code step's report (the coder's own answer):\n%s", st.Output.Report)
	}

	b.list("done-when lines the coder says are unmet (the coder's own answer)", st.Output.Unmet)
	b.list("done-when lines the coder leaves to the design step (the coder's own answer)", st.Output.DesignLines)

	return nil
}

// briefChecks is the newest checks round; one that did not pass is dropped once a later review or design gave a verdict.
func briefChecks(_ context.Context, b *brief) error {
	c := lastOf(b.steps, StepChecks)
	if c == nil || c.Result != ResPassed && judgedAfter(b.steps, c.ID) {
		return nil
	}

	if c.Output.Quick {
		b.linef("quick checks (lint and types only, not a full pass): %s", c.Result)
	} else {
		b.linef("checks: %s", c.Result)
	}

	if c.Result == ResFailed && c.Output.Report != "" {
		b.linef("%s", c.Output.Report)
	}

	if c.Result != ResPassed && c.Output.Log != "" {
		b.linef("%s", c.Output.Log)
	}

	return nil
}

// judgedAfter says a review or design round after the step id ended clean or with findings.
func judgedAfter(steps []Step, id int64) bool {
	return slices.ContainsFunc(steps, func(s Step) bool {
		return s.ID > id && (s.Step == StepReview || s.Step == StepDesign) && (s.Result == ResClean || s.Result == ResFindings)
	})
}

// briefTest is the newest ended test step's result, report and the checks that did not pass.
func briefTest(_ context.Context, b *brief) error {
	d := lastOf(b.steps, StepTest)
	if d == nil {
		return nil
	}

	b.linef("test: %s", d.Result)

	if d.Result == ResSkipped {
		return nil
	}

	if d.Output.Report != "" {
		b.linef("%s", d.Output.Report)
	}

	var failing []string

	for _, c := range d.Output.Checks {
		if c.Verdict != "" && !strings.HasPrefix(strings.ToLower(c.Verdict), "pass") {
			failing = append(failing, fmt.Sprintf("%s: sent %s, got %s (%s)", c.Check, c.Sent, c.Got, c.Verdict))
		}
	}

	b.list("test checks that did not pass", failing)

	return nil
}

// briefUploads lists the files the user attached, to read with the Read tool.
func briefUploads(ctx context.Context, b *brief) error {
	arts, err := b.s.Artifacts(ctx, b.item.ID)
	if err != nil {
		return err
	}

	var paths []string

	for _, a := range arts {
		if a.Step == 0 && (a.Kind == ArtShot || a.Kind == ArtDoc) {
			paths = append(paths, a.Path)
		}
	}

	b.list("user files", paths)

	return nil
}

// briefMockups lists the last mockup round's shots, approved only once its ask was answered so.
func briefMockups(ctx context.Context, b *brief) error {
	paths, approved, err := b.mockup(ctx, b.item.ID)
	if err != nil {
		return err
	}

	title := "last mockup, not approved"
	if approved {
		title = "approved mockup"
	}

	b.list(title, paths)

	return nil
}

// briefDepMockups lists, for each dep of the latest groom, the shots of its last mockup round once that round's ask was approved.
func briefDepMockups(ctx context.Context, b *brief) error {
	var g Groom

	err := b.s.LatestInto(ctx, b.item.ID, DocGroom, &g)
	if errors.Is(err, ErrNoDoc) {
		return nil
	}

	if err != nil {
		return err
	}

	for _, dep := range g.Deps {
		paths, approved, merr := b.mockup(ctx, dep)
		if merr != nil {
			return merr
		}

		if approved {
			b.list(fmt.Sprintf("approved mockup of #%d", dep), paths)
		}
	}

	return nil
}

// DesignMockup says the designer's brief lists a mockup: the item's own round or an approved one of a dep of its groom.
func (s *Store) DesignMockup(ctx context.Context, id int64) (bool, error) {
	b := &brief{s: s}

	paths, _, err := b.mockup(ctx, id)
	if err != nil || len(paths) > 0 {
		return len(paths) > 0, err
	}

	var g Groom

	err = s.LatestInto(ctx, id, DocGroom, &g)
	if errors.Is(err, ErrNoDoc) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	for _, dep := range g.Deps {
		paths, approved, merr := b.mockup(ctx, dep)
		if merr != nil {
			return false, merr
		}

		if approved && len(paths) > 0 {
			return true, nil
		}
	}

	return false, nil
}

// mockup is the item's last mockup round's shots and whether its ask was approved.
func (b *brief) mockup(ctx context.Context, item int64) (paths []string, approved bool, err error) {
	arts, err := b.s.Artifacts(ctx, item)
	if err != nil {
		return nil, false, err
	}

	var last int64

	for _, a := range arts {
		if a.Kind == ArtMockup {
			last = max(last, a.Step)
		}
	}

	for _, a := range arts {
		if a.Kind == ArtMockup && a.Step == last {
			paths = append(paths, a.Path)
		}
	}

	if last == 0 {
		return nil, false, nil
	}

	approved, err = b.approved(ctx, item, last)

	return paths, approved, err
}

func (b *brief) approved(ctx context.Context, item, step int64) (bool, error) {
	asks, err := b.s.Asks(ctx, item)
	if err != nil {
		return false, err
	}

	for k := range asks {
		a := &asks[k]
		if a.Step != step || a.Answered == 0 {
			continue
		}

		for _, o := range a.Options {
			if o.Key == a.AnswerKey && o.Action == ActApprove {
				return true, nil
			}
		}
	}

	return false, nil
}

// briefIntake is what the steward's triage and the lead's sending back said of a new item.
func briefIntake(ctx context.Context, b *brief) error {
	var lines []string

	filed, err := b.s.Filed(ctx, b.item.ID)
	if err != nil {
		return err
	}

	if filed.Ref != "" {
		lines = append(lines, "plan ref: "+filed.Ref)
	}

	deps, err := b.s.KeptDeps(ctx, b.item.ID, filed.Deps, nil)
	if err != nil {
		return err
	}

	if len(deps) > 0 {
		refs := make([]string, 0, len(deps))
		for _, d := range deps {
			refs = append(refs, fmt.Sprintf("#%d", d))
		}

		lines = append(lines, "filed deps: "+strings.Join(refs, " "))
	}

	for k := range b.steps {
		st := &b.steps[k]
		if st.Attempt == 0 && (st.Step == StepTriage || st.Result == ResBack) && st.Output.Report != "" {
			lines = append(lines, fmt.Sprintf("%s %s: %s", st.Step, st.Result, st.Output.Report))
		}
	}

	b.list("intake", lines)

	return nil
}

func briefComments(ctx context.Context, b *brief) error {
	cs, err := b.s.Comments(ctx, b.item.ID)
	if err != nil {
		return err
	}

	lines := make([]string, 0, len(cs))
	for _, c := range cs {
		who := c.By()
		if tag := c.Tag(); tag != "" {
			who += " " + tag
		}

		lines = append(lines, who+": "+c.Body)
	}

	b.list("conversation", lines)

	return nil
}

func newestLand(asks []Ask) *Ask {
	var land *Ask

	for k := range asks {
		a := &asks[k]
		if a.Answered != 0 && (land == nil || a.Answered > land.Answered) &&
			slices.ContainsFunc(a.Options, func(o Option) bool { return o.Key == a.AnswerKey && o.Action == ActLand }) {
			land = a
		}
	}

	return land
}

// briefAccepted lists what the user left as is: the notes the newest answered Land came after, the findings taken at Ship.
func briefAccepted(ctx context.Context, b *brief) error {
	asks, err := b.s.Asks(ctx, b.item.ID)
	if err != nil {
		return err
	}

	shipped, err := b.s.AcceptedFindings(ctx, b.item.ID)
	if err != nil {
		return err
	}

	b.list("accepted by the user at Ship; not blockers", contract.Lines(shipped))

	land := newestLand(asks)
	if land == nil {
		return nil
	}

	var lines []string

	earlier := slices.DeleteFunc(slices.Clone(b.steps), func(s Step) bool { return s.Ended == 0 || s.Ended > land.Answered })

	for _, kind := range []string{StepReview, StepDesign} {
		if c := lastOf(earlier, kind); c != nil {
			lines = append(lines, contract.Lines(contract.Only(c.Output.Findings, contract.SeverityShould, contract.SeverityNit))...)
		}
	}

	b.list("left as is by the user's Land; not blockers", lines)

	return nil
}

func briefAnswers(ctx context.Context, b *brief) error {
	asks, err := b.s.Asks(ctx, b.item.ID)
	if err != nil {
		return err
	}

	var lines []string

	for k := range asks {
		if a := &asks[k]; a.Answered != 0 && a.AnswerKey != AnswerClosed {
			lines = append(lines, fmt.Sprintf("%s → %s %s", a.Question, a.AnswerKey, a.AnswerText))
		}
	}

	b.list("user answers", lines)

	return nil
}

func lastOf(steps []Step, kinds ...string) *Step {
	for k := range slices.Backward(steps) {
		if slices.Contains(kinds, steps[k].Step) && steps[k].Ended != 0 {
			return &steps[k]
		}
	}

	return nil
}

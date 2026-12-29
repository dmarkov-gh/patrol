package tracker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/contract"
)

type brief struct {
	strings.Builder

	s     *Store
	role  string
	item  *Item
	steps []Step
	noise [][2]int // the ranges the key leaves out
}

// skip leaves what was written from the offset on out of the key.
func (b *brief) skip(from int) { b.noise = append(b.noise, [2]int{from, b.Len()}) }

// key is the hash of the text without its noise.
func (b *brief) key() string {
	text, at := b.String(), 0
	h := sha256.New()

	for _, r := range b.noise {
		h.Write([]byte(text[at:r[0]]))
		at = r[1]
	}

	h.Write([]byte(text[at:]))

	return hex.EncodeToString(h.Sum(nil))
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
		return []briefPart{briefUploads, briefGroom, briefHandoffs, briefDepMockups, briefMockups, briefSpec, briefPlan, briefOverlap,
			briefComments, briefAnswers, briefPairs, briefNewTable, briefNewFeature}
	case RoleCoder:
		return []briefPart{briefUploads, briefGroom, briefHandoffs, briefDepMockups, briefSpec, briefPlan, briefFindings, briefPageChecks,
			briefMissingTests, briefRiders, briefOutside, briefChecks, briefTest, briefComments, briefAnswers}
	case RoleReviewer:
		return []briefPart{briefGroom, briefHandoffs, briefSpec, briefPlan, briefCode, briefCodeAnswer, briefPageChecks, briefGranted,
			briefChecks, briefTest, briefComments, briefAnswers, briefAccepted}
	case RoleTester:
		return []briefPart{briefSpec, briefPlan, briefCode, briefComments, briefAnswers}
	case RoleEditor:
		return []briefPart{briefSpec, briefComments, briefAnswers}
	case RoleDesigner:
		return []briefPart{briefUploads, briefGroom, briefHandoffs, briefDesignChecks, briefDepMockups, briefMockups, briefPageChecks,
			briefFindings, briefComments, briefAnswers, briefAccepted}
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

// roundList is a list titled by a round of a step, whose number is noise.
func (b *brief) roundList(c *Step, what string, items []string) {
	if len(items) == 0 {
		return
	}

	b.WriteString(c.Step + " round ")

	from := b.Len()

	b.WriteString(strconv.Itoa(c.Round))
	b.skip(from)
	b.list(" "+what, items)
}

// head writes the item's title line, body, filer and, for the roles that plan by it, its shape.
func (b *brief) head(role string) {
	i := b.item

	fmt.Fprintf(b, "#%d %s (", i.ID, i.Title)

	if i.Category != "" {
		fmt.Fprintf(b, "%s, ", i.Category)
	}

	from := b.Len()

	b.WriteString(string(i.State))
	b.skip(from)
	b.linef(", from %s)", i.From())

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
	text, _, err := s.KeyedBrief(ctx, id, role)

	return text, err
}

// KeyedBrief is the Brief with a hash of what the role decides by: the item's state, round numbers, the role's own
// handoff and patrol's comments do not move it.
func (s *Store) KeyedBrief(ctx context.Context, id int64, role string) (text, key string, err error) {
	parts := briefParts(role)
	if parts == nil {
		return "", "", invalid("role %q", role)
	}

	i, err := s.Get(ctx, id)
	if err != nil {
		return "", "", err
	}

	steps, err := s.Steps(ctx, id, 0)
	if err != nil {
		return "", "", err
	}

	b := &brief{s: s, role: role, item: &i, steps: steps}
	b.head(role)

	for _, part := range parts {
		err = part(ctx, b)
		if err != nil {
			return "", "", err
		}
	}

	return strings.TrimRight(b.String(), "\n"), b.key(), nil
}

// SetBrief stores the key of the brief the step started with.
func (s *Store) SetBrief(ctx context.Context, stepID int64, key string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE item_step SET brief = ? WHERE id = ?`, key, stepID); err != nil {
		return fmt.Errorf("step %d brief: %w", stepID, err)
	}

	return nil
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

// CardDiff is what the latest groom changed against the newest one stored by since, as `- ` and `+ ` lines; stored is
// false when none was stored by then.
func (s *Store) CardDiff(ctx context.Context, id, since int64) (lines []string, stored bool, err error) {
	cards, stored, err := s.cardsSince(ctx, id, since)
	if err != nil || !stored {
		return nil, false, err
	}

	sides := [2][]string{cardLines(&cards[0]), cardLines(&cards[1])}

	for k, sign := range []string{"- ", "+ "} {
		for _, line := range sides[k] {
			if !slices.Contains(sides[1-k], line) {
				lines = append(lines, sign+line)
			}
		}
	}

	return lines, true, nil
}

// cardLines are the card's fields, one line an entry.
func cardLines(g *Groom) []string {
	out := []string{"cause: " + g.Cause}

	for _, f := range []struct {
		title string
		items []string
	}{
		{"fix: ", fixLines(g.Fix)},
		{"done when: ", DoneStrings(g.DoneWhen)},
		{"signatures: ", g.Signatures},
		{"tests: ", testLines(g.Tests)},
		{"not doing: ", g.NotDoing},
	} {
		for _, it := range f.items {
			out = append(out, f.title+it)
		}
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
	b.list("done when", numbered(DoneStrings(g.DoneWhen)))

	if pages := g.pageLines(); len(pages) > 0 && (b.role == RoleCoder || b.role == RoleDesigner) {
		b.linef("page_checks n of the page lines: %s", strings.Join(pages, ", "))
	}

	b.list("signatures", g.Signatures)
	b.list("tests", testLines(g.Tests))
	b.list("not doing", g.NotDoing)

	if g.CausedBy != "" {
		b.linef("caused_by: %s", g.CausedBy)
	}

	if g.MissedBy != "" {
		b.linef("missed_by: %s", g.MissedBy)
	}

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
		from := b.Len()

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
			b.skip(from)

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

func briefMissingTests(_ context.Context, b *brief) error {
	if st := lastDoneCode(b.steps); st != nil {
		b.list("planned tests not written: write each, or name it in `unmet` with the reason", st.Output.MissingTests)
	}

	return nil
}

// briefOutside says the round follows files outside the plan, when the newest done code step left some and only groom
// and plan steps, or code steps without a done, ended after it.
func briefOutside(_ context.Context, b *brief) error {
	for k := range slices.Backward(b.steps) {
		st := &b.steps[k]
		if st.Ended == 0 || st.Step == StepGroom || st.Step == StepPlan || st.Step == StepCode && st.Result != ResDone {
			continue
		}

		if st.Step == StepCode {
			outsideRound(b, st)
		}

		break
	}

	return nil
}

func outsideRound(b *brief, code *Step) {
	paths := contract.PlanOnly(code.Output.Findings)
	if len(paths) == 0 {
		return
	}

	b.linef("this round follows files outside the plan; what your last code round answered is not listed again")

	still := StillOutside(paths, b.steps, b.item.Files, code.ID)
	head := "files outside the plan from your last code round; revert each, or list it in `extra_files` with why when " +
		"the work needs it; ask only past the limit or for a protected or risky file"

	if b.item.Kind == KindIssue {
		head = "files outside the plan from your last code round; revert each, or end with `question` naming it in `needs`"
	}

	b.list(head, outsideLines(code, still))

	named := slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return slices.Contains(still, p) })
	if len(named) > 0 {
		b.linef("named by a plan or groom since, keep: %s", strings.Join(named, ", "))
	}
}

// outsideLines is a bare path for a file `extra_files` can take, else its finding, which says what to do.
func outsideLines(code *Step, paths []string) []string {
	out := make([]string, 0, len(paths))

	for _, p := range paths {
		if Extendable(p) {
			out = append(out, p)

			continue
		}

		k := slices.IndexFunc(code.Output.Findings, func(f contract.Finding) bool { return f.Path == p })
		out = append(out, contract.Lines(code.Output.Findings[k:k+1])...)
	}

	return out
}

// briefGranted lists the files patrol allowed outside the plan in the attempt, for the reviewer to judge.
func briefGranted(_ context.Context, b *brief) error {
	var judged, told []string

	for k := range b.steps {
		st := &b.steps[k]
		if st.Step != StepCode || st.Result != ResDone {
			continue
		}

		for _, p := range st.Output.Granted {
			line := p
			if g, ok := st.Output.GrantedBy[p]; ok && g.By != GrantOpen {
				line += " (" + g.By + "): " + g.Why
			}

			if b.item.Kind == KindIssue && Extendable(p) {
				told = append(told, line)
			} else {
				judged = append(judged, line)
			}
		}
	}

	b.list("files outside the plan, for information", told)
	b.list("files outside the plan patrol allowed; judge each one the diff still changes, a file the work did not need "+
		"being a `blocker`", judged)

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

// briefChecks is the newest checks round; one that did not pass is dropped once a later review or design gave a verdict,
// and for the coder once a later code step is done.
func briefChecks(_ context.Context, b *brief) error {
	c := lastOf(b.steps, StepChecks)
	if c == nil || c.Result != ResPassed && (judgedAfter(b.steps, c.ID) || b.role == RoleCoder && codedAfter(b.steps, c.ID)) {
		return nil
	}

	if c.Output.Quick {
		b.linef("quick checks (lint, types, the contract tests and the marked UI tests, not a full pass): %s", c.Result)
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

// codedAfter says a code step after the step id is done.
func codedAfter(steps []Step, id int64) bool {
	code := lastDoneCode(steps)

	return code != nil && code.ID > id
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

	cs = slices.DeleteFunc(cs, func(c Comment) bool { return c.Kind == CmtLayout })
	if len(cs) == 0 {
		return nil
	}

	from := b.Len()

	b.linef("conversation:")
	b.skip(from)

	for _, c := range cs {
		who := c.By()
		if tag := c.Tag(); tag != "" {
			who += " " + tag
		}

		from = b.Len()
		b.linef("- %s: %s", who, c.Body)

		if c.Author == RolePatrol {
			b.skip(from)
		}
	}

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

// briefAccepted lists what was left as is: the notes the newest answered Land came after, the findings taken at Ship or Land.
func briefAccepted(ctx context.Context, b *brief) error {
	asks, err := b.s.Asks(ctx, b.item.ID)
	if err != nil {
		return err
	}

	shipped, err := b.s.AcceptedFindings(ctx, b.item.ID)
	if err != nil {
		return err
	}

	b.list("accepted by the user; not blockers", contract.Lines(shipped))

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

	by := "the user's Land"
	if land.By == AuthorDeputy {
		by = "the Land of the " + land.AnsweredBy()
	}

	b.list("left as is by "+by+"; not blockers", lines)

	return nil
}

func briefAnswers(ctx context.Context, b *brief) error {
	asks, err := b.s.Asks(ctx, b.item.ID)
	if err != nil {
		return err
	}

	round, err := b.roundAnswers(ctx)
	if err != nil {
		return err
	}

	var lines []string

	title := "user answers"

	for k := range asks {
		if a := &asks[k]; a.Answered != 0 && a.AnswerKey != AnswerClosed {
			line := fmt.Sprintf("%s → %s %s", a.Question, a.AnswerKey, a.AnswerText)
			if a.By == AuthorDeputy {
				line, title = "("+a.AnsweredBy()+") "+line, "answers, the user's unless one names the deputy"
			}

			if round[a.ID] {
				line = "(this round's answer) " + line
			}

			lines = append(lines, line)
		}
	}

	b.list(title, lines)

	return nil
}

// roundAnswers are the asks the coder got answered since its last done code step; none before the first.
func (b *brief) roundAnswers(ctx context.Context) (map[int64]bool, error) {
	out := map[int64]bool{}
	if b.role != RoleCoder {
		return out, nil
	}

	since, err := b.s.codeEnded(ctx, b.item.ID, b.steps)
	if err != nil {
		return nil, err
	}

	if since == 0 {
		return out, nil
	}

	rows, err := b.s.db.QueryContext(ctx, `SELECT payload ->> 'ask' FROM event WHERE item = ? AND kind = ? AND seq > ?`,
		b.item.ID, EventAnswered, since)
	if err != nil {
		return nil, fmt.Errorf("round answers of #%d: %w", b.item.ID, err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var ask int64
		if err = rows.Scan(&ask); err != nil {
			return nil, fmt.Errorf("round answers of #%d: %w", b.item.ID, err)
		}

		out[ask] = true
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("round answers of #%d: %w", b.item.ID, err)
	}

	return out, nil
}

func lastOf(steps []Step, kinds ...string) *Step {
	for k := range slices.Backward(steps) {
		if slices.Contains(kinds, steps[k].Step) && steps[k].Ended != 0 {
			return &steps[k]
		}
	}

	return nil
}

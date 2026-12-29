package flow

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

// checkRounds is the one round counter: the ended rounds of check among steps that started at or after from and that
// keep counts.
func checkRounds(steps []tracker.Step, check string, from int64, keep func(*tracker.Step) bool) []tracker.Step {
	var out []tracker.Step

	for k := range steps {
		if s := &steps[k]; s.Step == check && s.Ended != 0 && s.Started >= from && keep(s) {
			out = append(out, *s)
		}
	}

	return out
}

// roundsOf is a check's rounds with a blocker or should, earlier attempts included, since the last answer that
// recounts, a retry or a new card regardless; nil when its newest verdict round has neither.
func roundsOf(in *Input, step string) []tracker.Step {
	var at int64

	for k := range in.Asks {
		if a := &in.Asks[k]; a.Answered > at && a.AnswerKey != tracker.AnswerClosed && recounts(a) {
			at = a.Answered
		}
	}

	counted := func(s *tracker.Step) bool { return blocking(s) || shouldOnly(s) }

	verdicts := checkRounds(slices.Concat(in.Past, in.Steps), step, at, verdict)
	if n := len(verdicts); n == 0 || !counted(&verdicts[n-1]) {
		return nil
	}

	return checkRounds(verdicts, step, at, counted)
}

// recounts says the answer starts a round count anew: any of the user's, and the deputy's Continue of a capped check.
func recounts(a *tracker.Ask) bool {
	return a.By != tracker.AuthorDeputy || answerAction(a) == tracker.ActContinue
}

func blocking(s *tracker.Step) bool { return contract.Blocking(s.Output.Findings) }

func verdict(s *tracker.Step) bool {
	return s.Result == tracker.ResClean || s.Result == tracker.ResFindings
}

// StandingChecks is every finding of the newest review and design rounds after the newest finished code round.
func StandingChecks(steps []tracker.Step) []contract.Finding {
	var out []contract.Finding

	for _, step := range []string{tracker.StepReview, tracker.StepDesign} {
		for k := range slices.Backward(steps) {
			s := &steps[k]
			if s.Step == tracker.StepCode && s.Result == tracker.ResDone {
				break
			}

			if s.Step == step && s.Ended != 0 && verdict(s) {
				out = append(out, s.Output.Findings...)

				break
			}
		}
	}

	return out
}

// since is the steps after the newest answer of the attempt that recounts and, with retry, after a leader's retry:
// either starts a round count anew.
func since(in *Input, retry bool) []tracker.Step {
	var at int64

	for k := range in.Asks {
		if a := &in.Asks[k]; a.Answered > at && recounts(a) &&
			slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step }) {
			at = a.Answered
		}
	}

	for k := range in.Steps {
		if in.Steps[k].Started >= at && (!retry || in.Steps[k].ID > in.RetriedAfter) {
			return in.Steps[k:]
		}
	}

	return nil
}

// sinceAnswer is since with the leader's retry cutting the count.
func sinceAnswer(in *Input) []tracker.Step { return since(in, true) }

// blockerRounds is how many rounds of a check found blockers since the later of the last answer and the card.
func blockerRounds(in *Input, step string) int {
	return len(checkRounds(sinceAnswer(in), step, in.CardAt, blocking))
}

// shouldOnly says a round found a should and no blocker.
func shouldOnly(s *tracker.Step) bool {
	return s.Result == tracker.ResFindings && !contract.Blocking(s.Output.Findings) &&
		len(contract.Only(s.Output.Findings, contract.SeverityShould)) > 0
}

// shouldRounds is how many rounds of a check found only shoulds since the later of the last answer and the card.
func shouldRounds(in *Input, step string) int {
	return len(checkRounds(sinceAnswer(in), step, in.CardAt, shouldOnly))
}

// cleanFor says the newest round of a check found no blockers on the tree as it stands, or, for a review, on the same
// change before main moved, its inputs unchanged.
func cleanFor(in *Input, step string) bool {
	c := LastEnded(in.Steps, step)
	if c == nil || contract.Blocking(c.Output.Findings) || c.Started < in.CardAt {
		return false
	}

	return c.Tree == in.Tree || step == tracker.StepReview && c.ID == in.SameReview && inputsStand(in, c)
}

// inputsStand says the review round left no blocker or should, and no plan, code step, answer, retry or comment but
// patrol's came after it.
func inputsStand(in *Input, c *tracker.Step) bool {
	if !verdict(c) || len(contract.Only(c.Output.Findings, contract.SeverityShould)) > 0 || in.PlanAt > c.Started ||
		!untouchedSince(in, c) {
		return false
	}

	commented := slices.ContainsFunc(in.Comments, func(m tracker.Comment) bool {
		return m.Author != tracker.RolePatrol && m.At > c.Started
	})
	coded := slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.ID > c.ID })

	return !commented && !coded
}

// reviewedOrCarried is cleanFor, or true when a Land covered the tree, an accept stands or a resolution keeps the design check.
func reviewedOrCarried(in *Input, step string) bool {
	return in.Carried || acceptStands(in) || cleanFor(in, step) || step == tracker.StepDesign && resolvedCarry(in, step)
}

// DesignOf is the newest ended design round of a change that needs design, nil unless it is clean on the tree.
func DesignOf(in *Input) *tracker.Step {
	if !needsDesign(in) || !cleanFor(in, tracker.StepDesign) && !resolvedCarry(in, tracker.StepDesign) {
		return nil
	}

	return LastEnded(in.Steps, tracker.StepDesign)
}

// DesignDue says the change needs a design round it does not have: none is clean on the tree or carries over.
func DesignDue(in *Input) bool {
	return needsDesign(in) && !cleanFor(in, tracker.StepDesign) && !resolvedCarry(in, tracker.StepDesign)
}

// resolvedCarry says the newest round of a check was clean before the chain of resolved conflicts, nothing since;
// design carries only when the chain has no design path.
func resolvedCarry(in *Input, step string) bool {
	if in.Resolved == nil || len(in.Resolved.Files) == 0 {
		return false
	}

	c := LastEnded(in.Steps, step)
	if c == nil || !carryQuiet(in, c) {
		return false
	}

	files, _, ok := resolvedChain(in, c)
	if step != tracker.StepDesign {
		return ok
	}

	return ok && in.Item.Shape.Design != tracker.DesignMockup && !slices.ContainsFunc(files, tracker.DesignPath)
}

// carryQuiet is untouchedSince that a code retry served by a conflict step does not break, unless the user asked for a
// code or review rerun since the round.
func carryQuiet(in *Input, c *tracker.Step) bool {
	if in.UserRetriedAfter >= c.ID {
		return false
	}

	if in.RetryStep == tracker.StepCode && in.RetriedAfter >= c.ID {
		k := slices.IndexFunc(in.Steps, func(s tracker.Step) bool {
			return s.ID > in.RetriedAfter && s.Step == tracker.StepCode && s.Result == tracker.ResDone
		})

		if k >= 0 && len(in.Steps[k].Output.Conflict) > 0 {
			served := *in
			served.RetriedAfter = 0

			return untouchedSince(&served, c)
		}
	}

	return untouchedSince(in, c)
}

// resolvedChain walks from the resolved tree back over the conflict resolutions after round c to the tree c is clean
// on: files is what all of them changed, links how many there are.
func resolvedChain(in *Input, c *tracker.Step) (files []string, links int, ok bool) {
	tree := in.Resolved.Tree
	files, links = slices.Clone(in.Resolved.Files), 1

	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.ID <= c.ID || cleanOn(in, c, tree) {
			break
		}

		if s.Step != tracker.StepCode || s.Result != tracker.ResDone || len(s.Output.Conflict) == 0 || s.Tree != tree {
			continue
		}

		if s.Output.SetAside == "" {
			return nil, 0, false
		}

		for _, p := range s.Output.Repatched {
			if !slices.Contains(files, p) {
				files = append(files, p)
			}
		}

		tree, links = s.Output.SetAside, links+1
	}

	return files, links, cleanOn(in, c, tree)
}

// cleanOn says the round gave a verdict without blockers on the tree, after the newest groom.
func cleanOn(in *Input, c *tracker.Step, tree string) bool {
	return verdict(c) && !contract.Blocking(c.Output.Findings) && c.Tree == tree && c.Started >= in.CardAt
}

// untouchedSince says no answer but Land, Ship, Post or Later, no user comment and no code or review retry came after the round.
func untouchedSince(in *Input, c *tracker.Step) bool {
	return quietSince(in, c, passing)
}

// passing is an answer that sends nothing back to code.
func passing(a *tracker.Ask) bool {
	return slices.Contains([]string{tracker.ActLand, tracker.ActShip, tracker.ActPost, tracker.ActDefer}, answerAction(a))
}

// recode is the Rework of a land or ship ask.
func recode(a *tracker.Ask) bool {
	return answerAction(a) == tracker.ActReply && slices.ContainsFunc(a.Options, func(o tracker.Option) bool {
		return o.Action == tracker.ActLand || o.Action == tracker.ActShip
	})
}

// quietSince says every answer after the round passes, with no user comment and no code or review retry.
func quietSince(in *Input, c *tracker.Step, pass func(*tracker.Ask) bool) bool {
	if in.RetriedAfter >= c.ID && (in.RetryStep == tracker.StepCode || in.RetryStep == tracker.StepReview) {
		return false
	}

	answered := slices.ContainsFunc(in.Asks, func(a tracker.Ask) bool { return a.Answered > c.Ended && !pass(&a) })
	commented := slices.ContainsFunc(in.Comments, func(m tracker.Comment) bool { return m.Author == tracker.AuthorUser && m.At > c.Ended })

	return !answered && !commented
}

// narrowed are the files a review launch is limited to and how many resolutions changed them, nil when the whole
// change gets its review.
func narrowed(in *Input) (files []string, links int) {
	if !resolvedCarry(in, tracker.StepReview) {
		return nil, 0
	}

	files, links, _ = resolvedChain(in, LastEnded(in.Steps, tracker.StepReview))

	return files, links
}

// deltaOf is the newest review round of the attempt with a verdict a review launch reads, nil when there is none.
func deltaOf(in *Input) *Delta {
	c := lastVerdict(in.Steps)
	if c == nil {
		return nil
	}

	d := &Delta{Step: c.ID, Round: c.Round, Base: c.Base, Findings: unrouted(c.Output.Findings), Routed: routedOf(in.Steps),
		Removed: c.Output.Removed, Back: backAfter(in, c),
		Last: len(roundsOf(in, tracker.StepReview)) >= in.roundsFor(tracker.StepReview).steward-1}

	if c.Started < in.CardAt {
		d.CardSince = c.Started
	}

	switch {
	case in.Resolved != nil || len(in.Conflict) > 0:
		d.Cause, d.Whole = CauseConflict, "a conflict with main was resolved or is open since that round"
	case c.Base == "":
		d.Cause, d.Whole = CauseNoBase, "that round recorded no main commit"
	case d.CardSince != 0:
		d.Cause, d.Whole = CauseCard, "the card changed after that round"
	case !quietSince(in, c, func(a *tracker.Ask) bool { return passing(a) || recode(a) }):
		d.Cause = CauseAnswer
		d.Whole = "an answer other than a land or ship Rework, a user comment or a code or review retry came after that round"
	}

	return d
}

// SameRoute says two routed findings are one: path and route match, and the text or a line of a file.
func SameRoute(a, b *contract.Finding) bool {
	return a.Path == b.Path && a.Routed == b.Routed && (a.Text == b.Text || a.Path != "" && a.Line > 0 && a.Line == b.Line)
}

// routedOf are the routed findings of every ended review round, each once: the newest, with the earliest instruction.
func routedOf(steps []tracker.Step) []contract.Finding {
	var out []contract.Finding

	for i := range steps {
		s := &steps[i]
		if s.Step != tracker.StepReview || s.Ended == 0 || !verdict(s) {
			continue
		}

		for n := range s.Output.Findings {
			f := s.Output.Findings[n]
			if f.Routed == "" {
				continue
			}

			k := slices.IndexFunc(out, func(g contract.Finding) bool { return SameRoute(&f, &g) })
			if k < 0 {
				out = append(out, f)

				continue
			}

			f.Instruction = cmp.Or(out[k].Instruction, f.Instruction)
			out[k] = f
		}
	}

	return out
}

func unrouted(findings []contract.Finding) []contract.Finding {
	return slices.DeleteFunc(slices.Clone(findings), func(f contract.Finding) bool { return f.Routed != "" })
}

// lastVerdict is the newest ended review step that answered clean or findings.
func lastVerdict(steps []tracker.Step) *tracker.Step {
	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Step == tracker.StepReview && s.Ended != 0 && verdict(s) {
			return s
		}
	}

	return nil
}

// backAfter is why the change went back to code after review round c, and the Rework texts since; "" when
// none is known.
func backAfter(in *Input, c *tracker.Step) string {
	var why []string

	if w := sentBack(in, c); w != "" {
		why = append(why, w)
	}

	for k := range in.Asks {
		if a := &in.Asks[k]; a.Answered > c.Ended && recode(a) && strings.TrimSpace(a.AnswerText) != "" {
			why = append(why, reworkBy(a)+", which the change must satisfy: "+a.AnswerText)
		}
	}

	return strings.Join(why, "\n")
}

func reworkBy(a *tracker.Ask) string {
	if a.By != tracker.AuthorDeputy {
		return "the user's Rework"
	}

	return "the deputy's Rework" + strings.TrimPrefix(a.AnsweredBy(), tracker.AuthorDeputy)
}

// sentBack is a design round's or the checks' failure after round c, else c's own findings, else a design round's
// shoulds, else a retry.
func sentBack(in *Input, c *tracker.Step) string {
	if why := failedAfter(in.Steps, c); why != "" {
		return why
	}

	switch {
	case contract.Blocking(c.Output.Findings) || len(contract.Only(c.Output.Findings, contract.SeverityShould)) > 0:
		return "that round's findings"
	case shouldsAfter(in, c) != "":
		return shouldsAfter(in, c)
	case in.RetriedAfter >= c.ID && in.RetryStep != "":
		return "a retry of the " + in.RetryStep + " step"
	}

	return ""
}

// failedAfter is the design round's blockers or the checks' failure between round c and the next code step, "" for none.
func failedAfter(steps []tracker.Step, c *tracker.Step) string {
	for k := range steps {
		s := &steps[k]

		switch {
		case s.ID <= c.ID || s.Ended == 0:
		case s.Step == tracker.StepCode:
			return ""
		case s.Step == tracker.StepDesign && contract.Blocking(s.Output.Findings):
			return fmt.Sprintf("design round %d found blockers:\n- %s", s.Round,
				strings.Join(contract.Lines(contract.Only(s.Output.Findings, contract.SeverityBlocker)), "\n- "))
		case s.Step == tracker.StepChecks && s.Result == tracker.ResFailed:
			return "the checks failed"
		}
	}

	return ""
}

// shouldsAfter is the shoulds-only design round between review round c and the next code step, when no ask on it sent
// the change back; "" for none.
func shouldsAfter(in *Input, c *tracker.Step) string {
	why := ""

	for k := range in.Steps {
		s := &in.Steps[k]

		switch {
		case s.ID <= c.ID || s.Ended == 0:
		case s.Step == tracker.StepCode:
			return why
		case s.Step == tracker.StepDesign && shouldOnly(s) && askOf(in, s) == nil:
			why = fmt.Sprintf("design round %d found shoulds:\n- %s", s.Round,
				strings.Join(contract.Lines(contract.Only(s.Output.Findings, contract.SeverityShould)), "\n- "))
		}
	}

	return ""
}

// needsDesign is, unless skipped, a mockup shape, a changed tracker.DesignPath, design lines of current code or open design blockers.
func needsDesign(in *Input) bool {
	if in.Item.Extra.Skips[tracker.StepDesign] != "" {
		return false
	}

	if in.Item.Shape.Design == tracker.DesignMockup || slices.ContainsFunc(in.Changed, tracker.DesignPath) {
		return true
	}

	if c := LastEnded(in.Steps, tracker.StepCode); c != nil && len(c.Output.DesignLines) > 0 && c.Started >= in.CardAt {
		return true
	}

	d := LastEnded(in.Steps, tracker.StepDesign)

	return d != nil && contract.Blocking(d.Output.Findings)
}

// unmetOf is the last code round's unmet lines, then its unchecked ones.
func unmetOf(in *Input) []string {
	c := LastEnded(in.Steps, tracker.StepCode)
	if c == nil {
		return nil
	}

	return append(slices.Clone(c.Output.Unmet), uncheckedOf(in)...)
}

// uncheckedOf is the last code round's design lines no skip, carried Land or clean design round covers.
func uncheckedOf(in *Input) []string {
	c := LastEnded(in.Steps, tracker.StepCode)
	if c == nil || in.Carried || in.Item.Extra.Skips[tracker.StepDesign] != "" ||
		cleanFor(in, tracker.StepDesign) || resolvedCarry(in, tracker.StepDesign) {
		return nil
	}

	return c.Output.DesignLines
}

// askOf is the attempt's ask on the last step, nil when the last step has none.
func askOf(in *Input, last *tracker.Step) *tracker.Ask {
	for k := range slices.Backward(in.Asks) {
		if in.Asks[k].Step == last.ID {
			return &in.Asks[k]
		}
	}

	return nil
}

func kindOf(in *Input, a *tracker.Ask) string {
	for k := range in.Steps {
		if in.Steps[k].ID != a.Step {
			continue
		}

		switch in.Steps[k].Step {
		case tracker.StepMockup:
			return AskMockup
		case tracker.StepPlan:
			return AskWontfix
		}
	}

	return AskFinal
}

// notesOf is the shoulds and nits of the newest review and design rounds, dropped ones too, less those the user accepted
// at a Ship or Land ask, then every routed finding.
func notesOf(in *Input) []contract.Finding {
	var out []contract.Finding

	if c := LastEnded(in.Steps, tracker.StepCode); c != nil {
		for _, u := range c.Output.Unmet {
			out = append(out, contract.Finding{Severity: contract.SeverityShould, Text: "not met: " + u})
		}
	}

	for _, u := range uncheckedOf(in) {
		out = append(out, contract.Finding{Severity: contract.SeverityShould, Text: "not checked: " + u})
	}

	if !acceptStands(in) {
		for _, step := range []string{tracker.StepReview, tracker.StepDesign} {
			if c := LastEnded(in.Steps, step); c != nil {
				all := slices.Concat(c.Output.Findings, c.Output.Dropped)
				out = append(out, contract.Only(unrouted(all), contract.SeverityShould, contract.SeverityNit)...)
			}
		}
	}

	var kept []contract.Finding

	for k := range out {
		if !acceptedAtShip(in, &out[k]) {
			kept = append(kept, out[k])
		}
	}

	return append(kept, routedOf(in.Steps)...)
}

func acceptedAtShip(in *Input, f *contract.Finding) bool {
	for k := range in.AcceptedNotes {
		if contract.SameFinding(&in.AcceptedNotes[k], f) {
			return true
		}
	}

	return false
}

// Option keys are the words on the answer buttons; labels are their tips.
const (
	keyRework = "Rework"
	keyDrop   = "Drop"
	keyAnswer = "Answer"
	keySkip   = "Skip to Land"
	keyLand   = "Land"

	// KeyLandReload is the answer of Land with the reload toggle on.
	KeyLandReload = "Land and reload"

	labelDrop   = "Close the issue without a fix"
	labelRecode = "Send it back to the coder: the reply box is the new brief"
)

func answerAction(a *tracker.Ask) string {
	for _, o := range a.Options {
		if o.Key == a.AnswerKey {
			return o.Action
		}
	}

	return ""
}

func groomOptions() []tracker.Option {
	return []tracker.Option{
		{Key: "Go", Label: "Do it as the groom proposes", Action: tracker.ActApprove},
		{Key: keyRework, Label: "Rework the card: the reply box holds your answers, a question or the changes", Action: tracker.ActReply},
		{Key: keyDrop, Label: labelDrop, Action: tracker.ActDrop},
	}
}

func mockupOptions() []tracker.Option {
	return []tracker.Option{
		{Key: "Approve", Label: "Approve the mockup and write the code", Action: tracker.ActApprove},
		{Key: keyRework, Label: "Redraw the mockup as the reply box says", Action: tracker.ActReply},
		{Key: keyDrop, Label: labelDrop, Action: tracker.ActDrop},
	}
}

func mockupOnlyOptions() []tracker.Option {
	opts := mockupOptions()
	opts[0].Label = "Approve the mockup and close the issue"

	return opts
}

// finalOptions are a land ask's answers; toggle adds the reload switch, starting at on, required keeping it on.
func finalOptions(toggle, on, required bool) []tracker.Option {
	opts := []tracker.Option{{Key: keyLand, Label: "Land the change as it is", Action: tracker.ActLand}}

	if toggle {
		label := "Reload patrol right after the land; new work waits for the reload"
		if required {
			label = "This land reloads patrol right after; new work waits for the reload"
		}

		opts = append(opts, tracker.Option{Key: KeyLandReload, Label: label, Action: tracker.ActLand,
			Switch: true, On: on || required, Required: required})
	}

	return append(opts,
		tracker.Option{Key: keyRework, Label: labelRecode, Action: tracker.ActReply},
		tracker.Option{Key: keyDrop, Label: labelDrop, Action: tracker.ActDrop})
}

// TriageOptions are the answers to a triage or intake groom step that declined an issue.
func TriageOptions(step string) []tracker.Option {
	return []tracker.Option{
		{Key: keyAnswer, Label: "Reply: the reply box goes back to the issue's " + step, Action: tracker.ActReply},
		{Key: keyDrop, Label: labelDrop, Action: tracker.ActDrop},
	}
}

// StuckOptions are the answers to an issue the steward left without an action.
func StuckOptions() []tracker.Option {
	return []tracker.Option{
		{Key: keyAnswer, Label: "Reply: the reply box goes back to the issue's code step", Action: tracker.ActReply},
		{Key: keyDrop, Label: labelDrop, Action: tracker.ActDrop},
	}
}

// capOptions are the answers to a check that ran RoundsUser rounds.
func capOptions() []tracker.Option {
	return []tracker.Option{
		{Key: "Continue", Label: "Go on with the rounds: the count starts anew", Action: tracker.ActContinue},
		{
			Key: keySkip, Action: tracker.ActAccept,
			Label: "Stop review and design: the findings go to a new issue, you tap Land, then the full checks run",
		},
	}
}

func wontfixOptions() []tracker.Option {
	return []tracker.Option{
		{Key: "Close", Label: "Close it: there is nothing to fix", Action: tracker.ActDrop},
		{Key: "Plan", Label: "Plan it anyway: the reply box says what to do", Action: tracker.ActReply},
	}
}

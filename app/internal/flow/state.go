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

// roundsOf is a check's rounds with a blocker or should, earlier attempts included, since the user last answered an
// ask, a retry or a new card regardless; nil when its newest verdict round has neither.
func roundsOf(in *Input, step string) []tracker.Step {
	var at int64

	for k := range in.Asks {
		if a := &in.Asks[k]; a.Answered > at && a.AnswerKey != tracker.AnswerClosed {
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

func blocking(s *tracker.Step) bool { return contract.Blocking(s.Output.Findings) }

func verdict(s *tracker.Step) bool {
	return s.Result == tracker.ResClean || s.Result == tracker.ResFindings
}

// acceptStands says an accept stands: of this attempt, with no retry after it but patrol's own and no reply to a question asked since.
func acceptStands(in *Input) bool {
	a := in.Accepted
	if a == nil || a.Attempt != in.Item.Attempt || in.AcceptRetrySeq > a.Seq {
		return false
	}

	return !slices.ContainsFunc(in.Asks, func(k tracker.Ask) bool {
		return k.ID > a.Ask && k.Answered != 0 && answerAction(&k) == tracker.ActReply
	})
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

// since is the steps after the newest answered ask of the attempt and, with retry, after a leader's retry: either
// starts a round count anew.
func since(in *Input, retry bool) []tracker.Step {
	var at int64

	for k := range in.Asks {
		if a := &in.Asks[k]; a.Answered > at && slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step }) {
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

// resolvedCarry says the newest round of a check was clean on the lane set aside before a resolved conflict, nothing
// since; design also carries over a chain of resolutions.
func resolvedCarry(in *Input, step string) bool {
	res := in.Resolved
	if res == nil || len(res.Files) == 0 {
		return false
	}

	c := LastEnded(in.Steps, step)
	if c == nil || !untouchedSince(in, c) {
		return false
	}

	if step != tracker.StepDesign {
		return cleanOn(in, c, res.Tree)
	}

	return in.Item.Shape.Design != tracker.DesignMockup &&
		!slices.ContainsFunc(res.Files, tracker.DesignPath) && designCleanBefore(in, c, res.Tree)
}

// designCleanBefore walks from tree back over the resolutions after round c, none repatching a design path, to the
// tree c is clean on.
func designCleanBefore(in *Input, c *tracker.Step, tree string) bool {
	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.ID <= c.ID || cleanOn(in, c, tree) {
			break
		}

		if s.Step != tracker.StepCode || s.Result != tracker.ResDone || len(s.Output.Conflict) == 0 || s.Tree != tree {
			continue
		}

		if s.Output.SetAside == "" || slices.ContainsFunc(s.Output.Repatched, tracker.DesignPath) {
			return false
		}

		tree = s.Output.SetAside
	}

	return cleanOn(in, c, tree)
}

// cleanOn says the round gave a verdict without blockers on the tree, after the newest groom.
func cleanOn(in *Input, c *tracker.Step, tree string) bool {
	return verdict(c) && !contract.Blocking(c.Output.Findings) && c.Tree == tree && c.Started >= in.CardAt
}

// untouchedSince says no answer but Land, Ship or Post, no user comment and no code or review retry came after the round.
func untouchedSince(in *Input, c *tracker.Step) bool {
	if in.RetriedAfter >= c.ID && (in.RetryStep == tracker.StepCode || in.RetryStep == tracker.StepReview) {
		return false
	}

	passes := []string{tracker.ActLand, tracker.ActShip, tracker.ActPost}
	answered := slices.ContainsFunc(in.Asks, func(a tracker.Ask) bool {
		return a.Answered > c.Ended && !slices.Contains(passes, answerAction(&a))
	})
	commented := slices.ContainsFunc(in.Comments, func(m tracker.Comment) bool { return m.Author == tracker.AuthorUser && m.At > c.Ended })

	return !answered && !commented
}

// narrowed are the files a review launch is limited to, nil when the whole change gets its review.
func narrowed(in *Input) []string {
	if resolvedCarry(in, tracker.StepReview) {
		return in.Resolved.Files
	}

	return nil
}

// deltaOf is the newest review round of the attempt with a verdict a review launch reads, nil when there is none.
func deltaOf(in *Input) *Delta {
	c := lastVerdict(in.Steps)
	if c == nil {
		return nil
	}

	d := &Delta{Step: c.ID, Round: c.Round, Base: c.Base, Findings: c.Output.Findings, Removed: c.Output.Removed,
		Back: backAfter(in, c), Last: len(roundsOf(in, tracker.StepReview)) >= in.roundsFor(tracker.StepReview).steward-1}

	switch {
	case c.Started < in.CardAt:
		d.Whole = "the card changed after that round"
	case !untouchedSince(in, c):
		d.Whole = "a rework answer, a user comment or a code or review retry came after that round"
	case in.Resolved != nil || len(in.Conflict) > 0:
		d.Whole = "a conflict with main was resolved or is open since that round"
	case c.Base == "":
		d.Whole = "that round recorded no main commit"
	}

	return d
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

// backAfter is why the change went back to code after review round c: a design round's or the checks' failure, c's
// own findings, else a retry; "" when none of them is known.
func backAfter(in *Input, c *tracker.Step) string {
	if why := failedAfter(in.Steps, c); why != "" {
		return why
	}

	switch {
	case contract.Blocking(c.Output.Findings) || len(contract.Only(c.Output.Findings, contract.SeverityShould)) > 0:
		return "that round's findings"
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

// Tap reason kinds: why a change waits for the user's tap.
const (
	ReasonProtected = "protected"
	ReasonRisky     = "risky"
	ReasonLandTap   = "land-tap"
	ReasonMockup    = "mockup"
	ReasonUnmet     = "unmet"
	ReasonRemoved   = "removed"
	ReasonUnasked   = "unasked"
	ReasonPlain     = "plain"
	ReasonAccepted  = "accepted"
	ReasonReload    = "reload"

	ReasonGateReplay = "gate-replay"
)

const (
	gateReplayListMax = 20 // how many commands of each gate replay list the ask names
	verdictDeny       = "deny"
	verdictAllow      = "allow"
)

// ReplayNeeded says an issue's change holds a non-test file under app/, which any gate verdict may rest on.
func ReplayNeeded(in *Input) bool {
	return in.Item.Kind == tracker.KindIssue && slices.ContainsFunc(in.Changed, func(p string) bool {
		return strings.HasPrefix(p, "app/") && !strings.HasSuffix(p, "_test.go") && !strings.Contains(p, "/testdata/")
	})
}

// ReplayPending says the change needs a gate replay of its tree and has none yet.
func ReplayPending(in *Input) bool { return in.GateReplay == nil && in.Tree != "" && ReplayNeeded(in) }

// gateReplayReason is the replay's tap reason: always for a change under app/internal/gate/, else only when a verdict
// changed, the replay failed or judged no call.
func gateReplayReason(in *Input) (Reason, bool) {
	g := in.GateReplay
	if g == nil || !ReplayNeeded(in) {
		return Reason{}, false
	}

	gateDiff := slices.ContainsFunc(in.Changed, func(p string) bool { return strings.HasPrefix(p, "app/internal/gate/") })
	if !gateDiff && g.Error == "" && g.Judged > 0 && len(g.NewlyAllowed)+len(g.NewlyRefused) == 0 {
		return Reason{}, false
	}

	return Reason{Kind: ReasonGateReplay, Items: gateReplayItems(g)}, true
}

// gateReplayItems are the replay's lines: the error, else both lists capped, then the counts, the builds and the tree,
// so an approval covers only the tree it judged.
func gateReplayItems(g *tracker.GateReplay) []string {
	var out []string

	if g.Error != "" {
		out = append(out, "the replay failed, its lists say nothing: "+g.Error)
	} else {
		for _, l := range []struct {
			title   string
			drifts  []tracker.GateDrift
			allowed bool
		}{{"newly allowed", g.NewlyAllowed, true}, {"newly refused", g.NewlyRefused, false}} {
			out = append(out, fmt.Sprintf("%s: %d", l.title, len(l.drifts)))

			for _, d := range l.drifts[:min(len(l.drifts), gateReplayListMax)] {
				was := cmp.Or(d.Was, "rules")
				if l.allowed && d.Now != verdictAllow {
					was += ", now " + cmp.Or(d.Now, "rules")
				}

				line := fmt.Sprintf("%#q (was %s)", d.Command, was)
				if d.Now == verdictDeny && d.Reason != "" {
					line += ": " + d.Reason
				}

				out = append(out, line)
			}

			if n := len(l.drifts) - gateReplayListMax; n > 0 {
				out = append(out, fmt.Sprintf("and %d more", n))
			}
		}
	}

	return append(out, fmt.Sprintf("%d recent calls judged, %d skipped (redacted or without session facts)", g.Judged, g.Skipped),
		fmt.Sprintf("the worktree's build against the running build %s, tree %s", cmp.Or(g.Commit, "of unknown commit"), g.Tree))
}

// Reason is one cause of a tap; Items are the paths, lines or removed features it lists.
type Reason struct {
	Kind  string   `json:"kind"`
	Items []string `json:"items,omitempty"`
}

// uncovered are the reasons no approved reason of the same kind covers, item for item.
func uncovered(reasons, approved []Reason) []Reason {
	return slices.DeleteFunc(slices.Clone(reasons), func(r Reason) bool {
		return slices.ContainsFunc(approved, func(a Reason) bool {
			return a.Kind == r.Kind && !slices.ContainsFunc(r.Items, func(it string) bool { return !slices.Contains(a.Items, it) })
		})
	})
}

// TapReasons are why only the user's tap lands the change, one per kind; none when it lands alone.
func TapReasons(in *Input) []Reason {
	var out []Reason

	if paths := slices.DeleteFunc(slices.Clone(in.Changed), func(p string) bool { return !tracker.Protected(p) }); len(paths) > 0 {
		out = append(out, Reason{Kind: ReasonProtected, Items: paths})
	}

	if paths := slices.DeleteFunc(slices.Clone(in.Changed), func(p string) bool { return !tracker.Risky(p) }); len(paths) > 0 {
		out = append(out, Reason{Kind: ReasonRisky, Items: paths})
	}

	if len(in.Plain) > 0 {
		out = append(out, Reason{Kind: ReasonPlain, Items: in.Plain})
	}

	if in.Item.Shape.Design == tracker.DesignMockup {
		out = append(out, Reason{Kind: ReasonMockup})
	}

	unasked := UnaskedOf(in)
	if len(unasked) > 0 {
		out = append(out, Reason{Kind: ReasonUnasked, Items: slices.Clone(unasked)})
	}

	removed := slices.DeleteFunc(slices.Clone(RemovedOf(in)), func(it string) bool { return slices.Contains(unasked, it) })
	if len(removed) > 0 {
		out = append(out, Reason{Kind: ReasonRemoved, Items: removed})
	}

	if acceptStands(in) {
		line := in.Accepted.Actor
		if in.Accepted.Text != "" {
			line += ": " + in.Accepted.Text
		}

		out = append(out, Reason{Kind: ReasonAccepted, Items: []string{line}})
	}

	if in.Item.Shape.Reload {
		out = append(out, Reason{Kind: ReasonReload})
	}

	if r, ok := gateReplayReason(in); ok {
		out = append(out, r)
	}

	return out
}

// unmetOf is the last code round's unmet lines, plus design lines no skip, carried Land or clean design round covers.
func unmetOf(in *Input) []string {
	c := LastEnded(in.Steps, tracker.StepCode)
	if c == nil {
		return nil
	}

	if len(c.Output.DesignLines) == 0 || in.Carried || in.Item.Extra.Skips[tracker.StepDesign] != "" ||
		cleanFor(in, tracker.StepDesign) || resolvedCarry(in, tracker.StepDesign) {
		return c.Output.Unmet
	}

	return append(slices.Clone(c.Output.Unmet), c.Output.DesignLines...)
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

// notesOf is the shoulds and nits of the newest review and design rounds, less those the user accepted at Ship.
func notesOf(in *Input) []contract.Finding {
	var out []contract.Finding

	for _, u := range unmetOf(in) {
		out = append(out, contract.Finding{Severity: contract.SeverityShould, Text: "not met: " + u})
	}

	if !acceptStands(in) {
		for _, step := range []string{tracker.StepReview, tracker.StepDesign} {
			if c := LastEnded(in.Steps, step); c != nil {
				out = append(out, contract.Only(c.Output.Findings, contract.SeverityShould, contract.SeverityNit)...)
			}
		}
	}

	var kept []contract.Finding

	for k := range out {
		if !acceptedAtShip(in, &out[k]) {
			kept = append(kept, out[k])
		}
	}

	return kept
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
			Label: "Stop review and design: the findings go to a new issue, checks still run, then you tap Land",
		},
	}
}

func wontfixOptions() []tracker.Option {
	return []tracker.Option{
		{Key: "Close", Label: "Close it: there is nothing to fix", Action: tracker.ActDrop},
		{Key: "Plan", Label: "Plan it anyway: the reply box says what to do", Action: tracker.ActReply},
	}
}

// RemovedOf is what the newest code round that ended done says the branch takes out.
func RemovedOf(in *Input) []string {
	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.Step == tracker.StepCode && s.Ended != 0 && s.Result == tracker.ResDone {
			return s.Output.Removed
		}
	}

	return nil
}

// UnaskedOf is what the newest review says the diff takes out, none once a code round ended done after it.
func UnaskedOf(in *Input) []string {
	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.Step == tracker.StepCode && s.Ended != 0 && s.Result == tracker.ResDone {
			return nil
		}

		if s.Step == tracker.StepReview && s.Ended != 0 {
			return s.Output.Removed
		}
	}

	return nil
}

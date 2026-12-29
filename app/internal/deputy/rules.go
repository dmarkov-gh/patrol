// Package deputy holds the rules of what the deputy script may answer in the user's place and on whose verdict; it does
// no IO, so every rule is a table test.
package deputy

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// The ask kinds the flow has no name for: a step's question the leader put to the user, and a stuck issue.
const (
	AskQuestion = "question"
	AskStuck    = "stuck"
)

// The approvers of a Rule.
const (
	Steward = tracker.RoleSteward
	// Self is the deputy judging in its own run.
	Self = tracker.AuthorDeputy
)

const (
	// ResultPassed is the one Verdict.Result that carries an answer, DecidesNo the one Verdict.Decides that lets a land go.
	ResultPassed = "passed"
	DecidesNo    = "no"
	// BigLines and BigFiles are the most lines and files of a diff that lands by rule.
	BigLines = 300
	BigFiles = 10
)

// Big says a diff of that many added and removed lines and files takes a verdict.
func Big(lines, files int) bool { return lines > BigLines || files > BigFiles }

// The levels an ask takes.
const (
	levelSmall  = 1
	levelWide   = 2
	levelRights = 3
)

// ErrUser refuses an answer the user alone may give.
var ErrUser = errors.New("the ask stays the user's")

// Facts are what code read of an open ask: Ask its kind, Action the picked option's; the rest from Tree on is a land's.
// Changed are the lane's files and Plain those outside git, Files the ones whose bytes or mode a rule reads.
type Facts struct {
	Item              tracker.Kind
	Ask, Action, Size string
	Tree              string
	Tap               []flow.Reason
	Changed, Plain    []string
	Files             []File
	Approvals         []tracker.Approval
	Passed            bool // review, design and gate replay passed on Tree; the land requires the checks
	Conflict          bool
	Shots             bool // the ask carries shots
	Disputed          bool // blockers of a design round went to the lead
	Big               bool // the diff is over BigLines or BigFiles
	Reworked          bool // the deputy sent the issue back from an earlier land ask
	Err               error
}

// File is a changed file: its bytes on both sides, and whether either side is a symlink or a gitlink.
type File struct {
	Path                 string
	Before, After        []byte
	Added, Deleted, Link bool
	Stop                 string // the function with a test stop it starts to reference
}

// Rule is what an ask takes: the lowest Level that answers it on verdicts of every approver of By, none for one settled
// by rule. Level 0 leaves the ask to the user, for Why.
type Rule struct {
	Level int
	By    []string
	Why   string
}

// Verdict is an approver's typed answer on the ask Ask: the option Key it took with the Text of a reply, the Tree or the
// card version Card it judged and, on a land, whether the change alters who approves or decides.
type Verdict struct {
	By, Key, Text, Result, Tree, Decides string
	Card, Ask                            int64
}

func users(format string, args ...any) Rule { return Rule{Why: fmt.Sprintf(format, args...)} }

// Decide is the rule of the ask; whatever it does not know is the user's.
func Decide(f *Facts) Rule {
	switch {
	case f.Err != nil:
		return users("its facts could not be read: %v", f.Err)
	case f.Item != tracker.KindIssue:
		return users("a %s's asks are the user's", f.Item)
	}

	switch f.Ask {
	case flow.AskGroom:
		return groom(f)
	case flow.AskFinal:
		return land(f)
	case AskQuestion:
		return only(f, Rule{Level: levelWide, By: []string{Steward}}, tracker.ActReply)
	case flow.AskMockup:
		if !f.Shots {
			return users("the mockup ask has no shots")
		}

		return only(f, Rule{Level: levelRights, By: []string{Self}}, tracker.ActApprove, tracker.ActReply)
	case flow.AskCap:
		return only(f, Rule{Level: levelRights, By: []string{Self}}, tracker.ActContinue)
	case flow.AskWontfix, flow.AskTriage:
		return users("only you close an issue or keep it open")
	case AskStuck:
		return only(f, Rule{Level: levelRights, By: []string{Self}}, tracker.ActReply)
	}

	return users("no rule for the ask kind %q", f.Ask)
}

// only is r for one of the actions, else the user's.
func only(f *Facts, r Rule, actions ...string) Rule {
	if !slices.Contains(actions, f.Action) {
		return users("the answer %q of a %s ask is the user's", f.Action, f.Ask)
	}

	return r
}

// approvedByUser says the issue asks the user's own approval at bind.
func approvedByUser(f *Facts, bind string) bool {
	return slices.ContainsFunc(f.Approvals, func(a tracker.Approval) bool { return a.Bind == bind && a.By == tracker.ApproveUser })
}

func groom(f *Facts) Rule {
	if approvedByUser(f, tracker.BindAfterGroom) {
		return users("the user approves the issue after its groom")
	}

	r := Rule{Level: levelSmall, By: []string{Steward}}

	switch f.Size {
	case tracker.SizeS, tracker.SizeM:
	case tracker.SizeL:
		r.Level = levelWide
	default:
		return users("no rule for the size %q", f.Size)
	}

	return only(f, r, tracker.ActApprove, tracker.ActReply)
}

// land is the rule of a land ask: the highest level its paths and tap reasons take, on the deputy's own verdict above
// the first.
func land(f *Facts) Rule {
	level, why := landLevel(f)
	if why != "" {
		return users("%s", why)
	}

	if f.Big {
		level = max(level, levelWide)
	}

	if f.Disputed {
		level = levelRights
	}

	for _, p := range slices.Concat(f.Changed, f.Plain) {
		takes, bar := pathLevel(p, fileOf(f, p), slices.Contains(f.Plain, p))
		if bar != "" {
			return users("%s: %s", p, bar)
		}

		level = max(level, takes)
	}

	r := Rule{Level: level}
	if level > levelSmall {
		r.By = []string{Self}
	}

	switch {
	case f.Action != tracker.ActReply:
	case len(r.By) == 0:
		return users("no approver judged the change to rework")
	case f.Reworked:
		return users("the deputy sent the issue back once already")
	}

	return only(f, r, tracker.ActLand, tracker.ActReply)
}

// landLevel is the level a land takes by its tap reasons, whatever its files; why is set when it is the user's.
func landLevel(f *Facts) (level int, why string) {
	switch {
	case approvedByUser(f, tracker.BindBeforeLand):
		return 0, "the user approves the issue before its land"
	case f.Conflict:
		return 0, "the change conflicts with main"
	case f.Tree == "" || f.Tree == tracker.TreeEmpty || f.Tree == flow.TreeConflict || len(f.Changed)+len(f.Plain) == 0:
		return 0, "there is no change to judge"
	case !f.Passed:
		return 0, "review, design and gate replay have not all passed on this tree"
	}

	level = levelSmall

	for _, r := range f.Tap {
		switch r.Kind {
		case flow.ReasonProtected, flow.ReasonRisky, flow.ReasonPlain, flow.ReasonReload, flow.ReasonMockup, flow.ReasonRemoved:
		case flow.ReasonUnasked, flow.ReasonAccepted, flow.ReasonUnmet:
			level = levelWide
		default:
			return 0, tapWhy(r.Kind)
		}
	}

	return level, ""
}

// tapWhy words a tap reason that makes the land the user's.
func tapWhy(kind string) string {
	switch kind {
	case flow.ReasonGateReplay:
		return "the change touches the gate, changes its verdicts or its replay failed, so only you land it"
	case flow.ReasonFeatureOn:
		return "it adds a feature that starts on, so only you land it"
	case flow.ReasonDefaults:
		return "it changes a default value in effect, or that was not compared, so only you land it"
	case flow.ReasonDropped:
		return "a file you approved is gone from it or differs, so only you land it"
	case flow.ReasonLandTap:
		return "the issue lands only on your approval"
	default:
		return "only you may land it"
	}
}

// pathLevel is the level a changed path takes; why is set on the user's own path.
func pathLevel(p string, file *File, plain bool) (level int, why string) {
	switch {
	case file != nil && file.Link:
		return 0, "a link's target is not in the change"
	case plain:
		return 0, "a file outside git"
	case tracker.ListedPath(p):
		return 0, "it is on the short list of paths only you land"
	}

	why = stopWhy(p, file)
	if why == "" && migration(p) {
		why = migrationWhy(p, file)
	}

	switch {
	case why != "":
		return 0, why
	case tracker.UserPath(p):
		return levelRights, ""
	case tracker.Risky(p), toldApprover(p), strings.HasPrefix(p, "app/internal/flow/"),
		strings.HasPrefix(p, "app/internal/issueflow/land/"):
		return levelWide, ""
	}

	return levelSmall, ""
}

func fileOf(f *Facts, p string) *File {
	k := slices.IndexFunc(f.Files, func(x File) bool { return x.Path == p })
	if k < 0 {
		return nil
	}

	return &f.Files[k]
}

// Reads says a rule reads the bytes of the changed path p.
func Reads(p string) bool { return tracker.StopPath(p) || migration(p) }

// migration says p is under the migrations' folder in any letter case, as the file system may read it.
func migration(p string) bool {
	return len(p) >= len(migrationsDir) && strings.EqualFold(p[:len(migrationsDir)], migrationsDir)
}

// toldApprover says p holds what an approver is told or what picks it.
func toldApprover(p string) bool {
	return slices.ContainsFunc([]string{"app/internal/issueflow/prompt.go", "app/internal/area/check.go", "docs/architecture.md",
		"app/internal/instruction/instruction.go", "app/internal/instruction/target.go"},
		func(file string) bool { return strings.EqualFold(p, file) })
}

// stopWhy keeps a file that alters what stops the pin tests, and a pin test file not read.
func stopWhy(p string, file *File) string {
	switch {
	case !tracker.StopPath(p):
		return ""
	case file == nil && tracker.PinTest(p):
		return whyUnread
	case file == nil:
		return ""
	}

	mark := file.Stop
	if mark == "" {
		mark = tracker.StopChanged(p, file.Before, file.After)
	}

	if mark != "" {
		return fmt.Sprintf("its %q decides whether the package's tests run", mark)
	}

	return ""
}

// Accept is nil when the verdicts carry the rule's answer: exactly its approvers, each passed, a land's on the tree of f
// with nobody's say changed, a groom's on the card version card.
func (r *Rule) Accept(verdicts []Verdict, f *Facts, card int64) error {
	if r.Level == 0 {
		return fmt.Errorf("%w: %s", ErrUser, r.Why)
	}

	by := make([]string, 0, len(verdicts))

	for k := range verdicts {
		v := &verdicts[k]
		by = append(by, v.By)

		switch {
		case v.Result != ResultPassed:
			return fmt.Errorf("%w: %s's verdict is %q", ErrUser, v.By, v.Result)
		case f.Ask == flow.AskGroom && (card == 0 || v.Card != card):
			return fmt.Errorf("%w: %s judged card version %d of %d", ErrUser, v.By, v.Card, card)
		case f.Ask != flow.AskFinal:
		case v.Tree == "" || v.Tree != f.Tree:
			return fmt.Errorf("%w: %s judged tree %q, the change is %q", ErrUser, v.By, v.Tree, f.Tree)
		case v.Decides != DecidesNo:
			return fmt.Errorf("%w: %s's word on who decides is %q", ErrUser, v.By, v.Decides)
		}
	}

	slices.Sort(by)

	if need := slices.Sorted(slices.Values(r.By)); !slices.Equal(by, need) {
		return fmt.Errorf("%w: it takes the verdicts of %q, not %q", ErrUser, need, by)
	}

	return nil
}

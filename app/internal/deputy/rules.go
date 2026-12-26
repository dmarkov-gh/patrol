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
	Guard   = "guard"
	Sage    = tracker.RoleSage
	// Self is the deputy judging in its own run.
	Self = tracker.AuthorDeputy
)

const (
	// ResultPassed is the one Verdict.Result that carries an answer, DecidesNo the one Verdict.Decides that lets a land go.
	ResultPassed = "passed"
	DecidesNo    = "no"
	// BigLines and BigFiles are the most lines and files of a diff that lands without sage.
	BigLines = 300
	BigFiles = 10
)

// Big says a diff of that many added and removed lines and files takes sage.
func Big(lines, files int) bool { return lines > BigLines || files > BigFiles }

// The levels an ask takes.
const (
	levelSmall = 1
	levelGuard = 2
	levelSage  = 3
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
		return only(f, Rule{Level: levelGuard, By: []string{Steward}}, tracker.ActReply)
	case flow.AskMockup:
		if !f.Shots {
			return users("the mockup ask has no shots")
		}

		return only(f, Rule{Level: levelSage, By: []string{Self}}, tracker.ActApprove, tracker.ActReply)
	case flow.AskCap:
		return only(f, Rule{Level: levelSage, By: []string{Sage}}, tracker.ActContinue)
	case flow.AskWontfix, flow.AskTriage:
		return users("only you close an issue or keep it open")
	case AskStuck:
		return only(f, Rule{Level: levelSage, By: []string{Sage}}, tracker.ActReply)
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
		r.Level = levelGuard
	default:
		return users("no rule for the size %q", f.Size)
	}

	return only(f, r, tracker.ActApprove, tracker.ActReply)
}

// land is the rule of a land ask: its strictest path names the level and the approvers.
func land(f *Facts) Rule {
	if why := landBars(f); why != "" {
		return users("%s", why)
	}

	guard, sage := false, f.Big

	for _, p := range slices.Concat(f.Changed, f.Plain) {
		switch c, why := classOf(f, p, slices.Contains(f.Plain, p)); {
		case why != "":
			return users("%s: %s", p, why)
		case c == Guard:
			guard = true
		case c == Sage:
			sage = true
		}
	}

	r := Rule{Level: levelSmall}
	if guard || sage {
		r.Level = levelGuard
	}

	if f.Disputed {
		r.Level, sage = levelSage, true
	}

	if guard {
		r.By = append(r.By, Guard)
	}

	if sage {
		r.By = append(r.By, Sage)
	}

	if f.Action == tracker.ActReply && len(r.By) == 0 {
		return users("no approver judged the change to rework")
	}

	return only(f, r, tracker.ActLand, tracker.ActReply)
}

// landBars is why a land is the user's whatever its files, "" when the files decide.
func landBars(f *Facts) string {
	switch {
	case approvedByUser(f, tracker.BindBeforeLand):
		return "the user approves the issue before its land"
	case f.Conflict:
		return "the change conflicts with main"
	case f.Tree == "" || f.Tree == tracker.TreeEmpty || f.Tree == flow.TreeConflict || len(f.Changed)+len(f.Plain) == 0:
		return "there is no change to judge"
	case !f.Passed:
		return "review, design and gate replay have not all passed on this tree"
	}

	for _, r := range f.Tap {
		switch r.Kind {
		case flow.ReasonProtected, flow.ReasonRisky, flow.ReasonPlain, flow.ReasonReload, flow.ReasonMockup, flow.ReasonRemoved:
		default:
			return tapWhy(r.Kind)
		}
	}

	return ""
}

// tapWhy words a tap reason that makes the land the user's.
func tapWhy(kind string) string {
	switch kind {
	case flow.ReasonGateReplay:
		return "the change touches the gate, changes its verdicts or its replay failed, so only you land it"
	case flow.ReasonUnasked:
		return "it takes out something the issue did not ask to"
	case flow.ReasonAccepted:
		return "it skipped to Land past review findings"
	case flow.ReasonLandTap:
		return "the issue lands only on your approval"
	case flow.ReasonUnmet:
		return "not every done-when line is met"
	default:
		return "only you may land it"
	}
}

// classOf is who judges a changed path: Guard, Sage or "" for nobody; why is set on the user's own path.
func classOf(f *Facts, p string, plain bool) (by, why string) {
	file := fileOf(f, p)

	switch {
	case file != nil && file.Link:
		return "", "a link's target is not in the change"
	case tracker.UserPath(p):
		return "", "it decides rights, who approves or who the user is"
	case tracker.Automation(p):
		return "", "CI, a hook or an MCP client runs it"
	case plain:
		return "", "a file outside git"
	case stopWhy(p, file) != "":
		return "", stopWhy(p, file)
	case settingsPath(p):
		return judged(settingsRight(file))
	case toldApprover(p):
		return Guard, ""
	case migration(p):
		return judged(migrationWhy(p, file))
	case tracker.Protected(p) && strings.HasSuffix(p, ".md"):
		return judged(frontmatterWhy(file))
	case strings.HasPrefix(p, "scripts/"), strings.HasPrefix(p, "app/internal/store/"), p == tracker.WorkerBrief,
		tracker.RunsTests(p):
		return Guard, ""
	case tracker.Protected(p) || tracker.Risky(p):
		return "", "no rule names this protected or risky path"
	case strings.HasPrefix(p, "app/internal/flow/"), strings.HasPrefix(p, "app/internal/issueflow/land/"):
		return Sage, ""
	}

	return "", ""
}

// judged is Guard's class unless why leaves the path to the user.
func judged(why string) (by, reason string) {
	if why != "" {
		return "", why
	}

	return Guard, ""
}

func fileOf(f *Facts, p string) *File {
	k := slices.IndexFunc(f.Files, func(x File) bool { return x.Path == p })
	if k < 0 {
		return nil
	}

	return &f.Files[k]
}

// Reads says a rule reads the bytes of the changed path p.
func Reads(p string) bool {
	return settingsPath(p) || tracker.StopPath(p) || migration(p) || tracker.Protected(p) && strings.HasSuffix(p, ".md")
}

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

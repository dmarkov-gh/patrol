package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/cmux"
	"patrol/internal/contract"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/tracker"
)

// Page commands of the reviews: `review-take ID[ -- TEXT]`, `review-refresh|console|post|chat ID`, `review-pick ID N…`,
// `review-verdict ID V`, `review-seen ID…`, `rule-add LEVEL AUTHORS REPOS` (comma lists, `-` for none),
// `rule-edit ID LEVEL AUTHORS REPOS`, `rule-drop ID`.
const (
	cmdReviewChat    = "review-chat"
	cmdReviewTake    = "review-take"
	cmdReviewRefresh = "review-refresh"
	cmdReviewConsole = "review-console"
	cmdReviewPick    = "review-pick"
	cmdReviewPost    = "review-post"
	cmdReviewVerdict = "review-verdict"
	cmdReviewSeen    = "review-seen"
	cmdRuleAdd       = "rule-add"
	cmdRuleEdit      = "rule-edit"
	cmdRuleDrop      = "rule-drop"
)

// reviewCommand runs the reviews' page commands; false for any other.
func (p *Patrol) reviewCommand(ctx context.Context, cmd, arg string) (bool, error) {
	f := strings.Fields(arg)

	var err error

	switch cmd {
	case cmdReviewTake:
		return true, p.after(p.takeReview(ctx, arg), dispatch.JobItemSteps, dispatch.JobReviewMRs)
	case cmdReviewRefresh, cmdReviewConsole:
		return true, withID(f, func(id int64) error { return p.reviewOne(ctx, cmd, id) })
	case cmdReviewPick:
		err = p.pickFindings(ctx, f)
	case cmdReviewPost:
		err = withID(f, func(id int64) error { return p.tapAsk(ctx, id, tracker.ActPost, "") })
	case cmdReviewVerdict:
		err = p.reviewVerdict(ctx, f)
	case cmdReviewSeen:
		return true, p.after(p.reviewSeen(ctx, f), dispatch.JobItemSteps)
	case cmdRuleAdd, cmdRuleEdit, cmdRuleDrop:
		err = p.ruleCommand(ctx, cmd, f)
	default:
		return false, nil
	}

	return true, p.after(err, dispatch.JobReviewMRs)
}

// takeReview runs `review-take ID[ -- TEXT]`.
func (p *Patrol) takeReview(ctx context.Context, arg string) error {
	id, note, err := idNote(arg)
	if err != nil {
		return err
	}

	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Again() {
		if err := p.mayReviewAgain(ctx, &i); err != nil {
			return err
		}
	}

	return p.runner.TakeReview(ctx, id, note)
}

// mayReviewAgain refuses a review whose MR is not open with me among its reviewers, and brings the approval's mark in line
// with the MR: settleApproved takes a marked approval for the old one and an unmarked one for a new one.
func (p *Patrol) mayReviewAgain(ctx context.Context, i *tracker.Item) error {
	m, listed, err := p.reviews.One(ctx, i.MR)
	if err != nil {
		return err
	}

	if !listed {
		return fmt.Errorf("#%d: %s is closed or merged, or you are no longer its reviewer", i.ID, i.MR)
	}

	if m.Approved {
		return p.settleApproved(ctx, i)
	}

	if !i.Extra.Auto && i.Extra.Verdict != contract.VerdictApprove {
		return nil
	}

	return p.tracker.SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) {
		x.Auto = false

		if x.Verdict == contract.VerdictApprove {
			x.Verdict = ""
		}
	})
}

// reviewOne runs the page command cmd, a refresh or a console, on one review.
func (p *Patrol) reviewOne(ctx context.Context, cmd string, id int64) error {
	if cmd == cmdReviewConsole {
		return p.reviewConsole(ctx, id)
	}

	return p.refreshReview(ctx, id)
}

// reviewTree is the review's worktree folder, "" while it does not exist.
func (p *Patrol) reviewTree(i *tracker.Item) string {
	if p.reviews == nil {
		return ""
	}

	dir := p.reviews.Dir(i)
	if dir == "" {
		return ""
	}

	if _, err := os.Stat(dir); err != nil {
		return ""
	}

	return dir
}

// reviewConsole opens a focused cmux workspace in the review's worktree.
func (p *Patrol) reviewConsole(ctx context.Context, id int64) error {
	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != tracker.KindReview {
		return fmt.Errorf("item %d is not a review", id)
	}

	dir := p.reviewTree(&i)
	if dir == "" {
		return fmt.Errorf("review %d has no worktree", id)
	}

	_, err = cmux.Create(ctx, &cmux.NewWorkspace{Name: "review " + strconv.FormatInt(id, 10) + " " + i.Repo, Cwd: dir, Focus: true})

	return err
}

// reviewChat runs `review-chat ID [model=M] [effort=E]`: the chat with the reviewer on that review.
func (p *Patrol) reviewChat(ctx context.Context, arg string) error {
	first, pick, err := headPick(arg, false)
	if err == nil {
		err = withID([]string{first}, func(id int64) error { return p.runner.OpenReviewChat(ctx, id, pick.Tier) })
	}

	return p.after(err, sessionJobs()...)
}

// reviewSeen clears the unseen mark on exactly the listed reviews.
func (p *Patrol) reviewSeen(ctx context.Context, f []string) error {
	if len(f) == 0 {
		return fmt.Errorf("%s takes ID…", cmdReviewSeen)
	}

	var err error

	for _, s := range f {
		err = errors.Join(err, withID([]string{s}, func(id int64) error {
			return p.tracker.SetExtra(ctx, id, tracker.AuthorUser, func(x *tracker.Extra) { x.Unseen = false })
		}))
	}

	return err
}

// withID runs fn on the one field, an item id.
func withID(f []string, fn func(int64) error) error {
	if len(f) != 1 {
		return fmt.Errorf("bad arguments %q", strings.Join(f, " "))
	}

	id, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil {
		return fmt.Errorf("bad id %q", f[0])
	}

	return fn(id)
}

func (p *Patrol) pickFindings(ctx context.Context, f []string) error {
	if len(f) < 1 {
		return fmt.Errorf("%s takes ID N…", cmdReviewPick)
	}

	ns := make([]int, 0, len(f)-1)

	for _, s := range f[1:] {
		n, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("bad finding %q", s)
		}

		ns = append(ns, n)
	}

	return withID(f[:1], func(id int64) error { return p.tracker.Pick(ctx, id, ns) })
}

func (p *Patrol) reviewVerdict(ctx context.Context, f []string) error {
	if len(f) != 2 { //nolint:mnd // ID and the verdict
		return fmt.Errorf("%s takes ID approve|need-work", cmdReviewVerdict)
	}

	return withID(f[:1], func(id int64) error {
		if err := p.runner.Verdict(ctx, id, f[1]); err != nil {
			return err
		}

		p.journalVerdict(ctx, f[1], id)

		return nil
	})
}

// journalVerdict notes the user's approve or need-work on a review patrol-wide.
func (p *Patrol) journalVerdict(ctx context.Context, verdict string, id int64) {
	text := map[string]string{contract.VerdictApprove: "approved ", contract.VerdictNeedWork: "asked for changes on "}[verdict]

	what := "#" + strconv.FormatInt(id, 10)
	if i, err := p.tracker.Get(ctx, id); err == nil && i.MR != "" {
		what = dashboard.ShortTarget(i.MR)
	}

	p.note(ctx, feedReview, userName, "", text+what)
}

// ruleCommand runs the page command cmd on the rules, a rule-add, rule-edit or rule-drop.
func (p *Patrol) ruleCommand(ctx context.Context, cmd string, f []string) error {
	switch cmd {
	case cmdRuleAdd:
		return p.addRule(ctx, f)
	case cmdRuleEdit:
		return p.editRule(ctx, f)
	}

	return withID(f, func(id int64) error { return p.rules().Drop(ctx, id) })
}

func (p *Patrol) addRule(ctx context.Context, f []string) error {
	if len(f) != 3 { //nolint:mnd // level, authors, repos
		return fmt.Errorf("%s takes LEVEL AUTHORS REPOS", cmdRuleAdd)
	}

	_, err := p.rules().Add(ctx, ruleList(f[1]), ruleList(f[2]), f[0])

	return err
}

func (p *Patrol) editRule(ctx context.Context, f []string) error {
	if len(f) != 4 { //nolint:mnd // ID, level, authors, repos
		return fmt.Errorf("%s takes ID LEVEL AUTHORS REPOS", cmdRuleEdit)
	}

	return withID(f[:1], func(id int64) error {
		return p.rules().Update(ctx, id, ruleList(f[2]), ruleList(f[3]), f[1])
	})
}

// ruleList splits a comma list of a rule command; `-` is none.
func ruleList(s string) []string {
	if s == "-" {
		return nil
	}

	return strings.Split(s, ",")
}

// tapAsk answers the item's open ask with the option of action, the user's tap.
func (p *Patrol) tapAsk(ctx context.Context, id int64, action, text string) error {
	if err := p.refuseAmended(ctx, id, action); err != nil {
		return err
	}

	asks, err := p.tracker.Asks(ctx, id)
	if err != nil {
		return err
	}

	for k := range slices.Backward(asks) {
		if asks[k].Answered != 0 {
			continue
		}

		for _, o := range asks[k].Options {
			if o.Action == action {
				_, err = p.tracker.Answer(ctx, asks[k].ID, o.Key, strings.TrimSpace(text))

				return err
			}
		}
	}

	return fmt.Errorf("#%d has no open ask to %s", id, action)
}

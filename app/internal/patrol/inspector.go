package patrol

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/leader"
	"patrol/internal/tracker"
)

const (
	inspectorRules = "- A review's level comes from the rule that took it: review stores the findings for the user's pick, " +
		"comment posts the standing blockers, shoulds and questions after a refute pass and waits for the author, a blocker " +
		"or should also requesting changes; approve does the same and approves only a head with none of them when an opus " +
		"reviewer covered every check. Never a post and an approve on one head: the user's own approval asks them before a " +
		"post. You never post, approve or change a rule: the flow and the user do. `retry` `review` or `refute` with what " +
		"the step should know; `close` a review patrol should drop.\n"
)

func (p *Patrol) rules() *leader.Rules {
	return &leader.Rules{DB: p.db, Now: time.Now, Repos: p.paths.Checkouts}
}

// refreshReviewMRs files the MRs I review as review items, settles the ones that left the list, hands the authors' replies
// to the inspector and publishes the reviews; the runner takes the ones a rule matches.
func (p *Patrol) refreshReviewMRs(ctx context.Context) error {
	list, err := p.reviews.ToReview(ctx)
	if err != nil {
		return err
	}

	urls := make([]string, 0, len(list))

	for k := range list {
		m := &list[k]
		urls = append(urls, m.MR)

		err = errors.Join(err, p.applyReviewMR(ctx, m))
	}

	if _, gerr := p.tracker.GoneReviews(ctx, urls); gerr != nil {
		err = errors.Join(err, gerr)
	}

	err = errors.Join(err, p.forwardReplies(ctx, urls))

	p.publishReviews(ctx)
	p.stepExited()

	return err
}

// applyReviewMR files or updates an MR's review; a hand approval settles it, in work too, unless a new head is an attempt.
func (p *Patrol) applyReviewMR(ctx context.Context, m *tracker.MRReview) error {
	if p.readRebase(ctx, m) {
		return nil
	}

	id, pushed, err := p.tracker.UpsertReview(ctx, m)
	if err != nil {
		return err
	}

	if pushed {
		p.board.Sayf("  review #%d: %s reviewing again", id, m.MR)
	}

	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if m.Rebased && !m.Approved {
		p.approvalDropped(ctx, &i)
	}

	if !m.Approved || pushed {
		return nil
	}

	return p.settleApproved(ctx, &i)
}

// settleApproved closes a review the user approved by hand, recording the approval unless patrol's own; a review in work
// that already has an approval's mark was started again under it and goes on.
func (p *Patrol) settleApproved(ctx context.Context, i *tracker.Item) error {
	marked := i.Extra.Auto || i.Extra.Verdict == contract.VerdictApprove

	if i.State == tracker.StateWorking || i.State == tracker.StateAsking {
		if marked {
			return nil
		}

		return p.runner.SettleApproved(ctx, i.ID)
	}

	if !marked &&
		(i.State == tracker.StateNew || i.State == tracker.StateWaiting || i.State == tracker.StateDone) {
		err := p.tracker.SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) { x.Verdict = contract.VerdictApprove })
		if err != nil {
			return err
		}
	}

	return p.tracker.SettleReview(ctx, i)
}

// approvalDropped meets a done review whose approval a rebase of the same patches dropped: my auto approval is given
// again by the rule, a hand approval goes to the user as an inspector ask.
func (p *Patrol) approvalDropped(ctx context.Context, i *tracker.Item) {
	if i.State != tracker.StateDone {
		return
	}

	switch {
	case i.Extra.Auto && p.runner != nil:
		if err := p.runner.Reapprove(ctx, i.ID); err != nil {
			p.board.Errorf(ctx, "reapprove", "  review #%d: approve again: %v", i.ID, err)
		}
	case i.Extra.Verdict == contract.VerdictApprove:
		text := fmt.Sprintf("Review #%d: your approval of %s dropped when the branch was rebased onto %s with the same patches. "+
			"The ✓ on the review page approves it again.", i.ID, i.MR, i.Extra.Head)

		_, err := p.areaRuns().AddChatAsk(ctx, leader.Inspector, 0, i.ID, &area.Ask{Text: text})
		if err != nil && !errors.Is(err, area.ErrDuplicateAsk) {
			p.board.Errorf(ctx, "reapprove", "  review #%d: ask about the dropped approval: %v", i.ID, err)
		}
	}
}

// readRebase marks m rebased when its head moved with the same patches; settled says the review is already closed by
// the approval at this head, which an upsert would reopen.
func (p *Patrol) readRebase(ctx context.Context, m *tracker.MRReview) (settled bool) {
	old, err := p.tracker.ReviewByMR(ctx, m.MR)
	if err != nil {
		return false
	}

	if m.Approved && old.State == tracker.StateWontfix && old.Extra.Head == m.Head {
		return true
	}

	m.Rebased = old.Extra.Head != "" && old.Extra.Head != m.Head && p.reviews.SamePatches(ctx, m.MR, old.Extra.Head, m.Head)

	return false
}

// refreshReview applies one review's MR as the Reviews job does, and forwards the author's replies.
func (p *Patrol) refreshReview(ctx context.Context, id int64) error {
	i, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind != tracker.KindReview {
		return fmt.Errorf("item %d is not a review", id)
	}

	m, listed, err := p.reviews.One(ctx, i.MR)
	if err != nil {
		return err
	}

	if listed {
		err = p.applyReviewMR(ctx, &m)
	} else {
		err = p.tracker.SettleReview(ctx, &i)
	}

	if now, gerr := p.tracker.Get(ctx, id); gerr != nil {
		err = errors.Join(err, gerr)
	} else if listed && takesReplies(now.State) {
		err = errors.Join(err, p.forwardReply(ctx, &now))
	}

	p.publishReviews(ctx)
	p.stepExited()

	return err
}

// takesReplies says a review's replies are read now; one in work gets them after it.
func takesReplies(s tracker.State) bool { return s == tracker.StateWaiting || s == tracker.StateDone }

// mrReplies are the new replies on a review's MR and the newest one's time.
type mrReplies struct {
	notes  []string
	newest string
}

// forwardReplies hands the inspector what the authors of the listed MRs answered since the last poll.
func (p *Patrol) forwardReplies(ctx context.Context, listed []string) error {
	items, err := p.tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindReview},
		States: []tracker.State{tracker.StateWaiting, tracker.StateDone}})
	if err != nil {
		return err
	}

	items = slices.DeleteFunc(items, func(i tracker.Item) bool { return !slices.Contains(listed, i.MR) })
	got, errs := make([]mrReplies, len(items)), make([]error, len(items))

	var g errgroup.Group

	g.SetLimit(max(p.reviews.Parallel(), 1))

	for k := range items {
		g.Go(func() error {
			got[k], errs[k] = p.readReplies(ctx, &items[k])

			return nil
		})
	}

	_ = g.Wait()

	for k := range items {
		errs[k] = errors.Join(errs[k], p.storeReplies(ctx, &items[k], &got[k]))
	}

	return errors.Join(errs...)
}

// forwardReply is forwardReplies of one review.
func (p *Patrol) forwardReply(ctx context.Context, i *tracker.Item) error {
	got, err := p.readReplies(ctx, i)
	if err != nil {
		return err
	}

	return p.storeReplies(ctx, i, &got)
}

// readReplies is what the author answered on the review since its ReplyAt; none for a stopped one, whose replies wait.
func (p *Patrol) readReplies(ctx context.Context, i *tracker.Item) (got mrReplies, err error) {
	if i.Run == tracker.RunStop {
		return got, nil
	}

	got.notes, got.newest, err = p.reviews.Replies(ctx, i.MR, i.Extra.Author, i.Extra.ReplyAt)
	if err != nil {
		return got, fmt.Errorf("replies of #%d: %w", i.ID, err)
	}

	return got, nil
}

// storeReplies tells the inspector the replies got and keeps them on the review, unless it went to work or another read
// stored them since i was read.
func (p *Patrol) storeReplies(ctx context.Context, i *tracker.Item, got *mrReplies) error {
	if len(got.notes) == 0 {
		return nil
	}

	now, err := p.tracker.Get(ctx, i.ID)
	if err != nil || !takesReplies(now.State) || now.Extra.ReplyAt != i.Extra.ReplyAt {
		return err
	}

	p.tell(ctx, leader.Inspector, fmt.Sprintf("#%d %s: the author replied:\n- %s", i.ID, i.MR, strings.Join(got.notes, "\n- ")),
		bus.Topic{Item: i.ID})

	return p.tracker.SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) {
		x.ReplyAt, x.Replies = got.newest, append(x.Replies, got.notes...)
	})
}

// publishReviews publishes the review items and bans a review that turned to wait for the user.
func (p *Patrol) publishReviews(ctx context.Context) {
	if p.tracker == nil {
		return
	}

	list, err := p.reviewRows(ctx)
	if err != nil {
		p.board.Failf(ctx, "reviews", "  reviews: %v", err)

		return
	}

	var prev []dashboard.Review

	p.board.View(func(n *dashboard.Board) { prev = n.Reviews })

	if !reflect.DeepEqual(prev, list) {
		p.board.Update(func(n *dashboard.Board) { n.Reviews = list })
	}

	if job := p.jobs[dispatch.JobReviewMRs]; job != nil {
		job.every.Store(int64(p.reviewsEvery(list)))
	}

	p.notifyReviews(ctx, prev, list)
}

// reviewRows are the open reviews and those settled within the issue keep, newest first.
func (p *Patrol) reviewRows(ctx context.Context) ([]dashboard.Review, error) {
	items, err := p.tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindReview}})
	if err != nil {
		return nil, err
	}

	open, err := p.tracker.OpenSteps(ctx)
	if err != nil {
		return nil, err
	}

	cutoff := time.Now().Add(-p.cfg.IssueKeep).Unix()
	out := []dashboard.Review{}

	for k := range slices.Backward(items) {
		i := &items[k]
		if !i.Open() && i.Closed < cutoff && !i.Extra.Unseen {
			continue
		}

		fs, ferr := p.tracker.Findings(ctx, i.ID, 0)
		if ferr != nil {
			return nil, ferr
		}

		out = append(out, dashboard.ReviewOf(i, fs, slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Item == i.ID })))
	}

	return out, nil
}

// reviewsEvery checks sooner while a review is in work, waits for its author or waits on its MR.
func (p *Patrol) reviewsEvery(list []dashboard.Review) time.Duration {
	cfg := p.cfg.Jobs[dispatch.JobReviewMRs]

	for i := range list {
		r := &list[i]
		gated := (&tracker.Extra{Draft: r.Draft, Pipeline: r.Pipeline}).WaitsOnMR()

		switch {
		case r.Status == dashboard.ReviewWorking, r.Status == dashboard.ReviewAuthor, r.Status == dashboard.ReviewPick,
			r.Status == dashboard.ReviewNew && gated:
			return cfg.Busy
		}
	}

	return cfg.Every
}

// matchRule is the level of the rule that takes the review, the most specific one.
func (p *Patrol) matchRule(ctx context.Context, i *tracker.Item) (string, bool) {
	rules, err := p.rules().List(ctx)
	if err != nil {
		p.board.Errorf(ctx, "rules", "  rules: %v", err)

		return "", false
	}

	r, ok := leader.Match(rules, i.Extra.Author, i.Repo)

	return r.Level, ok
}

// inspectorBrief is the inspector's share: the review rules and the open reviews, then the reviews that wait too long
// and the MRs no rule takes and the findings since the last deep pass; deep reads what own listed.
func (p *Patrol) inspectorBrief(ctx context.Context) *areabrief.LeaderBrief {
	var (
		items []tracker.Item
		rules []leader.Rule
	)

	own := func(b *strings.Builder) error {
		var err error
		if items, err = p.tracker.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindReview},
			States: tracker.OpenStates()}); err != nil {
			return err
		}

		if rules, err = p.rules().List(ctx); err != nil {
			return err
		}

		b.WriteString(leader.IntakeBrief(p.intake().On(ctx, leader.Inspector), "reviews.slots", p.cfg.Leaders.Inspector.Slots))
		leader.BriefRules(b, rules, items)
		leader.BriefReviews(b, items, p.held())

		return nil
	}

	deep := func(b *strings.Builder) error {
		leader.BriefStale(b, items, rules, time.Now(), p.cfg.Leaders.Inspector.StaleAfter)

		last, _, err := p.areaRuns().LastDeep(ctx, leader.Inspector)
		if err != nil {
			return err
		}

		reviewed, err := p.tracker.ReviewedSince(ctx, last.Started)
		if err != nil {
			return err
		}

		leader.BriefFindings(b, reviewed)

		return nil
	}

	return &areabrief.LeaderBrief{Name: "Inspector", Rules: inspectorRules, Own: own, Deep: deep}
}

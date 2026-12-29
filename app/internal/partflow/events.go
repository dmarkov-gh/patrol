package partflow

import (
	"context"
	"errors"
	"fmt"
	neturl "net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// MR event kinds the MR watch hands the runner.
const (
	EventCIPassed = "ci-passed"
	EventCIFailed = "ci-failed" // detail: the saved logs, space-separated, from the patrol root
	EventApproved = "approved"
	EventThreads  = "threads" // detail: the open threads, one per line
	EventMerged   = "merged"
	EventClosed   = "closed"
	EventForeign  = "foreign" // commits on the MR the branch lacks
)

func eventStep(kind string) (step, result string, ok bool) {
	switch kind {
	case EventCIPassed:
		return tracker.StepCI, tracker.ResPassed, true
	case EventCIFailed:
		return tracker.StepCI, tracker.ResFailed, true
	case EventApproved:
		return tracker.StepTeamReview, tracker.ResApproved, true
	case EventThreads:
		return tracker.StepTeamReview, tracker.ResThreads, true
	case EventMerged:
		return tracker.StepMerged, tracker.ResMerged, true
	case EventClosed:
		return tracker.StepMerged, tracker.ResClosed, true
	}

	return "", "", false
}

// MREvent ends the part's open step the event on its MR settles; false, so the event stays an action of the task, when no
// part has the MR, the kind is not the runner's or threads come on a settled part.
func (f *Flow) MREvent(ctx context.Context, url, kind, detail string) bool {
	step, result, ok := eventStep(kind)
	if !ok && kind != EventForeign {
		return false
	}

	i, err := f.db().ByMR(ctx, url)
	if err != nil {
		return false
	}

	if !slices.Contains(tracker.OpenStates(), i.State) {
		return kind != EventThreads
	}

	if kind == EventForeign {
		f.h.Tell(ctx, &i, fmt.Sprintf("#%d %s: %s", i.ID, url, detail))

		return true
	}

	out := tracker.Output{Report: detail}
	if kind == EventCIFailed {
		out.Log = detail
		out.Access = jobTokenRefusal(f.h.Paths().Root, detail)
	}

	f.SettleEvent(ctx, &i, step, &tracker.End{Result: result, Output: out})

	return true
}

var (
	jobTokenLine = regexp.MustCompile(`Authentication by CI/CD job token not allowed from \S+ to project #\d+\.`)
	refusedURL   = regexp.MustCompile(`unable to access '([^']+)'`)
)

// jobTokenRefusal is the first job token refusal the saved logs hold, then on its own line the URL git could not access.
func jobTokenRefusal(root, logs string) string {
	for name := range strings.FieldsSeq(logs) {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}

		text := string(raw)

		at := jobTokenLine.FindStringIndex(text)
		if at == nil {
			continue
		}

		out := text[at[0]:at[1]]

		if m := refusedURL.FindStringSubmatch(text[at[1]:]); m != nil {
			if u, perr := neturl.Parse(m[1]); perr == nil {
				u.User = nil
				out += "\n" + u.String()
			}
		}

		return out
	}

	return ""
}

const NoPipelineReport = "the MR got no pipeline"

// NoPipeline ends the part's ci step older than grace as skipped (optional) or failed; false when none ended.
func (f *Flow) NoPipeline(ctx context.Context, url string, optional bool, grace time.Duration) bool {
	i, err := f.db().ByMR(ctx, url)
	if err != nil || !slices.Contains(tracker.OpenStates(), i.State) {
		return false
	}

	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return false
	}

	s := OpenAwait(steps)
	if s == nil || s.Step != tracker.StepCI || time.Now().Unix()-s.Started < int64(grace/time.Second) {
		return false
	}

	result := tracker.ResFailed
	if optional {
		result = tracker.ResSkipped
	}

	f.SettleEvent(ctx, &i, tracker.StepCI, &tracker.End{Result: result, Output: tracker.Output{Report: NoPipelineReport}})

	return true
}

// RolloutEvent ends the part's rollout step: passed once its deploy's checks passed, failed on the first that did not.
func (f *Flow) RolloutEvent(ctx context.Context, url string, passed bool, detail string) bool {
	result := tracker.ResFailed
	if passed {
		result = tracker.ResPassed
	}

	return f.settleRollout(ctx, url, result, detail)
}

// RolloutSkipped ends the part's rollout step as skipped, so the part goes done: the user skipped the rollout's checks.
func (f *Flow) RolloutSkipped(ctx context.Context, url, detail string) bool {
	return f.settleRollout(ctx, url, tracker.ResSkipped, detail)
}

func (f *Flow) settleRollout(ctx context.Context, url, result, detail string) bool {
	i, err := f.db().ByMR(ctx, url)
	if err != nil {
		return false
	}

	if !slices.Contains(tracker.OpenStates(), i.State) {
		return true
	}

	f.SettleEvent(ctx, &i, tracker.StepRollout, &tracker.End{Result: result, Output: tracker.Output{Report: detail}})

	return true
}

// RolloutWait is a part with an open rollout step.
type RolloutWait struct {
	Task, MR, Repo, SHA string
}

// RolloutWaits lists the open parts whose rollout step is open and that have an MR and a merge commit.
func (f *Flow) RolloutWaits(ctx context.Context) ([]RolloutWait, error) {
	parts, err := f.db().List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindPart}, States: tracker.OpenStates()})
	if err != nil {
		return nil, err
	}

	var out []RolloutWait

	for k := range parts {
		p := &parts[k]
		if p.SHA == "" || p.MR == "" {
			continue
		}

		steps, err := f.db().Steps(ctx, p.ID, 0)
		if err != nil {
			return out, err
		}

		if s := OpenAwait(steps); s != nil && s.Step == tracker.StepRollout {
			out = append(out, RolloutWait{Task: p.Task, MR: p.MR, Repo: p.Repo, SHA: p.SHA})
		}
	}

	return out, nil
}

// RolloutAbandoned closes the part on MR url as done when its failed rollout was the last step and the user dropped it.
func (f *Flow) RolloutAbandoned(ctx context.Context, url, reason string) error {
	i, err := f.db().ByMR(ctx, url)
	if errors.Is(err, tracker.ErrNoItem) {
		return nil
	}

	if err != nil {
		return err
	}

	ok, err := f.failedRolloutLast(ctx, &i)
	if err != nil || !ok {
		return err
	}

	return f.h.Close(ctx, &i, tracker.StateDone, reason)
}

// UserDraft keeps markReady off the part on MR url once the user toggled its draft; marked ready before markReady
// worked, the MR gets the part's reviewers here, and a failure leaves them to the next CI pass.
func (f *Flow) UserDraft(ctx context.Context, url string, draft bool) error {
	i, open, err := f.openByMR(ctx, url)
	if !open {
		return err
	}

	// Cleared first, so the next CI pass retries a failed reviewer add.
	if !draft && i.Extra.KeepDraft {
		err = f.db().SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) { x.KeepDraft = false })
		if err != nil {
			return err
		}
	}

	if names := i.Extra.Reviewers(); !draft && !i.Extra.Ready && len(names) > 0 {
		if err := f.forge.Ready(ctx, i.MR, names); err != nil {
			return fmt.Errorf("add reviewers to %s: %w", i.MR, err)
		}
	}

	return f.db().SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) { x.Ready = true })
}

// UserReviewers stores the reviewers the user set on MR url in its part; none leaves the draft as it is.
func (f *Flow) UserReviewers(ctx context.Context, url string, names []string) error {
	i, open, err := f.openByMR(ctx, url)
	if !open {
		return err
	}

	return f.db().SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) {
		if len(names) == 0 {
			x.Reviewer, x.Ready = tracker.NoReviewer, true

			return
		}

		x.Reviewer = tracker.ReviewerText(names)
	})
}

// openByMR is the open part on MR url; open is false without one.
func (f *Flow) openByMR(ctx context.Context, url string) (i tracker.Item, open bool, err error) {
	i, err = f.db().ByMR(ctx, url)
	if errors.Is(err, tracker.ErrNoItem) {
		return i, false, nil
	}

	return i, err == nil && slices.Contains(tracker.OpenStates(), i.State), err
}

const acceptedRollout = "The user accepted the failed rollout."

// AcceptRollout closes the open part id as done when its last step is a failed rollout and none is open, whether or not
// the rollout row still exists. A repeat on a part it closed does nothing.
func (f *Flow) AcceptRollout(ctx context.Context, id int64) error {
	i, err := f.db().Get(ctx, id)
	if err != nil {
		return err
	}

	if i.Kind == tracker.KindPart && i.State == tracker.StateDone {
		comments, cerr := f.db().Comments(ctx, id)
		if cerr != nil {
			return cerr
		}

		if slices.ContainsFunc(comments, func(c tracker.Comment) bool { return c.Body == acceptedRollout }) {
			return nil
		}
	}

	ok, err := f.failedRolloutLast(ctx, &i)
	if err != nil {
		return err
	}

	if !ok {
		return fmt.Errorf("%w: #%d is no open part whose last step is a failed rollout", tracker.ErrState, id)
	}

	return f.h.Close(ctx, &i, tracker.StateDone, acceptedRollout)
}

// failedRolloutLast reports whether i is open, has no unended step and its last ended step is a failed rollout.
func (f *Flow) failedRolloutLast(ctx context.Context, i *tracker.Item) (bool, error) {
	if !slices.Contains(tracker.OpenStates(), i.State) {
		return false, nil
	}

	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return false, err
	}

	if slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Ended == 0 }) {
		return false, nil
	}

	last := flow.LastEnded(steps, "")

	return last != nil && last.Step == tracker.StepRollout && last.Result == tracker.ResFailed, nil
}

// SettleEvent ends the step the event settles; one that could not is kept, so the next tick ends it.
func (f *Flow) SettleEvent(ctx context.Context, i *tracker.Item, step string, end *tracker.End) {
	err := f.closeAwait(ctx, i, step, end)
	if err == nil {
		return
	}

	free := context.WithoutCancel(ctx)
	f.h.Problem(free, i.ID, step+": "+err.Error())

	if kerr := f.db().KeepEarly(free, i.ID, step, end); kerr != nil {
		f.h.Problem(free, i.ID, step+": "+kerr.Error())
	}
}

// closeAwait ends the open step the event settles; one not open yet keeps the event for it. A merge or close ends the
// MR's other waits, as nothing will end them now; threads reopen the team review of a part that waits for the merge.
func (f *Flow) closeAwait(ctx context.Context, i *tracker.Item, step string, end *tracker.End) error {
	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return err
	}

	open := OpenAwait(steps)

	if step == tracker.StepMerged {
		if end.Result == tracker.ResMerged && flow.Count(steps, tracker.StepMerged, tracker.ResMerged) > 0 {
			return nil
		}

		if open, err = f.mergedStep(ctx, i, open, end.Result); err != nil {
			return err
		}
	}

	if open != nil && open.Step == tracker.StepMerged && i.Shape.TeamReview &&
		step == tracker.StepTeamReview && end.Result == tracker.ResThreads {
		return f.reopenTeamReview(ctx, i, end)
	}

	if open == nil || open.Step != step {
		return f.unawaited(ctx, i, step, end, open)
	}

	return f.EndAwait(ctx, i, open, end)
}

// unawaited takes an event no open step waits for: a passed recheck of a failed rollout closes the part, else it is kept.
func (f *Flow) unawaited(ctx context.Context, i *tracker.Item, step string, end *tracker.End, open *tracker.Step) error {
	if step == tracker.StepCI && end.Result == tracker.ResPassed {
		f.markReady(ctx, i)
	}

	if step == tracker.StepRollout && end.Result == tracker.ResPassed {
		recheck, err := f.failedRolloutLast(ctx, i)
		if err != nil {
			return err
		}

		if recheck {
			return f.h.Close(ctx, i, tracker.StateDone, "A recheck of the failed rollout passed: "+end.Output.Report)
		}
	}

	return f.keepEarly(ctx, i, step, end, open)
}

// reopenTeamReview stops the part's merge wait for a team review that the next tick opens and ends with the threads of
// end, which takes the kept ones in.
func (f *Flow) reopenTeamReview(ctx context.Context, i *tracker.Item, end *tracker.End) error {
	kept, err := f.keptThreads(ctx, i.ID)
	if err != nil {
		return err
	}

	end.Output.Report = mergeThreadLines(kept, end.Output.Report)

	if err := f.db().ReopenTeamReview(ctx, i.ID, end.Output.Report); err != nil {
		return err
	}

	f.h.Wake()

	return nil
}

// mergedStep is the merged step a merge or close ends; a merge settles the part from any step and state.
func (f *Flow) mergedStep(ctx context.Context, i *tracker.Item, open *tracker.Step, result string) (*tracker.Step, error) {
	if result == tracker.ResMerged {
		if err := f.beforeMerged(ctx, i); err != nil {
			return nil, err
		}
	}

	if open != nil && open.Step == tracker.StepMerged {
		return open, nil
	}

	if open != nil {
		_, err := f.db().EndStep(ctx, open.ID, &tracker.End{Result: tracker.ResStopped, Output: tracker.Output{Report: "the MR " + result}})
		if err != nil {
			return nil, err
		}
	}

	st, err := f.db().StartStep(ctx, i.ID, tracker.StepMerged, tracker.RolePatrol, tracker.Tier{})

	return &st, err
}

// beforeMerged reports changes the MR missed, stops the open agent steps, closes the asks and puts a part not in
// working back to it.
func (f *Flow) beforeMerged(ctx context.Context, i *tracker.Item) error {
	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return err
	}

	if err := f.reportLost(ctx, i, steps); err != nil {
		return err
	}

	for k := range steps {
		s := &steps[k]
		if s.Ended != 0 || flow.Awaited(s.Step) || s.Step == tracker.StepShip || s.Step == tracker.StepPost {
			continue
		}

		end := &tracker.End{Result: tracker.ResStopped, Output: tracker.Output{Report: "the MR merged"}}
		if err := f.h.StopStep(ctx, s, end); err != nil {
			return err
		}
	}

	return flow.BackToWork(ctx, f.db(), i)
}

// reportLost tells of the changes and comments the merged MR of the part never got.
func (f *Flow) reportLost(ctx context.Context, i *tracker.Item, steps []tracker.Step) error {
	lost, err := f.lostChanges(ctx, i, steps)
	if err != nil || !lost {
		return err
	}

	comments, err := f.db().Comments(ctx, i.ID)
	if err != nil {
		return err
	}

	var since int64

	for k := range steps {
		if flow.Delivered(&steps[k]) {
			since = max(since, steps[k].Ended)
		}
	}

	var ids []string

	for k := range comments {
		if comments[k].At >= since {
			ids = append(ids, fmt.Sprintf("#%d", comments[k].ID))
		}
	}

	missed := ""
	if len(ids) > 0 {
		missed = " and comments " + strings.Join(ids, ", ")
	}

	line := fmt.Sprintf("#%d: %s merged without the latest changes%s; read them with `scripts/patrol part show %d` "+
		"and move them to a new part or drop them", i.ID, i.MR, missed, i.ID)

	if f.lost != nil {
		if err := f.lost(ctx, i, line); err != nil {
			return fmt.Errorf("report lost changes: %w", err)
		}
	}

	f.h.Tell(ctx, i, line)

	return nil
}

// lostChanges says the part holds work its MR lacks: an open code or plan step, an unpushed code step, or a code or
// plan retry that no done code step or push followed.
func (f *Flow) lostChanges(ctx context.Context, i *tracker.Item, steps []tracker.Step) (bool, error) {
	open := slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return s.Ended == 0 && (s.Step == tracker.StepCode || s.Step == tracker.StepPlan)
	})
	if open || flow.Unpushed(steps) {
		return true, nil
	}

	step, after, _, err := f.db().Retried(ctx, i.ID)
	if err != nil || step != tracker.StepCode && step != tracker.StepPlan {
		return false, err
	}

	return !slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return s.ID > after && (s.Step == tracker.StepCode && s.Result == tracker.ResDone || flow.Delivered(&s))
	}), nil
}

// SettleLostMerges settles each open part with a merge commit and no merged step, whose merge event was lost.
func (f *Flow) SettleLostMerges(ctx context.Context) {
	parts, err := f.db().List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindPart}, States: tracker.OpenStates()})
	if err != nil {
		f.h.Errorf(ctx, "runner-events", err, "runner: %v", err)

		return
	}

	for k := range parts {
		p := &parts[k]
		if p.SHA == "" {
			continue
		}

		all, serr := f.db().AllSteps(ctx, p.ID)
		if serr != nil || flow.Count(all, tracker.StepMerged, tracker.ResMerged) > 0 {
			continue
		}

		f.SettleEvent(ctx, p, tracker.StepMerged, &tracker.End{Result: tracker.ResMerged,
			Output: tracker.Output{Report: "the MR merged; its event was lost"}})
	}
}

// keepEarly holds an event for the step that waits for it, adding threads to those kept; a failed CI no step waits for
// and threads no team review will take go to the leader.
func (f *Flow) keepEarly(ctx context.Context, i *tracker.Item, step string, end *tracker.End, open *tracker.Step) error {
	threads := step == tracker.StepTeamReview && end.Result == tracker.ResThreads
	if threads {
		kept, err := f.keptThreads(ctx, i.ID)
		if err != nil {
			return err
		}

		merged := *end
		merged.Output.Report = mergeThreadLines(kept, end.Output.Report)
		end = &merged
	}

	if err := f.db().KeepEarly(ctx, i.ID, step, end); err != nil {
		return err
	}

	if threads && !i.Shape.TeamReview {
		f.h.Tell(ctx, i, fmt.Sprintf("#%d: %s has open threads while its team review is off", i.ID, i.MR))
	}

	if step == tracker.StepCI && end.Result == tracker.ResFailed && open != nil {
		f.h.TellStep(ctx, i, open, fmt.Sprintf("#%d: CI failed while %s waits; logs %s", i.ID, open.Step, end.Output.Log))
	}

	return nil
}

// DrainEarly settles the open waits with the events kept for them; a kept merge or close ends any wait.
func (f *Flow) DrainEarly(ctx context.Context) {
	kept, err := f.db().KeptEvents(ctx)
	if err != nil {
		f.h.Errorf(ctx, "runner-events", err, "foreman: %v", err)

		return
	}

	for k := range kept {
		x := &kept[k]

		steps, serr := f.db().Steps(ctx, x.Item, 0)
		if serr != nil {
			continue
		}

		if open := OpenAwait(steps); x.Step == tracker.StepMerged || open != nil && open.Step == x.Step {
			f.settleKept(ctx, x.Item, x.Step)
		}
	}
}

// settleKept takes the event kept for the item's step and settles it while the item is open.
func (f *Flow) settleKept(ctx context.Context, id int64, step string) {
	end, ok, err := f.db().TakeEarly(ctx, id, step)
	if err != nil || !ok {
		return
	}

	if i, gerr := f.db().Get(ctx, id); gerr == nil && slices.Contains(tracker.OpenStates(), i.State) {
		f.SettleEvent(ctx, &i, step, &end)
	}
}

// takeEarly ends the open wait with the event kept for it, if one is.
func (f *Flow) takeEarly(ctx context.Context, id int64, st *tracker.Step) error {
	end, ok, err := f.db().TakeEarly(ctx, id, st.Step)
	if err != nil || !ok {
		return err
	}

	i, err := f.db().Get(ctx, id)
	if err != nil {
		return err
	}

	return f.EndAwait(ctx, &i, st, &end)
}

// EndAwait ends the wait st as end says and takes the item's next move.
func (f *Flow) EndAwait(ctx context.Context, i *tracker.Item, st *tracker.Step, end *tracker.End) error {
	if ended, err := f.db().EndStep(ctx, st.ID, end); err != nil || !ended {
		return err
	}

	f.h.Sayf("foreman: #%d %s %s", i.ID, st.Step, end.Result)

	if st.Step == tracker.StepCI && (end.Result == tracker.ResPassed || end.Result == tracker.ResSkipped) {
		f.markReady(ctx, i)
	}

	f.h.Again(ctx, i.ID)
	f.h.Wake()

	return nil
}

// OpenAwait is the open step an MR or rollout event ends; a ship or post in flight is none.
func OpenAwait(steps []tracker.Step) *tracker.Step {
	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Ended == 0 && flow.Awaited(s.Step) {
			return s
		}
	}

	return nil
}

// retryRefused reruns the jobs before a ci wait that follows a job token refusal, and drops a failure kept from before.
func (f *Flow) retryRefused(ctx context.Context, i *tracker.Item) error {
	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return err
	}

	last := flow.LastEnded(steps, "")
	if last == nil || last.Step != tracker.StepCI || last.Output.Access == "" {
		return nil
	}

	if err = f.forge.RetryFailedJobs(ctx, i.MR); err != nil {
		return fmt.Errorf("retry the failed jobs of %s: %w", i.MR, err)
	}

	end, ok, err := f.db().TakeEarly(ctx, i.ID, tracker.StepCI)
	if err != nil || !ok || end.Result != tracker.ResPassed {
		return err
	}

	return f.db().KeepEarly(ctx, i.ID, tracker.StepCI, &end)
}

// Await opens the step an MR or rollout event ends, ending it at once with an event that came first.
func (f *Flow) Await(ctx context.Context, i *tracker.Item, step string) error {
	if step == tracker.StepCI && i.Kind == tracker.KindPart {
		if err := f.retryRefused(ctx, i); err != nil {
			return err
		}
	}

	st, err := f.db().StartStep(ctx, i.ID, step, tracker.RolePatrol, tracker.Tier{})
	if err != nil {
		return err
	}

	if step == tracker.StepCI && i.Kind == tracker.KindPart && !f.forge.RunsCI(ctx, i.Repo, i.Branch) {
		end := tracker.End{Result: tracker.ResSkipped, Output: tracker.Output{Report: "the repo has no CI config"}}

		return f.EndAwait(ctx, i, &st, &end)
	}

	return f.takeEarly(ctx, i.ID, &st)
}

// markReady takes the MR out of draft with its reviewer as ci passes or is skipped, until that once worked; a running
// ReadyLinked call records its own result.
func (f *Flow) markReady(ctx context.Context, i *tracker.Item) {
	if f.readying[i.ID] {
		return
	}

	all, err := f.db().AllSteps(ctx, i.ID)
	if err != nil || !readyDue(i, all) || !f.reviewerPicked(ctx, i) {
		return
	}

	f.readied(ctx, i, f.forge.Ready(ctx, i.MR, i.Extra.Reviewers()))
}

// ReadyLinked readies, outside the tick, an MR linked after its ci step ended skipped, as no CI pass follows.
func (f *Flow) ReadyLinked(ctx context.Context, i *tracker.Item) {
	if i.Kind != tracker.KindPart || !slices.Contains(tracker.OpenStates(), i.State) || i.SHA != "" || i.Extra.Ready ||
		f.readying[i.ID] {
		return
	}

	all, err := f.db().AllSteps(ctx, i.ID)
	if err != nil || !readyDue(i, all) {
		return
	}

	if ci := flow.LastEnded(all, tracker.StepCI); ci == nil || ci.Result != tracker.ResSkipped || !f.reviewerPicked(ctx, i) {
		return
	}

	item := *i

	f.readying[item.ID] = f.h.Aside(ctx, fmt.Sprintf("ready #%d", item.ID), func(wctx context.Context) error {
		return f.forge.Ready(wctx, item.MR, item.Extra.Reviewers())
	}, func(dctx context.Context, err error) {
		delete(f.readying, item.ID)
		f.readied(dctx, &item, err)

		// A wake after a failure would retry at once, over and over.
		if err == nil {
			f.h.Wake()
		}
	})
}

// readyDue says the part pushed an MR that has a draft, is not yet ready and is not kept in draft.
func readyDue(i *tracker.Item, all []tracker.Step) bool {
	return !i.Extra.Ready && !i.Extra.KeepDraft && i.MR != "" && MRDraft(all) != nil &&
		flow.Count(all, tracker.StepShip, tracker.ResPushed) > 0
}

// reviewerPicked says the part's MR may leave draft, and warns when it may not.
func (f *Flow) reviewerPicked(ctx context.Context, i *tracker.Item) bool {
	if i.Extra.Reviewer != "" || f.repos.NoReview(i.Repo) {
		return true
	}

	f.readyFailed(ctx, i, "no reviewer picked: "+i.MR+" stays a draft")

	return false
}

// readied records how taking the part's MR out of draft ended.
func (f *Flow) readied(ctx context.Context, i *tracker.Item, err error) {
	if err != nil {
		f.readyFailed(ctx, i, "ready failed, retried later; "+i.MR+" stays a draft: "+err.Error())

		return
	}

	f.h.ReadyFailure(ctx, i.ID, "")

	if err := f.db().SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) { x.Ready = true }); err != nil {
		f.h.Problem(ctx, i.ID, "ready: "+err.Error())
	}
}

// readyFailed warns once per text, though a waiting part is unflagged on every tick.
func (f *Flow) readyFailed(ctx context.Context, i *tracker.Item, text string) {
	if f.h.ReadyFailure(ctx, i.ID, text) {
		f.warn(ctx, i, text)
	}
}

// warn records a problem the part goes on with and tells the leader of it once.
func (f *Flow) warn(ctx context.Context, i *tracker.Item, text string) {
	if f.h.Problem(ctx, i.ID, text) {
		f.h.Tell(ctx, i, fmt.Sprintf("#%d: %s", i.ID, text))
	}
}

// CILogs is the code prompt's line on the CI or make failure it fixes, "" when the step before failed neither.
func (f *Flow) CILogs(steps []tracker.Step) string {
	root := f.h.Paths().Root

	last := flow.LastEnded(steps, "")
	if last != nil && last.Step == tracker.StepMake && last.Result == tracker.ResFailed {
		return "The make targets patrol runs after the review failed: " + last.Output.Report + "; read its log " +
			filepath.Join(root, last.Output.Log) + " and fix the cause.\n"
	}

	if last == nil || last.Step != tracker.StepCI || last.Result != tracker.ResFailed {
		return ""
	}

	var logs []string
	for l := range strings.FieldsSeq(last.Output.Log) {
		logs = append(logs, filepath.Join(root, l))
	}

	if last.Output.Report == NoPipelineReport {
		return "The MR got no pipeline within the CI grace: the repo's CI rules start none for this change; " +
			"read them (the repo's AGENTS.md and .gitlab-ci.yml) and make the change one they run.\n"
	}

	if len(logs) == 0 {
		return "The MR's CI failed; patrol saved no log of it. Find the cause from the change.\n"
	}

	return "The MR's CI failed: read its logs " + strings.Join(logs, ", ") + " and fix the cause.\n"
}

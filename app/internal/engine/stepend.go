package engine

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

// StepHooks is the tick's Settle: parts and reviews settle on engine bodies, an issue's step goes to Issues.
func (r *Engine) StepHooks() *Settle {
	return &Settle{
		Read: r.stepRead, Slow: r.settledSlow, Stopped: r.stepStopped, Results: Results,
		Moved:  func(what string, e *StepEnd, from time.Time) { r.TickMove(what, e.Kind, e.Item, from) },
		Extra:  func(context.Context, *tracker.Step) (string, error) { return "", nil },
		Launch: r.stepLaunch, Check: r.stepCheck, File: r.stepFile, Tree: r.stepTree,
		Snapshot: r.SnapshotReviewed, Timeout: r.StepTimeout, TimeoutResult: r.timeoutResult,
	}
}

// issueSide says the item's step goes to the issue flow.
func (r *Engine) issueSide(kind tracker.Kind) bool {
	return kind == tracker.KindIssue && r.issues != nil
}

func (r *Engine) stepRead(ctx context.Context, st *tracker.Step, i *tracker.Item, stop bool) EndFound {
	if r.issueSide(i.Kind) {
		return r.issues.StepRead(ctx, st, i, stop)
	}

	return r.ReadEnd(ctx, st, i, stop, func(ctx context.Context, f *EndFound) {
		r.ReadReviewed(ctx, st, i, f)

		if i.Kind == tracker.KindPart && st.Step == tracker.StepDraft {
			r.parts.ReadDraft(ctx, st, i)
		}
	})
}

// ReadReviewed reads into f the commit an issue's or part's answered review round reviewed.
func (r *Engine) ReadReviewed(ctx context.Context, st *tracker.Step, i *tracker.Item, f *EndFound) {
	if snapshots(st, i) && f.Log.Answer != nil {
		f.Reviewed, f.ReviewErr = r.ReviewedCommit(ctx, i, st.ID)
	}
}

// stepLaunch starts a rerun step's session; an issue's computes its own prompt addition.
func (r *Engine) stepLaunch(ctx context.Context, st *tracker.Step, extra string) error {
	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return err
	}

	if r.issueSide(i.Kind) {
		return r.issues.StepStart(ctx, st)
	}

	return r.launchItem(ctx, st, extra)
}

// stepCheck checks an answered end against the plan and the review contract, then applies it.
func (r *Engine) stepCheck(ctx context.Context, st *tracker.Step, kind tracker.Kind, end *tracker.End, f *EndFound,
) (refused, err error) {
	r.PlanCheck(ctx, st, kind, end, f.Changed)

	if r.issueSide(kind) {
		return r.issues.StepEnd(ctx, st, end, f)
	}

	if err := Normalize(st, kind, end, nil); err != nil {
		return nil, err
	}

	return CheckQuestions(end), r.Apply(ctx, st, kind, end)
}

// stepFile lists in a review's report the unrun checks no MR CI job runs, and files the others unless the item is
// another person's MR.
func (r *Engine) stepFile(ctx context.Context, st *tracker.Step, kind tracker.Kind, end *tracker.End) {
	if st.Step != tracker.StepReview {
		return
	}

	var (
		other []tracker.Unrun
		noCI  strings.Builder
	)

	for _, u := range end.Output.Unrun {
		if strings.Contains(strings.ToLower(u.Cause), strings.ToLower(contract.UnrunNoCI)) {
			fmt.Fprintf(&noCI, "\n- %s `%s`: %s", strings.TrimSpace(u.Repo), strings.TrimSpace(u.Check), contract.UnrunNoCI)
		} else {
			other = append(other, u)
		}
	}

	if noCI.Len() > 0 {
		end.Output.Report += "\n" + noCI.String()
	}

	if kind != tracker.KindReview {
		r.FileUnrun(ctx, st, other)
	}
}

// stepTree keeps the tree and base the end flight read, an issue's as its StepEnd refreshed them; a conflict re-reads a
// part's or review's tree.
func (r *Engine) stepTree(ctx context.Context, _ *tracker.Step, i *tracker.Item, end *tracker.End, f *EndFound,
) (tree, base string) {
	if r.issueSide(i.Kind) || f.Read && len(end.Output.Conflict) == 0 {
		return f.Tree, f.Base
	}

	tree, _ = r.CheckoutState(ctx, i)

	return tree, ""
}

// stepStopped ends an issue's preview after a design or mockup step.
func (r *Engine) stepStopped(ctx context.Context, st *tracker.Step) {
	if r.issues != nil && IsDesign(st.Step) {
		r.issues.StepStop(ctx, st)
	}
}

// settledSlow names in the tick line the item of a step whose settle took SlowMove or more.
func (r *Engine) settledSlow(ctx context.Context, item int64, from time.Time) {
	if !r.Ticking() || time.Since(from) < SlowMove {
		return
	}

	kind := tracker.Kind("item")
	if i, err := r.t.Get(ctx, item); err == nil {
		kind = i.Kind
	}

	r.TickMove("settle", kind, item, from)
}

// timeoutResult is lost, to rerun, for an issue's code step whose previous code round did not already time out as lost.
func (r *Engine) timeoutResult(ctx context.Context, st *tracker.Step) (string, error) {
	if st.Step != tracker.StepCode {
		return tracker.ResStopped, nil
	}

	i, err := r.t.Get(ctx, st.Item)
	if err != nil || i.Kind != tracker.KindIssue {
		return tracker.ResStopped, err
	}

	steps, err := r.t.AllSteps(ctx, st.Item)
	if err != nil {
		return "", err
	}

	if prev := PreviousCode(steps, st.Attempt); prev != nil && prev.Result == tracker.ResLost && TimedOut(prev) {
		return tracker.ResStopped, nil
	}

	return tracker.ResLost, nil
}

// TimedOut says the time limit ended the step.
func TimedOut(st *tracker.Step) bool {
	return (st.Result == tracker.ResLost || st.Result == tracker.ResStopped) &&
		strings.HasPrefix(st.Output.Report, TimeoutReport)
}

// PreviousCode is the newest ended code step of the attempt in steps.
func PreviousCode(steps []tracker.Step, attempt int) *tracker.Step {
	return PreviousStep(steps, tracker.StepCode, attempt)
}

// PreviousStep is the newest ended step of the kind step of the attempt in steps.
func PreviousStep(steps []tracker.Step, step string, attempt int) *tracker.Step {
	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Step == step && s.Attempt == attempt && s.Ended != 0 {
			return s
		}
	}

	return nil
}

// SnapshotReviewed keeps the tree an issue or part review round with a verdict read, as f committed it; any other keeps
// the earlier one.
func (r *Engine) SnapshotReviewed(ctx context.Context, st *tracker.Step, i *tracker.Item, result string, f *EndFound) {
	if !snapshots(st, i) || result != tracker.ResClean && result != tracker.ResFindings {
		return
	}

	err := f.ReviewErr

	switch {
	case err != nil:
	case f.Reviewed == "":
		err = r.MarkReviewed(ctx, i, st.ID)
	default:
		err = r.PinReviewed(ctx, i, f.Reviewed)
	}

	if err != nil {
		r.Errorf(ctx, "runner-step", err, "runner: #%d reviewed snapshot: %v", st.Item, err)
	}
}

// snapshots says the step is an issue's or part's review round, whose verdict keeps the tree it read.
func snapshots(st *tracker.Step, i *tracker.Item) bool {
	return i.Kind != tracker.KindReview && st.Step == tracker.StepReview
}

// PlanCheck records the changed files outside the plan on an issue's or part's done code step, the one place they are
// checked.
func (r *Engine) PlanCheck(ctx context.Context, st *tracker.Step, kind tracker.Kind, end *tracker.End, changed []string) {
	if st.Step == tracker.StepCode && kind != tracker.KindReview && end.Result == tracker.ResDone {
		end.Output.Findings, end.Output.Granted = r.OutsideOf(ctx, st.Item, kind, changed)
	}
}

// Normalize normalizes a review's findings by the contract, the waived checks apart, and sets clean or findings from
// what it kept.
func Normalize(st *tracker.Step, kind tracker.Kind, end *tracker.End, waived []string) error {
	mode, ok := ReviewMode(kind, st.Step)
	if !ok {
		return nil
	}

	out := &end.Output

	kept, dropped, err := contract.Normalize(mode, out.Findings, out.OK, waived...)
	if err != nil {
		return err
	}

	out.Findings, out.Dropped, end.Result = kept, dropped, tracker.ResFindings
	if len(kept) == 0 {
		end.Result = tracker.ResClean
	}

	return nil
}

// OutsideOf is a blocker for each changed file that no plan of the current attempt, else the groom, names, and the
// files outside it a blocker briefed to the coder named, now or in an earlier round; a failed read finds none.
func (r *Engine) OutsideOf(
	ctx context.Context, id int64, kind tracker.Kind, changed []string,
) (findings []contract.Finding, granted []string) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return nil, nil
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return nil, nil
	}

	outside := contract.Outside(changed, tracker.PlannedPaths(steps, i.Files), contract.Generated(os.DirFS(r.Checkout(kind).Dir(&i))))
	briefed := tracker.BriefedBlockers(steps)

	for _, f := range outside {
		switch {
		case slices.ContainsFunc(steps, func(s tracker.Step) bool { return grants(&s, f.Path) }):
		case contract.Named(briefed, f.Path):
			granted = append(granted, f.Path)
		default:
			findings = append(findings, f)
		}
	}

	return findings, granted
}

// grants says the done code step s was granted path outside the plan.
func grants(s *tracker.Step, path string) bool {
	return s.Step == tracker.StepCode && s.Result == tracker.ResDone && slices.Contains(s.Output.Granted, path)
}

package engine

import (
	"context"
	"os"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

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

// PlanCheck records the changed files outside the plan on an issue's or part's done code step, the one place they are
// checked, and an issue's changed files.
func (r *Engine) PlanCheck(ctx context.Context, st *tracker.Step, kind tracker.Kind, end *tracker.End, changed []string) {
	if st.Step == tracker.StepCode && kind != tracker.KindReview && end.Result == tracker.ResDone {
		out := &end.Output
		out.Findings, out.Granted, out.GrantedBy = r.OutsideOf(ctx, st.Item, kind, changed, out.ExtraFiles)

		if kind == tracker.KindIssue {
			out.Changed = changed
		}
	}
}

// OutsideOf blocks each changed file that no plan, else the groom, names and no grant covers. An issue's ordinary files
// are all granted, a protected or risky one by the groom, a briefed blocker or picked finding; applied proposals pass.
func (r *Engine) OutsideOf(
	ctx context.Context, id int64, kind tracker.Kind, changed []string, extra []tracker.ExtraFile,
) (findings []contract.Finding, granted []string, by map[string]tracker.FileGrant) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return nil, nil, nil
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return nil, nil, nil
	}

	planned := tracker.PlannedPaths(steps, i.Files)
	wt := r.Checkout(kind).Dir(&i)
	outside := contract.Outside(changed, planned, contract.Generated(os.DirFS(wt)), tracker.Extendable)
	blockers := tracker.BriefedBlockers(steps)

	var picked, riders []contract.Finding

	if required, err := r.t.RequiredFindings(ctx, id, steps); err == nil {
		picked = asBlockers(required)
	}

	if accepted, err := r.t.AcceptedFindings(ctx, id); err == nil {
		riders = asBlockers(tracker.BriefedRiders(steps, accepted))
	}

	coder := coderGrants(steps)
	applied := r.appliedPaths(ctx, &i)

	for k := range outside {
		f := &outside[k]

		if applied[f.Path] || slices.ContainsFunc(steps, func(s tracker.Step) bool { return grants(&s, f.Path) }) {
			continue
		}

		var g tracker.FileGrant

		switch {
		case namedBy(blockers, f.Path, tracker.GrantBlocker, &g):
		case namedBy(picked, f.Path, tracker.GrantPicked, &g):
		case tracker.Extendable(f.Path) && namedBy(riders, f.Path, tracker.GrantShould, &g):
		case i.Kind == tracker.KindIssue && tracker.Extendable(f.Path):
			g.By = tracker.GrantOpen
		case coder < tracker.MaxExtraFiles && tracker.Extendable(f.Path) && askedBy(extra, f.Path, &g):
			coder++
		default:
			if !tracker.Extendable(f.Path) && askedBy(extra, f.Path, &g) {
				f.Text = "is protected or risky: `extra_files` cannot take it"
				f.Fix = "end with `question`, the file in `needs`, or revert it"
			}

			findings = append(findings, *f)

			continue
		}

		if by == nil {
			by = map[string]tracker.FileGrant{}
		}

		granted, by[f.Path] = append(granted, f.Path), g
	}

	return findings, granted, by
}

// asBlockers are copies of findings as blockers, the only severity contract.Named matches.
func asBlockers(findings []contract.Finding) []contract.Finding {
	out := slices.Clone(findings)
	for k := range out {
		out[k].Severity = contract.SeverityBlocker
	}

	return out
}

// namedBy sets g to the grant of source by when a finding names path.
func namedBy(findings []contract.Finding, path, by string, g *tracker.FileGrant) bool {
	k := slices.IndexFunc(findings, func(f contract.Finding) bool { return contract.Named([]contract.Finding{f}, path) })
	if k < 0 {
		return false
	}

	*g = tracker.FileGrant{By: by, Why: findings[k].Text}

	return true
}

// askedBy sets g to the coder's grant when extra lists path with a why.
func askedBy(extra []tracker.ExtraFile, path string, g *tracker.FileGrant) bool {
	k := slices.IndexFunc(extra, func(e tracker.ExtraFile) bool { return e.Path == path && strings.TrimSpace(e.Why) != "" })
	if k < 0 {
		return false
	}

	*g = tracker.FileGrant{By: tracker.GrantCoder, Why: extra[k].Why}

	return true
}

// coderGrants counts the distinct files the attempt's done code steps got by the coder's own ask.
func coderGrants(steps []tracker.Step) int {
	seen := map[string]bool{}

	for k := range steps {
		for p, g := range steps[k].Output.GrantedBy {
			if g.By == tracker.GrantCoder && grants(&steps[k], p) {
				seen[p] = true
			}
		}
	}

	return len(seen)
}

// appliedPaths are the files an applied proposal wrote into the part's worktree; a failed read finds none.
func (r *Engine) appliedPaths(ctx context.Context, i *tracker.Item) map[string]bool {
	if r.proposals == nil || i.Kind != tracker.KindPart || i.Task == "" {
		return nil
	}

	list, err := r.proposals.List(ctx, proposal.Filter{Task: i.Task, States: []proposal.State{proposal.Applied}})
	if err != nil {
		return nil
	}

	out := map[string]bool{}

	for _, p := range list {
		if p.Target == proposal.Repo && p.Repo == i.Repo && p.Branch == i.Branch {
			out[p.Path] = true
		}
	}

	return out
}

// grants says the done code step s was granted path outside the plan.
func grants(s *tracker.Step, path string) bool {
	return s.Step == tracker.StepCode && s.Result == tracker.ResDone && slices.Contains(s.Output.Granted, path)
}

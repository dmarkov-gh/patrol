package issueflow

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/gate"
	"patrol/internal/tracker"
)

var errUnlistedVerb = errors.New("plan: a prompt names an unlisted command")

// applyIssue stores what an issue's step produced: a groom, a plan, a settled code step's land, shots.
func (r *Runner) applyIssue(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	switch st.Step {
	case tracker.StepGroom:
		return cycleRefused(r.applyGroom(ctx, st, end))
	case tracker.StepPlan:
		return r.ApplyPlan(ctx, st, end, r.checkPromptVerbs)
	case tracker.StepCode:
		if r.settlesCode(ctx, st.Item, end.Result) {
			return r.applyCode(ctx, st.Item, end)
		}
	case tracker.StepMockup, tracker.StepDesign:
		return r.addShots(ctx, st, r.runDir(st), end.Output.Shots)
	}

	return nil
}

// featureFiles are the Go files where a feature declares its grants; its tests grant nothing.
const featureFiles = "app/features/*/*.go"

const (
	agentsFile   = "app/internal/agents/agents.yml"
	profilesFile = "app/internal/roles/profiles.go"
)

func grantsFile(f string) bool {
	f = path.Clean(f)
	if f == agentsFile || f == profilesFile {
		return true
	}

	ok, _ := path.Match(featureFiles, f)

	return ok && !strings.HasSuffix(f, "_test.go")
}

// checkPromptVerbs refuses a plan that puts into a prompt a patrol command its step may not run, without a file that grants it.
func (r *Runner) checkPromptVerbs(p *tracker.Plan) error {
	if err := p.Check(false); err != nil {
		return err
	}

	if slices.ContainsFunc(p.Paths(), grantsFile) {
		return nil
	}

	for _, f := range p.Files {
		if role, calls := gate.UnlistedCalls(r.sessions.Models().Roles(), f.Path, f.Change); len(calls) > 0 {
			return fmt.Errorf("%w: %s names patrol %s, which the %s step may not run: add the file that grants "+
				"the verb to `files` (`%s` except `_test.go`, `%s` or `%s`), or, if the prompt does not gain this command, "+
				"word `change` without the patrol prefix", errUnlistedVerb, f.Path, strings.Join(calls[0], " "), role,
				featureFiles, agentsFile, profilesFile)
		}
	}

	return nil
}

// settlesCode says an issue's code step that ended with result goes through applyCode.
func (r *Runner) settlesCode(ctx context.Context, id int64, result string) bool {
	return result == tracker.ResDone || result == tracker.ResBlocked && len(r.conflicted(ctx, id)) > 0
}

// applyCode copies the proposed files in and settles a conflict with main; one left unresolved ends the step blocked,
// and a blocked step stays so. The lane's migrations then get stamps past main's newest.
func (r *Runner) applyCode(ctx context.Context, id int64, end *tracker.End) error {
	if err := r.syncProposed(ctx, id); err != nil {
		return err
	}

	files := r.conflicted(ctx, id)
	if len(files) == 0 {
		return r.restampCoded(ctx, id)
	}

	end.Output.Conflict = files

	left, err := r.resolveConflict(ctx, id)
	if err != nil {
		return err
	}

	if len(left) > 0 {
		end.Result = tracker.ResBlocked

		return nil
	}

	r.noteResolved(ctx, id, files)

	if err := r.restampCoded(ctx, id); err != nil {
		return err
	}

	r.keepResolution(ctx, id, &end.Output)

	return nil
}

// keepResolution stores what the resolved conflict set aside and repatched; on a read error nothing carries over it.
func (r *Runner) keepResolution(ctx context.Context, id int64, out *tracker.Output) {
	edits, err := r.localEdits(ctx, id)

	var res *flow.Resolution
	if err == nil {
		res, err = r.resolution(ctx, id, edits)
	}

	if err != nil {
		r.errorf(ctx, "runner-resolution", err, "#%d: resolution: %v", id, err)

		return
	}

	if res != nil {
		out.SetAside, out.Repatched = res.Tree, res.Files
	}
}

// noteResolved tells the conversation which files the coder resolved and which protected or risky ones changed in patch.
func (r *Runner) noteResolved(ctx context.Context, id int64, files []string) {
	changed, _, err := r.state(ctx, id)
	if err != nil {
		r.errorf(ctx, "runner-note", err, "#%d: conversation note: %v", id, err)

		return
	}

	var guarded []string

	for _, p := range changed {
		if (tracker.Protected(p) || tracker.Risky(p)) && !r.unchangedSince(ctx, id, conflictRef(id), 0, []string{p}) {
			guarded = append(guarded, p)
		}
	}

	text := "The coder resolved the conflict in " + strings.Join(files, ", ") + "; "
	if len(guarded) == 0 {
		text += "no protected or risky file changed"
	} else {
		text += "protected or risky files whose patch changed: " + strings.Join(guarded, ", ")
	}

	r.note(ctx, id, text)
}

// applyAmend stores the lead's rewritten card of a taken issue and says in the conversation whether it changed.
func (r *Runner) applyAmend(ctx context.Context, id int64, end *tracker.End) error {
	if end.Output.Groom == nil {
		return fmt.Errorf("%w: groomed without a groom", errNoResult)
	}

	var was tracker.Groom
	if err := r.t.LatestInto(ctx, id, tracker.DocGroom, &was); err == nil {
		end.Output.Groom.Deps, end.Output.Groom.Related, end.Output.Groom.DroppedDeps = was.Deps, was.Related, was.DroppedDeps
	}

	err := r.markVerified(ctx, id, end.Output.Verified, slices.Concat(was.Deps, end.Output.Deps))
	if err != nil {
		return err
	}

	changed, err := r.t.Rewrite(ctx, id, tracker.RoleLead, end.Output.Groom, end.Output.Deps)
	if err != nil {
		return err
	}

	if changed {
		r.noteKind(ctx, id, tracker.CmtRewrote, nil, end.Output.Report)
	} else {
		r.noteKind(ctx, id, tracker.CmtHolds, nil, end.Output.Report)
	}

	return r.noteWaiting(ctx, id)
}

// noteWaiting says in the conversation that an amend sent the issue to wait on deps.
func (r *Runner) noteWaiting(ctx context.Context, id int64) error {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.State == tracker.StateWaiting && i.Waiting.Reason == tracker.WaitDep {
		r.forget(ctx, id)
		r.note(ctx, id, "The issue waits on "+i.Waiting.Ref+" and returns to work on this card once they land.")
	}

	return nil
}

// amendDeps puts the open issues a later attempt's back names into the newest groom as deps; the issue then waits and
// the step ends groomed, so the flow does not hand the back to the leader.
func (r *Runner) amendDeps(ctx context.Context, id int64, deps []int64, end *tracker.End) error {
	var was tracker.Groom
	if err := r.t.LatestInto(ctx, id, tracker.DocGroom, &was); err != nil {
		if errors.Is(err, tracker.ErrNoDoc) {
			return nil
		}

		return err
	}

	if err := r.markVerified(ctx, id, end.Output.Verified, slices.Concat(was.Deps, deps)); err != nil {
		return err
	}

	if _, err := r.t.Amend(ctx, id, tracker.RoleLead, &was, deps); err != nil {
		return err
	}

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if i.State != tracker.StateWaiting {
		end.Output.Deps = nil

		return nil
	}

	end.Result, end.Output.Groom = tracker.ResGroomed, nil

	return r.noteWaiting(ctx, id)
}

func (r *Runner) applyGroom(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	id, out := st.Item, &end.Output
	if end.Result == tracker.ResGroomed || end.Result == tracker.ResBack {
		if err := r.t.RefuseCycle(ctx, id, out.Deps); err != nil {
			return err
		}
	}

	r.fileAsides(ctx, st, out.Issues)

	if end.Result == tracker.ResGroomed {
		if err := r.blockOthers(ctx, st, out); err != nil {
			return err
		}
	}

	if st.Attempt > 0 && end.Result == tracker.ResGroomed {
		return r.applyAmend(ctx, id, end)
	}

	if end.Result != tracker.ResGroomed {
		return r.groomSettles(ctx, st, end)
	}

	if out.Groom == nil {
		return fmt.Errorf("%w: groomed without a groom", errNoResult)
	}

	if err := r.groomLinks(ctx, id, out); err != nil {
		return err
	}

	return r.t.PutGroom(ctx, id, tracker.RoleLead, out.Groom)
}

// groomSettles carries out a groom that grooms nothing: a back waits on its deps, a split, merge or wontfix settles the
// issue.
func (r *Runner) groomSettles(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	switch out := &end.Output; end.Result {
	case tracker.ResBack:
		if len(out.Deps) == 0 {
			return fmt.Errorf("%w: a back names the open issues it waits on in deps; answer merge or wontfix instead", errNoResult)
		}

		return r.waitBack(ctx, st, end)
	case tracker.ResSplit:
		return r.split(ctx, st, out)
	case tracker.ResMerge:
		return r.applyMerge(ctx, st, end)
	case tracker.ResWontfix:
		return r.applyWontfix(ctx, st.Item, out)
	}

	return nil
}

// groomLinks records what a groom ties the issue to: its triaged links, verified deps and approvals.
func (r *Runner) groomLinks(ctx context.Context, id int64, out *tracker.Output) error {
	if err := r.triageLinks(ctx, id, out.Groom, out.Deps...); err != nil {
		return err
	}

	if err := r.markVerified(ctx, id, out.Verified, out.Groom.Deps); err != nil {
		return err
	}

	return r.addApprovals(ctx, id, out.Approve)
}

// addApprovals adds the approvals a step returned as BIND:BY; a malformed one refuses the answer.
func (r *Runner) addApprovals(ctx context.Context, id int64, list []string) error {
	add, err := tracker.ParseApprovals(list)
	if err != nil {
		return err
	}

	return r.t.AddApprovals(ctx, id, add)
}

// waitBack makes the issue wait on the open issues a back names; with none open it is a plain send-back.
func (r *Runner) waitBack(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	out := &end.Output
	if len(out.Deps) == 0 {
		return nil
	}

	if st.Attempt > 0 {
		return r.amendDeps(ctx, st.Item, out.Deps, end)
	}

	if err := r.markVerified(ctx, st.Item, out.Verified, out.Deps); err != nil {
		return err
	}

	waiting, err := r.t.WaitBack(ctx, st.Item, tracker.RoleLead, out.Deps)
	if err != nil {
		return err
	}

	if !waiting {
		out.Deps = nil
	}

	return nil
}

// triageLinks puts into the lead's groom the filed deps, named, and the deps and related issues of the last accepted triage.
func (r *Runner) triageLinks(ctx context.Context, id int64, g *tracker.Groom, named ...int64) error {
	if err := r.t.UnpassDeps(ctx, id, named); err != nil {
		return err
	}

	filed, err := r.t.Filed(ctx, id)
	if err != nil {
		return err
	}

	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		return err
	}

	var (
		deps     = slices.Concat(filed.Deps, g.Deps)
		verified []int64
	)

	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Step == tracker.StepTriage && s.Result == tracker.ResAccept {
			deps, g.Related, verified = slices.Concat(filed.Deps, s.Output.Deps), s.Output.Related, s.Output.Verified

			break
		}
	}

	deps = append(deps, named...)

	var was tracker.Groom
	if err = r.t.LatestInto(ctx, id, tracker.DocGroom, &was); err != nil && !errors.Is(err, tracker.ErrNoDoc) {
		return err
	}

	dropped := slices.Concat(was.DroppedDeps, filed.DroppedDeps)
	slices.Sort(dropped)
	g.DroppedDeps = slices.Compact(dropped)

	if deps, err = r.t.KeptDeps(ctx, id, deps, g.DroppedDeps); err != nil {
		return err
	}

	slices.Sort(deps)

	if g.Deps, err = r.acyclic(ctx, id, slices.Compact(deps), slices.Concat(named, g.Deps)); err != nil {
		return err
	}

	return r.markVerified(ctx, id, verified, g.Deps)
}

// markVerified marks the ones of verified that are among deps.
func (r *Runner) markVerified(ctx context.Context, id int64, verified, deps []int64) error {
	verified = slices.DeleteFunc(slices.Clone(verified), func(d int64) bool { return !slices.Contains(deps, d) })

	return r.t.MarkVerified(ctx, id, verified)
}

const minSplitParts = 2

// split files the parts of a triage or groom split, each with its level and approvals, and merges the issue into the
// first, all or nothing; the open issues a part blocks wait for it, and a groom's part waits only on the issue's filed
// deps and the parts its after names.
func (r *Runner) split(ctx context.Context, st *tracker.Step, out *tracker.Output) error {
	id := st.Item

	if len(out.Parts) < minSplitParts {
		return fmt.Errorf("%w: a split names %d parts, not %d or more", errNoResult, len(out.Parts), minSplitParts)
	}

	items, err := r.splitItems(ctx, st, out)
	if err != nil {
		return err
	}

	var blocked []int64

	for k := range items {
		if berr := r.stopBlocked(ctx, st, items[k].Blocks, 0, partVia(items, k)); berr != nil {
			return berr
		}

		blocked = append(blocked, items[k].Blocks...)
	}

	ids, err := r.t.Split(ctx, id, stepActor(st), tracker.CmtSplit, out.Report, items)
	if err != nil {
		return cycleRefused(err)
	}

	r.blocked(ctx, blocked)

	for k, part := range ids {
		r.settlePart(ctx, st, part, &out.Parts[k])
	}

	return r.removeWorktree(ctx, id)
}

// fileAsides files the issues a step returned for work outside its own, each for triage; a refused one is only logged.
func (r *Runner) fileAsides(ctx context.Context, st *tracker.Step, list []tracker.Aside) {
	for _, a := range list {
		n := tracker.NewItem{Category: tracker.Category(a.Kind), Origin: tracker.OriginSteward, Title: a.Title,
			Body: a.Body, FiledBy: st.Item, FiledStep: st.Step}
		if _, err := r.t.File(ctx, &n); err != nil {
			r.errorf(ctx, "runner-aside", err, "#%d %s: issue %q: %v", st.Item, st.Step, a.Title, err)
		}
	}
}

// splitItems are the split's parts to file, each with its deps, level and the issue's approvals.
func (r *Runner) splitItems(ctx context.Context, st *tracker.Step, out *tracker.Output) ([]tracker.NewItem, error) {
	id := st.Item

	i, err := r.t.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	filed, err := r.t.Filed(ctx, id)
	if err != nil {
		return nil, err
	}

	items := make([]tracker.NewItem, 0, len(out.Parts))

	for k := range out.Parts {
		p := &out.Parts[k]

		deps := slices.Clone(p.Deps)

		switch st.Step {
		case tracker.StepGroom:
			deps = slices.DeleteFunc(deps, func(d int64) bool { return !slices.Contains(filed.Deps, d) })
		case tracker.StepTriage:
			deps = append(deps, p.CardAfter...)
		}

		slices.Sort(deps)

		level, levelBy := i.Level, i.LevelBy
		if st.Step == tracker.StepTriage && r.lvl().Known(p.Level) {
			level, levelBy = p.Level, tracker.RoleSteward
		}

		items = append(items, tracker.NewItem{Category: i.Category, Origin: tracker.OriginSteward, Parent: id, FiledBy: id,
			FiledStep: st.Step, Title: p.Title,
			Body: p.Body + fmt.Sprintf("\n\nSplit from #%d by its %s: %s", id, st.Step, out.Report),
			Deps: slices.Compact(deps), Siblings: p.After, Blocks: p.Blocks, Level: level, LevelBy: levelBy, Approvals: bareApprovals(i.Approvals)})
	}

	return items, nil
}

// bareApprovals are the binds and approvers of list, none asked yet.
func bareApprovals(list []tracker.Approval) []tracker.Approval {
	out := make([]tracker.Approval, 0, len(list))
	for _, a := range list {
		out = append(out, tracker.Approval{Bind: a.Bind, By: a.By})
	}

	return out
}

// settlePart files a groom's part with its card as groomed, a triage's part as accepted and held for its card_after.
// A failure is only logged; a part left unaccepted is triaged as a new issue.
func (r *Runner) settlePart(ctx context.Context, st *tracker.Step, id int64, p *tracker.Split) {
	var err error

	switch {
	case st.Step == tracker.StepGroom && p.Groom != nil:
		if err = r.triageLinks(ctx, id, p.Groom); err == nil {
			err = r.t.PutGroom(ctx, id, tracker.RoleLead, p.Groom)
		}

		if err == nil {
			err = r.groomPart(ctx, st, id, p.Groom)
		}
	case st.Step == tracker.StepTriage:
		if err = r.acceptPart(ctx, st, id); err == nil {
			err = r.holdGroom(ctx, id, p.CardAfter, nil)
		}
	}

	if err != nil {
		r.errorf(ctx, "runner-split", err, "#%d split part #%d: %v", st.Item, id, err)
	}
}

// acceptPart records a triage split's part as accepted by the split's own triage, so its groom comes next.
func (r *Runner) acceptPart(ctx context.Context, st *tracker.Step, id int64) error {
	part, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{Model: st.Model, Effort: st.Effort})
	if err != nil {
		return err
	}

	end := tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Report: fmt.Sprintf("Split from #%d by its triage.", st.Item)}}
	_, err = r.t.EndStep(ctx, part.ID, &end)

	return err
}

// applyTriage retitles an accepted issue, merges a duplicate and closes the rest as wontfix.
func (r *Runner) applyTriage(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	id, out := st.Item, &end.Output

	if end.Result == tracker.ResAccept {
		if err := r.t.RefuseCycle(ctx, id, slices.Concat(out.Deps, out.CardAfter)); err != nil {
			return cycleRefused(err)
		}
	}

	r.fileInstructions(ctx, id, out)

	switch end.Result {
	case tracker.ResAccept:
		return r.triageAccept(ctx, id, out)
	case tracker.ResWontfix:
		return r.applyWontfix(ctx, id, out)
	case tracker.ResSplit:
		return r.split(ctx, st, out)
	case tracker.ResMerge:
		return r.applyMerge(ctx, st, end)
	}

	return nil
}

// fileInstructions proposes a triage's repo instructions. A refused one goes into the report with its text, and
// makes the answer unsure, so a wontfix does not drop it.
func (r *Runner) fileInstructions(ctx context.Context, id int64, out *tracker.Output) {
	for _, in := range out.Instructions {
		err := r.asks.Instruct(ctx, tracker.RoleSteward, tracker.RoleSteward, in.Target, in.Repos, in.Text, in.Detail)
		if err == nil {
			continue
		}

		r.InstructFailedf(ctx, err, "#%d: instruction for %s: %v", id, in.Target, err)

		refused := fmt.Sprintf("instruction for %s refused: %v: %s", in.Target, err, in.Text)
		r.note(ctx, id, refused)

		out.Report += "; " + refused
		out.Unsure = true
	}
}

// applyMerge merges the issue into the one its triage or groom named, what it adds as a comment there. An issue past
// its code step, one with a higher level or the user's level or Start, or one whose approvals the target cannot take,
// takes no merge: a triage keeps the issue as its own, a groom has it wait for that one and regroom. The target also
// gets its approvals, and its open step asks and the user's answers go into the comment.
func (r *Runner) applyMerge(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	id, out := st.Item, &end.Output

	done, err := r.codeDone(ctx, out.Into)
	if err != nil {
		return err
	}

	from, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	why := "its code step is done"
	if !done {
		if why, err = r.mergeKept(ctx, &from, out.Into); err != nil {
			return err
		}
	}

	switch {
	case why != "" && st.Step == tracker.StepGroom:
		end.Result, out.Deps, out.Into = tracker.ResBack, []int64{out.Into}, 0

		return r.waitBack(ctx, st, end)
	case why != "":
		return r.refuseMerge(ctx, id, end, why)
	}

	actor := tracker.RoleSteward
	if st.Step == tracker.StepGroom {
		actor = tracker.RoleLead
	}

	carried, err := r.carriedText(ctx, &from)
	if err != nil {
		return err
	}

	return r.mergeInto(ctx, id, out.Into, actor, strings.TrimSpace(out.Report+"\n\n"+carried), bareApprovals(from.Approvals)...)
}

// mergeKept is why a triage or groom merge of from into `into` is refused, "" when it goes: from has a higher level or
// the user's level or Start, or an approval `into` cannot take.
func (r *Runner) mergeKept(ctx context.Context, from *tracker.Item, into int64) (string, error) {
	target, err := r.t.Get(ctx, into)
	if err != nil {
		return "", err
	}

	if why := GroupLevels(r.lvl()).KeptFrom(from, &target); why != "" {
		return "it " + why, nil
	}

	if aerr := r.approvalsFit(ctx, from, into); aerr != nil {
		if errors.Is(aerr, tracker.ErrState) {
			return aerr.Error(), nil
		}

		return "", aerr
	}

	return "", nil
}

// mergeInto merges the issue into another with text as the comment there and the approvals added, all or nothing,
// and removes its worktree.
func (r *Runner) mergeInto(ctx context.Context, id, into int64, actor, text string, approvals ...tracker.Approval) error {
	if err := r.t.MergeInto(ctx, id, into, actor, text, approvals...); err != nil {
		return err
	}

	return r.removeWorktree(ctx, id)
}

// carryInto is Merge past its refusals: mergeInto with from's texts, its approvals added to `into`.
func (r *Runner) carryInto(ctx context.Context, from *tracker.Item, into int64, actor string) error {
	text, err := r.mergeText(ctx, from.ID)
	if err != nil {
		return err
	}

	carried, err := r.carriedText(ctx, from)
	if err != nil {
		return err
	}

	return r.mergeInto(ctx, from.ID, into, actor, text+"\n\n"+carried, bareApprovals(from.Approvals)...)
}

// approvalsFit refuses, with ErrState, an approval of from whose bind `into` gives another approver or is past, and the
// user's after:groom that `into` lacks once its groom ask is answered, as flow would never ask it.
func (r *Runner) approvalsFit(ctx context.Context, from *tracker.Item, into int64) error {
	if len(from.Approvals) == 0 {
		return nil
	}

	target, err := r.t.Get(ctx, into)
	if err != nil {
		return err
	}

	current, err := r.t.Steps(ctx, into, 0)
	if err != nil {
		return err
	}

	all, err := r.t.AllSteps(ctx, into)
	if err != nil {
		return err
	}

	asks, err := r.t.Asks(ctx, into)
	if err != nil {
		return err
	}

	answered := groomAnswered(all, asks)

	for k := range from.Approvals {
		a := &from.Approvals[k]

		past := pastBind(a.Bind, current, all) || a.Bind == tracker.BindBeforeLand && target.State == tracker.StateLanded
		if why := unfit(a, target.Approving(a.Bind), past, answered); why != "" {
			return fmt.Errorf("%w: approval %s of #%d: #%d %s", tracker.ErrState, a, from.ID, into, why)
		}
	}

	return nil
}

// unfit is why a target cannot take a, own being its approval at a's bind; "" when it can.
func unfit(a, own *tracker.Approval, past, groomAnswered bool) string {
	switch {
	case own != nil && own.By != a.By:
		return "has " + own.String()
	case past:
		return "is already past " + a.Bind
	case own == nil && groomAnswered && a.Bind == tracker.BindAfterGroom && a.By == tracker.ApproveUser:
		return "has its groom ask answered"
	}

	return ""
}

// groomAnswered says the user answered an ask on a groomed groom step.
func groomAnswered(steps []tracker.Step, asks []tracker.Ask) bool {
	return slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepGroom && s.Result == tracker.ResGroomed &&
			slices.ContainsFunc(asks, func(a tracker.Ask) bool {
				return a.Step == s.ID && a.Answered != 0 && a.AnswerKey != tracker.AnswerClosed && a.By != tracker.AuthorDeputy
			})
	})
}

// pastBind says an issue with the current attempt's steps and all its steps is past bind; no step passes before:land.
func pastBind(bind string, current, all []tracker.Step) bool {
	if bind == tracker.BindAfterGroom {
		return slices.ContainsFunc(all, func(s tracker.Step) bool {
			return s.Step == tracker.StepPlan || s.Step == tracker.StepMockup || s.Step == tracker.StepCode
		})
	}

	before, ok := strings.CutPrefix(bind, tracker.BindBefore)

	return ok && slices.ContainsFunc(current, func(s tracker.Step) bool { return s.Step == before })
}

// carriedText is from's open step asks but its approvals' ones, the user's answer texts and its approvals; read it
// before the merge closes the asks.
func (r *Runner) carriedText(ctx context.Context, from *tracker.Item) (string, error) {
	open, err := r.openStepAsks(ctx, from)
	if err != nil {
		return "", err
	}

	asks, err := r.t.Asks(ctx, from.ID)
	if err != nil {
		return "", err
	}

	approvals := make([]string, 0, len(from.Approvals))
	for k := range from.Approvals {
		approvals = append(approvals, from.Approvals[k].String())
	}

	var b strings.Builder

	writeList(&b, "step_asks", stepAskLines(open, from.Approvals))
	writeList(&b, "answers", answerLines(asks))
	writeList(&b, "approvals", approvals)

	return b.String(), nil
}

// stepAskLines are the asks of list that no open approval is waiting on.
func stepAskLines(list []tracker.StepAsk, approvals []tracker.Approval) []string {
	var out []string

	for k := range list {
		s := &list[k]

		if slices.ContainsFunc(approvals, func(a tracker.Approval) bool { return a.Open && a.Ask == s.ID }) {
			continue
		}

		var line strings.Builder

		line.WriteString(s.Bind + ": " + s.Text)

		on := ""
		if s.On != nil {
			on = s.On.String()
		}

		for _, f := range [][2]string{{"command: ", s.Command}, {"dir: ", s.Dir}, {"on: ", on}, {"delay: ", s.Delay}} {
			if f[1] != "" {
				line.WriteString("\n  " + f[0] + f[1])
			}
		}

		out = append(out, line.String())
	}

	return out
}

// answerLines are the asks answered with a text, each with it and, when the deputy answered, on whose verdict.
func answerLines(asks []tracker.Ask) []string {
	var out []string

	for k := range asks {
		if a := &asks[k]; a.Answered != 0 && a.AnswerKey != tracker.AnswerClosed && a.AnswerText != "" {
			out = append(out, a.Question+"\n  answer"+deputyTag(a)+": "+a.AnswerText)
		}
	}

	return out
}

// mergeText is the issue's `#ID title`, body, user comments, `merged` comments and the cardText of its latest groom.
func (r *Runner) mergeText(ctx context.Context, id int64) (string, error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return "", err
	}

	comments, err := r.t.Comments(ctx, id)
	if err != nil {
		return "", err
	}

	parts := []string{fmt.Sprintf("#%d %s", id, i.Title), i.Body}

	for k := range comments {
		if comments[k].Author == tracker.AuthorUser || comments[k].Kind == tracker.CmtMerged {
			parts = append(parts, comments[k].Body)
		}
	}

	var card tracker.Groom
	if err = r.t.LatestInto(ctx, id, tracker.DocGroom, &card); err != nil && !errors.Is(err, tracker.ErrNoDoc) {
		return "", err
	}

	parts = append(parts, strings.TrimSpace(cardText(&card)))

	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), "\n\n"), nil
}

// triageAccept sets an accepted issue's level, approvals and title, and holds its groom for the card_after deps.
func (r *Runner) triageAccept(ctx context.Context, id int64, out *tracker.Output) error {
	if len(out.CardAfter) > 0 {
		deps := slices.Concat(out.Deps, out.CardAfter)
		slices.Sort(deps)
		out.Deps = slices.Compact(deps)
	}

	if err := r.triageLevel(ctx, id, out); err != nil {
		return err
	}

	if err := r.addApprovals(ctx, id, out.Approve); err != nil {
		return err
	}

	if out.Title != "" {
		if err := r.t.SetTitle(ctx, id, tracker.RoleSteward, out.Title); err != nil {
			return err
		}
	}

	return r.holdGroom(ctx, id, out.CardAfter, out.Verified)
}

// holdGroom makes an issue without a groom in force wait on the open ones of deps, a verified one until done.
func (r *Runner) holdGroom(ctx context.Context, id int64, deps, verified []int64) error {
	if len(deps) == 0 {
		return nil
	}

	if groomed, err := r.t.GroomInForce(ctx, id); err != nil || groomed {
		return err
	}

	if err := r.markVerified(ctx, id, verified, deps); err != nil {
		return err
	}

	_, err := r.t.WaitBack(ctx, id, tracker.RoleSteward, deps)

	return err
}

// triageLevel sets the level an accept names as the steward's; the user's level stays, and no level keeps the one it has.
func (r *Runner) triageLevel(ctx context.Context, id int64, out *tracker.Output) error {
	if out.Level == "" || !r.lvl().Known(out.Level) {
		return nil
	}

	err := r.t.SetLevel(ctx, id, tracker.RoleSteward, out.Level, "triage")
	if errors.Is(err, tracker.ErrUserLevel) {
		return nil
	}

	return err
}

// refuseMerge turns a merge refused for why into an accept; the merge text stays in the issue's own conversation.
func (r *Runner) refuseMerge(ctx context.Context, id int64, end *tracker.End, why string) error {
	out := &end.Output
	r.note(ctx, id, fmt.Sprintf("Merge into #%d refused: %s, so this stays its own issue. Triage said: %s",
		out.Into, why, out.Report))

	out.Report += fmt.Sprintf("; merge into #%d refused: %s, kept as its own issue", out.Into, why)
	end.Result, out.Into = tracker.ResAccept, 0

	if out.Title == "" {
		return nil
	}

	return r.t.SetTitle(ctx, id, tracker.RoleSteward, out.Title)
}

// codeDone reports whether the issue is landed or has a code step that ended done: a comment on it reaches no coder.
func (r *Runner) codeDone(ctx context.Context, id int64) (bool, error) {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return false, err
	}

	if i.State == tracker.StateLanded {
		return true, nil
	}

	steps, err := r.t.AllSteps(ctx, id)
	if err != nil {
		return false, err
	}

	return slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.Result == tracker.ResDone }), nil
}

// applyWontfix closes the issue with the report as the reason; a user's child issue stays for the user's answer.
func (r *Runner) applyWontfix(ctx context.Context, id int64, out *tracker.Output) error {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return err
	}

	if out.Unsure || i.Origin == tracker.OriginUser && i.Parent != 0 {
		return nil
	}

	if _, err = r.t.AddComment(ctx, id, tracker.RoleSteward, out.Report, 0); err != nil {
		return err
	}

	if serr := r.t.SetState(ctx, id, tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}); serr != nil {
		return serr
	}

	return r.removeWorktree(ctx, id)
}

func (r *Runner) addShots(ctx context.Context, st *tracker.Step, runDir string, shots []string) error {
	return r.AddShots(ctx, st, runDir, shots)
}

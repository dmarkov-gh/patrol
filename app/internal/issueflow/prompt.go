package issueflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/linecap"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// prompt is what a step's agent reads first: where it works, then the item as its role needs it.
func (r *Runner) prompt(ctx context.Context, st *tracker.Step, i *tracker.Item, extra string) (string, error) {
	if i.Kind != tracker.KindIssue {
		return r.ItemPrompt(ctx, st, i, extra)
	}

	var b strings.Builder

	fmt.Fprintf(&b, "Issue #%d, %s step, round %d.\n", st.Item, st.Step, st.Round)

	wt := r.Worktree(st.Item)

	switch st.Step {
	case tracker.StepGroom:
		text, err := r.intakeText(ctx, st, wt)
		if err != nil {
			return "", err
		}

		expect, err := r.expectPrompt(ctx, st.Item)
		if err != nil {
			return "", err
		}

		b.WriteString(text + expect)
	case tracker.StepCode, tracker.StepReview:
		text, err := r.workPrompt(ctx, st, wt)
		if err != nil {
			return "", err
		}

		b.WriteString(text)
	case tracker.StepMockup, tracker.StepDesign:
		fmt.Fprintf(&b, "Worktree: %s; write nothing there. Save shots under %s and list them in shots. When the step ends, "+
			"patrol copies what `shots` and a step ask's `shots` name, then deletes every file in that dir that no finding's "+
			"`shot` names.\n",
			wt, r.runDir(st))
	default:
		fmt.Fprintf(&b, "Worktree: %s; %s.\n", wt, noWrite(st))
		b.WriteString(r.planBaseLine(ctx, st, wt))
	}

	notes, err := r.groomPlanNotes(ctx, st)
	if err != nil {
		return "", err
	}

	b.WriteString(notes + r.InstructionBlock(ctx, st, i))

	return r.promptTail(ctx, &b, st, i, extra)
}

// intakeText is what a groom step reads, an amend's news included.
func (r *Runner) intakeText(ctx context.Context, st *tracker.Step, wt string) (string, error) {
	text := intakePrompt(st, wt)
	if st.Step != tracker.StepGroom || st.Attempt == 0 {
		return text, nil
	}

	news, err := r.amendNews(ctx, st.Item)
	if err != nil {
		return "", err
	}

	open, err := r.openCardAsks(ctx, st.Item)

	return text + news + open, err
}

// openCardAsks lists the latest card's step asks that are still open; "" with none or no card.
func (r *Runner) openCardAsks(ctx context.Context, id int64) (string, error) {
	var card tracker.Groom
	if err := r.t.LatestInto(ctx, id, tracker.DocGroom, &card); err != nil {
		if errors.Is(err, tracker.ErrNoDoc) {
			return "", nil
		}

		return "", err
	}

	item, err := r.t.Get(ctx, id)
	if err != nil {
		return "", err
	}

	open, err := r.openStepAsks(ctx, &item)
	if err != nil {
		return "", err
	}

	held := slices.DeleteFunc(card.StepAsks, func(line tracker.StepAsk) bool {
		return !slices.ContainsFunc(open, func(a tracker.StepAsk) bool { return a.Holds(&line) })
	})

	var b strings.Builder

	writeList(&b, "The card's open step asks; return each that still holds in `step_asks` with the same text, command, "+
		"dir, bind and delay: patrol closes an open one the card no longer returns", stepAskLines(held, nil))

	return b.String(), nil
}

// filedAsksPrompt lists the issue's filed step asks, earlier attempts' included; "" with none or no source.
func (r *Runner) filedAsksPrompt(ctx context.Context, item int64) (string, error) {
	asks, err := r.asks.FiledAsks(ctx, item)
	if err != nil || len(asks) == 0 {
		return "", err
	}

	var b strings.Builder

	b.WriteString("Step asks already filed for this issue; do not return them in `step_asks` again:\n")

	for i := range asks {
		a := &asks[i]

		who := "the user"
		if a.Recipient != bus.SubscriberUser {
			who = "agent " + a.Recipient
		}

		fmt.Fprintf(&b, "- ask %d, bound %s, answered by %s, %s: %s\n", a.ID, a.Bind, who, a.State, a.Text)

		if a.Answer != "" {
			fmt.Fprintf(&b, "  Answer: %s\n", a.Answer)
		}
	}

	return b.String(), nil
}

// workPrompt is what a code or review step reads about the worktree.
func (r *Runner) workPrompt(ctx context.Context, st *tracker.Step, wt string) (string, error) {
	if st.Step == tracker.StepReview {
		if i, err := r.t.Get(ctx, st.Item); err != nil {
			return "", err
		} else if i.Shape.Pull {
			return r.pullPrompt(ctx, st)
		}

		return r.verifyPrompt(ctx, st, wt)
	}

	return r.codePrompt(ctx, st, wt)
}

// codePrompt is where and how a code step writes, with what earlier rounds and steps left it.
func (r *Runner) codePrompt(ctx context.Context, st *tracker.Step, wt string) (string, error) {
	var b strings.Builder

	fmt.Fprintf(&b, "Worktree: %s; edit only there, by absolute path.\nA protected file (.claude/ except the worker "+
		"brief, CLAUDE.md, local/), like config.yml or a Claude config, is changed only through a draft and `scripts/patrol "+
		"propose`, never by Edit or Write on the file, even when no rule denies it: for a changed existing file run "+
		"`scripts/patrol propose PATH --copy -f DRAFT` with DRAFT a new file under %s/, Edit only the changed lines of "+
		"the draft, then run `scripts/patrol propose PATH -f DRAFT -m WHY` with the file's own path; it lands with the "+
		"issue. Only a new file, or one `--copy` refuses (a Claude config), is written whole. A local/ or config.yml "+
		"draft starts from the live file (%s/…, the root's config.yml) that `--copy` takes, not from the worktree; a "+
		"renamed or dropped config key is such a proposal too. A protected file is deleted or renamed away with "+
		"`scripts/patrol propose PATH --delete -m WHY`, the new file proposed as usual. %s is not protected: edit it in the worktree.\n"+
		"`scripts/patrol propose` refuses a draft lacking lines main added; its `--drop-main` flag is only for an intended "+
		"removal.\n"+
		"A waiting proposal the card no longer wants is taken back with `scripts/patrol proposal withdraw ID` (ids: "+
		"`scripts/patrol proposal list %d`), which returns a worktree file to main's: never restore that file by hand, and "+
		"never ask the user to reject a waiting proposal, which they cannot.\n"+
		"patrol stages and commits the worktree at land, so run no `git add` or `git commit`; leave the edits in the worktree "+
		"and answer done.\n",
		wt, r.proposedDir(st.Item), r.localDir(), tracker.WorkerBrief, st.Item)
	b.WriteString(readyChecks(wt))

	item, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return "", err
	}

	moved, err := r.movedFiles(ctx, &item)
	if err != nil {
		return "", err
	}

	b.WriteString(movedPrompt(moved))

	stale, err := r.rebasedPrompt(ctx, st.Item, wt)
	if err != nil {
		return "", err
	}

	b.WriteString(stale)

	steps, err := r.t.Steps(ctx, st.Item, 0)
	if err != nil {
		return "", err
	}

	b.WriteString(timedOutPrompt(steps, st, r.StepTimeout))
	b.WriteString(removedPrompt(steps))
	b.WriteString(sketchPrompt(steps))
	b.WriteString(r.conflictPrompt(ctx, st.Item))

	red, err := r.mainRedPrompt(ctx, st.Item)
	if err != nil {
		return "", err
	}

	b.WriteString(red)

	b.WriteString(lineBoundPrompt(wt, tracker.PlannedPaths(steps, item.Files)))

	return b.String(), nil
}

// lineBoundPrompt lists the planned files near their line bound, or names a bounds.json the code step has to mend.
func lineBoundPrompt(wt string, planned []string) string {
	var files []linecap.File

	bounds, err := linecap.Load(wt)
	if err == nil {
		files, err = bounds.Near(wt, planned)
	} else if errors.Is(err, fs.ErrNotExist) {
		return ""
	}

	if err != nil {
		return fmt.Sprintf("The line bounds of the planned files are unknown, mend this: %v\n", err)
	}

	if len(files) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString("These planned files are near their line bound; a file over it fails `checks lint`, `lint:files` and " +
		"the line tests:\n")

	for _, f := range files {
		fmt.Fprintf(&b, "- %s: %d lines, bound %d; %s\n", f.Path, f.Lines, f.Bound, f.Advice)
	}

	return b.String()
}

// readyChecks is coder.md's check commands with the worktree path written in.
func readyChecks(wt string) string {
	return fmt.Sprintf("`W` in your instructions is %[1]s. Which checks are due is as your instructions say; run each "+
		"command as written, one per call, filling in only TESTS, PKG, PKGS and FILE…. Never put the worktree path in a "+
		"shell variable (`W=…`, `$W`): the gate cannot expand it, so write the path literally.\n"+
		"  make -C %[1]s ui-gen\n"+
		"  go -C %[1]s/app test "+proc.TestTags+" -trimpath -run '^(TESTS)$' ./internal/PKG\n"+
		"  scripts/patrol checks lint PKGS\n"+
		"  npm --prefix %[1]s/ui run test -- FILE…\n"+
		"  npm --prefix %[1]s/ui run lint:files -- FILE…\n"+
		"  npm --prefix %[1]s/ui run typecheck\n"+
		"  npm --prefix %[1]s/ui run format:check\n"+
		"  git -C %[1]s status --short\n", wt)
}

// rebasedPrompt names the worktree files that stand where a rebase superseded the path's latest lane proposal.
func (r *Runner) rebasedPrompt(ctx context.Context, id int64, wt string) (string, error) {
	if r.proposals == nil {
		return "", nil
	}

	list, err := r.proposals.List(ctx, proposal.Filter{Issue: id, States: []proposal.State{
		proposal.Open, proposal.Waiting, proposal.Applied, proposal.Rejected, proposal.Superseded,
	}})
	if err != nil {
		return "", err
	}

	latest := map[string]*proposal.Proposal{}

	for _, p := range list {
		if p.Target == proposal.Lane {
			latest[p.Path] = p
		}
	}

	var b strings.Builder

	for _, path := range slices.Sorted(maps.Keys(latest)) {
		if p := latest[path]; p.State == proposal.Superseded && p.Note == noteRebased {
			fmt.Fprintf(&b, "A rebase superseded proposal #%d: %s now stands; a new proposal starts from it, not from an "+
				"older draft.\n", p.ID, filepath.Join(wt, path))
		}
	}

	return b.String(), nil
}

// mainRedPrompt lists the failures known on main by the open issues, id's own aside, that fix them; "" with none.
func (r *Runner) mainRedPrompt(ctx context.Context, id int64) (string, error) {
	items, err := r.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	if err != nil {
		return "", err
	}

	var (
		list      strings.Builder
		fixesMain bool
	)

	for k := range items {
		if i := &items[k]; i.ID == id {
			fixesMain = len(i.MainRed) > 0
		} else if i.Open() && len(i.MainRed) > 0 {
			fmt.Fprintf(&list, "#%d: %s\n", i.ID, strings.Join(i.MainRed, ", "))
		}
	}

	if list.Len() == 0 {
		return "", nil
	}

	rule := "A listed Go test does not make this step `blocked`: with the rest finished, answer `done` and name it in " +
		"`report`; checks hold the issue until main moves. Any other listed failure, such as a whole command or a ui " +
		"check, is still `blocked`, with the fixing issue's number in `report`: checks hold only for Go tests.\n"
	if fixesMain {
		rule = "This issue fixes main itself, so checks do not hold it: any listed failure is still `blocked`, with the " +
			"fixing issue's number in `report`.\n"
	}

	return "Known failures on main, each with the issue that fixes it; leave them alone:\n" + list.String() + rule, nil
}

// groomPlanNotes is a plan step's filedAsksPrompt, a groom or plan step's proposalsPrompt, then lostPrompt, which a
// mockup or design step gets alone; "" for any other.
func (r *Runner) groomPlanNotes(ctx context.Context, st *tracker.Step) (string, error) {
	var (
		asks, list string
		err        error
	)

	switch st.Step {
	case tracker.StepPlan:
		asks, err = r.filedAsksPrompt(ctx, st.Item)
		if err != nil {
			return "", err
		}

		fallthrough
	case tracker.StepGroom:
		list, err = r.proposalsPrompt(ctx, st.Item, "")
		if err != nil {
			return "", err
		}
	case tracker.StepMockup, tracker.StepDesign:
	default:
		return "", nil
	}

	steps, err := r.t.Steps(ctx, st.Item, st.Attempt)

	return asks + list + lostPrompt(steps, st), err
}

// lostPrompt tells a round what went wrong in the previous round of its step when that ended lost with a report; "" otherwise.
func lostPrompt(steps []tracker.Step, st *tracker.Step) string {
	var prev *tracker.Step

	for k := range steps {
		if s := &steps[k]; s.Step == st.Step && s.Attempt == st.Attempt && s.ID < st.ID && s.Ended != 0 {
			prev = s
		}
	}

	if prev == nil || prev.Result != tracker.ResLost || prev.Output.Report == "" {
		return ""
	}

	return fmt.Sprintf("The previous %s round gave no result: %s. Answer again with that fixed.\n", st.Step, prev.Output.Report)
}

// noWrite is what a step that edits nothing may write: the plan step its sage ask, any other none.
func noWrite(st *tracker.Step) string {
	if st.Step == tracker.StepPlan {
		return fmt.Sprintf("write no file but the ask file _work/issues/ask-%d.md", st.Item)
	}

	return "write no file"
}

// planBaseLine names a plan step's diff base; "" for another step or without one.
func (r *Runner) planBaseLine(ctx context.Context, st *tracker.Step, wt string) string {
	if st.Step != tracker.StepPlan {
		return ""
	}

	base, err := r.laneBase(ctx, wt)
	if err != nil {
		return ""
	}

	return fmt.Sprintf("Base: %s. `git -C %s diff %s` is the issue's change.\n", base, wt, base)
}

// timedOutPrompt tells a code round that the time limit cut the previous one of its attempt, and with a limit above 0
// when this one may be cut; "" otherwise.
func timedOutPrompt(steps []tracker.Step, st *tracker.Step, limit time.Duration) string {
	if prev := engine.PreviousCode(steps, st.Attempt); prev == nil || !engine.TimedOut(prev) {
		return ""
	}

	note := "The time limit cut the previous code round short. Its edits are already in the worktree: do not start over; " +
		"read `git status` and the diff, finish what is left and run only the checks due.\n"
	if limit <= 0 {
		return note
	}

	deadline := time.Unix(st.Started, 0).Add(limit).UTC()

	return note + fmt.Sprintf("patrol does not cut this round before %s; a cut round returns no report. Check `date -u` "+
		"before long commands. If the work will not be finished 10 minutes before that time, answer `blocked` then, naming "+
		"what compiles, which checks passed and what is left.\n", deadline.Format(time.RFC3339))
}

// removedPrompt tells a code round after a done one what that round said the branch takes out; "" in the first round.
func removedPrompt(steps []tracker.Step) string {
	if !slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepCode && s.Ended != 0 && s.Result == tracker.ResDone
	}) {
		return ""
	}

	var b strings.Builder

	b.WriteString("The previous round's `removed`:")

	removed := flow.RemovedOf(&flow.Input{Steps: steps})
	if len(removed) == 0 {
		b.WriteString(" none")
	}

	for _, it := range removed {
		b.WriteString("\n- " + it)
	}

	b.WriteString("\nAnswer `removed` for the whole branch against main as it stands now: repeat what still goes, " +
		"drop what was restored.\n")

	return b.String()
}

// sketchPrompt tells the coder the worktree's diff is a recorded sketch to finish; "" when no done mockup step kept a Tree with a change.
func sketchPrompt(steps []tracker.Step) string {
	if !slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepMockup && s.Ended != 0 && s.Result == tracker.ResDone &&
			s.Tree != "" && s.Tree != tracker.TreeEmpty
	}) {
		return ""
	}

	return "The worktree's diff is the designer's sketch: a draft to finish, not a spec. Give it real states and motion, " +
		"tests, make its optional api fields real, and drop what the groom rejected. A new design rule becomes a lint or test, " +
		"else a line in its page's docs/ui/pages/ file, in docs/ui/design.md only when every page shares it.\n"
}

// promptTail is the engine's PromptTail after the review mode, prose and docs lines and extra.
func (r *Runner) promptTail(ctx context.Context, b *strings.Builder, st *tracker.Step, i *tracker.Item, extra string) (string, error) {
	waived, err := r.designWaived(ctx, st)
	if err != nil {
		return "", err
	}

	line := r.ReviewLine(i.Kind, st.Step, waived) + r.ProseLine(i.Kind, st.Step) + r.docsLine(i.Kind, st.Step)

	return r.PromptTail(ctx, b, st, i, line+extra)
}

// docsLine names patrol's docs to an issue step other than checks, "" for any other step.
func (r *Runner) docsLine(kind tracker.Kind, step string) string {
	if kind != tracker.KindIssue || step == tracker.StepChecks {
		return ""
	}

	return agents.DocsLine(r.paths.Root, agents.Docs())
}

// redispute is the dispute an amend cut off by a restart was started with, "" for none.
func (r *Runner) redispute(ctx context.Context, st *tracker.Step) string {
	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return ""
	}

	in, err := r.Input(ctx, &i)
	if err != nil {
		return ""
	}

	in.Steps = slices.DeleteFunc(in.Steps, func(s tracker.Step) bool { return s.ID == st.ID })
	d := flow.Next(in)

	return disputePrompt(&d)
}

// narrowPrompt limits a review to the files conflict resolutions changed; "" for any other launch. With one resolution
// base it gives the diff command of the resolution alone, else it warns that the diff holds main's changes too.
func (r *Runner) narrowPrompt(ctx context.Context, d *flow.Decision, id int64) string {
	if len(d.Narrow) == 0 {
		return ""
	}

	wt := r.Worktree(id)

	what, whose := "a conflict resolution", "the resolution"
	if d.Chain > 1 {
		what, whose = "several conflict resolutions", "the resolutions"
	}

	text := "Narrowed review: only " + what + " with main changed the change since a review round found no " +
		"blockers. Review only these files and report new findings only on lines " + whose + " changed. List each " +
		"earlier finding that is not settled in `findings` again, with its severity, path and line, whatever file it " +
		"is in; you may read a file outside the list to check it. "
	list := "- " + strings.Join(d.Narrow, "\n- ") + "\n"

	if d.Chain > 1 {
		return text + r.chainBase(ctx, d, id) + list
	}

	text += "The version before the resolution is `git -C " + wt + " show " + conflictRef(id) + ":<path>`.\n"

	if base := r.resolutionBase(ctx, id); base != "" {
		text += "What the resolution changed in a file is `git -C " + wt + " diff " + base + " -- <path>`, one plain call per " +
			"file: its changed lines are the resolution's (removed lines include the conflict markers and the side it " +
			"dropped), main's changes are not in it, and an empty diff means the resolution changed no line of that file. " +
			"`git -C " + wt + " status` lists files outside the index. Never diff against HEAD: a staged resolved new file " +
			"shows as deleted.\n"
	} else {
		text += "No snapshot of the conflict markers is left: `git -C " + wt + " diff " + conflictRef(id) + " -- <path>` compares " +
			"with the worktree, not HEAD, and also holds main's changes, so it is not the resolution alone.\n"
	}

	return text + list
}

// chainBase names the version the clean round read, the base of a review narrowed over several resolutions.
func (r *Runner) chainBase(ctx context.Context, d *flow.Decision, id int64) string {
	if d.Delta == nil || !r.ReviewedBy(ctx, &tracker.Item{ID: id, Kind: tracker.KindIssue}, d.Delta.Step) {
		return "No snapshot of the version that round read is left: read the listed files whole.\n"
	}

	git, ref := "`git -C "+r.Worktree(id), reviewedRef(id)

	return "The version that round read is " + git + " show " + ref + ":<path>`; compare a file with " + git + " diff " +
		ref + " -- <path>`, one plain call per file. That diff also holds main's changes. " + git +
		" status` lists files outside the index.\n"
}

// deltaPrompt is the engine's DeltaPrompt on an issue's lane base.
func (r *Runner) deltaPrompt(ctx context.Context, d *flow.Decision, i *tracker.Item) (text, fresh string) {
	return r.DeltaPrompt(ctx, d, i, r.laneBase)
}

// snapshotDue is the engine's SnapshotDue on an issue's lane base.
func (r *Runner) snapshotDue(ctx context.Context, i *tracker.Item, d *flow.Decision) bool {
	return r.SnapshotDue(ctx, i, d, r.laneBase, func(pctx context.Context, id int64, work func(context.Context) bool) {
		r.beginWork(id, "reviewed snapshot carry")
		r.prepAway(pctx, id, work)
	})
}

const designerPrompt = ".claude/agents/designer.md"

// lanePrompt lists the worktree's change against main for a designer, who reads a path's diff with plain git; "" when none.
func (r *Runner) lanePrompt(ctx context.Context, wt string) string {
	base, err := r.laneBase(ctx, wt)
	if err != nil {
		return ""
	}

	stat, err := proc.Git(ctx, wt, "diff", "--stat", base)
	if err != nil {
		return ""
	}

	status, err := proc.Git(ctx, wt, "status", "--short")
	if err != nil || stat == "" && status == "" {
		return ""
	}

	return "The change in the worktree " + wt + ", against main (read the files with Read and Grep under that path; " +
		"one path's diff is `git -C " + wt + " diff " + base + " -- PATH`, one plain call with no pipe or chain):\n" +
		"```\n" + stat + "\n```\nStatus, with new and uncommitted files:\n```\n" + status + "\n```\n"
}

// reviewChecksLine tells an issue's reviewer which checks ran before the review and which follow it.
const reviewChecksLine = "The coder's narrow tests and lint passed; patrol's full checks follow this review and must pass this tree " +
	"before it lands: run no tests and list none in `unrun`.\n"

// movedPrompt tells the coder which proposed files outside git changed since; "" for none.
func movedPrompt(moved []flow.MovedFile) string {
	if len(moved) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString("These proposals are stale: their live file changed after you proposed it. For each, write a new draft from " +
		"the live file, keeping the live file's changes, and run `scripts/patrol propose` again; when the live file already holds " +
		"all that is wanted, run `scripts/patrol proposal withdraw ID` instead, as `propose` refuses identical bytes:\n")

	for _, m := range moved {
		fmt.Fprintf(&b, "- proposal %d, %s\n", m.Proposal, m.Shown)
	}

	return b.String()
}

// verifyPrompt is the reviewer's worktree, the checks line, the local/ patch it lacks and the issue's proposals.
func (r *Runner) verifyPrompt(ctx context.Context, st *tracker.Step, wt string) (string, error) {
	patch, err := r.localPatchPrompt(ctx, st.Item)
	if err != nil {
		return "", err
	}

	list, err := r.proposalsPrompt(ctx, st.Item, wt)

	head := fmt.Sprintf("Worktree: %s; write no file.\n", wt)

	return head + reviewChecksLine + patch + list + r.pageFormatLine(ctx, wt) + r.checks.TestLossLine(ctx, wt), err
}

// pageFormatLine is the line the designer's prompt names main's page with, when the change edits designer.md; "" otherwise.
func (r *Runner) pageFormatLine(ctx context.Context, wt string) string {
	if r.pageFormat == "" {
		return ""
	}

	base, err := r.laneBase(ctx, wt)
	if err != nil {
		return ""
	}

	changed, err := proc.Git(ctx, wt, "diff", "--name-only", base, "--", designerPrompt)
	if err != nil || changed == "" {
		return ""
	}

	return "The designer's prompt names main's page with this line, ADDR standing for host:port:\n" + r.pageFormat
}

// proposalsPrompt lists the issue's proposals not rejected or superseded, each beside a copy of its stored bytes;
// empty without one.
func (r *Runner) proposalsPrompt(ctx context.Context, id int64, wt string) (string, error) {
	if r.proposals == nil {
		return "", nil
	}

	list, err := r.proposals.List(ctx, proposal.Filter{
		Issue: id, States: []proposal.State{proposal.Open, proposal.Waiting, proposal.Applied},
	})
	if err != nil {
		return "", err
	}

	dir := r.proposalCopiesDir(id)
	if rerr := os.RemoveAll(dir); rerr != nil {
		return "", fmt.Errorf("proposal copies of #%d: %w", id, rerr)
	}

	if len(list) == 0 {
		return "", nil
	}

	var b strings.Builder

	b.WriteString("The issue's proposals; each file named here holds the stored proposed bytes. The coder takes back a " +
		"waiting one the change no longer wants (`proposal withdraw ID`); no report asks the user to reject it:\n")

	for _, p := range list {
		line, lerr := r.proposalLine(ctx, p, dir, wt)
		if lerr != nil {
			return "", lerr
		}

		b.WriteString(line)
	}

	return b.String(), nil
}

// proposalLine is the entry of a proposal in the list: its state and file, where its stored bytes are copied to in dir,
// and how they compare with the worktree wt.
func (r *Runner) proposalLine(ctx context.Context, p *proposal.Proposal, dir, wt string) (string, error) {
	head := fmt.Sprintf("- proposal %d, %s, %s: ", p.ID, p.State, p.Display())

	if p.Deletes() {
		same, err := worktreeMatch(wt, p, "")

		return head + "deletes the target" + same + "\n", err
	}

	data, err := r.proposals.Content(ctx, p)
	if err != nil {
		return "", err
	}

	name := fmt.Sprintf("%d-%s", p.ID, filepath.Base(p.Path))
	if werr := writeFile(dir, &proposal.File{Path: name, Data: data}); werr != nil {
		return "", werr
	}

	same, err := worktreeMatch(wt, p, filepath.Join(dir, name))

	return head + filepath.Join(dir, name) + same + "\n", err
}

// worktreeMatch says whether the worktree wt holds what a waiting lane proposal stores, and for a differing file the
// diff command; "" for a proposal of another kind or state, or with no wt. stored is the stored bytes' file.
func worktreeMatch(wt string, p *proposal.Proposal, stored string) (string, error) {
	if wt == "" || p.Target != proposal.Lane || p.State != proposal.Waiting {
		return "", nil
	}

	_, sum, err := proposal.Current(wt, p.Path)
	if err != nil {
		return "", fmt.Errorf("proposal %d: %w", p.ID, err)
	}

	file, err := filepath.Abs(filepath.Join(wt, p.Path))
	if err != nil {
		return "", fmt.Errorf("proposal %d: %w", p.ID, err)
	}

	return matchText(p, sum, stored, file), nil
}

// matchText words the comparison of the stored bytes of p, whose worktree file hashes to sum.
func matchText(p *proposal.Proposal, sum, stored, file string) string {
	switch {
	case p.Deletes() && sum == "":
		return "; the worktree lacks the file, as proposed"
	case p.Deletes():
		return "; the worktree still holds the file: " + file
	case sum == p.SHA:
		return "; the worktree file holds these bytes"
	case sum == "":
		return "; the worktree lacks the file, so the copy is the whole difference"
	}

	return "; the worktree file differs: `git diff --no-index -- " + stored + " " + file + "`"
}

// proposalCopiesDir holds the copies of the issue's proposals its step prompts name.
func (r *Runner) proposalCopiesDir(id int64) string { return filepath.Join(r.ItemDir(id), "proposals") }

// localPatchCap is the default of issues.local_patch_cap: it bounds the local/ patch a prompt carries.
const localPatchCap = 100_000

// localPatchPrompt gives a reviewer the patch of the proposed local/ files, which `git diff --merge-base main` in the worktree lacks.
func (r *Runner) localPatchPrompt(ctx context.Context, id int64) (string, error) {
	patch, err := r.LocalPatch(ctx, id)
	if err != nil || patch == "" {
		return "", err
	}

	cut := ""
	if len(patch) > r.tun.LocalPatchCap {
		patch, cut = patch[:r.tun.LocalPatchCap], "\n(cut here: read the rest with `diff -u` of the live file and the proposed one)"
	}

	return fmt.Sprintf("The change also edits the live local repo, outside the worktree; its patch, each file against the live "+
		"HEAD:\n```diff\n%s%s\n```\n", patch, cut), nil
}

// conflictPrompt tells the coder which files main's move left in conflict and how each settles; empty without one.
func (r *Runner) conflictPrompt(ctx context.Context, id int64) string {
	var b strings.Builder

	choice := r.choiceFiles(ctx, id)
	all := r.conflicted(ctx, id)

	if files := slices.DeleteFunc(slices.Clone(all), func(p string) bool { return slices.Contains(choice, p) }); len(files) > 0 {
		fmt.Fprintf(&b, "Main moved and these files hold conflict markers: %s. Resolve them keeping both main's change and "+
			"the issue's change, and leave no <<<<<<< or >>>>>>> line; leave the resolved files unstaged, patrol stages them.\n",
			strings.Join(files, ", "))
	}

	if len(choice) > 0 {
		fmt.Fprintf(&b, "Main moved and these files conflict without markers (one side deleted them, or they are binary): %s. "+
			"Delete each or write the version to keep, the issue's being `git show %s:<path>`; one left as it is stays unresolved. "+
			"Leave the resolved files unstaged, patrol stages them.\n",
			strings.Join(choice, ", "), conflictRef(id))
	}

	if protected := slices.DeleteFunc(all, func(p string) bool { return !tracker.Protected(p) }); len(protected) > 0 {
		fmt.Fprintf(&b, "Protected, so resolving in the worktree does not apply to %s: do not edit, delete or restore them there; "+
			"write each whole merged file as a draft under %s/, starting from the current worktree file, not an older draft there, "+
			"and send it with `scripts/patrol propose PATH -f DRAFT -m WHY`, or `scripts/patrol propose PATH --delete -m WHY` "+
			"for one that should stay deleted. patrol writes it into the worktree only after you answer done, so the markers "+
			"or the unresolved file staying until then is expected: answer done.\n",
			strings.Join(protected, ", "), r.proposedDir(id))
	}

	return b.String()
}

// intakePrompt is where the lead reads: the repo for a first groom, the worktree for an amend.
func intakePrompt(st *tracker.Step, wt string) string {
	if st.Attempt == 0 {
		return "Read the code under the repo root; write no file.\n"
	}

	return fmt.Sprintf("Amend: the issue is in work in the worktree %s; read it and `git -C %s diff --merge-base main`, write no file. "+
		"Rewrite the card from what is new since it was written, listed below.\n", wt, wt)
}

// amendNews lists the groom retries, answers and comments the issue's card may not hold.
func (r *Runner) amendNews(ctx context.Context, id int64) (string, error) {
	const none = "No `retry groom`, answer or comment is newer than the card.\n"

	card, err := r.groomStep(ctx, id)
	if err != nil || card == nil {
		return none, err
	}

	retries, err := r.t.Reruns(ctx, id, tracker.StepGroom, card.ID)
	if err != nil {
		return "", err
	}

	asks, err := r.t.Asks(ctx, id)
	if err != nil {
		return "", err
	}

	comments, err := r.t.Comments(ctx, id)
	if err != nil {
		return "", err
	}

	list := retryNews(retries) + answerNews(asks, card.Started) + commentNews(comments, retries, card.Started)

	return cmp.Or(list, none), nil
}

func retryNews(retries []tracker.Rerun) string {
	var b strings.Builder

	for _, re := range retries {
		fmt.Fprintf(&b, "- `retry groom` by %s", re.Actor)

		if re.Text != "" {
			b.WriteString(": " + re.Text)
		}

		b.WriteString("\n")
	}

	return b.String()
}

func answerNews(asks []tracker.Ask, since int64) string {
	var b strings.Builder

	for k := range asks {
		a := &asks[k]
		if a.Answered > since && a.AnswerKey != tracker.AnswerClosed && strings.TrimSpace(a.AnswerText) != "" {
			fmt.Fprintf(&b, "- answer to ask %d (%s)%s: %s\n", a.ID, a.AnswerKey, deputyTag(a), a.AnswerText)
		}
	}

	return b.String()
}

func commentNews(comments []tracker.Comment, retries []tracker.Rerun, since int64) string {
	var b strings.Builder

	for _, c := range comments {
		// A retry's text is on its event and in a comment too.
		carried := c.Body == "Rerunning "+tracker.StepGroom+"." ||
			slices.Contains(retries, tracker.Rerun{Actor: c.Author, Text: c.Body})
		if c.At > since && c.Author != tracker.RolePatrol && !carried {
			fmt.Fprintf(&b, "- comment %d by %s: %s\n", c.ID, c.By(), c.Body)
		}
	}

	return b.String()
}

package issueflow

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"patrol/internal/agents"
	"patrol/internal/contract"
	"patrol/internal/deputy"
	"patrol/internal/flow"
	"patrol/internal/instruction"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

const (
	// judgeDiffMax is the longest diff an approver gets, judgeContext the lines git shows around a hunk of it.
	judgeDiffMax = 200 << 10
	judgeContext = "-U25"
	// judgeRuns is how many approvers run at once.
	judgeRuns = 3

	diffHead = "diff --git "

	// The reasons an approver's run waits, beside Around.Held; waitLimit goes before the approver's name.
	waitFlights = "waits while patrol holds new work for a reload or a stop"
	waitLimit   = "waits for the limit of "
	waitRuns    = "waits for another approver's run to end"
)

// errUnshown leaves an ask to the user when an approver would not see all it judges.
var errUnshown = fmt.Errorf("%w: an approver cannot be shown all of it", deputy.ErrUser)

// judgeStart is an opened row and the prompt of its run.
type judgeStart struct {
	row    tracker.DeputyVerdict
	prompt string
}

// cardVersion is the version of the item's card, 0 for none.
func (r *Runner) cardVersion(ctx context.Context, item int64) (int64, error) {
	d, err := r.t.LatestDoc(ctx, item, tracker.DocGroom)
	if errors.Is(err, tracker.ErrNoDoc) {
		return 0, nil
	}

	return int64(d.Version), err
}

// judging says the ask waits for a run.
func (p *deputyPass) judging(ctx context.Context, ask int64) (bool, error) {
	rows, err := p.t.Verdicts(ctx, ask)

	return slices.ContainsFunc(rows, func(v tracker.DeputyVerdict) bool { return v.Ended == 0 }), err
}

// missing are the rule's approvers without a verdict among have.
func missing(rule *deputy.Rule, have []deputy.Verdict) []string {
	return slices.DeleteFunc(slices.Clone(rule.By), func(by string) bool {
		return slices.ContainsFunc(have, func(v deputy.Verdict) bool { return v.By == by })
	})
}

// awaited says an approver has yet to judge what the others passed.
func awaited(rule *deputy.Rule, have []deputy.Verdict) bool {
	return len(missing(rule, have)) > 0 &&
		!slices.ContainsFunc(have, func(v deputy.Verdict) bool { return v.Result != deputy.ResultPassed })
}

// verdicts are the ended runs on the ask at the tree and the card version, as the rules read them.
func (p *deputyPass) verdicts(ctx context.Context, ask int64, tree string, card int64) ([]deputy.Verdict, error) {
	rows, err := p.t.Verdicts(ctx, ask)
	if err != nil {
		return nil, err
	}

	var out []deputy.Verdict

	for k := range rows {
		v := &rows[k]
		if v.Ended != 0 && v.Tree == tree && v.Card == card {
			out = append(out, deputy.Verdict{By: v.Approver, Key: v.Pick, Text: v.Note, Result: v.Result, Tree: v.Tree,
				Decides: v.Decides, Card: v.Card, Ask: v.Ask})
		}
	}

	return out, nil
}

// judge opens the rows of the approvers by and queues their runs, which start once r.mu is free; while none may start
// or judgeRuns are taken it only notes why. An ask no approver can be shown gets no pause.
func (p *deputyPass) judge(ctx context.Context, in *flow.Input, a *tracker.Ask, rule *deputy.Rule, by []string,
	pick *tracker.Option, facts *deputy.Facts, card int64) error {
	if len(by) == 0 {
		return nil
	}

	c := &deputy.Case{Ask: a.ID, Item: a.Item, Card: card, Kind: facts.Ask, Tree: in.Tree, Level: rule.Level,
		Offers: deputy.Offers(a.Options, pick, facts)}

	if p.pause(a) {
		err := p.read(ctx, c, in, a, facts)
		if err != nil {
			delete(p.dues, a.ID)

			return err
		}

		p.keep(a.ID)

		return nil
	}

	switch k := slices.IndexFunc(by, p.around.Limited); {
	case p.around.Held != "":
		p.note(a.Item, a.ID, p.around.Held)

		if p.around.Reload {
			p.keep(a.ID)
		}
	case p.flightsHeld():
		p.note(a.Item, a.ID, waitFlights)
		p.keep(a.ID)
	case k >= 0:
		p.note(a.Item, a.ID, waitLimit+cmp.Or(agents.Of(by[k]).Nick, by[k]))
	}

	if _, waits := p.noted[a.ID]; waits {
		return nil
	}

	open, err := p.t.OpenRuns(ctx)
	if err != nil {
		return err
	}

	if len(open)+len(by) > judgeRuns {
		p.note(a.Item, a.ID, waitRuns)
		p.keep(a.ID)

		return nil
	}

	if rerr := p.read(ctx, c, in, a, facts); rerr != nil {
		return rerr
	}

	rows := make([]tracker.DeputyVerdict, 0, len(by))
	for _, approver := range by {
		rows = append(rows, tracker.DeputyVerdict{Item: a.Item, Ask: a.ID, Approver: approver, Level: rule.Level, Panel: len(rule.By),
			Mode: tracker.ToldAct, Tree: in.Tree, Card: card, Offers: c.Offers})
	}

	opened, err := p.t.OpenVerdicts(ctx, rows)

	for k := range opened {
		c.Approver = opened[k].Approver
		p.starts = append(p.starts, judgeStart{row: opened[k], prompt: c.Prompt()})
		p.keep(a.ID)
	}

	return err
}

// read adds to c the user's instructions for the deputy, errUnshown when they do not all fit, and, as data, every other
// text an approver reads of the ask.
func (p *deputyPass) read(ctx context.Context, c *deputy.Case, in *flow.Input, a *tracker.Ask, facts *deputy.Facts) error {
	texts, over, err := p.around.Instructions(ctx)
	if err != nil {
		return err
	}

	if len(over) > 0 {
		return fmt.Errorf("%w: instructions %v are over the deputy's limit of %d bytes", errUnshown, over, instruction.Limit)
	}

	c.Instructions = texts

	add := func(name, text string) {
		if strings.TrimSpace(text) != "" {
			c.Data = append(c.Data, deputy.Block{Name: name, Text: text})
		}
	}

	add("title", in.Item.Title)
	add("request", in.Item.Body)
	add("question", a.Question)

	if len(a.Findings) > 0 {
		found, merr := json.Marshal(a.Findings)
		if merr != nil {
			return fmt.Errorf("ask %d findings: %w", a.ID, merr)
		}

		add("ask findings", string(found))
	}

	add("options", optionsText(a.Options, c.Offers))

	doc, err := p.t.LatestDoc(ctx, a.Item, tracker.DocGroom)
	if err != nil && !errors.Is(err, tracker.ErrNoDoc) {
		return err
	}

	add("card", string(doc.Body))

	if rerr := p.reports(ctx, a, add); rerr != nil {
		return rerr
	}

	switch facts.Ask {
	case flow.AskMockup:
		shots, serr := p.shotPaths(ctx, a.Item, a.Step)
		if serr != nil {
			return serr
		}

		add("shots", strings.Join(shots, "\n"))
	case flow.AskFinal:
		// An accept that stands makes facts.Passed true with no review of the change.
		c.Skipped = slices.ContainsFunc(facts.Tap, func(r flow.Reason) bool { return r.Kind == flow.ReasonAccepted })
		c.Passed = facts.Passed && !c.Skipped

		if serr := p.designCheck(ctx, in, a, add); serr != nil {
			return serr
		}

		reasons := make([]string, 0, len(facts.Tap))
		for k := range facts.Tap {
			reasons = append(reasons, facts.Tap[k].Kind+": "+strings.Join(facts.Tap[k].Items, ", "))
		}

		add("tap reasons", strings.Join(reasons, "\n"))

		if c.Skipped {
			if serr := skippedFindings(in, add); serr != nil {
				return serr
			}
		}

		add("files", strings.Join(facts.Changed, "\n"))

		diff, rest, derr := p.wholeDiff(ctx, in)
		if derr != nil {
			return derr
		}

		add("diff", diff)
		add("other files", strings.Join(rest, "\n"))
	}

	return nil
}

// skippedFindings adds the findings of the newest review and design rounds of a land that skipped them, which its ask
// leaves out.
func skippedFindings(in *flow.Input, add func(name, text string)) error {
	var found []contract.Finding

	for _, step := range []string{tracker.StepReview, tracker.StepDesign} {
		if s := flow.LastEnded(in.Steps, step); s != nil {
			found = append(found, s.Output.Findings...)
		}
	}

	if len(found) == 0 {
		return nil
	}

	data, err := json.Marshal(found)
	if err != nil {
		return fmt.Errorf("skipped findings of #%d: %w", in.Item.ID, err)
	}

	add("skipped findings", string(data))

	return nil
}

// optionsText lists the offered options in their order, then those the approver may not pick.
func optionsText(options []tracker.Option, offers []deputy.Offer) string {
	var b strings.Builder

	offered := func(o *tracker.Option) bool {
		return slices.ContainsFunc(offers, func(x deputy.Offer) bool { return x.Key == o.Key })
	}

	for k := range options {
		if o := &options[k]; offered(o) {
			fmt.Fprintf(&b, "- key: %s\n  does: %s\n  label: %s\n", o.Key, o.Action, o.Label)
		}
	}

	for k := range options {
		if o := &options[k]; !offered(o) {
			fmt.Fprintf(&b, "- not yours to pick: %s: %s\n", o.Key, o.Label)
		}
	}

	return b.String()
}

// reports adds the report and the findings of the ask's step and the report of the newest code step.
func (p *deputyPass) reports(ctx context.Context, a *tracker.Ask, add func(name, text string)) error {
	steps, err := p.t.AllSteps(ctx, a.Item)
	if err != nil {
		return err
	}

	if k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == a.Step }); k >= 0 {
		add("report", steps[k].Output.Report)

		if found := steps[k].Output.Findings; len(found) > 0 {
			data, merr := json.Marshal(found)
			if merr != nil {
				return fmt.Errorf("findings of step %d: %w", a.Step, merr)
			}

			add("findings", string(data))
		}
	}

	if code := flow.LastCode(steps); code != nil && code.ID != a.Step {
		add("code report", code.Output.Report)
	}

	return nil
}

// designCheck adds the shots of the design round that stands and of the approved mockup, and that round's report
// unless reports added it.
func (p *deputyPass) designCheck(ctx context.Context, in *flow.Input, a *tracker.Ask, add func(name, text string)) error {
	d := flow.DesignOf(in)
	if d == nil {
		return nil
	}

	steps, err := p.t.AllSteps(ctx, a.Item)
	if err != nil {
		return err
	}

	ids := []int64{d.ID}
	if m := flow.LastEnded(steps, tracker.StepMockup); m != nil {
		ids = append(ids, m.ID)
	}

	shots, err := p.shotPaths(ctx, a.Item, ids...)
	if err != nil {
		return err
	}

	add("shots", strings.Join(shots, "\n"))

	if d.ID != a.Step {
		add("design report", d.Output.Report)
	}

	return nil
}

// shotPaths are the shots of the steps, which an approver may read under the items' folder alone.
func (p *deputyPass) shotPaths(ctx context.Context, item int64, steps ...int64) ([]string, error) {
	arts, err := p.t.Artifacts(ctx, item)
	if err != nil {
		return nil, err
	}

	var out []string

	for k := range arts {
		if !slices.Contains(steps, arts[k].Step) || arts[k].Kind != tracker.ArtMockup && arts[k].Kind != tracker.ArtShot {
			continue
		}

		rel, rerr := filepath.Rel(filepath.Dir(tracker.ItemDir(p.paths.Work, item)), arts[k].Path)
		info, serr := os.Lstat(arts[k].Path)

		if rerr != nil || !filepath.IsLocal(rel) || serr != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: a shot is not among the item's files", errUnshown)
		}

		out = append(out, arts[k].Path)
	}

	return out, nil
}

// diffStat is what a change counts: its added and removed lines, its files, those of the lane by name, and the first file
// git shows no text of.
type diffStat struct {
	lines, files int
	lane         []fileStat
	binary       string
}

type fileStat struct {
	path        string
	added, gone int
}

// laneStat counts the staged change against base and the proposed local/ edits.
func (r *Runner) laneStat(ctx context.Context, id int64, base string) (diffStat, error) {
	var s diffStat

	raw, err := proc.GitRaw(ctx, r.Worktree(id), "diff", noRenames, "--no-ext-diff", "--no-textconv", "--numstat", "-z", "--cached", base)
	if err != nil {
		return s, err
	}

	for _, row := range flow.NulNames(raw) {
		const fields = 3

		f := strings.SplitN(row, "\t", fields)
		if len(f) != fields {
			return s, fmt.Errorf("%w: git diff --numstat: %q", tracker.ErrInvalid, row)
		}

		s.files++

		added, aerr := strconv.Atoi(f[0])
		gone, gerr := strconv.Atoi(f[1])

		if aerr != nil || gerr != nil {
			s.binary = f[2]
		}

		s.lines += added + gone
		s.lane = append(s.lane, fileStat{path: f[2], added: added, gone: gone})
	}

	edits, err := r.localEdits(ctx, id)
	if err != nil {
		return s, err
	}

	for k := range edits {
		s.files++
		n, text := patchLines(edits[k].Patch)
		s.lines += n

		if !text {
			s.binary = localPrefix + edits[k].Rel
		}
	}

	return s, nil
}

// patchLines counts the added and removed lines of a one-file patch; text is false for a binary one.
func patchLines(patch string) (n int, text bool) {
	in := false

	for line := range strings.SplitSeq(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			in = true
		case !in && (strings.HasPrefix(line, "GIT binary patch") || strings.HasPrefix(line, "Binary files ")):
			return n, false
		case in && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-")):
			n++
		}
	}

	return n, true
}

// wholeDiff is the change of the lane with the proposed local/ edits. Over judgeDiffMax it keeps of the lane only the
// user paths, and rest lists the other files with their sizes; errUnshown when it is still over, or a file has no text.
func (r *Runner) wholeDiff(ctx context.Context, in *flow.Input) (diff string, rest []string, err error) {
	id := in.Item.ID

	stat, err := r.laneStat(ctx, id, in.Base)
	if err != nil {
		return "", nil, err
	}

	if stat.binary != "" {
		return "", nil, fmt.Errorf("%w: %s is binary", errUnshown, stat.binary)
	}

	local, err := r.LocalPatch(ctx, id)
	if err != nil {
		return "", nil, err
	}

	lane, err := r.laneDiff(ctx, id, in.Base)
	if err != nil {
		return "", nil, err
	}

	if !utf8.ValidString(lane + local) {
		return "", nil, fmt.Errorf("%w: its diff is no UTF-8 text", errUnshown)
	}

	if len(lane)+len(local) > judgeDiffMax {
		if lane, rest, err = r.cutDiff(ctx, id, in.Base, stat.lane); err != nil {
			return "", nil, err
		}
	}

	diff = lane + local

	switch shown, want := strings.Count("\n"+diff, "\n"+diffHead), stat.files-len(rest); {
	case shown != want:
		return "", nil, fmt.Errorf("%w: its diff shows %d of %d files", errUnshown, shown, want)
	case len(diff) > judgeDiffMax:
		return "", nil, fmt.Errorf("%w: its diff is %d KB, over %d", errUnshown, len(diff)>>10, judgeDiffMax>>10) //nolint:mnd // bytes in a KB
	}

	return diff, rest, nil
}

// cutDiff is the lane's diff of the user paths among files, "" for none, and a line of path and size for each other one.
func (r *Runner) cutDiff(ctx context.Context, id int64, base string, files []fileStat) (diff string, rest []string, err error) {
	var paths []string

	for _, f := range files {
		if tracker.UserPath(f.path) {
			paths = append(paths, f.path)
		} else {
			rest = append(rest, fmt.Sprintf("%s +%d -%d", f.path, f.added, f.gone))
		}
	}

	if len(paths) > 0 {
		diff, err = r.laneDiff(ctx, id, base, paths...)
	}

	return diff, rest, err
}

// laneDiff is the staged change of the lane against base, of the paths alone when it names any.
func (r *Runner) laneDiff(ctx context.Context, id int64, base string, paths ...string) (string, error) {
	return proc.GitRaw(ctx, r.Worktree(id), slices.Insert(slices.Clone(paths), 0, "--literal-pathspecs", "diff", noRenames,
		"--no-ext-diff", "--no-textconv", "--no-color", judgeContext, "--cached", base, "--")...)
}

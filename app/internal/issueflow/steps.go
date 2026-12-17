package issueflow

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/bus"
	"patrol/internal/claude"
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/issueflow/checks"
	"patrol/internal/proposal"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

type answer = engine.Answer

// Fenced is the JSON a step wrote in its result text, fences stripped.
func Fenced(text string) []byte { return engine.Fenced(text) }

// TrimLogs cuts the step logs of items closed before cutoff, and with no step running, down to their last `result`
// line, or to nothing without one, and removes their saved check output; it returns how many files it cut or removed.
// A cancelled ctx stops it early.
func (r *Runner) TrimLogs(ctx context.Context, cutoff int64) (int, error) {
	logs, err := r.UntrimmedLogs(ctx, cutoff)
	cut, errs := 0, []error{err}

	for _, path := range logs {
		if cerr := ctx.Err(); cerr != nil {
			return cut, errors.Join(append(errs, cerr)...)
		}

		trim := trimLog
		if checks.IsOutput(filepath.Base(path)) {
			trim = removeLog
		}

		switch did, terr := trim(path); {
		case terr != nil:
			errs = append(errs, terr)
		case did:
			cut++
		}
	}

	return cut, errors.Join(errs...)
}

// UntrimmedLogs lists the step logs TrimLogs would cut and the check output it would remove; a log it cannot read is an
// error beside the files it listed.
func (r *Runner) UntrimmedLogs(ctx context.Context, cutoff int64) ([]string, error) {
	ids, err := r.t.ClosedBefore(ctx, cutoff)
	if err != nil {
		return nil, err
	}

	var (
		logs []string
		errs []error
	)

	for _, id := range ids {
		dir := filepath.Join(r.ItemDir(id), "steps")

		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if cerr := ctx.Err(); cerr != nil {
				return logs, errors.Join(append(errs, cerr)...)
			}

			path := filepath.Join(dir, e.Name())

			if !e.IsDir() && checks.IsOutput(e.Name()) {
				logs = append(logs, path)
			}

			if e.IsDir() || filepath.Ext(e.Name()) != ".jsonl" {
				continue
			}

			trimmed, terr := isTrimmed(path)
			if terr != nil {
				errs = append(errs, trimErr(terr))
			} else if !trimmed {
				logs = append(logs, path)
			}
		}
	}

	return logs, errors.Join(errs...)
}

// removeLog removes the file at path; false when it vanished.
func removeLog(path string) (bool, error) {
	if err := os.Remove(path); err != nil {
		return false, trimErr(err)
	}

	return true, nil
}

// isTrimmed reports whether the log at path is already cut, reading only its first line.
func isTrimmed(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("open: %w", err)
	}

	defer func() { _ = f.Close() }()

	return logTrimmed(f)
}

// logTrimmed is true for an empty log or one `result` line ending in a newline with nothing after it.
func logTrimmed(rd io.Reader) (bool, error) {
	br := bufio.NewReader(rd)

	line, err := br.ReadBytes('\n')
	if errors.Is(err, io.EOF) {
		return len(line) == 0, nil
	}

	if err != nil {
		return false, fmt.Errorf("read first line: %w", err)
	}

	if _, perr := br.Peek(1); perr == nil {
		return false, nil
	} else if !errors.Is(perr, io.EOF) {
		return false, fmt.Errorf("peek: %w", perr)
	}

	_, _, ok := claude.LastResult(line[:len(line)-1])

	return ok, nil
}

func lastResultOnly(data []byte) []byte {
	if line, _, ok := claude.LastResult(data); ok {
		return append(slices.Clone(line), '\n')
	}

	return nil
}

// trimLog cuts a log to its last `result` line via a temp file; false when already so or vanished.
func trimLog(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, trimErr(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return false, trimErr(err)
	}

	keep := lastResultOnly(data)

	if bytes.Equal(data, keep) {
		return false, nil
	}

	tmp := path + ".trim"
	//nolint:gosec // path is a step log under the item dir
	if err = os.WriteFile(tmp, keep, info.Mode().Perm()); err != nil {
		return false, trimErr(err)
	}

	if err = os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)

		return false, trimErr(err)
	}

	return true, nil
}

// trimErr wraps a trim failure; a vanished file is no error.
func trimErr(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	return fmt.Errorf("trim log: %w", err)
}

// launch starts a claimed step's session in the item's checkout.
func (r *Runner) launch(ctx context.Context, st *tracker.Step, extra string) error {
	return r.LaunchStep(ctx, st, &engine.Launch{
		Prompt: func(ctx context.Context, st *tracker.Step, i *tracker.Item) (string, error) {
			return r.prompt(ctx, st, i, extra)
		},
		Argv: r.pullArgv, Prepare: r.prepare, Session: r.stepSession,
	})
}

// stepSession is the session a step runs as; an issue's later code round resumes the attempt's previous one, a delta
// review round the previous review, a design, groom or plan round its role's previous step, a pull request's none.
func (r *Runner) stepSession(ctx context.Context, st *tracker.Step, i *tracker.Item, cwd string) (*session.Session, error) {
	s, err := r.ItemSession(ctx, st, i, cwd)

	if err == nil && engine.Chained(st.Step) && i.Kind == tracker.KindIssue && !i.Shape.Pull {
		s.ClaudeID, s.Profile, err = r.ChainConversation(ctx, st)
	}

	if err == nil && s.Profile == "" && i.Kind == tracker.KindIssue {
		s.Profile = r.steps.StepProfile(ctx, i)
	}

	return s, err
}

// prepare is the engine's Prepare and the live local/ base an issue's code step starts from.
func (r *Runner) prepare(ctx context.Context, st *tracker.Step, i *tracker.Item) error {
	if err := r.Prepare(ctx, st, i); err != nil {
		return err
	}

	if st.Step != tracker.StepCode || i.Kind != tracker.KindIssue {
		return nil
	}

	if err := r.recordLocalBase(ctx, st.Item); err != nil {
		return fmt.Errorf("local base: %w", err)
	}

	return nil
}

var errNoResult = flow.ErrNoResult

const limitGrace = engine.LimitGrace

// rerunExtra reports a cut design step's dead preview before a new one takes its slot, and is the rerun's prompt
// addition.
func (r *Runner) rerunExtra(ctx context.Context, st *tracker.Step) (string, error) {
	if engine.IsDesign(st.Step) {
		r.previews.End(ctx, Lane(st.Item), false)
	}

	extra, err := r.extra(ctx, st.Item, st.Step)
	if err == nil && st.Step == tracker.StepGroom && st.Attempt > 0 {
		extra += r.redispute(ctx, st)
	}

	// The first launch used up the sweep, so a rerun's designer runs diff and shift itself.
	if err == nil && st.Step == tracker.StepDesign && r.previews.Serves() {
		extra += sweepPrompt(nil, nil)
	}

	return extra, err
}

const timeoutReport = engine.TimeoutReport

// treeAndBase are the checkout's tree, its changed files and, for an issue, the main commit it sits on; one that
// cannot be read is empty.
func (r *Runner) treeAndBase(ctx context.Context, i *tracker.Item) (tree, base string, changed []string) {
	tree, changed = r.CheckoutState(ctx, i)

	if i.Kind == tracker.KindIssue {
		if b, err := r.laneBase(ctx, r.checkout(i.Kind).Dir(i)); err == nil {
			base = b
		}
	}

	return tree, base, changed
}

// dropProposals rejects the issue's proposals in states, its live ones when none is given.
func (r *Runner) dropProposals(ctx context.Context, id int64, note string, states ...proposal.State) error {
	if r.proposals == nil {
		return nil
	}

	return r.proposals.Drop(ctx, proposal.Filter{Issue: id, States: states}, note)
}

const reportStopped = engine.ReportStopped

// stopSteps stops the session of each open step of the item and ends the step once its reads end.
func (r *Runner) stopSteps(ctx context.Context, id int64) error {
	r.stopBuild(ctx, id)
	r.endRead(id)

	return r.StopSteps(ctx, id, r.stopStep)
}

// stopStep is the engine's StopStep that then ends an issue lane's preview.
func (r *Runner) stopStep(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	stopped, err := r.StopStep(ctx, st, end)
	if stopped {
		r.stopPreview(ctx, st)
	}

	return err
}

// stopPreview ends the lane's preview and drops the board dump after a design or mockup step; main's goes with the last one.
func (r *Runner) stopPreview(ctx context.Context, st *tracker.Step) {
	if !engine.IsDesign(st.Step) {
		return
	}

	r.previews.End(ctx, Lane(st.Item), r.lastDesign(ctx, st.ID))

	_ = os.Remove(filepath.Join(r.runDir(st), "dump.json"))
	_ = os.RemoveAll(r.dumpDir(st.Item))
}

// lastDesign is true when no design or mockup step but the one with id skip is open, none is being built and no served
// pages wait for theirs; a failed lookup counts as last.
func (r *Runner) lastDesign(ctx context.Context, skip int64) bool {
	r.toldMu.Lock()

	waits := len(r.served) > 0
	for _, b := range r.building {
		waits = waits || engine.IsDesign(b.step)
	}
	r.toldMu.Unlock()

	if waits {
		return false
	}

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: open steps: %v", err)

		return true
	}

	return !slices.ContainsFunc(open, func(o tracker.Step) bool { return o.ID != skip && engine.IsDesign(o.Step) })
}

// fileStepAsks keeps the asks an issue's groomed groom or plan returned, each bound to a step; one it refuses is only logged.
func (r *Runner) fileStepAsks(ctx context.Context, st *tracker.Step, kind tracker.Kind, end *tracker.End) {
	if kind == tracker.KindIssue && st.Step == tracker.StepGroom && end.Result == tracker.ResGroomed && st.Attempt > 0 {
		r.dropOverturned(ctx, st)
	}

	asks := stepAsksOf(st, kind, end)
	for k := range asks {
		if _, err := r.asks.FileStepAsk(ctx, st.Item, 0, &asks[k]); err != nil {
			r.errorf(ctx, "runner-step", err, "#%d %s: step ask %q: %v", st.Item, st.Step, asks[k].Text, err)
		}
	}
}

// groomPart records a groom split's part as groomed by the split's own groom, which puts its card's asks and step asks.
func (r *Runner) groomPart(ctx context.Context, st *tracker.Step, id int64, g *tracker.Groom) error {
	part, err := r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{Model: st.Model, Effort: st.Effort})
	if err != nil {
		return err
	}

	end := tracker.End{Result: tracker.ResGroomed,
		Output: tracker.Output{Report: fmt.Sprintf("Split from #%d by its groom.", st.Item), Groom: g}}
	if _, err = r.t.EndStep(ctx, part.ID, &end); err != nil {
		return err
	}

	r.fileStepAsks(ctx, &part, tracker.KindIssue, &end)

	return nil
}

// dropOverturned closes what an amended card no longer files, before its lines are filed or added to a stale check.
func (r *Runner) dropOverturned(ctx context.Context, st *tracker.Step) {
	ids, err := r.asks.DropOverturned(ctx, st.Item)
	if err != nil {
		r.errorf(ctx, "runner-step", err, "#%d %s: drop overturned asks: %v", st.Item, st.Step, err)
	}

	if len(ids) > 0 {
		r.note(ctx, st.Item, fmt.Sprintf("Patrol closed the asks and checks the new card no longer files: %v", ids))
	}
}

// stepAsksOf are the asks an issue's groomed groom or plan returned.
func stepAsksOf(st *tracker.Step, kind tracker.Kind, end *tracker.End) []tracker.StepAsk {
	switch {
	case kind != tracker.KindIssue:
		return nil
	case st.Step == tracker.StepGroom && end.Result == tracker.ResGroomed && end.Output.Groom != nil:
		return end.Output.Groom.StepAsks
	case st.Step == tracker.StepPlan && end.Result == tracker.ResPlan,
		st.Step == tracker.StepMockup && end.Result == tracker.ResDone,
		st.Step == tracker.StepDesign && (end.Result == tracker.ResClean || end.Result == tracker.ResFindings):
		return end.Output.StepAsks
	}

	return nil
}

// askShots reads each ask's Shots into its Files: a png or jpeg inside the step's run dir, and only of a mockup or design
// step; the others are joined as refusals.
func (r *Runner) askShots(st *tracker.Step, asks []tracker.StepAsk) error {
	var errs []error

	run, rerr := filepath.EvalSymlinks(r.runDir(st))

	for k := range asks {
		a := &asks[k]
		a.Files = nil

		for _, p := range a.Shots {
			data, err := r.readAskShot(st, run, rerr, p)
			if err != nil {
				errs = append(errs, fmt.Errorf("step ask %q: %w", a.Text, err))

				continue
			}

			a.Files = append(a.Files, bus.Upload{Kind: bus.UploadImage, Name: filepath.Base(p), Data: data})
		}
	}

	return errors.Join(errs...)
}

var errAskShot = errors.New("a shot is a png or jpeg in a mockup or design step's run dir")

func (r *Runner) readAskShot(st *tracker.Step, run string, rerr error, p string) ([]byte, error) {
	if !engine.IsDesign(st.Step) || rerr != nil || !isImage(p) {
		return nil, fmt.Errorf("%w: %s", errAskShot, p)
	}

	src, ok := inside(run, r.runDir(st), p)
	if !ok {
		return nil, fmt.Errorf("%w: %s", errAskShot, p)
	}

	data, err := os.ReadFile(src)
	if err != nil {
		return nil, fmt.Errorf("ask shot: %w", err)
	}

	return data, nil
}

// checkStepAsks joins the refusals of the issue step's asks, a groom split's parts' included, so the step ends lost with
// them; an ask refused only for a command in its text is marked AsIs instead, its refusal in refused.
func (r *Runner) checkStepAsks(ctx context.Context, st *tracker.Step, end *tracker.End) (refused, err error) {
	lists := [][]tracker.StepAsk{stepAsksOf(st, tracker.KindIssue, end)}

	if st.Step == tracker.StepGroom && end.Result == tracker.ResSplit {
		for k := range end.Output.Parts {
			if g := end.Output.Parts[k].Groom; g != nil {
				lists = append(lists, g.StepAsks)
			}
		}
	}

	var errs, texts []error

	for _, asks := range lists {
		errs = append(errs, r.askShots(st, asks))

		for k := range asks {
			err := r.asks.CheckStepAsk(ctx, st.Item, st.Step, &asks[k])

			switch {
			case err == nil:
			case errors.Is(err, contract.ErrCommandText):
				asks[k].AsIs = true
				texts = append(texts, fmt.Errorf("step ask %q: %w", asks[k].Text, err))
			default:
				errs = append(errs, fmt.Errorf("step ask %q: %w", asks[k].Text, err))
			}
		}
	}

	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("step asks refused: %w", err)
	}

	return errors.Join(texts...), nil
}

// designWaived is the checks a design step skips: the mockup one when its brief lists no mockup.
func (r *Runner) designWaived(ctx context.Context, st *tracker.Step) ([]string, error) {
	if st.Step != tracker.StepDesign {
		return nil, nil
	}

	has, err := r.t.DesignMockup(ctx, st.Item)
	if err != nil || has {
		return nil, err
	}

	return []string{contract.CheckMockup}, nil
}

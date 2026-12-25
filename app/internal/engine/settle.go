package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/instruction"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// ErrAskOffRefused marks an ask-off the instruction's rules refused, which loses nothing of the step.
var ErrAskOffRefused = errors.New("ask-off refused")

// LimitGrace is the default of sessions.limit_grace: it holds a step whose rejected limit names no reset time.
const LimitGrace = 5 * time.Minute

// maxPlainLine bounds the log line a lost step's report quotes.
const maxPlainLine = 300

// Results are what a step may answer with.
func Results(step string) []string {
	verdicts := []string{contract.VerdictApprove, contract.VerdictNeedWork}

	return map[string][]string{
		tracker.StepTriage: {tracker.ResAccept, tracker.ResMerge, tracker.ResWontfix, tracker.ResSplit},
		tracker.StepGroom:  {tracker.ResGroomed, tracker.ResBack, tracker.ResSplit, tracker.ResMerge, tracker.ResWontfix},
		tracker.StepPlan:   {tracker.ResPlan, tracker.ResWontfix, tracker.ResOpen},
		tracker.StepMockup: {tracker.ResDone, tracker.ResQuestion},
		tracker.StepDraft:  {tracker.ResDone},
		tracker.StepCode:   {tracker.ResDone, tracker.ResQuestion, tracker.ResBlocked},
		tracker.StepChecks: {tracker.ResPassed, tracker.ResFailed},
		tracker.StepTest:   {tracker.ResPassed, tracker.ResFailed, tracker.ResBlocked},
		tracker.StepReview: verdicts,
		tracker.StepDesign: verdicts,
		tracker.StepRefute: {tracker.ResClean, tracker.ResFindings},
		tracker.StepAnswer: {tracker.ResDone, tracker.ResBlocked},

		tracker.StepEdit:       {tracker.ResDone},
		tracker.StepAnswerEdit: {tracker.ResDone},
	}[step]
}

// ReviewMode is the contract mode a step of an item of kind reviews in; false for a step that is no review.
func ReviewMode(kind tracker.Kind, step string) (contract.Mode, bool) {
	switch step {
	case tracker.StepReview:
		switch kind { //nolint:exhaustive // issues below
		case tracker.KindPart:
			return contract.ModePart, true
		case tracker.KindReview:
			return contract.ModeMR, true
		}

		return contract.ModeIssue, true
	case tracker.StepDesign:
		return contract.ModeDesign, true
	}

	return "", false
}

// Settle is what the caller adds to a settle of the open steps.
type Settle struct {
	// Read reads a step's end in its flight.
	Read EndReader
	// Moved names an end's item in the tick line under what, as of from.
	Moved func(what string, e *StepEnd, from time.Time)
	// Slow names in the tick line the item of a step settled since from.
	Slow func(ctx context.Context, item int64, from time.Time)
	// Stopped undoes the flow's work for a step the settle ended.
	Stopped func(ctx context.Context, st *tracker.Step)
	// Results are the answers a step allows.
	Results func(step string) []string
	// Extra is the prompt addition of a dead step started over.
	Extra func(ctx context.Context, st *tracker.Step) (string, error)
	// Launch starts the step's session with extra added to its prompt.
	Launch func(ctx context.Context, st *tracker.Step, extra string) error
	// Check adds to an answered end what its kind checks and applies it; refused are the refusals to tell, an error
	// loses the step.
	Check func(ctx context.Context, st *tracker.Step, kind tracker.Kind, end *tracker.End, f *EndFound) (refused, err error)
	// File files what an applied end asks besides its tells.
	File func(ctx context.Context, st *tracker.Step, kind tracker.Kind, end *tracker.End)
	// Tree is the tree and base an ended tree step keeps.
	Tree func(ctx context.Context, st *tracker.Step, i *tracker.Item, end *tracker.End, f *EndFound) (tree, base string)
	// Snapshot keeps the tree a review round with a verdict read.
	Snapshot func(ctx context.Context, st *tracker.Step, i *tracker.Item, result string, f *EndFound)
	// Timeout is the step time limit, sleep not counted; zero: none.
	Timeout time.Duration
	// TimeoutResult is the result of a step the time limit ends.
	TimeoutResult func(ctx context.Context, st *tracker.Step) (string, error)
}

// Settle ends the steps whose session is gone, from their logs, and stops the ones past the timeout; the session stop
// and the reads of an ended step run in a flight, its end applied once the flight is done, by this settle or a later one.
func (r *Engine) Settle(ctx context.Context, restart bool, s *Settle) {
	if _, err := r.CreditSleep(ctx); err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)
	}

	apply := func(ctx context.Context, e *StepEnd) { r.ApplyEnd(ctx, e, s) }

	r.ApplyEnds(ctx, apply)

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	var started []*StepEnd

	for k := range open {
		st := &open[k]
		if st.Role == tracker.RolePatrol || r.EndPending(st.Item) {
			continue
		}

		from := time.Now()

		if r.Stale(ctx, st, s) {
			s.Slow(ctx, st.Item, from)

			continue
		}

		if e := r.SettleStep(ctx, st, restart, s); e != nil {
			e.From = from
			started = append(started, e)

			continue
		}

		s.Slow(ctx, st.Item, from)
	}

	if len(started) > 0 {
		r.WaitEnds(started, func(e *StepEnd) { s.Moved("settle", e, e.From) })
		r.ApplyEnds(ctx, apply)
	}
}

// SettleStep ends the step, its stop and reads sent to a flight whose entry it returns, nil when it started none.
func (r *Engine) SettleStep(ctx context.Context, st *tracker.Step, restart bool, s *Settle) *StepEnd {
	ss, err := r.sessions.Get(ctx, SessionName(st))
	if err == nil && (ss != nil && (r.steps.Alive(ss) || ss.Starting()) || r.Adoptable(st, ss)) {
		if !r.Answered(st, s.Results(st.Step)) {
			return r.Timeout(ctx, st, s)
		}

		return r.endAwayOf(ctx, st, &StepEnd{Stop: true, Restart: restart}, s.Read)
	}

	done, err := r.DeadMove(ctx, st, restart, s)
	if err == nil && !done {
		return r.endAwayOf(ctx, st, &StepEnd{Restart: restart}, s.Read)
	}

	if err != nil {
		r.StepFailed(ctx, st, err)
	}

	return nil
}

// endAwayOf starts e's flight for the step's item; nil when the item cannot be read, which is reported.
func (r *Engine) endAwayOf(ctx context.Context, st *tracker.Step, e *StepEnd, read EndReader) *StepEnd {
	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		r.StepFailed(ctx, st, err)

		return nil
	}

	r.EndAway(ctx, st, &i, e, read)

	return e
}

// Stale stops an agent's step an item's new attempt left behind, as a head change does to a review; true when it did.
func (r *Engine) Stale(ctx context.Context, st *tracker.Step, s *Settle) bool {
	i, err := r.t.Get(ctx, st.Item)
	if err != nil || st.Attempt >= i.Attempt {
		return false
	}

	_ = r.sessions.Stop(ctx, SessionName(st))
	_, _ = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResStopped, Output: tracker.Output{Report: "a new attempt began"}})
	s.Stopped(ctx, st)

	return true
}

// Timeout stops in a flight a step past the time limit, sleep not counted, plus its tasks.make.long build waits; one
// still waiting is left, as its build stops itself. It returns the flight's entry, nil when it started none.
func (r *Engine) Timeout(ctx context.Context, st *tracker.Step, s *Settle) *StepEnd {
	if s.Timeout <= 0 {
		return nil
	}

	now, elapsed, ok := r.pastTimeout(ctx, st, s.Timeout)
	if !ok {
		return nil
	}

	if wait, running := r.steps.LongBuildWait(SessionName(st), now); running || elapsed <= s.Timeout+wait {
		return nil
	}

	result, err := s.TimeoutResult(ctx, st)
	if err != nil {
		r.Errorf(ctx, "runner-step", err, "%s #%d %s: %v", r.LeaderFor(ctx, st.Item), st.Item, st.Step, err)

		return nil
	}

	return r.endAwayOf(ctx, st, &StepEnd{Stop: true, Timeout: true, Result: result}, s.Read)
}

// pastTimeout says the step ran past limit without the Mac's sleep, both times as of one clock reading; false when
// that cannot be read.
func (r *Engine) pastTimeout(ctx context.Context, st *tracker.Step, limit time.Duration,
) (now time.Time, elapsed time.Duration, past bool) {
	read, err := r.CreditSleep(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-step", err, "%s #%d %s: %v", r.LeaderFor(ctx, st.Item), st.Item, st.Step, err)

		return read.Wall, 0, false
	}

	elapsed = read.Wall.Sub(time.Unix(st.Started, 0))
	if elapsed <= limit {
		return read.Wall, elapsed, false
	}

	// st.Slept is stale after a credit made since st was read.
	slept, err := r.t.SleptSeconds(ctx, st.ID)
	if errors.Is(err, tracker.ErrNoStep) {
		return read.Wall, 0, false
	}

	if err != nil {
		r.Errorf(ctx, "runner-step", err, "%s #%d %s: %v", r.LeaderFor(ctx, st.Item), st.Item, st.Step, err)

		return read.Wall, 0, false
	}

	elapsed -= time.Duration(slept) * time.Second

	return read.Wall, elapsed, elapsed > limit
}

// ApplyEnd records e's end unless its step ended meanwhile or belongs to an older attempt, as after a stop or a retry.
func (r *Engine) ApplyEnd(ctx context.Context, e *StepEnd, s *Settle) {
	defer s.Moved("settle apply", e, time.Now())

	i, err := r.t.Get(ctx, e.Item)

	var steps []tracker.Step
	if err == nil {
		steps, err = r.t.AllSteps(ctx, e.Item)
	}

	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: #%d step %d end: %v", e.Item, e.Step, err)

		return
	}

	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == e.Step })
	if k < 0 || steps[k].Ended != 0 || steps[k].Attempt < i.Attempt {
		return
	}

	st := steps[k]

	if err = e.Found.StopErr; err != nil {
		r.Errorf(ctx, "runner-step", err, "%s #%d %s: stop: %v", r.LeaderFor(ctx, st.Item), st.Item, st.Step, err)

		return
	}

	if e.Timeout {
		r.endTimedOut(ctx, &st, e.Result, s)

		return
	}

	// A dead session's step passed DeadMove before its flight; one the flight stopped has not yet.
	var done bool
	if e.Stop {
		done, err = r.DeadMove(ctx, &st, e.Restart, s)
	}

	if err == nil && !done {
		err = r.FinishFrom(ctx, &st, &e.Found, s)
	}

	if err != nil {
		r.StepFailed(ctx, &st, err)
	}
}

// TimeoutReport starts the report of a step the time limit ended.
const TimeoutReport = "timed out after "

// endTimedOut records the end of a step the time limit stopped.
func (r *Engine) endTimedOut(ctx context.Context, st *tracker.Step, result string, s *Settle) {
	_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: result,
		Output: tracker.Output{Report: TimeoutReport + s.Timeout.String()}})
	if err != nil {
		r.Errorf(ctx, "runner-step", err, "%s #%d %s: %v", r.LeaderFor(ctx, st.Item), st.Item, st.Step, err)

		return
	}

	s.Stopped(ctx, st)
}

// Rerun starts a step a patrol restart or an outage cut off over again, in the same round.
func (r *Engine) Rerun(ctx context.Context, st *tracker.Step, why string, s *Settle) error {
	extra, err := s.Extra(ctx, st)

	if err == nil && IsDesign(st.Step) {
		err = r.t.SetBlind(ctx, st.ID, false)
	}

	if err == nil {
		st.Started, err = r.t.RestartStep(ctx, st.ID)
	}

	if err == nil {
		err = s.Launch(ctx, st, extra)
	}

	if err != nil {
		_, endErr := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResLost,
			Output: tracker.Output{Report: "rerun " + why + ": " + err.Error()}})
		s.Stopped(context.WithoutCancel(ctx), st)

		return errors.Join(err, endErr)
	}

	r.Sayf("%s: #%d %s round %d rerun %s", r.LeaderFor(ctx, st.Item), st.Item, st.Step, st.Round, why)
	r.Problem(ctx, st.Item, fmt.Sprintf("%s round %d rerun %s", st.Step, st.Round, why))

	return nil
}

// FinishFrom records how a dead step ended, from what f read, and applies what it returned; an unusable answer is lost,
// to rerun once.
func (r *Engine) FinishFrom(ctx context.Context, st *tracker.Step, f *EndFound, s *Settle) error {
	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return err
	}

	end := r.EndFrom(ctx, st, i.Kind, f, s)

	if st.Step == tracker.StepTest && i.Kind == tracker.KindPart {
		r.Parts().RevertTest(ctx, &i, st, &end)
	}

	if TreeStep(st.Step) {
		end.Tree, end.Base = s.Tree(ctx, st, &i, &end, f)
	}

	if f.ReviewBase != "" {
		end.Base = f.ReviewBase
	}

	s.Snapshot(ctx, st, &i, end.Result, f)

	if i.Kind == tracker.KindReview && st.Step == tracker.StepReview {
		_, err = r.t.EndReview(ctx, st, &end)
	} else {
		_, err = r.t.EndStep(ctx, st.ID, &end)
	}

	s.Stopped(ctx, st)

	if err == nil {
		if perr := r.PruneRunDir(st, &end); perr != nil {
			r.Errorf(ctx, "runner-step", perr, "%s #%d %s: prune: %v", r.LeaderFor(ctx, st.Item), st.Item, st.Step, perr)
		}
	}

	return err
}

// EndFrom is how the step's log, as f read it, says it ended, its answer applied.
func (r *Engine) EndFrom(ctx context.Context, st *tracker.Step, kind tracker.Kind, f *EndFound, s *Settle) tracker.End {
	res, found := f.Log, f.Logged
	end := tracker.End{Result: tracker.ResLost, Tokens: res.Tokens, Minutes: Minutes(res.Duration, st.Started), Model: res.Model}

	switch {
	case res.Answer == nil || !slices.Contains(s.Results(st.Step), res.Answer.Result):
		end.Output.Report = NoResultReport(&res)

		if !found {
			r.KeepPlainLine(ctx, st, &end)
		}
	default:
		if report, blind := r.BlindReport(ctx, st, res.Answer.Report); blind {
			end.Output.Report = report

			break
		}

		end.Result, end.Output = res.Answer.Result, res.Answer.Output

		refused, err := s.Check(ctx, st, kind, &end, f)
		if err != nil {
			end.Result, end.Output = tracker.ResLost, tracker.Output{Report: err.Error()}

			break
		}

		r.AskOffAll(ctx, st, end.Output.AskOff)
		r.InstructAll(ctx, st, kind, end.Output.Instructions)
		r.RouteAll(ctx, st, kind, &end.Output)
		r.TellNotes(ctx, st, end.Output.Notes)
		r.TellRefused(ctx, st, refused)
		s.File(ctx, st, kind, &end)
	}

	return end
}

// LimitHeld counts the open steps no session runs whose log is a usage limit rejection, by the kind of their item;
// the engine's tracker and sessions are what each step's check reads.
func (r *Engine) LimitHeld(ctx context.Context) map[tracker.Kind]int {
	out := map[tracker.Kind]int{}

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return out
	}

	for i := range open {
		if kind, ok := r.LimitHeldKind(ctx, &open[i], r.t, r.sessions); ok {
			out[kind]++
		}
	}

	return out
}

// LimitHeldKind is the item kind of an open step that waits on a limit rejection with no session running.
func (r *Engine) LimitHeldKind(ctx context.Context, st *tracker.Step, t *tracker.Store, ss Sessions) (tracker.Kind, bool) {
	if st.Step == tracker.StepTest {
		return "", false
	}

	if res, ok := ReadLog(r.StepLog(st)); !ok || !res.Limits.Rejected {
		return "", false
	}

	if s, err := ss.Get(ctx, SessionName(st)); err == nil && s != nil && (r.steps.Alive(s) || s.Starting()) {
		return "", false
	}

	it, err := t.Get(ctx, st.Item)
	if err != nil {
		return "", false
	}

	return it.Kind, true
}

// StepFailed reports an error ending the step to its leader and as the item's problem.
func (r *Engine) StepFailed(ctx context.Context, st *tracker.Step, err error) {
	r.Errorf(ctx, "runner-step", err, "%s #%d %s: %v", r.LeaderFor(ctx, st.Item), st.Item, st.Step, err)
	r.Problem(ctx, st.Item, st.Step+": "+err.Error())
}

// Answered says the step's log holds a non-error result with one of the allowed answers.
func (r *Engine) Answered(st *tracker.Step, allowed []string) bool {
	res, ok := ReadLog(r.StepLog(st))

	return ok && !res.IsError && res.Answer != nil && slices.Contains(allowed, res.Answer.Result)
}

// Adoptable says the step's own claude still runs on its log though its session row lost it, as after a restart.
func (r *Engine) Adoptable(st *tracker.Step, s *session.Session) bool {
	if st.PID <= 0 || s != nil && s.PID == st.PID {
		return false
	}

	if _, err := os.Stat(r.StepLog(st)); err != nil {
		return false
	}

	return r.steps.Alive(&session.Session{Name: SessionName(st), PID: st.PID})
}

// DeadMove reruns a dead step a restart, an outage or a usage limit cut off, or holds one that is still cut; done says
// it did either, else the step's end is to be recorded.
func (r *Engine) DeadMove(ctx context.Context, st *tracker.Step, restart bool, s *Settle) (done bool, err error) {
	rerun := func(ctx context.Context, st *tracker.Step, why string) error { return r.Rerun(ctx, st, why, s) }
	allowed := s.Results(st.Step)

	if _, found := ReadLog(r.StepLog(st)); restart && !found && st.Step != tracker.StepTest {
		return true, rerun(ctx, st, "after a patrol restart")
	}

	if again, hold := r.HeldByLimit(ctx, st); again {
		return true, rerun(ctx, st, "after a usage limit")
	} else if hold {
		return true, nil
	}

	if again, hold := r.HeldByAPIError(ctx, st); again {
		return true, rerun(ctx, st, "after an API error")
	} else if hold {
		return true, nil
	}

	again, hold := r.CutByOutage(ctx, st, allowed)

	switch {
	case hold:
		return true, nil
	case again:
		return true, rerun(ctx, st, "after an outage")
	}

	return false, nil
}

// CutByOutage holds a dead step that ended lost or blocked while its kind is not live, and reruns it once live; no end is recorded.
func (r *Engine) CutByOutage(ctx context.Context, st *tracker.Step, allowed []string) (again, hold bool) {
	if st.Step == tracker.StepTest || !CutShort(r.StepLog(st), allowed) {
		return false, false
	}

	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return false, false
	}

	if !r.IsLive(i.Kind) {
		if merr := r.t.MarkCut(ctx, st.ID); merr != nil {
			r.Errorf(ctx, "runner-tick", merr, "steward: #%d step %d: %v", st.Item, st.ID, merr)
		}

		return false, true
	}

	was, err := r.t.TakeCut(ctx, st.ID)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "steward: #%d step %d: %v", st.Item, st.ID, err)
	}

	return was, false
}

// CutShort says the log at path ends in none of the allowed answers, or in a blocked one.
func CutShort(path string, allowed []string) bool {
	res, _ := ReadLog(path)

	return res.Answer == nil || !slices.Contains(allowed, res.Answer.Result) || res.Answer.Result == tracker.ResBlocked
}

// HeldByLimit holds a dead step whose log is a usage limit rejection until its reset time passes and its kind is live,
// then reruns it, recording no end; a test step ends lost, as holding it would keep its devkube lease.
func (r *Engine) HeldByLimit(ctx context.Context, st *tracker.Step) (again, hold bool) {
	if st.Step == tracker.StepTest {
		return false, false
	}

	path := r.StepLog(st)

	res, ok := ReadLog(path)
	if !ok || !res.Limits.Rejected {
		return false, false
	}

	until := time.Unix(res.Limits.Until, 0)
	if res.Limits.Until == 0 {
		if info, err := os.Stat(path); err == nil {
			until = info.ModTime().Add(r.tun.LimitGrace)
		}
	}

	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return false, false
	}

	if time.Now().Before(until) || !r.IsLive(i.Kind) {
		return false, true
	}

	return true, false
}

// apiRetried says the step was already rerun after an API error; a store error reads as not rerun.
func (r *Engine) apiRetried(ctx context.Context, st *tracker.Step) bool {
	retried, err := r.t.APIRetried(ctx, st.ID)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "steward: #%d step %d: %v", st.Item, st.ID, err)
	}

	return retried
}

// HeldByAPIError holds a dead step that ended in an API error for LimitGrace, then reruns it once with no end recorded.
func (r *Engine) HeldByAPIError(ctx context.Context, st *tracker.Step) (again, hold bool) {
	if st.Step == tracker.StepTest {
		return false, false
	}

	path := r.StepLog(st)

	res, ok := ReadLog(path)
	if !ok || res.APIError == "" {
		return false, false
	}

	if r.apiRetried(ctx, st) {
		return false, false
	}

	until := time.Now()
	if info, err := os.Stat(path); err == nil {
		until = info.ModTime().Add(r.tun.LimitGrace)
	}

	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		return false, false
	}

	if time.Now().Before(until) || !r.IsLive(i.Kind) {
		return false, true
	}

	if err := r.t.MarkAPIRetried(ctx, st.ID); err != nil {
		r.Errorf(ctx, "runner-tick", err, "steward: #%d step %d: %v", st.Item, st.ID, err)

		return false, true
	}

	return true, false
}

// IsDesign says the step looks at a preview page: a design or mockup.
func IsDesign(step string) bool { return step == tracker.StepDesign || step == tracker.StepMockup }

// PruneRunDir removes the files of an ended design or mockup step's run dir that its answer names no shot by; a lost
// step keeps all.
func (r *Engine) PruneRunDir(st *tracker.Step, end *tracker.End) error {
	if !IsDesign(st.Step) || end.Result == tracker.ResLost {
		return nil
	}

	run, err := filepath.EvalSymlinks(r.RunDir(st))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("run dir: %w", err)
	}

	root, err := os.OpenRoot(run)
	if err != nil {
		return fmt.Errorf("run dir: %w", err)
	}

	defer func() { _ = root.Close() }()

	if err = removeUnnamed(root, run, namedShots(run, r.RunDir(st), &end.Output)); err != nil {
		return fmt.Errorf("prune run dir: %w", err)
	}

	return nil
}

// removeUnnamed removes every file of root, the dir run, that keep lacks, and the subdirs that leaves empty.
func removeUnnamed(root *os.Root, run string, keep map[string]bool) error {
	var dirs []string

	err := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, werr error) error {
		switch {
		case werr != nil:
			return werr
		case d.IsDir():
			if path != "." {
				dirs = append(dirs, path)
			}
		case !keep[filepath.Join(run, path)]:
			return root.Remove(path)
		}

		return nil
	})

	// Deepest first; a dir that still holds a kept file refuses the remove.
	for _, dir := range slices.Backward(dirs) {
		_ = root.Remove(dir)
	}

	if err != nil {
		return fmt.Errorf("walk: %w", err)
	}

	return nil
}

// namedShots are the resolved files of the run dir that out names as a shot.
func namedShots(run, base string, out *tracker.Output) map[string]bool {
	named := slices.Clone(out.Shots)

	all := slices.Concat(out.Findings, out.Dropped)
	for i := range all {
		named = append(named, all[i].Shot)
	}

	for k := range out.StepAsks {
		named = append(named, out.StepAsks[k].Shots...)
	}

	keep := map[string]bool{}

	for _, p := range named {
		if src, ok := Inside(run, base, p); ok && p != "" {
			keep[src] = true
		}
	}

	return keep
}

// BlindReport is the report of a design or mockup step whose answer, said, does not count: it could not look at the page.
func (r *Engine) BlindReport(ctx context.Context, st *tracker.Step, said string) (report string, blind bool) {
	if !IsDesign(st.Step) {
		return "", false
	}

	blind, err := r.t.Blind(ctx, st.ID)

	switch {
	case err != nil:
		return err.Error(), true
	case blind:
		return "cmux was unavailable, the step could not look at the page\n\n" + said, true
	}

	return "", false
}

// NoResultReport is a lost step's report: why its log holds no usable answer, as far as the result line says.
func NoResultReport(res *LogResult) string {
	report := flow.ErrNoResult.Error()
	if res.APIError != "" {
		report += "; " + res.APIError
	}

	if len(res.Denied) > 0 {
		report += "; denied: " + strings.Join(res.Denied, ", ")
	}

	return report
}

// KeepPlainLine puts a result-less log's last plain-text line, as a launch error, in end's report and the journal.
func (r *Engine) KeepPlainLine(ctx context.Context, st *tracker.Step, end *tracker.End) {
	line := lastPlainLine(r.StepLog(st))
	if line == "" {
		return
	}

	end.Output.Report += "; " + line

	task := ""
	if i, err := r.t.Get(ctx, st.Item); err == nil {
		task = i.Task
	}

	r.ErrorfFor(ctx, "runner-step", st.Item, task, flow.ErrNoResult, "%s #%d %s: %v: %s",
		r.LeaderFor(ctx, st.Item), st.Item, st.Step, flow.ErrNoResult, line)
}

// lastPlainLine is the last non-empty line of the log that is no JSON, whole or truncated, cut to maxPlainLine bytes.
func lastPlainLine(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	for _, raw := range slices.Backward(bytes.Split(data, []byte("\n"))) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 || line[0] == '{' || json.Valid(line) {
			continue
		}

		return strings.ToValidUTF8(string(line[:min(len(line), maxPlainLine)]), "")
	}

	return ""
}

// TellRefused sends the item's leader the texts to the user a step's kept answer holds a command in; a failed lookup
// is only logged.
func (r *Engine) TellRefused(ctx context.Context, st *tracker.Step, refused error) {
	if refused == nil {
		return
	}

	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		r.Errorf(ctx, "runner-step", err, "#%d %s: refused texts: %v", st.Item, st.Step, err)

		return
	}

	r.TellStep(ctx, &i, st, fmt.Sprintf("#%d %s: the answer is kept and its texts go to the user as is, but they hold "+
		"a command outside its place (an ask's `command` and `dir`, else a fenced block):\n%v", i.ID, BriefRole(st), refused))
}

// AskOffAll asks the user to turn off the instructions a step returned, as the step's agent; a refused ask is only a warning.
func (r *Engine) AskOffAll(ctx context.Context, st *tracker.Step, asks []tracker.AskOff) {
	if len(asks) == 0 {
		return
	}

	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		r.Errorf(ctx, "runner-step", err, "#%d %s: instruction asks: %v", st.Item, st.Step, err)

		return
	}

	for k := range asks {
		err = r.asks.AskOff(ctx, BriefRole(st), st.Step, &i, &asks[k])
		if errors.Is(err, ErrAskOffRefused) {
			r.WarnfFor("runner-ask-off", st.Item, i.Task,
				"%s #%d %s: patrol refused only the ask-off of instruction #%d, the step result is kept: %v",
				r.LeaderFor(ctx, st.Item), st.Item, st.Step, asks[k].Instruction, err)

			continue
		}

		if err != nil {
			r.Errorf(ctx, "runner-step", err, "%s #%d %s: instruction #%d: %v", r.LeaderFor(ctx, st.Item), st.Item, st.Step,
				asks[k].Instruction, err)
		}
	}
}

// InstructAll proposes the instructions of a part's code step or a part or MR review; a refused one goes to the leader.
// A triage's go through the issue flow.
func (r *Engine) InstructAll(ctx context.Context, st *tracker.Step, kind tracker.Kind, list []tracker.RepoInstruction) {
	partCode := kind == tracker.KindPart && st.Step == tracker.StepCode
	review := st.Step == tracker.StepReview && (kind == tracker.KindPart || kind == tracker.KindReview)

	if !partCode && !review {
		return
	}

	for _, in := range list {
		from := fmt.Sprintf("From #%d %s, step %s.", st.Item, BriefRole(st), st.Step)

		err := r.asks.Instruct(ctx, BriefRole(st), tracker.LeaderOf(kind), in.Target, in.Repos, in.Text,
			strings.TrimSpace(in.Detail+"\n"+from))
		if err != nil {
			r.instructRefused(ctx, st, in.Target, in.Text, in.Detail, err)
		}
	}
}

// instructRefused reports a refused instruction and tells it to the item's leader.
func (r *Engine) instructRefused(ctx context.Context, st *tracker.Step, target, text, detail string, err error) {
	r.InstructFailedf(ctx, err, "#%d %s: instruction for %s: %v", st.Item, st.Step, target, err)

	i, gerr := r.t.Get(ctx, st.Item)
	if gerr != nil {
		r.Errorf(ctx, "runner-step", gerr, "#%d %s: refused instruction: %v", st.Item, st.Step, gerr)

		return
	}

	r.TellStep(ctx, &i, st, fmt.Sprintf("#%d %s instruction for %s refused: %v\n%s\n%s",
		i.ID, BriefRole(st), target, err, text, detail))
}

// InstructFailedf keeps an over-long text, the agent's mistake, out of patrol.error.
func (r *Engine) InstructFailedf(ctx context.Context, err error, format string, args ...any) {
	if errors.Is(err, instruction.ErrLong) {
		r.Sayf(format, args...)

		return
	}

	r.Errorf(ctx, "runner-instruction", err, format, args...)
}

// TellNotes sends each finding about patrol a step returned to the item's leader; a failed lookup is only logged.
func (r *Engine) TellNotes(ctx context.Context, st *tracker.Step, notes []tracker.Note) {
	if len(notes) == 0 {
		return
	}

	i, err := r.t.Get(ctx, st.Item)
	if err != nil {
		r.Errorf(ctx, "runner-step", err, "#%d %s: patrol notes: %v", st.Item, st.Step, err)

		return
	}

	for _, n := range notes {
		r.TellStep(ctx, &i, st, fmt.Sprintf("#%d %s patrol note %s: %s\nFile it in `issues`, answer it, or close it.",
			i.ID, BriefRole(st), n.Kind, n.Text))
	}
}

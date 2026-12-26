package issueflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/contract"
	"patrol/internal/deputy"
	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// AnswerDeputy answers the issue's open ask with the option key as the deputy, on the verdicts of the approvers its
// rule names, read anew from the lane. A refusal is deputy.ErrUser or tracker.ErrDeputy, and nothing is stored.
func (r *Runner) AnswerDeputy(ctx context.Context, ask int64, key, text string, verdicts []deputy.Verdict) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.answerDeputy(ctx, ask, key, text, verdicts, nil)
}

// deputyInput is askInput with the lane read anew; an issue that holds keeps is tracker.ErrDeputyHeld.
func (r *Runner) deputyInput(ctx context.Context, ask int64) (*flow.Input, *tracker.Ask, error) {
	return r.askInput(ctx, ask, func(id int64) error {
		i, gerr := r.t.Get(ctx, id)
		if gerr != nil {
			return gerr
		}

		if r.holds(ctx, &i) {
			return fmt.Errorf("%w: #%d is stopped or its intake is off", tracker.ErrDeputyHeld, id)
		}

		ferr := r.laneFlight(ctx, id)
		r.dropLane(id)

		return ferr
	})
}

// answerDeputy is AnswerDeputy under r.mu; told, when set, is stored with the answer.
func (r *Runner) answerDeputy(ctx context.Context, ask int64, key, text string, verdicts []deputy.Verdict,
	told *tracker.DeputyTold) error {
	in, a, err := r.deputyInput(ctx, ask)
	if err != nil {
		return err
	}

	k := slices.IndexFunc(a.Options, func(o tracker.Option) bool { return o.Key == key })
	if k < 0 {
		return fmt.Errorf("%w: ask %d has no option %q", tracker.ErrInvalid, ask, key)
	}

	for i := range verdicts {
		switch v := &verdicts[i]; {
		case v.Ask != ask:
			return fmt.Errorf("%w: %s judged ask %d, not %d", deputy.ErrUser, v.By, v.Ask, ask)
		case v.Key != key:
			return fmt.Errorf("%w: %s picked %q, not %q", deputy.ErrUser, v.By, v.Key, key)
		}
	}

	answer := tracker.DeputyAnswer{Key: key, Text: text, Told: told}

	if a.Options[k].Action == tracker.ActLand {
		if perr := landPick(in, a, &a.Options[k]); perr != nil {
			return perr
		}

		answer.Tree = in.Tree
	}

	facts, card := r.deputyFacts(ctx, in, a, a.Options[k].Action)
	if facts.Err != nil {
		return fmt.Errorf("facts of ask %d: %w", ask, facts.Err)
	}

	rule := deputy.Decide(facts)

	if rerr := rule.Accept(verdicts, facts, card); rerr != nil {
		return rerr
	}

	answer.Level, answer.Basis = rule.Level, basisOf(&rule)

	if _, err = r.t.AnswerDeputy(ctx, ask, &answer); err != nil {
		return err
	}

	r.wake()

	return nil
}

func basisOf(rule *deputy.Rule) []string {
	if len(rule.By) == 0 {
		return []string{tracker.BasisRule}
	}

	return rule.By
}

// deputyTag is ` by the deputy, on NAME's verdict` for a deputy's answer, "" for the user's.
func deputyTag(a *tracker.Ask) string {
	if a.By != tracker.AuthorDeputy {
		return ""
	}

	return " by the " + a.AnsweredBy()
}

// landPick refuses a Land of a change the ask was not put on, and one that leaves out a required reload.
func landPick(in *flow.Input, a *tracker.Ask, o *tracker.Option) error {
	if slices.ContainsFunc(a.Options, func(x tracker.Option) bool { return x.Required && x.Key != o.Key }) {
		return fmt.Errorf("%w: ask %d lands with its reload only", tracker.ErrInvalid, a.ID)
	}

	if !answeredOnTree(in, a) {
		return fmt.Errorf("%w: the change is no longer the one ask %d is about", deputy.ErrUser, a.ID)
	}

	return nil
}

// Around is what the deputy's pass takes from outside the runner: Behind counts main's commits the running build lacks,
// Intake that the steward takes new issues, Here that the user is at a page and gets AnswerPause before the deputy takes an
// ask, Held why no step may start now or "", Limited that an approver's account may not.
type Around struct {
	Behind func(context.Context) (int, error)
	Intake bool
	Here   bool
	Held   string
	// Reload says Held is patrol's own reload, which leaves a held ask to the deputy.
	Reload  bool
	Limited func(agent string) bool
	// Instructions are the texts of the live instructions the deputy reads; over are the ids of those that do not fit.
	Instructions func(context.Context) (texts []string, over []int64, err error)
	// Judge starts the run of the opened row on the prompt and returns at once.
	Judge func(ctx context.Context, row *tracker.DeputyVerdict, prompt string)
}

// deputyPass is one pass at the user's level over the queue w as of now.
type deputyPass struct {
	*Runner

	level  tracker.DeputyLevel
	around Around
	now    time.Time
	w      tracker.Watch
	starts []judgeStart
	noted  map[int64]DeputyWait // the pass's waits by ask
	dues   map[int64]int64      // when it may take the asks it pauses before
	kept   map[int64]bool       // the listed asks, true for one still the deputy's
}

// DeputyPass settles asks by rule or verdict, retries stalled steps and tells of an idle steward; on trial it only records,
// at off nothing. The one model it starts is an approver's run, once per ask, tree and card version.
func (r *Runner) DeputyPass(ctx context.Context, a Around) error {
	level, err := r.t.DeputyLevel(ctx)
	if err != nil {
		r.judgeWaits.dropDues()

		return err
	}

	if level.Chosen && level.Level == 0 {
		r.judgeWaits.put(nil, nil, nil, 0)

		return nil
	}

	p := deputyPass{Runner: r, level: level, around: a, now: r.now(), noted: map[int64]DeputyWait{},
		dues: map[int64]int64{}, kept: map[int64]bool{}}
	if p.w, err = r.t.Watch(ctx, p.now); err != nil {
		r.judgeWaits.dropDues()

		return err
	}

	for k := range p.w.Asks {
		p.kept[p.w.Asks[k].ID] = false

		if aerr := p.answer(ctx, &p.w.Asks[k]); aerr != nil {
			r.errorf(ctx, "runner-deputy", aerr, "#%d ask %d of the deputy: %v", p.w.Asks[k].Item, p.w.Asks[k].ID, aerr)
		}

		for i := range p.starts {
			p.around.Judge(ctx, &p.starts[i].row, p.starts[i].prompt)
		}

		p.starts = nil
	}

	for _, w := range r.judgeWaits.put(p.noted, p.dues, p.kept, p.now.Unix()) {
		r.board.SayItemf(w.Item, "deputy: ask %d %s", w.Ask, w.Why)
	}

	return errors.Join(p.stalls(ctx), p.idle(ctx))
}

func (p *deputyPass) note(item, ask int64, why string) {
	p.noted[ask] = DeputyWait{Ask: ask, Item: item, Why: why}
}

// keep leaves the ask to the deputy, which holds its push.
func (p *deputyPass) keep(ask int64) { p.kept[ask] = true }

// noteHeld notes Around.Held on a held ask, unless the user stopped its issue.
func (p *deputyPass) noteHeld(ctx context.Context, w *tracker.WatchAsk) error {
	if p.around.Held == "" {
		return nil
	}

	i, err := p.t.Get(ctx, w.Item)
	if err != nil {
		return err
	}

	if p.runOf(ctx, &i) != tracker.RunStop {
		p.note(w.Item, w.ID, p.around.Held)
	}

	return nil
}

// keyed is key under the pass's mode, so a trial's record never stands for an acting one.
func (p *deputyPass) keyed(key string) string { return key + ":" + p.mode() }

func (p *deputyPass) mode() string {
	if p.level.Chosen {
		return tracker.ToldAct
	}

	return tracker.ToldTrial
}

// tell stores d once; a key stored already runs no write, which would take the writer lock.
func (p *deputyPass) tell(ctx context.Context, d *tracker.DeputyTold, outcome, why string) error {
	if told, err := p.t.Told(ctx, d.Key); err != nil || told {
		return err
	}

	d.Mode, d.Outcome, d.Why = p.mode(), outcome, why
	_, err := p.t.Tell(ctx, d)

	return err
}

// answer settles the ask or tells why it is the user's, once per ask, card version and level; a held ask, one whose lane is
// in flight and one its approvers judge wait for the next pass, and one the user took is left alone.
func (p *deputyPass) answer(ctx context.Context, w *tracker.WatchAsk) error {
	if taken, err := p.t.Told(ctx, tracker.TakenKey(w.ID)); err != nil || taken {
		return err
	}

	card, err := p.cardVersion(ctx, w.Item)
	if err != nil {
		return err
	}

	key := fmt.Sprintf("ask:%d:card%d:%d", w.ID, card, p.level.Level)
	if !p.level.Chosen {
		key = fmt.Sprintf("ask:%d:card%d:%s", w.ID, card, tracker.ToldTrial)
	}

	if told, terr := p.t.Told(ctx, key); terr != nil || told {
		return terr
	}

	switch wait, jerr := p.judging(ctx, w.ID, card); {
	case jerr != nil:
		return jerr
	case wait:
		p.keep(w.ID)

		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	told := &tracker.DeputyTold{Key: key, Act: tracker.ToldAnswer, Item: w.Item, Ask: w.ID}

	hold, err := p.t.DeputyHold(ctx, w.Item)
	if err != nil {
		return err
	}

	if hold != nil {
		// `check0` is part of the stored keys: a new shape tells of a held ask again.
		told.Key = fmt.Sprintf("ask:%d:held:check0:comment%d", w.ID, hold.Comment)
		outcome, why := deputy.Answers(&deputy.Rule{}, p.level, hold, nil)

		return p.tell(ctx, told, outcome, why)
	}

	err = p.settle(ctx, w.ID, card, told)

	switch {
	case errors.Is(err, tracker.ErrDeputyHeld):
		return p.noteHeld(ctx, w)
	case errors.Is(err, ErrFlight):
		p.note(w.Item, w.ID, "")
		p.keep(w.ID)

		return nil
	case errors.Is(err, tracker.ErrState):
		return nil
	case errors.Is(err, deputy.ErrUser), errors.Is(err, tracker.ErrDeputy):
		return p.tell(ctx, told, tracker.ToldLeft, err.Error())
	}

	return err
}

// settle answers the ask by rule or on its approvers' verdicts, has them judge it, pauses for a user who is here, or
// stores told in its place; under r.mu.
func (p *deputyPass) settle(ctx context.Context, ask, card int64, told *tracker.DeputyTold) error {
	in, a, err := p.deputyInput(ctx, ask)
	if err != nil {
		return err
	}

	option, err := deputy.Pick(a.Options, p.w.Counts[tracker.StateWorking] > 0, func() (int, error) { return p.around.Behind(ctx) })
	if err != nil {
		return err
	}

	told.Pick = option.Key

	if option.Action == tracker.ActLand {
		if perr := landPick(in, a, &option); perr != nil {
			return perr
		}
	}

	facts, _ := p.deputyFacts(ctx, in, a, option.Action)
	if facts.Err != nil {
		return fmt.Errorf("facts of ask %d: %w", ask, facts.Err)
	}

	rule := deputy.Decide(facts)

	verdicts, err := p.verdicts(ctx, ask, in.Tree, card)
	if err != nil {
		return err
	}

	by, judged := missing(&rule, verdicts), verdicts
	if awaited(&rule, verdicts) {
		judged = nil
	}

	outcome, why := deputy.Answers(&rule, p.level, nil, judged)

	switch outcome {
	case deputy.ToldJudge:
		return p.judge(ctx, in, a, &rule, by, &option, facts, card)
	case tracker.ToldDid:
		if p.pause(a) {
			p.keep(a.ID)

			return nil
		}
	default:
		return p.tell(ctx, told, outcome, why)
	}

	text := ""
	if len(judged) > 0 {
		told.Pick, text = judged[0].Key, judged[0].Text
	}

	told.Mode, told.Outcome, told.Why = p.mode(), outcome, why

	if aerr := p.answerDeputy(ctx, ask, told.Pick, text, judged, told); aerr != nil {
		return aerr
	}

	// The answer puts the issue in work, which the pass's one Watch does not show the next ask.
	p.w.Counts[tracker.StateWorking]++

	return nil
}

// stalls retries each working issue that stands without a step.
func (p *deputyPass) stalls(ctx context.Context) error {
	items, err := p.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: []tracker.State{tracker.StateWorking}})
	if err != nil {
		return err
	}

	open, err := p.t.OpenSteps(ctx)
	if err != nil {
		return err
	}

	for k := range items {
		i := &items[k]
		if i.Shape.Pull || !stepless(i, open) || p.waits(i.ID) {
			continue
		}

		if serr := p.stall(ctx, i); serr != nil {
			p.errorf(ctx, "runner-deputy", serr, "#%d stall of the deputy: %v", i.ID, serr)
		}
	}

	return nil
}

// waits says the issue has an open ask or a standing `needs you`.
func (p *deputyPass) waits(id int64) bool {
	return slices.ContainsFunc(p.w.Asks, func(a tracker.WatchAsk) bool { return a.Item == id }) ||
		slices.ContainsFunc(p.w.NeedsYou, func(n tracker.WatchProblem) bool { return n.Item == id })
}

// stall retries the issue's next step once per attempt and rerun asked by others; the lane is read last.
func (p *deputyPass) stall(ctx context.Context, i *tracker.Item) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	s, err := p.stood(ctx, i)
	if err != nil {
		return err
	}

	if act, _ := s.Verdict(); act == "" {
		return nil
	}

	if ferr := p.laneFlight(ctx, i.ID); ferr != nil {
		if errors.Is(ferr, ErrFlight) {
			return nil
		}

		return ferr
	}

	in, err := p.Input(ctx, i)
	if err != nil {
		return err
	}

	seq, err := p.t.RetriedByOthers(ctx, i.ID)
	if err != nil {
		return err
	}

	next := flow.Next(in)
	told := &tracker.DeputyTold{Key: p.keyed(fmt.Sprintf("stall:%d:%d:%s:%d", i.ID, i.Attempt, next.Step, seq)),
		Act: tracker.ToldRetry, Item: i.ID, Pick: next.Step}

	s.Launch = next.Kind == flow.Launch
	if s.Told, err = p.t.Told(ctx, told.Key); err != nil {
		return err
	}

	act, why := s.Verdict()

	switch {
	case act == "" || s.Told && !p.level.Chosen:
		return nil
	case !p.level.Chosen:
		return p.tell(ctx, told, tracker.ToldWould, why)
	case act == tracker.ToldLeft:
		told.Key += ":" + tracker.ToldLeft

		return p.tell(ctx, told, act, why)
	}

	told.Mode, told.Outcome, told.Why = p.mode(), tracker.ToldDid, why

	return p.retry(ctx, i.ID, next.Step, told)
}

// stood are the stall facts that need no lane, Launch assumed.
func (p *deputyPass) stood(ctx context.Context, i *tracker.Item) (*deputy.Stall, error) {
	since, _, err := p.lastStepEnd(ctx, i)
	if err != nil {
		return nil, err
	}

	d, _, err := p.t.Decision(ctx, i.ID)
	if err != nil {
		return nil, err
	}

	retried, err := p.t.DeputyRetried(ctx, i.ID)
	if err != nil {
		return nil, err
	}

	hold, err := p.t.DeputyHold(ctx, i.ID)
	if err != nil {
		return nil, err
	}

	held := hold != nil || p.around.Held != "" || p.flightsHeld() || p.holds(ctx, i)

	return &deputy.Stall{Now: p.now, Since: time.Unix(max(since, i.Updated, d.At, retried), 0), Launch: true, Held: held,
		Reason: d.Reason}, nil
}

// retry stores the retry and drops what the runner keeps against the step's next start; under r.mu.
func (p *deputyPass) retry(ctx context.Context, id int64, step string, told *tracker.DeputyTold) error {
	done, err := p.t.RetryDeputy(ctx, step, told)
	if errors.Is(err, tracker.ErrDeputy) || errors.Is(err, tracker.ErrState) {
		return nil
	}

	if err != nil || !done {
		return err
	}

	p.dropFailure(ctx, id)
	p.dropPreviewDelay(id)
	p.land.ClearDelay(id)
	p.wake()

	return nil
}

// idle tells once of each `needs you`, new issue and user comment the steward leaves standing.
func (p *deputyPass) idle(ctx context.Context) error {
	outcome := tracker.ToldLeft
	if !p.level.Chosen {
		outcome = tracker.ToldWould
	}

	over := func(minutes int64, limit time.Duration) bool { return time.Duration(minutes)*time.Minute >= limit }
	say := func(item int64, key, format string, args ...any) error {
		return p.tell(ctx, &tracker.DeputyTold{Key: p.keyed(key), Act: tracker.ToldIdle, Item: item}, outcome, fmt.Sprintf(format, args...))
	}

	var errs []error

	for _, n := range p.w.NeedsYou {
		if over(n.Minutes, deputy.IdleTalk) {
			errs = append(errs, say(n.Item, fmt.Sprintf("needs:%d:%d", n.Item, n.At), "%s", n.Text))
		}
	}

	for _, n := range p.w.Stale {
		if p.around.Intake && over(n.Minutes, deputy.IdleNew) {
			errs = append(errs, say(n.Item, fmt.Sprintf("new:%d:%d", n.Item, n.At), "new for %d min with the intake on", n.Minutes))
		}
	}

	for _, c := range p.w.Comments {
		if over(c.Minutes, deputy.IdleTalk) {
			errs = append(errs, say(c.Item, fmt.Sprintf("comment:%d", c.ID), "comment %d has no answer for %d min", c.ID, c.Minutes))
		}
	}

	return errors.Join(errs...)
}

// deputyHeld is land.ErrHeld for an issue whose newest answer is the deputy's Land while a deputy hold is on it or
// cannot be read.
func (r *Runner) deputyHeld(ctx context.Context, id int64) error {
	asks, err := r.t.Asks(ctx, id)
	if err != nil {
		return err
	}

	a := flow.NewestAnswer(asks)
	if a == nil || a.By != tracker.AuthorDeputy || !landAnswer(a) {
		return nil
	}

	switch hold, herr := r.t.DeputyHold(ctx, id); {
	case herr != nil:
		return fmt.Errorf("%w: %w", land.ErrHeld, herr)
	case hold == nil:
		return nil
	default:
		return fmt.Errorf("%w: comment %d has no answer", land.ErrHeld, hold.Comment)
	}
}

// deputyLandStands says no deputy hold is on the item, and the rules and the user's level would still give the deputy
// its Land a on the approvers it had; whether the checks hold is the flow's own question.
func (r *Runner) deputyLandStands(ctx context.Context, in *flow.Input, a *tracker.Ask) bool {
	hold, err := r.t.DeputyHold(ctx, in.Item.ID)
	if err != nil {
		r.errorf(ctx, "runner-deputy", err, "#%d deputy hold: %v", in.Item.ID, err)

		return false
	}

	if hold != nil {
		return false
	}

	level, err := r.t.DeputyLevel(ctx)
	if err != nil {
		r.errorf(ctx, "runner-deputy", err, "#%d deputy level: %v", in.Item.ID, err)

		return false
	}

	facts, _ := r.deputyFacts(ctx, in, a, tracker.ActLand)
	facts.Passed = true
	rule := deputy.Decide(facts)

	return level.Chosen && rule.Level > 0 && rule.Level <= level.Level &&
		!slices.ContainsFunc(rule.By, func(by string) bool { return !slices.Contains(a.Basis, by) })
}

// deputyFacts are what code reads of the ask a for an answer of the action, and the newest version of the card.
func (r *Runner) deputyFacts(ctx context.Context, in *flow.Input, a *tracker.Ask, action string) (f *deputy.Facts, card int64) {
	f = &deputy.Facts{Item: in.Item.Kind, Action: action, Size: in.Item.Size, Tree: in.Tree, Changed: in.Changed,
		Approvals: in.Item.Approvals, Conflict: len(in.Conflict) > 0}

	if in.Item.Shape.Pull {
		return f, 0
	}

	if f.Ask, f.Err = r.deputyAskKind(ctx, a); f.Err != nil {
		return f, 0
	}

	switch f.Ask {
	case flow.AskGroom:
		var d tracker.Doc

		d, f.Err = r.t.LatestDoc(ctx, in.Item.ID, tracker.DocGroom)
		card = int64(d.Version)
	case flow.AskMockup:
		f.Shots, f.Err = r.hasShots(ctx, a)
	case flow.AskFinal:
		f.Tap, f.Passed, f.Disputed = flow.TapReasons(in), flow.Passed(in), designDisputed(in.Steps)
		f.Files, f.Err = r.deputyFiles(ctx, in)

		if f.Err == nil {
			f.Err = r.deputyPlain(ctx, in.Item.ID, f)
		}

		if f.Err == nil && !f.Conflict && in.Base != "" {
			var stat diffStat

			stat, f.Err = r.laneStat(ctx, in.Item.ID, in.Base)
			f.Big = deputy.Big(stat.lines, stat.files)
		}
	}

	return f, card
}

// deputyAskKind tells the ask by the step it follows, that step's result and what its options do; "" for no match.
func (r *Runner) deputyAskKind(ctx context.Context, a *tracker.Ask) (string, error) {
	steps, err := r.t.AllSteps(ctx, a.Item)
	if err != nil {
		return "", err
	}

	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == a.Step })
	if k < 0 {
		return "", nil
	}

	return askKind(&steps[k], a.Options), nil
}

func askKind(s *tracker.Step, options []tracker.Option) string {
	has := func(action string) bool {
		return slices.ContainsFunc(options, func(o tracker.Option) bool { return o.Action == action })
	}
	known := []string{tracker.ActApprove, tracker.ActReply, tracker.ActDrop}
	answer := flow.StuckOptions()[0].Key

	switch {
	case has(tracker.ActLand):
		return flow.AskFinal
	case has(tracker.ActContinue) && has(tracker.ActAccept):
		return flow.AskCap
	case slices.ContainsFunc(options, func(o tracker.Option) bool { return !slices.Contains(known, o.Action) }):
		return ""
	case has(tracker.ActApprove) && s.Step == tracker.StepGroom && s.Result == tracker.ResGroomed:
		return flow.AskGroom
	case has(tracker.ActApprove) && s.Step == tracker.StepMockup:
		return flow.AskMockup
	case has(tracker.ActApprove):
		return ""
	case s.Result == tracker.ResWontfix:
		return map[string]string{tracker.StepPlan: flow.AskWontfix, tracker.StepTriage: flow.AskTriage,
			tracker.StepGroom: flow.AskTriage}[s.Step]
	case slices.ContainsFunc(options, func(o tracker.Option) bool { return o.Key == answer }):
		return deputy.AskStuck
	case s.Result == tracker.ResQuestion || s.Result == tracker.ResOpen:
		return deputy.AskQuestion
	}

	return ""
}

// hasShots says the mockup step of the ask drew a shot.
func (r *Runner) hasShots(ctx context.Context, a *tracker.Ask) (bool, error) {
	arts, err := r.t.Artifacts(ctx, a.Item)

	return slices.ContainsFunc(arts, func(x tracker.Artifact) bool { return x.Step == a.Step && x.Kind == tracker.ArtMockup }), err
}

// designDisputed says the blockers of a design round went to the lead: a groom ended after it.
func designDisputed(steps []tracker.Step) bool {
	k := slices.IndexFunc(steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepDesign && s.Ended != 0 && contract.Blocking(s.Output.Findings)
	})

	return k >= 0 && slices.ContainsFunc(steps[k:], func(s tracker.Step) bool { return s.Step == tracker.StepGroom && s.Ended != 0 })
}

// errUnread is a change whose files and git's diff name differ.
var errUnread = errors.New("the changed files and the diff disagree")

// deputyFiles are the changed files the rules read: links, and the bytes on both sides of the paths deputy.Reads names.
func (r *Runner) deputyFiles(ctx context.Context, in *flow.Input) ([]deputy.File, error) {
	if len(in.Conflict) > 0 || in.Base == "" {
		return nil, nil
	}

	edits, err := r.localEdits(ctx, in.Item.ID)
	if err != nil {
		return nil, err
	}

	out := make([]deputy.File, 0, len(edits))

	for k := range edits {
		f, ferr := r.localFile(ctx, in.Item.ID, &edits[k])
		if ferr != nil {
			return nil, ferr
		}

		out = append(out, f)
	}

	wt := r.Worktree(in.Item.ID)

	entries, err := stagedEntries(ctx, wt, in.Base)
	if err != nil {
		return nil, err
	}

	seen := localNames(edits)

	for _, pair := range entries {
		f, read, ferr := laneFile(ctx, wt, pair[0], pair[1])
		if ferr != nil {
			return nil, ferr
		}

		if f.Stop, ferr = stopRef(wt, &f); ferr != nil {
			return nil, ferr
		}

		if seen = append(seen, pair[1]); read {
			out = append(out, f)
		}
	}

	for _, sides := range [][2][]string{{in.Changed, seen}, {seen, in.Changed}} {
		for _, p := range sides[0] {
			if !slices.Contains(sides[1], p) {
				return nil, fmt.Errorf("%w: %s", errUnread, p)
			}
		}
	}

	return out, nil
}

// stagedEntries is the staged change against base as git's raw entries, each the meta line and the path.
func stagedEntries(ctx context.Context, wt, base string) ([][]string, error) {
	raw, err := proc.GitRaw(ctx, wt, "diff", noRenames, "--no-ext-diff", "--no-textconv", "--raw", "--no-abbrev", "-z", "--cached", base)
	if err != nil {
		return nil, err
	}

	out := slices.Collect(slices.Chunk(flow.NulNames(raw), len([2]string{})))
	if n := len(out); n > 0 && len(out[n-1]) == 1 {
		return nil, fmt.Errorf("%w: git diff --raw: %q", tracker.ErrInvalid, out[n-1][0])
	}

	return out, nil
}

// stopRef is the function with a test stop that a pin test file starts to reference, read against the worktree's test
// files of its folder.
func stopRef(wt string, f *deputy.File) (string, error) {
	if f.Link || f.Added || f.Deleted || !tracker.PinTest(f.Path) {
		return "", nil
	}

	dir := filepath.Join(wt, filepath.Dir(filepath.FromSlash(f.Path)))

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("tests beside %s: %w", f.Path, err)
	}

	var files [][]byte

	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(strings.ToLower(e.Name()), "_test.go") {
			continue
		}

		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return "", fmt.Errorf("tests beside %s: %w", f.Path, err)
		}

		files = append(files, src)
	}

	return tracker.StopRef(f.Before, f.After, tracker.StopFuncs(files)), nil
}

// pinStops are the changed files that are links or alter what stops the pin tests since base.
func (r *Runner) pinStops(ctx context.Context, id int64, base string, changed []string) ([]string, error) {
	if !slices.ContainsFunc(changed, tracker.StopPath) {
		return nil, nil
	}

	wt := r.Worktree(id)

	entries, err := stagedEntries(ctx, wt, base)
	if err != nil {
		return nil, err
	}

	var out []string

	for _, pair := range entries {
		if !tracker.StopPath(pair[1]) {
			continue
		}

		f, _, err := laneFile(ctx, wt, pair[0], pair[1])
		if err != nil {
			return nil, err
		}

		ref, err := stopRef(wt, &f)
		if err != nil {
			return nil, err
		}

		if f.Link || ref != "" || tracker.StopChanged(f.Path, f.Before, f.After) != "" {
			out = append(out, f.Path)
		}
	}

	return out, nil
}

// localFile is an edit of the live local/ repo: its HEAD's bytes and the proposed ones.
func (r *Runner) localFile(ctx context.Context, id int64, e *localEdit) (f deputy.File, err error) {
	f = deputy.File{Path: localPrefix + e.Rel, Added: e.Blob == ""}

	if _, f.Before, err = r.headBlob(ctx, e.Rel); err != nil {
		return f, err
	}

	if f.After, err = os.ReadFile(filepath.Join(r.proposedLocalDir(id), filepath.FromSlash(e.Rel))); err != nil {
		return f, fmt.Errorf("proposed %s: %w", f.Path, err)
	}

	return f, nil
}

// laneFile reads one entry of git's raw diff, `:OLDMODE MODE OLDSHA SHA STATUS` of path; read is false when no rule
// needs it.
func laneFile(ctx context.Context, wt, meta, path string) (f deputy.File, read bool, err error) {
	const fields = 5

	parts := strings.Fields(strings.TrimPrefix(meta, ":"))
	if len(parts) != fields {
		return f, false, fmt.Errorf("%w: git diff --raw: %q", tracker.ErrInvalid, meta)
	}

	before, after, old, now := parts[0], parts[1], parts[2], parts[3]
	link := func(mode string) bool { return mode == modeLink || mode == modeGitlink }
	f = deputy.File{Path: path, Added: before == modeGone, Deleted: after == modeGone, Link: link(before) || link(after)}

	if f.Link || !deputy.Reads(path) {
		return f, f.Link, nil
	}

	if !f.Added {
		if f.Before, err = blobOf(ctx, wt, old); err != nil {
			return f, false, err
		}
	}

	if !f.Deleted {
		if f.After, err = blobOf(ctx, wt, now); err != nil {
			return f, false, err
		}
	}

	return f, true, nil
}

func blobOf(ctx context.Context, wt, sha string) ([]byte, error) {
	out, err := proc.GitRaw(ctx, wt, "cat-file", "blob", sha)

	return []byte(out), err
}

// deputyPlain adds the issue's waiting files outside git to f by their shown names.
func (r *Runner) deputyPlain(ctx context.Context, id int64, f *deputy.Facts) error {
	if r.proposals == nil {
		return nil
	}

	files, err := r.proposals.Files(ctx, id, proposal.Plain)
	if err != nil {
		return err
	}

	for k := range files {
		f.Plain = append(f.Plain, files[k].Shown)
	}

	return nil
}

package patrol

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/agents"
	"patrol/internal/deputy"
	"patrol/internal/issueflow"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const (
	// keyDeputy is the board key of the deputy.
	keyDeputy = "deputy"
	// keyJudged is the read of the runs the issue cards mark.
	keyJudged = "judged"
	// keyTaken is the read of the asks the user took, which the issue cards mark.
	keyTaken = "taken"
	// keyLeft is the read of the asks the deputy left, which the issue cards mark.
	keyLeft = "left"
	// deputyHistory bounds the asks and the decisions the board carries.
	deputyHistory = 50
	// outcomeJudged is a decision that has verdicts and no record.
	outcomeJudged = "judged"
)

// deputyDoes is what each level answers beyond the one below, from off up, as deputy.Decide has it.
func deputyDoes() []string {
	own := agents.Of(deputy.Self).Nick + "'s own verdict"

	return []string{
		"Every ask stays yours",
		"S and M grooms on steward's verdict, plain lands by rule",
		"L grooms and step questions on steward's verdict; every other land with no path of rights on " + own,
		"On " + own + ": lands with paths of rights off the short list, disputed designs, mockups, capped rounds and stuck steps",
	}
}

// leftAsks are why the deputy left each of the asks it did; asks may be none.
func (p *Patrol) leftAsks(ctx context.Context, asks []int64) map[int64]string {
	out := map[int64]string{}
	if len(asks) == 0 {
		return out
	}

	left, err := p.boardStore().DeputyLeft(ctx)
	p.sectionErr(keyLeft, labeled("asks the deputy left", err))

	for k := range left {
		if left[k].Ask != 0 {
			out[left[k].Ask] = left[k].Why
		}
	}

	return out
}

// markJudged marks the cards whose open ask the user took or an approver judges, or says why none does yet, when it may or
// why the deputy left it.
func (p *Patrol) markJudged(ctx context.Context, issues []tracker.ItemView) {
	if p.boardStore() == nil {
		return
	}

	runs, err := p.boardStore().OpenRuns(ctx)
	p.sectionErr(keyJudged, labeled("deputy runs", err))

	var (
		asks    []int64
		dues    map[int64]int64
		judging = map[int64]bool{}
		waits   = map[int64]string{}
	)

	for k := range issues {
		if a := issues[k].Ask; a != nil {
			asks = append(asks, a.ID)
		}
	}

	taken, err := p.boardStore().TakenAsks(ctx, asks)
	p.sectionErr(keyTaken, labeled("asks you took", err))

	for k := range runs {
		judging[runs[k].Ask] = true
	}

	left := p.leftAsks(ctx, asks)

	if p.runner != nil {
		dues = p.runner.DeputyDues()

		for _, w := range p.runner.DeputyWaits() {
			waits[w.Ask] = w.Why
		}
	}

	for k := range issues {
		c := &issues[k]
		c.Judging, c.JudgeWait, c.JudgeDue, c.AskTaken, c.JudgeLeft = false, "", 0, false, ""

		if c.Ask == nil {
			continue
		}

		switch id := c.Ask.ID; {
		case taken[id]:
			c.AskTaken = true
		case judging[id]:
			c.Judging = true
		default:
			c.JudgeWait, c.JudgeDue = waits[id], dues[id]
			// A later level makes the record of an ask that waits or is due stale.
			if c.JudgeWait == "" && c.JudgeDue == 0 {
				c.JudgeLeft = left[id]
			}
		}
	}
}

// deputyBoard fills the deputy's level, its decisions and what the user keeps for it.
func (p *Patrol) deputyBoard(ctx context.Context, d *web.Dashboard) {
	if p.boardStore() == nil {
		return
	}

	var waits []issueflow.DeputyWait
	if p.runner != nil {
		waits = p.runner.DeputyWaits()
	}

	now := time.Now()

	b, err := deputyPage(ctx, p.boardStore(), now, waits)
	if err == nil {
		err = p.deputySummaries(ctx, b, now)
	}

	if b != nil {
		d.Deputy = b
	}

	p.sectionErr(keyDeputy, labeled("deputy", err))
}

func deputyPage(ctx context.Context, t *tracker.Store, now time.Time, waits []issueflow.DeputyWait) (*web.DeputyBoard, error) {
	level, lerr := t.DeputyLevel(ctx)
	spend, serr := t.DeputySpend(ctx, now)
	runs, rerr := t.OpenRuns(ctx)
	history, herr := t.DeputyDialogues(ctx, deputyHistory)
	told, terr := t.DeputyToldRows(ctx, deputyHistory)

	if err := errors.Join(lerr, serr, rerr, herr, terr); err != nil {
		return nil, err
	}

	var ids, asks []int64

	for k := range runs {
		ids, asks = append(ids, runs[k].Item), append(asks, runs[k].Ask)
	}

	for k := range waits {
		ids, asks = append(ids, waits[k].Item), append(asks, waits[k].Ask)
	}

	taken, err := t.TakenAsks(ctx, asks)
	if err != nil {
		return nil, err
	}

	titles, err := t.Titles(ctx, ids)
	if err != nil {
		return nil, err
	}

	b := &web.DeputyBoard{Levels: levelRows(&spend), TodayTokens: spend.Today,
		Decisions: decisions(history, told)}
	if level.Chosen {
		b.Level = b.Levels[level.Level].Level
	}

	for k := range runs {
		r := &runs[k]
		if taken[r.Ask] {
			continue
		}

		b.Judging = append(b.Judging, web.DeputyRun{Ask: r.Ask, Item: r.Item, Title: titles[r.Item], Approver: r.Approver, Since: r.Started})
	}

	for k := range waits {
		w := &waits[k]
		if taken[w.Ask] {
			continue
		}

		b.Waiting = append(b.Waiting, web.DeputyWait{Ask: w.Ask, Item: w.Item, Title: titles[w.Item], Why: w.Why, Since: w.Since})
	}

	for k := range history {
		b.History = append(b.History, dialogueRow(&history[k]))
	}

	counted, last, err := t.LastRechecks(ctx)
	if err != nil {
		return nil, err
	}

	b.Recheck = recheckBoard(counted, last)

	return b, nil
}

func recheckBoard(counted int, last []tracker.Recheck) *web.DeputyRecheck {
	if counted == 0 && len(last) == 0 {
		return nil
	}

	out := web.DeputyRecheck{Counted: min(counted, tracker.RecheckBatch), Of: tracker.RecheckBatch}

	for k := range last {
		r := &last[k]
		row := web.DeputyRecheckRow{Item: r.Item, Title: r.Title, Answered: r.Answered, Right: r.Right, Widened: r.Widened, Why: r.Why,
			Filed: r.Filed}

		if n := len(r.Answers); n > 0 {
			row.Answer = r.Answers[n-1].Option
		}

		out.Rows, out.Sent = append(out.Rows, row), r.Sent

		switch {
		case r.Answered == 0 && r.Sends > tracker.RecheckSends:
			out.Lost++

			continue
		case r.Answered == 0:
			out.Waiting++

			continue
		}

		out.Checked++

		if !r.Right {
			out.Wrong++
		}

		if r.Widened {
			out.Widened++
		}
	}

	return &out
}

func levelRows(spend *tracker.DeputySpend) []web.DeputyLevelRow {
	out := make([]web.DeputyLevelRow, 0, tracker.DeputyLevelMax+1)

	for k, does := range deputyDoes() {
		row := web.DeputyLevelRow{Level: modeOffArg, Does: does}
		if k > 0 {
			row.Level, row.Tokens, row.Measured = strconv.Itoa(k), spend.Levels[k-1].Tokens, spend.Levels[k-1].Measured
		}

		out = append(out, row)
	}

	return out
}

func dialogueRow(d *tracker.DeputyDialogue) web.DeputyDialogue {
	out := web.DeputyDialogue{Ask: d.Ask, Item: d.Item, Title: d.Title, Step: d.Step, Question: oneLine(d.Question), Asked: d.Asked,
		Answered: d.Answered, By: d.By, Grounds: d.Grounds, Answer: d.Label, Text: d.AnswerText, Tokens: d.Tokens, Outcome: d.Outcome}

	if d.Told != nil && !d.JudgedAnew() {
		out.Told, out.Why = d.Told.Outcome, d.Told.Why
	}

	for k := range d.Runs {
		r := &d.Runs[k]
		v := web.DeputyVerdict{Approver: r.Approver, Level: r.Level, Started: r.Started, Ended: r.Ended, Tokens: r.Tokens, Model: r.Model,
			Hidden: !r.Shown, Result: r.Result, Pick: d.LabelOf(r.Pick), Note: r.Note, Reason: cmp.Or(r.Reason, r.Why)}

		for _, f := range r.Facts {
			v.Facts = append(v.Facts, web.DeputyFact{Path: f.Path, Fact: f.Fact})
		}

		out.Verdicts = append(out.Verdicts, v)
	}

	return out
}

// decisions are the judged asks and the records with no ask, newest first, cut to deputyHistory so neither source
// leaves a gap.
func decisions(history []tracker.DeputyDialogue, told []tracker.DeputyToldRow) []web.DeputyDecision {
	out := make([]web.DeputyDecision, 0, len(history)+len(told))

	for k := range history {
		out = append(out, askDecision(&history[k]))
	}

	for k := range told {
		r := &told[k]
		out = append(out, web.DeputyDecision{ID: r.ID, Item: r.Item, Title: r.Title, Step: r.Pick, Act: r.Act, Outcome: r.Outcome,
			Why: r.Why, At: r.At})
	}

	slices.SortStableFunc(out, func(a, b web.DeputyDecision) int { return cmp.Compare(b.At, a.At) })

	return out[:min(len(out), deputyHistory)]
}

// askDecision is what the deputy made of one ask: its record, or the verdict it asked for; a shown verdict gives the reason.
func askDecision(d *tracker.DeputyDialogue) web.DeputyDecision {
	out := web.DeputyDecision{Ask: d.Ask, Item: d.Item, Title: d.Title, Step: d.Step, Act: tracker.ToldAnswer, Outcome: outcomeJudged,
		Tokens: d.Tokens, At: d.At}

	switch {
	case d.Told != nil && !d.JudgedAnew():
		out.Outcome, out.Why = d.Told.Outcome, d.Told.Why
		if out.Outcome == tracker.ToldDid || out.Outcome == tracker.ToldWould {
			out.Pick = d.LabelOf(d.Told.Pick)
		}
	case d.Closed:
		out.Outcome = tracker.OutcomeClosed
	default:
		out.Hidden = d.Answered == 0 && slices.ContainsFunc(d.Runs, func(r tracker.DeputyRead) bool { return !r.Shown })
	}

	var reasons []string

	for k := range d.Runs {
		r := &d.Runs[k]
		if !slices.Contains(out.By, r.Approver) {
			out.By = append(out.By, r.Approver)
		}

		if !r.Shown {
			continue
		}

		if out.Pick = cmp.Or(out.Pick, d.LabelOf(r.Pick)); r.Result != deputy.ResultPassed {
			out.Result = r.Result
		}

		if reason := cmp.Or(r.Reason, r.Why); reason != "" {
			reasons = append(reasons, reason)
		}
	}

	if len(reasons) > 0 && out.Outcome != tracker.ToldLeft && out.Outcome != tracker.ToldHeld {
		out.Why = strings.Join(reasons, "; ")
	}

	return out
}

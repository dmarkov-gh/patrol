package patrol

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/deputy"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const (
	// keyDeputy is the board key of the deputy.
	keyDeputy = "deputy"
	// deputyHistory bounds the asks and the decisions the board carries.
	deputyHistory = 50
	// outcomeJudged is a decision that has verdicts and no record.
	outcomeJudged = "judged"
)

// deputyDoes is what each level answers beyond the one below, from off up, as deputy.Decide has it.
func deputyDoes() []string {
	return []string{
		"Every ask stays yours",
		"S and M grooms on steward's verdict, plain lands by rule, a retry of a stalled step",
		"L grooms and step questions on steward's verdict; lands with scripts, a migration or protected text on guard's; " +
			"big diffs and flow paths on sage's",
		"Mockups, disputed designs, capped rounds, wontfix, triage and stuck steps on sage's verdict",
	}
}

// deputyBoard fills the deputy's level, its decisions and what the user keeps for it.
func (p *Patrol) deputyBoard(ctx context.Context, d *web.Dashboard) {
	if p.boardStore() == nil {
		return
	}

	b, err := deputyPage(ctx, p.boardStore(), time.Now())
	if err == nil {
		d.Deputy = b
	}

	p.sectionErr(keyDeputy, labeled("deputy", err))
}

func deputyPage(ctx context.Context, t *tracker.Store, now time.Time) (*web.DeputyBoard, error) {
	level, lerr := t.DeputyLevel(ctx)
	spend, serr := t.DeputySpend(ctx, now)
	runs, rerr := t.OpenRuns(ctx)
	history, herr := t.DeputyDialogues(ctx, deputyHistory)
	told, terr := t.DeputyToldRows(ctx, deputyHistory)
	left, eerr := t.DeputyLeft(ctx)
	standing, derr := t.DeputyStanding(ctx)

	if err := errors.Join(lerr, serr, rerr, herr, terr, eerr, derr); err != nil {
		return nil, err
	}

	var ids []int64

	for k := range runs {
		ids = append(ids, runs[k].Item)
	}

	titles, err := t.Titles(ctx, ids)
	if err != nil {
		return nil, err
	}

	b := &web.DeputyBoard{Trial: !level.Chosen, Levels: levelRows(&spend), TodayTokens: spend.Today,
		Decisions: decisions(history, told)}
	if level.Chosen {
		b.Level = b.Levels[level.Level].Level
	}

	for k := range runs {
		r := &runs[k]
		b.Judging = append(b.Judging, web.DeputyRun{Ask: r.Ask, Item: r.Item, Title: titles[r.Item], Approver: r.Approver, Since: r.Started})
	}

	for k := range left {
		l := &left[k]
		b.Left = append(b.Left, web.DeputyLeft{ID: l.ID, Ask: l.Ask, Item: l.Item, Title: l.Title, Step: l.Step,
			Question: oneLine(l.Question), Act: l.Act, Why: l.Why, At: l.At})
	}

	for k := range history {
		b.History = append(b.History, dialogueRow(&history[k]))
	}

	for _, s := range standing {
		b.Standing = append(b.Standing, web.DeputyStandingRow{ID: s.ID, Decision: s.Decision, At: s.At})
	}

	return b, nil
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
		v := web.DeputyVerdict{Approver: r.Approver, Level: r.Level, Started: r.Started, Ended: r.Ended, Tokens: r.Tokens,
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
